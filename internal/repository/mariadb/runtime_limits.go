package mariadb

import (
	"context"
	"fmt"
	"strconv"

	"gostat/internal/domain"
)

var runtimeLimitKeys = map[string]func(*domain.RuntimeLimits, int){
	"runtime_collect_rate_per_minute":      func(v *domain.RuntimeLimits, n int) { v.CollectRatePerMinute = n },
	"runtime_collect_peer_rate_per_minute": func(v *domain.RuntimeLimits, n int) { v.CollectPeerRatePerMinute = n },
	"runtime_login_rate_per_minute":        func(v *domain.RuntimeLimits, n int) { v.LoginRatePerMinute = n },
	"runtime_query_rate_per_minute":        func(v *domain.RuntimeLimits, n int) { v.QueryRatePerMinute = n },
	"runtime_export_rate_per_minute":       func(v *domain.RuntimeLimits, n int) { v.ExportRatePerMinute = n },
}

func (s *Store) RuntimeLimits(ctx context.Context, defaults domain.RuntimeLimits) (domain.RuntimeLimits, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT setting_key,setting_value FROM app_settings
		WHERE setting_key IN ('runtime_collect_rate_per_minute','runtime_collect_peer_rate_per_minute',
			'runtime_login_rate_per_minute','runtime_query_rate_per_minute','runtime_export_rate_per_minute')`)
	if err != nil {
		return domain.RuntimeLimits{}, err
	}
	defer rows.Close()
	result := defaults
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return domain.RuntimeLimits{}, err
		}
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return domain.RuntimeLimits{}, fmt.Errorf("invalid runtime limit %s", key)
		}
		if apply := runtimeLimitKeys[key]; apply != nil {
			apply(&result, value)
		}
	}
	return result, rows.Err()
}

func (s *Store) SaveRuntimeLimits(ctx context.Context, limits domain.RuntimeLimits) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at) VALUES
		('runtime_collect_rate_per_minute',?,UTC_TIMESTAMP(3)),('runtime_collect_peer_rate_per_minute',?,UTC_TIMESTAMP(3)),
		('runtime_login_rate_per_minute',?,UTC_TIMESTAMP(3)),('runtime_query_rate_per_minute',?,UTC_TIMESTAMP(3)),
		('runtime_export_rate_per_minute',?,UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE setting_value=VALUES(setting_value),updated_at=VALUES(updated_at)`,
		limits.CollectRatePerMinute, limits.CollectPeerRatePerMinute, limits.LoginRatePerMinute,
		limits.QueryRatePerMinute, limits.ExportRatePerMinute)
	return err
}
