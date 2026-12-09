//go:build integration

package analytics

import (
	"context"
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestHotIPRetentionAndFilters(t *testing.T) {
	f := newSiteMetricsFixture(t)
	_, _, hot := reportReadRedis(t)
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	ctx := t.Context()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	site := f.site(t, loc.String())
	cutoff, err := store.ipAddressCutoff(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	before, after := cutoff.In(loc).AddDate(0, 0, -1), cutoff.In(loc)
	t.Cleanup(func() {
		if _, err := f.db.ExecContext(context.Background(), "DELETE FROM ip_daily WHERE site_id=?", site); err != nil {
			t.Error(err)
		}
	})
	for i, d := range []time.Time{before, after} {
		f.exec(t, "INSERT INTO ip_daily(site_id,bucket_date,ip_address,country,region,pv,uv,visits,updated_at) VALUES(?,?,?,?,?,1,1,1,UTC_TIMESTAMP(3))", site, d.Format(dateLayout), []string{"192.0.2.1", "192.0.2.2"}[i], "中国", "上海")
	}
	base := Filter{SiteID: site, Timezone: loc.String(), Start: before.Format(dateLayout), End: after.Format(dateLayout)}
	run := func(f Filter) Report {
		t.Helper()
		r, err := store.V2Report(ctx, ReportIP, f)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("local date at retention boundary", func(t *testing.T) {
		r := run(base)
		if r.TotalRows == nil || *r.TotalRows != 1 || len(r.Rows) != 1 || r.Rows[0].Key != "192.0.2.2" {
			t.Fatalf("expected only the retained local day; total=%v, rows=%d", r.TotalRows, len(r.Rows))
		}
	})
	t.Run("address search before cleanup", func(t *testing.T) {
		f := base
		f.IP = "192.0.2.1"
		r := run(f)
		if len(r.Rows) != 0 || r.TotalRows == nil || *r.TotalRows != 0 {
			t.Fatal("expired address returned by search")
		}
	})
	t.Run("dimensions apply to address rows", func(t *testing.T) {
		f := base
		f.Region = "中国 / 北京"
		r := run(f)
		if len(r.Rows) != 0 || r.TotalRows == nil || *r.TotalRows != 0 {
			t.Fatal("wrong region included")
		}
		f.Region = "中国 / 上海"
		if r := run(f); len(r.Rows) != 1 {
			t.Fatalf("matched region rows=%d", len(r.Rows))
		}
		f.Device = "desktop"
		r = run(f)
		if len(r.Rows) != 0 || r.TotalRows != nil || r.Unavailable["rows"] != errJointDimension.Error() {
			t.Fatal("unavailable address/device intersection returned all addresses")
		}
	})
	t.Run("recent leave does not extend address visibility", func(t *testing.T) {
		at := cutoff.Add(-time.Minute)
		event := hotstats.Event{SiteID: site, SiteTimezone: loc.String(), Time: at, EventID: "view", PageViewID: "page", SessionKey: "session", VisitorKey: "visitor", IPHash: "ip", IPAddress: "192.0.2.1"}
		if err := hot.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
		event.EventID = "leave"
		event.Time = cutoff.Add(time.Minute)
		if err := hot.ApplyPageLeave(ctx, event); err != nil {
			t.Fatal(err)
		}
		result, err := store.V2Report(ctx, ReportVisits, base)
		if err != nil || len(result.Rows) != 1 || result.Rows[0].IPDisplay != "" {
			t.Fatalf("visit address not withheld after policy cutoff; rows=%d err=%v", len(result.Rows), err)
		}
		live := base
		live.Now = cutoff.Add(2 * time.Minute)
		live.Window = 5
		result, err = store.V2Report(ctx, ReportRealtime, live)
		if err != nil || len(result.Rows) != 1 || result.Rows[0].IPDisplay != "" {
			t.Fatalf("expired address exposed by realtime leave; rows=%d err=%v", len(result.Rows), err)
		}
		live.IP = "192.0.2.1"
		result, err = store.V2Report(ctx, ReportRealtime, live)
		if err != nil || len(result.Rows) != 0 {
			t.Fatalf("expired realtime address still searchable; rows=%d err=%v", len(result.Rows), err)
		}
		event.Time = cutoff.Add(70 * time.Second)
		event.EventID = "second"
		event.PageViewID = "second"
		event.IPAddress = "192.0.2.2"
		if err := hot.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
		live.IP = "192.0.2.2"
		result, err = store.V2Report(ctx, ReportRealtime, live)
		if err != nil || len(result.Rows) != 1 || result.Rows[0].IPDisplay != live.IP {
			t.Fatalf("retained realtime address withheld; rows=%d err=%v", len(result.Rows), err)
		}
	})
}
