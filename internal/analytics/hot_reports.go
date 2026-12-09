package analytics

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gostat/internal/hotstats"
)

const hotDetailScanLimit = 10000

func (s *Store) hotRealtimeReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	window := normalizeRealtimeWindow(filter.Window)
	liveEnd := resolved.Now
	if liveEnd.Before(resolved.StartAt) {
		liveEnd = resolved.StartAt
	}
	if liveEnd.After(resolved.EndAt) {
		liveEnd = resolved.EndAt
	}
	liveStart := liveEnd.Add(-time.Duration(window) * time.Minute)
	if liveStart.Before(resolved.StartAt) {
		liveStart = resolved.StartAt
	}
	report := s.newReport(ReportRealtime, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Window = window
	report.Columns = realtimeColumns
	report.Coverage = Coverage{Start: liveStart, End: liveEnd, State: "complete", Accuracy: "estimated", Reason: "redis_realtime"}
	summary, err := s.hot.ReadRealtime(ctx, filter.SiteID, liveStart, liveEnd)
	if err != nil {
		return Report{}, fmt.Errorf("read Redis realtime: %w", err)
	}
	report.Summary = Summary{PV: summary.PV, UV: summary.UV, IP: summary.IP, Visits: summary.Visits, Sessions: summary.Visits}
	for _, point := range summary.Points {
		report.Series = append(report.Series, SeriesPoint{
			Start: point.Start, End: point.End, PV: point.PV, UV: point.UV, IP: point.IP, Visits: point.Visits,
			Coverage: &Coverage{Start: point.Start, End: point.End, State: "complete", Accuracy: "estimated", Reason: "redis_realtime"},
		})
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	filteredSummary := hasHotSessionFilters(filter)
	readLimit := limit + offset
	if filteredSummary {
		readLimit = hotDetailScanLimit
	}
	rows, err := s.hot.ReadSessions(ctx, filter.SiteID, liveStart, liveEnd, readLimit)
	if err != nil {
		return Report{}, fmt.Errorf("read Redis sessions: %w", err)
	}
	rows = filterHotSessions(rows, filter)
	total, err := s.hot.CountSessions(ctx, filter.SiteID, liveStart, liveEnd)
	if err != nil {
		return Report{}, fmt.Errorf("count Redis sessions: %w", err)
	}
	if filteredSummary {
		total = int64(len(rows))
	}
	report.TotalRows = &total
	if filteredSummary {
		report.Summary = summarizeHotSessions(rows)
		report.Coverage.Accuracy = "estimated"
		report.Coverage.Reason = "redis_realtime_filtered"
	}
	if offset > len(rows) {
		rows = nil
	} else {
		rows = rows[offset:]
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	for _, session := range rows {
		report.Rows = append(report.Rows, hotSessionRow(session, resolved.Loc))
	}
	return report, nil
}

func (s *Store) hotVisitsReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	limit, _, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportVisits, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = visitsColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	var before time.Time
	if filter.Cursor != "" {
		before, _, err = decodeVisitCursor(filter.Cursor)
		if err != nil {
			return Report{}, err
		}
	}
	rows, err := s.hot.ReadSessionsPage(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, limit+1, before)
	if err != nil {
		return Report{}, fmt.Errorf("read Redis visits: %w", err)
	}
	rows = filterHotSessions(rows, filter)
	total, err := s.hot.CountSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt)
	if err != nil {
		return Report{}, fmt.Errorf("count Redis sessions: %w", err)
	}
	report.TotalRows = &total
	if len(rows) > limit {
		report.NextCursor = encodeVisitCursor(rows[limit-1].LastSeenAt, 0)
		rows = rows[:limit]
	}
	for _, session := range rows {
		report.Rows = append(report.Rows, hotSessionRow(session, resolved.Loc))
	}
	return report, nil
}

func (s *Store) hotRecentSearchReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportRecentSearch, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	rows, err := s.hot.ReadSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, limit+offset)
	if err != nil {
		return Report{}, fmt.Errorf("read Redis recent searches: %w", err)
	}
	filtered := rows[:0]
	for _, row := range rows {
		if strings.TrimSpace(row.SearchKeyword) == "" || row.SourceType != "search" {
			continue
		}
		if filter.Keyword != "" && !strings.Contains(row.SearchKeyword, filter.Keyword) {
			continue
		}
		filtered = append(filtered, row)
	}
	total := int64(len(filtered))
	report.TotalRows = &total
	if offset > len(filtered) {
		filtered = nil
	} else {
		filtered = filtered[offset:]
	}
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	for index, session := range filtered {
		report.Rows = append(report.Rows, ReportRow{
			Rank: index + 1, Key: session.SessionKey, Label: session.SearchKeyword, Dimension: "search_keyword",
			Keyword: session.SearchKeyword, SourceType: session.SourceType, SourceDomain: session.SourceDomain,
			EntryPath: session.EntryPath, Visits: 1, UV: 1, IP: 1,
			StartedAt: session.StartedAt.In(resolved.Loc).Format(time.RFC3339Nano),
		})
	}
	return report, nil
}

func (s *Store) hotIPReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	ip, err := validateIPReportFilter(filter.IP)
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
	report := s.newReport(ReportIP, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	totalRows := int64(0)
	report.TotalRows = &totalRows
	if !start.Before(resolved.EndAt) {
		return report, nil
	}
	where := "site_id=? AND bucket_date>=? AND bucket_date<?"
	args := []any{filter.SiteID, start.Format(dateLayout), resolved.EndAt.Format(dateLayout)}
	if ip != "" {
		where += " AND ip_address LIKE ?"
		args = append(args, "%"+escapeLike(ip)+"%")
	}
	if err := s.reader().QueryRowContext(ctx, "SELECT COUNT(DISTINCT ip_address) FROM ip_daily WHERE "+where, args...).Scan(&totalRows); err != nil {
		return Report{}, err
	}
	rows, err := s.reader().QueryContext(ctx, `SELECT ip_address,MAX(country),MAX(region),MAX(isp),SUM(pv),SUM(uv),SUM(visits)
		FROM ip_daily WHERE `+where+` GROUP BY ip_address ORDER BY SUM(pv) DESC,ip_address ASC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return Report{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.Country, &row.Province, &row.ISP, &row.PV, &row.UV, &row.Visits); err != nil {
			return Report{}, err
		}
		row.Label = row.Key
		row.IP = 1
		row.Accuracy = "estimated"
		report.Rows = append(report.Rows, row)
	}
	return report, rows.Err()
}

func (s *Store) hotSpiderReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportSpider, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = spiderColumns
	report.Coverage = Coverage{Start: resolved.StartAt, End: resolved.EndAt, State: "complete", Accuracy: "estimated", Reason: "redis_aggregate"}
	rows, err := s.hot.ReadSpider(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt)
	if err != nil {
		return Report{}, fmt.Errorf("read Redis spider: %w", err)
	}
	var total spiderstatsRowTotal
	for _, row := range rows {
		total.crawls += row.Crawls
		total.pages += row.Pages
		total.ips += row.IPs
		report.Rows = append(report.Rows, ReportRow{
			Key: row.Browser, Label: row.Browser, Dimension: "spider",
			CrawlCount: row.Crawls, CrawlPages: row.Pages, CrawlerIPs: row.IPs,
			StartedAt: row.First.UTC().Format(time.RFC3339Nano), EndedAt: row.Last.UTC().Format(time.RFC3339Nano),
		})
	}
	report.Spider = &SpiderSummary{CrawlerTypes: int64(len(rows)), CrawlCount: total.crawls, CrawlPages: total.pages, CrawlerIPs: total.ips}
	for index := range report.Rows {
		report.Rows[index].Rank = index + 1
		report.Rows[index].Share = share(report.Rows[index].CrawlCount, total.crawls)
	}
	totalRows := int64(len(report.Rows))
	report.TotalRows = &totalRows
	return report, nil
}

func (s *Store) hotLoyaltyReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportLoyalty, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns
	report.Coverage = newCoverage(resolved)
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	sessions, err := s.hot.ReadSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, hotDetailScanLimit)
	if err != nil {
		return Report{}, err
	}
	sessions = filterHotSessions(sessions, filter)
	visits := map[string]int64{}
	for _, session := range sessions {
		visits[session.VisitorKey]++
	}
	counts := map[int]int64{}
	sessionCounts := map[int]int64{}
	for _, count := range visits {
		order := bucketOrder(count, 2, 5, 10)
		counts[order]++
		sessionCounts[order] += count
	}
	for order := 1; order <= 5; order++ {
		if counts[order] == 0 {
			continue
		}
		report.Rows = append(report.Rows, ReportRow{
			Key: fmt.Sprint(order), Label: visitorBucketLabel(int64(order)), Dimension: "loyalty",
			UV: counts[order], Visits: sessionCounts[order],
		})
	}
	finishHotVisitorRows(&report)
	return report, nil
}

func (s *Store) hotActivityReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	report := s.newReport(ReportActivity, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns
	report.Coverage = newCoverage(resolved)
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	sessions, err := s.hot.ReadSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, hotDetailScanLimit)
	if err != nil {
		return Report{}, err
	}
	sessions = filterHotSessions(sessions, filter)
	days := map[string]map[string]struct{}{}
	for _, session := range sessions {
		if days[session.VisitorKey] == nil {
			days[session.VisitorKey] = map[string]struct{}{}
		}
		days[session.VisitorKey][session.StartedAt.In(resolved.Loc).Format(dateLayout)] = struct{}{}
	}
	counts := map[int]int64{}
	for _, active := range days {
		order := bucketOrder(int64(len(active)), 2, 5, 10)
		counts[order]++
	}
	for order := 1; order <= 5; order++ {
		if counts[order] == 0 {
			continue
		}
		report.Rows = append(report.Rows, ReportRow{
			Key: fmt.Sprint(order), Label: visitorDayBucketLabel(int64(order)), Dimension: "activity",
			UV: counts[order], ActiveDays: int64(order),
		})
	}
	finishHotVisitorRows(&report)
	return report, nil
}

func (s *Store) hotJourneyReport(ctx context.Context, filter Filter) (Report, error) {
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
	report.Columns = reportColumns
	report.Coverage = newCoverage(resolved)
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	sessions, err := s.hot.ReadSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, hotDetailScanLimit)
	if err != nil {
		return Report{}, err
	}
	sessions = filterHotSessions(sessions, filter)
	counts := map[string]int64{}
	for _, session := range sessions {
		previous := ""
		for _, page := range session.Pages {
			counts[transitionKey(previous, page)]++
			previous = page
		}
	}
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	total := int64(len(keys))
	report.TotalRows = &total
	if offset > len(keys) {
		keys = nil
	} else {
		keys = keys[offset:]
	}
	if len(keys) > limit {
		keys = keys[:limit]
	}
	for index, key := range keys {
		previous, path, _ := strings.Cut(key, "\x00")
		report.Rows = append(report.Rows, ReportRow{
			Rank: index + 1, Key: key, Label: transitionLabel(previous, path),
			Dimension: "journey", Visits: counts[key],
		})
	}
	return report, nil
}

func bucketOrder(value, two, five, ten int64) int {
	switch {
	case value <= 1:
		return 1
	case value <= two:
		return 2
	case value <= five:
		return 3
	case value <= ten:
		return 4
	default:
		return 5
	}
}

func finishHotVisitorRows(report *Report) {
	total := int64(0)
	for _, row := range report.Rows {
		total += row.UV
	}
	for index := range report.Rows {
		report.Rows[index].Rank = index + 1
		report.Rows[index].Share = share(report.Rows[index].UV, total)
	}
	rows := int64(len(report.Rows))
	report.TotalRows = &rows
	report.Coverage.Accuracy = "estimated"
	report.Coverage.Reason = "redis_recent_detail"
}

type spiderstatsRowTotal struct {
	crawls, pages, ips int64
}

func hotSessionRow(session hotstats.SessionRow, loc *time.Location) ReportRow {
	row := ReportRow{
		Key: session.SessionKey, Label: session.EntryPath, Host: session.Host,
		Country: session.Country, Province: session.Region, City: session.City, ISP: session.ISP,
		OS: session.OS, Browser: session.Browser, Device: session.Device, UserAgent: session.UserAgent,
		Keyword: session.SearchKeyword, SourceType: session.SourceType, SourceDomain: session.SourceDomain,
		EntryPath: session.EntryPath, PageViews: session.PageViews, IPDisplay: session.IPAddress,
		VisitorType: session.VisitorType,
		FirstSeenAt: formatOptionalSessionTime(session.VisitorFirstSeen, loc),
		StartedAt:   session.StartedAt.In(loc).Format(time.RFC3339Nano),
		EndedAt:     session.LastSeenAt.In(loc).Format(time.RFC3339Nano),
		PV:          session.PageViews, UV: 1, IP: 1, Visits: 1,
	}
	if !session.EndedAt.IsZero() || session.DurationMS > 0 {
		duration := float64(session.DurationMS) / 1000
		row.Duration = &duration
	}
	if len(session.Pages) > 0 {
		row.ExitPath = session.Pages[len(session.Pages)-1]
	}
	return row
}

func formatOptionalSessionTime(value time.Time, loc *time.Location) string {
	if value.IsZero() {
		return ""
	}
	return value.In(loc).Format(time.RFC3339Nano)
}

func filterHotSessions(rows []hotstats.SessionRow, filter Filter) []hotstats.SessionRow {
	out := rows[:0]
	for _, row := range rows {
		if filter.IP != "" && !strings.Contains(row.IPAddress, filter.IP) {
			continue
		}
		if filter.Device != "" && row.Device != filter.Device {
			continue
		}
		if filter.Browser != "" && row.Browser != filter.Browser {
			continue
		}
		if filter.OS != "" && row.OS != filter.OS {
			continue
		}
		if filter.Region != "" && row.Region != filter.Region && row.Country != filter.Region {
			continue
		}
		if filter.Host != "" && row.Host != filter.Host {
			continue
		}
		if filter.EntryPath != "" && !strings.Contains(row.EntryPath, filter.EntryPath) {
			continue
		}
		if filter.Source != "" && row.SourceType != filter.Source {
			continue
		}
		out = append(out, row)
	}
	return out
}

func hasHotSessionFilters(filter Filter) bool {
	return filter.IP != "" || filter.Device != "" || filter.Browser != "" || filter.OS != "" ||
		filter.Source != "" || filter.Region != "" || filter.Host != "" || filter.EntryPath != ""
}

func summarizeHotSessions(rows []hotstats.SessionRow) Summary {
	visitors, ips := map[string]struct{}{}, map[string]struct{}{}
	var pv int64
	for _, row := range rows {
		pv += row.PageViews
		if row.VisitorKey != "" {
			visitors[row.VisitorKey] = struct{}{}
		}
		if row.IPAddress != "" {
			ips[row.IPAddress] = struct{}{}
		}
	}
	return Summary{PV: pv, UV: int64(len(visitors)), IP: int64(len(ips)), Visits: int64(len(rows)), Sessions: int64(len(rows))}
}
