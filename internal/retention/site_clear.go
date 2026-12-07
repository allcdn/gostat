package retention

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strconv"
	"time"
)

const siteClearBatchSize = 5000

var siteClearTables = []string{
	"metric_identity_days",
	"metric_identity_hours",
	"dimension_identity_days",
	"page_leave_events",
	"visitor_first_seen",
	"ip_sketches",
	"daily_metrics",
	"hourly_metrics",
	"dimension_daily",
	"ip_dimensions",
	"page_views",
	"sessions",
}

func (s Service) clearSiteData(ctx context.Context) error {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var acquired int
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('gostat_site_data_clear',0)`).Scan(&acquired); err != nil || acquired != 1 {
		return err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(release, `SELECT RELEASE_LOCK('gostat_site_data_clear')`); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()

	job, found, err := s.Store.ClaimSiteDataClearJob(ctx)
	if err != nil || !found {
		return err
	}
	fail := func(cause error) error {
		failCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Store.FailSiteDataClear(failCtx, job.ID, cause)
		return cause
	}
	for _, table := range siteClearTables {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			result, err := conn.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=? LIMIT "+strconv.Itoa(siteClearBatchSize), job.SiteID)
			if err != nil {
				return fail(fmt.Errorf("clear %s: %w", table, err))
			}
			deleted, err := result.RowsAffected()
			if err != nil {
				return fail(err)
			}
			if deleted > 0 {
				job.DeletedRows += deleted
				if err := s.Store.AddSiteDataClearProgress(ctx, job.ID, deleted); err != nil {
					return fail(err)
				}
			}
			if deleted < siteClearBatchSize {
				break
			}
		}
	}
	if err := s.Store.CompleteSiteDataClear(ctx, job); err != nil {
		return fail(err)
	}
	return nil
}
