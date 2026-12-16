//go:build integration

package analytics

import (
	"encoding/json"
	"testing"
	"time"
)

func TestOverviewKeepsAverageDurationWhenBounceUnavailable(t *testing.T) {
	card := Summary{
		AvgDuration:          12.5,
		AvgDurationAvailable: true,
		Coverage:             &Coverage{State: "partial", Accuracy: "estimated", Reason: "hll_estimate"},
	}
	data, err := json.Marshal(OverviewBlock{Today: card})
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Today map[string]json.RawMessage `json:"today"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.Today["bounce_rate"]) != "null" || string(wire.Today["avg_duration"]) != "12.5" {
		t.Fatalf("unavailable bounce should not hide average duration: %s", data)
	}
}

func TestOverviewHidesAverageDurationWithoutCloseEvidence(t *testing.T) {
	card := Summary{
		Coverage: &Coverage{State: "partial", Accuracy: "estimated", Reason: "hll_estimate"},
	}
	data, err := json.Marshal(OverviewBlock{Today: card})
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Today map[string]json.RawMessage `json:"today"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.Today["avg_duration"]) != "null" {
		t.Fatalf("no closed session evidence must not encode zero duration: %s", data)
	}
	card.AvgDurationAvailable = true
	data, err = json.Marshal(OverviewBlock{Today: card})
	if err != nil || json.Unmarshal(data, &wire) != nil {
		t.Fatalf("encode known zero duration: %s err=%v", data, err)
	}
	if string(wire.Today["avg_duration"]) != "0" {
		t.Fatalf("known zero duration must stay numeric: %s", data)
	}
	card.BounceRateAvailable = true
	card.BounceRate = 0.5
	data, err = json.Marshal(OverviewBlock{Today: card})
	if err != nil || json.Unmarshal(data, &wire) != nil {
		t.Fatalf("encode bounce without duration evidence: %s err=%v", data, err)
	}
	if string(wire.Today["bounce_rate"]) != "0.5" {
		t.Fatalf("known bounce must stay numeric: %s", data)
	}
}

func TestOverviewDailyHLLUpperBoundHidesUnclassifiedVisitors(t *testing.T) {
	card := Summary{
		Coverage: &Coverage{State: "partial", Accuracy: "estimated", Reason: "daily_hll_upper_bound"},
	}
	data, err := json.Marshal(OverviewBlock{Today: card})
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Today map[string]json.RawMessage `json:"today"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"new_visitors", "old_visitors", "bounce_rate", "avg_duration"} {
		if string(wire.Today[field]) != "null" {
			t.Fatalf("unclassified %s = %s, want null: %s", field, wire.Today[field], data)
		}
	}
}

func TestOverviewBounceUsesEmptyHourCoverage(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	hour := f.day.Add(time.Hour)
	f.exec(t, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,sessions_closed,total_duration_ms,updated_at)
		VALUES(?,?,1,1,1,1,1,0,1,2000,?)`, site, f.day.Format(dateLayout), hour.Add(time.Minute))
	f.exec(t, `INSERT INTO hourly_metrics
		(site_id,bucket_hour,pv,uv,ip,visits,updated_at,card_sessions,card_bounces,card_closed,card_duration_ms)
		VALUES(?,?,1,1,1,1,?,1,1,1,2000)`, site, hour, hour.Add(time.Minute))

	got, err := f.Store.EnableHLLOnly().currentDayCard(t.Context(), site, f.day, f.day.Add(12*time.Hour))
	if err != nil || !got.BounceRateAvailable || got.BounceRate != 1 || !got.AvgDurationAvailable || got.AvgDuration != 2 {
		t.Fatalf("single populated hour with empty gaps = %+v coverage=%+v err=%v", got, got.Coverage, err)
	}
}

func TestOverviewPartialDayBoundsDistinctCountsByDailyTotals(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	day := f.day
	for hour := 0; hour < 24; hour++ {
		at := day.Add(time.Duration(hour) * time.Hour)
		f.exec(t, `INSERT INTO hourly_metrics
			(site_id,bucket_hour,pv,uv,ip,visits,updated_at,card_sessions,card_bounces,card_closed,card_duration_ms)
			VALUES(?,?,10,8,5,9,?,9,9,0,0)`, site, at, at.Add(time.Minute))
	}
	f.exec(t, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,sessions_closed,total_duration_ms,updated_at)
		VALUES(?,?,240,100,40,216,100,0,0,0,?)`, site, day.Format(dateLayout), day.AddDate(0, 0, 1))

	got, err := f.Store.EnableHLLOnly().cardSummary(t.Context(), site, day, day.Add(22*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// 22 个小时各自独立去重后相加会得到 UV=176、IP=110，超过昨日全天的 100/40。
	// 缺少小时草图时只能返回不高于全天去重值的估算上界，不能把小时值当成可加指标。
	if got.PV != 220 || got.Visits != 198 || got.UV != 100 || got.IP != 40 {
		t.Fatalf("partial day distinct counts = %+v, want pv=220 visits=198 uv=100 ip=40", got)
	}
	if got.Coverage == nil || got.Coverage.Accuracy != "estimated" || got.Coverage.Reason != "daily_hll_upper_bound" {
		t.Fatalf("partial day coverage = %+v, want daily HLL upper bound", got.Coverage)
	}
}

func TestOverviewPartialDayKeepsTighterHourlyUpperBound(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	day := f.day
	for hour := 0; hour < 24; hour++ {
		at := day.Add(time.Duration(hour) * time.Hour)
		f.exec(t, `INSERT INTO hourly_metrics
			(site_id,bucket_hour,pv,uv,ip,visits,updated_at,card_sessions,card_bounces,card_closed,card_duration_ms)
			VALUES(?,?,1,1,1,1,?,1,1,0,0)`, site, at, at.Add(time.Minute))
	}
	f.exec(t, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,sessions_closed,total_duration_ms,updated_at)
		VALUES(?,?,24,100,40,24,100,0,0,0,?)`, site, day.Format(dateLayout), day.AddDate(0, 0, 1))

	got, err := f.Store.EnableHLLOnly().cardSummary(t.Context(), site, day, day.Add(22*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.PV != 22 || got.Visits != 22 || got.UV != 22 || got.IP != 22 {
		t.Fatalf("partial day tighter hourly bound = %+v, want pv/visits/uv/ip=22", got)
	}
	if got.Coverage == nil || got.Coverage.Accuracy != "estimated" || got.Coverage.Reason != "hourly_aggregate" {
		t.Fatalf("partial day coverage = %+v, want hourly aggregate when hourly sum is tighter", got.Coverage)
	}
}

func TestOverviewSessionHours(t *testing.T) {
	f := newSiteMetricsFixture(t)
	ctx := t.Context()
	loc := time.UTC
	day := f.day.In(loc)
	site := f.site(t, loc.String())
	t.Cleanup(func() {
		if _, err := f.db.Exec("DELETE FROM page_leave_events WHERE site_id=?", site); err != nil {
			t.Error(err)
		}
	})
	leave := func(session, page, event string, duration int64, received time.Time) {
		t.Helper()
		if err := f.repo.ApplySessionPageLeave(ctx, site, 0, session, page, event, duration, 80, received); err != nil {
			t.Fatal(err)
		}
	}
	check := func(start, end time.Time, visits, bounces, closed, duration int64) Summary {
		t.Helper()
		var n, b, c, d int64
		err := f.db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(page_views=1),0),COUNT(ended_at),
			COALESCE(SUM(IF(ended_at IS NULL,0,duration_ms)),0) FROM sessions
			WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0`, site, sqlTimeBound(start), sqlTimeBound(end)).Scan(&n, &b, &c, &d)
		if err != nil || n != visits || b != bounces || c != closed || d != duration {
			t.Fatalf("明细对账 [%v,%v)：%d/%d/%d/%d，错误 %v", start, end, n, b, c, d, err)
		}
		got, err := f.cardSummary(ctx, site, start, end)
		if err != nil || !got.BounceRateAvailable || got.Visits != n || got.BounceRate != bounceRate(b, n) ||
			got.AvgDuration != averageDuration(d, c) || got.Coverage.Reason == incompleteCardSessions {
			t.Fatalf("卡片 [%v,%v)：%+v，覆盖 %+v，错误 %v", start, end, got, got.Coverage, err)
		}
		return got
	}
	start := day.Add(7*time.Hour + 15*time.Minute)
	end := day.AddDate(0, 0, 1)
	f.hit(t, site, start, "p1", "returning", "ip1", "s1", false)
	f.hit(t, site, start.Add(time.Minute), "p2", "returning", "ip1", "s2", false)
	f.hit(t, site, start.Add(time.Hour), "p3", "other", "ip2", "s3", false)
	f.hit(t, site, start, "bot", "bot", "bot", "bot", true)
	f.hit(t, f.site(t, "UTC"), start, "p1", "returning", "ip1", "s1", false)
	check(day, end, 3, 3, 0, 0)
	leave("s1", "p1", "l1", 1500, end.Add(2*time.Hour))
	leave("s1", "p1", "l1-retry", 5500, end.Add(3*time.Hour))
	check(day, end, 3, 3, 1, 1500)
	f.hit(t, site, end.Add(time.Hour), "p4", "returning", "ip1", "s1", false)
	f.hit(t, site, end.Add(time.Hour), "p4", "returning", "ip1", "s1", false)
	leave("s1", "p4", "l4", 2500, end.Add(4*time.Hour))
	// 乱序到达的第三次浏览不能再次扣除同一会话的跳出次数。
	f.hit(t, site, start.Add(-2*time.Hour), "p5", "returning", "ip1", "s1", false)
	leave("s2", "p2", "l2", 0, start.Add(time.Minute))
	yesterday := check(day, end, 3, 2, 2, 4000)
	if yesterday.PV != 4 || yesterday.UV != 2 || yesterday.IP != 2 || yesterday.NewVisitors != 2 {
		t.Fatalf("回访改变了会话归属或身份计数：%+v", yesterday)
	}
	check(day, start.Add(time.Nanosecond), 1, 0, 1, 4000)
	check(start.Add(time.Nanosecond), start.Add(time.Hour), 1, 1, 1, 0)
	check(day, start.Add(time.Hour), 2, 1, 2, 4000)
	f.hit(t, site, end.Add(2*time.Hour), "p6", "returning", "ip1", "s4", false)
	today := check(end, end.Add(6*time.Hour), 1, 1, 0, 0)
	if today.PV != 2 || today.OldVisitors != 1 || today.NewVisitors != 0 {
		t.Fatalf("次日回访人数错误：%+v", today)
	}
	legacySite := f.site(t, "UTC")
	f.hit(t, legacySite, end.Add(5*time.Hour), "legacy", "returning", "ip1", "legacy", false)
	f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", legacySite, end.Add(5*time.Hour))
	f.hit(t, legacySite, end.Add(5*time.Hour+time.Minute), "recreated", "other", "ip2", "recreated", false)
	var incomplete bool
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions IS NULL FROM hourly_metrics
		WHERE site_id=? AND bucket_hour=?`, legacySite, end.Add(5*time.Hour)).Scan(&incomplete); err != nil || !incomplete {
		t.Fatalf("重建的小时忽略了残留会话：未覆盖标记 %v，错误 %v", incomplete, err)
	}

	// 明细过期不影响已覆盖的完整小时；裁剪小时失去时段分布，不能用残留明细给出精确零。
	f.exec(t, "DELETE FROM sessions WHERE site_id=? AND started_at>=? AND started_at<?", site, day, end)
	after, err := f.cardSummary(ctx, site, day, end)
	if err != nil || !after.BounceRateAvailable || after.BounceRate != yesterday.BounceRate || after.AvgDuration != yesterday.AvgDuration {
		t.Fatalf("明细过期后的已覆盖小时：%+v，错误 %v", after, err)
	}
	checkMissing := func(from, until time.Time) {
		t.Helper()
		got, err := f.cardSummary(ctx, site, from, until)
		if err != nil || got.BounceRateAvailable || got.Coverage.State != "partial" || got.Coverage.Reason != incompleteCardSessions {
			t.Fatalf("缺少会话覆盖：%+v，覆盖 %+v，错误 %v", got, got.Coverage, err)
		}
		data, err := json.Marshal(OverviewBlock{Today: got})
		var wire struct {
			Today map[string]any `json:"today"`
		}
		if err != nil || json.Unmarshal(data, &wire) != nil {
			t.Fatalf("未覆盖卡片编码失败：%s，错误 %v", data, err)
		}
		for _, key := range []string{"bounce_rate", "avg_duration"} {
			if v, ok := wire.Today[key]; !ok || v != nil {
				t.Errorf("未知的 %s 应为 null：%+v", key, wire.Today)
			}
		}
		if wire.Today["pv"] != float64(got.PV) {
			t.Fatalf("缺少比率不应隐藏 PV：%+v", wire.Today)
		}
	}
	checkMissing(day, start.Add(time.Minute))
	f.exec(t, "UPDATE hourly_metrics SET card_sessions=NULL WHERE site_id=? AND bucket_hour=?", site, start.UTC().Truncate(time.Hour))
	checkMissing(day, end)
	// 小时与明细同时缺失时，不能用同一组残缺小时自证部分日卡片完整。
	f.hit(t, site, end.Add(3*time.Hour), "p7", "other", "ip2", "s5", false)
	f.exec(t, "DELETE FROM sessions WHERE site_id=? AND session_key='s5'", site)
	f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", site, end.Add(3*time.Hour))
	checkMissing(end, end.Add(6*time.Hour))
	f.exec(t, "UPDATE daily_metrics SET visits=visits-1 WHERE site_id=? AND bucket_date=?", site, end.Format(time.DateOnly))
	check(end, end.Add(6*time.Hour), 1, 1, 0, 0)
	// 聚合过期后的迟到事件可能同时重建明细与小时行。
	f.exec(t, `INSERT INTO retention_runs(site_id,category,cutoff,deleted_rows,status,started_at)
		VALUES(?,'hourly_metrics',?,1,'complete',?)`, site, end.AddDate(0, 0, 1), end.AddDate(0, 0, 2))
	checkMissing(end, end.Add(6*time.Hour))
}

func TestOverviewSessionHourTimezones(t *testing.T) {
	f := newSiteMetricsFixture(t)
	for _, tc := range []struct {
		zone        string
		month       time.Month
		day, length int
	}{
		{"America/New_York", time.March, 10, 23},
		{"America/New_York", time.November, 3, 25},
		{"Asia/Kathmandu", time.January, 7, 24},
	} {
		t.Run(tc.zone+"/"+tc.month.String(), func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			day := time.Date(2030, tc.month, tc.day, 0, 0, 0, 0, loc)
			end := day.AddDate(0, 0, 1)
			if end.Sub(day) != time.Duration(tc.length)*time.Hour {
				t.Fatal("测试使用的自然日长度不符")
			}
			id := f.site(t, tc.zone)
			for i, at := range []time.Time{day.Add(-time.Millisecond), day, day.Add(90 * time.Minute), day.Add(150 * time.Minute), end.Add(-time.Millisecond), end} {
				key := at.UTC().Format("20060102150405.000")
				f.hit(t, id, at, key, key, "ip", key, false)
				if i == 2 {
					f.hit(t, id, end.Add(time.Minute), key+"-again", key, "ip", key, false)
				}
			}
			now := end.Add(3*time.Hour + 7*time.Minute)
			for _, until := range []time.Time{end, end.UTC(), yesterdayAtNow(now)} {
				got, err := f.cardSummary(t.Context(), id, day, until)
				var n, b int64
				if e := f.db.QueryRowContext(t.Context(), `SELECT COUNT(*),SUM(page_views=1) FROM sessions
					WHERE site_id=? AND started_at>=? AND started_at<?`, id, day.UTC(), until.UTC()).Scan(&n, &b); e != nil {
					t.Fatal(e)
				}
				if err != nil || !got.BounceRateAvailable || got.Visits != n || got.BounceRate != bounceRate(b, n) {
					t.Fatalf("窗口 [%v,%v)：%+v，期望跳出 %d/%d，错误 %v", day, until, got, b, n, err)
				}
			}
		})
	}
}

func TestOverviewSessionReadSnapshot(t *testing.T) {
	f := newSiteMetricsFixture(t)
	ctx := t.Context()
	site := f.site(t, "UTC")
	t.Cleanup(func() {
		if _, err := f.db.Exec("DELETE FROM page_leave_events WHERE site_id=?", site); err != nil {
			t.Error(err)
		}
	})
	day := f.day
	next := day.AddDate(0, 0, 1)
	at := day.Add(6*time.Hour + 15*time.Minute)
	f.hit(t, site, at, "one", "visitor", "ip", "session", false)
	view, release, err := f.readSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	check := func(store *Store, end time.Time, bounce, duration float64) {
		t.Helper()
		got, err := store.cardSummary(ctx, site, day, end)
		if err != nil || !got.BounceRateAvailable || got.Visits != 1 || got.BounceRate != bounce || got.AvgDuration != duration {
			t.Fatalf("截止 %v，期望跳出率/时长 %g/%g：%+v，错误 %v", end, bounce, duration, got, err)
		}
	}
	// 先建立报表快照，再从另一连接提交跨日浏览和离开。整日摘要与裁剪小时必须各自读到同一版本。
	check(view, next, 1, 0)
	f.hit(t, site, next.Add(time.Hour), "two", "visitor", "ip", "session", false)
	if err := f.repo.ApplySessionPageLeave(ctx, site, 0, "session", "one", "leave", 2500, 80, next); err != nil {
		t.Fatal(err)
	}
	for _, end := range []time.Time{next, at.Add(time.Minute)} {
		check(view, end, 1, 0)
		check(f.Store, end, 0, 2.5)
	}
}
