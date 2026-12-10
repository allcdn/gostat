//go:build integration

package analytics

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gostat/internal/domain"
	"gostat/internal/hotstats"
	"gostat/internal/ingest"
	"gostat/internal/worker"
)

func TestVisitorUnknownClassificationKeepsTraffic(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	_, _, hot := reportReadRedis(t)
	s := f.Store.EnableHLLOnly().WithHotReader(hot)
	d := f.day
	for _, day := range []time.Time{d, d.AddDate(0, 0, 29)} {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at) VALUES(?,?,40000,12000,9000,20000,12000,0,UTC_TIMESTAMP(3))", id, day.Format(dateLayout))
		f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,'visitor_type',UNHEX(SHA2('old',256)),'old','old',40000,12000,9000,20000,UTC_TIMESTAMP(3))", id, day.Format(dateLayout))
	}
	for _, n := range []int{1, 2} {
		r, err := s.V2Report(t.Context(), ReportVisitor, Filter{SiteID: id, Timezone: "UTC", Start: d.Format(dateLayout), End: d.AddDate(0, 0, (n-1)*29).Format(dateLayout)})
		if err != nil {
			t.Fatal(err)
		}
		v := r.Summary
		k := int64(n)
		if v.PV != 40000*k || v.UV != 12000*k || v.IP != 9000*k || v.Visits != 20000*k || r.Unavailable["summary"] != "" || r.Unavailable["rows"] != errDetailCoverage.Error() || r.Unavailable["summary.old_visitors"] == "" || len(r.Rows) != 0 {
			t.Fatalf("days=%d: totals=%+v coverage=%+v missing=%v", n, v, r.Coverage, r.Unavailable)
		}
	}
}

func TestVisitorSingleActiveDayInLongRange(t *testing.T) {
	f := newSiteMetricsFixture(t)
	s := f.Store.EnableHLLOnly()
	start := f.day
	end := start.AddDate(0, 0, 29)
	for _, tc := range []struct {
		name          string
		offset        int
		fresh, old    int64
		needsEstimate bool
	}{
		{"mixed at start", 0, 1, 3, false},
		{"old at start", 0, 0, 4, false},
		{"new later", 7, 4, 0, false},
		{"old later", 7, 0, 4, true},
		{"mixed later", 7, 1, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := f.site(t, "UTC")
			day := start.AddDate(0, 0, tc.offset).Format(dateLayout)
			f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,4,4,4,4,UTC_TIMESTAMP(3))", id, day)
			for i, n := range []int64{tc.fresh, tc.old} {
				if n == 0 {
					continue
				}
				g := []string{"new", "old"}[i]
				f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))", id, day, hotstats.VisitorCohortDimension, g, g, g, n, n, n, n)
			}
			filter := Filter{SiteID: id, Timezone: "UTC", Start: start.Format(dateLayout), End: end.Format(dateLayout), Granularity: "day"}
			r, err := s.V2Report(t.Context(), ReportVisitor, filter)
			if err != nil {
				t.Fatal(err)
			}
			estimated := r.Coverage.Reason == "daily_cohort_estimate"
			if r.Summary.PV != 4 || r.Summary.UV != 4 || len(r.Rows) != 2 || r.Unavailable["rows"] != "" ||
				r.Summary.NewVisitors != tc.fresh || r.Summary.OldVisitors != tc.old || estimated != tc.needsEstimate ||
				len(r.Series) != 1 || r.Series[0].NewVisitors != tc.fresh || r.Series[0].OldVisitors != tc.old ||
				(tc.needsEstimate && len(r.Warnings) == 0) {
				t.Fatalf("cohorts: %+v coverage=%+v rows=%+v series=%+v missing=%v warnings=%v",
					r.Summary, r.Coverage, r.Rows, r.Series, r.Unavailable, r.Warnings)
			}
			if tc.offset == 0 {
				filter.Visitor = "old"
				r, err = s.V2Report(t.Context(), ReportVisitor, filter)
				if err != nil || r.Summary.PV != tc.old || r.Summary.Visits != tc.old || len(r.Unavailable) != 0 {
					t.Fatalf("start day old filter: %+v %v %v", r.Summary, r.Unavailable, err)
				}
			}
		})
	}
}

func TestVisitorCohortFirstSeenAcrossDays(t *testing.T) {
	f := newSiteMetricsFixture(t)
	c, prefix, _ := reportReadRedis(t)
	hot := hotstats.New(c, hotstats.Options{Prefix: prefix, DetailTTL: 7 * 24 * time.Hour})
	ctx := t.Context()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, loc.String())
	s := f.Store.EnableHLLOnly().WithHotReader(hot)
	day := dateAt(time.Now(), loc).AddDate(0, 0, -2)
	put := func(v string, at, created time.Time) {
		t.Helper()
		key := fmt.Sprintf("%s-%d", v, at.Unix())
		e := hotstats.Event{SiteID: id, SiteTimezone: loc.String(), Time: at, VisitorCreated: created, VisitorKey: v, SessionKey: key, PageViewID: key, EventID: key, IPHash: v, IPAddress: "192.0.2.1"}
		if err := hot.ApplyPageView(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	filter := Filter{SiteID: id, Timezone: loc.String(), Granularity: "day"}
	read := func(kind string, start, end time.Time) Report {
		t.Helper()
		filter.Start, filter.End = start.Format(time.DateOnly), end.Format(time.DateOnly)
		r, err := s.V2Report(ctx, kind, filter)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	check := func(start, end time.Time, fresh, old int64) {
		t.Helper()
		r := read(ReportVisitor, start, end)
		if r.Unavailable["rows"] != "" || len(r.Rows) != 2 || r.Rows[0].UV != fresh || r.Rows[1].UV != old || r.Summary.NewVisitors != fresh || r.Summary.OldVisitors != old {
			t.Fatalf("%s/%s: want %d new, %d old; summary=%+v rows=%+v missing=%v", filter.Start, filter.End, fresh, old, r.Summary, r.Rows, r.Unavailable)
		}
	}
	end := day.AddDate(0, 0, 1)
	first := day.Add(time.Minute)
	put("return", first, first)
	put("once", first, first)
	check(day, day, 2, 0)
	// 跨越本地午夜但相距不到五分钟，不能因为容忍客户端时差而改成次日首访。
	put("before", end.Add(time.Minute), end.Add(-time.Minute))
	for _, key := range []string{"visitor-first", "visitor-confirmed"} {
		if err := c.PExpireAt(ctx, fmt.Sprintf("%s:%s:%d:return", prefix, key, id), time.Unix(1, 0)).Err(); err != nil {
			t.Fatal(err)
		}
	}
	put("return", end.Add(2*time.Minute), first)
	put("new", end.Add(3*time.Minute), end.Add(3*time.Minute))
	put("older", end.Add(4*time.Minute), day.AddDate(0, 0, -3))
	check(end, end, 1, 3)
	check(day, end, 4, 1)
	fl := hotstats.NewFlusher(c, f.db, prefix).SetTiming(0, 0)
	if _, err := fl.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	check(day, end, 4, 1)
	r := read(ReportOverview, day, end)
	if r.Overview.OldVisitors != 1 || r.Overview.NewVisitors != 4 || r.Unavailable["overview.old_visitors"] != "" {
		t.Fatalf("overview %+v, %v", r.Overview, r.Unavailable)
	}
	keys, err := c.Keys(ctx, prefix+":*").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) > 0 {
		if err := c.Del(ctx, keys...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	check(end, end, 1, 3)
	r = read(ReportVisitor, day, end)
	// Redis 成员事实删除后，每日新访客互不重叠，周期老访客由周期 UV 减去新增人数估算。
	if r.Unavailable["rows"] != "" || len(r.Rows) != 2 || r.Rows[0].UV != 3 || r.Rows[1].UV != 3 ||
		r.Summary.NewVisitors != 3 || r.Summary.OldVisitors != 3 || r.Coverage.Reason != "daily_cohort_estimate" ||
		len(r.Warnings) == 0 || len(r.Series) != 2 || r.Series[1].NewVisitors != 1 || r.Series[1].OldVisitors != 3 ||
		r.Summary.PV != 6 || r.Summary.UV != 6 || r.Summary.Visits != 6 || r.Summary.IP != 6 {
		t.Fatalf("expired multi-day identities: summary=%+v coverage=%+v rows=%+v missing=%v warnings=%v series=%+v",
			r.Summary, r.Coverage, r.Rows, r.Unavailable, r.Warnings, r.Series)
	}
	for _, tc := range []struct {
		kind string
		n    int64
	}{{"old", 3}, {"new", 1}} {
		filter.VisitorType = tc.kind
		r = read(ReportVisitor, end, end)
		v := r.Summary
		if len(r.Unavailable) != 0 || len(r.Rows) != 1 || r.Rows[0].Key != tc.kind || v.PV != tc.n || v.UV != tc.n || v.IP != tc.n || v.Visits != tc.n || r.Rows[0].Share != 1 {
			t.Fatalf("%s daily SQL group: summary=%+v unavailable=%v", tc.kind, v, r.Unavailable)
		}
	}
}

func TestVisitorFirstFromBrowserStream(t *testing.T) {
	f := newSiteMetricsFixture(t)
	c, prefix, hot := reportReadRedis(t)
	id := f.site(t, "UTC")
	ctx := t.Context()
	site := domain.Site{ID: id, Timezone: "UTC", AnalyticsEpoch: 1}
	if err := c.Set(ctx, fmt.Sprintf("%s:site-epoch:%d", prefix, id), "1", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	consumer := worker.Consumer{Hot: hot}
	day := time.Now().UTC().Format(time.DateOnly)
	read := func() Report {
		t.Helper()
		r, err := store.V2Report(ctx, ReportVisitor, Filter{SiteID: id, Timezone: "UTC", Start: day, End: day})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	put := func(key, visitor string, created time.Time) {
		t.Helper()
		var ev domain.Event
		raw := fmt.Sprintf(`{"event_name":"page_view","url":"https://visitor.test/","event_id":"%s","page_view_id":"%s","session_id":"%s","visitor_id":"%s","visitor_created_at":"%s"}`, key, key, key, visitor, created.UTC().Format(time.RFC3339Nano))
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatal(err)
		}
		ev.IP = "192.0.2.1"
		ev, err := (ingest.Processor{HMACSecret: []byte("visitor-fixture")}).Normalize(ev, site)
		if err != nil {
			t.Fatal(err)
		}
		stream := prefix + ":cohort-stream"
		seq, err := c.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: ev.IngestMessage()}).Result()
		if err != nil {
			t.Fatal(err)
		}
		msg, err := c.XRangeN(ctx, stream, seq, seq, 1).Result()
		if err != nil || len(msg) != 1 {
			t.Fatalf("stream read: %v", err)
		}
		if err := consumer.Handle(ctx, msg[0]); err != nil {
			t.Fatal(err)
		}
		if err := consumer.Handle(ctx, msg[0]); err != nil {
			t.Fatal(err)
		}
	}
	prior := time.Now().UTC().AddDate(0, 0, -3)
	put("return-1", "return", prior)
	put("return-2", "return", time.Now())
	if v := c.Get(ctx, fmt.Sprintf("%s:visitor-first:%d:return", prefix, id)).Val(); v != prior.Format(time.RFC3339Nano) {
		t.Fatalf("earlier first time was replaced: %s", v)
	}
	if r := read(); r.Summary.PV != 2 || r.Summary.NewVisitors != 0 || r.Summary.OldVisitors != 1 || r.Unavailable["rows"] != "" {
		t.Fatalf("browser fallback: %+v, %v", r.Summary, r.Unavailable)
	}
	put("unknown-1", "unknown", time.Now().AddDate(1, 0, 0))
	if r := read(); r.Summary.PV != 3 || r.Summary.UV != 2 || r.Unavailable["rows"] == "" {
		t.Fatalf("invalid browser time: %+v, %v", r.Summary, r.Unavailable)
	}
}

func TestVisitorHistoricalActiveMembersOnly(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	start := f.day
	end := start.AddDate(0, 0, 1)
	site := f.Store.EnableHLLOnly()
	for _, day := range []time.Time{start, end} {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,4,2,1,3,UTC_TIMESTAMP(3))", id, day.Format(dateLayout))
	}
	for key, when := range map[string]time.Time{"repeat": start, "prior": start.AddDate(0, 0, -1), "once": start, "inactive": start.AddDate(0, 0, -3)} {
		f.exec(t, "INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket) VALUES(?,?,?,?)", id, key, when, when.Format(dateLayout))
	}
	for _, m := range []struct {
		k string
		d time.Time
	}{{"once", start}, {"repeat", start}, {"repeat", end}, {"prior", end}} {
		f.exec(t, "INSERT INTO metric_identity_days(site_id,bucket_date,kind,identity_key) VALUES(?,?,'v',?)", id, m.d.Format(dateLayout), m.k)
	}
	read := func(from time.Time) Report {
		t.Helper()
		r, err := site.V2Report(t.Context(), ReportVisitor, Filter{SiteID: id, Timezone: "UTC", Start: from.Format(dateLayout), End: end.Format(dateLayout)})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(start); r.Summary.NewVisitors != 2 || r.Summary.OldVisitors != 1 || len(r.Unavailable) != 0 {
		t.Fatalf("historical union: %+v, %v", r.Summary, r.Unavailable)
	}
	if r := read(end); r.Summary.NewVisitors != 0 || r.Summary.OldVisitors != 2 || len(r.Unavailable) != 0 {
		t.Fatalf("historical returns: %+v, %v", r.Summary, r.Unavailable)
	}
	f.exec(t, "DELETE FROM visitor_first_seen WHERE site_id=? AND visitor_key='repeat'", id)
	if r := read(start); r.Unavailable["rows"] == "" || r.Summary.PV != 8 {
		t.Fatalf("historical gap: %+v, %v", r.Summary, r.Unavailable)
	}
}

func TestVisitorMultiDayEstimatedCohorts(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	s := f.Store.EnableHLLOnly()
	start := f.day
	end := start.AddDate(0, 0, 1)
	for _, day := range []struct {
		at                          time.Time
		pv, uv, ip, visits          int64
		newPV, newUV, newIP, newVis int64
		oldPV, oldUV, oldIP, oldVis int64
	}{
		{start, 4, 3, 2, 4, 3, 2, 1, 3, 1, 1, 1, 1},
		{end, 6, 4, 2, 6, 2, 1, 1, 2, 4, 3, 1, 4},
	} {
		day := day
		f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,?,?,?,UTC_TIMESTAMP(3))`, id, day.at.Format(dateLayout), day.pv, day.uv, day.ip, day.visits)
		for _, group := range []struct {
			key                string
			pv, uv, ip, visits int64
		}{
			{"new", day.newPV, day.newUV, day.newIP, day.newVis},
			{"old", day.oldPV, day.oldUV, day.oldIP, day.oldVis},
		} {
			f.exec(t, `INSERT INTO dimension_daily
				(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
				VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
				id, day.at.Format(dateLayout), hotstats.VisitorCohortDimension, group.key, group.key, group.key,
				group.pv, group.uv, group.ip, group.visits)
		}
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: start.Format(dateLayout), End: end.Format(dateLayout)}
	r, err := s.V2Report(t.Context(), ReportVisitor, filter)
	if err != nil {
		t.Fatal(err)
	}
	if r.Summary.NewVisitors != 3 || r.Summary.OldVisitors != 4 || r.Summary.UV != 7 ||
		len(r.Rows) != 2 || r.Rows[0].UV != 3 || r.Rows[1].UV != 4 ||
		r.Coverage.Reason != "daily_cohort_estimate" || len(r.Warnings) == 0 || len(r.Unavailable) != 0 ||
		len(r.Series) != 2 || r.Series[0].NewVisitors != 2 || r.Series[0].OldVisitors != 1 ||
		r.Series[1].NewVisitors != 1 || r.Series[1].OldVisitors != 3 {
		t.Fatalf("visitor estimate: summary=%+v rows=%+v coverage=%+v warnings=%v missing=%v",
			r.Summary, r.Rows, r.Coverage, r.Warnings, r.Unavailable)
	}
	overview, err := s.V2Report(t.Context(), ReportOverview, filter)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Overview.NewVisitors != 3 || overview.Overview.OldVisitors != 4 ||
		overview.Summary.NewVisitors != 3 || overview.Summary.OldVisitors != 4 ||
		overview.Unavailable["overview.new_visitors"] != "" || len(overview.Warnings) == 0 {
		t.Fatalf("overview estimate: summary=%+v overview=%+v missing=%v warnings=%v",
			overview.Summary, overview.Overview, overview.Unavailable, overview.Warnings)
	}
}

func TestVisitorReportsOnlyVerifiedDays(t *testing.T) {
	f := newSiteMetricsFixture(t)
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, zone.String())
	s := f.Store.EnableHLLOnly()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, zone)
	want := []VisitorDayCounts{
		{Start: day.UTC(), End: day.AddDate(0, 0, 1).UTC(), State: "complete", NewVisitors: 0, OldVisitors: 2},
		{Start: day.AddDate(0, 0, 2).UTC(), End: day.AddDate(0, 0, 3).UTC(), State: "complete", NewVisitors: 2, OldVisitors: 0},
	}
	for offset := range 3 {
		date := day.AddDate(0, 0, offset).Format(dateLayout)
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,3,2,1,2,UTC_TIMESTAMP(3))", id, date)
		if offset == 1 {
			continue
		}
		k := "old"
		if offset == 2 {
			k = "new"
		}
		f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,3,2,1,2,UTC_TIMESTAMP(3))", id, date, hotstats.VisitorCohortDimension, k, k, k)
	}
	filter := Filter{SiteID: id, Timezone: zone.String(), Start: day.AddDate(0, 0, -1).Format(dateLayout), End: day.AddDate(0, 0, 2).Format(dateLayout)}
	read := func() Report {
		t.Helper()
		r, err := s.V2Report(t.Context(), ReportVisitor, filter)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, table := range []bool{false, true} {
		filter.TableView = table
		r := read()
		if !slices.Equal(r.VisitorDays, want) || len(r.Rows) != 0 || r.Unavailable["rows"] != errDetailCoverage.Error() || r.Summary.PV != 9 || r.Summary.UV != 6 || r.Summary.IP != 3 || r.Summary.Visits != 6 {
			t.Fatalf("table=%v: daily=%+v summary=%+v missing=%v", table, r.VisitorDays, r.Summary, r.Unavailable)
		}
		raw, err := json.Marshal(r)
		var wire struct {
			Days []map[string]any `json:"visitor_days"`
		}
		if err != nil || json.Unmarshal(raw, &wire) != nil || len(wire.Days) != 2 || wire.Days[0]["new_visitors"] != float64(0) || wire.Days[1]["old_visitors"] != float64(0) || wire.Days[0]["start"] == nil || wire.Days[0]["end"] == nil || wire.Days[0]["state"] != "complete" || wire.Days[0]["unclassified_visitors"] != float64(0) {
			t.Fatalf("日报字段缺失: %+v", wire)
		}
	}
	filter.Visitor = "old"
	if r := read(); len(r.VisitorDays) != 0 || r.Unavailable["rows"] == "" {
		t.Fatal("筛选报表不应返回全站逐日分组")
	}
	filter.Visitor = ""
	filter.Start, filter.End = day.Format(dateLayout), day.Format(dateLayout)
	r := read()
	raw, _ := json.Marshal(r)
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if _, present := wire["visitor_days"]; present || len(r.Rows) != 2 {
		t.Fatal("周期分组可用时不应返回逐日后备字段")
	}
}

func TestVisitorPartialDayEvidence(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	s := f.Store.EnableHLLOnly()
	day := f.day
	f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
		VALUES(?,?,10,8,5,9,UTC_TIMESTAMP(3))`, id, day.Format(dateLayout))
	for _, group := range []struct {
		key                string
		pv, uv, ip, visits int64
	}{
		{"new", 3, 2, 1, 3},
		{"old", 4, 3, 2, 4},
	} {
		f.exec(t, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			id, day.Format(dateLayout), hotstats.VisitorCohortDimension, group.key, group.key, group.key,
			group.pv, group.uv, group.ip, group.visits)
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: day.Format(dateLayout), End: day.Format(dateLayout)}
	r, err := s.V2Report(t.Context(), ReportVisitor, filter)
	if err != nil {
		t.Fatal(err)
	}
	want := []VisitorDayCounts{{
		Start: day.UTC(), End: day.AddDate(0, 0, 1).UTC(), State: "partial",
		NewVisitors: 2, OldVisitors: 3, UnclassifiedVisitors: 3,
	}}
	if !slices.Equal(r.VisitorDays, want) || r.Unavailable["rows"] != errDetailCoverage.Error() ||
		r.Summary.PV != 10 || r.Summary.UV != 8 || r.Summary.IP != 5 || r.Summary.Visits != 9 {
		t.Fatalf("partial days=%+v summary=%+v missing=%v", r.VisitorDays, r.Summary, r.Unavailable)
	}
	overview, err := s.V2Report(t.Context(), ReportOverview, filter)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(overview.VisitorDays, want) || overview.Unavailable["overview.new_visitors"] != errDetailCoverage.Error() {
		t.Fatalf("overview partial days=%+v missing=%v", overview.VisitorDays, overview.Unavailable)
	}
	legacyStore := NewWithBaseURL(f.db, "")
	legacyOverview, err := legacyStore.V2Report(t.Context(), ReportOverview, filter)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(legacyOverview.VisitorDays, want) || legacyOverview.Unavailable["overview.new_visitors"] != errDetailCoverage.Error() {
		t.Fatalf("non-HLL overview partial days=%+v missing=%v", legacyOverview.VisitorDays, legacyOverview.Unavailable)
	}
}

func TestOverviewPartialEvidenceFallsBackFromIncompleteHotDay(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, _ := reportReadRedis(t)
	hot := hotstats.New(client, hotstats.Options{Prefix: prefix, DetailTTL: 24 * time.Hour})
	id := f.site(t, "UTC")
	day := dateAt(time.Now().UTC(), time.UTC)
	f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
		VALUES(?,?,10,8,5,9,UTC_TIMESTAMP(3))`, id, day.Format(dateLayout))
	for _, group := range []struct {
		key                string
		pv, uv, ip, visits int64
	}{
		{"new", 3, 2, 1, 3},
		{"old", 4, 3, 2, 4},
	} {
		f.exec(t, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			id, day.Format(dateLayout), hotstats.VisitorCohortDimension, group.key, group.key, group.key,
			group.pv, group.uv, group.ip, group.visits)
	}
	for i := range 11 {
		key := fmt.Sprintf("unclassified-%d", i)
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{
			SiteID: id, SiteTimezone: "UTC", Time: day.Add(time.Duration(i) * time.Minute),
			EventID: key, PageViewID: key, SessionKey: key, VisitorKey: key, IPHash: key,
		}); err != nil {
			t.Fatal(err)
		}
	}
	s := NewWithBaseURL(f.db, "").EnableHLLOnly().WithHotReader(hot)
	overview, err := s.V2Report(t.Context(), ReportOverview, Filter{
		SiteID: id, Timezone: "UTC", Start: day.Format(dateLayout), End: day.Format(dateLayout),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []VisitorDayCounts{{
		Start: day.UTC(), End: day.AddDate(0, 0, 1).UTC(), State: "partial",
		NewVisitors: 2, OldVisitors: 3, UnclassifiedVisitors: 3,
	}}
	if !slices.Equal(overview.VisitorDays, want) || overview.Unavailable["overview.new_visitors"] != errDetailCoverage.Error() {
		t.Fatalf("hot fallback partial days=%+v missing=%v", overview.VisitorDays, overview.Unavailable)
	}
}
