package retention

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strconv"
	"time"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

const siteClearBatchSize = 5000

var siteClearTables = []string{
	"metric_identity_days",
	"spider_daily",
	"spider_words",
	"spider_members",
	"spider_rollup_state",
	"metric_identity_hours",
	"site_metric_identity_coverage",
	"dimension_identity_days",
	"spider_events",
	"page_leave_events",
	"visitor_first_seen",
	"ip_sketches",
	"metric_hll_days",
	"ip_daily",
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

	job, found, err := mariadb.ClaimSiteDataClearJob(ctx, conn)
	if err != nil || !found {
		return err
	}
	fail := func(cause error) error {
		if ctx.Err() != nil {
			return ctx.Err() // 停机时保留运行状态，下次从已提交的批次继续。
		}
		failCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mariadb.FailSiteDataClear(failCtx, conn, job.ID, cause)
		return cause
	}
	for _, table := range siteClearTables {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			deleted, err := clearSiteBatch(ctx, conn, job, table)
			if err != nil {
				return fail(fmt.Errorf("clear %s: %w", table, err))
			}
			job.DeletedRows += deleted
			if deleted < siteClearBatchSize {
				break
			}
		}
	}
	if err := mariadb.CompleteSiteDataClear(ctx, conn, job); err != nil {
		return fail(err)
	}
	return nil
}

func clearSiteBatch(ctx context.Context, conn *sql.Conn, job domain.SiteDataClearJob, table string) (int64, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=? LIMIT "+strconv.Itoa(siteClearBatchSize), job.SiteID)
	if err != nil {
		return 0, err
	}
	deleted, err := result.RowsAffected()
	if err != nil || deleted == 0 {
		return 0, err
	}
	result, err = tx.ExecContext(ctx, `UPDATE site_data_clear_jobs SET deleted_rows=deleted_rows+?
		WHERE id=? AND site_id=? AND status='running'`, deleted, job.ID, job.SiteID)
	if err != nil {
		return 0, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if updated != 1 {
		return 0, fmt.Errorf("site clear job %d is no longer running", job.ID)
	}
	return deleted, tx.Commit()
}
