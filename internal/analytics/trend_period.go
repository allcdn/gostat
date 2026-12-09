package analytics

import (
	"context"
	"fmt"
	"sort"
	"time"

	"gostat/internal/hotstats"
)

// 当前期和比较期独立选择数据源；全站快照不能覆盖筛选结果。
func (s *Store) trendPeriod(ctx context.Context, r resolvedFilter) (Report, error) {
	r.Compare, r.ReportType = "", ReportTrend
	report := s.newReport(ReportTrend, r.Filter)
	filters, err := activeDimensionFilters(r.Filter)
	if err != nil {
		return Report{}, err
	}
	if s.hllOnly {
		for _, f := range filters {
			if f.Dimension == "visitor_type" {
				return s.aggregateCohortTrend(ctx, r, f.Value, len(filters) > 1)
			}
		}
	}
	if err := s.fillSummary(ctx, &report, r); err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, r); err != nil {
		return Report{}, err
	}
	hotMode := s.hllOnly || s.hot != nil
	if len(filters) == 0 && (hotMode || report.Granularity == "hour") {
		if err := s.recoverSiteTrend(ctx, r, &report); err != nil {
			return Report{}, err
		}
	}
	if hotMode && !report.Coverage.End.After(report.Coverage.Start) && report.Unavailable["summary"] == "" {
		report.Summary.Coverage.Accuracy, report.Summary.Coverage.Reason = "unavailable", errDetailCoverage.Error()
		report.Coverage = *report.Summary.Coverage
		report.markUnavailable(errDetailCoverage.Error(), "summary")
		if len(report.Series) == 0 {
			report.markUnavailable(errDetailCoverage.Error(), "series", "rows")
		}
	}
	return report, nil
}

func hotTrendPoint(p hotstats.AggregatePoint, start, end time.Time) (SeriesPoint, bool) {
	if p.PV <= 0 || p.UV <= 0 || p.IP <= 0 || p.Visits < 0 || p.Visits > p.PV || p.Start.Before(start) || p.End.After(end) || !p.End.After(p.Start) {
		return SeriesPoint{}, false
	}
	return SeriesPoint{Start: p.Start.UTC(), End: p.End.UTC(), PV: p.PV, UV: p.UV, IP: p.IP, Visits: p.Visits,
		Coverage: &Coverage{Start: p.Start, End: p.End, State: "partial", Accuracy: "estimated", Reason: "redis_hot_fallback"}}, true
}

func sortTrendPoints(points []SeriesPoint) {
	sort.Slice(points, func(i, j int) bool { return points[i].Start.Before(points[j].Start) })
}

func (s *Store) recoverSiteTrend(ctx context.Context, r resolvedFilter, report *Report) error {
	count := naturalDays(r.StartAt, r.EndDate)
	days := report.Series
	if report.Granularity != "day" {
		var err error
		days, err = s.loadSeries(ctx, r, nil, nil, 1)
		if err != nil {
			return err
		}
	}
	// 持久化的零也是有效覆盖，缺少日桶则不能据此判零。
	stored := make(map[time.Time]bool, len(days))
	for _, d := range days {
		stored[d.Start] = true
	}
	hourly := report.Granularity == "hour"
	byDay := make(map[time.Time]SiteCounts)
	needHot := len(days) < count
	if hourly {
		for _, p := range report.Series {
			key := dateAt(p.Start, r.Loc).UTC()
			totals := byDay[key]
			totals.PV += p.PV
			totals.Visits += p.Visits
			byDay[key] = totals
		}
		for _, d := range days {
			totals, ok := byDay[d.Start]
			if d.PV > 0 && (!ok || totals.PV != d.PV || totals.Visits != d.Visits) {
				needHot = true
				break
			}
		}
	}
	var hot hotstats.AggregateRange
	if s.hot != nil && needHot {
		var err error
		hot, err = s.hot.ReadSiteAggregateRange(ctx, r.SiteID, r.StartAt, r.EndAt, r.Loc.String(), "day")
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			hot = hotstats.AggregateRange{}
		}
	}
	var added []SeriesPoint
	hotDates := make(map[time.Time]SeriesPoint, len(hot.Points))
	for _, p := range hot.Points {
		d, ok := hotTrendPoint(p, r.StartAt, r.EndAt)
		if !ok {
			continue
		}
		hotDates[d.Start] = d
		if !stored[d.Start] {
			added = append(added, d)
		}
	}
	if len(added) > 0 {
		days = append(days, added...)
		sortTrendPoints(days)
		mergeTrendDays(report, days, added, hot, r)
	}
	if len(days) > 0 && len(days) < count {
		report.Coverage.State = "partial"
		report.Summary.Coverage.State = "partial"
		report.Warnings = append(report.Warnings, fmt.Sprintf("所选 %d 天中仅 %d 天有可核对的日汇总；缺失日期未计入，也未补零。", count, len(days)))
	}
	if report.Granularity == "day" {
		report.Series = days
	}
	if !hourly {
		return nil
	}
	partial := false
	for _, d := range days {
		totals, hasHours := byDay[d.Start]
		// 热小时只补与日汇总一致的日期，不替换已落库的小时分布。
		if hd, ok := hotDates[d.Start]; !hasHours && ok && hd.PV == d.PV && hd.Visits == d.Visits && hd.UV == d.UV && hd.IP == d.IP {
			hours, err := s.hot.ReadSiteAggregateRange(ctx, r.SiteID, d.Start, d.End, r.Loc.String(), "hour")
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
			} else {
				for _, p := range hours.Points {
					h, ok := hotTrendPoint(p, d.Start, d.End)
					if !ok {
						continue
					}
					report.Series = append(report.Series, h)
					totals.PV += h.PV
					totals.Visits += h.Visits
				}
				partial = partial || hours.UV != d.UV || hours.IP != d.IP
			}
		}
		partial = partial || totals.PV != d.PV || totals.Visits != d.Visits
	}
	for day := range byDay {
		if _, ok := hotDates[day]; !ok && !stored[day] {
			partial = true
		}
	}
	if partial {
		report.Coverage.State = "partial"
		if len(report.Series) == 0 {
			report.markUnavailable(errDetailCoverage.Error(), "series", "rows")
		} else {
			report.Warnings = append(report.Warnings, "小时数据与日汇总未完全对齐，仅展示已有小时桶；缺口未按零处理。")
		}
	}
	sortTrendPoints(report.Series)
	if report.Type == ReportOverview && len(report.Series) > 0 {
		delete(report.Unavailable, "series")
	}
	return nil
}

// 仅不重叠日期的 PV 和访问次数可以相加。草图不能核对全部日期时，跨来源唯一数只给上界。
func mergeTrendDays(report *Report, days, added []SeriesPoint, hot hotstats.AggregateRange, r resolvedFilter) {
	b := &report.Summary
	var uv, ip, maxUV, maxIP int64
	for _, d := range added {
		b.PV += d.PV
		b.Visits += d.Visits
		uv += d.UV
		ip += d.IP
		maxUV = max(maxUV, d.UV)
		maxIP = max(maxIP, d.IP)
	}
	reason := "daily_hll_upper_bound"
	if len(added) == len(hot.Points) && hot.UV >= maxUV && hot.IP >= maxIP {
		uv, ip = hot.UV, hot.IP
		if len(days) == len(added) {
			reason = "redis_hot_fallback"
		}
	} else if len(days) == 1 {
		reason = "redis_hot_fallback"
	}
	b.UV += uv
	b.IP += ip
	if len(added) < len(days) && len(days) == len(hot.Points) {
		matched := true
		for i, d := range days {
			p := hot.Points[i]
			if !p.Start.Equal(d.Start) || p.PV != d.PV || p.Visits != d.Visits || p.UV != d.UV || p.IP != d.IP || hot.UV < d.UV || hot.IP < d.IP {
				matched = false
				break
			}
		}
		if matched {
			b.UV, b.IP, reason = hot.UV, hot.IP, "hll_estimate"
		}
	}
	b.Sessions = b.Visits
	report.Coverage = Coverage{Start: days[0].Start, End: days[len(days)-1].End, State: "partial", Accuracy: "estimated", Reason: reason}
	c := report.Coverage
	b.Coverage = &c
	if report.Granularity == "week" || report.Granularity == "month" {
		width := 7
		if report.Granularity == "month" {
			width = 30
		}
		slots := make(map[int]int, len(report.Series))
		for i, p := range report.Series {
			slots[periodIndex(r.StartAt, p.Start.In(r.Loc), width)] = i
		}
		for _, d := range added {
			slot := periodIndex(r.StartAt, d.Start.In(r.Loc), width)
			i, ok := slots[slot]
			if !ok {
				i = len(report.Series)
				slots[slot] = i
				start := r.StartAt.AddDate(0, 0, slot*width)
				end := start.AddDate(0, 0, width)
				if end.After(r.EndAt) {
					end = r.EndAt
				}
				report.Series = append(report.Series, SeriesPoint{Start: start.UTC(), End: end.UTC(), Coverage: d.Coverage})
			}
			p := &report.Series[i]
			coverage := *p.Coverage
			coverage.Accuracy, coverage.State, coverage.Reason = "estimated", "partial", "daily_hll_upper_bound"
			if d.Start.Before(coverage.Start) {
				coverage.Start = d.Start
			}
			if d.End.After(coverage.End) {
				coverage.End = d.End
			}
			p.Coverage = &coverage
			p.PV += d.PV
			p.UV += d.UV
			p.IP += d.IP
			p.Visits += d.Visits
		}
		if len(report.Series) == 1 {
			p := &report.Series[0]
			p.UV, p.IP, p.Coverage = b.UV, b.IP, b.Coverage
		}
		sortTrendPoints(report.Series)
	}
}
