package analytics

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// MariaDB 的时间比较最多精确到微秒。对 [start,end) 的两个参数向上取整，避免截断改变边界记录的归属。
func sqlTimeBound(at time.Time) time.Time {
	bound := at.UTC().Truncate(time.Microsecond)
	if bound.Before(at) {
		return bound.Add(time.Microsecond)
	}
	return bound
}

// 在夏令时切换时匹配昨天的本地时刻。若春季跳时导致该时刻不存在，则使用切换时刻；若秋季重复该时刻，则优先选择偏移量匹配的时刻。
func yesterdayAtNow(now time.Time) time.Time {
	start := dateAt(now, now.Location()).AddDate(0, 0, -1)
	target := time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute +
		time.Duration(now.Second())*time.Second + time.Duration(now.Nanosecond())
	wall := civilDate(start, time.UTC).Add(target)
	_, preferred := now.Zone()
	var matched time.Time
	for t, limit := start, start.AddDate(0, 0, 1); t.Before(limit); {
		_, offset := t.Zone()
		_, next := t.ZoneBounds()
		if next.IsZero() || next.After(limit) {
			next = limit
		}
		candidate := wall.Add(-time.Duration(offset) * time.Second).In(now.Location())
		if !candidate.Before(t) && candidate.Before(next) {
			if offset == preferred {
				return candidate
			}
			matched = candidate
		} else if candidate.Before(t) && matched.IsZero() {
			return t
		}
		t = next
	}
	if !matched.IsZero() {
		return matched
	}
	return start.AddDate(0, 0, 1)
}

func fullHours(start, end time.Time) (Range, []Range) {
	first, last := start.UTC().Truncate(time.Hour), end.UTC().Truncate(time.Hour)
	if first.Before(start) {
		first = first.Add(time.Hour)
	}
	if first.After(last) {
		return Range{}, []Range{{Start: start, End: end}}
	}
	var edges []Range
	if start.Before(first) {
		edges = append(edges, Range{Start: start, End: first})
	}
	if last.Before(end) {
		edges = append(edges, Range{Start: last, End: end})
	}
	return Range{Start: first, End: last}, edges
}

func (s *Store) hourlyCohorts(ctx context.Context, r resolvedFilter, hours Range, points []SeriesPoint) error {
	from, until := localDayBounds(r.StartAt, r.EndAt)
	rows, err := s.reader().QueryContext(ctx, `SELECT h.bucket_hour,
		COUNT(DISTINCT IF(f.first_valid_at>=h.bucket_hour AND f.first_valid_at<h.bucket_hour+INTERVAL 1 HOUR,h.identity_key,NULL)),
		COUNT(DISTINCT IF(f.first_valid_at<h.bucket_hour,h.identity_key,NULL))
		FROM metric_identity_hours h LEFT JOIN visitor_first_seen f ON f.site_id=h.site_id
		AND f.visitor_key=CONVERT(h.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci
		WHERE h.site_id=? AND h.kind='v' AND h.bucket_date>=? AND h.bucket_date<? AND h.bucket_hour>=? AND h.bucket_hour<?
		GROUP BY h.bucket_hour`, r.SiteID, from, until, hours.Start, hours.End)
	if err != nil {
		return err
	}
	defer rows.Close()
	byHour := make(map[time.Time]*SeriesPoint, len(points))
	for i := range points {
		byHour[points[i].Start] = &points[i]
	}
	for rows.Next() {
		var hour time.Time
		var fresh, old int64
		if err := rows.Scan(&hour, &fresh, &old); err != nil {
			return err
		}
		if p := byHour[hour.UTC()]; p != nil {
			p.NewVisitors, p.OldVisitors = fresh, old
		}
	}
	for _, p := range points {
		if p.NewVisitors+p.OldVisitors != p.UV {
			p.Coverage.State, p.Coverage.Accuracy, p.Coverage.Reason = "partial", "estimated", "incomplete_identity_coverage"
		}
	}
	return rows.Err()
}

func (s *Store) partialSummary(ctx context.Context, siteID int64, start, end time.Time, filters []dimensionFilter, classify bool) (Summary, error) {
	return s.partialSummaryWithSessions(ctx, siteID, start, end, filters, classify, nil)
}

func (s *Store) partialSummaryWithSessions(ctx context.Context, siteID int64, start, end time.Time, filters []dimensionFilter, classify bool, card *cardSessionTotals) (Summary, error) {
	if len(filters) != 0 {
		return Summary{}, ErrInvalidFilter
	}
	if s.readTx == nil {
		view, release, err := s.readSnapshot(ctx)
		if err != nil {
			return Summary{}, err
		}
		defer release()
		s = view
	}
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return Summary{}, err
	}
	hours, edges := fullHours(start, end)
	var terms []string
	var args []any
	out := emptySummary(start)
	var expectedV, expectedI int64
	var first, last sql.NullTime
	if hours.Start.Before(hours.End) {
		err = s.reader().QueryRowContext(ctx, `SELECT COALESCE(SUM(pv),0),COALESCE(SUM(visits),0),COALESCE(SUM(uv),0),COALESCE(SUM(ip),0),
			COALESCE(MAX(uv),0),COALESCE(MAX(ip),0),MIN(bucket_hour),MAX(bucket_hour)
			FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?`, siteID, hours.Start, hours.End).
			Scan(&out.PV, &out.Visits, &expectedV, &expectedI, &out.UV, &out.IP, &first, &last)
		if err != nil {
			return Summary{}, err
		}
		if applied.Valid {
			from, until := localDayBounds(start, end.In(start.Location()))
			terms = append(terms, `SELECT kind,identity_key,1 AS full_hour,0 AS edge_pv FROM metric_identity_hours
				WHERE site_id=? AND bucket_date>=? AND bucket_date<? AND bucket_hour>=? AND bucket_hour<?`)
			args = append(args, siteID, from, until, hours.Start, hours.End)
		}
	}
	edgesCovered := true
	for _, edge := range edges {
		from, until := sqlTimeBound(edge.Start), sqlTimeBound(edge.End)
		terms = append(terms, `SELECT k.kind,CONVERT(IF(k.kind='v',p.visitor_key,p.ip_hash) USING ascii) AS identity_key,0 AS full_hour,1 AS edge_pv
			FROM page_views p CROSS JOIN (SELECT 'v' AS kind UNION ALL SELECT 'i') k
			WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0 AND (k.kind='v' OR p.ip_hash<>'')`)
		args = append(args, siteID, from, until)
		visits, covered, err := s.windowEdge(ctx, siteID, edge, true, card)
		if err != nil {
			return Summary{}, err
		}
		out.Visits += visits
		edgesCovered = edgesCovered && covered
	}
	var uv, ip, actualV, actualI, edgePV int64
	if len(terms) > 0 {
		classCounts, join := "0,0", ""
		if classify {
			classCounts = `COUNT(CASE WHEN f.first_valid_at>=? AND f.first_valid_at<? THEN 1 END),COUNT(CASE WHEN f.first_valid_at<? THEN 1 END)`
			join = firstSeenForIdentity
			from, until := sqlTimeBound(start), sqlTimeBound(end)
			args = append([]any{from, until, from}, args...)
			args = append(args, siteID)
		}
		query := `SELECT COUNT(CASE WHEN a.kind='v' THEN 1 END),COUNT(CASE WHEN a.kind='i' THEN 1 END),
			COALESCE(SUM(IF(a.kind='v',a.full_hours,0)),0),COALESCE(SUM(IF(a.kind='i',a.full_hours,0)),0),
			COALESCE(SUM(IF(a.kind='v',a.edge_views,0)),0),` + classCounts + `
			FROM (SELECT kind,identity_key,SUM(full_hour) full_hours,SUM(edge_pv) edge_views
				FROM (` + strings.Join(terms, " UNION ALL ") + `) w GROUP BY kind,identity_key) a` + join
		if err := s.reader().QueryRowContext(ctx, query, args...).Scan(&uv, &ip, &actualV, &actualI, &edgePV, &out.NewVisitors, &out.OldVisitors); err != nil {
			return Summary{}, err
		}
	}
	out.PV += edgePV
	out.UV, out.IP, out.Sessions = max(out.UV, uv), max(out.IP, ip), out.Visits
	if first.Valid {
		out.Coverage.Start, out.Coverage.End = first.Time, last.Time.Add(time.Hour)
	}
	if edgePV > 0 || (applied.Valid && !start.Before(applied.Time) && edgesCovered && (first.Valid || len(edges) > 0)) {
		out.Coverage.Start, out.Coverage.End = start, end
	}
	if applied.Valid && !start.Before(applied.Time) && actualV == expectedV && actualI == expectedI && edgesCovered && (!classify || out.NewVisitors+out.OldVisitors == uv) {
		day := dateAt(start, start.Location())
		if !end.After(day.AddDate(0, 0, 1)) {
			ok, err := s.dayHoursCovered(ctx, siteID, day)
			if err != nil {
				return Summary{}, err
			}
			if ok {
				out.Coverage = &Coverage{Start: start, End: end, State: "complete", Accuracy: "exact"}
			}
		}
	}
	return out, nil
}

// 在 hourly_metrics 中，缺失小时和无访问小时看起来相同。最多检查 25 个小时聚合，以及本地午夜对应的两个非整点 UTC 小时。
func (s *Store) dayHoursCovered(ctx context.Context, siteID int64, day time.Time) (bool, error) {
	hours, edges := fullHours(day, day.AddDate(0, 0, 1))
	parts := []string{"(SELECT COALESCE(SUM(pv),0) FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?)"}
	args := []any{siteID, day.Format(dateLayout), siteID, hours.Start, hours.End}
	for _, edge := range edges {
		parts = append(parts, "(SELECT COUNT(*) FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=0)")
		args = append(args, siteID, edge.Start.UTC(), edge.End.UTC())
	}
	var covered bool
	err := s.reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM daily_metrics WHERE site_id=? AND bucket_date=? AND pv="+strings.Join(parts, "+")+")", args...).Scan(&covered)
	return covered, err
}

// 小时快照不能拆分；站点午夜和截止时刻两侧的非完整 UTC 小时均不能计入。
func (s *Store) aggregateCardWindow(ctx context.Context, siteID int64, start, end time.Time) (Summary, error) {
	var out Summary
	hours, _ := fullHours(start, end)
	if hours.Start.Before(hours.End) {
		var first, last sql.NullTime
		var maxUV, maxIP int64
		err := s.reader().QueryRowContext(ctx, `SELECT MIN(bucket_hour),MAX(bucket_hour),COALESCE(SUM(pv),0),
			COALESCE(MAX(uv),0),COALESCE(MAX(ip),0),COALESCE(SUM(uv),0),COALESCE(SUM(ip),0),COALESCE(SUM(visits),0) FROM hourly_metrics
			WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?`, siteID, hours.Start, hours.End).
			Scan(&first, &last, &out.PV, &maxUV, &maxIP, &out.UV, &out.IP, &out.Visits)
		if err != nil {
			return Summary{}, err
		}
		var card cardSessionTotals
		if err := s.addCardHours(ctx, siteID, hours, start, end, &card); err != nil {
			return Summary{}, err
		}
		// 没有访问的小时不会留下 hourly_metrics 行。addCardHours 通过空档会话探测和
		// 日总数核对区分“确定无流量”与“会话证据缺失”，不能再要求每个小时都有行。
		if !card.incomplete && card.sessions > 0 && card.sessions == out.Visits {
			out.Sessions = card.sessions
			out.BounceRateAvailable = true
			out.BounceRate = bounceRate(card.bounces, card.sessions)
			out.AvgDuration = averageDuration(card.duration, card.closed)
			out.AvgDurationAvailable = card.closed > 0
		}
		if s.hot != nil && !first.Valid {
			hot, err := s.hot.ReadSiteAggregateRange(ctx, siteID, hours.Start, hours.End, start.Location().String(), "hour")
			if err != nil {
				return Summary{}, err
			}
			covered := len(hot.Points) > 0 && hot.PV > 0 && hot.UV > 0 && hot.IP > 0
			for _, p := range hot.Points {
				covered = covered && p.PV > 0 && p.UV > 0 && p.IP > 0 && !p.Start.Before(hours.Start) && !p.End.After(hours.End)
			}
			if covered {
				out.PV, out.UV, out.IP, out.Visits, out.Sessions = hot.PV, hot.UV, hot.IP, hot.Visits, hot.Visits
				out.Coverage = &Coverage{Start: hot.Points[0].Start, End: hot.Points[len(hot.Points)-1].End, State: "partial", Accuracy: "estimated", Reason: "redis_hot_fallback"}
				if card, ok := s.readHotCard(ctx, siteID, hours.Start, hours.End, "hour"); ok {
					applyHotCard(&out, card)
				}
				return out, nil
			}
		}
		if first.Valid {
			// 小时去重值不能相加作为区间去重值。历史部分日通常已经超过 Redis 小时
			// 草图 TTL，此时用同一站点的全天去重值限制小时和，得到不会高于全天的估算上界；
			// 日表尚未覆盖当前小时时不使用过期的日值截断。
			coverageReason := "hourly_aggregate"
			day := dateAt(start, start.Location())
			if start.Equal(day) && !end.After(day.AddDate(0, 0, 1)) {
				pv, visits, dayUV, dayIP, found, err := s.dailyCardDistinctUpperBound(ctx, siteID, day)
				if err != nil {
					return Summary{}, err
				}
				if found && pv >= out.PV && visits >= out.Visits {
					bounded := false
					if dayUV >= maxUV && out.UV > dayUV {
						out.UV, bounded = dayUV, true
					}
					if dayIP >= maxIP && out.IP > dayIP {
						out.IP, bounded = dayIP, true
					}
					if bounded {
						coverageReason = "daily_hll_upper_bound"
					}
				}
			}
			if !out.BounceRateAvailable {
				out.Sessions = out.Visits
			}
			out.Coverage = &Coverage{Start: first.Time.UTC(), End: last.Time.UTC().Add(time.Hour), State: "partial", Accuracy: "estimated", Reason: coverageReason}
			if card, ok := s.readHotCard(ctx, siteID, hours.Start, hours.End, "hour"); ok {
				applyHotCard(&out, card)
			}
			return out, nil
		}
	}
	out = emptySummary(start)
	out.Coverage.Accuracy, out.Coverage.Reason = "unavailable", errDetailCoverage.Error()
	return out, nil
}

// dailyCardDistinctUpperBound 返回站点某个本地自然日的全天去重上界。
// 结果与 periodBuckets 的单日卡片口径一致：日表值与每日 HLL 估算取较大值。
func (s *Store) dailyCardDistinctUpperBound(ctx context.Context, siteID int64, day time.Time) (pv, visits, uv, ip int64, found bool, err error) {
	err = s.reader().QueryRowContext(ctx, `SELECT d.pv,d.visits,
		GREATEST(d.uv,COALESCE(v.estimate,0)),GREATEST(d.ip,COALESCE(i.estimate,0))
		FROM daily_metrics d
		LEFT JOIN metric_hll_days v ON v.site_id=d.site_id AND v.bucket_date=d.bucket_date AND v.kind='v' AND v.scope='site'
		LEFT JOIN metric_hll_days i ON i.site_id=d.site_id AND i.bucket_date=d.bucket_date AND i.kind='i' AND i.scope='site'
		WHERE d.site_id=? AND d.bucket_date=?`, siteID, day.Format(dateLayout)).
		Scan(&pv, &visits, &uv, &ip)
	if err == sql.ErrNoRows {
		return 0, 0, 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, 0, 0, false, err
	}
	return pv, visits, uv, ip, true, nil
}

func (s *Store) currentDayCard(ctx context.Context, siteID int64, start, end time.Time) (Summary, error) {
	var out Summary
	var updated time.Time
	var closed, duration int64
	err := s.reader().QueryRowContext(ctx, `SELECT pv,uv,ip,visits,new_visitors,old_visitors,sessions_closed,total_duration_ms,updated_at
		FROM daily_metrics WHERE site_id=? AND bucket_date=? AND updated_at<?`, siteID, start.Format(dateLayout), end.UTC()).
		Scan(&out.PV, &out.UV, &out.IP, &out.Visits, &out.NewVisitors, &out.OldVisitors, &closed, &duration, &updated)
	if err == sql.ErrNoRows {
		if hot, ok := s.readHotCard(ctx, siteID, start, end, "day"); ok {
			out = Summary{
				PV: hot.PV, UV: hot.UV, IP: hot.IP, Visits: hot.Visits,
				Coverage: &Coverage{Start: start, End: end, State: "partial", Accuracy: "estimated", Reason: "redis_realtime"},
			}
			applyHotCard(&out, hot)
			s.applyHotCohort(ctx, &out, siteID, start, end)
			return out, nil
		}
		return s.aggregateCardWindow(ctx, siteID, start, end)
	}
	if err != nil {
		return Summary{}, err
	}
	out.Sessions, out.AvgDuration = out.Visits, averageDuration(duration, closed)
	out.AvgDurationAvailable = closed > 0
	out.Coverage = &Coverage{Start: start, End: updated.UTC(), State: "partial", Accuracy: "estimated", Reason: "hll_estimate"}
	usedHot := false
	if card, ok := s.readHotCard(ctx, siteID, start, end, "day"); ok {
		if card.PV >= out.PV && card.Visits >= out.Visits {
			out.PV, out.UV, out.IP, out.Visits = card.PV, card.UV, card.IP, card.Visits
			out.Coverage = &Coverage{Start: start, End: end, State: "partial", Accuracy: "estimated", Reason: "redis_realtime"}
			applyHotCard(&out, card)
			s.applyHotCohort(ctx, &out, siteID, start, end)
			usedHot = true
		}
	}
	if !usedHot {
		if hourly, hourlyErr := s.aggregateCardWindow(ctx, siteID, start, end); hourlyErr == nil &&
			hourly.BounceRateAvailable && hourly.Sessions == out.Visits {
			out.Sessions = hourly.Sessions
			out.BounceRateAvailable = true
			out.BounceRate = hourly.BounceRate
			out.AvgDuration = hourly.AvgDuration
			out.AvgDurationAvailable = hourly.AvgDurationAvailable
		}
	}
	return out, nil
}

func (s *Store) cardSummary(ctx context.Context, siteID int64, start, end time.Time) (Summary, error) {
	if !end.After(start) {
		return emptySummary(start), nil
	}
	// 日表按站点民用日期索引，即使调用方传入的是同一截止时刻的 UTC 表示。
	end = end.In(start.Location())
	if s.hllOnly {
		if !end.Equal(dateAt(end, start.Location())) {
			return s.aggregateCardWindow(ctx, siteID, start, end)
		}
		out, err := s.periodSummary(ctx, siteID, start, end, nil, false)
		if err != nil {
			return Summary{}, err
		}
		hours, _ := fullHours(start, end)
		var card cardSessionTotals
		if err := s.addCardHours(ctx, siteID, hours, start, end, &card); err != nil {
			return Summary{}, err
		}
		if !card.incomplete && card.sessions == out.Visits {
			out.Sessions = card.sessions
			out.BounceRateAvailable = card.sessions > 0
			out.BounceRate, out.AvgDuration = bounceRate(card.bounces, card.sessions), averageDuration(card.duration, card.closed)
			out.AvgDurationAvailable = card.closed > 0
		}
		if !out.BounceRateAvailable {
			if hot, ok := s.readHotCard(ctx, siteID, start, end, "day"); ok {
				applyHotCard(&out, hot)
			}
		}
		return out, nil
	}
	s, release, err := s.readSnapshot(ctx)
	if err != nil {
		return Summary{}, err
	}
	defer release()
	hours, edges := fullHours(start, end)
	var out Summary
	var card cardSessionTotals
	if dateAt(start, start.Location()).Equal(start) && dateAt(end, start.Location()).Equal(end) {
		out, err = s.periodSummary(ctx, siteID, start, end, nil, true)
		if err != nil {
			return Summary{}, err
		}
		for _, edge := range edges {
			if _, _, err := s.windowEdge(ctx, siteID, edge, false, &card); err != nil {
				return Summary{}, err
			}
		}
	} else {
		out, err = s.partialSummaryWithSessions(ctx, siteID, start, end, nil, true, &card)
		if err != nil {
			return Summary{}, err
		}
	}
	if err := s.addCardHours(ctx, siteID, hours, start, end, &card); err != nil {
		return Summary{}, err
	}
	if card.incomplete || card.sessions != out.Visits || (card.sessions == 0 && out.Coverage.Accuracy != "exact") {
		if hot, ok := s.readHotCard(ctx, siteID, start, end, "day"); ok {
			applyHotCard(&out, hot)
			return out, nil
		}
		out.BounceRateAvailable = false
		out.BounceRate, out.AvgDuration = 0, 0
		out.AvgDurationAvailable = false
		out.Coverage.State, out.Coverage.Accuracy, out.Coverage.Reason = "partial", "estimated", incompleteCardSessions
	} else {
		out.BounceRateAvailable = card.sessions > 0
		out.BounceRate, out.AvgDuration = bounceRate(card.bounces, card.sessions), averageDuration(card.duration, card.closed)
		out.AvgDurationAvailable = card.closed > 0
	}
	return out, nil
}
