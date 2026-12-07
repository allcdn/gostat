package mariadb

import (
	"context"
	"database/sql"
	"fmt"

	"gostat/internal/domain"
)

func (s *Store) AdminLoginSuffix(ctx context.Context) (string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT setting_value FROM app_settings WHERE setting_key=?`,
		domain.AdminLoginSuffixSettingKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return domain.DefaultAdminLoginSuffix, nil
	}
	if err != nil {
		return "", fmt.Errorf("read admin login suffix: %w", err)
	}
	suffix, err := domain.NormalizeAdminLoginSuffix(raw)
	if err != nil {
		return domain.DefaultAdminLoginSuffix, nil
	}
	return suffix, nil
}

func (s *Store) SaveAdminLoginSuffix(ctx context.Context, value string) (string, error) {
	suffix, err := domain.NormalizeAdminLoginSuffix(value)
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at)
		VALUES(?,?,UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE setting_value=VALUES(setting_value),updated_at=VALUES(updated_at)`,
		domain.AdminLoginSuffixSettingKey, suffix); err != nil {
		return "", fmt.Errorf("save admin login suffix: %w", err)
	}
	return suffix, nil
}
