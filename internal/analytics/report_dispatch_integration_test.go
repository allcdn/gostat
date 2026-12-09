//go:build integration

package analytics

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestTrendRedisFallbackDispatch(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, hot := reportReadRedis(t)
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	site := f.site(t, "UTC")
	day := f.day.Format(dateLayout)
	base := Filter{SiteID: site, Timezone: "UTC", Start: day, End: day, Now: f.day.Add(12 * time.Hour), Granularity: "day"}
	if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: site, SiteTimezone: "UTC", Time: f.day.Add(time.Hour),
		EventID: "hot", PageViewID: "pv", VisitorKey: "v", SessionKey: "s", IPHash: "ip", Device: "desktop"}); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, filter Filter) Report {
		t.Helper()
		r, err := store.V2Report(t.Context(), ReportTrend, filter)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	checkUnavailable := func(t *testing.T, r Report, reason string) {
		t.Helper()
		if r.Unavailable["summary"] != reason || r.Unavailable["rows"] != reason || r.Unavailable["series"] != reason ||
			r.Coverage.Accuracy != "unavailable" || len(r.Rows)+len(r.Series) != 0 {
			t.Fatalf("coverage=%+v unavailable=%v rows=%d series=%d", r.Coverage, r.Unavailable, len(r.Rows), len(r.Series))
		}
	}
	t.Run("missing filtered facts never use site totals", func(t *testing.T) {
		filter := base
		filter.Device = "mobile"
		checkUnavailable(t, run(t, filter), errDetailCoverage.Error())
		filter.Source = "search"
		checkUnavailable(t, run(t, filter), errDetailCoverage.Error())
		filter.Start = f.day.AddDate(0, 0, -1).Format(dateLayout)
		checkUnavailable(t, run(t, filter), errJointDimension.Error())
	})
	f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
		VALUES(?,?,4,3,2,3,UTC_TIMESTAMP(3))`, site, f.day.AddDate(0, 0, -1).Format(dateLayout))
	t.Run("unflushed current day preserves durable comparison", func(t *testing.T) {
		filter := base
		filter.Compare = "previous"
		r := run(t, filter)
		if r.Summary.PV != 1 || r.Coverage.Reason != "redis_hot_fallback" || r.Summary.CompareCoverage == nil ||
			r.Summary.ComparePV != 4 || r.Summary.CompareUV != 3 || r.Summary.CompareIP != 2 || r.Summary.CompareVisits != 3 ||
			len(r.Series) != 1 || r.Series[0].ComparePV != 4 || r.Series[0].CompareCoverage == nil || len(r.Rows) != 1 || r.Rows[0].ChangePct != -75 || len(r.Unavailable) != 0 {
			t.Fatalf("summary=%+v series=%+v rows=%+v unavailable=%v", r.Summary, r.Series, r.Rows, r.Unavailable)
		}
		filter.Compare = "last_week"
		r = run(t, filter)
		if r.Summary.PV != 1 || r.Unavailable["summary.compare"] != errDetailCoverage.Error() || r.Unavailable["series.compare"] != errDetailCoverage.Error() {
			t.Fatalf("absent baseline: summary=%+v unavailable=%v", r.Summary, r.Unavailable)
		}
	})
	t.Run("incomplete Redis sketch is not a zero", func(t *testing.T) {
		key := fmt.Sprintf("%s:hll:%d:%s:v:site", prefix, site, day)
		if n, err := client.Del(t.Context(), key).Result(); err != nil || n != 1 {
			t.Fatalf("delete visitor sketch: n=%d err=%v", n, err)
		}
		t.Cleanup(func() {
			if err := client.PFAdd(context.Background(), key, "v").Err(); err != nil {
				t.Error(err)
			}
		})
		checkUnavailable(t, run(t, base), errDetailCoverage.Error())
	})
	t.Run("unflushed hours need day coverage", func(t *testing.T) {
		filter := base
		filter.Granularity = "hour"
		r := run(t, filter)
		if r.Summary.PV != 1 || len(r.Series) != 1 || r.Series[0].PV != 1 || len(r.Unavailable) != 0 {
			t.Fatalf("complete hot hours: summary=%+v series=%+v unavailable=%v", r.Summary, r.Series, r.Unavailable)
		}
		key := fmt.Sprintf("%s:agg:hour:%d:%s", prefix, site, f.day.Add(time.Hour).Format("2006010215"))
		if err := client.Rename(t.Context(), key, key+":held").Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.Rename(context.Background(), key+":held", key).Err(); err != nil {
				t.Error(err)
			}
		})
		r = run(t, filter)
		if r.Summary.PV != 1 || r.Unavailable["summary"] != "" || len(r.Series)+len(r.Rows) != 0 ||
			r.Unavailable["series"] != errDetailCoverage.Error() || r.Unavailable["rows"] != errDetailCoverage.Error() {
			t.Fatalf("missing hot hour: summary=%+v series=%+v unavailable=%v", r.Summary, r.Series, r.Unavailable)
		}
	})
	f.hit(t, site, f.day, "legacy", "v", "ip", "s", false)
	t.Run("verified empty intersection", func(t *testing.T) {
		filter := base
		filter.Device, filter.Source = "mobile", "search"
		r := run(t, filter)
		if len(r.Unavailable) != 0 || r.Coverage.Accuracy != "exact" || r.Summary.PV != 0 || len(r.Series) != 1 || r.Series[0].PV != 0 || len(r.Rows) != 1 || r.Rows[0].PV != 0 {
			t.Fatalf("summary=%+v series=%+v unavailable=%v", r.Summary, r.Series, r.Unavailable)
		}
	})
	t.Run("missing hours do not replace historical day", func(t *testing.T) {
		f.exec(t, "UPDATE daily_metrics SET pv=8 WHERE site_id=? AND bucket_date=?", site, day)
		filter := base
		filter.Granularity, filter.Compare = "hour", "previous"
		r := run(t, filter)
		if r.Summary.PV != 8 || r.Summary.ComparePV != 4 || r.Unavailable["summary"] != "" || r.Coverage.Reason == "redis_hot_fallback" ||
			r.Unavailable["series"] != "" || r.Unavailable["rows"] != "" || r.Unavailable["series.compare"] != errDetailCoverage.Error() ||
			len(r.Rows) != 1 || len(r.Series) != 1 || !r.Series[0].Start.Equal(f.day) || r.Rows[0].PV != 1 || len(r.Warnings) == 0 {
			t.Fatalf("summary=%+v rows=%+v unavailable=%v", r.Summary, r.Rows, r.Unavailable)
		}
	})
	t.Run("durable zero is not an unflushed day", func(t *testing.T) {
		f.exec(t, "UPDATE daily_metrics SET pv=0, uv=0, ip=0, visits=0 WHERE site_id=? AND bucket_date=?", site, day)
		r := run(t, base)
		if r.Summary.PV != 0 || len(r.Series) != 1 || r.Series[0].PV != 0 || len(r.Unavailable) != 0 || r.Coverage.Reason == "redis_hot_fallback" {
			t.Fatalf("summary=%+v series=%+v unavailable=%v", r.Summary, r.Series, r.Unavailable)
		}
	})
}

func TestRecentSearchRedisDispatch(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	client, prefix, hot := reportReadRedis(t)
	ctx := t.Context()
	filter := Filter{SiteID: site, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), Now: f.day.Add(12 * time.Hour)}
	f.exec(t, `INSERT INTO sessions(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,entry_source_type,
		entry_search_keyword,device,ip_hash,ip_version,source_type) VALUES(?,'legacy','legacy',?,?,'/old','search','old result','mobile','ip',4,'search')`,
		site, f.day.UTC(), f.day.UTC())
	f.exec(t, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at)
		VALUES(?,?,7,1,1,1,UTC_TIMESTAMP(3))`, site, filter.Start)
	legacy, err := f.Store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(legacy.Rows) != 1 || legacy.Rows[0].Keyword != "old result" {
		t.Fatalf("legacy control: rows=%+v err=%v", legacy.Rows, err)
	}
	store := f.Store.EnableHLLOnly()
	wantUnavailable := func(t *testing.T) {
		t.Helper()
		r, err := store.V2Report(ctx, ReportRecentSearch, filter)
		if err != nil || r.Rows == nil || len(r.Rows) != 0 || r.TotalRows != nil || r.Unavailable["rows"] != errDetailCoverage.Error() ||
			r.Unavailable["total"] != errDetailCoverage.Error() || r.Unavailable["summary"] != "" || r.Summary.PV != 7 {
			t.Fatalf("rows=%+v total=%v summary=%+v unavailable=%v err=%v", r.Rows, r.TotalRows, r.Summary, r.Unavailable, err)
		}
	}
	t.Run("hot mode without reader", wantUnavailable)
	store.WithHotReader(hot)
	t.Run("no retained candidates", wantUnavailable)
	t.Run("covered zero traffic", func(t *testing.T) {
		empty := filter
		empty.Start = f.day.AddDate(0, 0, -1).Format(dateLayout)
		empty.End = empty.Start
		f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,0,0,0,0,UTC_TIMESTAMP(3))", site, empty.Start)
		r, err := store.V2Report(ctx, ReportRecentSearch, empty)
		if err != nil || r.TotalRows == nil || *r.TotalRows != 0 || len(r.Rows) != 0 || len(r.Unavailable) != 0 {
			t.Fatalf("rows=%+v total=%v unavailable=%v err=%v", r.Rows, r.TotalRows, r.Unavailable, err)
		}
	})
	t.Run("Redis read error", func(t *testing.T) {
		key := fmt.Sprintf("%s:recent-search:%d", prefix, site)
		if err := client.Set(ctx, key, "wrong type", 0).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.Del(context.Background(), key).Err(); err != nil {
				t.Error(err)
			}
		})
		wantUnavailable(t)
	})
	if err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: site, SiteTimezone: "UTC", Time: f.day.Add(time.Minute), EventID: "hot", PageViewID: "hot",
		VisitorKey: "v", IPHash: "ip", SessionKey: "s", Device: "desktop", SourceType: "search", SearchKeyword: "hot result"}); err != nil {
		t.Fatal(err)
	}
	t.Run("index and session disagree", func(t *testing.T) {
		key := fmt.Sprintf("%s:session:%d:s", prefix, site)
		if err := client.HSet(ctx, key, "source_type", "direct").Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.HSet(context.Background(), key, "source_type", "search").Err(); err != nil {
				t.Error(err)
			}
		})
		wantUnavailable(t)
	})
	t.Run("page past last retains Redis total", func(t *testing.T) {
		f := filter
		f.Page, f.PageSize = 2, 1
		r, err := store.V2Report(ctx, ReportRecentSearch, f)
		if err != nil || len(r.Rows) != 0 || r.TotalRows == nil || *r.TotalRows != 1 || len(r.Unavailable) != 0 {
			t.Fatalf("rows=%+v total=%v unavailable=%v err=%v", r.Rows, r.TotalRows, r.Unavailable, err)
		}
	})
	t.Run("verified empty filtered result", func(t *testing.T) {
		f := filter
		f.Device = "mobile"
		r, err := store.V2Report(ctx, ReportRecentSearch, f)
		if err != nil || len(r.Rows) != 0 || r.TotalRows == nil || *r.TotalRows != 0 || r.Unavailable["rows"] != "" || r.Unavailable["total"] != "" {
			t.Fatalf("rows=%+v total=%v unavailable=%v err=%v", r.Rows, r.TotalRows, r.Unavailable, err)
		}
	})
	t.Run("legacy SQL cursor is rejected in hot mode", func(t *testing.T) {
		f := filter
		f.Cursor = encodeVisitCursor(f.Now, 1)
		if _, err := store.V2Report(ctx, ReportRecentSearch, f); !errors.Is(err, ErrInvalidFilter) {
			t.Fatalf("cursor: got %v, want ErrInvalidFilter", err)
		}
	})
	t.Run("caller cancellation is not missing coverage", func(t *testing.T) {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := store.V2Report(canceled, ReportRecentSearch, filter); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled report: %v", err)
		}
	})
}
