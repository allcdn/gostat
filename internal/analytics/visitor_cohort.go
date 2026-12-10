package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gostat/internal/hotstats"
)

type visitorFirst struct {
	at    time.Time
	bound bool // 只知道至迟在该时刻已经来过，不能据此认定是新访客。
}

type cohortDay struct {
	hotstats.VisitorDay
	sqlPV, sqlUV int64
	members      map[string]visitorFirst
}

type cohortRange map[string]*cohortDay

// VisitorDayCounts 描述一个可解释的站点自然日，不能相加作为周期去重人数。
type VisitorDayCounts struct {
	Start                time.Time `json:"start"`
	End                  time.Time `json:"end"`
	State                string    `json:"state"`
	NewVisitors          int64     `json:"new_visitors"`
	OldVisitors          int64     `json:"old_visitors"`
	UnclassifiedVisitors int64     `json:"unclassified_visitors"`
}

// evidenceDays 保留完整和部分分类。只有 PV 分组确实不完整时才标记未分类，
// 完全没有任何新老证据的日期仍然省略。
func (days cohortRange) evidenceDays(start, end time.Time) []VisitorDayCounts {
	var list []VisitorDayCounts
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		k := day.Format(dateLayout)
		d := days[k]
		if d == nil {
			continue
		}
		next := day.AddDate(0, 0, 1)
		if n, o, ok := (cohortRange{k: d}).count(day, next); ok {
			list = append(list, VisitorDayCounts{
				Start: day.UTC(), End: next.UTC(), State: "complete",
				NewVisitors: n, OldVisitors: o,
			})
			continue
		}
		groupPV := d.Groups[0].PV + d.Groups[1].PV
		knownVisitors := d.Groups[0].UV + d.Groups[1].UV
		if groupPV <= 0 || groupPV >= d.PV || knownVisitors <= 0 {
			continue
		}
		list = append(list, VisitorDayCounts{
			Start: day.UTC(), End: next.UTC(), State: "partial",
			NewVisitors: d.Groups[0].UV, OldVisitors: d.Groups[1].UV,
			UnclassifiedVisitors: max(0, d.UV-knownVisitors),
		})
	}
	return list
}

// 请求可能跨越很多空日。仅当唯一活跃日就是周期首日，日界线才也是周期界线。
func (days cohortRange) startingDay(start, end time.Time) *cohortDay {
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	d := days[from]
	if d == nil || !d.Classified() {
		return nil
	}
	for k := range days {
		if k > from && k < until {
			return nil
		}
	}
	return d
}

func addFirst(m map[string]visitorFirst, key string, first visitorFirst) {
	prev, ok := m[key]
	if !ok || first.at.Before(prev.at) || (first.at.Equal(prev.at) && !first.bound) {
		m[key] = first
	}
}

// 只从实际访问过的日成员取首次时间；不能把全站首访名册里没有回访的人计入本周期。
func (s *Store) visitorDays(ctx context.Context, site int64, start, end time.Time) (cohortRange, error) {
	days, err := s.visitorEvidenceDays(ctx, site, start, end)
	if err != nil {
		return nil, err
	}
	if s.hot != nil {
		hot, err := s.hot.ReadVisitorDays(ctx, site, start, end)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for k, v := range hot {
			if v.PV <= 0 {
				continue
			}
			d := days[k]
			if d == nil {
				d = &cohortDay{}
				days[k] = d
			}
			if v.PV > d.PV || v.PV == d.PV && v.Classified() {
				v.UV, v.IP, v.Visits = max(v.UV, d.UV), max(v.IP, d.IP), max(v.Visits, d.Visits)
				d.VisitorDay = v
			}
		}
	}
	_, _, known := days.count(start, end)
	if known || len(days) == 0 {
		return days, nil
	}
	// 仅兼容有真实旧成员的站点，不从新热写路径往 SQL 补逐访客或逐 PV 行。
	if err := s.legacyCohortMembers(ctx, site, start, end, days); err != nil {
		return nil, err
	}
	if _, _, ok := days.count(start, end); ok || s.hot == nil {
		return days, nil
	}
	// 不使用截断的会话作为全量。每一天逐个核对 PV；跨午夜的多页会话不能按最后一天硬分配。
	n, err := s.hot.CountSessions(ctx, site, start, end.Add(-time.Nanosecond))
	if err != nil || n <= 0 || n > hotDetailScanLimit {
		return days, ctx.Err()
	}
	sessions, err := s.hot.ReadSessions(ctx, site, start, end.Add(-time.Nanosecond), int(n))
	if err != nil || int64(len(sessions)) != n {
		return days, ctx.Err()
	}
	type observed struct {
		pv int64
		m  map[string]visitorFirst
	}
	active := map[string]*observed{}
	for _, row := range sessions {
		k := row.StartedAt.In(start.Location()).Format(dateLayout)
		d := days[k]
		if d == nil || d.members != nil || row.VisitorKey == "" || row.VisitorFirstSeen.IsZero() || row.PageViews <= 0 || row.VisitorFirstSeen.After(row.StartedAt) || row.LastSeenAt.In(start.Location()).Format(dateLayout) != k {
			continue
		}
		a := active[k]
		if a == nil {
			a = &observed{m: map[string]visitorFirst{}}
			active[k] = a
		}
		a.pv += row.PageViews
		addFirst(a.m, row.VisitorKey, visitorFirst{row.VisitorFirstSeen, row.CohortFirstBound})
	}
	for k, a := range active {
		if a.pv == days[k].PV {
			days[k].members = a.m
		}
	}
	return days, nil
}

func (s *Store) visitorEvidenceDays(ctx context.Context, site int64, start, end time.Time) (cohortRange, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT d.bucket_date,d.pv,GREATEST(d.uv,COALESCE(v.estimate,0)),GREATEST(d.ip,COALESCE(i.estimate,0)),d.visits,COALESCE(g.dimension_key,''),COALESCE(g.pv,0),
		COALESCE(g.uv,0),COALESCE(g.ip,0),COALESCE(g.visits,0) FROM daily_metrics d
		LEFT JOIN metric_hll_days v ON v.site_id=d.site_id AND v.bucket_date=d.bucket_date AND v.kind='v' AND v.scope='site'
		LEFT JOIN metric_hll_days i ON i.site_id=d.site_id AND i.bucket_date=d.bucket_date AND i.kind='i' AND i.scope='site'
		LEFT JOIN dimension_daily g
		ON g.site_id=d.site_id AND g.bucket_date=d.bucket_date AND g.dimension=? AND g.dimension_hash IN (UNHEX(SHA2('new',256)),UNHEX(SHA2('old',256)))
		WHERE d.site_id=? AND d.bucket_date>=? AND d.bucket_date<? AND d.pv>0`, hotstats.VisitorCohortDimension, site, start.Format(dateLayout), end.Format(dateLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := cohortRange{}
	for rows.Next() {
		var date time.Time
		var pv, uv, ip, visits int64
		var kind string
		var g hotstats.VisitorGroup
		if err := rows.Scan(&date, &pv, &uv, &ip, &visits, &kind, &g.PV, &g.UV, &g.IP, &g.Visits); err != nil {
			return nil, err
		}
		k := date.Format(dateLayout)
		d := days[k]
		if d == nil {
			d = &cohortDay{sqlPV: pv, sqlUV: uv}
			d.PV, d.UV, d.IP, d.Visits = pv, uv, ip, visits
			days[k] = d
		}
		switch kind {
		case "new":
			d.Groups[0] = g
		case "old":
			d.Groups[1] = g
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return days, nil
}

func (s *Store) legacyCohortMembers(ctx context.Context, site int64, start, end time.Time, days cohortRange) error {
	rows, err := s.reader().QueryContext(ctx, `SELECT m.bucket_date,m.identity_key,f.first_valid_at FROM metric_identity_days m
		LEFT JOIN visitor_first_seen f FORCE INDEX(PRIMARY) ON f.site_id=m.site_id AND f.visitor_key=CONVERT(m.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci
		WHERE m.site_id=? AND m.kind='v' AND m.bucket_date>=? AND m.bucket_date<? LIMIT ?`, site, start.Format(dateLayout), end.Format(dateLayout), hotDetailScanLimit+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]map[string]visitorFirst{}
	invalid := map[string]bool{}
	n := 0
	for rows.Next() {
		n++
		if n > hotDetailScanLimit {
			return nil
		}
		var date time.Time
		var key string
		var first sql.NullTime
		if err := rows.Scan(&date, &key, &first); err != nil {
			return err
		}
		k := date.Format(dateLayout)
		d := days[k]
		if d == nil || d.sqlPV != d.PV || key == "" || !first.Valid || !first.Time.Before(civilDate(date, start.Location()).AddDate(0, 0, 1)) {
			invalid[k] = true
			continue
		}
		if m[k] == nil {
			m[k] = map[string]visitorFirst{}
		}
		m[k][key] = visitorFirst{at: first.Time}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for k, members := range m {
		if !invalid[k] && int64(len(members)) == days[k].sqlUV {
			days[k].members = members
		}
	}
	return nil
}

// 新老日组都是按日界线生成的。多天含日老访客时必须重做成员并集，不能相加或用两种估算相减。
func (days cohortRange) count(start, end time.Time) (int64, int64, bool) {
	if d := days.startingDay(start, end); d != nil {
		return d.Groups[0].UV, d.Groups[1].UV, true
	}
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	var n int
	var fresh int64
	allNew := true
	complete := true
	members := map[string]visitorFirst{}
	for k, d := range days {
		if k < from || k >= until {
			continue
		}
		n++
		if d.Classified() {
			fresh += d.Groups[0].UV
		}
		allNew = allNew && d.Classified() && d.Groups[1].PV == 0
		if d.members == nil {
			complete = false
		}
		for key, f := range d.members {
			addFirst(members, key, f)
		}
	}
	if n == 0 {
		return 0, 0, false
	}
	if allNew {
		return fresh, 0, true
	}
	if !complete {
		return 0, 0, false
	}
	var newUV, oldUV int64
	for _, v := range members {
		switch {
		case v.at.Before(start):
			oldUV++
		case v.bound || !v.at.Before(end):
			return 0, 0, false
		default:
			newUV++
		}
	}
	return newUV, oldUV, true
}

// distribution 先尝试精确成员去重；逐日分组完整但没有成员时，利用“每日新访客
// 集合互不重叠”的特点求和，再用周期 UV 减去新访客得到估算老访客。
func (days cohortRange) distribution(start, end time.Time, activeUV int64) (fresh, old int64, available, exact bool) {
	if n, o, ok := days.count(start, end); ok {
		return n, o, true, true
	}
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	var classifiedDays int
	for k, d := range days {
		if k < from || k >= until {
			continue
		}
		classifiedDays++
		if !d.Classified() {
			return 0, 0, false, false
		}
		fresh += d.Groups[0].UV
	}
	if classifiedDays == 0 {
		return 0, 0, false, false
	}
	if activeUV <= 0 {
		activeUV = fresh
	}
	fresh = min(fresh, activeUV)
	return fresh, max(0, activeUV-fresh), true, false
}

// 四项站点流量与身份分类独立。按日核对草图再合并，热草图过期留下标明的日估算上界。
func (s *Store) siteCohortTraffic(ctx context.Context, site int64, days cohortRange, start, end time.Time) Summary {
	b := periodBucket{}
	b.Coverage = &Coverage{Start: start.UTC(), End: end.UTC(), State: "complete", Accuracy: "estimated", Reason: "hll_estimate"}
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		d := days[day.Format(dateLayout)]
		if d == nil {
			continue
		}
		if len(b.hllDays) == 0 {
			b.first = day
		}
		b.last = day.AddDate(0, 0, 1)
		b.hllDays = append(b.hllDays, hllDay{day, "site", d.UV, d.IP})
		b.PV += d.PV
		b.UV += d.UV
		b.IP += d.IP
		b.Visits += d.Visits
		b.maxUV = max(b.maxUV, d.UV)
		b.maxIP = max(b.maxIP, d.IP)
	}
	b.Sessions = b.Visits
	if len(b.hllDays) > 1 {
		b.Coverage.Reason = "daily_hll_upper_bound"
		if s.hot != nil {
			s.mergeHotHLL(ctx, site, &b)
		}
	}
	if len(b.hllDays) < naturalDays(start, end.AddDate(0, 0, -1)) {
		b.Coverage.State = "partial"
	}
	return b.Summary
}

// 缺少首次事实时只标记分类缺失，不拿分类小计覆盖独立的全站 UV。
func (s *Store) cohortSummary(ctx context.Context, site int64, days cohortRange, start, end time.Time, kind string) (Summary, bool, bool) {
	v := s.siteCohortTraffic(ctx, site, days, start, end)
	fresh, old, known, exact := days.distribution(start, end, v.UV)
	if known && !exact {
		v.Coverage.State, v.Coverage.Reason = "partial", "daily_cohort_estimate"
	}
	traffic := true
	if kind != "" {
		pos := 0
		if kind == "old" {
			pos = 1
		}
		d := days.startingDay(start, end)
		switch {
		case known && d != nil:
			g := d.Groups[pos]
			v.PV, v.IP, v.Visits = g.PV, g.IP, g.Visits
		case known && (pos == 0 && fresh == 0 || pos == 1 && old == 0):
			v.PV, v.IP, v.Visits = 0, 0, 0
		case known && (pos == 0 && old == 0 || pos == 1 && fresh == 0):
		default:
			traffic = false
			v.PV, v.IP, v.Visits = 0, 0, 0
		}
		if pos == 0 {
			old = 0
		} else {
			fresh = 0
		}
		v.UV = fresh + old
	}
	v.NewVisitors, v.OldVisitors, v.Sessions = fresh, old, v.Visits
	if !traffic {
		v.Coverage.State, v.Coverage.Reason = "partial", errDetailCoverage.Error()
	}
	return v, known, traffic
}

func (s *Store) visitorCohortReport(ctx context.Context, f Filter) (Report, error) {
	r, err := resolveFilter(f, time.Now().UTC())
	if err != nil {
		return Report{}, err
	}
	r.ReportType = ReportVisitor
	out := s.newReport(ReportVisitor, f)
	out.UpdatedAt = r.Now.UTC()
	out.Columns = reportColumns
	filters, err := activeDimensionFilters(f)
	if err != nil {
		return Report{}, err
	}
	if len(filters) > 1 || len(filters) == 1 && filters[0].Dimension != "visitor_type" {
		out.markUnavailable(errJointDimension.Error(), "summary", "rows", "series")
		out.Coverage = Coverage{Start: r.StartAt, End: r.EndAt, State: "partial", Accuracy: "unavailable", Reason: errJointDimension.Error()}
		return out, nil
	}
	kind := ""
	if len(filters) > 0 {
		kind = filters[0].Value
	}
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
	load := func(r resolvedFilter) (cohortRange, error) {
		return view.visitorDays(ctx, r.SiteID, r.StartAt, r.EndAt)
	}
	days, err := load(r)
	if err != nil {
		return Report{}, err
	}
	summary, known, traffic := view.cohortSummary(ctx, r.SiteID, days, r.StartAt, r.EndAt, kind)
	out.Summary = summary
	out.Coverage = *summary.Coverage
	if summary.Coverage != nil && summary.Coverage.Reason == "daily_cohort_estimate" {
		out.Warnings = append(out.Warnings, "跨日新老访客按每日新增人数与周期 UV 估算；保留完整成员事实时会返回精确结果。")
	}
	if known {
		for i, g := range []struct {
			key, label string
			n          int64
		}{{"new", "新访客", summary.NewVisitors}, {"old", "老访客", summary.OldVisitors}} {
			if kind == "" || kind == g.key {
				out.Rows = append(out.Rows, ReportRow{Rank: i + 1, Key: g.key, Label: g.label, Dimension: "visitor_type", UV: g.n, Share: share(g.n, summary.NewVisitors+summary.OldVisitors)})
			}
		}
	} else {
		out.markUnavailable(errDetailCoverage.Error(), "rows", "summary.new_visitors", "summary.old_visitors")
		out.Coverage.State, out.Coverage.Reason = "partial", errDetailCoverage.Error()
		if kind == "" {
			out.VisitorDays = days.evidenceDays(r.StartAt, r.EndAt)
		}
	}
	if !traffic {
		out.markUnavailable(errDetailCoverage.Error(), "summary")
	}
	out.Granularity = seriesGrain(r, len(filters) > 0)
	var width int
	switch out.Granularity {
	case "day":
		width = 1
	case "week":
		width = 7
	case "month":
		width = 30
	case "hour":
		if !r.TableView {
			out.markUnavailable(errDetailCoverage.Error(), "series")
		}
	default:
		return Report{}, fmt.Errorf("%w: unsupported granularity %q", ErrInvalidSort, out.Granularity)
	}
	points := func(days cohortRange, r resolvedFilter) ([]SeriesPoint, bool) {
		var result []SeriesPoint
		for start := r.StartAt; start.Before(r.EndAt); {
			end := start.AddDate(0, 0, width)
			if end.After(r.EndAt) {
				end = r.EndAt
			}
			has := false
			for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
				if days[day.Format(dateLayout)] != nil {
					has = true
					break
				}
			}
			if has {
				v, ok, t := view.cohortSummary(ctx, r.SiteID, days, start, end, kind)
				if !t {
					return nil, false
				}
				if !ok {
					out.markUnavailable(errDetailCoverage.Error(), "series.new_visitors", "series.old_visitors")
				}
				result = append(result, SeriesPoint{Start: start.UTC(), End: end.UTC(), PV: v.PV, UV: v.UV, IP: v.IP, Visits: v.Visits, NewVisitors: v.NewVisitors, OldVisitors: v.OldVisitors, Coverage: v.Coverage})
			}
			start = end
		}
		return result, len(result) > 0
	}
	if kind != "" && !traffic && !r.TableView {
		// 日老不等于期老，不能用逐日明细填补不可分配的周期流量。
		out.markUnavailable(errDetailCoverage.Error(), "series")
	} else if width != 0 && !r.TableView {
		var ok bool
		out.Series, ok = points(days, r)
		if !ok {
			out.markUnavailable(errDetailCoverage.Error(), "series")
		}
	}
	previous, compare, err := comparisonRange(r)
	if err != nil {
		return Report{}, err
	}
	if compare {
		prev, err := load(previous)
		if err != nil {
			return Report{}, err
		}
		v, _, t := view.cohortSummary(ctx, r.SiteID, prev, previous.StartAt, previous.EndAt, kind)
		out.Summary.CompareCoverage = v.Coverage
		if !t {
			out.markUnavailable(errDetailCoverage.Error(), "summary.compare")
		} else {
			out.Summary.ComparePV, out.Summary.CompareUV, out.Summary.CompareIP, out.Summary.CompareVisits = v.PV, v.UV, v.IP, v.Visits
		}
		if width != 0 && len(out.Series) > 0 {
			out.Series, err = s.attachComparisonSeries(ctx, r, out.Series, func(r resolvedFilter) ([]SeriesPoint, error) {
				p, ok := points(prev, r)
				if !ok {
					out.markUnavailable(errDetailCoverage.Error(), "series.compare")
				}
				return p, nil
			})
			if err != nil {
				return Report{}, err
			}
		}
	}
	return out, nil
}

func (s *Store) applyOverviewCohorts(ctx context.Context, report *Report, r resolvedFilter, filters []dimensionFilter) error {
	var days cohortRange
	kind := ""
	if len(filters) == 0 || len(filters) == 1 && filters[0].Dimension == "visitor_type" {
		if len(filters) > 0 {
			kind = filters[0].Value
		}
		var err error
		if s.hllOnly {
			days, err = s.visitorDays(ctx, r.SiteID, r.StartAt, r.EndAt)
		} else {
			days, err = s.visitorEvidenceDays(ctx, r.SiteID, r.StartAt, r.EndAt)
		}
		if err != nil {
			return err
		}
	}
	classify := func(start, end time.Time, activeUV int64) (int64, int64, bool, bool) {
		n, o, ok, exact := days.distribution(start, end, activeUV)
		if kind == "new" {
			o = 0
		}
		if kind == "old" {
			n = 0
		}
		return n, o, ok, exact
	}
	n, o, ok, exact := classify(r.StartAt, r.EndAt, report.Summary.UV)
	report.Overview.NewVisitors, report.Overview.OldVisitors = n, o
	report.Summary.NewVisitors, report.Summary.OldVisitors = n, o
	if !ok {
		if kind == "" {
			report.VisitorDays = days.evidenceDays(r.StartAt, r.EndAt)
			if len(report.VisitorDays) == 0 && s.hllOnly {
				evidence, err := s.visitorEvidenceDays(ctx, r.SiteID, r.StartAt, r.EndAt)
				if err != nil {
					return err
				}
				report.VisitorDays = evidence.evidenceDays(r.StartAt, r.EndAt)
			}
		}
		report.markUnavailable(errDetailCoverage.Error(), "overview.new_visitors", "overview.old_visitors")
	} else if !exact && report.Summary.Coverage != nil {
		report.Summary.Coverage.State, report.Summary.Coverage.Reason = "partial", "daily_cohort_estimate"
		report.Coverage = *report.Summary.Coverage
		report.Warnings = append(report.Warnings, "跨日新老访客按每日新增人数与周期 UV 估算；保留完整成员事实时会返回精确结果。")
	}
	for i, p := range report.Series {
		start, end := p.Start.In(r.Loc), p.End.In(r.Loc)
		fresh, old := int64(0), int64(0)
		if start.Equal(dateAt(start, r.Loc)) && end.Equal(dateAt(end, r.Loc)) {
			fresh, old, _, _ = classify(start, end, p.UV)
		}
		report.Series[i].NewVisitors, report.Series[i].OldVisitors = fresh, old
	}
	return nil
}
