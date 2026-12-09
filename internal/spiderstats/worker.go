package spiderstats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"
)

const batchSize = 1024

// seal 只在有新蜘蛛记录时短暂锁定站点。采集事务先拿同一站点共享锁、再分配页面 ID，
// 因此已经分配了较小 ID 的未提交事件不会被游标跳过。扫描、哈希与摘要写入均不持此排他锁。
func seal(ctx context.Context, db *sql.DB, site int64) error {
	// 采集优先：忙站不能及时取得排他锁时，留到下一轮，不长时间堵住新采集。
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var zone string
	if err = tx.QueryRowContext(ctx, "SELECT timezone FROM sites WHERE id=? AND clearing_at IS NULL FOR UPDATE", site).Scan(&zone); err != nil {
		return err
	}
	var high int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT id FROM spider_events
		WHERE site_id=? ORDER BY id DESC LIMIT 1),0)`, site).Scan(&high); err != nil {
		return err
	}
	salt := make([]byte, 32)
	rand.Read(salt)
	if _, err = tx.ExecContext(ctx, `INSERT INTO spider_rollup_state(site_id,zone,salt,event_target_id) VALUES(?,?,?,?)
		ON DUPLICATE KEY UPDATE event_target_id=GREATEST(event_target_id,VALUES(event_target_id))`, site, zone, salt, high); err != nil {
		return err
	}
	return tx.Commit()
}

// Step 执行一个可重放的有界批次；摘要与进度在同一事务提交，多个实例可安全同时工作。
func Step(ctx context.Context, db *sql.DB, site int64) (bool, error) {
	var tip, after, target int64
	var same bool
	err := db.QueryRowContext(ctx, `SELECT COALESCE((SELECT id FROM spider_events
		WHERE site_id=s.id ORDER BY id DESC LIMIT 1),0),
		COALESCE(r.event_through_id,0),COALESCE(r.event_target_id,0),COALESCE(BINARY r.zone=BINARY s.timezone,1)
		FROM sites s LEFT JOIN spider_rollup_state r ON r.site_id=s.id WHERE s.id=? AND s.clearing_at IS NULL`, site).
		Scan(&tip, &after, &target, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if same && after >= target {
		if tip <= after {
			return false, nil
		}
		if err = seal(ctx, db, site); err != nil {
			return false, err
		}
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var zone, saved string
	if err = tx.QueryRowContext(ctx, "SELECT timezone FROM sites WHERE id=? AND clearing_at IS NULL LOCK IN SHARE MODE", site).Scan(&zone); err != nil {
		return false, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT event_through_id,event_target_id,zone FROM spider_rollup_state WHERE site_id=? FOR UPDATE", site).
		Scan(&after, &target, &saved); err != nil {
		return false, err
	}
	if saved != zone {
		// 空时区表示已开始丢弃旧桶，即使管理员此时切回旧时区也不能复用不完整的摘要。
		for _, table := range []string{"spider_daily", "spider_words", "spider_members"} {
			res, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=? LIMIT 1024", site)
			if err != nil {
				return false, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return false, err
			}
			if n == 1024 {
				zone = ""
				break
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE spider_rollup_state SET zone=?,through_id=0,target_id=0,event_through_id=0,event_target_id=0,completed_at=NULL WHERE site_id=?", zone, site); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return false, err
	}
	begin, ipDay, err := retentionBounds(ctx, tx, time.Now().In(loc))
	if err != nil {
		return false, err
	}
	gs, last, n, err := events(ctx, tx, site, after, target, loc, batchSize, begin.Format(time.DateOnly), "", ipDay.Format(time.DateOnly))
	if err != nil {
		return false, err
	}
	if err = writeGroups(ctx, tx, site, gs); err != nil {
		return false, err
	}
	if n < batchSize {
		last = target
	}
	if _, err = tx.ExecContext(ctx, "UPDATE spider_rollup_state SET event_through_id=?,completed_at=IF(?=event_target_id,UTC_TIMESTAMP(3),completed_at) WHERE site_id=?", last, last, site); err != nil {
		return false, err
	}
	return last < target, tx.Commit()
}

func writeGroups(ctx context.Context, tx *sql.Tx, site int64, gs groups) error {
	var rows []dayKey
	for k := range gs {
		rows = append(rows, k)
	}
	for batch := range slices.Chunk(rows, 128) {
		args := make([]any, 0, len(batch)*6)
		for _, k := range batch {
			g := gs[k]
			args = append(args, site, k.day, g.name, g.crawls, g.first, g.last)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO spider_daily(site_id,bucket_date,browser,crawls,first_at,last_at) VALUES `+values("(?,?,?,?,?,?)", len(batch))+
			" ON DUPLICATE KEY UPDATE crawls=crawls+VALUES(crawls),first_at=LEAST(first_at,VALUES(first_at)),last_at=GREATEST(last_at,VALUES(last_at))", args...); err != nil {
			return err
		}
	}
	return writeMembers(ctx, tx, site, gs)
}

func writeMembers(ctx context.Context, tx *sql.Tx, site int64, gs groups) error {
	ids, err := dictionary(ctx, tx, site, gs, true)
	if err != nil {
		return err
	}
	type wordKey struct {
		dayKey
		kind int
		word uint64
	}
	words := map[wordKey]uint64{}
	for k, g := range gs {
		for m := range g.members {
			id := ids[m]
			if id == 0 {
				return errors.New("missing spider member")
			}
			words[wordKey{k, m.kind, id >> 6}] |= uint64(1) << (id & 63)
		}
	}
	keys := make([]wordKey, 0, len(words))
	for k := range words {
		keys = append(keys, k)
	}
	for batch := range slices.Chunk(keys, 128) {
		args := make([]any, 0, len(batch)*6)
		for _, k := range batch {
			args = append(args, site, k.kind, k.day, gs[k.dayKey].name, k.word, words[k])
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO spider_words(site_id,kind,bucket_date,browser,word_no,mask) VALUES `+values("(?,?,?,?,?,?)", len(batch))+
			" ON DUPLICATE KEY UPDATE mask=mask | VALUES(mask)", args...); err != nil {
			return err
		}
	}
	return nil
}

func Run(ctx context.Context, db *sql.DB) {
	var cursor int64
	var busy bool
	for ctx.Err() == nil {
		delay := 50 * time.Millisecond
		rows, err := db.QueryContext(ctx, "SELECT id FROM sites WHERE id>? AND clearing_at IS NULL ORDER BY id LIMIT 32", cursor)
		var ids []int64
		if err == nil {
			for rows.Next() {
				var id int64
				if err = rows.Scan(&id); err != nil {
					break
				}
				ids = append(ids, id)
			}
			err = errors.Join(err, rows.Err(), rows.Close())
		}
		for _, id := range ids {
			cursor = id
			work, cancel := context.WithTimeout(ctx, 10*time.Second)
			more, e := Step(work, db, id)
			cancel()
			busy = busy || more
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				err = e
			}
		}
		if len(ids) < 32 {
			if !busy {
				delay = 2 * time.Second
			}
			cursor, busy = 0, false
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("蜘蛛摘要批次未完成，将重试", "error", err)
			delay = 3 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
