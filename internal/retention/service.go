package retention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"gostat/internal/repository/mariadb"
)

type Service struct {
	DB *sql.DB
}

type siteFailure struct {
	siteID   int64
	category string
	cause    error
}

func (e *siteFailure) Error() string { return fmt.Sprintf("site %d: %s failed", e.siteID, e.category) }
func (e *siteFailure) Unwrap() error { return e.cause }

func (p cleanupPass) cleanExpiredSessions(ctx context.Context) error {
	for {
		result, err := p.conn.ExecContext(ctx, `DELETE FROM auth_sessions WHERE expires_at<=UTC_TIMESTAMP(3) LIMIT 5000`)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if deleted < 5000 {
			return nil
		}
	}
}

func (p cleanupPass) cleanSites(ctx context.Context) error {
	rows, err := p.conn.QueryContext(ctx, `SELECT id,timezone FROM sites WHERE clearing_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	type site struct {
		id   int64
		zone string
	}
	var sites []site
	for rows.Next() {
		var v site
		if err := rows.Scan(&v.id, &v.zone); err != nil {
			rows.Close()
			return err
		}
		sites = append(sites, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var failures []error
	now := time.Now()
	for _, v := range sites {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		loc, err := time.LoadLocation(v.zone)
		if err != nil {
			failures = append(failures, &siteFailure{v.id, "timezone", err})
			continue
		}
		local := now.In(loc)
		start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		if err := p.cleanupSite(ctx, v.id, start); err != nil {
			if errors.Is(err, errSuperseded) {
				return err
			}
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

type task struct {
	category string
	until    time.Time
	batch    func(*sql.Tx) (int64, error)
}

func (p cleanupPass) cleanupSite(ctx context.Context, siteID int64, today time.Time) error {
	settings := p.settings
	cutoff := func(days int) time.Time { return today.AddDate(0, 0, -days) }
	var tasks []task
	addSQL := func(category string, days int, query string, dateOnly bool) {
		if days <= 0 {
			return
		}
		until := cutoff(days)
		var boundary any = until.UTC()
		if dateOnly {
			boundary = until.Format(time.DateOnly)
		}
		tasks = append(tasks, task{category, until, func(tx *sql.Tx) (int64, error) {
			result, err := tx.ExecContext(ctx, query, siteID, boundary)
			if err != nil {
				return 0, err
			}
			return result.RowsAffected()
		}})
	}
	ipDays := settings.IPFactRetentionDays
	if ipDays > 0 {
		pageCutoff := cutoff(ipDays)
		if settings.DetailRetentionDays > 0 && cutoff(settings.DetailRetentionDays).After(pageCutoff) {
			pageCutoff = cutoff(settings.DetailRetentionDays)
		}
		tasks = append(tasks, task{"ip_archive", cutoff(ipDays), func(tx *sql.Tx) (int64, error) {
			return mariadb.ExpireIPBatchTx(ctx, tx, siteID, today.Location(), pageCutoff, cutoff(ipDays))
		}})
		addSQL("ip_session", ipDays, `UPDATE sessions SET ip_hash='' WHERE site_id=? AND last_seen_at<? AND ip_hash<>'' LIMIT 5000`, false)
		addSQL("ip_dimension", ipDays, `DELETE FROM ip_dimensions WHERE site_id=? AND updated_at<? LIMIT 5000`, false)
		for _, table := range []string{"metric_identity_hours", "dimension_identity_days"} {
			addSQL("ip_"+table, ipDays, "DELETE FROM "+table+" WHERE site_id=? AND kind='i' AND bucket_date<? LIMIT 5000", true)
		}
		addSQL("spider_event_ip", ipDays, `UPDATE spider_events SET ip_hash='' WHERE site_id=? AND event_time<? AND ip_hash<>'' LIMIT 5000`, false)
	}
	for _, entry := range []struct{ table, column string }{
		{"page_leave_events", "received_at"},
		{"spider_events", "event_time"},
	} {
		addSQL(entry.table, settings.RawEventRetentionDays, "DELETE FROM "+entry.table+" WHERE site_id=? AND "+entry.column+"<? LIMIT 5000", false)
	}
	addSQL("page_views", settings.DetailRetentionDays, `DELETE FROM page_views WHERE site_id=? AND event_time<? AND has_ip_fact=0 LIMIT 5000`, false)
	addSQL("sessions", settings.DetailRetentionDays, `DELETE FROM sessions WHERE site_id=? AND last_seen_at<? LIMIT 5000`, false)
	aggregate := settings.AggregateRetentionDays
	spiderDays := settings.DetailRetentionDays
	if aggregate > 0 {
		spiderDays = min(spiderDays, aggregate)
	}
	addSQL("spider_daily", spiderDays, "DELETE FROM spider_daily WHERE site_id=? AND bucket_date<? LIMIT 5000", true)
	for _, v := range []struct {
		kind string
		days int
	}{{"0", spiderDays}, {"1", min(spiderDays, ipDays)}} {
		addSQL("spider_words_"+v.kind, v.days, "DELETE FROM spider_words WHERE site_id=? AND kind="+v.kind+" AND bucket_date<? LIMIT 5000", true)
		addSQL("spider_members_"+v.kind, v.days, "DELETE FROM spider_members WHERE site_id=? AND kind="+v.kind+" AND last_day<? LIMIT 5000", true)
	}
	for _, table := range []string{"daily_metrics", "dimension_daily", "metric_hll_days", "ip_sketches"} {
		addSQL(table, aggregate, "DELETE FROM "+table+" WHERE site_id=? AND bucket_date<? LIMIT 5000", true)
	}
	ipDailyDays := ipDays
	if aggregate > 0 {
		ipDailyDays = min(ipDailyDays, aggregate)
	}
	addSQL("ip_daily", ipDailyDays, "DELETE FROM ip_daily WHERE site_id=? AND bucket_date<? LIMIT 5000", true)
	addSQL("hourly_metrics", aggregate, `DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour<? LIMIT 5000`, false)
	visitorDays := settings.VisitorRetentionDays
	addSQL("visitor_first_seen", visitorDays, `DELETE FROM visitor_first_seen WHERE site_id=? AND first_valid_at<? LIMIT 5000`, false)
	if aggregate > 0 && (visitorDays == 0 || aggregate < visitorDays) {
		visitorDays = aggregate
	}
	for _, table := range []string{"metric_identity_hours", "metric_identity_days", "dimension_identity_days"} {
		addSQL("uv_"+table, visitorDays, "DELETE FROM "+table+" WHERE site_id=? AND kind='v' AND bucket_date<? LIMIT 5000", true)
	}
	for _, job := range tasks {
		for {
			n, err := p.runBatch(ctx, siteID, job)
			if err != nil {
				if errors.Is(err, errSuperseded) || ctx.Err() != nil {
					return err
				}
				_, logErr := p.conn.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,error_text,started_at,finished_at)
					VALUES(?,?,?,'failed','batch failed',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, siteID, job.category, job.until.UTC())
				return &siteFailure{siteID, job.category, errors.Join(err, logErr)}
			}
			if n == 0 {
				break
			}
		}
	}
	return nil
}

func (p cleanupPass) runBatch(ctx context.Context, siteID int64, job task) (int64, error) {
	tx, err := p.conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := p.checkVersion(ctx, tx); err != nil {
		return 0, err
	}
	started := time.Now().UTC()
	n, err := job.batch(tx)
	if err != nil || n == 0 {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,deleted_rows,status,started_at,finished_at)
		VALUES(?,?,?,?,'complete',?,UTC_TIMESTAMP(3))`, siteID, job.category, job.until.UTC(), n, started); err != nil {
		return 0, err
	}
	if p.jobID != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE retention_runs SET deleted_rows=deleted_rows+? WHERE id=?`, n, p.jobID); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}
