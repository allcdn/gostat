package analytics

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"gostat/internal/domain"
)

type windowSummary struct {
	Summary
	Bounces  int64
	Sessions int64
	Duration int64
}

func (s *Store) loadSummaryWindow(ctx context.Context, siteID int64, start, end time.Time) (Summary, error) {
	return s.loadSummaryWindowFiltered(ctx, siteID, start, end, nil)
}

func (s *Store) loadSummaryWindowFiltered(ctx context.Context, siteID int64, start, end time.Time, filters []dimensionFilter) (Summary, error) {
	startDay, endDay := localDayBounds(start, end)
	var value windowSummary
	var metrics domain.MetricSet
	metricQuery := `SELECT COALESCE(SUM(pv),0),COALESCE(SUM(uv),0),COALESCE(SUM(ip),0),COALESCE(SUM(visits),0)
		FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?`
	metricArgs := []any{siteID, startDay, endDay}
	if len(filters) > 0 {
		first := filters[0]
		metricQuery = `SELECT COALESCE(SUM(dm.pv),0),COALESCE(SUM(dm.uv),0),COALESCE(SUM(dm.ip),0),COALESCE(SUM(dm.visits),0)
			FROM daily_metrics dm
			JOIN dimension_daily df ON df.site_id=dm.site_id
				AND df.bucket_date=dm.bucket_date
				AND df.dimension=? AND df.dimension_key=?
			WHERE dm.site_id=? AND dm.bucket_date>=? AND dm.bucket_date<?`
		metricArgs = []any{first.Dimension, first.Value, siteID, startDay, endDay}
		for _, item := range filters[1:] {
			metricQuery += ` AND EXISTS (SELECT 1 FROM dimension_daily dx
				WHERE dx.site_id=dm.site_id AND dx.bucket_date=dm.bucket_date
				AND dx.dimension=? AND dx.dimension_key=?)`
			metricArgs = append(metricArgs, item.Dimension, item.Value)
		}
	}
	err := s.db.QueryRowContext(ctx, metricQuery, metricArgs...).Scan(&metrics.PV, &metrics.UV, &metrics.IP, &metrics.Visits)
	if err != nil {
		return Summary{}, fmt.Errorf("load daily summary: %w", err)
	}
	var sessions, bounces int64
	var durationMs int64
	sessionQuery := `SELECT COUNT(*),
		COALESCE(SUM(duration_ms),0),
		COALESCE(SUM(is_bounce=1),0)
		FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0`
	sessionArgs := []any{siteID, start.UTC(), end.UTC()}
	for range filters {
		sessionQuery += ` AND EXISTS (SELECT 1 FROM dimension_daily ds
			WHERE ds.site_id=sessions.site_id AND ds.bucket_date=DATE(sessions.started_at)
			AND ds.dimension=? AND ds.dimension_key=?)`
	}
	for _, item := range filters {
		sessionArgs = append(sessionArgs, item.Dimension, item.Value)
	}
	err = s.db.QueryRowContext(ctx, sessionQuery, sessionArgs...).Scan(&sessions, &durationMs, &bounces)
	if err != nil {
		return Summary{}, fmt.Errorf("load session summary: %w", err)
	}
	if sessions == 0 && metrics.Visits > 0 {
		// Without retained session details, only the aggregate count is known.
		// Keep visits exact and leave bounce/duration at zero.
		sessions = 0
	}
	value.PV = metrics.PV
	value.UV = metrics.UV
	value.IP = metrics.IP
	value.Visits = metrics.Visits
	value.Sessions = sessions
	value.Bounces = bounces
	value.Duration = durationMs
	summary := summarize(value)
	var conversions int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversion_facts
		WHERE site_id=? AND completed_at>=? AND completed_at<?`, siteID, start.UTC(), end.UTC()).Scan(&conversions)
	summary.Conversions = conversions
	return summary, nil
}

func (s *Store) loadSummary(ctx context.Context, filter resolvedFilter) (Summary, error) {
	filters, err := activeDimensionFilters(filter.Filter)
	if err != nil {
		return Summary{}, err
	}
	summary, err := s.loadSummaryWindowFiltered(ctx, filter.SiteID, filter.StartAt, filter.EndAt, filters)
	if err != nil {
		return Summary{}, err
	}
	previous, ok, err := comparisonRange(filter)
	if err != nil || !ok {
		return summary, nil
	}
	comparison, err := s.loadSummaryWindowFiltered(ctx, filter.SiteID, previous.StartAt, previous.EndAt, filters)
	if err != nil {
		return Summary{}, err
	}
	summary.ComparePV = comparison.PV
	summary.CompareUV = comparison.UV
	summary.CompareIP = comparison.IP
	summary.CompareVisits = comparison.Visits
	summary.CompareBounceRate = comparison.BounceRate
	summary.CompareAvgDuration = comparison.AvgDuration
	summary.CompareConversions = comparison.Conversions
	return summary, nil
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

func summarize(value windowSummary) Summary {
	summary := value.Summary
	summary.Sessions = value.Sessions
	if value.Sessions > 0 {
		summary.BounceRate = bounceRate(value.Bounces, value.Sessions)
		summary.AvgDuration = averageDuration(value.Duration, value.Sessions)
	}
	return summary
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

func (s *Store) loadSeries(ctx context.Context, filter resolvedFilter) ([]SeriesPoint, error) {
	filters, err := activeDimensionFilters(filter.Filter)
	if err != nil {
		return nil, err
	}
	if len(filters) > 0 {
		points, err := s.filteredDailySeries(ctx, filter, filters)
		if err != nil {
			return nil, err
		}
		return s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
			return s.filteredDailySeries(ctx, r, filters)
		})
	}
	days := naturalDays(filter.StartAt, filter.EndDate)
	granularity := strings.ToLower(strings.TrimSpace(filter.Granularity))
	if granularity == "" {
		if days <= 2 {
			granularity = "hour"
		} else if days <= 60 {
			granularity = "day"
		} else {
			granularity = "week"
		}
	}
	var points []SeriesPoint
	switch granularity {
	case "hour", "hourly":
		points, err = s.hourlySeries(ctx, filter)
		if err == nil {
			points, err = s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
				return s.hourlySeries(ctx, r)
			})
		}
	case "day", "daily":
		points, err = s.dailySeries(ctx, filter, 1)
		if err == nil {
			points, err = s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
				return s.dailySeries(ctx, r, 1)
			})
		}
	case "week", "weekly":
		points, err = s.dailySeries(ctx, filter, 7)
		if err == nil {
			points, err = s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
				return s.dailySeries(ctx, r, 7)
			})
		}
	case "month", "monthly":
		points, err = s.dailySeries(ctx, filter, 30)
		if err == nil {
			points, err = s.attachComparisonSeries(ctx, filter, points, func(r resolvedFilter) ([]SeriesPoint, error) {
				return s.dailySeries(ctx, r, 30)
			})
		}
	default:
		return nil, fmt.Errorf("%w: unsupported granularity %q", ErrInvalidSort, granularity)
	}
	if err != nil {
		return nil, err
	}
	return points, nil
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

func (s *Store) filteredDailySeries(ctx context.Context, filter resolvedFilter, filters []dimensionFilter) ([]SeriesPoint, error) {
	first := filters[0]
	args := []any{filter.SiteID, first.Dimension, first.Value,
		filter.StartAt.Format(dateLayout), filter.EndDate.AddDate(0, 0, 1).Format(dateLayout)}
	query := `SELECT dm.bucket_date,dm.pv,dm.uv,dm.ip,dm.visits
		FROM daily_metrics dm
		JOIN dimension_daily df ON df.site_id=dm.site_id
			AND df.bucket_date=dm.bucket_date
			AND df.dimension=? AND df.dimension_key=?
		WHERE dm.site_id=? AND dm.bucket_date>=? AND dm.bucket_date<?`
	for _, item := range filters[1:] {
		query += ` AND EXISTS (SELECT 1 FROM dimension_daily dx
			WHERE dx.site_id=dm.site_id AND dx.bucket_date=dm.bucket_date
			AND dx.dimension=? AND dx.dimension_key=?)`
		args = append(args, item.Dimension, item.Value)
	}
	query += ` ORDER BY dm.bucket_date LIMIT ?`
	args = append(args, MaxReportDays+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load filtered series: %w", err)
	}
	defer rows.Close()
	points := make([]SeriesPoint, 0)
	for rows.Next() {
		var day time.Time
		var point SeriesPoint
		if err := rows.Scan(&day, &point.PV, &point.UV, &point.IP, &point.Visits); err != nil {
			return nil, fmt.Errorf("scan filtered series: %w", err)
		}
		point.Start = dateAt(day, filter.Loc)
		point.End = point.Start.AddDate(0, 0, 1)
		points = append(points, point)
	}
	return points, rows.Err()
}

func (s *Store) hourlySeries(ctx context.Context, filter resolvedFilter) ([]SeriesPoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT bucket_hour,pv,uv,ip,visits
		FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?
		ORDER BY bucket_hour LIMIT ?`,
		filter.SiteID, filter.StartAt.UTC(), filter.EndAt.UTC(), MaxReportDays*24+24)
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
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return points, nil
}

func (s *Store) dailySeries(ctx context.Context, filter resolvedFilter, bucketDays int) ([]SeriesPoint, error) {
	if bucketDays <= 1 {
		rows, err := s.db.QueryContext(ctx, `SELECT bucket_date,pv,uv,ip,visits
			FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?
			ORDER BY bucket_date LIMIT ?`,
			filter.SiteID, filter.StartAt.Format(dateLayout), filter.EndDate.AddDate(0, 0, 1).Format(dateLayout), MaxReportDays+1)
		if err != nil {
			return nil, fmt.Errorf("load daily series: %w", err)
		}
		defer rows.Close()
		points := make([]SeriesPoint, 0)
		for rows.Next() {
			var day time.Time
			var point SeriesPoint
			if err := rows.Scan(&day, &point.PV, &point.UV, &point.IP, &point.Visits); err != nil {
				return nil, fmt.Errorf("scan daily series: %w", err)
			}
			point.Start = dateAt(day, filter.Loc)
			point.End = point.Start.AddDate(0, 0, 1)
			points = append(points, point)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return points, nil
	}

	rows, err := s.db.QueryContext(ctx, `SELECT bucket_date,pv,uv,ip,visits
		FROM daily_metrics WHERE site_id=? AND bucket_date>=? AND bucket_date<?
		ORDER BY bucket_date LIMIT ?`,
		filter.SiteID, filter.StartAt.Format(dateLayout), filter.EndDate.AddDate(0, 0, 1).Format(dateLayout), MaxReportDays+1)
	if err != nil {
		return nil, fmt.Errorf("load bucket series: %w", err)
	}
	defer rows.Close()
	points := make([]SeriesPoint, 0)
	index := make(map[string]int)
	for rows.Next() {
		var day time.Time
		var point Summary
		if err := rows.Scan(&day, &point.PV, &point.UV, &point.IP, &point.Visits); err != nil {
			return nil, fmt.Errorf("scan bucket series: %w", err)
		}
		day = dateAt(day, filter.Loc)
		bucketStart := filter.StartAt
		offset := naturalDays(filter.StartAt, day)
		if offset > 0 {
			bucketStart = filter.StartAt.AddDate(0, 0, ((offset-1)/bucketDays)*bucketDays)
		}
		key := bucketStart.Format(dateLayout)
		position, ok := index[key]
		if !ok {
			position = len(points)
			index[key] = position
			points = append(points, SeriesPoint{
				Start: bucketStart,
				End:   bucketStart.AddDate(0, 0, bucketDays),
			})
		}
		points[position].PV += point.PV
		points[position].UV += point.UV
		points[position].IP += point.IP
		points[position].Visits += point.Visits
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range points {
		if points[i].End.After(filter.EndAt) {
			points[i].End = filter.EndAt
		}
	}
	return points, nil
}

func (s *Store) reportVisitorSplit(ctx context.Context, siteID int64, start, end time.Time) (int64, int64, error) {
	var fresh, old int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(first_valid_at>=? AND first_valid_at<?),0),
		COALESCE(SUM(first_valid_at<?),0)
		FROM visitor_first_seen WHERE site_id=? AND first_valid_at<?`,
		start.UTC(), end.UTC(), start.UTC(), siteID, end.UTC()).Scan(&fresh, &old)
	if err != nil {
		return 0, 0, fmt.Errorf("load visitor split: %w", err)
	}
	return fresh, old, nil
}

func (s *Store) dimensionRows(
	ctx context.Context,
	reportType string,
	filter Filter,
	resolved resolvedFilter,
	total Summary,
	dimensions []string,
	fixedDimension string,
	fixedValue string,
	fallbackSort string,
) ([]ReportRow, Summary, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, Summary{}, err
	}
	if len(dimensions) == 0 {
		return []ReportRow{}, Summary{}, nil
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

	args := []any{filter.SiteID}
	clauses := []string{"site_id=?", "bucket_date>=?", "bucket_date<?"}
	args = append(args, resolved.StartAt.Format(dateLayout), resolved.EndDate.AddDate(0, 0, 1).Format(dateLayout))
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return nil, Summary{}, err
	}
	for index, item := range filters {
		alias := fmt.Sprintf("filter_%d", index)
		clauses = append(clauses, fmt.Sprintf(`EXISTS (SELECT 1 FROM dimension_daily %s
			WHERE %s.site_id=dimension_daily.site_id AND %s.bucket_date=dimension_daily.bucket_date
			AND %s.dimension=? AND %s.dimension_key=?)`, alias, alias, alias, alias, alias))
		args = append(args, item.Dimension, item.Value)
	}
	if len(dimensions) == 1 {
		clauses = append(clauses, "dimension=?")
		args = append(args, dimensions[0])
	} else {
		placeholders := make([]string, len(dimensions))
		for i, dimension := range dimensions {
			placeholders[i] = "?"
			args = append(args, dimension)
		}
		clauses = append(clauses, "dimension IN ("+strings.Join(placeholders, ",")+")")
	}
	if fixedDimension != "" {
		clauses = append(clauses, "dimension=?")
		args = append(args, fixedDimension)
	}
	if fixedValue != "" {
		values := []string{fixedValue}
		if fixedDimension == "page" || fixedDimension == "source_path" {
			values = append(values, stripURLQuery(fullPageURL(fixedValue, s.urlBase)))
		}
		clauses = append(clauses, "dimension_key IN ("+strings.TrimRight(strings.Repeat("?,", len(values)), ",")+")")
		for _, value := range values {
			args = append(args, value)
		}
	}
	order := column + " " + direction + ",dimension_key ASC"
	args = append(args, limit, offset)

	query := fmt.Sprintf(`SELECT dimension,dimension_key,label,
		COALESCE(SUM(pv),0),COALESCE(SUM(uv),0),COALESCE(SUM(ip),0),COALESCE(SUM(visits),0)
		FROM dimension_daily WHERE %s
		GROUP BY dimension,dimension_key
		ORDER BY %s LIMIT ? OFFSET ?`, strings.Join(clauses, " AND "), order)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, Summary{}, fmt.Errorf("load %s dimensions: %w", reportType, err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		var row ReportRow
		var label string
		if err := rows.Scan(&row.Dimension, &row.Key, &label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, Summary{}, fmt.Errorf("scan %s dimensions: %w", reportType, err)
		}
		if row.Label == "" {
			row.Label = label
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

func (s *Store) reportSourceRows(ctx context.Context, filter Filter, resolved resolvedFilter, total Summary) ([]ReportRow, error) {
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
	if filter.ReportType == ReportExternal {
		return s.filteredDimensionRows(ctx, filter, resolved, total, "source_type", "external", "source_domain")
	}
	if filter.ReportType == ReportInternal {
		return s.filteredDimensionRows(ctx, filter, resolved, total, "source_type", "internal", "source_domain")
	}
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportSource
	}
	rows, _, err := s.dimensionRows(ctx, reportType, filter, resolved, total, []string{dimension}, "", "", "visits")
	if err != nil {
		return nil, err
	}
	if dimension == "source_type" {
		for i := range rows {
			rows[i].Key = normalizeSourceType(rows[i].Key)
			if rows[i].Label == "" {
				rows[i].Label = sourceTypeLabel(rows[i].Key)
			}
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
		}
	}
}

func (s *Store) normalizePageFilter(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return stripURLQuery(fullPageURL(value, s.urlBase))
}

func (s *Store) filteredDimensionRows(
	ctx context.Context,
	filter Filter,
	resolved resolvedFilter,
	total Summary,
	filterDimension string,
	filterValue string,
	dimension string,
) ([]ReportRow, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, err
	}
	column, direction, err := normalizeSort(filter, map[string]string{
		"pv": "source.pv", "uv": "source.uv", "ip": "source.ip", "visits": "source.visits",
		"key": "source.dimension_key", "label": "source.label",
	}, "visits")
	if err != nil {
		return nil, err
	}
	query := fmt.Sprintf(`SELECT source.dimension,source.dimension_key,source.label,
		COALESCE(SUM(source.pv),0),COALESCE(SUM(source.uv),0),
		COALESCE(SUM(source.ip),0),COALESCE(SUM(source.visits),0)
		FROM dimension_daily source
		JOIN dimension_daily filter_row
			ON filter_row.site_id=source.site_id
			AND filter_row.bucket_date=source.bucket_date
			AND filter_row.dimension=?
			AND filter_row.dimension_key=?
		WHERE source.site_id=? AND source.dimension=?
			AND source.bucket_date>=? AND source.bucket_date<?
		GROUP BY source.dimension,source.dimension_key,source.label
		ORDER BY %s %s,source.dimension_key ASC LIMIT ? OFFSET ?`, column, direction)
	rows, err := s.db.QueryContext(ctx, query,
		filterDimension, filterValue, filter.SiteID, dimension,
		resolved.StartAt.Format(dateLayout), resolved.EndDate.AddDate(0, 0, 1).Format(dateLayout),
		limit, offset)
	if err != nil {
		return nil, fmt.Errorf("load filtered %s dimensions: %w", dimension, err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, fmt.Errorf("scan filtered dimensions: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.formatPathRows(out)
	s.applyRowShares(out, total, filter.Metric)
	return out, nil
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
	case ReportPage, ReportLanding, ReportClickmap, ReportJourney, ReportPath:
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
		"pv": "COUNT(*)", "uv": "COUNT(DISTINCT visitor_key)",
		"ip": "COUNT(DISTINCT ip_hash)", "visits": "visits", "key": "entry_path", "label": "entry_path",
	}, "visits")
	if err != nil {
		return nil, err
	}
	query := fmt.Sprintf(`SELECT entry_path,COUNT(*) visits,
		COUNT(DISTINCT visitor_key),COUNT(DISTINCT ip_hash),
		COALESCE(SUM(page_views),0)
		FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0
		GROUP BY entry_path ORDER BY %s %s,entry_path ASC LIMIT ? OFFSET ?`, column, direction)
	rows, err := s.db.QueryContext(ctx, query, filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC(), limit, offset)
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

// trend is the internal trend report implementation.
func (s *Store) trend(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportTrend, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = trendReportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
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
				if !compareEnabled {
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

// Realtime returns a bounded activity table and summary. It intentionally avoids
// unbounded scans and uses the session time index.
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
	liveEnd := time.Now().In(resolved.Loc).Truncate(time.Second).Add(time.Second)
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
	report.Summary, err = s.realtimeSummary(ctx, filter.SiteID, liveStart, liveEnd, filters)
	if err != nil {
		return Report{}, err
	}
	report.Coverage = Coverage{Start: liveStart, End: liveEnd, State: "partial", Accuracy: "exact"}
	report.Window = window
	report.Columns = realtimeColumns
	totalRows, err := s.realtimeSessionCount(ctx, filter.SiteID, liveStart, liveEnd, filters)
	if err != nil {
		return Report{}, err
	}
	report.TotalRows = &totalRows
	series, err := s.realtimeSeries(ctx, filter.SiteID, liveStart, liveEnd, filters)
	if err != nil {
		return Report{}, err
	}
	report.Series = series
	query := `SELECT s.id,s.last_seen_at,s.started_at,s.entry_path,COALESCE(s.exit_path,''),s.page_views,s.duration_ms,s.host,
		s.country,s.region,s.city,s.isp,s.os,s.browser,s.device,
		CASE WHEN v.first_valid_at>=s.started_at THEN 'new' ELSE 'old' END,
		s.entry_search_keyword,s.entry_source_domain,s.entry_source_type,COALESCE(NULLIF(s.entry_referrer,''),s.source_domain),
		` + realtimeIPAddressExpression + `
		FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.last_seen_at>=? AND s.last_seen_at<?
		AND s.is_robot=0`
	args := []any{filter.SiteID, liveStart.UTC(), liveEnd.UTC()}
	query += realtimeWhere(filters, "s")
	query += ` ORDER BY s.last_seen_at DESC LIMIT ? OFFSET ?`
	args = append(args, realtimeArgs(filters)...)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load realtime rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		var lastSeen, started time.Time
		var sessionID int64
		var durationMS int64
		var keyword, sourceDomain, sourceType, referrer, ipAddress string
		if err := rows.Scan(&sessionID, &lastSeen, &started, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&durationMS, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
			&row.OS, &row.Browser, &row.Device, &row.VisitorType, &keyword,
			&sourceDomain, &sourceType, &referrer, &ipAddress); err != nil {
			return Report{}, fmt.Errorf("scan realtime rows: %w", err)
		}
		row.Keyword = keyword
		row.Referrer = referrer
		row.Host = s.absoluteHostKey(row.Host)
		row.EntryPath = stripURLQuery(fullPageURL(row.EntryPath, s.urlBase))
		row.ExitPath = stripURLQuery(fullPageURL(row.ExitPath, s.urlBase))
		row.IPDisplay = ipAddress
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
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Visits returns historical sessions using a stable cursor over the latest
// server-received activity and database ID. It avoids offset scans and count queries.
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
		s.country,s.region,s.city,s.isp,s.os,s.browser,s.device,
		CASE WHEN v.first_valid_at>=s.started_at THEN 'new' ELSE 'old' END,
		s.entry_search_keyword,s.entry_source_domain,s.entry_source_type,COALESCE(NULLIF(s.entry_referrer,''),s.source_domain),
		` + realtimeIPAddressExpression + `
		FROM sessions s
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE s.site_id=? AND s.started_at>=? AND s.started_at<? AND s.is_robot=0`
	args := []any{filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	if filter.Cursor != "" {
		query += ` AND (s.last_seen_at<? OR (s.last_seen_at=? AND s.id<?))`
		args = append(args, cursorAt, cursorAt, cursorID)
	}
	query += realtimeWhere(filters, "s")
	args = append(args, realtimeArgs(filters)...)
	query += ` ORDER BY s.last_seen_at DESC,s.id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return Report{}, fmt.Errorf("load visit rows: %w", err)
	}
	defer rows.Close()
	var lastSeenAt time.Time
	var lastID int64
	for rows.Next() {
		if len(report.Rows) == limit {
			report.NextCursor = encodeVisitCursor(lastSeenAt, lastID)
			break
		}
		var row ReportRow
		var lastSeen, started time.Time
		var sessionID int64
		var durationMS int64
		var ipAddress string

		if err := rows.Scan(&sessionID, &started, &lastSeen, &row.EntryPath, &row.ExitPath, &row.PageViews,
			&durationMS, &row.Host, &row.Country, &row.Province, &row.City, &row.ISP,
			&row.OS, &row.Browser, &row.Device, &row.VisitorType, &row.Keyword,
			&row.SourceDomain, &row.SourceType, &row.Referrer, &ipAddress); err != nil {
			return Report{}, fmt.Errorf("scan visit rows: %w", err)
		}
		lastSeenAt, lastID = lastSeen, sessionID
		row.Host = s.absoluteHostKey(row.Host)
		row.IPDisplay = normalizeIPDisplay(ipAddress)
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
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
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
	SQL   string
	Value string
}

const realtimeIPAddressExpression = `COALESCE((SELECT NULLIF(ip_view.ip_address,'')
	FROM page_views ip_view
	WHERE ip_view.site_id=s.site_id AND ip_view.session_id=s.id AND ip_view.is_robot=0
	ORDER BY ip_view.event_time DESC,ip_view.id DESC LIMIT 1),'')`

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
		filters = append(filters, realtimeFilter{SQL: sql, Value: value})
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
	if visitorType != "" {
		if visitorType != "new" && visitorType != "old" {
			return nil, fmt.Errorf("%w: invalid visitor_type", ErrInvalidFilter)
		}
		filters = append(filters, realtimeFilter{SQL: "CASE WHEN v.first_valid_at>=s.started_at THEN 'new' ELSE 'old' END = ?", Value: visitorType})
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
	if err := add("CASE s.entry_source_type WHEN 'search' THEN '搜索引擎' WHEN 'direct' THEN '直接访问' ELSE COALESCE(NULLIF(s.entry_referrer,''),s.source_domain) END LIKE ?", filter.Source, 2048, false); err != nil {
		return nil, err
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
		filters = append(filters, realtimeFilter{SQL: "s.entry_path LIKE ?", Value: "%" + entryPath + "%"})
	}
	if err := add(realtimeIPAddressExpression+" LIKE ?", filter.IP, 45, false); err != nil {
		return nil, err
	}
	return filters, nil
}

func realtimeWhere(filters []realtimeFilter, alias string) string {
	var query strings.Builder
	for _, item := range filters {
		query.WriteString(" AND ")
		query.WriteString(strings.ReplaceAll(item.SQL, "s.", alias+"."))
	}
	return query.String()
}

func realtimeArgs(filters []realtimeFilter) []any {
	args := make([]any, 0, len(filters))
	for _, item := range filters {
		args = append(args, item.Value)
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
	query += realtimeWhere(filters, "s")
	args = append(args, realtimeArgs(filters)...)
	var total int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count realtime sessions: %w", err)
	}
	return total, nil
}

func (s *Store) realtimeSummary(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) (Summary, error) {
	query := `SELECT COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT p.ip_hash),COUNT(DISTINCT s.id)
		FROM page_views p JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0`
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters, "s")
	args = append(args, realtimeArgs(filters)...)
	var summary Summary
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&summary.PV, &summary.UV, &summary.IP, &summary.Visits); err != nil {
		return Summary{}, fmt.Errorf("load realtime summary: %w", err)
	}
	return summary, nil
}

func (s *Store) realtimeSeries(ctx context.Context, siteID int64, start, end time.Time, filters []realtimeFilter) ([]SeriesPoint, error) {
	bucket := time.Minute
	query := `SELECT
		DATE_FORMAT(p.event_time,'%Y-%m-%d %H:%i:00'),
		COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT p.ip_hash)
		FROM page_views p JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
		LEFT JOIN visitor_first_seen v ON v.site_id=s.site_id AND v.visitor_key=s.visitor_key
		WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0`
	args := []any{siteID, start.UTC(), end.UTC()}
	query += realtimeWhere(filters, "s")
	args = append(args, realtimeArgs(filters)...)
	query += ` GROUP BY DATE_FORMAT(p.event_time,'%Y-%m-%d %H:%i:00') ORDER BY 1`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load realtime series: %w", err)
	}
	defer rows.Close()
	actual := make(map[string]SeriesPoint)
	for rows.Next() {
		var key string
		var pv, uv, ip int64
		if err := rows.Scan(&key, &pv, &uv, &ip); err != nil {
			return nil, err
		}
		actual[key] = SeriesPoint{PV: pv, UV: uv, IP: ip}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	points := make([]SeriesPoint, 0, int(end.Sub(start)/bucket)+1)
	cursor := start.Truncate(time.Minute)
	for cursor.Before(end) {
		key := cursor.Format("2006-01-02 15:04:00")
		point := actual[key]
		point.Start = cursor
		point.End = cursor.Add(bucket)
		point.Visits = point.UV
		points = append(points, point)
		cursor = cursor.Add(bucket)
	}
	return points, nil
}

// Region returns geography and ISP rows backed by dimension_daily.
func (s *Store) Region(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportRegion, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	dimension := strings.TrimSpace(filter.Dimension)
	if dimension == "" {
		dimension = "region"
	}
	if dimension != "region" && dimension != "city" && dimension != "isp" {
		return Report{}, fmt.Errorf("%w: unsupported region dimension %q", ErrInvalidSort, dimension)
	}
	report.Rows, _, err = s.dimensionRows(ctx, ReportRegion, filter, resolved, report.Summary, []string{dimension}, "", "", "pv")
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

// Clickmap has no click fact table in the current schema. Returning no rows is
// honest and avoids interpreting page views as clicks.
func (s *Store) Clickmap(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportClickmap, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT page_path,COUNT(*) FROM click_facts
		WHERE site_id=? AND clicked_at>=? AND clicked_at<?
		GROUP BY page_path ORDER BY COUNT(*) DESC LIMIT 100`,
		filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC())
	if err != nil {
		return Report{}, fmt.Errorf("load clickmap rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.PV); err != nil {
			return Report{}, err
		}
		row.Key = stripURLQuery(fullPageURL(row.Key, s.urlBase))
		row.Label = row.Key
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Journey uses page views to expose bounded page-to-page transition counts.
// It is a path report, not a full session replay or unbounded sequence export.
func (s *Store) Journey(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	reportType := ReportJourney
	if filter.ReportType == ReportPath {
		reportType = ReportPath
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT
		COALESCE(prev.path,''),cur.path,COUNT(*)
		FROM page_views cur
		LEFT JOIN page_views prev ON prev.site_id=cur.site_id AND prev.session_id=cur.session_id
			AND prev.event_time<cur.event_time
			AND prev.id=(SELECT p2.id FROM page_views p2 WHERE p2.site_id=cur.site_id
				AND p2.session_id=cur.session_id AND p2.event_time<cur.event_time
				ORDER BY p2.event_time DESC,p2.id DESC LIMIT 1)
		WHERE cur.site_id=? AND cur.event_time>=? AND cur.event_time<? AND cur.is_robot=0
		GROUP BY prev.path,cur.path ORDER BY COUNT(*) DESC,cur.path ASC LIMIT ? OFFSET ?`,
		filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC(), limit, offset)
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

// Event reports use the event fact table written by custom tracker events.
func (s *Store) Event(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportEvent, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT event_key,event_name,COUNT(*),COUNT(DISTINCT visitor_key),COUNT(DISTINCT session_key)
		FROM event_facts WHERE site_id=? AND event_time>=? AND event_time<?
		GROUP BY event_key,event_name ORDER BY COUNT(*) DESC LIMIT 100`,
		filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC())
	if err != nil {
		return Report{}, fmt.Errorf("load event rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.Label, &row.PV, &row.UV, &row.Visits); err != nil {
			return Report{}, err
		}
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Conversion reports use conversion facts written by the tracker conversion API.
func (s *Store) Conversion(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportConversion, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	var conversions int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversion_facts
		WHERE site_id=? AND completed_at>=? AND completed_at<?`,
		filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()).Scan(&conversions); err != nil {
		return Report{}, err
	}
	report.Summary.Conversions = conversions
	rows, err := s.db.QueryContext(ctx, `SELECT conversion_key,COUNT(*),COUNT(DISTINCT visitor_key)
		FROM conversion_facts WHERE site_id=? AND completed_at>=? AND completed_at<?
		GROUP BY conversion_key ORDER BY COUNT(*) DESC LIMIT 100`,
		filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC())
	if err != nil {
		return Report{}, fmt.Errorf("load conversion rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.PV, &row.UV); err != nil {
			return Report{}, err
		}
		row.Label = row.Key
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	return report, nil
}

// Environment reports device, OS, browser and screen dimensions.
func (s *Store) Environment(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportEnvironment, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	dimensions := []string{"device", "os", "browser", "isp", "language", "resolution"}
	report.Rows, _, err = s.dimensionRows(ctx, ReportEnvironment, filter, resolved, report.Summary, dimensions, "", "", "pv")
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) DimensionReport(ctx context.Context, kind string, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(kind, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Rows, _, err = s.dimensionRows(ctx, kind, filter, resolved, report.Summary, []string{kind}, "", "", "ip")
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) IPReport(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportIP, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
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
	ipPattern := "%"
	if ipFilter != "" {
		ipPattern = "%" + escapeLike(ipFilter) + "%"
	}
	where := `p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0
		AND p.ip_address<>'' AND p.ip_address LIKE ?`
	args := []any{filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC(), ipPattern}
	var totalRows int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT p.ip_address) FROM page_views p WHERE `+where, args...).Scan(&totalRows); err != nil {
		return Report{}, fmt.Errorf("count IP report rows: %w", err)
	}
	report.TotalRows = &totalRows
	rows, err := s.db.QueryContext(ctx, `SELECT p.ip_address,
		COALESCE(MAX(d.country),MAX(p.country),''),COALESCE(MAX(d.region),MAX(p.region),''),COALESCE(MAX(d.isp),MAX(p.isp),''),
		COUNT(DISTINCT p.visitor_key),COUNT(*)
		FROM page_views p
		LEFT JOIN ip_dimensions d ON d.site_id=p.site_id AND d.ip_address=p.ip_address
		WHERE `+where+`
		GROUP BY p.ip_address
		ORDER BY COUNT(*) DESC,p.ip_address ASC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return Report{}, fmt.Errorf("load IP report: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.Country, &row.Province, &row.ISP, &row.UV, &row.PV); err != nil {
			return Report{}, err
		}
		row.Label = row.Key
		row.IP = 1
		row.Visits = row.PV
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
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
	query := `SELECT COALESCE(NULLIF(browser,''),'其他蜘蛛/爬虫'),COUNT(*),COUNT(DISTINCT path),COUNT(DISTINCT ip_address)
		FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=1
		GROUP BY browser ORDER BY COUNT(*) DESC,browser ASC LIMIT 100`
	rows, err := s.db.QueryContext(ctx, query, filter.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC())
	if err != nil {
		return Report{}, fmt.Errorf("load spider report: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Label, &row.CrawlCount, &row.CrawlPages, &row.CrawlerIPs); err != nil {
			return Report{}, err
		}
		row.Key = row.Label
		report.Rows = append(report.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return Report{}, err
	}
	report.Spider, err = s.spiderSummary(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt)
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func (s *Store) spiderSummary(ctx context.Context, siteID int64, start, end time.Time) (*SpiderSummary, error) {
	var summary SpiderSummary
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT browser),COUNT(*),COUNT(DISTINCT path),COUNT(DISTINCT ip_address)
		FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=1`,
		siteID, start.UTC(), end.UTC()).Scan(&summary.CrawlerTypes, &summary.CrawlCount, &summary.CrawlPages, &summary.CrawlerIPs)
	if err != nil {
		return nil, fmt.Errorf("load spider summary: %w", err)
	}
	return &summary, nil
}

// Visitor reports new/old visitor splits and returning visitor information.
func (s *Store) Visitor(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportVisitor, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	fresh, old, err := s.reportVisitorSplit(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt)
	if err != nil {
		return Report{}, err
	}
	report.Rows = []ReportRow{
		{Key: "new", Label: "新访客", Dimension: "visitor_type", UV: fresh, Share: share(fresh, fresh+old)},
		{Key: "old", Label: "老访客", Dimension: "visitor_type", UV: old, Share: share(old, fresh+old)},
	}
	return report, nil
}

// Source selects source-specific dimensions while keeping the common contract.
func (s *Store) Source(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportSource
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	rows, err := s.reportSourceRows(ctx, filter, resolved, report.Summary)
	if err != nil {
		return Report{}, err
	}
	report.Rows = rows
	return report, nil
}

// Pages returns page or domain dimensions.
func (s *Store) Pages(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	reportType := filter.ReportType
	if reportType == "" {
		reportType = ReportPage
	}
	report := s.newReport(reportType, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	dimension := "page"
	if reportType == ReportDomain {
		dimension = "host"
	}
	report.Rows, _, err = s.dimensionRows(ctx, reportType, filter, resolved, report.Summary, []string{dimension}, "", "", "pv")
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

// landing is the internal landing-page report implementation.
func (s *Store) landing(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportLanding, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Coverage = newCoverage(resolved)
	report.Columns = reportColumns
	report.Summary, err = s.loadSummary(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Series, err = s.loadSeries(ctx, resolved)
	if err != nil {
		return Report{}, err
	}
	report.Rows, err = s.landingRows(ctx, filter, resolved)
	if err != nil {
		return Report{}, err
	}
	return report, nil
}
