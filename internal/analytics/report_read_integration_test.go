//go:build integration

package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/hotstats"
)

func reportReadRedis(t *testing.T) (*redis.Client, string, *hotstats.Store) {
	t.Helper()
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 12, MaxRetries: -1})
	prefix := fmt.Sprintf("gostat:test:read:%d", time.Now().UnixNano())
	t.Cleanup(func() {
		defer client.Close()
		ctx := context.Background()
		keys, err := client.Keys(ctx, prefix+":*").Result()
		if err != nil {
			t.Error(err)
		} else if len(keys) > 0 {
			if err := client.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
	})
	return client, prefix, hotstats.New(client, hotstats.Options{Prefix: prefix})
}

func TestHotOverviewCutoff(t *testing.T) {
	f := newSiteMetricsFixture(t)
	zone, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	site := f.site(t, zone.String())
	day := civilDate(f.day, zone)
	now := day.AddDate(0, 0, 1).Add(3*time.Hour + 10*time.Minute)
	cut := yesterdayAtNow(now)
	addDay := func(at time.Time, pv int, updated time.Time) {
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,updated_at) VALUES(?,?,?,?,?,?,?,?)",
			site, at.Format(dateLayout), pv, pv, pv, pv, pv, updated.UTC())
	}
	addDay(day, 9, day.Add(15*time.Hour))
	addDay(now, 2, now.Add(-time.Minute))
	first := day.UTC().Truncate(time.Hour).Add(time.Hour)
	for _, item := range []struct {
		at time.Time
		pv int
	}{{first.Add(-time.Hour), 2}, {first, 3}, {cut.UTC().Truncate(time.Hour), 4}} {
		f.exec(t, "INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at) VALUES(?,?,?,?,?,?,?)",
			site, item.at, item.pv, item.pv, item.pv, item.pv, item.at.Add(time.Hour))
	}
	store := f.Store.EnableHLLOnly()
	filter := Filter{SiteID: site, Timezone: zone.String(), Now: now, Start: day.Format(dateLayout), End: now.Format(dateLayout), Granularity: "day", Dashboard: true}
	r, err := store.V2Overview(t.Context(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if r.Overview.Yesterday.PV != 9 || r.Overview.Today.PV != 2 || r.Overview.Today.NewVisitors != 2 || r.Overview.Today.Coverage.End.After(now) {
		t.Errorf("daily cards yesterday=%+v today=%+v", r.Overview.Yesterday, r.Overview.Today)
	}
	got := r.Overview.YesterdayAtNow
	if got.PV != 3 || got.UV != 3 || got.IP != 3 || got.Visits != 3 || got.Coverage.State != "partial" || got.Coverage.End.After(cut) {
		t.Errorf("yesterday at %v = %+v coverage=%+v", cut, got, got.Coverage)
	}
	data, err := json.Marshal(r.Overview)
	var cards struct {
		YesterdayAtNow map[string]json.RawMessage `json:"yesterday_at_now"`
	}
	if err != nil || json.Unmarshal(data, &cards) != nil {
		t.Fatalf("encode cards: %v", err)
	}
	for _, field := range []string{"new_visitors", "old_visitors", "avg_duration", "bounce_rate"} {
		if string(cards.YesterdayAtNow[field]) != "null" {
			t.Errorf("hourly card field %s = %s, want null", field, cards.YesterdayAtNow[field])
		}
	}
	_, _, hot := reportReadRedis(t)
	event := hotstats.Event{SiteID: site, SiteTimezone: zone.String(), Time: first.Add(time.Minute), EventID: "before-flush", PageViewID: "pv", VisitorKey: "v", SessionKey: "s", IPHash: "ip"}
	if err := hot.ApplyPageView(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	store.WithHotReader(hot)
	r, err = store.V2Overview(t.Context(), filter)
	if err != nil || r.Overview.YesterdayAtNow.PV != 3 {
		t.Fatalf("durable card replaced by smaller Redis snapshot: %+v err=%v", r.Overview, err)
	}
	f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", site, first)
	r, err = store.V2Overview(t.Context(), filter)
	if err != nil || r.Overview.YesterdayAtNow.PV != 1 || r.Overview.YesterdayAtNow.Coverage.Reason != "redis_hot_fallback" {
		t.Fatalf("unflushed hour: %+v err=%v", r.Overview, err)
	}
	filter.Now = dateAt(now, zone).Add(5 * time.Minute)
	r, err = store.V2Overview(t.Context(), filter)
	if err != nil || r.Unavailable["overview.yesterday_at_now"] == "" || r.Unavailable["overview.today"] == "" || r.Unavailable["overview.forecast"] == "" {
		t.Fatalf("no covered hour: unavailable=%v err=%v", r.Unavailable, err)
	}
}

func TestOverviewYesterdayAtNowDoesNotExceedDailyIP(t *testing.T) {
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

	now := day.AddDate(0, 0, 1).Add(22 * time.Hour)
	r, err := f.Store.EnableHLLOnly().V2Overview(t.Context(), Filter{
		SiteID: site, Timezone: "UTC", Now: now, Start: day.Format(dateLayout), End: day.Format(dateLayout), Dashboard: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := r.Overview.YesterdayAtNow
	if got.PV != 220 || got.Visits != 198 || got.UV != 100 || got.IP != 40 || got.IP > r.Overview.Yesterday.IP || got.UV > r.Overview.Yesterday.UV {
		t.Fatalf("yesterday at now = %+v, yesterday = %+v", got, r.Overview.Yesterday)
	}
	if got.Coverage == nil || got.Coverage.Reason != "daily_hll_upper_bound" {
		t.Fatalf("yesterday at now coverage = %+v", got.Coverage)
	}
}

func TestHotOverviewBounceRate(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, hot := reportReadRedis(t)
	site := f.site(t, "UTC")
	start := f.day
	now := start.Add(12 * time.Hour)
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	ctx := t.Context()

	first := hotstats.Event{
		SiteID: site, SiteTimezone: "UTC", Time: start.Add(time.Hour),
		EventID: "card-view-1", PageViewID: "card-page-1", VisitorKey: "card-visitor",
		SessionKey: "card-session", IPHash: "card-ip", IPAddress: "192.0.2.1", VisitorCreated: start.Add(time.Hour),
	}
	second := first
	second.EventID, second.PageViewID, second.Time = "card-view-2", "card-page-2", first.Time.Add(time.Minute)
	one := first
	one.EventID, one.PageViewID, one.Time = "one-view", "one-page", first.Time.Add(2*time.Minute)
	one.VisitorKey, one.SessionKey, one.IPHash, one.IPAddress = "one-visitor", "one-session", "one-ip", "192.0.2.2"
	one.VisitorCreated = one.Time
	for _, event := range []hotstats.Event{first, second, one} {
		if err := hot.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	for _, leave := range []hotstats.Event{
		{EventID: "card-leave", SessionKey: "card-session", PageViewID: "card-page-2", Time: second.Time.Add(time.Second), DurationMS: 1500},
		{EventID: "one-leave", SessionKey: "one-session", PageViewID: "one-page", Time: one.Time.Add(time.Second), DurationMS: 4000},
	} {
		leave.SiteID, leave.SiteTimezone = site, "UTC"
		if err := hot.ApplyPageLeave(ctx, leave); err != nil {
			t.Fatal(err)
		}
	}
	f.exec(t, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at)
		VALUES(?,?,1,1,1,1,0,0,?)`, site, start.Format(dateLayout), start.Add(time.Hour))

	card, err := store.currentDayCard(ctx, site, start, now)
	if err != nil {
		t.Fatal(err)
	}
	if card.PV != 3 || card.Visits != 2 || card.Sessions != 2 || !card.BounceRateAvailable ||
		card.BounceRate != 0.5 || card.AvgDuration != 2.75 || card.NewVisitors != 2 || card.OldVisitors != 0 ||
		card.Coverage == nil || card.Coverage.Reason != "redis_realtime" {
		t.Fatalf("hot overview card = %+v coverage=%+v", card, card.Coverage)
	}
	wire, err := json.Marshal(OverviewBlock{Today: card})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatalf("card wire = %s, err=%v", wire, err)
	}
	today, ok := fields["today"].(map[string]any)
	if !ok || today["bounce_rate"] != 0.5 || today["avg_duration"] != 2.75 {
		t.Fatalf("card wire = %s, err=%v", wire, err)
	}

	flusher := hotstats.NewFlusher(client, f.db, prefix).SetTiming(0, time.Second)
	if _, err := flusher.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	keys, err := client.Keys(ctx, prefix+":*").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) > 0 {
		if err := client.Del(ctx, keys...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	card, err = store.cardSummary(ctx, site, start, start.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	if card.Visits != 2 || card.Sessions != 2 || !card.BounceRateAvailable || card.BounceRate != 0.5 || card.AvgDuration != 2.75 {
		t.Fatalf("durable card after hot key removal = %+v coverage=%+v", card, card.Coverage)
	}
}

type failedHLLReader struct {
	hotReader
	err error
}

func (r failedHLLReader) ReadHLLRange(context.Context, int64, time.Time, time.Time, string) (int64, int64, error) {
	return 0, 0, r.err
}

func TestReportHLLRangeCoverage(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	client, prefix, hot := reportReadRedis(t)
	key := domain.DimensionKey("统计")
	var scope string
	if err := f.db.QueryRow("SELECT CONCAT('dim:search_keyword:',SHA2(?,256))", key).Scan(&scope); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for i := range 2 {
		day := f.day.AddDate(0, 0, i).Format(dateLayout)
		f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,'search_keyword',UNHEX(SHA2(?,256)),?,'统计',2,2,2,2,UTC_TIMESTAMP(3))", site, day, key, key)
		for _, kind := range []string{"v", "i"} {
			f.exec(t, "INSERT INTO metric_hll_days(site_id,bucket_date,kind,scope,precision_bits,estimate,updated_at) VALUES(?,?,?,?,14,2,UTC_TIMESTAMP(3))", site, day, kind, scope)
			if err := client.PFAdd(ctx, fmt.Sprintf("%s:hll:%d:%s:%s:%s", prefix, site, day, kind, scope), "shared", fmt.Sprint(i)).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		if _, err := f.db.Exec("DELETE FROM metric_hll_days WHERE site_id=?", site); err != nil {
			t.Error(err)
		}
	})
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	filter := Filter{SiteID: site, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.AddDate(0, 0, 1).Format(dateLayout), Keyword: "统计", Granularity: "day"}
	check := func(t *testing.T, uv, ip int64) {
		t.Helper()
		r, err := store.V2Report(ctx, ReportTrend, filter)
		if err != nil || r.Summary.PV != 4 || r.Summary.UV != uv || r.Summary.IP != ip || r.Coverage.Accuracy != "estimated" || len(r.Series) != 2 {
			t.Fatalf("summary=%+v coverage=%+v err=%v, want UV/IP %d/%d", r.Summary, r.Coverage, err, uv, ip)
		}
	}
	t.Run("union of encoded dimension keys", func(t *testing.T) { check(t, 3, 3) })
	if err := client.Del(ctx, fmt.Sprintf("%s:hll:%d:%s:v:%s", prefix, site, filter.Start, scope)).Err(); err != nil {
		t.Fatal(err)
	}
	t.Run("one visitor sketch missing", func(t *testing.T) { check(t, 4, 3) })
	store.WithHotReader(failedHLLReader{hotReader: hot, err: errors.New("Redis unavailable")})
	t.Run("Redis error with durable estimates", func(t *testing.T) { check(t, 4, 4) })
}

func TestHotSourceRiseDimensionFilter(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	f.exec(t, "INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(?,?,'source_domain',UNHEX(SHA2('desktop',256)),'desktop','desktop',8,7,6,5,UTC_TIMESTAMP(3))", site, f.day.Format(dateLayout))
	r, err := f.Store.EnableHLLOnly().V2Report(t.Context(), ReportSourceRise, Filter{
		SiteID: site, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), Device: "desktop", TableView: true,
	})
	if err != nil || len(r.Rows) != 0 || r.Unavailable["rows"] != errDetailCoverage.Error() {
		t.Fatalf("cross-dimension rows=%v unavailable=%v err=%v", r.Rows, r.Unavailable, err)
	}
}

func TestHotRecentSearchFilteredPage(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	_, _, hot := reportReadRedis(t)
	for i, device := range []string{"desktop", "desktop", "mobile"} {
		key := fmt.Sprint(i)
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: site, SiteTimezone: "UTC", Time: f.day.Add(time.Duration(i) * time.Minute),
			EventID: key, PageViewID: key, VisitorKey: key, SessionKey: key, IPHash: key, Device: device, SourceType: "search", SearchKeyword: "query"}); err != nil {
			t.Fatal(err)
		}
	}
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	filter := Filter{SiteID: site, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), Device: "desktop", PageSize: 1}
	for page, want := range []string{"1", "0"} {
		filter.Page = page + 1
		r, err := store.V2Report(t.Context(), ReportRecentSearch, filter)
		if err != nil || len(r.Rows) != 1 || r.Rows[0].Key != want || r.Rows[0].Rank != page+1 || r.TotalRows == nil || *r.TotalRows != 2 {
			t.Fatalf("page %d: rows=%+v total=%v err=%v", page+1, r.Rows, r.TotalRows, err)
		}
	}
}

func TestHotRealtimeWindowAndFilters(t *testing.T) {
	client, prefix, hot := reportReadRedis(t)
	fixture := newSiteMetricsFixture(t)
	site := fixture.site(t, "UTC")
	ctx := t.Context()
	end := time.Now().UTC().Truncate(time.Minute)
	start := end.Add(-5 * time.Minute)
	put := func(session, visitor, device string, at time.Time) {
		t.Helper()
		id := session + at.Format(time.RFC3339Nano)
		err := hot.ApplyPageView(ctx, hotstats.Event{
			SiteID: site, SiteTimezone: "UTC", Time: at, EventID: id, PageViewID: id,
			SessionKey: session, VisitorKey: visitor, IPHash: "ip", IPAddress: "192.0.2.1", Device: device,
			Country: "中国", Region: "上海", SourceType: "external", SourceDomain: "from.test", Path: "/landing",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	put("mobile", "m", "mobile", start.Add(-time.Minute))
	put("mobile", "m", "mobile", start.Add(30*time.Second))
	put("desktop1", "d", "desktop", start)
	put("desktop2", "d", "desktop", start.Add(time.Minute))
	put("end", "e", "desktop", end)
	store := fixture.Store.WithHotReader(hot)
	filter := Filter{SiteID: site, Timezone: "UTC", Now: end.Add(30 * time.Second), Window: 5}
	t.Run("report and rows cover the same five completed minutes", func(t *testing.T) {
		r, err := store.V2Report(ctx, ReportRealtime, filter)
		if err != nil || !r.Coverage.Start.Equal(start) || !r.Coverage.End.Equal(end) || len(r.Series) != 5 || r.Summary.PV != 3 || r.Summary.UV != 2 || r.Summary.IP != 1 || r.Summary.Visits != 2 || len(r.Rows) != 3 || r.TotalRows == nil || *r.TotalRows != 3 {
			t.Fatalf("window=%+v summary=%+v points=%d rows=%d total=%v err=%v", r.Coverage, r.Summary, len(r.Series), len(r.Rows), r.TotalRows, err)
		}
	})
	t.Run("filter before pagination and per-minute deduplication", func(t *testing.T) {
		f := filter
		f.Device, f.Region, f.Source = "desktop", "中国 / 上海", "from.test"
		f.PageSize = 1
		r, err := store.V2Report(ctx, ReportRealtime, f)
		if err != nil || r.Summary.PV != 2 || r.Summary.UV != 1 || r.Summary.IP != 1 || r.Summary.Visits != 2 || len(r.Series) != 5 || r.Series[0].PV != 1 || r.Series[1].PV != 1 || r.Series[1].UV != 1 || r.Series[4].PV != 0 || len(r.Rows) != 1 || r.Rows[0].Key != "desktop2" || *r.TotalRows != 2 {
			t.Fatalf("summary=%+v points=%+v rows=%+v total=%v err=%v", r.Summary, r.Series, r.Rows, r.TotalRows, err)
		}
	})
	t.Run("session spans window", func(t *testing.T) {
		f := filter
		f.Device = "mobile"
		r, err := store.V2Report(ctx, ReportRealtime, f)
		if err != nil || r.Unavailable["summary"] != errDetailCoverage.Error() || r.Unavailable["series"] != errDetailCoverage.Error() || r.Coverage.Reason != errDetailCoverage.Error() || r.Coverage.State != "partial" || len(r.Series) != 0 || len(r.Rows) != 1 || r.Rows[0].PageViews != 2 {
			t.Fatalf("unavailable=%v summary=%+v series=%+v rows=%+v err=%v", r.Unavailable, r.Summary, r.Series, r.Rows, err)
		}
		put("desktop1", "d", "desktop", start.Add(2*time.Minute))
		f.Device = "desktop"
		r, err = store.V2Report(ctx, ReportRealtime, f)
		if err != nil || r.Unavailable["summary"] != "" || r.Unavailable["series"] != errDetailCoverage.Error() || r.Summary.PV != 3 || len(r.Series) != 0 {
			t.Fatalf("cross-minute summary=%+v series=%+v unavailable=%v err=%v", r.Summary, r.Series, r.Unavailable, err)
		}
	})
	t.Run("invalid filter", func(t *testing.T) {
		f := filter
		f.Visitor, f.VisitorType = "old", "new"
		if _, err := store.V2Report(ctx, ReportRealtime, f); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("conflicting visitor filters: %v", err)
		}
	})
	t.Run("missing minute sketch with nonzero PV", func(t *testing.T) {
		if err := client.Del(ctx, fmt.Sprintf("%s:rt-hll:%d:%s:v", prefix, site, start.Format("200601021504"))).Err(); err != nil {
			t.Fatal(err)
		}
		r, err := store.V2Report(ctx, ReportRealtime, filter)
		if err != nil || r.Coverage.State != "partial" || r.Coverage.Reason != errDetailCoverage.Error() || r.Unavailable["summary"] != errDetailCoverage.Error() || r.Unavailable["series"] != errDetailCoverage.Error() || len(r.Rows) != 3 {
			t.Fatalf("missing HLL: unavailable=%v coverage=%+v rows=%d err=%v", r.Unavailable, r.Coverage, len(r.Rows), err)
		}
	})
}
