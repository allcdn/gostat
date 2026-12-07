package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"gostat/internal/domain"
)

var ErrSiteClearInProgress = errors.New("site data clear already in progress")

func (s *Store) ScheduleSiteDataClear(ctx context.Context, userID, siteID int64) (domain.SiteDataClearJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	defer tx.Rollback()

	var clearingAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT s.clearing_at FROM sites s
		JOIN site_members m ON m.site_id=s.id
		WHERE s.id=? AND m.user_id=? FOR UPDATE`, siteID, userID).Scan(&clearingAt); err != nil {
		return domain.SiteDataClearJob{}, err
	}

	var jobID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs
		WHERE site_id=? AND status IN ('scheduled','running')
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, siteID).Scan(&jobID)
	if err == nil {
		job, err := siteDataClearJobByID(ctx, tx, jobID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		return job, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.SiteDataClearJob{}, err
	}

	if clearingAt.Valid {
		err = tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs
			WHERE site_id=? AND status='failed' ORDER BY id DESC LIMIT 1 FOR UPDATE`, siteID).Scan(&jobID)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.SiteDataClearJob{}, ErrSiteClearInProgress
		}
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs
			SET status='scheduled',attempt_count=attempt_count+1,error_text=NULL,started_at=NULL,finished_at=NULL
			WHERE id=?`, jobID); err != nil {
			return domain.SiteDataClearJob{}, err
		}
		job, err := siteDataClearJobByID(ctx, tx, jobID)
		if err != nil {
			return domain.SiteDataClearJob{}, err
		}
		return job, tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `UPDATE sites
		SET analytics_epoch=analytics_epoch+1,clearing_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3)
		WHERE id=?`, siteID); err != nil {
		return domain.SiteDataClearJob{}, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO site_data_clear_jobs
		(site_id,requested_by,status,created_at) VALUES(?,?,'scheduled',UTC_TIMESTAMP(3))`, siteID, userID)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	jobID, err = result.LastInsertId()
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	job, err := siteDataClearJobByID(ctx, tx, jobID)
	if err != nil {
		return domain.SiteDataClearJob{}, err
	}
	return job, tx.Commit()
}

func (s *Store) HardDeleteSite(ctx context.Context, userID, siteID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var ignored int64
	if err := tx.QueryRowContext(ctx, `SELECT s.id FROM sites s
		JOIN site_members m ON m.site_id=s.id
		WHERE s.id=? AND m.user_id=? FOR UPDATE`, siteID, userID).Scan(&ignored); err != nil {
		return err
	}

	var jobID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs
		WHERE site_id=? AND status IN ('scheduled','running')
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, siteID).Scan(&jobID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs
			WHERE site_id=? AND status='failed' ORDER BY id DESC LIMIT 1 FOR UPDATE`, siteID).Scan(&jobID)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE site_data_clear_jobs
				SET status='scheduled',attempt_count=attempt_count+1,error_text=NULL,started_at=NULL,finished_at=NULL
				WHERE id=?`, jobID)
		} else if errors.Is(err, sql.ErrNoRows) {
			var result sql.Result
			result, err = tx.ExecContext(ctx, `INSERT INTO site_data_clear_jobs
				(site_id,requested_by,status,created_at) VALUES(?,?,'scheduled',UTC_TIMESTAMP(3))`, siteID, userID)
			if err == nil {
				_, err = result.LastInsertId()
			}
		}
	}
	if err != nil {
		return err
	}

	for _, table := range []string{"retention_runs"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=?", siteID); err != nil {
			return fmt.Errorf("delete %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_members WHERE site_id=?`, siteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sites WHERE id=?`, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SiteDataClearJobForUser(ctx context.Context, userID, siteID, jobID int64) (domain.SiteDataClearJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT j.id,j.site_id,j.requested_by,j.status,j.deleted_rows,j.attempt_count,
		j.created_at,j.started_at,j.finished_at,COALESCE(j.error_text,'')
		FROM site_data_clear_jobs j JOIN site_members m ON m.site_id=j.site_id
		WHERE j.id=? AND j.site_id=? AND m.user_id=?`, jobID, siteID, userID)
	return scanSiteDataClearJob(row)
}

func (s *Store) ClaimSiteDataClearJob(ctx context.Context) (domain.SiteDataClearJob, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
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

func (s *Store) AddSiteDataClearProgress(ctx context.Context, jobID, rows int64) error {
	if rows <= 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE site_data_clear_jobs
		SET deleted_rows=deleted_rows+? WHERE id=? AND status='running'`, rows, jobID)
	return err
}

func (s *Store) CompleteSiteDataClear(ctx context.Context, job domain.SiteDataClearJob) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE site_data_clear_jobs
		SET status='complete',error_text=NULL,finished_at=UTC_TIMESTAMP(3) WHERE id=?`, job.ID); err != nil {
		return err
	}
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
	metadata := fmt.Sprintf(`{"deleted_rows":%d}`, job.DeletedRows)
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(user_id,action,target_type,target_id,metadata_json,created_at)
		VALUES(?,?,?,?,?,UTC_TIMESTAMP(3))`, job.RequestedBy, action, "site", job.SiteID, metadata); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FailSiteDataClear(ctx context.Context, jobID int64, cause error) error {
	message := "site data clear failed"
	if cause != nil {
		message = cause.Error()
		if len(message) > 1000 {
			message = message[:1000]
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE site_data_clear_jobs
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
