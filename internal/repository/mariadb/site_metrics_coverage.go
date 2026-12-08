package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// AdvanceSiteMetricCoverage 只核对一站本地今天的一批身份。返回 true 表示本轮无需再扫。
// 进度和计数在同一事务提交，调用方可取消、重试，也可与其他实例交替推进。
func AdvanceSiteMetricCoverage(ctx context.Context, db *sql.DB, siteID int64, now time.Time, limit int) (bool, error) {
	if siteID <= 0 || now.IsZero() || limit < 1 || limit > 4096 {
		return false, fmt.Errorf("invalid site metric coverage batch")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var zone string
	err = tx.QueryRowContext(ctx, `SELECT timezone FROM sites WHERE id=? AND clearing_at IS NULL LOCK IN SHARE MODE`, siteID).Scan(&zone)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if zone = strings.TrimSpace(zone); zone == "" {
		zone = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return false, err
	}
	local := now.In(loc)
	day := local.Format(time.DateOnly)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	var active, ready bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM daily_metrics WHERE site_id=? AND bucket_date=?),
		EXISTS(SELECT 1 FROM site_metric_identity_coverage WHERE site_id=? AND bucket_date=? AND complete=1)`,
		siteID, day, siteID, day).Scan(&active, &ready)
	if err != nil || ready {
		return ready, err
	}
	if !active || start.Hour() != 0 || !start.Equal(start.UTC().Truncate(time.Hour)) {
		// 无可复用的日汇总时不创建行，也不留下上个日期中断的身份游标。
		_, err = tx.ExecContext(ctx, `DELETE FROM site_metric_identity_coverage WHERE site_id=? AND bucket_date<>? AND cursor_key IS NOT NULL`, siteID, day)
		if err != nil {
			return false, err
		}
		return true, tx.Commit()
	}

	var date, hour sql.NullTime
	var kind, key sql.NullString
	var members int64
	// 与插入、删除触发器争用同一条记录。取得锁后再做非锁定读，避免与持有身份行锁的采集事务互等。
	err = tx.QueryRowContext(ctx, `INSERT INTO site_metric_identity_coverage(site_id) VALUES(?)
		ON DUPLICATE KEY UPDATE site_id=VALUES(site_id)
		RETURNING bucket_date,complete,members,cursor_hour,cursor_kind,cursor_key`, siteID).Scan(&date, &ready, &members, &hour, &kind, &key)
	if err != nil {
		return false, err
	}
	sameDay := date.Valid && date.Time.Format(time.DateOnly) == day
	if sameDay && ready {
		return true, nil
	}
	scope := "site_id=? AND bucket_date=?"
	args := []any{siteID, day}
	if sameDay && key.Valid {
		// 展开复合主键的严格小于条件，让 MariaDB 从游标开始范围读，不重复读已经核对的前缀。
		scope += " AND (bucket_hour<? OR (bucket_hour=? AND kind<?) OR (bucket_hour=? AND kind=? AND identity_key<?))"
		args = append(args, hour.Time, hour.Time, kind.String, hour.Time, kind.String, key.String)
	} else {
		members = 0
	}
	var n int
	err = tx.QueryRowContext(ctx, `SELECT bucket_hour,kind,identity_key,COUNT(*) OVER () FROM
		(SELECT bucket_hour,kind,identity_key FROM metric_identity_hours FORCE INDEX (PRIMARY) WHERE `+scope+`
		 ORDER BY bucket_hour DESC,kind DESC,identity_key DESC LIMIT ?) batch
		ORDER BY bucket_hour,kind,identity_key LIMIT 1`, append(args, limit)...).Scan(&hour, &kind, &key, &n)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	ready = n < limit
	if ready {
		hour.Valid, kind.Valid, key.Valid = false, false, false
	}
	_, err = tx.ExecContext(ctx, `UPDATE site_metric_identity_coverage
		SET bucket_date=?,members=?,complete=?,cursor_hour=?,cursor_kind=?,cursor_key=? WHERE site_id=?`,
		day, members+int64(n), ready, hour, kind, key, siteID)
	if err != nil {
		return false, err
	}
	return ready, tx.Commit()
}

// RunSiteMetricCoverage 启动即轮转站点，每次每站一批。没有未完成批次时才延长轮询间隔。
func RunSiteMetricCoverage(ctx context.Context, db *sql.DB) {
	for ctx.Err() == nil {
		pending, err := runSiteMetricCoverageRound(ctx, db)
		if err != nil && ctx.Err() == nil {
			slog.Warn("site metric coverage round failed", "error", err)
		}
		delay := 30 * time.Second
		if pending && err == nil {
			delay = 50 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func runSiteMetricCoverageRound(ctx context.Context, db *sql.DB) (bool, error) {
	var last int64
	var pending bool
	for {
		rows, err := db.QueryContext(ctx, `SELECT id FROM sites WHERE id>? AND clearing_at IS NULL ORDER BY id LIMIT 32`, last)
		if err != nil {
			return pending, err
		}
		var ids []int64
		for rows.Next() {
			if err := rows.Scan(&last); err != nil {
				rows.Close()
				return pending, err
			}
			ids = append(ids, last)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return pending, err
		}
		for _, id := range ids {
			batch, cancel := context.WithTimeout(ctx, 3*time.Second)
			done, err := AdvanceSiteMetricCoverage(batch, db, id, time.Now(), 2048)
			cancel()
			if ctx.Err() != nil {
				return pending, ctx.Err()
			}
			if err != nil {
				slog.Warn("site metric coverage batch deferred", "site_id", id, "error", err)
			} else if !done {
				pending = true
				select {
				case <-ctx.Done():
					return pending, ctx.Err()
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
		if len(ids) < 32 {
			return pending, nil
		}
	}
}
