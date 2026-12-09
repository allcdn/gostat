package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gostat/internal/domain"
)

var ErrSiteClearInProgress = errors.New("site data clear already in progress")
var ErrSiteConfirmation = errors.New("site domain confirmation does not match")
var ErrSiteCacheCleanup = errors.New("site cache cleanup failed")

type SiteCacheCleanup func(context.Context, domain.Site) error

// 管理请求最多运行 20 秒。超过准备期限仍未入队的任务只提示失败，GET 不修改任务。
const siteClearPreparationExpired = `COALESCE(j.started_at,j.created_at)<=UTC_TIMESTAMP(3)-INTERVAL 30 SECOND`

func (s *Store) ScheduleSiteDataClear(ctx context.Context, userID, siteID int64, confirmation string, cleanup SiteCacheCleanup) (domain.SiteDataClearJob, error) {
	return s.changeSiteData(ctx, userID, siteID, &confirmation, 0, cleanup)
}

func (s *Store) RetrySiteDataClear(ctx context.Context, userID, siteID, jobID int64, confirmation string, cleanup SiteCacheCleanup) (domain.SiteDataClearJob, error) {
	if jobID <= 0 {
		return domain.SiteDataClearJob{}, ErrSiteClearInProgress
	}
	return s.changeSiteData(ctx, userID, siteID, &confirmation, jobID, cleanup)
}

func (s *Store) HardDeleteSite(ctx context.Context, userID, siteID int64, cleanup SiteCacheCleanup) error {
	_, err := s.changeSiteData(ctx, userID, siteID, nil, 0, cleanup)
	return err
}

func (s *Store) changeSiteData(ctx context.Context, userID, siteID int64, confirmation *string, retryJobID int64, cleanup SiteCacheCleanup) (domain.SiteDataClearJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	defer tx.Rollback()

	site, err := lockOwnedSite(ctx, tx, userID, siteID)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	deleting := confirmation == nil
	if !deleting && !strings.EqualFold(strings.TrimSpace(*confirmation), site.Domain) {
		return domain.SiteDataClearJob{}, ErrSiteConfirmation
	}
	job, err := prepareSiteDataClear(ctx, tx, site, userID, deleting, retryJobID)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	if cleanup != nil && job.Status == "preparing" {
		// 先持久化暂停和代次。请求中断后 SQL worker 不会越过 Redis 清理，重试复用同一个任务。
		if err := tx.Commit(); err != nil {
			return domain.SiteDataClearJob{}, err
		}
		tx, err = s.db.BeginTx(ctx, nil)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		defer tx.Rollback()
		site, err = lockOwnedSite(ctx, tx, userID, siteID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		job, err = siteDataClearJobByID(ctx, tx, job.ID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
	}
	if job.Status == "failed" {
		return domain.SiteDataClearJob{}, ErrSiteCacheCleanup
	}
	if !deleting && job.Status != "preparing" {
		return job, tx.Commit()
	}
	if deleting && job.Status == "complete" {
		return domain.SiteDataClearJob{}, ErrSiteClearInProgress
	}
	if cleanup != nil {
		if err := cleanup(ctx, site); err != nil {
			if job.Status == "preparing" {
				if _, markErr := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs SET status='failed',error_text='site_cache_cleanup_failed',finished_at=UTC_TIMESTAMP(3) WHERE id=?`, job.ID); markErr != nil {
					return domain.SiteDataClearJob{}, markErr
				}
				if commitErr := tx.Commit(); commitErr != nil {
					return domain.SiteDataClearJob{}, commitErr
				}
			}
			return domain.SiteDataClearJob{}, fmt.Errorf("%w: %w", ErrSiteCacheCleanup, err)
		}
	}
	if job.Status == "preparing" {
		if _, err := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs SET status='scheduled',started_at=NULL WHERE id=?`, job.ID); err != nil {
			return domain.SiteDataClearJob{}, err
		}
		job.Status = "scheduled"
		job.StartedAt = nil
	}
	if deleting {
		if err := deleteSiteConfig(ctx, tx, userID, siteID); err != nil {
			return domain.SiteDataClearJob{}, err
		}
	}
	return job, tx.Commit()
}

func prepareSiteDataClear(ctx context.Context, tx *sql.Tx, site domain.Site, userID int64, deleting bool, retryJobID int64) (domain.SiteDataClearJob, error) {
	// 另一窗口可能已经完成清空，过期的重试确认不能开启新的清空代次。
	if retryJobID != 0 && site.ClearingAt == nil {
		return domain.SiteDataClearJob{}, ErrSiteClearInProgress
	}
	var jobID int64
	if site.ClearingAt != nil {
		err := tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs WHERE site_id=?
			AND status IN ('preparing','scheduled','running','failed') ORDER BY id DESC LIMIT 1 FOR UPDATE`, site.ID).Scan(&jobID)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SiteDataClearJob{}, ErrSiteClearInProgress
		}
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		job, err := siteDataClearJobByID(ctx, tx, jobID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		if retryJobID != 0 && (job.ID != retryJobID || (job.Status != "failed" && job.Status != "preparing")) {
			return domain.SiteDataClearJob{}, ErrSiteClearInProgress
		}
		if job.Status != "failed" && retryJobID == 0 {
			return job, nil
		}
		result, err := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs AS j SET status='preparing',attempt_count=attempt_count+1,
			error_text=NULL,started_at=UTC_TIMESTAMP(3),finished_at=NULL WHERE id=? AND (status='failed' OR `+siteClearPreparationExpired+`)`, jobID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return domain.SiteDataClearJob{}, err
		} else if n != 1 {
			return domain.SiteDataClearJob{}, ErrSiteClearInProgress
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE sites SET analytics_epoch=analytics_epoch+1,
			clearing_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3) WHERE id=?`, site.ID); err != nil {
			return domain.SiteDataClearJob{}, err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO site_data_clear_jobs(site_id,requested_by,status,created_at)
			VALUES(?,?,'preparing',UTC_TIMESTAMP(3))`, site.ID, userID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		jobID, err = result.LastInsertId()
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
	}
	action := "site.data.clear.request"
	if deleting {
		action = "site.delete.request"
	}
	if err := auditSiteChange(ctx, tx, userID, site.ID, action); err != nil {
		return domain.SiteDataClearJob{}, err
	}
	return siteDataClearJobByID(ctx, tx, jobID)
}

func deleteSiteConfig(ctx context.Context, tx *sql.Tx, userID, siteID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM retention_runs WHERE site_id=?`, siteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_members WHERE site_id=?`, siteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id=?`, siteID); err != nil {
		return err
	}
	return auditSiteChange(ctx, tx, userID, siteID, "site.delete")
}

func (s *Store) SiteDataClearJobForUser(ctx context.Context, userID, siteID, jobID int64) (domain.SiteDataClearJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT j.id,j.site_id,j.requested_by,
		CASE WHEN j.status='preparing' AND `+siteClearPreparationExpired+` THEN 'failed' ELSE j.status END,j.deleted_rows,j.attempt_count,
		j.created_at,j.started_at,j.finished_at,COALESCE(j.error_text,'')
		FROM site_data_clear_jobs j JOIN site_members m ON m.site_id=j.site_id
		WHERE j.id=? AND j.site_id=? AND m.user_id=?`, jobID, siteID, userID)
	return scanSiteDataClearJob(row)
}

func (s *Store) LatestSiteDataClearJobForUser(ctx context.Context, userID, siteID int64) (*domain.SiteDataClearJob, error) {
	// 无成员关系时没有结果行；只有本站成员才能区分“从未清空”和“存在任务”。
	var id sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT j.id FROM site_data_clear_jobs j WHERE j.site_id=m.site_id ORDER BY j.id DESC LIMIT 1)
		FROM site_members m WHERE m.site_id=? AND m.user_id=?`, siteID, userID).Scan(&id)
	if err != nil || !id.Valid {
		return nil, err
	}
	job, err := s.SiteDataClearJobForUser(ctx, userID, siteID, id.Int64)
	return &job, err
}

func ClaimSiteDataClearJob(ctx context.Context, conn *sql.Conn) (domain.SiteDataClearJob, bool, error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return domain.SiteDataClearJob{}, false, err
	}
	defer tx.Rollback()
	var jobID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs
		WHERE status IN ('scheduled','running') ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SiteDataClearJob{}, false, tx.Commit()
	}
	if err != nil {
		return domain.SiteDataClearJob{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs
		SET status='running',started_at=COALESCE(started_at,UTC_TIMESTAMP(3)),error_text=NULL WHERE id=?`, jobID); err != nil {
		return domain.SiteDataClearJob{}, false, err
	}
	job, err := siteDataClearJobByID(ctx, tx, jobID)
	if err != nil {
		return domain.SiteDataClearJob{}, false, err
	}
	return job, true, tx.Commit()
}

func CompleteSiteDataClear(ctx context.Context, conn *sql.Conn, job domain.SiteDataClearJob) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 与管理端相同，先锁站点，再锁任务，避免完成任务与删除站点相互等待。
	result, err := tx.ExecContext(ctx, `UPDATE sites
		SET clearing_at=NULL,updated_at=UTC_TIMESTAMP(3) WHERE id=? AND clearing_at IS NOT NULL`, job.SiteID)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	action := "site.data.clear.complete"
	if affected == 0 {
		action = "site.delete.complete"
	}
	result, err = tx.ExecContext(ctx, `UPDATE site_data_clear_jobs SET status='complete',error_text=NULL,finished_at=UTC_TIMESTAMP(3)
		WHERE id=? AND site_id=? AND status='running'`, job.ID, job.SiteID)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return ErrSiteClearInProgress
	}
	metadata := fmt.Sprintf(`{"deleted_rows":%d}`, job.DeletedRows)
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(user_id,action,target_type,target_id,metadata_json,created_at)
		VALUES(?,?,?,?,?,UTC_TIMESTAMP(3))`, job.RequestedBy, action, "site", job.SiteID, metadata); err != nil {
		return err
	}
	return tx.Commit()
}

func FailSiteDataClear(ctx context.Context, conn *sql.Conn, jobID int64, cause error) error {
	message := "site data clear failed"
	if cause != nil {
		message = cause.Error()
		if len(message) > 1000 {
			message = message[:1000]
		}
	}
	_, err := conn.ExecContext(ctx, `UPDATE site_data_clear_jobs
		SET status='failed',error_text=?,finished_at=UTC_TIMESTAMP(3) WHERE id=? AND status='running'`, message, jobID)
	return err
}

type rowScanner interface {
	Scan(...any) error
}

func scanSiteDataClearJob(row rowScanner) (domain.SiteDataClearJob, error) {
	var job domain.SiteDataClearJob
	var startedAt, finishedAt sql.NullTime
	err := row.Scan(&job.ID, &job.SiteID, &job.RequestedBy, &job.Status, &job.DeletedRows, &job.Attempts,
		&job.CreatedAt, &startedAt, &finishedAt, &job.ErrorText)
	if startedAt.Valid {
		job.StartedAt = &startedAt.Time
	}
	if finishedAt.Valid {
		job.FinishedAt = &finishedAt.Time
	}
	return job, err
}

func siteDataClearJobByID(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, jobID int64) (domain.SiteDataClearJob, error) {
	row := q.QueryRowContext(ctx, `SELECT id,site_id,requested_by,status,deleted_rows,attempt_count,
		created_at,started_at,finished_at,COALESCE(error_text,'') FROM site_data_clear_jobs WHERE id=?`, jobID)
	return scanSiteDataClearJob(row)
}
