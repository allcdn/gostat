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
	readTx  *sql.Tx
	urlBase string
}

type queryReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) reader() queryReader {
	if s.readTx != nil {
		return s.readTx
	}
	return s.db
}

func (s *Store) readSnapshot(ctx context.Context) (*Store, func(), error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, nil, err
	}
	view := *s
	view.readTx = tx
	return &view, func() { _ = tx.Rollback() }, nil
}

func NewWithBaseURL(db *sql.DB, baseURL string) *Store {
	return &Store{db: db, urlBase: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

type Range struct {
	Start time.Time
	End   time.Time
}

func (s *Store) Metrics(ctx context.Context, siteID int64, r Range) (domain.MetricSet, error) {
	summary, err := s.periodSummary(ctx, siteID, r.Start, r.End, nil, false)
	return coreMetrics(summary), err
}

func coreMetrics(summary Summary) domain.MetricSet {
	return domain.MetricSet{PV: summary.PV, UV: summary.UV, IP: summary.IP, Visits: summary.Visits}
}

func (s *Store) VisitorMetrics(ctx context.Context, siteID int64, r Range) (Summary, error) {
	return s.periodSummary(ctx, siteID, r.Start, r.End, nil, true)
}

// ReportSummary 是与控制台相同筛选周期的导出视图。
func (s *Store) ReportSummary(ctx context.Context, filter Filter) (Summary, error) {
	s, r, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Summary{}, err
	}
	defer release()
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Summary{}, err
	}
	return s.scopedSummary(ctx, r, r.StartAt, r.EndAt, filters, true)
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
	granularity := "day"
	if hourly {
		granularity = "hour"
	}
	points, err := s.loadSeries(ctx, resolvedFilter{Filter: Filter{SiteID: siteID, Granularity: granularity},
		StartAt: r.Start, EndAt: r.End, EndDate: dateAt(r.End.Add(-time.Nanosecond), r.Start.Location()), Loc: r.Start.Location()}, nil)
	if err != nil {
		return nil, err
	}
	out := make([]domain.TrendPoint, 0, len(points))
	for _, p := range points {
		out = append(out, domain.TrendPoint{Start: p.Start, End: p.End, MetricSet: domain.MetricSet{PV: p.PV, UV: p.UV, IP: p.IP, Visits: p.Visits}})
	}
	return out, nil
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
	rows, err := s.db.QueryContext(ctx, `SELECT DATE_FORMAT(s.last_seen_at,'%Y-%m-%d %H:%i:%s'),CONCAT(s.source_type,' · ',s.device,' · ',s.country,' / ',s.region,' · ',s.entry_path),s.page_views,1,1,1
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
	total, err := s.periodSummary(ctx, siteID, r.Start, r.End, nil, false)
	if err != nil {
		return nil, 0, err
	}
	return s.dimensionWithTotal(ctx, siteID, dimension, r, limit, total)
}

func (s *Store) dimensionWithTotal(ctx context.Context, siteID int64, dimension string, r Range, limit int, total Summary) ([]domain.DimensionRow, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	f := Filter{SiteID: siteID, PageSize: limit, Sort: "uv", Metric: "uv"}
	rf := resolvedFilter{Filter: f, StartAt: r.Start, EndAt: r.End, EndDate: r.End.AddDate(0, 0, -1), Loc: r.Start.Location()}
	if dimension == "source_domain" || dimension == "search_keyword" {
		f.Sort, f.Metric = "visits", "visits"
	}
	rows, _, err := s.dimensionRows(ctx, dimension, f, rf, total, []string{dimension}, f.Sort)
	out := make([]domain.DimensionRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.DimensionRow{Key: row.Key, Label: row.Label, PV: row.PV, UV: row.UV, IP: row.IP, Visits: row.Visits, Share: row.Share})
	}
	return out, total.IP, err
}

func (s *Store) Overview(ctx context.Context, siteID int64, loc *time.Location, now time.Time) (domain.Overview, error) {
	localNow := now.In(loc)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	realtimeEnd := localNow
	yesterdayRealtimeEnd := yesterdayAtNow(localNow)
	var earliest sql.NullTime
	var expired bool
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(bucket_date),
		EXISTS(SELECT 1 FROM retention_runs WHERE site_id=? AND category='daily_metrics' AND deleted_rows>0)
		FROM daily_metrics WHERE site_id=? AND bucket_date<?`, siteID, siteID, today.Format(dateLayout)).Scan(&earliest, &expired); err != nil {
		return domain.Overview{}, err
	}
	historyStart := today
	if earliest.Valid {
		historyStart = civilDate(earliest.Time, loc)
	}
	rows := []struct {
		label string
		start time.Time
		end   time.Time
	}{
		{"今日", today, today.AddDate(0, 0, 1)},
		{"昨日", yesterday, today},
		{"今日实时", today, realtimeEnd},
		{"昨日实时", yesterday, yesterdayRealtimeEnd},
		{"近30天", today.AddDate(0, 0, -30), today},
		{"历史累计", historyStart, today},
	}
	var out domain.Overview
	summaries := make(map[Range]Summary)
	for _, row := range rows {
		r := Range{Start: row.start, End: row.end}
		m, ok := summaries[r]
		if !ok {
			var err error
			m, err = s.VisitorMetrics(ctx, siteID, r)
			if err != nil {
				return out, err
			}
			summaries[r] = m
		}
		out.Rows = append(out.Rows, domain.OverviewRow{Label: row.label, MetricSet: coreMetrics(m), NewVisitors: m.NewVisitors, OldVisitors: m.OldVisitors})
		if row.label == "历史累计" {
			out.Coverage = domain.Coverage{Start: m.Coverage.Start, End: m.Coverage.End, State: m.Coverage.State, Accuracy: m.Coverage.Accuracy}
			if expired {
				out.Coverage.State, out.Coverage.Accuracy = "partial", "estimated"
			}
		}
	}
	m := out.Rows[0]
	out.NewVisitors, out.OldVisitors = m.NewVisitors, m.OldVisitors
	if m.UV > 0 {
		out.Summary.ViewsPerVisitor = round2(float64(m.PV) / float64(m.UV))
		out.Summary.VisitFrequency = round2(float64(m.Visits) / float64(m.UV))
	}
	if m.Visits > 0 {
		out.Summary.AverageDepth = round2(float64(m.PV) / float64(m.Visits))
	}
	var returning, closed, duration int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(n>=2),0),COALESCE(SUM(closed),0),COALESCE(SUM(duration),0)
		FROM (SELECT COUNT(*) n,COUNT(ended_at) closed,SUM(IF(ended_at IS NULL,0,duration_ms)) duration
		FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0 GROUP BY visitor_key) v`,
		siteID, today.UTC(), localNow.UTC()).Scan(&returning, &closed, &duration)
	if err != nil {
		return out, err
	}
	out.Summary.ReturningRate = share(returning, m.UV)
	out.Summary.AverageDuration = averageDuration(duration, closed)
	trend, err := s.Trend(ctx, siteID, Range{Start: today, End: today.AddDate(0, 0, 1)}, true)
	if err != nil {
		return out, err
	}
	out.Trend = trend
	topRange := Range{Start: today.AddDate(0, 0, -29), End: today.AddDate(0, 0, 1)}
	// 两个 Top10 的占比都只使用访问次数这一可按日累加的指标。
	var topTotal Summary
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(visits),0) FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?`,
		siteID, topRange.Start.Format(dateLayout), topRange.End.Format(dateLayout)).Scan(&topTotal.Visits)
	if err != nil {
		return out, err
	}
	out.TopReferrers, _, err = s.dimensionWithTotal(ctx, siteID, "source_domain", topRange, 10, topTotal)
	if err != nil {
		return out, err
	}
	out.TopKeywords, _, err = s.dimensionWithTotal(ctx, siteID, "search_keyword", topRange, 10, topTotal)
	if err != nil {
		return out, err
	}
	out.UpdatedAt = now.UTC()
	return out, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func ParseRange(start, end string, loc *time.Location, now time.Time) (Range, error) {
	if start == "" && end == "" {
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
	if e.After(s.AddDate(0, 0, MaxReportDays)) {
		return Range{}, fmt.Errorf("date range too large")
	}
	return Range{Start: s, End: e}, nil
}
