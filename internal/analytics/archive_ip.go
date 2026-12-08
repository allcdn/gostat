package analytics

import (
	"context"
	"database/sql"
	"time"

	hll "github.com/axiomhq/hyperloglog"

	"gostat/internal/domain"
)

// 该快照可避免过期批次在两次读取之间转移身份记录。站点级草图无法回答带筛选条件的维度查询。
func (s *Store) mergeArchivedIPs(ctx context.Context, siteID int64, start, end time.Time, width int, slots map[int]int, buckets []periodBucket) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	rows, err := tx.QueryContext(ctx, `SELECT bucket_date,sketch FROM ip_sketches
		WHERE site_id=? AND bucket_date>=? AND bucket_date<? AND algorithm=? AND precision_bits=14 AND secret_version=1
		ORDER BY bucket_date`, siteID, from, until, domain.IPArchiveAlgorithm)
	if err != nil {
		return err
	}
	defer rows.Close()
	merged := make(map[int]*hll.Sketch)
	for rows.Next() {
		var day time.Time
		var data []byte
		if err := rows.Scan(&day, &data); err != nil {
			return err
		}
		idx, ok := slots[periodIndex(start, day, width)]
		if !ok || buckets[idx].Coverage.Accuracy == "exact" {
			continue
		}
		next := hll.New14()
		if err := next.UnmarshalBinary(data); err != nil {
			return err
		}
		if merged[idx] == nil {
			merged[idx] = hll.New14()
		}
		if err := merged[idx].Merge(next); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil || len(merged) == 0 {
		return err
	}
	// 同一原始字节串在同一个 sketch 中只需插入一次。按桶去重，避免把跨日重复指纹逐条传回。
	slot := "0"
	var args []any
	if width > 0 {
		slot = "(DATEDIFF(bucket_date,?) DIV ?)"
		args = append(args, from, width)
	}
	live, err := tx.QueryContext(ctx, "SELECT DISTINCT "+slot+`,BINARY identity_key
		FROM metric_identity_days FORCE INDEX (idx_identity_day_expiry)
		WHERE site_id=? AND kind='i' AND bucket_date>=? AND bucket_date<?`, append(args, siteID, from, until)...)
	if err != nil {
		return err
	}
	defer live.Close()
	for live.Next() {
		var slot int
		var key []byte
		if err := live.Scan(&slot, &key); err != nil {
			return err
		}
		if idx, ok := slots[slot]; ok && merged[idx] != nil {
			merged[idx].Insert(key)
		}
	}
	if err := live.Err(); err != nil {
		return err
	}
	for idx, sketch := range merged {
		b := &buckets[idx]
		b.IP = max(b.IP, int64(sketch.Estimate()))
		b.Coverage.Accuracy, b.Coverage.Reason = "estimated", "archived_ip"
	}
	return tx.Commit()
}
