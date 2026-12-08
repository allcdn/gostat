package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// updateOverviewHour 与有效浏览同事务更新。旧小时的 NULL 表示尚未核验，新增浏览不能使其变为已覆盖。
func updateOverviewHour(ctx context.Context, tx *sql.Tx, e IngestEvent, hour time.Time, hourly identityDelta, visits int) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO hourly_metrics
		(site_id,bucket_hour,pv,uv,ip,visits,updated_at,card_sessions,card_bounces)
		VALUES(?,?,1,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		pv=pv+1,uv=uv+VALUES(uv),ip=ip+VALUES(ip),visits=visits+VALUES(visits),
		updated_at=GREATEST(updated_at,VALUES(updated_at)),
		card_sessions=card_sessions+VALUES(card_sessions),
		card_bounces=card_bounces+IF(card_sessions IS NULL,0,VALUES(card_bounces))`,
		e.SiteID, hour, hourly.uv, hourly.ip, visits, e.Time, visits, visits)
	if err != nil {
		return err
	}
	// 冲突更新一定会增加 pv，即使启用 clientFoundRows 也影响两行。首次插入才检查是否有遗留会话。
	// 已持有小时行锁；独立的一致性读最多取两条索引记录，不给其他会话加范围锁。
	n, err := result.RowsAffected()
	if err == nil && n == 1 {
		var existing int
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM
			(SELECT 1 FROM sessions FORCE INDEX (idx_session_entry_window) WHERE site_id=?
			AND report_entry_kind IN (0,1) AND started_at>=? AND started_at<? LIMIT 2) orig`,
			e.SiteID, hour, hour.Add(time.Hour)).Scan(&existing)
		if err == nil && existing != visits {
			_, err = tx.ExecContext(ctx, `UPDATE hourly_metrics SET card_sessions=NULL
				WHERE site_id=? AND bucket_hour=?`, e.SiteID, hour)
		}
	}
	if err != nil || visits != 0 {
		return err
	}
	// 只有第二个有效浏览会扣掉一次跳出，且应扣在会话开始小时，即使浏览已跨日。
	_, err = tx.ExecContext(ctx, `UPDATE sessions s JOIN hourly_metrics h ON h.site_id=s.site_id
		AND h.bucket_hour=TIMESTAMP(DATE(s.started_at),MAKETIME(HOUR(s.started_at),0,0))
		SET h.card_bounces=IF(h.card_bounces>0 AND h.card_sessions=h.visits,h.card_bounces-1,h.card_bounces)
		WHERE s.site_id=? AND s.session_key=? AND s.page_views=2 AND s.is_robot=0`, e.SiteID, e.SessionKey)
	return err
}

// updateOverviewLeave 在已锁定的会话更新后调用。首次结束吸收整个会话时长，后续离开只加本页时长。
func updateOverviewLeave(ctx context.Context, tx *sql.Tx, siteID, sessionID int64, started time.Time, closed int, durationMS int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE hourly_metrics h JOIN sessions s ON s.id=? AND s.site_id=h.site_id
		SET h.card_closed=h.card_closed+IF(h.card_sessions=h.visits,?,0),
		h.card_duration_ms=h.card_duration_ms+IF(h.card_sessions=h.visits,IF(?=1,s.duration_ms,?),0)
		WHERE h.site_id=? AND h.bucket_hour=?`, sessionID, closed, closed, durationMS, siteID, started.UTC().Truncate(time.Hour))
	return err
}

// 先锁小时行，再读取已提交的会话。并发写入要么已在基线中，要么在回填提交后累加。
// 过期或清空可能删掉小时行，回填不能重建它。
func (s *Store) backfillOverviewSessionHour(ctx context.Context, siteID int64, hour time.Time) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var visits int64
	var covered sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT visits,card_sessions FROM hourly_metrics
		WHERE site_id=? AND bucket_hour=? FOR UPDATE`, siteID, hour).Scan(&visits, &covered)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || (covered.Valid && covered.Int64 == visits) {
		return err
	}
	var sessions, bounces, closed, duration int64
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(page_views=1),0),COUNT(ended_at),
		COALESCE(SUM(IF(ended_at IS NULL,0,duration_ms)),0)
		FROM sessions FORCE INDEX (idx_sessions_site_time)
		WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0`,
		siteID, hour, hour.Add(time.Hour)).Scan(&sessions, &bounces, &closed, &duration)
	if err != nil || sessions != visits {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hourly_metrics SET card_sessions=?,card_bounces=?,card_closed=?,card_duration_ms=?
		WHERE site_id=? AND bucket_hour=?`, sessions, bounces, closed, duration, siteID, hour); err != nil {
		return err
	}
	return tx.Commit()
}

// RunOverviewSessionBackfill 在请求之外分批补齐站点当地今天和昨天已结束的小时。
// 每个事务只核验一个有索引的小时，多进程可在同一行锁下安全重试。
func (s *Store) RunOverviewSessionBackfill(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.backfillRecentOverviewHours(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("概况会话小时回填失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Minute):
		}
	}
}

func (s *Store) backfillRecentOverviewHours(ctx context.Context, now time.Time) error {
	var siteID int64
	for {
		var zone string
		err := s.db.QueryRowContext(ctx, `SELECT id,timezone FROM sites WHERE id>? AND clearing_at IS NULL ORDER BY id LIMIT 1`,
			siteID).Scan(&siteID, &zone)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			continue
		}
		local := now.In(loc)
		first := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, loc).UTC().Truncate(time.Hour)
		last := now.UTC().Truncate(time.Hour)
		rows, err := s.db.QueryContext(ctx, `SELECT bucket_hour FROM hourly_metrics
			WHERE site_id=? AND bucket_hour>=? AND bucket_hour<? AND visits>0
			AND (card_sessions IS NULL OR card_sessions<>visits) ORDER BY bucket_hour DESC`, siteID, first, last)
		if err != nil {
			return err
		}
		var hours []time.Time
		for rows.Next() {
			var hour time.Time
			if err := rows.Scan(&hour); err != nil {
				rows.Close()
				return err
			}
			hours = append(hours, hour)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, hour := range hours {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			batch, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := s.backfillOverviewSessionHour(batch, siteID, hour)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("概况会话小时留待下轮回填", "site_id", siteID, "bucket_hour", hour, "error", err)
			}
		}
	}
}
