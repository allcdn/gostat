package analytics

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// 仅当日汇总覆盖的页面、会话和窗口完全相符时复用日去重数。
// 整小时按主键核对身份行数，边界小时只核对实际明细；乱序写入不依赖首条插入的页面。
func (s *Store) siteMetricsDailyToday(ctx context.Context, ids []int64, start, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	out := make(map[int64]SiteCounts, len(ids))
	if !applied.Valid || !start.Equal(start.UTC().Truncate(time.Hour)) || start.Hour() != 0 || start.Format(dateLayout) != end.Format(dateLayout) {
		return out, nil
	}
	day, tail := start.Format(dateLayout), end.UTC().Truncate(time.Hour)
	bound, next := sqlTimeBound(end), start.AddDate(0, 0, 1).UTC()
	const query = `SELECT d.site_id,d.pv,d.uv,d.ip,d.visits FROM daily_metrics d JOIN sites s ON s.id=d.site_id
		JOIN (SELECT COALESCE(SUM(IF(h.bucket_hour<?,h.pv,0)),0) pv,COALESCE(SUM(IF(h.bucket_hour<?,h.visits,0)),0) visits,
			COALESCE(MAX(h.uv),0) uv,COALESCE(MAX(h.ip),0) ip,COALESCE(SUM(h.uv+h.ip),0) members
			FROM hourly_metrics h WHERE h.site_id=? AND h.bucket_hour>=? AND h.bucket_hour<?) h
		WHERE d.site_id=? AND d.bucket_date=? AND d.updated_at>=? AND d.updated_at<?
			AND (? OR s.created_at>=?) AND (s.created_at=s.updated_at OR s.updated_at<?)
			AND d.uv=d.new_visitors+d.old_visitors AND d.uv>0 AND d.ip>0
			AND d.uv BETWEEN h.uv AND d.pv AND d.ip BETWEEN h.ip AND d.pv
			AND NOT EXISTS(SELECT 1 FROM ip_sketches WHERE site_id=d.site_id AND bucket_date=d.bucket_date)
			AND NOT EXISTS(SELECT 1 FROM retention_runs WHERE site_id=d.site_id AND started_at>=? AND cutoff>? AND deleted_rows>0
				AND category IN ('page_views','sessions','daily_metrics','hourly_metrics','uv_metric_identity_days',
					'uv_metric_identity_hours','ip_metric_identity_hours','ip_archive'))
			AND NOT EXISTS(SELECT 1 FROM page_views WHERE site_id=? AND is_robot=0 AND event_time>=? AND event_time<?)
			AND NOT EXISTS(SELECT 1 FROM page_views WHERE site_id=? AND ip_hash='' AND is_robot=0 AND event_time>=? AND event_time<?)
			AND d.pv=h.pv+(SELECT COUNT(*) FROM page_views WHERE site_id=? AND is_robot=0 AND event_time>=? AND event_time<?)
			AND d.visits=h.visits+(SELECT COUNT(*) FROM sessions WHERE site_id=? AND is_robot=0 AND started_at>=? AND started_at<?)
			AND h.members=(SELECT COUNT(*) FROM metric_identity_hours FORCE INDEX (PRIMARY) WHERE site_id=? AND bucket_date=?)`
	var parts []string
	var args []any
	for _, id := range ids {
		parts = append(parts, query)
		args = append(args, tail, tail, id, start.UTC(), next, id, day, start.UTC(), bound,
			!start.Before(applied.Time), applied.Time, start.AddDate(0, 0, -2).UTC(), start.UTC(), start.UTC(),
			id, bound, next, id, tail, bound, id, tail, bound, id, tail, bound, id, day)
	}
	rows, err := s.reader().QueryContext(ctx, strings.Join(parts, " UNION ALL "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var v SiteCounts
		if err := rows.Scan(&id, &v.PV, &v.UV, &v.IP, &v.Visits); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// 单个本地日期用等值条件，主键才能继续按小时定位，避开截止点之后的身份。
func siteMetricHourScope(start, end time.Time, hours Range) (string, []any) {
	from := start.Format(dateLayout)
	if from == end.Add(-time.Nanosecond).In(start.Location()).Format(dateLayout) {
		return "bucket_date=? AND bucket_hour>=? AND bucket_hour<?", []any{from, hours.Start, hours.End}
	}
	_, until := localDayBounds(start, end.In(start.Location()))
	return "bucket_date>=? AND bucket_date<? AND bucket_hour>=? AND bucket_hour<?", []any{from, until, hours.Start, hours.End}
}

// 缺少日聚合的站点仍可能有小时身份或边界明细。按站点和时间做存在性查询，
// 每个分支找到一条即可；当天无访问的站点无需进入后面的分组去重。
func (s *Store) sitesWithWindowData(ctx context.Context, ids []int64, start, end time.Time, identities bool) ([]int64, error) {
	hours, edges := fullHours(start, end)
	day := start.Format(dateLayout)
	identityScope, hourArgs := siteMetricHourScope(start, end, hours)
	var queries []string
	var args []any
	for _, id := range ids {
		args = append(args, id)
		var probes []string
		exists := func(source string, bounds ...any) {
			probes = append(probes, "EXISTS(SELECT 1 FROM "+source+")")
			args = append(args, id)
			args = append(args, bounds...)
		}
		exists("daily_metrics WHERE site_id=? AND bucket_date=?", day)
		if hours.Start.Before(hours.End) {
			exists("hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?", hours.Start, hours.End)
			if identities {
				exists("metric_identity_hours WHERE site_id=? AND "+identityScope, hourArgs...)
			}
		}
		for _, edge := range edges {
			left, right := sqlTimeBound(edge.Start), sqlTimeBound(edge.End)
			exists("page_views WHERE site_id=? AND is_robot=0 AND event_time>=? AND event_time<?", left, right)
			exists("sessions WHERE site_id=? AND is_robot=0 AND started_at>=? AND started_at<?", left, right)
		}
		queries = append(queries, "SELECT ? WHERE "+strings.Join(probes, " OR "))
	}
	rows, err := s.reader().QueryContext(ctx, strings.Join(queries, " UNION ALL "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var active []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		active = append(active, id)
	}
	return active, rows.Err()
}
