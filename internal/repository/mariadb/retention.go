package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gostat/internal/domain"
)

const RetentionVersionKey = "retention_job_id"

var ErrRetentionVersionConflict = errors.New("retention settings changed")

type RetentionJob struct {
	ID          int64      `json:"id"`
	Status      string     `json:"status"`
	ScheduledAt time.Time  `json:"scheduled_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	DeletedRows int64      `json:"deleted_rows"`
	Error       string     `json:"error,omitempty"`
}

func (s *Store) GlobalSettingsWithVersion(ctx context.Context) (domain.GlobalSettings, int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return domain.GlobalSettings{}, 0, err
	}
	defer tx.Rollback()
	settings, err := readGlobalSettings(ctx, tx)
	if err != nil {
		return domain.GlobalSettings{}, 0, err
	}
	var id int64
	// 首次领取任务前，旧版配置任务尚无 app_settings 指针。
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT setting_value FROM app_settings WHERE setting_key=?),
		(SELECT id FROM retention_runs WHERE site_id=0 AND category='config' ORDER BY started_at DESC,id DESC LIMIT 1),0)`, RetentionVersionKey).Scan(&id); err != nil {
		return domain.GlobalSettings{}, 0, err
	}
	return settings, id, tx.Commit()
}

func (s *Store) RetentionJob(ctx context.Context, id int64) (RetentionJob, error) {
	var job RetentionJob
	err := s.db.QueryRowContext(ctx, `SELECT id,status,cutoff,finished_at,deleted_rows,COALESCE(error_text,'')
		FROM retention_runs WHERE id=? AND site_id=0 AND category='config'`, id).
		Scan(&job.ID, &job.Status, &job.ScheduledAt, &job.FinishedAt, &job.DeletedRows, &job.Error)
	return job, err
}

// lockRetentionVersion 将策略保存与任务领取串行化，包括升级后的首次操作。
func lockRetentionVersion(ctx context.Context, tx *sql.Tx) (int64, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at)
		VALUES(?,'-1',UTC_TIMESTAMP(3)) ON DUPLICATE KEY UPDATE setting_key=VALUES(setting_key)`, RetentionVersionKey); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT setting_value FROM app_settings WHERE setting_key=? FOR UPDATE`, RetentionVersionKey).Scan(&id); err != nil {
		return 0, err
	}
	if id != -1 {
		return id, nil
	}
	// 旧版本写入的任务没有当前版本号，因此只保留最新策略。
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM retention_runs WHERE site_id=0 AND category='config'`).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE retention_runs SET status='superseded',finished_at=UTC_TIMESTAMP(3)
		WHERE site_id=0 AND category='config' AND id<? AND status IN ('scheduled','running')`, id); err != nil {
		return 0, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE app_settings SET setting_value=? WHERE setting_key=?`, id, RetentionVersionKey)
	return id, err
}

// LockRetentionPolicy 在同一事务中返回设置及其任务 ID。
func LockRetentionPolicy(ctx context.Context, tx *sql.Tx) (domain.GlobalSettings, int64, error) {
	id, err := lockRetentionVersion(ctx, tx)
	if err != nil {
		return domain.GlobalSettings{}, 0, err
	}
	policy, err := readGlobalSettings(ctx, tx)
	return policy, id, err
}

func (s *Store) ScheduleGlobalSettings(ctx context.Context, settings domain.GlobalSettings) (RetentionJob, error) {
	return s.SaveRetentionSettings(ctx, settings, nil, 0, "")
}

func (s *Store) SaveRetentionSettings(ctx context.Context, settings domain.GlobalSettings, expectedVersion *int64, userID int64, auditMetadata string) (RetentionJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RetentionJob{}, err
	}
	defer tx.Rollback()
	prev, err := lockRetentionVersion(ctx, tx)
	if err != nil {
		return RetentionJob{}, err
	}
	if expectedVersion != nil && *expectedVersion != prev {
		return RetentionJob{}, ErrRetentionVersionConflict
	}
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&now); err != nil {
		return RetentionJob{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at) VALUES
		('raw_event_retention_days',?,?),('detail_retention_days',?,?),('aggregate_retention_days',?,?),
		('ip_fact_retention_days',?,?),('visitor_retention_days',?,?)
		ON DUPLICATE KEY UPDATE setting_value=VALUES(setting_value),updated_at=VALUES(updated_at)`,
		settings.RawEventRetentionDays, now, settings.DetailRetentionDays, now, settings.AggregateRetentionDays, now,
		settings.IPFactRetentionDays, now, settings.VisitorRetentionDays, now); err != nil {
		return RetentionJob{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE retention_runs SET status='superseded',finished_at=?
		WHERE id=? AND status IN ('scheduled','running')`, now, prev); err != nil {
		return RetentionJob{}, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,started_at)
		VALUES(0,'config',?,'scheduled',?)`, now, now)
	if err != nil {
		return RetentionJob{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return RetentionJob{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE app_settings SET setting_value=?,updated_at=? WHERE setting_key=?`, id, now, RetentionVersionKey); err != nil {
		return RetentionJob{}, err
	}
	if userID > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(user_id,action,target_type,target_id,metadata_json,created_at)
			VALUES(?,'global.retention.update','retention_job',?,?,?)`, userID, id, auditMetadata, now); err != nil {
			return RetentionJob{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return RetentionJob{}, err
	}
	return RetentionJob{ID: id, Status: "scheduled", ScheduledAt: now}, nil
}
