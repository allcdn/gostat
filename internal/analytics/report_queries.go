package analytics

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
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
	summary, err := s.loadSummary(ctx, filter, true)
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
	return kind == ReportVisitor || kind == ReportOverview || kind == ReportTrend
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
	endDate := end.Add(-time.Nanosecond).Format(dateLayout)
	parsed, err := time.ParseInLocation(dateLayout, endDate, start.Location())
	if err != nil {
		return start.Format(dateLayout), end.Format(dateLayout)
	}
	return start.Format(dateLayout), parsed.AddDate(0, 0, 1).Format(dateLayout)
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
	report.Series, err = s.loadSeries(ctx, r, report)
	return err
}

func (s *Store) loadSeries(ctx context.Context, filter resolvedFilter, report *Report) ([]SeriesPoint, error) {
	filters, err := activeDimensionFilters(filter.Filter)
	if err != nil {
		return nil, err
	}
	granularity := seriesGrain(filter, len(filters) > 0)
	var width int
	switch granularity {
	case "hour", "hourly":
		hourly := func(r resolvedFilter, module string, expected int64) ([]SeriesPoint, error) {
			points, err := s.hourlySeries(ctx, r)
			if err != nil || report == nil {
				return points, err
			}
			var pv int64
			for _, point := range points {
				pv += point.PV
			}
			if pv != expected {
				report.markUnavailable(errDetailCoverage.Error(), module)
				if module == "series" && report.Type == ReportTrend {
					report.markUnavailable(errDetailCoverage.Error(), "rows")
				}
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
	case "day", "daily":
		width = 1
	case "week", "weekly":
		width = 7
	case "month", "monthly":
		width = 30
	default:
		return nil, fmt.Errorf("%w: unsupported granularity %q", ErrInvalidSort, granularity)
	}
	load := func(r resolvedFilter) ([]SeriesPoint, error) {
		classify := cohortSeries(r.ReportType) || width > 1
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
		if applied.Valid && !point.Start.Before(applied.Time) {
			point.Coverage.State, point.Coverage.Accuracy, point.Coverage.Reason = "complete", "exact", ""
		}
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	classify := cohortSeries(filter.ReportType)
	if classify && len(points) > 0 && applied.Valid {
		if err := s.hourlyCohorts(ctx, filter, hours, points); err != nil {
			return nil, err
		}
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
	column, direction, err := normalizeSort(filter, map[string]string{
		"pv":     "pv",
		"uv":     "uv",
		"ip":     "ip",
		"visits": "visits",
		"key":    "dimension_key",
		"label":  "label",
	}, fallbackSort)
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
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return nil, Summary{}, err
	}
	multi := applied.Valid && resolved.StartAt.AddDate(0, 0, 1).Before(resolved.EndAt)
	query, args := rankQuery(resolved, dimensions, filters, column, order, limit, offset, multi)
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

func rankQuery(r resolvedFilter, dimensions []string, filters []dimensionFilter, column, order string, limit, offset int, multi bool) (string, []any) {
	from, until := r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout)
	marks := strings.TrimSuffix(strings.Repeat("?,", len(dimensions)), ",")
	where := "d.site_id=? AND d.bucket_date>=? AND d.bucket_date<? AND d.dimension IN (" + marks + ")"
	args := []any{r.SiteID, from, until}
	for _, dim := range dimensions {
		args = append(args, dim)
	}
	for _, item := range filters {
		where += " AND d.dimension_key=?"
		args = append(args, item.Value)
	}
	grouped := `SELECT d.dimension,d.dimension_key,MAX(d.label) label,SUM(d.pv) pv,SUM(d.visits) visits,
		MAX(d.uv) max_uv,MAX(d.ip) max_ip,SUM(d.uv) visitor_days,SUM(d.ip) ip_days FROM dimension_daily d WHERE ` + where + " GROUP BY d.dimension,d.dimension_key"
	query := "SELECT dimension,dimension_key,label,pv,max_uv AS uv,max_ip AS ip,visits,0 AS reconciled FROM (" + grouped + ") a ORDER BY " + order + " LIMIT ? OFFSET ?"
	if multi {
		// 按可累加指标排序时，可以先应用 LIMIT，再查询成员记录。
		// UV/IP 排名则必须先统计成员数，再应用 LIMIT。
		prelimit := column != "uv" && column != "ip"
		if prelimit {
			grouped += " ORDER BY " + order + " LIMIT ? OFFSET ?"
			args = append([]any{from, until}, args...)
			args = append(args, limit, offset, r.SiteID)
			query = requestedDates + ", candidates AS (" + grouped + `)
				SELECT a.dimension,a.dimension_key,a.label,a.pv,
				GREATEST(a.max_uv,COUNT(DISTINCT IF(i.kind='v',i.identity_key,NULL))) uv,
				GREATEST(a.max_ip,COUNT(DISTINCT IF(i.kind='i',i.identity_key,NULL))) ip,a.visits,
				(COUNT(IF(i.kind='v',1,NULL))=a.visitor_days AND COUNT(IF(i.kind='i',1,NULL))=a.ip_days) reconciled
				FROM candidates a CROSS JOIN dates LEFT JOIN dimension_identity_days i
				ON i.site_id=? AND i.bucket_date=dates.dt AND i.dimension=CONVERT(a.dimension USING ascii) AND i.dimension_hash=UNHEX(SHA2(a.dimension_key,256))
				GROUP BY a.dimension,a.dimension_key,a.label,a.pv,a.visits,a.max_uv,a.max_ip,a.visitor_days,a.ip_days ORDER BY ` + order
		} else {
			factWhere := "i.site_id=? AND i.bucket_date>=? AND i.bucket_date<? AND i.dimension IN (" + marks + ")"
			factArgs := append([]any(nil), args[:3+len(dimensions)]...)
			if len(filters) > 0 {
				factWhere += " AND i.dimension_hash=UNHEX(SHA2(?,256))"
				factArgs = append(factArgs, filters[0].Value)
			}
			query = `WITH candidates AS (` + grouped + `), memberships AS (
				SELECT i.dimension,i.dimension_hash,COUNT(DISTINCT IF(i.kind='v',i.identity_key,NULL)) uv,
				COUNT(DISTINCT IF(i.kind='i',i.identity_key,NULL)) ip,
				COUNT(IF(i.kind='v',1,NULL)) visitor_days,COUNT(IF(i.kind='i',1,NULL)) ip_days
				FROM dimension_identity_days i WHERE ` + factWhere + ` GROUP BY i.dimension,i.dimension_hash)
				SELECT a.dimension,a.dimension_key,a.label,a.pv,GREATEST(a.max_uv,COALESCE(m.uv,0)) uv,
				GREATEST(a.max_ip,COALESCE(m.ip,0)) ip,a.visits,
				(COALESCE(m.visitor_days,0)=a.visitor_days AND COALESCE(m.ip_days,0)=a.ip_days) reconciled
				FROM candidates a LEFT JOIN memberships m ON m.dimension=CONVERT(a.dimension USING ascii) AND m.dimension_hash=UNHEX(SHA2(a.dimension_key,256))
				ORDER BY ` + order + " LIMIT ? OFFSET ?"
			args = append(append(args, factArgs...), limit, offset)
		}
	} else {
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
		if len(filters) == 0 {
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

const maxSearchDetailDays = 30

func (s *Store) searchEngineRows(ctx context.Context, filter Filter, resolved resolvedFilter, report *Report) ([]ReportRow, error) {
	// 核对与回退使用同一快照，避免清理和采集在两个查询之间改变覆盖范围。
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	s = view

	var expectedPV int64
	var incomplete bool
	err = s.reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(search_pv),0),COALESCE(MAX(search_pv>engine_pv),0)
		FROM (
			SELECT SUM(IF(dimension='source_type',pv,0)) search_pv,SUM(IF(dimension='search_engine',pv,0)) engine_pv
			FROM dimension_daily
			WHERE site_id=? AND bucket_date>=? AND bucket_date<?
				AND (dimension='search_engine' OR (dimension='source_type' AND dimension_key='search'))
			GROUP BY bucket_date
		) coverage`, resolved.SiteID, resolved.StartAt.Format(dateLayout), resolved.EndAt.Format(dateLayout)).
		Scan(&expectedPV, &incomplete)
	if err != nil {
		return nil, fmt.Errorf("load search engine aggregate coverage: %w", err)
	}
	if incomplete {
		if resolved.EndAt.After(resolved.StartAt.AddDate(0, 0, maxSearchDetailDays)) {
			report.Warnings = append(report.Warnings, "部分日期缺少搜索引擎汇总。本页仅展示已完成汇总的数据，可缩短至 30 天以内查询仍在保存期内的明细。")
		} else {
			var detailPV int64
			if err := s.reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM page_views p`+searchDetailWhere,
				resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()).Scan(&detailPV); err != nil {
				return nil, fmt.Errorf("verify search engine detail coverage: %w", err)
			}
			if detailPV == expectedPV {
				return s.rawSearchEngineRows(ctx, filter, resolved, report.Summary)
			}
			report.Warnings = append(report.Warnings, "部分日期的搜索明细已缺失。本页仅展示已完成汇总的数据。")
		}
	}
	rows, _, err := s.dimensionRows(ctx, ReportEngine, filter, resolved, report.Summary, []string{"search_engine"}, "visits")
	for i := range rows {
		rows[i].Key = rows[i].Label
	}
	return rows, err
}

const searchDetailWhere = ` WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0
	AND p.source_type='search' AND p.search_engine<>''`

func (s *Store) rawSearchEngineRows(ctx context.Context, filter Filter, resolved resolvedFilter, total Summary) ([]ReportRow, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, err
	}
	column, direction, err := normalizeSort(filter, map[string]string{
		"pv": "pv", "uv": "uv", "ip": "ip", "visits": "visits", "key": "dimension_key", "label": "label",
	}, "visits")
	if err != nil {
		return nil, err
	}
	query := `SELECT 'search_engine' dimension,p.search_engine dimension_key,p.search_engine label,
		COUNT(*) pv,COUNT(DISTINCT p.visitor_key) uv,COUNT(DISTINCT NULLIF(p.ip_hash,'')) ip,
		COUNT(IF(` + detailEntry + `,1,NULL)) visits,
		COUNT(*)=COUNT(NULLIF(p.ip_hash,'')) AND COUNT(*)=COUNT(s.id) complete
		FROM page_views p LEFT JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id` + searchDetailWhere +
		" GROUP BY p.search_engine ORDER BY " + column + " " + direction + ",p.search_engine ASC LIMIT ? OFFSET ?"
	rows, err := s.reader().QueryContext(ctx, query, resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("load raw search engine rows: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		var row ReportRow
		var complete bool
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits, &complete); err != nil {
			return nil, fmt.Errorf("scan raw search engine rows: %w", err)
		}
		row.Accuracy = "estimated"
		if complete {
			row.Accuracy = "exact"
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.applyRowShares(out, total, filter.Metric)
	return out, nil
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
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportTrend, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = trendReportColumns
	err = s.fillSummary(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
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
	filters, err := realtimeFilters(filter)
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
	address, sessions, hits := realtimeAddressConditions(Range{Start: liveStart, End: liveEnd}, cutoff, ip, filters)
	report.Summary, err = s.realtimeSummary(ctx, filter.SiteID, liveStart, liveEnd, hits)
	if err != nil {
		return Report{}, err
	}
	report.Coverage = Coverage{Start: liveStart, End: liveEnd, State: "complete", Accuracy: "exact"}
	report.Window = window
	report.Columns = realtimeColumns
	totalRows, err := s.realtimeSessionCount(ctx, filter.SiteID, liveStart, liveEnd, sessions)
	if err != nil {
		return Report{}, err
	}
	report.TotalRows = &totalRows
	series, err := s.realtimeSeries(ctx, filter.SiteID, liveStart, liveEnd, hits)
	if err != nil {
		return Report{}, err
	}
	report.Series = series
	query := `SELECT s.id,s.last_seen_at,s.started_at,s.entry_path,COALESCE(s.exit_path,''),s.page_views,s.duration_ms,s.host,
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
		` + address.SQL + `
		FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.last_seen_at>=? AND s.last_seen_at<?
		AND s.is_robot=0`
	args := append([]any(nil), address.Args...)
	args = append(args, filter.SiteID, liveStart.UTC(), liveEnd.UTC())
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
		var durationMS int64
		var visitorKey, userAgent string
		var firstSeen, previousSeen sql.NullTime
		var firstSourceType, firstSourceDomain, firstReferrer sql.NullString
		var keyword, sourceDomain, sourceType, referrer, ipAddress string
		if err := rows.Scan(&sessionID, &lastSeen, &started, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&durationMS, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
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
		row.Host = s.absoluteHostKey(row.Host)
		row.EntryPath = stripURLQuery(fullPageURL(row.EntryPath, s.urlBase))
		row.ExitPath = stripURLQuery(fullPageURL(row.ExitPath, s.urlBase))
		row.IPDisplay = normalizeIPDisplay(ipAddress)
		if sourceType == "search" {
			row.Dimension = sourceType
		}
		row.SourceType = sourceType
		row.SourceDomain = sourceDomain
		row.Key = fmt.Sprintf("%d", sessionID)
		row.StartedAt = started.In(resolved.Loc).Format(time.RFC3339)
		row.EndedAt = lastSeen.In(resolved.Loc).Format(time.RFC3339)
		row.Duration = float64(durationMS) / 1000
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
	filters, err := realtimeFilters(filter)
	if err != nil {
		return Report{}, err
	}
	limit := filter.PageSize
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	var cursorAt time.Time
	var cursorID int64
	if filter.Cursor != "" {
		cursorAt, cursorID, err = decodeVisitCursor(filter.Cursor)
		if err != nil {
			return Report{}, err
		}
	}

	report := s.newReport(ReportVisits, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = visitsColumns
	report.Rows = make([]ReportRow, 0, limit)
	query := `SELECT s.id,s.started_at,s.last_seen_at,s.entry_path,COALESCE(s.exit_path,''),s.page_views,s.duration_ms,s.host,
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
	if filter.Cursor != "" {
		query += ` AND (s.last_seen_at<? OR (s.last_seen_at=? AND s.id<?))`
		args = append(args, cursorAt, cursorAt, cursorID)
	}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	query += ` ORDER BY s.last_seen_at DESC,s.id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load visit rows: %w", err)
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
		var durationMS int64
		var visitorKey, userAgent string
		var firstSeen, previousSeen sql.NullTime
		var firstSourceType, firstSourceDomain, firstReferrer sql.NullString

		if err := rows.Scan(&sessionID, &started, &lastSeen, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&durationMS, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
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
		row.Host = s.absoluteHostKey(row.Host)
		pageBase := row.Host
		if pageBase == "" {
			pageBase = s.urlBase
		}
		row.EntryPath = stripURLQuery(fullPageURL(row.EntryPath, pageBase))
		row.ExitPath = stripURLQuery(fullPageURL(row.ExitPath, pageBase))
		row.Key = strconv.FormatInt(sessionID, 10)
		row.StartedAt = started.In(resolved.Loc).Format(time.RFC3339Nano)
		row.EndedAt = lastSeen.In(resolved.Loc).Format(time.RFC3339Nano)
		row.Duration = float64(durationMS) / 1000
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

func realtimeFilters(filter Filter) ([]realtimeFilter, error) {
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
	if visitorType != "" {
		if visitorType != "new" && visitorType != "old" {
			return nil, fmt.Errorf("%w: invalid visitor_type", ErrInvalidFilter)
		}
		filters = append(filters, realtimeFilter{SQL: "CASE WHEN v.first_valid_at>=s.started_at THEN 'new' WHEN v.first_valid_at<s.started_at THEN 'old' END = ?", Args: []any{visitorType}})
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

func (s *Store) realtimeSessionCount(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) (int64, error) {
	query := `SELECT COUNT(*) FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.last_seen_at>=? AND s.last_seen_at<? AND s.is_robot=0`
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	var total int64
	if err := s.reader().QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count realtime sessions: %w", err)
	}
	return total, nil
}

func (s *Store) realtimeSummary(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) (Summary, error) {
	query := `SELECT COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT NULLIF(p.ip_hash,'')),COUNT(DISTINCT s.id)
		FROM page_views p JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0`
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	var summary Summary
	if err := s.reader().QueryRowContext(ctx, query, args...).Scan(&summary.PV, &summary.UV, &summary.IP, &summary.Visits); err != nil {
		return Summary{}, fmt.Errorf("load realtime summary: %w", err)
	}
	return summary, nil
}

func (s *Store) realtimeSeries(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) ([]SeriesPoint, error) {
	bucket := time.Minute
	query := `SELECT
		DATE_FORMAT(p.event_time,'%Y-%m-%d %H:%i:00'),
		COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT NULLIF(p.ip_hash,'')),COUNT(DISTINCT s.id)
		FROM page_views p JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0`
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters)
	args = append(args, realtimeArgs(filters)...)
	query += ` GROUP BY DATE_FORMAT(p.event_time,'%Y-%m-%d %H:%i:00') ORDER BY 1`
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load realtime series: %w", err)
	}
	defer rows.Close()
	actual := make(map[string]SeriesPoint)
	for rows.Next() {
		var key string
		var pv, uv, ip, visits int64
		if err := rows.Scan(&key, &pv, &uv, &ip, &visits); err != nil {
			return nil, err
		}
		actual[key] = SeriesPoint{PV: pv, UV: uv, IP: ip, Visits: visits}
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
	return points, nil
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
	from := " FROM page_views p"
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, resolved, resolved.StartAt, resolved.EndAt); err != nil {
			err = report.rowsError("rows", err)
			return report, err
		}
		from = detailJoins
	}
	where, args, err := detailWhere(filter.SiteID, resolved.StartAt, resolved.EndAt, filters)
	if err != nil {
		return Report{}, err
	}
	rows, err := s.reader().QueryContext(ctx, `SELECT COALESCE(prev.path,''),p.path,COUNT(*)`+from+`
		LEFT JOIN page_views prev ON prev.id=(SELECT p2.id FROM page_views p2 WHERE p2.site_id=p.site_id
			AND p2.session_id=p.session_id AND p2.is_robot=0 AND (p2.event_time<p.event_time OR (p2.event_time=p.event_time AND p2.id<p.id))
			ORDER BY p2.event_time DESC,p2.id DESC LIMIT 1)`+where+
		" GROUP BY prev.path,p.path ORDER BY COUNT(*) DESC,p.path,prev.path LIMIT ? OFFSET ?", append(args, limit, offset)...)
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
	report.TotalRows = &totalRows
	if !start.Before(resolved.EndAt) {
		return report, nil
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	from := " FROM page_views p"
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, resolved, resolved.StartAt, resolved.EndAt); err != nil {
			err = report.rowsError("rows", err)
			return report, err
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
	rows, err := s.reader().QueryContext(ctx, `SELECT p.ip_address,
		COALESCE(MAX(d.country),MAX(p.country),''),COALESCE(MAX(d.region),MAX(p.region),''),COALESCE(MAX(d.isp),MAX(p.isp),''),
		COUNT(DISTINCT p.visitor_key),COUNT(*),COUNT(*) OVER()`+from+`
		LEFT JOIN ip_dimensions d ON d.site_id=p.site_id AND d.ip_address=p.ip_address`+where+`
		GROUP BY p.ip_address
		ORDER BY COUNT(*) DESC,p.ip_address ASC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return Report{}, fmt.Errorf("load IP report: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.Country, &row.Province, &row.ISP, &row.UV, &row.PV, &totalRows); err != nil {
			return Report{}, err
		}
		row.Label = row.Key
		row.IP = 1
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	if offset > 0 && len(report.Rows) == 0 {
		if err := s.reader().QueryRowContext(ctx, "SELECT COUNT(DISTINCT p.ip_address)"+from+where, args...).Scan(&totalRows); err != nil {
			return Report{}, fmt.Errorf("count empty IP report page: %w", err)
		}
	}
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
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	if len(filters) > 0 {
		report.markUnavailable(errJointDimension.Error(), "rows", "spider")
		report.Coverage.Accuracy, report.Coverage.Reason = "unavailable", errJointDimension.Error()
		return report, nil
	}
	cutoff, err := s.ipAddressCutoff(ctx, filter.SiteID)
	if err != nil {
		return Report{}, err
	}
	query := `SELECT COALESCE(NULLIF(browser,''),'其他蜘蛛/爬虫'),COUNT(*),COUNT(DISTINCT path),` + spiderIPCount + `,
		MIN(event_time),MAX(event_time)
		FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=1
		GROUP BY browser ORDER BY COUNT(*) DESC,browser ASC LIMIT 100`
	rows, err := s.reader().QueryContext(ctx, query, cutoff, filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC())
	if err != nil {
		return Report{}, fmt.Errorf("load spider report: %w", err)
	}
	defer rows.Close()
	totalCrawls := int64(0)
	for rows.Next() {
		var row ReportRow
		var first, last time.Time
		if err := rows.Scan(&row.Label, &row.CrawlCount, &row.CrawlPages, &row.CrawlerIPs, &first, &last); err != nil {
			return Report{}, err
		}
		row.Key = row.Label
		row.Dimension = "spider"
		row.StartedAt = first.UTC().Format(time.RFC3339Nano)
		row.EndedAt = last.UTC().Format(time.RFC3339Nano)
		totalCrawls += row.CrawlCount
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	for i := range report.Rows {
		report.Rows[i].Share = share(report.Rows[i].CrawlCount, totalCrawls)
	}
	report.Spider, err = s.spiderSummary(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, cutoff)
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

const spiderIPCount = `COUNT(DISTINCT CASE WHEN event_time>=? THEN NULLIF(ip_address,'') END)`

func (s *Store) spiderSummary(ctx context.Context, siteID int64, start, end, cutoff time.Time) (*SpiderSummary, error) {
	var summary SpiderSummary
	err := s.reader().QueryRowContext(ctx, `SELECT COUNT(DISTINCT browser),COUNT(*),COUNT(DISTINCT path),`+spiderIPCount+`
		FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=1`,
		cutoff, siteID, start.UTC(), end.UTC()).Scan(&summary.CrawlerTypes, &summary.CrawlCount, &summary.CrawlPages, &summary.CrawlerIPs)
	if err != nil {
		return nil, fmt.Errorf("load spider summary: %w", err)
	}
	return &summary, nil
}

// Visitor 报表展示新老访客分布和回访信息。
func (s *Store) Visitor(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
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
	query := `SELECT bucket_order,COUNT(*) visitors,SUM(session_count) sessions
		FROM (
			SELECT s.visitor_key,COUNT(*) session_count,
				CASE WHEN COUNT(*)=1 THEN 1 WHEN COUNT(*)=2 THEN 2 WHEN COUNT(*)<=5 THEN 3
					WHEN COUNT(*)<=10 THEN 4 ELSE 5 END bucket_order
			FROM sessions s
			LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
			WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0`
	args := []any{resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	query += visitorTypeWhere(filter, resolved, &args)
	query += ` GROUP BY s.visitor_key
		) visitors GROUP BY bucket_order ORDER BY bucket_order`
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
	s, resolved, release, err := s.resolveReport(ctx, filter, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportRecentSearch, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	query := `SELECT s.started_at,s.entry_search_keyword,s.entry_source_domain,
		COALESCE(NULLIF(s.entry_referrer,''),s.entry_source_domain),s.entry_path,COUNT(*) OVER()
		FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0
			AND s.entry_source_type='search' AND s.entry_search_keyword<>''`
	args := []any{resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		query += ` AND s.entry_search_keyword LIKE ?`
		args = append(args, "%"+escapeLike(keyword)+"%")
	}
	switch strings.TrimSpace(filter.Visitor) {
	case "new":
		query += ` AND v.first_valid_at>=?`
		args = append(args, resolved.StartAt.UTC())
	case "old":
		query += ` AND v.first_valid_at<?`
		args = append(args, resolved.StartAt.UTC())
	}
	query += ` ORDER BY s.started_at DESC,s.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load recent searches: %w", err)
	}
	defer rows.Close()
	total := int64(0)
	for rows.Next() {
		var startedAt time.Time
		var keyword, domain, referrer, entryPath string
		if err := rows.Scan(&startedAt, &keyword, &domain, &referrer, &entryPath, &total); err != nil {
			return Report{}, err
		}
		report.Rows = append(report.Rows, ReportRow{
			Key:          strconv.FormatInt(startedAt.UnixNano(), 10) + ":" + keyword,
			Label:        keyword,
			Dimension:    "search_keyword",
			StartedAt:    startedAt.UTC().Format(time.RFC3339Nano),
			Keyword:      keyword,
			SearchEngine: analyticsSearchEngine(domain),
			SourceDomain: domain,
			Referrer:     referrer,
			EntryPath:    fullPageURL(entryPath, s.urlBase),
		})
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	report.TotalRows = &total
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
	if metric == "pv" {
		return Report{}, fmt.Errorf("%w: source rise does not support pv", ErrInvalidFilter)
	}
	currentFilter := filter
	currentFilter.Page, currentFilter.PageSize = 1, 500
	currentRows, _, err := s.dimensionRows(ctx, ReportSourceRise, currentFilter, resolved, report.Summary, []string{"source_domain"}, metric)
	if err != nil {
		err = report.rowsError("rows", err)
		return report, err
	}
	previous, ok, err := comparisonRange(resolved)
	if err != nil {
		return Report{}, err
	}
	if !ok {
		return Report{}, fmt.Errorf("%w: source rise requires a comparison period", ErrInvalidFilter)
	}
	previousFilter := currentFilter
	previousFilter.Compare = ""
	previousRows, _, err := s.dimensionRows(ctx, ReportSourceRise, previousFilter, previous, Summary{}, []string{"source_domain"}, metric)
	if err != nil {
		err = report.rowsError("rows", err)
		return report, err
	}
	previousByKey := make(map[string]ReportRow, len(previousRows))
	for _, row := range previousRows {
		previousByKey[row.Key] = row
	}
	merged := make([]ReportRow, 0, len(currentRows)+len(previousRows))
	seen := make(map[string]bool, len(currentRows)+len(previousRows))
	appendRow := func(current, baseline ReportRow) {
		sample := sourceMetricValue(current, metric) + sourceMetricValue(baseline, metric)
		if sample < 5 {
			return
		}
		row := current
		if row.Key == "" {
			row.Key, row.Label, row.Dimension = baseline.Key, baseline.Label, baseline.Dimension
		}
		row.CompareVisits, row.CompareUV, row.CompareIP = baseline.Visits, baseline.UV, baseline.IP
		row.ChangePct = percentChange(sourceMetricValue(current, metric), sourceMetricValue(baseline, metric))
		merged = append(merged, row)
	}
	for _, row := range currentRows {
		seen[row.Key] = true
		appendRow(row, previousByKey[row.Key])
	}
	for _, row := range previousRows {
		if seen[row.Key] {
			continue
		}
		appendRow(ReportRow{}, row)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].ChangePct != merged[j].ChangePct {
			return merged[i].ChangePct > merged[j].ChangePct
		}
		left, right := sourceMetricValue(merged[i], metric), sourceMetricValue(merged[j], metric)
		if left != right {
			return left > right
		}
		return merged[i].Key < merged[j].Key
	})
	total := int64(len(merged))
	report.TotalRows = &total
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	if offset >= len(merged) {
		report.Rows = []ReportRow{}
		return report, nil
	}
	end := min(len(merged), offset+limit)
	report.Rows = merged[offset:end]
	return report, nil
}

func sourceMetricValue(row ReportRow, metric string) int64 {
	switch metric {
	case "uv":
		return row.UV
	case "ip":
		return row.IP
	default:
		return row.Visits
	}
}

func analyticsSearchEngine(domain string) string {
	domain = strings.ToLower(strings.TrimSpace(domain))
	switch {
	case domain == "baidu.com" || strings.HasSuffix(domain, ".baidu.com"):
		return "百度"
	case domain == "google.com" || strings.HasSuffix(domain, ".google.com"):
		return "Google"
	case domain == "bing.com" || strings.HasSuffix(domain, ".bing.com"):
		return "Bing"
	case domain == "sogou.com" || strings.HasSuffix(domain, ".sogou.com"):
		return "搜狗"
	case domain == "so.com" || strings.HasSuffix(domain, ".so.com"):
		return "360搜索"
	default:
		return domain
	}
}

// Pages 返回页面或域名维度。
func (s *Store) Pages(ctx context.Context, filter Filter) (Report, error) {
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
	dimension := "page"
	if reportType == ReportDomain {
		dimension = "host"
	}
	report.Rows, _, err = s.dimensionRows(ctx, reportType, filter, resolved, report.Summary, []string{dimension}, "pv")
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
