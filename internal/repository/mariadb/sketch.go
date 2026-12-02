package mariadb

import (
	"context"
	"time"

	hll "github.com/axiomhq/hyperloglog"
)

// ArchiveIPSketch persists a daily HLL before raw IP facts expire. It is
// intentionally one-way: raw IPs are never reconstructed from the sketch.
func (s *Store) ArchiveIPSketch(ctx context.Context, siteID int64, day time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ip_hash FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND ip_hash<>''`, siteID, day.UTC(), day.UTC().AddDate(0, 0, 1))
	if err != nil {
		return err
	}
	defer rows.Close()
	sketch, err := hll.NewSketch(14, true)
	if err != nil {
		return err
	}
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return err
		}
		sketch.Insert([]byte(hash))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	bytes, err := sketch.MarshalBinary()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ip_sketches
		(site_id,bucket_date,algorithm,precision_bits,secret_version,sketch,coverage_start,coverage_end,acked_through,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE sketch=VALUES(sketch),coverage_end=VALUES(coverage_end),created_at=VALUES(created_at)`,
		siteID, day.UTC().Format("2006-01-02"), "hll", 14, 1, bytes, day.UTC().Format("2006-01-02"), day.UTC().Format("2006-01-02"), day.UTC().Format("2006-01-02"))
	return err
}

func (s *Store) ExactIPCount(ctx context.Context, siteID int64, start, end time.Time) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT ip_hash) FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND ip_hash<>''`, siteID, start.UTC(), end.UTC()).Scan(&count)
	return count, err
}
