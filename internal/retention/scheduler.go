package retention

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"time"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

const pollInterval = 5 * time.Second

var errSuperseded = errors.New("retention policy superseded")

type cleanupPass struct {
	conn     *sql.Conn
	settings domain.GlobalSettings
	version  int64
	jobID    int64 // 定期维护任务的值为零
}

func (s Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.clearSiteData(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("site data clear failed; will retry", "error", err)
		}
		if err := s.cleanup(ctx, false); err != nil && ctx.Err() == nil {
			slog.Warn("retention pass failed; will retry", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func (s Service) Cleanup(ctx context.Context) error {
	return s.cleanup(ctx, true)
}

func cleanupDue(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var due bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM app_settings WHERE setting_key='retention_next_sweep_at'
		AND CAST(setting_value AS DATETIME(3))>UTC_TIMESTAMP(3)) OR EXISTS(
		SELECT 1 FROM app_settings a JOIN retention_runs r ON r.id=CAST(a.setting_value AS UNSIGNED)
		WHERE a.setting_key=? AND r.status IN ('scheduled','running'))`, mariadb.RetentionVersionKey).Scan(&due)
	return due, err
}

func (s Service) cleanup(ctx context.Context, force bool) error {
	if !force {
		if due, err := cleanupDue(ctx, s.DB); err != nil || !due {
			return err
		}
	}
	// 所有清理事务都使用持锁连接，包括 IP 归档。
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var acquired int
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('gostat_retention',0)`).Scan(&acquired); err != nil || acquired != 1 {
		return err
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(release, `SELECT RELEASE_LOCK('gostat_retention')`); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	if !force {
		// 自空闲检查后，其他副本可能已经完成了这轮处理。
		if due, err := cleanupDue(ctx, conn); err != nil || !due {
			return err
		}
	}
	pass, err := claim(ctx, conn)
	if err != nil {
		return err
	}
	runErr := errors.Join(pass.cleanExpiredSessions(ctx), pass.cleanSites(ctx))
	if errors.Is(runErr, errSuperseded) {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err() // 下一个锁持有者会继续处理运行中的任务
	}
	if err := pass.finish(ctx, runErr); err != nil {
		if errors.Is(err, errSuperseded) {
			return nil
		}
		return err
	}
	return runErr
}

func claim(ctx context.Context, conn *sql.Conn) (cleanupPass, error) {
	p := cleanupPass{conn: conn}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	p.settings, p.version, err = mariadb.LockRetentionPolicy(ctx, tx)
	if err != nil {
		return p, err
	}
	if p.version != 0 {
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM retention_runs WHERE id=?`, p.version).Scan(&status); err != nil {
			return p, err
		}
		switch status {
		case "scheduled":
			if _, err := tx.ExecContext(ctx, `UPDATE retention_runs SET status='running',started_at=UTC_TIMESTAMP(3) WHERE id=?`, p.version); err != nil {
				return p, err
			}
			fallthrough
		case "running":
			p.jobID = p.version
		}
	}
	return p, tx.Commit()
}

// 保存新策略前，必须等待此有界事务完成。
func (p cleanupPass) checkVersion(ctx context.Context, tx *sql.Tx) error {
	var current int64
	if err := tx.QueryRowContext(ctx, `SELECT setting_value FROM app_settings WHERE setting_key=? LOCK IN SHARE MODE`, mariadb.RetentionVersionKey).Scan(&current); err != nil {
		return err
	}
	if current != p.version {
		return errSuperseded
	}
	return nil
}

func (p cleanupPass) finish(ctx context.Context, runErr error) error {
	tx, err := p.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := p.checkVersion(ctx, tx); err != nil {
		return err
	}
	delay := 6 * time.Hour
	status := "complete"
	var detail any
	if runErr != nil {
		status, detail, delay = "failed", "cleanup pass failed", time.Minute
		var failure *siteFailure
		if errors.As(runErr, &failure) {
			detail = failure.Error()
		}
	}
	if p.jobID != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE retention_runs SET status=?,error_text=?,finished_at=UTC_TIMESTAMP(3)
			WHERE id=? AND status='running'`, status, detail, p.jobID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at)
		VALUES('retention_next_sweep_at',TIMESTAMPADD(SECOND,?,UTC_TIMESTAMP(3)),UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE setting_value=VALUES(setting_value),updated_at=VALUES(updated_at)`, int(delay.Seconds())); err != nil {
		return err
	}
	return tx.Commit()
}
