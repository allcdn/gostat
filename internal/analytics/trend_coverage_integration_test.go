//go:build integration

package analytics

import (
	"fmt"
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestTrendDailyCohortEvidence(t *testing.T) {
	f := newSiteMetricsFixture(t)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, zone.String())
	day := civilDate(f.day, zone)
	previous := day.AddDate(0, 0, -1)
	filter := Filter{SiteID: id, Timezone: zone.String(), Start: day.Format(dateLayout), End: day.Format(dateLayout), Granularity: "hour"}
	for _, group := range []struct {
		day        time.Time
		fresh, old int
	}{{day, 4, 0}, {previous, 0, 4}} {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at) VALUES(?,?,6,4,1,5,?,?,UTC_TIMESTAMP(3))", id, group.day.Format(dateLayout), group.fresh, group.old)
		f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,'visitor_type',UNHEX(SHA2('old',256)),'old','old',6,4,1,5,UTC_TIMESTAMP(3))", id, group.day.Format(dateLayout))
	}
	store := f.Store.EnableHLLOnly()
	read := func(t *testing.T, kind string, g Filter) Report {
		t.Helper()
		r, err := store.V2Report(t.Context(), kind, g)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// 旧维度和旧日报的互补数字均不能证明首次访问时间。
	for _, group := range []string{"new", "old"} {
		g := filter
		g.Visitor = group
		r := read(t, ReportTrend, g)
		if len(r.Series) != 0 || r.Unavailable["summary"] != errDetailCoverage.Error() {
			t.Fatalf("unversioned %s: %+v", group, r)
		}
	}
	for _, item := range []struct {
		day  time.Time
		kind string
	}{{day, "new"}, {previous, "old"}} {
		f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,6,4,1,5,UTC_TIMESTAMP(3))", id, item.day.Format(dateLayout), hotstats.VisitorCohortDimension, item.kind, item.kind, item.kind)
	}
	visitor := read(t, ReportVisitor, filter)
	for _, group := range []string{"new", "old"} {
		t.Run(group, func(t *testing.T) {
			g := filter
			g.VisitorType, g.Compare = group, "previous"
			r := read(t, ReportTrend, g)
			want, other, uv := int64(6), int64(0), visitor.Summary.NewVisitors
			if group == "old" {
				want, other, uv = 0, 6, visitor.Summary.OldVisitors
			}
			if len(r.Unavailable) != 0 || r.Granularity != "day" || r.Coverage.Accuracy != "estimated" ||
				r.Summary.PV != want || r.Summary.UV != uv || r.Summary.IP != want/6 || r.Summary.Visits != want*5/6 || r.Summary.ComparePV != other ||
				len(r.Rows) != 1 || len(r.Series) != 1 || !r.Series[0].Start.Equal(day.UTC()) || !r.Series[0].End.Equal(day.AddDate(0, 0, 1).UTC()) ||
				r.Series[0].PV != want || r.Series[0].ComparePV != other || r.Series[0].CompareCoverage == nil {
				t.Fatalf("%s: summary=%+v series=%+v unavailable=%v", group, r.Summary, r.Series, r.Unavailable)
			}
		})
	}
	for _, tc := range []struct {
		name       string
		fresh, old int
		start      time.Time
	}{{"mixed", 1, 3, day}, {"no cohort counts", 0, 0, day}, {"period is not a sum of daily cohorts", 4, 0, previous.AddDate(0, 0, -28)}} {
		t.Run(tc.name, func(t *testing.T) {
			f.exec(t, "DELETE FROM dimension_daily WHERE site_id=? AND dimension=? AND bucket_date=?", id, hotstats.VisitorCohortDimension, filter.Start)
			f.exec(t, "UPDATE daily_metrics SET new_visitors=?,old_visitors=? WHERE site_id=? AND bucket_date=?", tc.fresh, tc.old, id, filter.Start)
			g := filter
			g.Start, g.Visitor = tc.start.Format(dateLayout), "old"
			r := read(t, ReportTrend, g)
			if r.Unavailable["summary"] != errDetailCoverage.Error() || r.Coverage.Accuracy != "unavailable" {
				t.Fatalf("summary=%+v unavailable=%v", r.Summary, r.Unavailable)
			}
		})
	}
}

func TestTrendMixedVisitorFacts(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, _ := reportReadRedis(t)
	hot := hotstats.New(client, hotstats.Options{Prefix: prefix, DetailTTL: 7 * 24 * time.Hour})
	s := f.Store.EnableHLLOnly().WithHotReader(hot)
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, loc.String())
	day := dateAt(time.Now(), loc).AddDate(0, 0, -2)
	next := day.AddDate(0, 0, 1)
	add := func(v string, at, created time.Time, ip string) {
		t.Helper()
		key := fmt.Sprintf("%s-%d", v, at.Unix())
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: id, SiteTimezone: loc.String(), EventID: key, PageViewID: key, SessionKey: key, VisitorKey: v, VisitorCreated: created, Time: at, IPHash: ip, IPAddress: ip}); err != nil {
			t.Fatal(err)
		}
	}
	first := day.Add(time.Minute)
	earlier := day.AddDate(0, 0, -3)
	add("first", first, first, "192.0.2.1")
	add("old", day.Add(time.Hour), earlier, "192.0.2.2")
	add("first", next.Add(time.Minute), first, "192.0.2.1")
	add("old", next.Add(2*time.Minute), earlier, "192.0.2.2")
	add("old2", next.Add(3*time.Minute), earlier, "192.0.2.2")
	add("new2", next.Add(4*time.Minute), next.Add(4*time.Minute), "192.0.2.3")
	read := func(t *testing.T, start time.Time, group, grain string) Report {
		t.Helper()
		r, err := s.V2Report(t.Context(), ReportTrend, Filter{SiteID: id, Timezone: loc.String(), Visitor: group, Start: start.Format(dateLayout), End: next.Format(dateLayout), Granularity: grain})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	checkDay := func(t *testing.T) {
		t.Helper()
		for _, tc := range []struct {
			group  string
			pv, ip int64
		}{{"new", 1, 1}, {"old", 3, 2}} {
			r := read(t, next, tc.group, "day")
			if len(r.Rows) != 1 || len(r.Series) != 1 || len(r.Unavailable) != 0 || r.Summary.PV != tc.pv || r.Series[0].UV != tc.pv || r.Summary.IP != tc.ip || r.Rows[0].Visits != tc.pv {
				t.Fatalf("%s: summary=%+v rows=%+v unavailable=%v", tc.group, r.Summary, r.Rows, r.Unavailable)
			}
		}
	}
	checkPeriod := func(t *testing.T) {
		t.Helper()
		for _, tc := range []struct {
			group string
			ip    int64
		}{{"new", 2}, {"old", 1}} {
			for _, grain := range []string{"day", "week"} {
				r := read(t, day, tc.group, grain)
				if r.Summary.PV != 3 || r.Summary.UV != 2 || r.Summary.IP != tc.ip || r.Summary.Visits != 3 || len(r.Unavailable) != 0 {
					t.Fatalf("%s/%s: summary=%+v unavailable=%v", tc.group, grain, r.Summary, r.Unavailable)
				}
				if grain == "day" && (len(r.Rows) != 2 || r.Rows[1].PV != 2) || grain == "week" && (len(r.Rows) != 1 || r.Rows[0].UV != 2 || r.Rows[0].IP != tc.ip) {
					t.Fatal(r.Rows)
				}
			}
		}
	}
	t.Run("unflushed day and period", func(t *testing.T) { checkDay(t); checkPeriod(t) })
	fl := hotstats.NewFlusher(client, f.db, prefix).SetTiming(0, 0)
	if _, err := fl.FlushOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"metric_hll_days", "ip_daily"} {
			if _, err := f.db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
				t.Error(err)
			}
		}
	})
	t.Run("flushed retains same scope", func(t *testing.T) { checkDay(t); checkPeriod(t) })
	keys, err := client.Keys(t.Context(), prefix+":*").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) > 0 {
		if err := client.Del(t.Context(), keys...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("expired members leave valid persisted day", func(t *testing.T) {
		checkDay(t)
		r := read(t, day, "old", "day")
		if r.Unavailable["summary"] != errDetailCoverage.Error() || len(r.Rows) != 1 || r.Rows[0].PV != 1 || len(r.Warnings) == 0 {
			t.Fatalf("summary=%+v rows=%+v unavailable=%v warnings=%v", r.Summary, r.Rows, r.Unavailable, r.Warnings)
		}
	})
}

func TestTrendSparseSnapshots(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, hot := reportReadRedis(t)
	id := f.site(t, "UTC")
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	start := f.day.AddDate(0, 0, -29)
	put := func(at time.Time, key string) {
		t.Helper()
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: id, SiteTimezone: "UTC", Time: at.Add(time.Hour), EventID: key, PageViewID: key, SessionKey: key, VisitorKey: "shared", IPHash: "ip"}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T, g Filter) Report {
		t.Helper()
		r, err := store.V2Report(t.Context(), ReportTrend, g)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	base := Filter{SiteID: id, Timezone: "UTC", Start: start.Format(dateLayout), End: f.day.Format(dateLayout), Granularity: "day"}
	first := start.AddDate(0, 0, 2)
	put(first, "first")
	put(f.day, "last")
	put(first.AddDate(0, 0, -30), "base")
	t.Run("sparse periods deduplicate only retained days and compare independently", func(t *testing.T) {
		g := base
		g.Compare = "previous"
		r := read(t, g)
		if len(r.Rows) != 2 || len(r.Series) != 2 || r.Summary.PV != 2 || r.Summary.Visits != 2 || r.Summary.UV != 1 || r.Summary.IP != 1 ||
			!r.Coverage.Start.Equal(first) || !r.Coverage.End.Equal(f.day.AddDate(0, 0, 1)) || r.Coverage.State != "partial" || len(r.Warnings) == 0 ||
			r.Summary.ComparePV != 1 || r.Series[0].CompareCoverage == nil || r.Series[0].ComparePV != 1 || r.Series[1].CompareCoverage != nil || len(r.Unavailable) != 0 {
			t.Fatalf("summary=%+v series=%+v coverage=%+v warnings=%v unavailable=%v", r.Summary, r.Series, r.Coverage, r.Warnings, r.Unavailable)
		}
	})
	t.Run("larger grains keep real bucket bounds", func(t *testing.T) {
		for _, grain := range []string{"week", "month"} {
			g := base
			g.Granularity = grain
			r := read(t, g)
			want := 1
			if grain == "week" {
				want = 2
			}
			if len(r.Series) != want || !r.Series[0].Start.Equal(start) || !r.Series[want-1].End.Equal(f.day.AddDate(0, 0, 1)) || r.Granularity != grain || r.Summary.PV != 2 || r.Summary.UV != 1 || len(r.Warnings) == 0 {
				t.Fatal(r)
			}
		}
	})
	t.Run("matching durable day can share the Redis union", func(t *testing.T) {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,1,1,1,1,UTC_TIMESTAMP(3))", id, first.Format(dateLayout))
		t.Cleanup(func() {
			if _, err := f.db.Exec("DELETE FROM daily_metrics WHERE site_id=? AND bucket_date=?", id, first.Format(dateLayout)); err != nil {
				t.Error(err)
			}
		})
		r := read(t, base)
		if r.Summary.PV != 2 || r.Summary.UV != 1 || r.Summary.IP != 1 || len(r.Series) != 2 || r.Series[0].Coverage.Reason == "redis_hot_fallback" || r.Coverage.Reason != "hll_estimate" {
			t.Fatalf("matching snapshots: summary=%+v series=%+v", r.Summary, r.Series)
		}
	})
	t.Run("missing sketch does not discard the other day", func(t *testing.T) {
		key := fmt.Sprintf("%s:hll:%d:%s:v:site", prefix, id, first.Format(dateLayout))
		if err := client.Del(t.Context(), key).Err(); err != nil {
			t.Fatal(err)
		}
		r := read(t, base)
		if len(r.Series) != 1 || !r.Series[0].Start.Equal(f.day) || r.Summary.PV != 1 || len(r.Warnings) == 0 {
			t.Fatalf("summary=%+v points=%+v warnings=%v", r.Summary, r.Series, r.Warnings)
		}
	})
	t.Run("durable days and disjoint hot days", func(t *testing.T) {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,9,4,2,5,UTC_TIMESTAMP(3))", id, first.Format(dateLayout))
		r := read(t, base)
		if len(r.Series) != 2 || r.Summary.PV != 10 || r.Summary.Visits != 6 || r.Summary.UV != 5 || r.Summary.IP != 3 || r.Coverage.Reason != "daily_hll_upper_bound" || r.Series[0].PV != 9 || r.Series[1].PV != 1 || len(r.Warnings) == 0 {
			t.Fatalf("summary=%+v coverage=%+v points=%+v", r.Summary, r.Coverage, r.Series)
		}
	})
}

func TestTrendHourlyEvidenceAtLocalBoundary(t *testing.T) {
	f := newSiteMetricsFixture(t)
	_, _, hot := reportReadRedis(t)
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, loc.String())
	day := civilDate(f.day, loc)
	g := Filter{SiteID: id, Timezone: loc.String(), Start: day.Format(dateLayout), End: day.Format(dateLayout), Granularity: "hour"}
	read := func(t *testing.T, store *Store) Report {
		t.Helper()
		r, err := store.V2Report(t.Context(), ReportTrend, g)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(t, f.Store); len(r.Unavailable) != 0 || len(r.Series)+len(r.Rows) != 0 {
		t.Fatalf("legacy empty: %+v", r)
	}
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	for i, at := range []time.Time{day.Add(-time.Minute), day.Add(time.Minute), day.Add(time.Hour), day.AddDate(0, 0, 1)} {
		key := fmt.Sprint(i)
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: id, SiteTimezone: loc.String(), Time: at, EventID: key, PageViewID: key, SessionKey: key, VisitorKey: key, IPHash: key}); err != nil {
			t.Fatal(err)
		}
	}
	r := read(t, store)
	if r.Summary.PV != 2 || len(r.Series) != 1 || !r.Series[0].Start.Equal(day.UTC().Truncate(time.Hour).Add(time.Hour)) || r.Rows[0].PV != 1 || len(r.Warnings) == 0 || len(r.Unavailable) != 0 {
		t.Fatal(r)
	}
	// 旧调试明细里的边界事件不属于 Redis 热聚合，不能拿来补齐这半小时。
	f.hit(t, id, day.Add(2*time.Minute), "legacy", "v", "ip", "s", false)
	f.exec(t, "UPDATE daily_metrics SET pv=2,uv=2,ip=2,visits=2 WHERE site_id=? AND bucket_date=?", id, g.Start)
	r = read(t, store)
	if len(r.Series) != 1 || r.Series[0].Start.Before(day) || r.Series[0].Start.Equal(day) || r.Summary.PV != 2 || len(r.Warnings) == 0 {
		t.Fatal(r)
	}
}

func TestOverviewRedisHourlyFallback(t *testing.T) {
	f := newSiteMetricsFixture(t)
	_, _, hot := reportReadRedis(t)
	id := f.site(t, "UTC")
	now := f.day.Add(12 * time.Hour)
	eventAt := f.day.Add(time.Hour + time.Minute)
	f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
		VALUES(?,?,1,1,1,1,UTC_TIMESTAMP(3))`, id, f.day.Format(dateLayout))
	if err := hot.ApplyPageView(t.Context(), hotstats.Event{
		SiteID: id, SiteTimezone: "UTC", Time: eventAt,
		EventID: "overview-hour", PageViewID: "overview-hour", SessionKey: "overview-hour",
		VisitorKey: "overview-hour", IPHash: "overview-hour",
	}); err != nil {
		t.Fatal(err)
	}
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	r, err := store.V2Overview(t.Context(), Filter{
		SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout),
		Now: now, Dashboard: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Summary.PV != 1 || r.Unavailable["series"] != "" || len(r.Series) != 1 ||
		!r.Series[0].Start.Equal(eventAt.UTC().Truncate(time.Hour)) || r.Series[0].PV != 1 ||
		r.Series[0].Coverage == nil || r.Series[0].Coverage.Reason != "redis_hot_fallback" {
		t.Fatalf("overview=%+v coverage=%+v missing=%v warnings=%v", r.Summary, r.Coverage, r.Unavailable, r.Warnings)
	}
}
