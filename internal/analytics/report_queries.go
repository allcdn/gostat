package analytics

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"gostat/internal/domain"
	"gostat/internal/searchref"
	"gostat/internal/spiderstats"
)

type summaryKey struct {
	start, end time.Time
	classify   bool
}

type sessionVisitContext struct {
	sessionID  int64
	visitorKey string
	startedAt  time.Time
}

// 老会话可能只有相对路径，缺少受访主机时使用该站点配置的域名补全。
const sessionReportHost = `COALESCE(NULLIF(s.host,''),(SELECT st.domain FROM sites st WHERE st.id=s.site_id),'')`

func (s *Store) scopedSummary(ctx context.Context, r resolvedFilter, start, end time.Time, filters []dimensionFilter, classify bool) (Summary, error) {
	key := summaryKey{start, end, classify}
	if summary, ok := r.summaries[key]; ok {
		return summary, nil
	}
	var summary Summary
	var err error
	if len(filters) > 1 || (len(filters) > 0 && !end.Equal(dateAt(end, r.Loc))) {
		summary, err = s.jointSummary(ctx, r, start, end, filters)
	} else {
		summary, err = s.periodSummary(ctx, r.SiteID, start, end, filters, classify)
	}
	if reason := unavailableReason(err); reason != "" {
		summary = emptySummary(start)
		summary.Coverage.Accuracy, summary.Coverage.Reason = "unavailable", reason
		err = nil
	}
	if err == nil && r.summaries != nil {
		r.summaries[key] = summary
	}
	return summary, err
}

func (s *Store) loadSummary(ctx context.Context, filter resolvedFilter, classify bool) (Summary, error) {
	filters, err := activeDimensionFilters(filter.Filter)
	if err != nil {
		return Summary{}, err
	}
	load := func(r resolvedFilter, classify bool) (Summary, error) {
		return s.scopedSummary(ctx, r, r.StartAt, r.EndAt, filters, classify)
	}
	summary, err := load(filter, classify)
	if err != nil {
		return Summary{}, err
	}
	previous, ok, err := comparisonRange(filter)
	if err != nil || !ok {
		return summary, err
	}
	comparison, err := load(previous, classify)
	if err != nil {
		return Summary{}, err
	}
	summary.ComparePV, summary.CompareUV = comparison.PV, comparison.UV
	summary.CompareIP, summary.CompareVisits = comparison.IP, comparison.Visits
	summary.CompareBounceRate, summary.CompareAvgDuration = comparison.BounceRate, comparison.AvgDuration
	summary.CompareCoverage = comparison.Coverage
	return summary, nil
}

func (s *Store) fillSummary(ctx context.Context, report *Report, filter resolvedFilter) error {
	filter.ReportType = report.Type
	summary, err := s.loadSummary(ctx, filter, !s.hllOnly && cohortSeries(report.Type))
	if err == nil {
		report.Summary, report.Coverage = summary, *summary.Coverage
		if summary.Coverage.Accuracy == "unavailable" {
			report.markUnavailable(summary.Coverage.Reason, "summary", "series", "rows")
			report.Rows, report.Series = []ReportRow{}, []SeriesPoint{}
		}
		if c := summary.CompareCoverage; c != nil && c.Accuracy == "unavailable" {
			report.markUnavailable(c.Reason, "summary.compare", "series.compare")
		}
	}
	return err
}

func cohortSeries(kind string) bool {
	return kind == ReportVisitor || kind == ReportOverview
}

func comparisonRange(filter resolvedFilter) (resolvedFilter, bool, error) {
	mode := strings.ToLower(strings.TrimSpace(filter.Compare))
	if mode == "" || mode == "none" || mode == "false" {
		return resolvedFilter{}, false, nil
	}
	location := filter.Loc
	currentStart := filter.StartAt.In(location)
	currentEnd := filter.EndAt.In(location)
	var start, end time.Time
	switch mode {
	case "previous", "prev", "yesterday", "day":
		days := naturalDays(currentStart, dateAt(currentEnd.Add(-time.Nanosecond), location))
		start, end = currentStart.AddDate(0, 0, -days), currentStart
	case "last_week", "week", "same_weekday":
		start, end = currentStart.AddDate(0, 0, -7), currentEnd.AddDate(0, 0, -7)
	default:
		return resolvedFilter{}, false, nil
	}
	previous := filter
	previous.StartAt = start
	previous.EndAt = end
	previous.EndDate = dateAt(end.Add(-time.Nanosecond), location)
	return previous, true, nil
}

func localDayBounds(start, end time.Time) (string, string) {
	if !end.After(start) {
		return start.Format(dateLayout), start.Format(dateLayout)
	}
	// 身份表的桶是日期。用 UTC 做日历加法，避免站点的本地午夜因夏令时跳变而落到前一天。
	lastDate := civilDate(end.Add(-time.Nanosecond).In(start.Location()), time.UTC)
	return start.Format(dateLayout), lastDate.AddDate(0, 0, 1).Format(dateLayout)
}

func seriesGrain(filter resolvedFilter, filtered bool) string {
	days := naturalDays(filter.StartAt, filter.EndDate)
	granularity := strings.ToLower(strings.TrimSpace(filter.Granularity))
	if granularity == "" {
		switch {
		case !filtered && days == 1 && filter.ReportType != ReportVisitor:
			granularity = "hour"
		case days <= 60:
			granularity = "day"
		default:
			granularity = "week"
		}
	}
	if filtered && (granularity == "hour" || granularity == "hourly") {
		return "day"
	}
	switch granularity {
	case "hourly":
		return "hour"
	case "daily":
		return "day"
	case "weekly":
		return "week"
	case "monthly":
		return "month"
	}
	return granularity
}

func (s *Store) fillSeries(ctx context.Context, report *Report, r resolvedFilter) error {
	r.ReportType = report.Type
	filters, err := activeDimensionFilters(r.Filter)
	if err != nil {
		return err
	}
	report.Granularity = seriesGrain(r, len(filters) > 0)
	var width int
	switch report.Granularity {
	case "hour":
	case "day":
		width = 1
	case "week":
		width = 7
	case "month":
		width = 30
	default:
		return fmt.Errorf("%w: unsupported granularity %q", ErrInvalidSort, report.Granularity)
	}
	if r.TableView && report.Type != ReportOverview && report.Type != ReportTrend && report.Type != ReportRealtime {
		report.Series = []SeriesPoint{}
		return nil
	}
	report.Series, err = s.loadSeries(ctx, r, report, filters, width)
	return err
}

func (s *Store) loadSeries(ctx context.Context, filter resolvedFilter, report *Report, filters []dimensionFilter, width int) ([]SeriesPoint, error) {
	if width == 0 {
		hourly := func(r resolvedFilter, module string, expected int64) ([]SeriesPoint, error) {
			points, err := s.hourlySeries(ctx, r)
			// 趋势在选定日报来源后单独核对小时覆盖，已落库的桶不能在这里丢失。
			if err != nil || report == nil || report.Type == ReportTrend {
				return points, err
			}
			var pv int64
			for _, point := range points {
				pv += point.PV
			}
			if pv != expected {
				if report.Type == ReportOverview && (s.hllOnly || s.hot != nil) {
					// 概况趋势会在读完小时桶后尝试用 Redis 补齐，不能在这里提前清空。
					return points, nil
				}
				report.markUnavailable(errDetailCoverage.Error(), module)
				return []SeriesPoint{}, nil
			}
			return points, nil
		}
		var pv, comparePV int64
		if report != nil {
			pv, comparePV = report.Summary.PV, report.Summary.ComparePV
		}
		points, err := hourly(filter, "series", pv)
		if err != nil {
			return nil, err
		}
		return s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
			return hourly(r, "series.compare", comparePV)
		})
	}
	load := func(r resolvedFilter) ([]SeriesPoint, error) {
		classify := !s.hllOnly && (cohortSeries(r.ReportType) || width > 1)
		if len(filters) > 1 || naturalDays(r.StartAt, r.EndDate) <= width {
			b, err := s.scopedSummary(ctx, r, r.StartAt, r.EndAt, filters, true)
			if err != nil || b.Coverage.Accuracy == "unavailable" || !b.Coverage.End.After(b.Coverage.Start) {
				return []SeriesPoint{}, err
			}
			return []SeriesPoint{{Start: r.StartAt.UTC(), End: r.EndAt.UTC(), PV: b.PV, UV: b.UV, IP: b.IP, Visits: b.Visits,
				NewVisitors: b.NewVisitors, OldVisitors: b.OldVisitors, Coverage: b.Coverage}}, nil
		}
		buckets, err := s.periodBuckets(ctx, r.SiteID, r.StartAt, r.EndAt, width, filters, classify)
		if err != nil {
			return nil, err
		}
		points := make([]SeriesPoint, 0, len(buckets))
		for _, b := range buckets {
			points = append(points, SeriesPoint{Start: b.start.UTC(), End: b.end.UTC(), PV: b.PV, UV: b.UV, IP: b.IP, Visits: b.Visits, NewVisitors: b.NewVisitors, OldVisitors: b.OldVisitors, Coverage: b.Coverage})
		}
		return points, nil
	}
	points, err := load(filter)
	if err != nil {
		return nil, err
	}
	return s.attachComparisonSeries(ctx, filter, points, load)
}

func (s *Store) attachComparisonSeries(ctx context.Context, filter resolvedFilter, points []SeriesPoint, load func(resolvedFilter) ([]SeriesPoint, error)) ([]SeriesPoint, error) {
	previous, ok, err := comparisonRange(filter)
	if err != nil {
		return nil, err
	}
	if !ok {
		return points, nil
	}
	prevPoints, err := load(previous)
	if err != nil {
		return nil, err
	}
	previousBuckets := comparisonBucketKeys(prevPoints, previous.StartAt, filter.Loc)
	byBucket := make(map[comparisonBucketKey]SeriesPoint, len(prevPoints))
	for i, point := range prevPoints {
		byBucket[previousBuckets[i]] = point
	}
	currentBuckets := comparisonBucketKeys(points, filter.StartAt, filter.Loc)
	for i := range points {
		if value, ok := byBucket[currentBuckets[i]]; ok {
			points[i].ComparePV = value.PV
			points[i].CompareUV = value.UV
			points[i].CompareIP = value.IP
			points[i].CompareVisits = value.Visits
			points[i].CompareCoverage = value.Coverage
		}
	}
	return points, nil
}

type comparisonBucketKey struct {
	day        int
	hour       int
	occurrence int
}

func comparisonBucketKeys(points []SeriesPoint, start time.Time, loc *time.Location) []comparisonBucketKey {
	keys := make([]comparisonBucketKey, len(points))
	startYear, startMonth, startDay := start.In(loc).Date()
	startDate := time.Date(startYear, startMonth, startDay, 0, 0, 0, 0, time.UTC)
	for i, point := range points {
		local := point.Start.In(loc)
		year, month, day := local.Date()
		localDate := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		key := comparisonBucketKey{day: int(localDate.Sub(startDate) / (24 * time.Hour))}
		if point.End.Sub(point.Start) == time.Hour {
			key.hour = local.Hour()
			key.occurrence = localHourOccurrence(point.Start, loc)
		}
		keys[i] = key
	}
	return keys
}

func localHourOccurrence(at time.Time, loc *time.Location) int {
	local := at.In(loc)
	year, month, day := local.Date()
	hour, minute, second := local.Clock()
	wallTime := time.Date(year, month, day, hour, minute, second, local.Nanosecond(), time.UTC)
	offsets := make(map[int]struct{})
	for hours := -48; hours <= 48; hours += 6 {
		_, offset := at.Add(time.Duration(hours) * time.Hour).In(loc).Zone()
		offsets[offset] = struct{}{}
	}
	candidates := make([]time.Time, 0, len(offsets))
	for offset := range offsets {
		candidate := wallTime.Add(-time.Duration(offset) * time.Second)
		candidateLocal := candidate.In(loc)
		if candidateLocal.Year() == year && candidateLocal.Month() == month && candidateLocal.Day() == day &&
			candidateLocal.Hour() == hour && candidateLocal.Minute() == minute &&
			candidateLocal.Second() == second && candidateLocal.Nanosecond() == local.Nanosecond() {
			candidates = append(candidates, candidate)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Before(candidates[j]) })
	for occurrence, candidate := range candidates {
		if candidate.Equal(at) {
			return occurrence
		}
	}
	return 0
}

func (s *Store) hourlySeries(ctx context.Context, filter resolvedFilter) ([]SeriesPoint, error) {
	hours, edges := fullHours(filter.StartAt, filter.EndAt)
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.reader().QueryContext(ctx, `SELECT bucket_hour,pv,uv,ip,visits
		FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?
		ORDER BY bucket_hour LIMIT ?`,
		filter.SiteID, hours.Start, hours.End, MaxReportDays*24+24)
	if err != nil {
		return nil, fmt.Errorf("load hourly series: %w", err)
	}
	defer rows.Close()
	points := make([]SeriesPoint, 0)
	for rows.Next() {
		var start time.Time
		var point SeriesPoint
		if err := rows.Scan(&start, &point.PV, &point.UV, &point.IP, &point.Visits); err != nil {
			return nil, fmt.Errorf("scan hourly series: %w", err)
		}
		point.Start = start.UTC()
		point.End = point.Start.Add(time.Hour)
		point.Coverage = &Coverage{Start: point.Start, End: point.End, State: "partial", Accuracy: "estimated", Reason: "legacy_hour"}
		if !s.hllOnly && applied.Valid && !point.Start.Before(applied.Time) {
			point.Coverage.State, point.Coverage.Accuracy, point.Coverage.Reason = "complete", "exact", ""
		} else {
			point.Coverage.Accuracy, point.Coverage.Reason = "estimated", "hll_estimate"
		}
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	classify := !s.hllOnly && (filter.ReportType == ReportTrend || cohortSeries(filter.ReportType))
	if classify && len(points) > 0 && applied.Valid {
		if err := s.hourlyCohorts(ctx, filter, hours, points); err != nil {
			return nil, err
		}
	}
	if s.hllOnly && filter.ReportType == ReportTrend {
		// 聚合模式没有逐 PV 事实可供拆分跨越本地日界的 UTC 小时。
		return points, nil
	}
	for _, edge := range edges {
		out, err := s.partialSummary(ctx, filter.SiteID, edge.Start.In(filter.Loc), edge.End.In(filter.Loc), nil, classify)
		if err != nil {
			return nil, err
		}
		if out.PV > 0 {
			points = append(points, SeriesPoint{Start: edge.Start.UTC(), End: edge.End.UTC(), PV: out.PV, UV: out.UV, IP: out.IP, Visits: out.Visits,
				NewVisitors: out.NewVisitors, OldVisitors: out.OldVisitors, Coverage: out.Coverage})
		}
	}
	if len(edges) > 0 {
		sort.Slice(points, func(i, j int) bool { return points[i].Start.Before(points[j].Start) })
	}
	return points, nil
}

var dimensionSortColumns = map[string]string{
	"pv": "pv", "uv": "uv", "ip": "ip", "visits": "visits", "key": "dimension_key", "label": "label",
}

func (s *Store) dimensionRows(
	ctx context.Context,
	reportType string,
	filter Filter,
	resolved resolvedFilter,
	total Summary,
	dimensions []string,
	fallbackSort string,
) ([]ReportRow, Summary, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, Summary{}, err
	}
	if len(dimensions) == 0 {
		return []ReportRow{}, Summary{}, nil
	}
	if filter.Metric == "" {
		filter.Metric = fallbackSort
	}
	column, direction, err := normalizeSort(filter, dimensionSortColumns, fallbackSort)
	if err != nil {
		return nil, Summary{}, err
	}

	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return nil, Summary{}, err
	}
	order := column + " " + direction + ",dimension ASC,dimension_key ASC"
	for _, item := range filters {
		if len(dimensions) != 1 || dimensions[0] != item.Dimension {
			out, err := s.jointRows(ctx, resolved, filters, dimensions, order, limit, offset)
			s.formatPathRows(out)
			s.applyRowShares(out, total, filter.Metric)
			return out, total, err
		}
	}
	if len(filters) == 1 && filters[0].encodedTextKey() != "" {
		// 当前维度就是筛选条件；摘要已按标签合并原文和编码键，两种存储模式都只有这一行。
		out := []ReportRow{}
		if offset == 0 && total.PV > 0 {
			f := filters[0]
			row := ReportRow{Dimension: f.Dimension, Key: f.Value, Label: f.Value,
				PV: total.PV, UV: total.UV, IP: total.IP, Visits: total.Visits}
			if total.Coverage != nil {
				row.Accuracy = total.Coverage.Accuracy
			}
			out = append(out, row)
			s.applyRowShares(out, total, filter.Metric)
		}
		return out, total, nil
	}
	if s.hllOnly {
		out, err := s.hllDimensionRows(ctx, resolved, dimensions, filters, column, direction, limit, offset)
		if err != nil {
			return nil, Summary{}, err
		}
		s.formatPathRows(out)
		s.applyRowShares(out, total, filter.Metric)
		return out, total, nil
	}
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return nil, Summary{}, err
	}
	multi := applied.Valid && resolved.StartAt.AddDate(0, 0, 1).Before(resolved.EndAt)
	query, args, err := s.buildRankQuery(ctx, resolved, dimensions, filters, column, order, limit, offset, multi)
	if err != nil {
		return nil, Summary{}, err
	}
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, Summary{}, fmt.Errorf("load %s dimensions: %w", reportType, err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		var row ReportRow
		var label string
		var reconciled bool
		if err := rows.Scan(&row.Dimension, &row.Key, &label, &row.PV, &row.UV, &row.IP, &row.Visits, &reconciled); err != nil {
			return nil, Summary{}, fmt.Errorf("scan %s dimensions: %w", reportType, err)
		}
		row.Label, row.Accuracy = label, "estimated"
		if applied.Valid && !resolved.StartAt.Before(applied.Time) && (reconciled || resolved.StartAt.AddDate(0, 0, 1).Equal(resolved.EndAt)) {
			row.Accuracy = "exact"
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, Summary{}, err
	}
	s.formatPathRows(out)
	s.applyRowShares(out, total, filter.Metric)
	return out, total, nil
}

func (s *Store) hllDimensionRows(ctx context.Context, r resolvedFilter, dimensions []string, filters []dimensionFilter, column, direction string, limit, offset int) ([]ReportRow, error) {
	marks := strings.TrimSuffix(strings.Repeat("?,", len(dimensions)), ",")
	where := "d.site_id=? AND d.bucket_date>=? AND d.bucket_date<? AND d.dimension IN (" + marks + ")"
	args := []any{r.SiteID, r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout)}
	for _, dimension := range dimensions {
		args = append(args, dimension)
	}
	for _, filter := range filters {
		where += " AND d.dimension_hash=UNHEX(SHA2(?,256))"
		args = append(args, filter.Value)
	}
	order := map[string]string{
		"pv": "SUM(d.pv)", "uv": "MAX(d.uv)", "ip": "MAX(d.ip)", "visits": "SUM(d.visits)",
		"dimension_key": "d.dimension_key", "label": "MAX(d.label)", "entry_path": "d.dimension_key",
	}[column]
	if order == "" {
		order = "SUM(d.visits)"
	}
	query := `SELECT d.dimension,d.dimension_key,MAX(d.label),SUM(d.pv),MAX(d.uv),MAX(d.ip),SUM(d.visits),0
		FROM dimension_daily d WHERE ` + where +
		` GROUP BY d.dimension,d.dimension_hash,d.dimension_key ORDER BY ` + order + ` ` + direction +
		`,d.dimension ASC,d.dimension_key ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load HLL dimensions: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0, limit)
	for rows.Next() {
		var row ReportRow
		var reconciled int
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits, &reconciled); err != nil {
			return nil, err
		}
		row.Accuracy = "estimated"
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) buildRankQuery(ctx context.Context, r resolvedFilter, dimensions []string, filters []dimensionFilter, column, order string, limit, offset int, multi bool) (string, []any, error) {
	var small bool
	if multi && len(dimensions) == 1 && len(filters) == 0 && (limit == 0 || column == "uv" || column == "ip") {
		// 只探测日汇总，读到上限即采用大榜算法。并发写入即使改变分组数，也只影响计划选择。
		const maxRows, maxKeys = 512, 16
		err := s.reader().QueryRowContext(ctx, requestedDates+`
			SELECT COUNT(*)<=? AND COUNT(DISTINCT dimension_hash)<=? FROM (
				SELECT d.dimension_hash FROM dates STRAIGHT_JOIN dimension_daily d
					ON d.site_id=? AND d.bucket_date=dates.dt AND d.dimension=? LIMIT ?) sample`,
			r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout), maxRows, maxKeys, r.SiteID, dimensions[0], maxRows+1).Scan(&small)
		if err != nil {
			return "", nil, fmt.Errorf("plan dimension ranking: %w", err)
		}
	}
	query, args := rankQuery(r, dimensions, filters, column, order, limit, offset, multi, small)
	return query, args, nil
}

const rankMemberCounts = ` CROSS JOIN JSON_TABLE((SELECT JSON_ARRAY(COUNT(DISTINCT i.identity_key),COUNT(*))
	FROM dates STRAIGHT_JOIN dimension_identity_days i FORCE INDEX (idx_dimension_identity_lookup) ON i.site_id=? AND i.bucket_date=dates.dt
		AND i.dimension=a.fact_dimension AND i.dimension_hash=a.dimension_hash AND i.kind=?
	), '$' COLUMNS (identities BIGINT PATH '$[0]',member_days BIGINT PATH '$[1]')) `

func rankQuery(r resolvedFilter, dimensions []string, filters []dimensionFilter, column, order string, limit, offset int, multi, small bool) (string, []any) {
	from, until := r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout)
	marks := strings.TrimSuffix(strings.Repeat("?,", len(dimensions)), ",")
	where := "d.site_id=? AND d.bucket_date>=? AND d.bucket_date<? AND d.dimension IN (" + marks + ")"
	args := []any{r.SiteID, from, until}
	for _, dim := range dimensions {
		args = append(args, dim)
	}
	memberFilter := ""
	for _, item := range filters {
		where += " AND d.dimension_hash=UNHEX(SHA2(?,256))"
		memberFilter += " AND i.dimension_hash=UNHEX(SHA2(?,256))"
		args = append(args, item.Value)
	}
	fields := `SELECT d.dimension,d.dimension_key,MAX(d.label) label,SUM(d.pv) pv,SUM(d.visits) visits,
		MAX(d.uv) max_uv,MAX(d.ip) max_ip,SUM(d.uv) visitor_days,SUM(d.ip) ip_days,d.dimension_hash`
	source := "dimension_daily d"
	singleKey := len(dimensions) == 1 && len(filters) > 0
	if small || (multi && singleKey && limit > 0) {
		source = "dates STRAIGHT_JOIN dimension_daily d ON d.bucket_date=dates.dt"
	}
	group := " FROM " + source + " WHERE " + where + " GROUP BY d.dimension,d.dimension_hash,d.dimension_key"
	if !multi {
		query := "SELECT dimension,dimension_key,label,pv,max_uv AS uv,max_ip AS ip,visits,0 AS reconciled FROM (" + fields + group + ") a"
		if limit > 0 {
			query += " ORDER BY " + order + " LIMIT ? OFFSET ?"
			args = append(args, limit, offset)
		}
		return query, args
	}
	daily := fields + `,CONVERT(d.dimension USING ascii) fact_dimension` + group
	if small {
		query := requestedDates + ", daily AS (" + daily + `) SELECT a.dimension,a.dimension_key,a.label,a.pv,
			GREATEST(a.max_uv,v.identities) uv,GREATEST(a.max_ip,p.identities) ip,a.visits,
			(v.member_days=a.visitor_days AND p.member_days=a.ip_days) reconciled FROM daily a` + rankMemberCounts + "v" + rankMemberCounts + "p"
		args = append([]any{from, until}, args...)
		args = append(args, r.SiteID, "v", r.SiteID, "i")
		if limit > 0 {
			query += " ORDER BY " + order + " LIMIT ? OFFSET ?"
			args = append(args, limit, offset)
		}
		return query, args
	}
	members := " FROM dimension_identity_days i FORCE INDEX (idx_dimension_identity_lookup) WHERE i.site_id=? AND i.bucket_date>=? AND i.bucket_date<? AND i.dimension IN (" + marks + ")" + memberFilter
	pageKeys := singleKey || len(dimensions) > 1
	if len(dimensions) == 1 {
		switch dimensions[0] {
		case "page", "host", "source_domain", "source_path", "search_keyword":
			pageKeys = true
		}
	}
	if limit > 0 && pageKeys {
		// 页面等高基数维度和混合榜只核对当页成员。一次索引探测同时返回去重数和成员日数。
		const counts = rankMemberCounts
		prefix := requestedDates + ", daily AS (" + daily + ")"
		pageArgs := append([]any{from, until}, args...)
		candidates := "SELECT d.* FROM daily d"
		scoreFirst := !singleKey && (column == "uv" || column == "ip")
		if scoreFirst {
			// 先给全部键计算排序指标。旧键以日最大值参与排名，另一类成员只在分页后核对。
			kind := "v"
			if column == "ip" {
				kind = "i"
			}
			prefix += ", scores AS (SELECT i.dimension,i.dimension_hash,COUNT(DISTINCT i.identity_key) identities,COUNT(*) member_days" +
				members + " AND i.kind=? GROUP BY i.dimension,i.dimension_hash ORDER BY NULL)"
			pageArgs = append(pageArgs, args...)
			pageArgs = append(pageArgs, kind)
			candidates = "SELECT d.*,GREATEST(d.max_" + column + ",COALESCE(s.identities,0)) " + column + ",COALESCE(s.member_days,0) sort_days" +
				" FROM daily d LEFT JOIN scores s ON s.dimension=d.fact_dimension AND s.dimension_hash=d.dimension_hash"
		}
		if !singleKey {
			candidates += " ORDER BY " + order
		}
		pageArgs = append(pageArgs, limit, offset)
		joins := ""
		memberCounts := func(metric, kind string) (unique, days string) {
			if scoreFirst && column == metric {
				return "a." + metric, "a.sort_days"
			}
			alias := metric + "_members"
			joins += counts + alias
			pageArgs = append(pageArgs, r.SiteID, kind)
			return "GREATEST(a.max_" + metric + "," + alias + ".identities)", alias + ".member_days"
		}
		uv, vDays := memberCounts("uv", "v")
		ip, iDays := memberCounts("ip", "i")
		query := prefix + ", candidates AS (" + candidates + " LIMIT ? OFFSET ?) " +
			"SELECT a.dimension,a.dimension_key,a.label,a.pv," + uv + " uv," + ip + " ip,a.visits,(" +
			vDays + "=a.visitor_days AND " + iDays + "=a.ip_days) reconciled FROM candidates a" + joins + " ORDER BY " + order
		return query, pageArgs
	}
	// 对同一维度键和身份先合并跨日重复记录。保留成员出现的天数，用于与日汇总核对覆盖情况。
	query := "WITH candidates AS (" + daily + `), identities AS (
			SELECT i.dimension,i.dimension_hash,i.kind,COUNT(*) member_days` + members + `
			GROUP BY i.dimension,i.dimension_hash,i.kind,i.identity_key ORDER BY NULL), memberships AS (
			SELECT dimension,dimension_hash,SUM(kind='v') uv,SUM(kind='i') ip,
				SUM(IF(kind='v',member_days,0)) visitor_days,SUM(IF(kind='i',member_days,0)) ip_days
			FROM identities GROUP BY dimension,dimension_hash ORDER BY NULL)
			SELECT a.dimension,a.dimension_key,a.label,a.pv,GREATEST(a.max_uv,COALESCE(m.uv,0)) uv,
			GREATEST(a.max_ip,COALESCE(m.ip,0)) ip,a.visits,
			(COALESCE(m.visitor_days,0)=a.visitor_days AND COALESCE(m.ip_days,0)=a.ip_days) reconciled
			FROM candidates a LEFT JOIN memberships m ON m.dimension=a.fact_dimension AND m.dimension_hash=a.dimension_hash`
	args = append(args, args...)
	if limit > 0 {
		query += " ORDER BY " + order + " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	}
	return query, args
}

func (s *Store) applyRowShares(rows []ReportRow, total Summary, metric string) {
	var denominator int64
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "pv":
		denominator = total.PV
	case "uv":
		denominator = total.UV
	case "ip":
		denominator = total.IP
	default:
		denominator = total.Visits
	}
	for i := range rows {
		switch strings.ToLower(strings.TrimSpace(metric)) {
		case "pv":
			rows[i].Share = share(rows[i].PV, denominator)
		case "uv":
			rows[i].Share = share(rows[i].UV, denominator)
		case "ip":
			rows[i].Share = share(rows[i].IP, denominator)
		default:
			rows[i].Share = share(rows[i].Visits, denominator)
		}
	}
}

func (s *Store) reportSourceRows(ctx context.Context, filter Filter, resolved resolvedFilter, report *Report) ([]ReportRow, error) {
	dimension := strings.TrimSpace(filter.Dimension)
	if dimension == "" {
		switch filter.ReportType {
		case ReportEngine:
			dimension = "search_engine"
		case ReportKeyword:
			dimension = "search_keyword"
		case ReportExternal:
			dimension = "source_domain"
		case ReportInternal:
			dimension = "source_path"
		default:
			dimension = "source_type"
		}
	}
	if filter.ReportType == ReportEngine || filter.ReportType == ReportKeyword {
		dimension = reportDimension(filter.ReportType)
	}
	if filter.ReportType == ReportExternal {
		dimension = "source_domain"
	}
	if filter.ReportType == ReportInternal {
		dimension = "source_path"
	}
	allowed := map[string]bool{
		"source_type": true, "search_engine": true, "search_keyword": true,
		"source_domain": true, "source_path": true, "host": true,
	}
	if !allowed[dimension] {
		return nil, fmt.Errorf("%w: unsupported source dimension %q", ErrInvalidSort, dimension)
	}
	if dimension != "source_type" {
		filter.Dimension = dimension
	}
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportSource
	}
	total := report.Summary
	if dimension == "search_engine" {
		filters, err := activeDimensionFilters(filter)
		if err != nil {
			return nil, err
		}
		// 有筛选条件时，联合维度查询会自行核验并读取明细。
		if len(filters) == 0 && !s.hllOnly {
			return s.searchEngineRows(ctx, filter, resolved, report)
		}
	}
	rows, _, err := s.dimensionRows(ctx, reportType, filter, resolved, total, []string{dimension}, "visits")
	if err != nil {
		return nil, err
	}
	if dimension == "source_type" {
		for i := range rows {
			rows[i].Key = normalizeSourceType(rows[i].Key)
			rows[i].Label = sourceTypeLabel(rows[i].Key)
		}
	}
	return rows, nil
}

func (s *Store) formatPathRows(rows []ReportRow) {
	for i := range rows {
		switch rows[i].Dimension {
		case "host", "source_domain":
			rows[i].Key = s.absoluteHostKey(rows[i].Key)
			rows[i].Label = rows[i].Key
		case "page", "source_path":
			rows[i].Key = stripURLQuery(fullPageURL(rows[i].Key, s.urlBase))
			if rows[i].Dimension == "source_path" {
				rows[i].Label = rows[i].Key
			}
		}
	}
}

func normalizeSourceType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "search":
		return "search"
	case "external":
		return "external"
	case "internal":
		return "internal"
	case "direct", "":
		return "direct"
	default:
		return "unknown"
	}
}

func sourceTypeLabel(raw string) string {
	switch raw {
	case "search":
		return "搜索引擎"
	case "external":
		return "外部链接"
	case "internal":
		return "站内跳转"
	case "direct":
		return "直接访问"
	default:
		return "未知"
	}
}

func transitionKey(previousPath, path string) string {
	return strings.TrimSpace(previousPath) + "\x00" + strings.TrimSpace(path)
}

func transitionLabel(previousPath, path string) string {
	if previousPath == "" {
		return path
	}
	return previousPath + " -> " + path
}

func reportDimension(reportType string) string {
	switch reportType {
	case ReportEngine:
		return "search_engine"
	case ReportKeyword:
		return "search_keyword"
	case ReportExternal:
		return "source_domain"
	case ReportInternal:
		return "source_path"
	case ReportPage, ReportLanding, ReportJourney, ReportPath:
		return "page"
	case ReportDomain:
		return "host"
	case ReportRegion:
		return "region"
	default:
		return ""
	}
}

func (s *Store) landingRows(ctx context.Context, filter Filter, resolved resolvedFilter) ([]ReportRow, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, err
	}
	column, direction, err := normalizeSort(filter, map[string]string{
		"pv": "pv", "uv": "uv", "ip": "ip", "visits": "visits", "key": "entry_path", "label": "entry_path",
	}, "visits")
	if err != nil {
		return nil, err
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return nil, err
	}
	// 入口路径汇总没有设备等交叉维度；筛选页必须使用下方经覆盖核验的入口明细。
	if s.hllOnly && len(filters) == 0 {
		out, err := s.hllDimensionRows(ctx, resolved, []string{"entry_path"}, nil, column, direction, limit, offset)
		if err != nil {
			return nil, err
		}
		s.formatPathRows(out)
		return out, nil
	}
	query := `SELECT s.entry_path,COUNT(*) visits,COUNT(DISTINCT s.visitor_key) uv,COUNT(DISTINCT NULLIF(s.ip_hash,'')) ip,
		COALESCE(SUM(s.page_views),0) pv`
	args := []any{filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, resolved, resolved.StartAt, resolved.EndAt); err != nil {
			return nil, err
		}
		where, hitArgs, err := detailWhere(filter.SiteID, resolved.StartAt, resolved.EndAt, filters)
		if err != nil {
			return nil, err
		}
		query += detailJoins + where + " AND " + detailEntry
		args = hitArgs
	} else {
		query += " FROM sessions s WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0"
	}
	query += " GROUP BY s.entry_path ORDER BY " + column + " " + direction + ",s.entry_path ASC LIMIT ? OFFSET ?"
	rows, err := s.reader().QueryContext(ctx, query, append(args, limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("load landing rows: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Label, &row.Visits, &row.UV, &row.IP, &row.PV); err != nil {
			return nil, fmt.Errorf("scan landing rows: %w", err)
		}
		row.Key = stripURLQuery(fullPageURL(row.Label, s.urlBase))
		row.Label = row.Key
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// trend 是趋势报表的内部实现。
func (s *Store) trend(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, true)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report, err := s.trendPeriod(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Compare = strings.TrimSpace(filter.Compare)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = trendReportColumns
	report.Series, err = s.attachComparisonSeries(ctx, resolved, report.Series, func(previous resolvedFilter) ([]SeriesPoint, error) {
		previous.Granularity = report.Granularity
		baseline, err := s.trendPeriod(ctx, previous)
		if err != nil {
			return nil, err
		}
		b := baseline.Summary
		report.Summary.ComparePV, report.Summary.CompareUV = b.PV, b.UV
		report.Summary.CompareIP, report.Summary.CompareVisits = b.IP, b.Visits
		report.Summary.CompareBounceRate, report.Summary.CompareAvgDuration = b.BounceRate, b.AvgDuration
		report.Summary.CompareCoverage = b.Coverage
		for _, module := range []string{"summary", "series"} {
			if reason := baseline.Unavailable[module]; reason != "" {
				report.markUnavailable(reason, module+".compare")
			}
		}
		for _, warning := range baseline.Warnings {
			report.Warnings = append(report.Warnings, "对比周期："+warning)
		}
		return baseline.Series, nil
	})
	if err != nil {
		return Report{}, err
	}
	report.Rows = make([]ReportRow, 0, len(report.Series))
	metric := strings.ToLower(strings.TrimSpace(filter.Metric))
	compareEnabled := strings.TrimSpace(filter.Compare) != ""
	for _, point := range report.Series {
		label := formatTrendBucket(point.Start, point.End, resolved.Loc)
		report.Rows = append(report.Rows, ReportRow{
			Rank: len(report.Rows) + 1, Key: label, Label: label,
			PV: point.PV, UV: point.UV, IP: point.IP, Visits: point.Visits,
			ChangePct: func() float64 {
				if !compareEnabled || report.Unavailable["series.compare"] != "" || point.CompareCoverage == nil {
					return 0
				}
				return metricChangePercent(point, metric)
			}(),
		})
	}
	return report, nil
}

func metricChangePercent(point SeriesPoint, metric string) float64 {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "uv":
		return percentChange(point.UV, point.CompareUV)
	case "ip":
		return percentChange(point.IP, point.CompareIP)
	case "visits":
		return percentChange(point.Visits, point.CompareVisits)
	default:
		return percentChange(point.PV, point.ComparePV)
	}
}

func formatTrendBucket(start, end time.Time, loc *time.Location) string {
	start = start.In(loc)
	if end.Sub(start) >= 20*time.Hour {
		return start.Format("2006-01-02")
	}
	return start.Format("15:04") + " - " + end.In(loc).Format("15:04")
}

func percentChange(current, previous int64) float64 {
	if previous == 0 {
		if current == 0 {
			return 0
		}
		return 100
	}
	return round2(float64(current-previous) / float64(previous) * 100)
}

// Realtime 返回有界的活动明细表和摘要。它刻意避免无界扫描，并使用会话时间索引。
func (s *Store) Realtime(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotRealtimeReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportRealtime, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	filters, err := realtimeFilters(filter, time.Time{})
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	liveEnd := resolved.Now
	if liveEnd.Before(resolved.StartAt) {
		liveEnd = resolved.StartAt
	}
	if liveEnd.After(resolved.EndAt) {
		liveEnd = resolved.EndAt
	}
	window := normalizeRealtimeWindow(filter.Window)
	liveStart := liveEnd.Add(-time.Duration(window) * time.Minute)
	if liveStart.Before(resolved.StartAt) {
		liveStart = resolved.StartAt
	}
	ip, err := validateIPReportFilter(filter.IP)
	if err != nil {
		return Report{}, err
	}
	cutoff, err := s.ipAddressCutoff(ctx, filter.SiteID)
	if err != nil {
		return Report{}, err
	}
	sqlStart, sqlEnd := sqlTimeBound(liveStart), sqlTimeBound(liveEnd)
	address, sessions, hits := realtimeAddressConditions(Range{Start: sqlStart, End: sqlEnd}, cutoff, ip, filters)
	report.Summary, report.Series, err = s.realtimeTraffic(ctx, filter.SiteID, liveStart, liveEnd, hits)
	if err != nil {
		return Report{}, err
	}
	report.Coverage = Coverage{Start: liveStart, End: liveEnd, State: "complete", Accuracy: "exact"}
	report.Window = window
	report.Columns = realtimeColumns
	totalRows, err := s.realtimeSessionCount(ctx, filter.SiteID, sqlStart, sqlEnd, sessions)
	if err != nil {
		return Report{}, err
	}
	report.TotalRows = &totalRows
	query := `SELECT STRAIGHT_JOIN s.id,s.last_seen_at,s.started_at,s.entry_path,COALESCE(s.exit_path,''),s.page_views,
		IF(s.ended_at IS NULL AND s.duration_ms=0,NULL,s.duration_ms*0.001),` + sessionReportHost + `,
		s.country,s.region,s.city,s.isp,s.os,s.browser,s.device,s.user_agent,
		v.first_valid_at,
		(SELECT prev.last_seen_at FROM sessions prev
			WHERE prev.site_id=s.site_id AND prev.visitor_key=s.visitor_key AND prev.is_robot=0
			AND (prev.started_at<s.started_at OR (prev.started_at=s.started_at AND prev.id<s.id))
			ORDER BY prev.started_at DESC,prev.id DESC LIMIT 1),
		s.visitor_key,
		CASE WHEN v.first_valid_at IS NULL THEN 'unknown' WHEN v.first_valid_at>=s.started_at THEN 'new' ELSE 'old' END,
		v.first_source_type,v.first_source_domain,v.first_referrer,
		s.entry_search_keyword,s.entry_source_domain,s.entry_source_type,COALESCE(NULLIF(s.entry_referrer,''),s.source_domain),
		` + address.SQL + realtimeSessionWindow
	args := append([]any(nil), address.Args...)
	args = append(args, filter.SiteID, sqlStart, sqlEnd)
	query += realtimeWhere(sessions)
	query += ` ORDER BY s.last_seen_at DESC,s.id DESC LIMIT ? OFFSET ?`
	args = append(args, realtimeArgs(sessions)...)
	args = append(args, limit, offset)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load realtime rows: %w", err)
	}
	defer rows.Close()
	contexts := make([]sessionVisitContext, 0, limit)
	for rows.Next() {
		var row ReportRow
		var lastSeen, started time.Time
		var sessionID int64
		var visitorKey, userAgent string
		var firstSeen, previousSeen sql.NullTime
		var firstSourceType, firstSourceDomain, firstReferrer sql.NullString
		var keyword, sourceDomain, sourceType, referrer, ipAddress string
		if err := rows.Scan(&sessionID, &lastSeen, &started, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&row.Duration, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
			&row.OS, &row.Browser, &row.Device, &userAgent, &firstSeen, &previousSeen, &visitorKey,
			&row.VisitorType, &firstSourceType, &firstSourceDomain, &firstReferrer,
			&keyword, &sourceDomain, &sourceType, &referrer, &ipAddress); err != nil {
			return Report{}, fmt.Errorf("scan realtime rows: %w", err)
		}
		row.UserAgent = userAgent
		if firstSeen.Valid {
			row.FirstSeenAt = firstSeen.Time.In(resolved.Loc).Format(time.RFC3339)
		}
		if previousSeen.Valid {
			row.PreviousSeenAt = previousSeen.Time.In(resolved.Loc).Format(time.RFC3339)
		}
		row.FirstSourceType = firstSourceType.String
		row.FirstSourceDomain = firstSourceDomain.String
		row.FirstReferrer = firstReferrer.String
		row.Keyword = keyword
		row.Referrer = referrer
		s.formatSessionURLs(&row)
		row.IPDisplay = normalizeIPDisplay(ipAddress)
		if sourceType == "search" {
			row.Dimension = sourceType
		}
		row.SourceType = sourceType
		row.SourceDomain = sourceDomain
		row.Key = fmt.Sprintf("%d", sessionID)
		row.StartedAt = started.In(resolved.Loc).Format(time.RFC3339)
		row.EndedAt = lastSeen.In(resolved.Loc).Format(time.RFC3339)
		row.Label = row.EntryPath
		row.PV = row.PageViews
		row.UV = 1
		row.IP = 1
		row.Visits = 1
		report.Rows = append(report.Rows, row)
		contexts = append(contexts, sessionVisitContext{sessionID: sessionID, visitorKey: visitorKey, startedAt: started})
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	if err := rows.Close(); err != nil {
		return Report{}, err
	}
	visitNumbers, err := s.loadDailyVisitNumbers(ctx, filter.SiteID, resolved.Loc, contexts)
	if err != nil {
		return Report{}, err
	}
	for i := range contexts {
		report.Rows[i].TodayVisitNumber = visitNumbers[contexts[i].sessionID]
	}
	return report, nil
}

// Visits 使用稳定游标返回历史会话，游标基于最近一次服务端接收的活动和数据库 ID。
// 这种方式可避免偏移量扫描和计数查询。
func (s *Store) Visits(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && (s.hot != nil || s.hllOnly) {
		return s.hotVisitsReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	if filter.IP != "" {
		return Report{}, fmt.Errorf("%w: historical sessions do not support IP lookups", ErrInvalidFilter)
	}
	filters, err := realtimeFilters(filter, resolved.StartAt)
	if err != nil {
		return Report{}, err
	}
	p, err := parseDetailPage(ReportVisits, filter)
	if err != nil {
		return Report{}, err
	}
	limit := p.limit
	boundary, cursorArgs, err := p.sqlBoundary("s.last_seen_at")
	if err != nil {
		return Report{}, err
	}
	if p.seek {
		var release func()
		s, release, err = s.readSnapshot(ctx)
		if err != nil {
			return Report{}, err
		}
		defer release()
	}

	report := s.newReport(ReportVisits, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = visitsColumns
	report.Rows = make([]ReportRow, 0, limit)
	query := `SELECT s.id,s.started_at,s.last_seen_at,s.entry_path,COALESCE(s.exit_path,''),s.page_views,
		IF(s.ended_at IS NULL AND s.duration_ms=0,NULL,s.duration_ms*0.001),` + sessionReportHost + `,
		s.country,s.region,s.city,s.isp,s.os,s.browser,s.device,s.user_agent,
		v.first_valid_at,
		(SELECT prev.last_seen_at FROM sessions prev
			WHERE prev.site_id=s.site_id AND prev.visitor_key=s.visitor_key AND prev.is_robot=0
			AND (prev.started_at<s.started_at OR (prev.started_at=s.started_at AND prev.id<s.id))
			ORDER BY prev.started_at DESC,prev.id DESC LIMIT 1),
		s.visitor_key,
		CASE WHEN v.first_valid_at IS NULL THEN 'unknown' WHEN v.first_valid_at>=s.started_at THEN 'new' ELSE 'old' END,
		v.first_source_type,v.first_source_domain,v.first_referrer,
		s.entry_search_keyword,s.entry_source_domain,s.entry_source_type,COALESCE(NULLIF(s.entry_referrer,''),s.source_domain)
		FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0`
	args := []any{filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	query += boundary
	args = append(args, cursorArgs...)
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	query += ` ORDER BY s.last_seen_at DESC,s.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit+1, p.skip())
	rows, err := s.reader().QueryContext(ctx, p.boundSQL(query), args...)
	if err != nil {
		return Report{}, fmt.Errorf("load visit rows: %w", p.checkSQL(ctx, s, err))
	}
	defer rows.Close()
	var lastSeenAt time.Time
	var lastID int64
	contexts := make([]sessionVisitContext, 0, limit)
	for rows.Next() {
		if len(report.Rows) == limit {
			report.NextCursor = encodeVisitCursor(lastSeenAt, lastID)
			break
		}
		var row ReportRow
		var lastSeen, started time.Time
		var sessionID int64
		var visitorKey, userAgent string
		var firstSeen, previousSeen sql.NullTime
		var firstSourceType, firstSourceDomain, firstReferrer sql.NullString

		if err := rows.Scan(&sessionID, &started, &lastSeen, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&row.Duration, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
			&row.OS, &row.Browser, &row.Device, &userAgent, &firstSeen, &previousSeen, &visitorKey,
			&row.VisitorType, &firstSourceType, &firstSourceDomain, &firstReferrer, &row.Keyword,
			&row.SourceDomain, &row.SourceType, &row.Referrer); err != nil {
			return Report{}, fmt.Errorf("scan visit rows: %w", err)
		}
		row.UserAgent = userAgent
		if firstSeen.Valid {
			row.FirstSeenAt = firstSeen.Time.In(resolved.Loc).Format(time.RFC3339Nano)
		}
		if previousSeen.Valid {
			row.PreviousSeenAt = previousSeen.Time.In(resolved.Loc).Format(time.RFC3339Nano)
		}
		row.FirstSourceType = firstSourceType.String
		row.FirstSourceDomain = firstSourceDomain.String
		row.FirstReferrer = firstReferrer.String
		lastSeenAt, lastID = lastSeen, sessionID
		if len(report.Rows) == 0 {
			report.CurrentCursor = p.current(ReportVisits, encodeVisitCursor(lastSeen, sessionID))
		}
		s.formatSessionURLs(&row)
		row.Key = strconv.FormatInt(sessionID, 10)
		row.StartedAt = started.In(resolved.Loc).Format(time.RFC3339Nano)
		row.EndedAt = lastSeen.In(resolved.Loc).Format(time.RFC3339Nano)
		row.Label = row.EntryPath
		row.PV = row.PageViews
		row.UV = 1
		row.IP = 1
		row.Visits = 1
		report.Rows = append(report.Rows, row)
		contexts = append(contexts, sessionVisitContext{sessionID: sessionID, visitorKey: visitorKey, startedAt: started})
	}
	if err := rows.Err(); err != nil {
		return Report{}, p.checkSQL(ctx, s, err)
	}
	if err := p.checkSQL(ctx, s, rows.Close()); err != nil {
		return Report{}, err
	}
	visitNumbers, err := s.loadDailyVisitNumbers(ctx, filter.SiteID, resolved.Loc, contexts)
	if err != nil {
		return Report{}, err
	}
	for i := range contexts {
		report.Rows[i].TodayVisitNumber = visitNumbers[contexts[i].sessionID]
	}
	return report, nil
}

func (s *Store) formatSessionURLs(row *ReportRow) {
	row.Host = s.absoluteHostKey(row.Host)
	base := row.Host
	if base == "" {
		base = s.urlBase
	}
	row.EntryPath = fullPageURL(row.EntryPath, base)
	row.ExitPath = fullPageURL(row.ExitPath, base)
}

func (s *Store) loadDailyVisitNumbers(ctx context.Context, siteID int64, loc *time.Location, visits []sessionVisitContext) (map[int64]int64, error) {
	numbers := make(map[int64]int64, len(visits))
	if len(visits) == 0 {
		return numbers, nil
	}
	var query strings.Builder
	query.WriteString(`SELECT target.session_id,COUNT(day_session.id)
		FROM (`)
	args := make([]any, 0, len(visits)*5)
	for i, visit := range visits {
		if i > 0 {
			query.WriteString(` UNION ALL `)
		}
		dayStart, dayEnd := localVisitDayBounds(visit.startedAt, loc)
		query.WriteString(`SELECT ? AS session_id,? AS visitor_key,? AS day_start,? AS day_end,? AS started_at`)
		args = append(args, visit.sessionID, visit.visitorKey, dayStart.UTC(), dayEnd.UTC(), visit.startedAt.UTC())
	}
	query.WriteString(`) target
		JOIN sessions day_session ON day_session.site_id=?
			AND day_session.visitor_key=target.visitor_key AND day_session.is_robot=0
			AND day_session.started_at>=target.day_start AND day_session.started_at<target.day_end
			AND (day_session.started_at<target.started_at OR
				(day_session.started_at=target.started_at AND day_session.id<=target.session_id))
		GROUP BY target.session_id`)
	args = append(args, siteID)
	rows, err := s.reader().QueryContext(ctx, query.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("load daily visit numbers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID, number int64
		if err := rows.Scan(&sessionID, &number); err != nil {
			return nil, fmt.Errorf("scan daily visit number: %w", err)
		}
		numbers[sessionID] = number
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return numbers, nil
}

func localVisitDayBounds(startedAt time.Time, loc *time.Location) (time.Time, time.Time) {
	local := startedAt.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

func normalizeIPDisplay(value string) string {
	address, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return address.Unmap().String()
}

func encodeVisitCursor(activityAt time.Time, sessionID int64) string {
	value := activityAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(sessionID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeVisitCursor(cursor string) (time.Time, int64, error) {
	if len(cursor) > 512 {
		return time.Time{}, 0, fmt.Errorf("%w: cursor is too long", ErrInvalidFilter)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor", ErrInvalidFilter)
	}
	timeValue, idValue, ok := strings.Cut(string(decoded), "|")
	if !ok {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor", ErrInvalidFilter)
	}
	activityAt, err := time.Parse(time.RFC3339Nano, timeValue)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor time", ErrInvalidFilter)
	}
	sessionID, err := strconv.ParseInt(idValue, 10, 64)
	if err != nil || sessionID <= 0 {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor ID", ErrInvalidFilter)
	}
	return activityAt.UTC(), sessionID, nil
}

func normalizeRealtimeWindow(window int) int {
	switch window {
	case 1, 5, 10, 30:
		return window
	default:
		return 5
	}
}

type realtimeFilter struct {
	SQL  string
	Args []any
}

func realtimeFilters(filter Filter, earliestStart time.Time) ([]realtimeFilter, error) {
	filters := make([]realtimeFilter, 0, 9)
	add := func(sql, value string, max int, literal bool) error {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil
		}
		if len(value) > max {
			return fmt.Errorf("%w: realtime filter is too long", ErrInvalidFilter)
		}
		if strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("%w: realtime filter contains NUL", ErrInvalidFilter)
		}
		if !literal {
			value = "%" + escapeLike(value) + "%"
		}
		filters = append(filters, realtimeFilter{SQL: sql, Args: []any{value}})
		return nil
	}
	hostFilter := strings.TrimSpace(filter.Host)
	if hostFilter != "" {
		hostFilter = strings.TrimPrefix(strings.TrimPrefix(hostFilter, "https://"), "http://")
		hostFilter = strings.Split(hostFilter, "/")[0]
	}
	if err := add("s.host LIKE ?", hostFilter, 255, false); err != nil {
		return nil, err
	}
	visitorType := strings.ToLower(strings.TrimSpace(filter.VisitorType))
	if alias := strings.ToLower(strings.TrimSpace(filter.Visitor)); alias != "" {
		if visitorType != "" && visitorType != alias {
			return nil, fmt.Errorf("%w: conflicting visitor types", ErrInvalidFilter)
		}
		visitorType = alias
	}
	switch visitorType {
	case "new":
		condition := realtimeFilter{SQL: "v.first_valid_at>=s.started_at"}
		if !earliestStart.IsZero() {
			// 历史列表按会话开始日期筛选；实时会话可能在窗口开始前就已建立。
			condition.SQL += " AND v.first_valid_at>=?"
			condition.Args = []any{earliestStart.UTC()}
		}
		filters = append(filters, condition)
	case "old":
		filters = append(filters, realtimeFilter{SQL: "v.first_valid_at<s.started_at"})
	case "":
	default:
		return nil, fmt.Errorf("%w: invalid visitor_type", ErrInvalidFilter)
	}
	if err := add("s.browser LIKE ?", filter.Browser, 64, false); err != nil {
		return nil, err
	}
	if err := add("s.os LIKE ?", filter.OS, 64, false); err != nil {
		return nil, err
	}
	if err := add("s.device = ?", filter.Device, 64, true); err != nil {
		return nil, err
	}
	if err := add("s.entry_search_keyword LIKE ?", filter.Keyword, 255, false); err != nil {
		return nil, err
	}
	switch source := strings.TrimSpace(filter.Source); source {
	case "search", "direct", "internal", "external", "unknown":
		filters = append(filters, realtimeFilter{SQL: "s.entry_source_type = ?", Args: []any{source}})
	default:
		if err := add("CASE s.entry_source_type WHEN 'search' THEN '搜索引擎' WHEN 'direct' THEN '直接访问' ELSE COALESCE(NULLIF(s.entry_referrer,''),s.source_domain) END LIKE ?", source, 2048, false); err != nil {
			return nil, err
		}
	}
	entryPath := strings.TrimSpace(filter.EntryPath)
	if entryPath != "" {
		entryPath = strings.TrimSpace(filter.EntryPath)
		if len(entryPath) > 2048 {
			return nil, fmt.Errorf("%w: realtime filter is too long", ErrInvalidFilter)
		}
		if strings.ContainsRune(entryPath, '\x00') {
			return nil, fmt.Errorf("%w: realtime filter contains NUL", ErrInvalidFilter)
		}
		entryPath = escapeLike(entryPath)
		filters = append(filters, realtimeFilter{SQL: "s.entry_path LIKE ?", Args: []any{"%" + entryPath + "%"}})
	}
	if err := add(strings.ReplaceAll(detailRegion, "p.", "s.")+"=BINARY ?", filter.Region, 255, true); err != nil {
		return nil, err
	}
	return filters, nil
}

func realtimeWhere(filters []realtimeFilter) string {
	var query strings.Builder
	for _, item := range filters {
		query.WriteString(" AND ")
		query.WriteString(item.SQL)
	}
	return query.String()
}

func realtimeArgs(filters []realtimeFilter) []any {
	args := make([]any, 0, len(filters))
	for _, item := range filters {
		args = append(args, item.Args...)
	}
	return args
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

// Go 的纳秒时间参数可能令 MariaDB 只使用 site_id 索引前缀。只转换参数，保留时间列的范围扫描。
const realtimeSessionWindow = `
	FROM sessions s FORCE INDEX (idx_sessions_site_last_seen)
	LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
	WHERE s.site_id=? AND s.last_seen_at>=CAST(? AS DATETIME(6)) AND s.last_seen_at<CAST(? AS DATETIME(6))
	AND s.is_robot=0`

func (s *Store) realtimeSessionCount(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) (int64, error) {
	query := `SELECT STRAIGHT_JOIN COUNT(*)` + realtimeSessionWindow
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	var total int64
	if err := s.reader().QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count realtime sessions: %w", err)
	}
	return total, nil
}

func (s *Store) realtimeTraffic(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) (Summary, []SeriesPoint, error) {
	bucket := time.Minute
	query := `SELECT
		DATE_FORMAT(p.event_time,'%Y-%m-%d %H:%i:00') minute_bucket,
		COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT NULLIF(p.ip_hash,'')),COUNT(DISTINCT s.id)
		FROM page_views p FORCE INDEX (idx_page_views_site_time)
		STRAIGHT_JOIN sessions s FORCE INDEX (PRIMARY) ON s.site_id=p.site_id AND s.id=p.session_id
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE p.site_id=? AND p.event_time>=CAST(? AS DATETIME(6)) AND p.event_time<CAST(? AS DATETIME(6)) AND p.is_robot=0`
	args := []any{siteID, sqlTimeBound(start), sqlTimeBound(end)}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	query += ` GROUP BY minute_bucket WITH ROLLUP`
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Summary{}, nil, fmt.Errorf("load realtime traffic: %w", err)
	}
	defer rows.Close()
	var summary Summary
	actual := make(map[string]SeriesPoint)
	for rows.Next() {
		var minute sql.NullString
		var point SeriesPoint
		if err := rows.Scan(&minute, &point.PV, &point.UV, &point.IP, &point.Visits); err != nil {
			return Summary{}, nil, err
		}
		if minute.Valid {
			actual[minute.String] = point
		} else {
			summary = Summary{PV: point.PV, UV: point.UV, IP: point.IP, Visits: point.Visits}
		}
	}
	if err := rows.Err(); err != nil {
		return Summary{}, nil, err
	}
	points := make([]SeriesPoint, 0, int(end.Sub(start)/bucket)+1)
	cursor := start.UTC().Truncate(time.Minute)
	for cursor.Before(end) {
		key := cursor.Format("2006-01-02 15:04:00")
		point := actual[key]
		point.Start = cursor
		point.End = cursor.Add(bucket)
		points = append(points, point)
		cursor = cursor.Add(bucket)
	}
	return summary, points, nil
}

// Region 返回由 dimension_daily 支撑的地理位置和运营商数据行。
func (s *Store) Region(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportRegion, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	dimension := strings.TrimSpace(filter.Dimension)
	if dimension == "" {
		dimension = "region"
	}
	if dimension != "region" && dimension != "city" && dimension != "isp" {
		return Report{}, fmt.Errorf("%w: unsupported region dimension %q", ErrInvalidSort, dimension)
	}
	report.Rows, _, err = s.dimensionRows(ctx, ReportRegion, filter, resolved, report.Summary, []string{dimension}, "pv")
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Journey 使用页面浏览数据展示有界的页面间跳转次数。
// 这是路径报表，不是完整会话回放或无界序列导出。
func (s *Store) Journey(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotJourneyReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	reportType := ReportJourney
	if filter.ReportType == ReportPath {
		reportType = ReportPath
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	where, args, err := detailWhere(filter.SiteID, resolved.StartAt, resolved.EndAt, filters)
	if err != nil {
		return Report{}, err
	}
	var query string
	if len(filters) == 0 {
		// 窗口内按会话一次定位前页；仅每个会话的首条记录需要检查窗口开始之前的历史。
		query = `WITH timeline AS (
			SELECT p.id,p.site_id,p.session_id,LAG(p.id) OVER (PARTITION BY p.site_id,p.session_id ORDER BY p.event_time,p.id) previous_id
			FROM page_views p` + where + `)
			SELECT COALESCE(prev.path,''),p.path,COUNT(*) FROM timeline t JOIN page_views p ON p.id=t.id AND p.site_id=t.site_id
			LEFT JOIN page_views prev ON prev.id=COALESCE(t.previous_id,(
				SELECT p2.id FROM page_views p2 WHERE p2.site_id=? AND p2.session_id=t.session_id
				AND p2.is_robot=0 AND p2.event_time<? ORDER BY p2.event_time DESC,p2.id DESC LIMIT 1)) AND prev.site_id=p.site_id`
		args = append(args, filter.SiteID, resolved.StartAt.UTC())
	} else {
		if err := s.requireDetail(ctx, resolved, resolved.StartAt, resolved.EndAt); err != nil {
			err = report.rowsError("rows", err)
			return report, err
		}
		query = `SELECT COALESCE(prev.path,''),p.path,COUNT(*)` + detailJoins + `
			LEFT JOIN page_views prev ON prev.id=(SELECT p2.id FROM page_views p2 WHERE p2.site_id=p.site_id
				AND p2.session_id=p.session_id AND p2.is_robot=0 AND (p2.event_time<p.event_time OR (p2.event_time=p.event_time AND p2.id<p.id))
				ORDER BY p2.event_time DESC,p2.id DESC LIMIT 1) AND prev.site_id=p.site_id` + where
	}
	query += " GROUP BY prev.path,p.path ORDER BY COUNT(*) DESC,p.path,prev.path LIMIT ? OFFSET ?"
	rows, err := s.reader().QueryContext(ctx, query, append(args, limit, offset)...)
	if err != nil {
		return Report{}, fmt.Errorf("load journey rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var previousPath, path string
		var count int64
		if err := rows.Scan(&previousPath, &path, &count); err != nil {
			return Report{}, fmt.Errorf("scan journey rows: %w", err)
		}
		previousPath = stripURLQuery(fullPageURL(previousPath, s.urlBase))
		path = stripURLQuery(fullPageURL(path, s.urlBase))
		row := ReportRow{
			Key:    transitionKey(previousPath, path),
			Label:  transitionLabel(previousPath, path),
			Visits: count,
		}
		row.Share = share(row.Visits, report.Summary.Visits)
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Environment 报表展示设备、操作系统、浏览器和屏幕尺寸。
func (s *Store) Environment(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportEnvironment, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	dimensions := []string{"device", "os", "browser", "isp", "language", "resolution"}
	report.Rows, _, err = s.dimensionRows(ctx, ReportEnvironment, filter, resolved, report.Summary, dimensions, "pv")
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) DimensionReport(ctx context.Context, kind string, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(kind, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	report.Rows, _, err = s.dimensionRows(ctx, kind, filter, resolved, report.Summary, []string{kind}, "ip")
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) IPReport(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotIPReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	filter.ReportType = ReportIP
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportIP, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	ipFilter, err := validateIPReportFilter(filter.IP)
	if err != nil {
		return Report{}, err
	}
	cutoff, err := s.ipAddressCutoff(ctx, filter.SiteID)
	if err != nil {
		return Report{}, err
	}
	start := resolved.StartAt
	if cutoff.After(start) {
		start = cutoff
	}
	var totalRows int64
	if !start.Before(resolved.EndAt) {
		report.TotalRows = &totalRows
		return report, nil
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	from := " FROM page_views p"
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, resolved, resolved.StartAt, resolved.EndAt); err != nil {
			if reason := unavailableReason(err); reason != "" {
				report.markUnavailable(reason, "rows", "total")
				return report, nil
			}
			return Report{}, err
		}
		from = detailJoins
	}
	where, args, err := detailWhere(filter.SiteID, start, resolved.EndAt, filters)
	if err != nil {
		return Report{}, err
	}
	where += " AND p.ip_address<>''"
	if ipFilter != "" {
		where += " AND p.ip_address LIKE ?"
		args = append(args, "%"+escapeLike(ipFilter)+"%")
	}
	// 覆盖索引先按字节折叠重复浏览，剩下的地址和访客按原字符排序规则去重。
	// 只为缺少地址维度的当页记录回查历史地域。
	rows, err := s.reader().QueryContext(ctx, `WITH hits AS (
		SELECT p.ip_address,p.visitor_key,p.country,p.region,p.isp`+from+where+`), visitors AS (
		SELECT MIN(ip_address) ip_address,MIN(visitor_key) visitor_key,COUNT(*) views
		FROM hits GROUP BY BINARY ip_address,BINARY visitor_key ORDER BY NULL
	), ranked AS (
		SELECT ip_address,COUNT(DISTINCT visitor_key) uv,SUM(views) pv,COUNT(*) OVER () total_rows,
			ROW_NUMBER() OVER (ORDER BY SUM(views) DESC,ip_address ASC) position
		FROM visitors GROUP BY ip_address)
		SELECT a.ip_address,COALESCE(d.country,MAX(h.country),''),COALESCE(d.region,MAX(h.region),''),
			COALESCE(d.isp,MAX(h.isp),''),a.uv,a.pv,a.total_rows,a.position
		FROM ranked a LEFT JOIN ip_dimensions d ON d.site_id=? AND d.ip_address=a.ip_address
		LEFT JOIN hits h ON h.ip_address=IF(d.ip_address IS NULL,a.ip_address,NULL)
		WHERE a.position=1 OR (a.position>? AND a.position<=?)
		GROUP BY a.position,a.ip_address,a.uv,a.pv,a.total_rows,d.country,d.region,d.isp ORDER BY a.position`,
		append(args, filter.SiteID, offset, offset+limit)...)
	if err != nil {
		return Report{}, fmt.Errorf("load IP report: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		var position int
		if err := rows.Scan(&row.Key, &row.Country, &row.Province, &row.ISP, &row.UV, &row.PV, &totalRows, &position); err != nil {
			return Report{}, err
		}
		if position <= offset {
			continue
		}
		row.Label = row.Key
		row.IP = 1
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	report.TotalRows = &totalRows
	return report, nil
}

func validateIPReportFilter(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) > 45 || strings.ContainsRune(value, '\x00') {
		return "", fmt.Errorf("%w: invalid IP filter", ErrInvalidFilter)
	}
	return value, nil
}

func (s *Store) SpiderReport(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotSpiderReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportSpider, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = spiderColumns
	report.SpiderRuleVersion = domain.RobotRuleVersion
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	if len(filters) > 0 {
		report.markUnavailable(errJointDimension.Error(), "rows", "spider")
		report.Coverage.Accuracy, report.Coverage.Reason = "unavailable", errJointDimension.Error()
		return report, nil
	}
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
	total, rows, err := spiderstats.Read(ctx, view.readTx, filter.SiteID, resolved.StartAt, resolved.EndAt, time.Now())
	if errors.Is(err, spiderstats.ErrBuilding) {
		report.markUnavailable("spider_rollup_building", "rows", "spider")
		report.Coverage.Accuracy, report.Coverage.Reason = "unavailable", "spider_rollup_building"
		return report, nil
	}
	if err != nil {
		return Report{}, fmt.Errorf("load spider report: %w", err)
	}
	report.Coverage.State, report.Coverage.Accuracy = "complete", "exact"
	if !total.RetainedFrom.IsZero() {
		report.Coverage.Start, report.Coverage.State, report.Coverage.Reason = total.RetainedFrom, "partial", "spider_retention"
		if !total.RetainedFrom.Before(resolved.EndAt) {
			report.Coverage.Accuracy = "unavailable"
			report.markUnavailable("spider_retention", "rows", "spider")
			return report, nil
		}
		report.Warnings = append(report.Warnings, "按当前保存周期，仅展示 "+total.RetainedFrom.Format(time.DateOnly)+" 起的抓取记录。")
	}
	report.Spider = &SpiderSummary{CrawlerTypes: int64(len(rows)), CrawlCount: total.Crawls, CrawlPages: total.Pages, CrawlerIPs: total.IPs}
	if !total.LastComplete.IsZero() {
		report.Coverage.State, report.Coverage.Reason = "partial", "spider_rollup_lag"
		report.Warnings = append(report.Warnings, "新抓取记录正在汇总。上次完成汇总："+total.LastComplete.In(resolved.Loc).Format("2006-01-02 15:04:05 MST")+"。")
	}
	totalCrawls := int64(0)
	for _, v := range rows[:min(len(rows), 100)] {
		name := v.Name
		if name == "" {
			name = "其他蜘蛛/爬虫"
		}
		row := ReportRow{Key: name, Label: name, Dimension: "spider", CrawlCount: v.Crawls, CrawlPages: v.Pages, CrawlerIPs: v.IPs,
			StartedAt: v.First.UTC().Format(time.RFC3339Nano), EndedAt: v.Last.UTC().Format(time.RFC3339Nano)}
		totalCrawls += row.CrawlCount
		report.Rows = append(report.Rows, row)
	}
	for i := range report.Rows {
		report.Rows[i].Share = share(report.Rows[i].CrawlCount, totalCrawls)
	}
	return report, nil
}

// Visitor 报表展示新老访客分布和回访信息。
func (s *Store) Visitor(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	if s.hllOnly {
		return s.visitorCohortReport(ctx, filter)
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportVisitor, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	fresh, old := report.Summary.NewVisitors, report.Summary.OldVisitors
	if report.Unavailable["summary"] != "" {
		return report, nil
	}
	report.Rows = []ReportRow{
		{Key: "new", Label: "新访客", Dimension: "visitor_type", UV: fresh, Share: share(fresh, fresh+old)},
		{Key: "old", Label: "老访客", Dimension: "visitor_type", UV: old, Share: share(old, fresh+old)},
	}
	return report, nil
}

// loyaltyReport 按所选周期内的访问会话数为访客分桶。
func (s *Store) loyaltyReport(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotLoyaltyReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportLoyalty, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	// 0 和 1 是普通入口和带搜索词的真实访问。先按字节合并重复会话，再按原字符排序规则合并历史标识。
	query := `WITH spellings AS (
		SELECT MIN(s.visitor_key) visitor_key,COUNT(*) visits
		FROM sessions s FORCE INDEX (idx_session_entry_window)
		WHERE s.site_id=? AND s.report_entry_kind IN (0,1) AND s.started_at>=? AND s.started_at<?
		GROUP BY BINARY s.visitor_key ORDER BY NULL
	), visitors AS (
		SELECT SUM(p.visits) session_count FROM spellings p
		LEFT JOIN visitor_first_seen v ON v.site_id=? AND v.visitor_key=p.visitor_key WHERE 1=1`
	args := []any{resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC(), resolved.SiteID}
	query += visitorTypeWhere(filter, resolved, &args)
	query += ` GROUP BY p.visitor_key ORDER BY NULL)
		SELECT CASE WHEN session_count=1 THEN 1 WHEN session_count=2 THEN 2 WHEN session_count<=5 THEN 3
			WHEN session_count<=10 THEN 4 ELSE 5 END bucket_order,COUNT(*),SUM(session_count)
		FROM visitors GROUP BY bucket_order ORDER BY bucket_order`
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load loyalty report: %w", err)
	}
	defer rows.Close()
	totalVisitors := int64(0)
	for rows.Next() {
		var order, visitors, sessions int64
		if err := rows.Scan(&order, &visitors, &sessions); err != nil {
			return Report{}, err
		}
		totalVisitors += visitors
		report.Rows = append(report.Rows, ReportRow{
			Key: strconv.FormatInt(order, 10), Label: visitorBucketLabel(order), Dimension: "loyalty",
			UV: visitors, Visits: sessions,
		})
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	for i := range report.Rows {
		report.Rows[i].Share = share(report.Rows[i].UV, totalVisitors)
	}
	total := int64(len(report.Rows))
	report.TotalRows = &total
	return report, nil
}

// activityReport 按所选周期内产生访问的本地自然日数为访客分桶。
func (s *Store) activityReport(ctx context.Context, filter Filter) (Report, error) {
	if s != nil && s.hot != nil {
		return s.hotActivityReport(ctx, filter)
	}
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportActivity, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	query := `SELECT bucket_order,COUNT(*) visitors,SUM(active_days) active_days
		FROM (
			SELECT m.identity_key,COUNT(*) active_days,
				CASE WHEN COUNT(*)=1 THEN 1 WHEN COUNT(*)=2 THEN 2 WHEN COUNT(*)<=5 THEN 3
					WHEN COUNT(*)<=10 THEN 4 ELSE 5 END bucket_order
			FROM metric_identity_days m
			LEFT JOIN visitor_first_seen v ON v.site_id=m.site_id AND v.visitor_key=m.identity_key
			WHERE m.site_id=? AND m.kind='v' AND m.bucket_date>=? AND m.bucket_date<?`
	args := []any{
		resolved.SiteID,
		resolved.StartAt.In(resolved.Loc).Format(dateLayout),
		resolved.EndAt.In(resolved.Loc).Format(dateLayout),
	}
	query += visitorTypeWhere(filter, resolved, &args)
	query += ` GROUP BY m.identity_key
		) visitors GROUP BY bucket_order ORDER BY bucket_order`
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load activity report: %w", err)
	}
	defer rows.Close()
	totalVisitors := int64(0)
	for rows.Next() {
		var order, visitors, activeDays int64
		if err := rows.Scan(&order, &visitors, &activeDays); err != nil {
			return Report{}, err
		}
		totalVisitors += visitors
		report.Rows = append(report.Rows, ReportRow{
			Key: strconv.FormatInt(order, 10), Label: visitorDayBucketLabel(order), Dimension: "activity",
			UV: visitors, ActiveDays: activeDays,
		})
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	for i := range report.Rows {
		report.Rows[i].Share = share(report.Rows[i].UV, totalVisitors)
	}
	total := int64(len(report.Rows))
	report.TotalRows = &total
	return report, nil
}

func visitorTypeWhere(filter Filter, resolved resolvedFilter, args *[]any) string {
	visitor := strings.TrimSpace(filter.Visitor)
	if filter.VisitorType != "" {
		visitor = strings.TrimSpace(filter.VisitorType)
	}
	switch visitor {
	case "new":
		*args = append(*args, resolved.StartAt.UTC())
		return " AND v.first_valid_at>=?"
	case "old":
		*args = append(*args, resolved.StartAt.UTC())
		return " AND v.first_valid_at<?"
	default:
		return ""
	}
}

func visitorBucketLabel(order int64) string {
	switch order {
	case 1:
		return "1 次"
	case 2:
		return "2 次"
	case 3:
		return "3-5 次"
	case 4:
		return "6-10 次"
	default:
		return "11 次及以上"
	}
}

func visitorDayBucketLabel(order int64) string {
	switch order {
	case 1:
		return "1 天"
	case 2:
		return "2 天"
	case 3:
		return "3-5 天"
	case 4:
		return "6-10 天"
	default:
		return "11 天及以上"
	}
}

// Source 在保持通用数据结构不变的同时，选择来源专属维度。
func (s *Store) Source(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportSource
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	report.Rows, err = s.reportSourceRows(ctx, filter, resolved, &report)
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}

// recentSearchReport 按会话入口时间返回最近可识别的搜索访问。
func (s *Store) recentSearchReport(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	if s.hot != nil || s.hllOnly {
		return s.hotRecentSearchReport(ctx, filter)
	}
	p, err := parseDetailPage(ReportRecentSearch, filter)
	if err != nil {
		return Report{}, err
	}
	boundary, cursorArgs, err := p.sqlBoundary("s.started_at")
	if err != nil {
		return Report{}, err
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	if p.seek {
		s, release, err = s.readSnapshot(ctx)
		if err != nil {
			return Report{}, err
		}
		defer release()
	}
	report := s.newReport(ReportRecentSearch, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	from := ` FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.report_entry_kind=1 AND s.started_at>=? AND s.started_at<?`
	args := []any{resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	for _, f := range filters {
		switch f.Dimension {
		case "visitor_type":
			from += visitorTypeWhere(filter, resolved, &args)
		case "search_keyword":
			from += " AND s.entry_search_keyword LIKE ?"
			args = append(args, "%"+escapeLike(f.Value)+"%")
		case "source_type":
			from += " AND s.entry_source_type=?"
			args = append(args, f.Value)
		case "region":
			from += " AND " + strings.ReplaceAll(detailRegion, "p.", "s.") + "=BINARY ?"
			args = append(args, f.Value)
		case "os", "browser", "device":
			from += " AND s." + f.Dimension + "=BINARY ?"
			args = append(args, f.Value)
		}
	}
	query := `SELECT s.id,s.started_at,s.entry_search_keyword,s.entry_source_domain,s.entry_referrer,` + sessionReportHost + ",s.entry_path" + from
	if p.cursor != "" {
		query += boundary
		args = append(args, cursorArgs...)
	} else {
		// 首屏和旧版页码客户端沿用总条数。游标续页只读取下一页所需的记录。
		var total int64
		err := s.reader().QueryRowContext(ctx, p.boundSQL("SELECT COUNT(*)"+from+" LIMIT 1"), args...).Scan(&total)
		err = p.checkSQL(ctx, s, err)
		switch {
		case errors.Is(err, ErrPageSeekUnavailable):
			report.markUnavailable(errDetailCoverage.Error(), "total")
		case err != nil:
			return Report{}, err
		default:
			report.TotalRows = &total
		}
	}
	query += " ORDER BY s.started_at DESC,s.id DESC LIMIT ? OFFSET ?"
	args = append(args, p.limit+1, p.skip())
	rows, err := s.reader().QueryContext(ctx, p.boundSQL(query), args...)
	if err != nil {
		return Report{}, fmt.Errorf("load recent searches: %w", p.checkSQL(ctx, s, err))
	}
	defer rows.Close()
	var lastID int64
	var startedAt time.Time
	for rows.Next() {
		if len(report.Rows) == p.limit {
			report.NextCursor = encodeVisitCursor(startedAt, lastID)
			break
		}
		row := ReportRow{Dimension: "search_keyword"}
		if err := rows.Scan(&lastID, &startedAt, &row.Keyword, &row.SourceDomain, &row.Referrer, &row.Host, &row.EntryPath); err != nil {
			return Report{}, err
		}
		if len(report.Rows) == 0 {
			report.CurrentCursor = p.current(ReportRecentSearch, encodeVisitCursor(startedAt, lastID))
		}
		row.Key, row.Label = strconv.FormatInt(lastID, 10), row.Keyword
		row.StartedAt = startedAt.UTC().Format(time.RFC3339Nano)
		row.SearchEngine = analyticsSearchEngine(row.SourceDomain)
		if row.Referrer == "" {
			row.Referrer = s.absoluteHostKey(row.SourceDomain)
		}
		s.formatSessionURLs(&row)
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, p.checkSQL(ctx, s, err)
	}
	if err := p.checkSQL(ctx, s, rows.Close()); err != nil {
		return Report{}, err
	}
	// 会话入口明细仍可单独查询，即使多维汇总超出可用范围。
	delete(report.Unavailable, "rows")
	return report, nil
}

// sourceRiseReport 比较当前周期与基准周期的来路域名访问表现。
func (s *Store) sourceRiseReport(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportSourceRise, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	metric := strings.ToLower(strings.TrimSpace(filter.Metric))
	if metric == "" {
		metric = "visits"
	}
	if metric != "visits" && metric != "uv" && metric != "ip" {
		return Report{}, fmt.Errorf("%w: source rise requires visits, uv or ip", ErrInvalidFilter)
	}
	_, direction, err := normalizeSort(filter, dimensionSortColumns, metric)
	if err != nil {
		return Report{}, err
	}
	previous, ok, err := comparisonRange(resolved)
	if err != nil {
		return Report{}, err
	}
	if !ok {
		return Report{}, fmt.Errorf("%w: source rise requires a comparison period", ErrInvalidFilter)
	}
	rows, total, err := s.sourceRiseRows(ctx, filter, resolved, previous, metric, direction)
	if err != nil {
		err = report.rowsError("rows", err)
		return report, err
	}
	s.applyRowShares(rows, report.Summary, metric)
	report.Rows, report.TotalRows = rows, &total
	return report, nil
}

func analyticsSearchEngine(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	// 这里只展示已归因为搜索的会话；旧版按父域归因，不能因收紧提词白名单改名。
	for host := domain; host != ""; {
		if rule := searchref.Lookup(host); rule != nil {
			return rule.Name
		}
		_, host, _ = strings.Cut(host, ".")
	}
	return domain
}

// Pages 返回页面或域名维度。
func (s *Store) Pages(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	if filter.ReportType == ReportDomain {
		root, err := normalizeDomainRoot(filter.RootDomain)
		if err != nil {
			return Report{}, err
		}
		filter.RootDomain = root
	}
	// 域名映射、日计数和身份覆盖必须取自同一个只读快照。
	s, resolved, release, err := s.resolveReport(ctx, filter, filter.ReportType == ReportDomain)
	if err != nil {
		return Report{}, err
	}
	defer release()
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportPage
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if reportType == ReportDomain {
		err := s.fillDomainTree(ctx, &report, resolved)
		return report, err
	}
	report.Rows, _, err = s.dimensionRows(ctx, reportType, filter, resolved, report.Summary, []string{"page"}, "pv")
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}

// landing 是入口页报表的内部实现。
func (s *Store) landing(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportLanding, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	report.Rows, err = s.landingRows(ctx, filter, resolved)
	if err := report.rowsError("rows", err); err != nil {
		return Report{}, err
	}
	return report, nil
}
