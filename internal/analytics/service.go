package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"gostat/internal/domain"
)

type Store struct {
	db      *sql.DB
	urlBase string
}

func NewWithBaseURL(db *sql.DB, baseURL string) *Store {
	return &Store{db: db, urlBase: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

type Range struct {
	Start time.Time
	End   time.Time
}

func (s *Store) Metrics(ctx context.Context, siteID int64, r Range) (domain.MetricSet, error) {
	var out domain.MetricSet
	startDay, endDay := bucketRange(r)
	if startDay == endDay {
		return out, nil
	}
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(pv),0), COALESCE(SUM(uv),0), COALESCE(SUM(ip),0), COALESCE(SUM(visits),0)
		FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?`,
		siteID, startDay, endDay).Scan(&out.PV, &out.UV, &out.IP, &out.Visits)
	return out, err
}

func bucketRange(r Range) (string, string) {
	start := r.Start.Format("2006-01-02")
	end := r.End.Format("2006-01-02")
	if r.End.Hour() != 0 || r.End.Minute() != 0 || r.End.Second() != 0 || r.End.Nanosecond() != 0 {
		end = r.End.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return start, end
}

func (s *Store) Trend(ctx context.Context, siteID int64, r Range, hourly bool) ([]domain.TrendPoint, error) {
	if hourly {
		rows, err := s.db.QueryContext(ctx, `SELECT bucket_hour,pv,uv,ip,visits FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<? ORDER BY bucket_hour`, siteID, r.Start.UTC(), r.End.UTC())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var points []domain.TrendPoint
		for rows.Next() {
			var start time.Time
			var p domain.TrendPoint
			if err := rows.Scan(&start, &p.PV, &p.UV, &p.IP, &p.Visits); err != nil {
				return nil, err
			}
			p.Start = start
			p.End = start.Add(time.Hour)
			points = append(points, p)
		}
		return points, rows.Err()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT bucket_date,pv,uv,ip,visits FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<? ORDER BY bucket_date`, siteID, r.Start.Format("2006-01-02"), r.End.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []domain.TrendPoint
	for rows.Next() {
		var day time.Time
		var p domain.TrendPoint
		if err := rows.Scan(&day, &p.PV, &p.UV, &p.IP, &p.Visits); err != nil {
			return nil, err
		}
		p.Start = day
		p.End = day.AddDate(0, 0, 1)
		points = append(points, p)
	}
	return points, rows.Err()
}

func (s *Store) OnlineSessions(ctx context.Context, siteID int64, since time.Time, limit int) ([]domain.DimensionRow, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT CONCAT(DATE_FORMAT(last_seen_at,'%H:%i:%s'),' · ',device,' · ',browser),entry_path,page_views,1,1,1
		FROM sessions WHERE site_id=? AND last_seen_at>=? AND is_robot=0 ORDER BY last_seen_at DESC LIMIT ?`, siteID, since.UTC(), limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.DimensionRow
	for rows.Next() {
		var row domain.DimensionRow
		if err := rows.Scan(&row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, 0, err
		}
		row.Label = stripURLQuery(fullPageURL(row.Label, s.urlBase))
		out = append(out, row)
	}
	return out, int64(len(out)), rows.Err()
}

func (s *Store) RecentVisits(ctx context.Context, siteID int64, r Range, limit int) ([]domain.DimensionRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DATE_FORMAT(s.last_seen_at,'%Y-%m-%d %H:%i:%s'),CONCAT(s.source_type,' · ',s.device,' · ',s.country,' / ',s.region,' · ',s.entry_path),1,1,s.page_views,1
		FROM sessions s WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0 ORDER BY s.last_seen_at DESC LIMIT ?`, siteID, r.Start.UTC(), r.End.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.DimensionRow
	for rows.Next() {
		var row domain.DimensionRow
		if err := rows.Scan(&row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, err
		}
		row.Label = stripURLQuery(fullPageURL(row.Label, s.urlBase))
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) Compare(ctx context.Context, siteID int64, current, previous Range) ([]domain.DimensionRow, error) {
	cur, err := s.Metrics(ctx, siteID, current)
	if err != nil {
		return nil, err
	}
	prev, err := s.Metrics(ctx, siteID, previous)
	if err != nil {
		return nil, err
	}
	return []domain.DimensionRow{
		{Key: "pv", Label: "PV", PV: cur.PV, Prev: prev.PV, Delta: cur.PV - prev.PV, ChangePct: change(cur.PV, prev.PV)},
		{Key: "uv", Label: "UV", UV: cur.UV, Prev: prev.UV, Delta: cur.UV - prev.UV, ChangePct: change(cur.UV, prev.UV)},
		{Key: "ip", Label: "IP", IP: cur.IP, Prev: prev.IP, Delta: cur.IP - prev.IP, ChangePct: change(cur.IP, prev.IP)},
		{Key: "visits", Label: "访问次数", Visits: cur.Visits, Prev: prev.Visits, Delta: cur.Visits - prev.Visits, ChangePct: change(cur.Visits, prev.Visits)},
	}, nil
}

func change(current, previous int64) float64 {
	if previous == 0 {
		if current == 0 {
			return 0
		}
		return 100
	}
	return round2(float64(current-previous) / float64(previous) * 100)
}

func ChangePercent(current, previous int64) float64 { return change(current, previous) }

func (s *Store) RetentionBuckets(ctx context.Context, siteID int64, r Range) ([]domain.DimensionRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bucket,visitors FROM (
		SELECT CASE
			WHEN visits=1 THEN '1 次'
			WHEN visits=2 THEN '2 次'
			WHEN visits<=5 THEN '3-5 次'
			WHEN visits<=10 THEN '6-10 次'
			ELSE '10 次以上' END bucket,
			COUNT(*) visitors
		FROM (
			SELECT visitor_key,COUNT(*) visits FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0 GROUP BY visitor_key
		) x GROUP BY bucket
	) y ORDER BY FIELD(bucket,'1 次','2 次','3-5 次','6-10 次','10 次以上')`, siteID, r.Start.UTC(), r.End.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.DimensionRow
	for rows.Next() {
		var row domain.DimensionRow
		if err := rows.Scan(&row.Label, &row.UV); err != nil {
			return nil, err
		}
		row.Key = row.Label
		row.IP = row.UV
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) ActivityBuckets(ctx context.Context, siteID int64, r Range) ([]domain.DimensionRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bucket,visitors FROM (
		SELECT CASE
			WHEN active_days=1 THEN '1 天'
			WHEN active_days<=3 THEN '2-3 天'
			WHEN active_days<=7 THEN '4-7 天'
			ELSE '7 天以上' END bucket,
			COUNT(*) visitors
		FROM (
			SELECT visitor_key,COUNT(DISTINCT DATE(started_at)) active_days FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0 GROUP BY visitor_key
		) x GROUP BY bucket
	) y ORDER BY FIELD(bucket,'1 天','2-3 天','4-7 天','7 天以上')`, siteID, r.Start.UTC(), r.End.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.DimensionRow
	for rows.Next() {
		var row domain.DimensionRow
		if err := rows.Scan(&row.Label, &row.UV); err != nil {
			return nil, err
		}
		row.Key = row.Label
		row.IP = row.UV
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) Dimension(ctx context.Context, siteID int64, dimension string, r Range, limit int) ([]domain.DimensionRow, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `SELECT dimension_key,label,COALESCE(SUM(pv),0),COALESCE(SUM(uv),0),COALESCE(SUM(ip),0),COALESCE(SUM(visits),0)
		FROM dimension_daily WHERE site_id=? AND dimension=? AND bucket_date>=? AND bucket_date<?
		GROUP BY dimension_key,label ORDER BY uv DESC, pv DESC LIMIT ?`,
		siteID, dimension, r.Start.Format("2006-01-02"), r.End.Format("2006-01-02"), limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.DimensionRow
	var totalUV int64
	for rows.Next() {
		var row domain.DimensionRow
		if err := rows.Scan(&row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, 0, err
		}
		totalUV += row.UV
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if totalUV > 0 {
		for i := range out {
			out[i].Share = round3(float64(out[i].UV) / float64(totalUV))
		}
	}
	return out, totalUV, nil
}

func (s *Store) Overview(ctx context.Context, siteID int64, loc *time.Location, now time.Time) (domain.Overview, error) {
	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	elapsedToday := localNow.Sub(today)
	realtimeEnd := localNow.Add(time.Second)
	yesterdayRealtimeEnd := yesterday.Add(elapsedToday)
	rows := []struct {
		label string
		start time.Time
		end   time.Time
	}{
		{"今日", today, today.AddDate(0, 0, 1)},
		{"昨日", yesterday, today},
		{"今日实时", today, realtimeEnd},
		{"昨日实时", yesterday, yesterdayRealtimeEnd},
		{"近30天", today.AddDate(0, 0, -29), today.AddDate(0, 0, 1)},
		{"历史累计", time.Date(2000, 1, 1, 0, 0, 0, 0, loc), today},
	}
	var out domain.Overview
	for _, row := range rows {
		m, err := s.Metrics(ctx, siteID, Range{Start: row.start, End: row.end})
		if err != nil {
			return out, err
		}
		out.Rows = append(out.Rows, domain.OverviewRow{Label: row.label, MetricSet: m})
	}
	summary, err := s.summary(ctx, siteID, Range{Start: today, End: localNow.Add(time.Second)})
	if err != nil {
		return out, err
	}
	out.Summary = summary
	trend, err := s.Trend(ctx, siteID, Range{Start: today, End: today.AddDate(0, 0, 1)}, true)
	if err != nil {
		return out, err
	}
	out.Trend = trend
	out.TopReferrers, _, err = s.Dimension(ctx, siteID, "source_domain", Range{Start: today.AddDate(0, 0, -29), End: today.AddDate(0, 0, 1)}, 10)
	if err != nil {
		return out, err
	}
	out.TopKeywords, _, err = s.Dimension(ctx, siteID, "search_keyword", Range{Start: today.AddDate(0, 0, -29), End: today.AddDate(0, 0, 1)}, 10)
	if err != nil {
		return out, err
	}
	out.NewVisitors, out.OldVisitors, _ = s.visitorSplit(ctx, siteID, Range{Start: today, End: today.AddDate(0, 0, 1)})
	out.UpdatedAt = now.UTC()
	out.Coverage = domain.Coverage{Start: time.Date(2000, 1, 1, 0, 0, 0, 0, loc), End: today, State: "partial", Accuracy: "estimated"}
	return out, nil
}

func (s *Store) summary(ctx context.Context, siteID int64, r Range) (domain.OverviewSummary, error) {
	var summary domain.OverviewSummary
	var pv, uv, visits, duration, sessions, depth sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(pv),0),COALESCE(SUM(uv),0),COALESCE(SUM(visits),0),COALESCE(SUM(total_duration_ms),0),COALESCE(SUM(sessions_closed),0),COALESCE(SUM(pv_depth_total),0)
		FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?`, siteID, r.Start.Format("2006-01-02"), r.End.Format("2006-01-02")).Scan(&pv, &uv, &visits, &duration, &sessions, &depth)
	if err != nil {
		return summary, err
	}
	if sessions.Float64 == 0 {
		var pageViews sql.NullFloat64
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(duration_ms),0), COALESCE(SUM(page_views),0)
			FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0`,
			siteID, r.Start.UTC(), r.End.UTC()).Scan(&sessions, &duration, &pageViews)
		depth = pageViews
	}
	if uv.Float64 > 0 {
		summary.ViewsPerVisitor = round2(pv.Float64 / uv.Float64)
		summary.VisitFrequency = round2(visits.Float64 / uv.Float64)
	}
	if sessions.Float64 > 0 {
		summary.AverageDuration = round2(duration.Float64 / sessions.Float64 / 1000)
		summary.AverageDepth = round2(depth.Float64 / sessions.Float64)
	}
	var returning int64
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(uv),0) FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?`, siteID, r.Start.Format("2006-01-02"), r.End.Format("2006-01-02")).Scan(&returning)
	if uv.Float64 > 0 {
		summary.ReturningRate = round3(float64(returning) / uv.Float64)
	}
	return summary, nil
}

func (s *Store) visitorSplit(ctx context.Context, siteID int64, r Range) (int64, int64, error) {
	var fresh, old int64
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN f.first_valid_at>=? AND f.first_valid_at<? THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN f.first_valid_at<? THEN 1 ELSE 0 END),0)
		FROM visitor_first_seen f WHERE f.site_id=?`, r.Start.UTC(), r.End.UTC(), r.Start.UTC(), siteID).Scan(&fresh, &old)
	return fresh, old, err
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func ParseRange(start, end string, loc *time.Location, now time.Time) (Range, error) {
	if start == "" || end == "" {
		today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
		return Range{Start: today.AddDate(0, 0, -6), End: today.AddDate(0, 0, 1)}, nil
	}
	s, err := time.ParseInLocation("2006-01-02", start, loc)
	if err != nil {
		return Range{}, fmt.Errorf("invalid start date")
	}
	e, err := time.ParseInLocation("2006-01-02", end, loc)
	if err != nil {
		return Range{}, fmt.Errorf("invalid end date")
	}
	e = e.AddDate(0, 0, 1)
	if !e.After(s) {
		return Range{}, fmt.Errorf("end must follow start")
	}
	if e.Sub(s) > 366*24*time.Hour {
		return Range{}, fmt.Errorf("date range too large")
	}
	return Range{Start: s, End: e}, nil
}
