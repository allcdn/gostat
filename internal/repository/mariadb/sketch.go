package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	hll "github.com/axiomhq/hyperloglog"

	"gostat/internal/domain"
)

// ExpireIPBatch 在删除加锁输入记录的同一事务中，将它们合并到当日草图。
// 因此发生崩溃时，两项变更要么都保留，要么都不生效。
func (s *Store) ExpireIPBatch(ctx context.Context, siteID int64, loc *time.Location, pageCutoff, ipCutoff time.Time) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := ExpireIPBatchTx(ctx, tx, siteID, loc, pageCutoff, ipCutoff)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// ExpireIPBatchTx 与清理工作器共用策略锁和批次计数。
func ExpireIPBatchTx(ctx context.Context, tx *sql.Tx, siteID int64, loc *time.Location, pageCutoff, ipCutoff time.Time) (int64, error) {
	var pageTime, factDate sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT MIN(event_time) FROM page_views WHERE site_id=? AND has_ip_fact=1 AND event_time<?`, siteID, pageCutoff.UTC()).Scan(&pageTime); err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT MIN(bucket_date) FROM metric_identity_days WHERE site_id=? AND kind='i' AND bucket_date<?`, siteID, ipCutoff.Format(time.DateOnly)).Scan(&factDate); err != nil {
		return 0, err
	}
	if !pageTime.Valid && !factDate.Valid {
		return 0, nil
	}
	var day string
	if pageTime.Valid {
		day = pageTime.Time.In(loc).Format(time.DateOnly)
	}
	if factDate.Valid && (day == "" || factDate.Time.Format(time.DateOnly) < day) {
		day = factDate.Time.Format(time.DateOnly)
	}
	start, err := time.ParseInLocation(time.DateOnly, day, loc)
	if err != nil {
		return 0, err
	}
	sketch, err := hll.NewSketch(14, true)
	if err != nil {
		return 0, err
	}
	var previous []byte
	err = tx.QueryRowContext(ctx, `SELECT sketch FROM ip_sketches WHERE site_id=? AND bucket_date=? AND algorithm=? AND precision_bits=14 AND secret_version=1 FOR UPDATE`, siteID, day, domain.IPArchiveAlgorithm).Scan(&previous)
	if err == nil {
		if err := sketch.UnmarshalBinary(previous); err != nil {
			return 0, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var changed int64
	if start.Before(pageCutoff) {
		rows, err := tx.QueryContext(ctx, `SELECT id,ip_hash,is_robot FROM page_views
			WHERE site_id=? AND has_ip_fact=1 AND event_time>=? AND event_time<? ORDER BY event_time,id LIMIT 5000 FOR UPDATE`, siteID, start.UTC(), start.AddDate(0, 0, 1).UTC())
		if err != nil {
			return 0, err
		}
		ids := []any{siteID}
		for rows.Next() {
			var id int64
			var hash string
			var robot bool
			if err := rows.Scan(&id, &hash, &robot); err != nil {
				rows.Close()
				return 0, err
			}
			if !robot && hash != "" {
				sketch.Insert([]byte(hash))
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, err
		}
		if n := len(ids) - 1; n > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE page_views SET ip_address='',ip_hash='' WHERE site_id=? AND id IN (`+placeholders(n)+")", ids...); err != nil {
				return 0, err
			}
			changed += int64(n)
		}
	}
	if start.Before(ipCutoff) {
		rows, err := tx.QueryContext(ctx, `SELECT identity_key FROM metric_identity_days WHERE site_id=? AND bucket_date=? AND kind='i' ORDER BY identity_key LIMIT 5000 FOR UPDATE`, siteID, day)
		if err != nil {
			return 0, err
		}
		keys := []any{siteID, day}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				rows.Close()
				return 0, err
			}
			sketch.Insert([]byte(key))
			keys = append(keys, key)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return 0, err
		}
		if n := len(keys) - 2; n > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM metric_identity_days WHERE site_id=? AND bucket_date=? AND kind='i' AND identity_key IN (`+placeholders(n)+")", keys...); err != nil {
				return 0, err
			}
			changed += int64(n)
		}
	}
	if changed == 0 {
		return 0, nil
	}
	data, err := sketch.MarshalBinary()
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ip_sketches(site_id,bucket_date,algorithm,precision_bits,secret_version,sketch,coverage_start,coverage_end,acked_through,created_at)
		VALUES(?,?,?,14,1,?,?,?,?,UTC_TIMESTAMP(3)) ON DUPLICATE KEY UPDATE algorithm=VALUES(algorithm),sketch=VALUES(sketch),created_at=VALUES(created_at)`, siteID, day, domain.IPArchiveAlgorithm, data, day, day, day)
	if err != nil {
		return 0, err
	}
	return changed, nil
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
