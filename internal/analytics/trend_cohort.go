package analytics

import (
	"context"
	"fmt"
	"time"

	"gostat/internal/hotstats"
)

// 分类边界固定在整个查询期的起点，不能在生成第二个趋势桶时重新定义新老访客。
func (s *Store) aggregateCohortTrend(ctx context.Context, r resolvedFilter, group string, joint bool) (Report, error) {
	report := s.newReport(ReportTrend, r.Filter)
	report.Granularity = seriesGrain(r, true)
	width := map[string]int{"day": 1, "week": 7, "month": 30}[report.Granularity]
	if width == 0 {
		return Report{}, fmt.Errorf("%w: unsupported granularity %q", ErrInvalidSort, report.Granularity)
	}
	missingSummary := func(reason string) {
		report.Summary = emptySummary(r.StartAt)
		report.Summary.Coverage.Accuracy, report.Summary.Coverage.Reason = "unavailable", reason
		report.Coverage = *report.Summary.Coverage
		report.markUnavailable(reason, "summary")
	}
	if joint {
		missingSummary(errJointDimension.Error())
		report.markUnavailable(errJointDimension.Error(), "series", "rows")
		return report, nil
	}
	days, err := s.visitorDays(ctx, r.SiteID, r.StartAt, r.EndAt)
	if err != nil {
		return Report{}, err
	}
	fresh, old, known := days.count(r.StartAt, r.EndAt)
	first := make(map[string]visitorFirst)
	for _, d := range days {
		for v, f := range d.members {
			addFirst(first, v, f)
		}
	}
	// 只有按日的老访客可能在查询期内才首次到访。需要重分配时，才读有界会话。
	var sessions map[string][]hotstats.SessionRow
	if s.hot != nil && known && fresh > 0 && old > 0 && len(first) > 0 {
		sessions, err = s.trendCohortSessions(ctx, r, days, first, group)
		if err != nil {
			return Report{}, err
		}
	}
	values := make(map[string]Summary, len(days))
	for day := r.StartAt; day.Before(r.EndAt); day = day.AddDate(0, 0, 1) {
		k := day.Format(dateLayout)
		d := days[k]
		if d == nil {
			continue
		}
		if sessions != nil {
			values[k] = summarizeHotSessions(sessions[k])
			continue
		}
		if v, ok := trendCohortDay(d, day, r.StartAt, group, first); ok {
			values[k] = v
		}
	}
	// 只汇总能归属到当前筛选的桶。多日 IP 没有可并的身份时仅给日估算上界。
	roll := func(start, end time.Time) (Summary, bool) {
		var v Summary
		var n int
		var picked []hotstats.SessionRow
		var coveredFrom, coveredTo time.Time
		for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
			k := day.Format(dateLayout)
			if days[k] == nil {
				continue
			}
			d, ok := values[k]
			if !ok {
				return Summary{}, false
			}
			if n == 0 {
				coveredFrom = day
			}
			coveredTo = day.AddDate(0, 0, 1)
			n++
			v.PV += d.PV
			v.UV += d.UV
			v.IP += d.IP
			v.Visits += d.Visits
			picked = append(picked, sessions[k]...)
		}
		if n == 0 {
			return Summary{}, false
		}
		reason := "hll_estimate"
		if sessions != nil {
			v = summarizeHotSessions(picked)
		} else if n > 1 {
			reason = "daily_hll_upper_bound"
		}
		if start.Equal(r.StartAt) && end.Equal(r.EndAt) {
			if !known {
				return Summary{}, false
			}
			v.UV = fresh
			if group == "old" {
				v.UV = old
			}
		}
		v.Sessions = v.Visits
		if group == "old" {
			v.OldVisitors = v.UV
		} else {
			v.NewVisitors = v.UV
		}
		v.Coverage = &Coverage{Start: coveredFrom.UTC(), End: coveredTo.UTC(), State: "partial", Accuracy: "estimated", Reason: reason}
		return v, true
	}
	if v, ok := roll(r.StartAt, r.EndAt); ok {
		report.Summary, report.Coverage = v, *v.Coverage
	} else {
		missingSummary(errDetailCoverage.Error())
	}
	for start := r.StartAt; start.Before(r.EndAt); {
		end := start.AddDate(0, 0, width)
		if end.After(r.EndAt) {
			end = r.EndAt
		}
		if v, ok := roll(start, end); ok {
			report.Series = append(report.Series, SeriesPoint{Start: start.UTC(), End: end.UTC(), PV: v.PV, UV: v.UV, IP: v.IP, Visits: v.Visits, NewVisitors: v.NewVisitors, OldVisitors: v.OldVisitors, Coverage: v.Coverage})
		}
		start = end
	}
	if len(report.Series) == 0 {
		report.markUnavailable(errDetailCoverage.Error(), "series", "rows")
	} else if len(values) < naturalDays(r.StartAt, r.EndDate) || !known {
		report.Warnings = append(report.Warnings, "仅展示能按所选周期核实访客类型的日期；其余日期未计入。")
	}
	return report, nil
}

func trendCohortDay(d *cohortDay, day, start time.Time, group string, first map[string]visitorFirst) (Summary, bool) {
	var before, within int64
	unchanged, known := true, d.members != nil
	for key := range d.members {
		f := first[key]
		switch {
		case f.at.Before(start):
			before++
		case f.bound:
			known = false
		default:
			within++
			if f.at.Before(day) {
				unchanged = false
			}
		}
	}
	if d.Classified() && (day.Equal(start) || d.Groups[1].PV == 0 || (known && unchanged)) {
		g := d.Groups[0]
		if group == "old" {
			g = d.Groups[1]
		}
		if d.Groups[0].Visits+d.Groups[1].Visits != d.Visits || (g.PV > 0) != (g.IP > 0) {
			return Summary{}, false
		}
		return Summary{PV: g.PV, UV: g.UV, IP: g.IP, Visits: g.Visits}, true
	}
	if !known || (before > 0 && within > 0) || d.IP == 0 {
		return Summary{}, false
	}
	matched := within
	if group == "old" {
		matched = before
	}
	if matched == 0 {
		return Summary{}, true
	}
	return Summary{PV: d.PV, UV: matched, IP: d.IP, Visits: d.Visits}, true
}

// 用共享成员事实分组；会话跨日、缺失或不能核实逐组 IP 时，不从会话推算四项指标。
func (s *Store) trendCohortSessions(ctx context.Context, r resolvedFilter, days cohortRange, first map[string]visitorFirst, group string) (map[string][]hotstats.SessionRow, error) {
	var visits int64
	for _, d := range days {
		visits += d.Visits
	}
	if visits <= 0 || visits > hotDetailScanLimit {
		return nil, nil
	}
	rows, err := s.hot.ReadSessions(ctx, r.SiteID, r.StartAt, r.EndAt.Add(-time.Nanosecond), int(visits)+1)
	if err != nil || int64(len(rows)) != visits {
		return nil, ctx.Err()
	}
	all := make(map[string][]hotstats.SessionRow)
	selected := make(map[string][]hotstats.SessionRow)
	for _, row := range rows {
		k := row.StartedAt.In(r.Loc).Format(dateLayout)
		d := days[k]
		f, ok := first[row.VisitorKey]
		if d == nil || !ok || row.LastSeenAt.In(r.Loc).Format(dateLayout) != k || row.LastSeenAt.Before(row.StartedAt) || row.IPAddress == "" || row.PageViews <= 0 || (row.PageViews > 1 && d.IP != 1) {
			return nil, nil
		}
		if _, ok := d.members[row.VisitorKey]; !ok {
			return nil, nil
		}
		all[k] = append(all[k], row)
		if f.at.Before(r.StartAt) == (group == "old") {
			selected[k] = append(selected[k], row)
		}
	}
	for k, d := range days {
		v := summarizeHotSessions(all[k])
		if v.PV != d.PV || v.Visits != d.Visits || v.IP != d.IP || v.UV != int64(len(d.members)) {
			return nil, nil
		}
	}
	return selected, nil
}
