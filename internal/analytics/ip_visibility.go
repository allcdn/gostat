package analytics

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// 每次生成包含地址的报表时都读取保存策略。清理是异步的，调用方可以选择历史报表日期和时区。
func (s *Store) ipAddressCutoff(ctx context.Context, siteID int64) (time.Time, error) {
	if s == nil || s.db == nil {
		return time.Time{}, ErrNilDatabase
	}
	var zone string
	var ipDays, detailDays int
	err := s.reader().QueryRowContext(ctx, `SELECT s.timezone,ip.setting_value,detail.setting_value
		FROM sites s JOIN app_settings ip ON ip.setting_key='ip_fact_retention_days'
		JOIN app_settings detail ON detail.setting_key='detail_retention_days'
		WHERE s.id=?`, siteID).Scan(&zone, &ipDays, &detailDays)
	if err != nil {
		return time.Time{}, fmt.Errorf("read address retention policy: %w", err)
	}
	if ipDays < 1 || ipDays > 3650 || detailDays < 1 || detailDays > 3650 || zone == "" {
		return time.Time{}, fmt.Errorf("invalid address retention policy")
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, err
	}
	return dateAt(time.Now(), loc).AddDate(0, 0, -min(ipDays, detailDays)), nil
}

// 离开事件可能使会话保持活跃。地址查询要求同一实时窗口内仍保留匹配的页面浏览记录，且与流量总数使用相同窗口。
func realtimeAddressConditions(live Range, cutoff time.Time, ip string, filters []realtimeFilter) (address realtimeFilter, sessions, hits []realtimeFilter) {
	start := cutoff.UTC()
	if ip != "" && live.Start.After(start) {
		start = live.Start.UTC()
	}
	from := ` FROM page_views ip_view WHERE ip_view.site_id=s.site_id AND ip_view.session_id=s.id
		AND ip_view.is_robot=0 AND ip_view.event_time>=CAST(? AS DATETIME(6)) AND ip_view.event_time<CAST(? AS DATETIME(6))`
	args := []any{start, live.End.UTC()}
	sessions, hits = filters, filters
	if ip != "" {
		pattern := "%" + escapeLike(ip) + "%"
		from += " AND ip_view.ip_address LIKE ?"
		args = append(args, pattern)
		sessions = append(slices.Clone(filters), realtimeFilter{SQL: "EXISTS (SELECT 1" + from + ")", Args: args})
		hits = append(slices.Clone(filters), realtimeFilter{SQL: "p.event_time>=CAST(? AS DATETIME(6)) AND p.ip_address LIKE ?", Args: []any{start, pattern}})
	}
	address = realtimeFilter{SQL: "COALESCE((SELECT ip_view.ip_address" + from + " ORDER BY ip_view.event_time DESC,ip_view.id DESC LIMIT 1),'')", Args: args}
	return address, sessions, hits
}
