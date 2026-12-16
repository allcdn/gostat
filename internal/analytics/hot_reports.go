package analytics

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"gostat/internal/dimensionfacts"
	"gostat/internal/domain"
	"gostat/internal/hotstats"
	"gostat/internal/spiderstats"
)

const hotDetailScanLimit = 10000

func (s *Store) hotRealtimeReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	if _, err := realtimeFilters(filter, time.Time{}); err != nil {
		return Report{}, err
	}
	filter.IP, err = validateIPReportFilter(filter.IP)
	if err != nil {
		return Report{}, err
	}
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return Report{}, err
	}
	window := normalizeRealtimeWindow(filter.Window)
	// Redis 只有整分钟计数，卡片、会话和曲线共用最近已结束的分钟桶。
	liveEnd := resolved.Now.Truncate(time.Minute)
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
	filteredSummary := hasHotSessionFilters(filter)
	var rows []hotstats.SessionRow
	var total int64
	var detailComplete, indexMissing bool
	if filteredSummary {
		// 筛选同时作用于会话、卡片和趋势，仍需读取有界候选集。
		indexEnd := liveEnd.Add(-time.Nanosecond)
		rows, err = s.hot.ReadSessions(ctx, filter.SiteID, liveStart, indexEnd, hotDetailScanLimit)
		if err != nil {
			return Report{}, fmt.Errorf("read Redis sessions: %w", err)
		}
		total, err = s.hot.CountSessions(ctx, filter.SiteID, liveStart, indexEnd)
		if err != nil {
			return Report{}, fmt.Errorf("count Redis sessions: %w", err)
		}
		rows = slices.DeleteFunc(rows, func(row hotstats.SessionRow) bool {
			return row.LastSeenAt.Before(liveStart) || !row.LastSeenAt.Before(liveEnd)
		})
		detailComplete = int64(len(rows)) == total
	} else {
		page, err := s.hot.ReadRealtimeSessionPage(ctx, filter.SiteID, liveStart, liveEnd, limit, offset)
		if err != nil {
			return Report{}, fmt.Errorf("read Redis realtime page: %w", err)
		}
		rows, total = page.Rows, page.Total
		detailComplete, indexMissing = !page.Incomplete, page.IndexMissing
	}
	if len(rows) > 0 {
		cutoff, err := s.ipAddressCutoff(ctx, filter.SiteID)
		if err != nil {
			return Report{}, err
		}
		applySessionIPCutoff(rows, cutoff)
	}
	trafficCovered := summary.PV >= total && realtimeHLLPresent(summary)
	if filteredSummary {
		// 对照全站分钟 PV。索引丢失或会话在窗口之后继续访问，都会造成候选集遗漏。
		var minPV, maxPV int64
		for _, row := range rows {
			if row.StartedAt.Before(liveStart) {
				// 至少一页在窗口前；在窗口内由页面浏览更新了该索引。
				minPV++
				maxPV += max(0, row.PageViews-1)
			} else {
				minPV += row.PageViews
				maxPV += row.PageViews
			}
		}
		trafficCovered = trafficCovered && detailComplete && minPV <= summary.PV && summary.PV <= maxPV
		rows = filterHotSessions(rows, filter)
		total = int64(len(rows))
		report.Coverage.Reason = "redis_realtime_filtered"
		if trafficCovered {
			report.Summary, report.Series, trafficCovered = filteredRealtimeTraffic(rows, liveStart, liveEnd)
			if trafficCovered && report.Series == nil {
				report.Series = []SeriesPoint{}
				report.markUnavailable(errDetailCoverage.Error(), "series")
				report.Coverage.State = "partial"
			}
		}
		rows = rows[min(offset, len(rows)):min(offset+limit, len(rows))]
	}
	for _, session := range rows {
		report.Rows = append(report.Rows, hotSessionRow(session, resolved.Loc))
	}
	s.markHotEviction(ctx, &report)
	if indexMissing && (summary.PV > 0 || summary.UV > 0 || summary.IP > 0 || summary.Visits > 0 || report.Coverage.Reason == "redis_eviction") {
		detailComplete = false
	}
	if detailComplete {
		report.TotalRows = &total
	} else {
		report.markUnavailable(errDetailCoverage.Error(), "total")
		report.Coverage.State = "partial"
	}
	if !trafficCovered || (report.Coverage.Reason == "redis_eviction" && report.Summary.PV == 0) {
		report.markUnavailable(errDetailCoverage.Error(), "summary", "series")
		report.Summary, report.Series = Summary{}, []SeriesPoint{}
		report.Coverage.State, report.Coverage.Accuracy, report.Coverage.Reason = "partial", "unavailable", errDetailCoverage.Error()
	}
	report.Summary.Coverage = &report.Coverage
	return report, nil
}

func realtimeHLLPresent(summary hotstats.RealtimeSummary) bool {
	for _, point := range summary.Points {
		if (point.PV > 0) != (point.UV > 0) || (point.PV > 0) != (point.IP > 0) || point.PV < point.Visits ||
			(point.PV > 0 && (summary.UV == 0 || summary.IP == 0)) {
			return false
		}
	}
	return true
}

// 窗口内开始的会话可贡献总数；跨分钟的多页会话缺少逐页时间，只保留汇总。
func filteredRealtimeTraffic(rows []hotstats.SessionRow, start, end time.Time) (Summary, []SeriesPoint, bool) {
	minutes := make([][]hotstats.SessionRow, int(end.Sub(start)/time.Minute))
	seriesOK := true
	for _, row := range rows {
		if row.StartedAt.Before(start) || !row.StartedAt.Before(end) || row.LastSeenAt.Before(row.StartedAt) ||
			row.PageViews < 1 || row.VisitorKey == "" || row.IPAddress == "" {
			return Summary{}, nil, false
		}
		minute := row.StartedAt.Truncate(time.Minute)
		if row.PageViews > 1 && !row.LastSeenAt.Truncate(time.Minute).Equal(minute) {
			seriesOK = false
			continue
		}
		slot := int(minute.Sub(start) / time.Minute)
		if slot < 0 || slot >= len(minutes) {
			return Summary{}, nil, false
		}
		minutes[slot] = append(minutes[slot], row)
	}
	summary := summarizeHotSessions(rows)
	if !seriesOK {
		return summary, nil, true
	}
	points := make([]SeriesPoint, len(minutes))
	for i, sessions := range minutes {
		s := summarizeHotSessions(sessions)
		at := start.UTC().Add(time.Duration(i) * time.Minute)
		points[i] = SeriesPoint{Start: at, End: at.Add(time.Minute), PV: s.PV, UV: s.UV, IP: s.IP, Visits: s.Visits,
			Coverage: &Coverage{Start: at, End: at.Add(time.Minute), State: "complete", Accuracy: "estimated", Reason: "redis_realtime_filtered"}}
	}
	return summary, points, true
}

func (s *Store) hotVisitsReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	page, err := parseDetailPage(ReportVisits, filter)
	if err != nil {
		return Report{}, err
	}
	limit := page.limit
	before := hotstats.VisitPosition{Inclusive: page.inclusive}
	if page.cursor != "" {
		before.At, before.SessionKey, err = decodeHotCursor(ReportVisits, page.cursor)
		if err != nil {
			return Report{}, err
		}
	}
	report := s.newReport(ReportVisits, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = visitsColumns
	filtered := hasHotSessionFilters(filter)
	if filtered {
		if filter.IP != "" {
			return Report{}, fmt.Errorf("%w: historical sessions do not support IP lookups", ErrInvalidFilter)
		}
		if _, err := realtimeFilters(filter, resolved.StartAt); err != nil {
			return Report{}, err
		}
		if _, _, err := comparisonRange(resolved); err != nil {
			return Report{}, err
		}
		report.Coverage = newCoverage(resolved)
		report.Coverage.State, report.Coverage.Accuracy, report.Coverage.Reason = "partial", "estimated", "redis_detail_filtered"
	} else if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if s.hot == nil {
		if page.seek {
			return Report{}, ErrPageSeekUnavailable
		}
		report.markUnavailable(errDetailCoverage.Error(), "rows", "total")
		if filtered {
			report.markUnavailable(errDetailCoverage.Error(), "summary")
			report.Coverage.Accuracy, report.Summary.Coverage = "unavailable", &report.Coverage
		}
		return report, nil
	}
	s.markHotEviction(ctx, &report)
	total, err := s.hot.CountSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt.Add(-time.Nanosecond))
	if err != nil {
		return Report{}, fmt.Errorf("count Redis sessions: %w", err)
	}
	budget := hotDetailScanLimit
	// 列表优先，从请求游标开始。筛选汇总与列表共用预算，不累加不同页的唯一数。
	scan := func(pos hotstats.VisitPosition, skip, want int) ([]hotstats.SessionRow, hotstats.VisitPosition, bool, error) {
		var rows []hotstats.SessionRow
		var missing bool
		for budget > 0 {
			n := min(budget, hotstats.VisitBatchSize)
			positionsOnly := !filtered && skip > 0
			if positionsOnly {
				n = min(n, skip)
			} else if !filtered {
				n = min(n, want+1-len(rows))
			}
			batch, err := s.hot.ReadVisitsBatch(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, pos, n, positionsOnly)
			if err != nil {
				return nil, hotstats.VisitPosition{}, false, fmt.Errorf("read Redis visits: %w", err)
			}
			budget -= batch.Scanned
			if positionsOnly {
				skip -= batch.Scanned
			} else {
				missing = missing || len(batch.Rows) < batch.Scanned
				matched := filterHotSessions(batch.Rows, filter)
				drop := min(skip, len(matched))
				skip -= drop
				rows = append(rows, matched[drop:]...)
			}
			if len(rows) > want {
				last := rows[want-1]
				return rows[:want], hotstats.VisitPosition{At: last.LastSeenAt, SessionKey: last.SessionKey}, missing, nil
			}
			pos = batch.Next
			if pos.SessionKey == "" {
				break
			}
		}
		// 稀疏筛选扫满预算仍可能有命中，从最后扫描位置继续，不能假报末页。
		return rows, pos, missing, nil
	}
	skip := page.skip()
	// 明细散列可能先过期，索引计数仍可用于排除越界页。
	var rows []hotstats.SessionRow
	var next hotstats.VisitPosition
	var missing bool
	if skip == 0 || int64(skip) < total {
		if skip >= budget {
			return Report{}, ErrPageSeekUnavailable
		}
		rows, next, missing, err = scan(before, skip, limit)
		if page.seek && errors.Is(err, hotstats.ErrSessionDetailCoverage) {
			return Report{}, ErrPageSeekUnavailable
		}
		if err != nil {
			return Report{}, err
		}
	}
	if page.seek && (missing || (next.SessionKey != "" && len(rows) < limit)) {
		return Report{}, ErrPageSeekUnavailable
	}
	if page.seek && !filtered && int64(len(rows)) != min(int64(limit), max(0, total-int64(skip))) {
		return Report{}, ErrPageSeekUnavailable
	}
	if len(rows) != 0 {
		first := rows[0]
		report.CurrentCursor = page.current(ReportVisits, encodeHotCursor(ReportVisits, first.LastSeenAt, first.SessionKey))
	}
	if next.SessionKey != "" {
		report.NextCursor = encodeHotCursor(ReportVisits, next.At, next.SessionKey)
	}
	if filtered {
		all, complete := rows, !missing && skip == 0 && before.SessionKey == "" && next.SessionKey == ""
		if !complete && !missing && budget > 0 && total <= int64(budget) {
			var rest hotstats.VisitPosition
			all, rest, missing, err = scan(hotstats.VisitPosition{}, 0, budget)
			if err != nil {
				return Report{}, err
			}
			complete = rest.SessionKey == "" && !missing
		}
		if complete {
			total = int64(len(all))
			report.TotalRows, report.Summary = &total, summarizeHotSessions(all)
		} else {
			report.Coverage.Accuracy = "unavailable"
			report.markUnavailable(errDetailCoverage.Error(), "summary", "total")
		}
		report.Summary.Coverage = &report.Coverage
	} else if missing {
		report.Coverage.State = "partial"
		report.markUnavailable(errDetailCoverage.Error(), "total")
	} else {
		report.TotalRows = &total
	}
	delete(report.Unavailable, "rows")
	for _, row := range rows {
		// 历史会话仅展示地域，完整地址只在实时和 IP 报表返回。
		row.IPAddress = ""
		report.Rows = append(report.Rows, hotSessionRow(row, resolved.Loc))
	}
	return report, nil
}

// 离开时间不是地址的观测时间。旧会话没有观测字段，只展示起点仍在保留期内的地址。
func applySessionIPCutoff(rows []hotstats.SessionRow, cutoff time.Time) {
	for i := range rows {
		seen := rows[i].IPSeenAt
		if seen.IsZero() {
			seen = rows[i].StartedAt
		}
		if seen.Before(cutoff) {
			rows[i].IPAddress = ""
		}
	}
}

func (s *Store) hotRecentSearchReport(ctx context.Context, filter Filter) (Report, error) {
	resolved, err := resolveFilter(filter, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	p, err := parseDetailPage(ReportRecentSearch, filter)
	if err != nil {
		return Report{}, err
	}
	before := hotstats.VisitPosition{Inclusive: p.inclusive}
	if p.cursor != "" {
		before.At, before.SessionKey, err = decodeHotCursor(ReportRecentSearch, p.cursor)
		if err != nil {
			return Report{}, err
		}
	}
	report := s.newReport(ReportRecentSearch, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns
	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	missingDetail := func() (Report, error) {
		if p.seek {
			return Report{}, ErrPageSeekUnavailable
		}
		report.markUnavailable(errDetailCoverage.Error(), "rows", "total")
		return report, nil
	}
	if s.hot == nil {
		return missingDetail()
	}
	s.markHotEviction(ctx, &report)
	var selectRows func([]hotstats.SessionRow) []hotstats.SessionRow
	if hasHotSessionFilters(filter) {
		selectRows = func(rows []hotstats.SessionRow) []hotstats.SessionRow { return filterHotSessions(rows, filter) }
	}
	page, err := s.hot.ReadRecentSearchPage(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt, before, p.limit, p.offset, selectRows)
	if err != nil {
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		if p.seek && !errors.Is(err, hotstats.ErrSessionDetailCoverage) {
			return Report{}, fmt.Errorf("read Redis recent search: %w", err)
		}
		return missingDetail()
	}
	// 空索引不能区分过期和无搜索；有覆盖的零流量、完整候选筛选后为空、或翻过末页才是已知的零。
	knownEmpty := selectRows == nil && report.Summary.PV == 0 && report.Coverage.Start.Equal(resolved.StartAt) && report.Coverage.End.Equal(resolved.EndAt) &&
		(report.Coverage.State == "complete" || resolved.StartAt.AddDate(0, 0, 1).Equal(resolved.EndAt)) && report.Coverage.Reason != "redis_eviction"
	if page.Candidates == 0 && !knownEmpty {
		return missingDetail()
	}
	if page.Next.SessionKey != "" {
		report.NextCursor = encodeHotCursor(ReportRecentSearch, page.Next.At, page.Next.SessionKey)
	}
	if len(page.Rows) != 0 {
		first := page.Rows[0]
		report.CurrentCursor = p.current(ReportRecentSearch, encodeHotCursor(ReportRecentSearch, first.StartedAt, first.SessionKey))
	}
	report.TotalRows = page.TotalRows
	if p.seek && page.TotalRows == nil {
		report.markUnavailable(errDetailCoverage.Error(), "total")
	}
	// 搜索会话明细独立于周期汇总，即使多维摘要不可用也能返回匹配的行。
	delete(report.Unavailable, "rows")
	for index, session := range page.Rows {
		engine := session.SearchEngine
		if engine == "" {
			engine = analyticsSearchEngine(session.SourceDomain)
		}
		report.Rows = append(report.Rows, ReportRow{
			Rank: p.offset + index + 1, Key: session.SessionKey, Label: session.SearchKeyword, Dimension: "search_keyword",
			Keyword: session.SearchKeyword, SearchEngine: engine,
			SourceType: session.SourceType, SourceDomain: session.SourceDomain,
			EntryPath: session.EntryPath, Visits: 1, UV: 1, IP: 1,
			StartedAt: session.StartedAt.In(resolved.Loc).Format(time.RFC3339Nano),
		})
	}
	return report, nil
}

func (s *Store) hotIPReport(ctx context.Context, filter Filter) (Report, error) {
	filter.ReportType = ReportIP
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
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	s, release, err := s.readSnapshot(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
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
	for _, f := range filters {
		if f.Dimension != "region" {
			report.markUnavailable(errJointDimension.Error(), "rows", "total")
			return report, nil
		}
	}
	delete(report.Unavailable, "rows")
	totalRows := int64(0)
	report.TotalRows = &totalRows
	if !start.Before(resolved.EndAt) {
		return report, nil
	}
	where := "site_id=? AND bucket_date>=? AND bucket_date<?"
	args := []any{filter.SiteID, start.In(cutoff.Location()).Format(dateLayout), resolved.EndAt.In(cutoff.Location()).Format(dateLayout)}
	if len(filters) > 0 {
		where += " AND COALESCE(NULLIF(CONCAT_WS(' / ',NULLIF(country,''),NULLIF(region,'')),''),'未知')=BINARY ?"
		args = append(args, filters[0].Value)
	}
	if ip != "" {
		where += " AND ip_address LIKE ?"
		args = append(args, "%"+escapeLike(ip)+"%")
	}
	// 排名第一的行同时携带总数，翻过末页也不必再次分组扫描。
	rows, err := s.reader().QueryContext(ctx, `WITH ranked AS (
		SELECT ip_address,MAX(country) country,MAX(region) region,MAX(isp) isp,SUM(pv) pv,SUM(uv) uv,SUM(visits) visits,
		COUNT(*) OVER () total, ROW_NUMBER() OVER (ORDER BY SUM(pv) DESC,ip_address) pos
		FROM ip_daily WHERE `+where+` GROUP BY ip_address)
		SELECT ip_address,country,region,isp,pv,uv,visits,total,pos FROM ranked WHERE pos=1 OR (pos>? AND pos<=?) ORDER BY pos`,
		append(args, offset, offset+limit)...)
	if err != nil {
		return Report{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Key, &row.Country, &row.Province, &row.ISP, &row.PV, &row.UV, &row.Visits, &totalRows, &row.Rank); err != nil {
			return Report{}, err
		}
		if row.Rank <= offset {
			continue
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
	report.SpiderRuleVersion = domain.RobotRuleVersion
	report.Coverage = Coverage{Start: resolved.StartAt, End: resolved.EndAt, State: "complete", Accuracy: "exact"}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	for _, f := range filters {
		if f.Dimension != "browser" {
			report.markUnavailable(errJointDimension.Error(), "spider", "rows")
			report.Coverage.Accuracy = "unavailable"
			report.Coverage.Reason = errJointDimension.Error()
			return report, nil
		}
	}
	if s.db == nil {
		return Report{}, ErrNilDatabase
	}
	readLive := func(start, end time.Time) ([]spiderstats.Snapshot, error) {
		rows, err := s.hot.ReadSpider(ctx, filter.SiteID, start, end)
		if err != nil {
			return nil, err
		}
		live := make([]spiderstats.Snapshot, 0, len(rows))
		for _, row := range rows {
			live = append(live, row.Snapshot)
		}
		return live, nil
	}
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
	data, err := spiderstats.ReadSnapshots(ctx, view.readTx, filter.SiteID, resolved.StartAt, resolved.EndAt, resolved.Now, strings.TrimSpace(filter.Browser), readLive)
	if err != nil {
		return Report{}, fmt.Errorf("read persisted spider buckets: %w", err)
	}
	total := data.Total
	if !total.RetainedFrom.IsZero() {
		report.Coverage.Start, report.Coverage.State, report.Coverage.Reason = total.RetainedFrom, "partial", "spider_retention"
		if !total.RetainedFrom.Before(resolved.EndAt) {
			report.Coverage.Accuracy = "unavailable"
			report.markUnavailable("spider_retention", "spider", "rows")
			return report, nil
		}
	}
	if data.PagesMissing {
		report.markUnavailable("spider_identity_unavailable", "spider.crawl_pages")
	}
	if data.IPsMissing {
		report.markUnavailable("spider_identity_unavailable", "spider.crawler_ips")
	}
	if data.PagesMissing || data.IPsMissing {
		report.Coverage.State, report.Coverage.Reason = "partial", "spider_identity_unavailable"
	}
	if data.HotUnavailable {
		report.Coverage.State, report.Coverage.Reason = "partial", "spider_hot_unavailable"
		report.markUnavailable("spider_hot_unavailable", "spider.live")
		report.Warnings = append(report.Warnings, "实时蜘蛛数据暂不可读，仅展示已落库的抓取记录。")
		if len(data.Rows) == 0 {
			report.markUnavailable("spider_hot_unavailable", "spider", "rows")
			report.Coverage.Accuracy = "unavailable"
			return report, nil
		}
	} else {
		s.markHotEviction(ctx, &report)
	}
	for index, row := range data.Rows[:min(len(data.Rows), 100)] {
		report.Rows = append(report.Rows, ReportRow{
			Key: row.Name, Label: row.Name, Dimension: "spider", Rank: index + 1, Share: share(row.Crawls, total.Crawls),
			CrawlCount: row.Crawls, CrawlPages: row.Pages, CrawlerIPs: row.IPs,
			StartedAt: row.First.UTC().Format(time.RFC3339Nano), EndedAt: row.Last.UTC().Format(time.RFC3339Nano),
		})
	}
	totalRows := int64(len(data.Rows))
	report.Spider = &SpiderSummary{CrawlerTypes: totalRows, CrawlCount: total.Crawls, CrawlPages: total.Pages, CrawlerIPs: total.IPs}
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
	sessions, err := s.hotCohortSessions(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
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
	sessions, err := s.hotCohortSessions(ctx, &report, resolved)
	if err != nil {
		return Report{}, err
	}
	days := map[string]map[string]struct{}{}
	for _, session := range sessions {
		if days[session.VisitorKey] == nil {
			days[session.VisitorKey] = map[string]struct{}{}
		}
		days[session.VisitorKey][session.StartedAt.In(resolved.Loc).Format(dateLayout)] = struct{}{}
	}
	counts := map[int]int64{}
	dayTotals := map[int]int64{}
	for _, active := range days {
		order := bucketOrder(int64(len(active)), 2, 5, 10)
		counts[order]++
		dayTotals[order] += int64(len(active))
	}
	for order := 1; order <= 5; order++ {
		if counts[order] == 0 {
			continue
		}
		report.Rows = append(report.Rows, ReportRow{
			Key: fmt.Sprint(order), Label: visitorDayBucketLabel(int64(order)), Dimension: "activity",
			UV: counts[order], ActiveDays: dayTotals[order],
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
	sessions, err := s.hot.ReadSessions(ctx, filter.SiteID, resolved.StartAt, resolved.EndAt.Add(-time.Nanosecond), hotDetailScanLimit)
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

func (s *Store) hotCohortSessions(ctx context.Context, report *Report, r resolvedFilter) ([]hotstats.SessionRow, error) {
	// 读取索引的上界是闭区间。结束日的下一天零点不属于查询周期。
	end := r.EndAt.Add(-time.Nanosecond)
	n, err := s.hot.CountSessions(ctx, r.SiteID, r.StartAt, end)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		if report.Summary.Visits > 0 || report.Summary.PV > 0 || !report.Coverage.End.After(report.Coverage.Start) {
			report.markUnavailable(errDetailCoverage.Error(), "rows", "total")
		}
		return nil, nil
	}
	rows, err := s.hot.ReadSessions(ctx, r.SiteID, r.StartAt, end, hotDetailScanLimit)
	if err != nil {
		return nil, err
	}
	if int64(len(rows)) != n || n < report.Summary.Visits {
		report.Warnings = append(report.Warnings, "分布仅包含当前可读取的近期会话，不代表所选周期的全部访客。")
	}
	var unknown bool
	rows = slices.DeleteFunc(rows, func(row hotstats.SessionRow) bool {
		if row.VisitorKey == "" || ((r.Visitor != "" || r.VisitorType != "") && row.VisitorFirstSeen.IsZero()) {
			unknown = true
			return true
		}
		return row.StartedAt.Before(r.StartAt) || !row.StartedAt.Before(r.EndAt)
	})
	if unknown {
		report.Warnings = append(report.Warnings, "部分会话缺少匿名访客或首次来访记录，未计入访客分布。")
	}
	if r.Visitor != "" || r.VisitorType != "" {
		for i := range rows {
			if rows[i].VisitorFirstSeen.Before(r.StartAt) {
				rows[i].VisitorType = "old"
			} else {
				rows[i].VisitorType = "new"
			}
		}
	}
	rows = filterHotSessions(rows, r.Filter)
	if len(rows) > 0 {
		delete(report.Unavailable, "rows")
	} else if len(report.Warnings) > 0 {
		report.markUnavailable(errDetailCoverage.Error(), "rows", "total")
	}
	return rows, nil
}

func finishHotVisitorRows(report *Report) {
	if report.Unavailable["rows"] != "" {
		return
	}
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
	report.Coverage.State = "partial"
	report.Coverage.Accuracy = "estimated"
	report.Coverage.Reason = "redis_recent_detail"
}

func (s *Store) markHotEviction(ctx context.Context, report *Report) {
	if s == nil || s.hot == nil || report == nil {
		return
	}
	evicted, err := s.hot.EvictedKeys(ctx)
	if err != nil || evicted == 0 {
		return
	}
	report.Coverage.State = "partial"
	report.Coverage.Reason = "redis_eviction"
	report.Warnings = append(report.Warnings, fmt.Sprintf(
		"Redis 已淘汰 %d 个 Key，数据恢复中，实时或近期明细可能不完整；系统不会用缺失的热 Key 覆盖 MariaDB 聚合。", evicted))
}

func hotSessionRow(session hotstats.SessionRow, loc *time.Location) ReportRow {
	row := ReportRow{
		Key: session.SessionKey, Label: session.EntryPath, Host: domain.CanonicalHost(session.Host),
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
		if filter.Region != "" && row.Region != filter.Region && row.Country != filter.Region && dimensionfacts.RegionLabel(row.Country, row.Region) != filter.Region {
			continue
		}
		if filter.Host != "" && domain.CanonicalHost(row.Host) != domain.CanonicalHost(filter.Host) {
			continue
		}
		if filter.EntryPath != "" && !strings.Contains(row.EntryPath, filter.EntryPath) {
			continue
		}
		if filter.Source != "" && !hotSessionSourceMatches(row, filter.Source) {
			continue
		}
		visitorType := strings.ToLower(strings.TrimSpace(filter.VisitorType))
		if visitorType == "" {
			visitorType = strings.ToLower(strings.TrimSpace(filter.Visitor))
		}
		if visitorType != "" && row.VisitorType != visitorType {
			continue
		}
		if filter.Keyword != "" && !strings.Contains(row.SearchKeyword, filter.Keyword) {
			continue
		}
		out = append(out, row)
	}
	return out
}

func hotSessionSourceMatches(row hotstats.SessionRow, value string) bool {
	source := hotSourceFilter(value)
	if source != "unknown" || strings.EqualFold(strings.TrimSpace(value), "unknown") {
		return row.SourceType == source
	}
	return strings.Contains(row.SourceDomain, strings.TrimSpace(value))
}

func hotSourceFilter(value string) string {
	switch strings.TrimSpace(value) {
	case "直接访问":
		return "direct"
	case "搜索引擎":
		return "search"
	case "外部链接":
		return "external"
	case "站内跳转":
		return "internal"
	default:
		return normalizeSourceType(value)
	}
}

func hasHotSessionFilters(filter Filter) bool {
	return filter.IP != "" || filter.Device != "" || filter.Browser != "" || filter.OS != "" ||
		filter.Source != "" || filter.Region != "" || filter.Host != "" || filter.EntryPath != "" ||
		filter.VisitorType != "" || filter.Visitor != "" || filter.Keyword != ""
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
