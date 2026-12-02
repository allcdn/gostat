package retention

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gostat/internal/repository/mariadb"
)

type Service struct {
	DB    *sql.DB
	Store *mariadb.Store
}

func (s Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	if err := s.Cleanup(ctx); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := s.Cleanup(ctx); err != nil {
				return err
			}
		}
	}
}

func (s Service) Cleanup(ctx context.Context) error {
	settings, err := s.Store.GlobalSettings(ctx)
	if err != nil {
		return fmt.Errorf("load global settings: %w", err)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM sites`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var siteIDs []int64
	for rows.Next() {
		var siteID int64
		if err := rows.Scan(&siteID); err != nil {
			return err
		}
		siteIDs = append(siteIDs, siteID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, siteID := range siteIDs {
		if err := s.cleanupPolicy(ctx, siteID, settings.RawEventRetentionDays, settings.DetailRetentionDays, settings.AggregateRetentionDays, settings.IPFactRetentionDays, settings.VisitorRetentionDays); err != nil {
			return err
		}
	}
	return nil
}

func (s Service) cleanupPolicy(ctx context.Context, siteID int64, raw, detail, aggregate, ip, visitor int) error {
	if ip > 0 && s.Store != nil {
		archiveDay := time.Now().UTC().AddDate(0, 0, -(ip + 1))
		if err := s.Store.ArchiveIPSketch(ctx, siteID, archiveDay); err != nil {
			return fmt.Errorf("archive ip sketch: %w", err)
		}
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,started_at,finished_at) VALUES(?,?,?,?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, siteID, "ip_sketch", archiveDay.UTC(), "complete"); err != nil {
			return fmt.Errorf("record ip sketch: %w", err)
		}
	}
	if raw > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM page_leave_events WHERE site_id=? AND received_at < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, raw); err != nil {
			return fmt.Errorf("clean page leaves: %w", err)
		}
	}
	if detail > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM page_views WHERE site_id=? AND event_time < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, detail); err != nil {
			return fmt.Errorf("clean page views: %w", err)
		}
	}
	if ip > 0 {
		if _, err := s.DB.ExecContext(ctx, `UPDATE page_views SET ip_hash='' WHERE site_id=? AND ip_hash<>'' AND event_time < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, ip); err != nil {
			return fmt.Errorf("clean ip facts: %w", err)
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE page_views SET ip_address='' WHERE site_id=? AND ip_address<>'' AND event_time < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, ip); err != nil {
			return fmt.Errorf("clean IP addresses: %w", err)
		}
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM ip_dimensions WHERE site_id=? AND updated_at < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, ip); err != nil {
			return fmt.Errorf("clean IP dimensions: %w", err)
		}
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,started_at,finished_at) VALUES(?,?,UTC_TIMESTAMP(3)-INTERVAL ? DAY,'complete',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, siteID, "ip_fact", ip); err != nil {
			return fmt.Errorf("record ip retention: %w", err)
		}
	}
	if detail > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE site_id=? AND last_seen_at < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, detail); err != nil {
			return fmt.Errorf("clean sessions: %w", err)
		}
	}
	if aggregate > 0 {
		for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "ip_sketches"} {
			column := "bucket_date"
			if table == "hourly_metrics" {
				column = "bucket_hour"
			}
			query := fmt.Sprintf(`DELETE FROM %s WHERE site_id=? AND %s < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, table, column)
			if _, err := s.DB.ExecContext(ctx, query, siteID, aggregate); err != nil {
				return fmt.Errorf("clean %s: %w", table, err)
			}
		}
	}
	if visitor > 0 {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM visitor_first_seen WHERE site_id=? AND first_valid_at < UTC_TIMESTAMP(3) - INTERVAL ? DAY LIMIT 5000`, siteID, visitor); err != nil {
			return fmt.Errorf("clean visitor first facts: %w", err)
		}
	}
	return nil
}
