//go:build integration

package analytics

import (
	"encoding/json"
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestCurrentDayCardKeepsBounceAfterMidnightContinuation(t *testing.T) {
	f := newSiteMetricsFixture(t)
	_, _, hot := reportReadRedis(t)
	ctx := t.Context()
	site := f.site(t, "UTC")
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	day := f.day

	first := hotstats.Event{
		SiteID: site, SiteTimezone: "UTC", Time: day.Add(-10 * time.Minute),
		EventID: "midnight-continuation-view-1", PageViewID: "midnight-continuation-page-1",
		SessionKey: "midnight-continuation-session", VisitorKey: "midnight-continuation-visitor",
		IPHash: "midnight-continuation-ip", IPAddress: "192.0.2.1",
	}
	second := first
	second.EventID, second.PageViewID, second.Time = "midnight-continuation-view-2", "midnight-continuation-page-2", day.Add(5*time.Minute)
	next := first
	next.EventID, next.PageViewID, next.Time = "midnight-continuation-view-3", "midnight-continuation-page-3", day.Add(10*time.Minute)
	next.SessionKey, next.VisitorKey, next.IPHash, next.IPAddress = "midnight-new-session", "midnight-new-visitor", "midnight-new-ip", "192.0.2.2"
	for _, event := range []hotstats.Event{first, second, next} {
		if err := hot.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}

	now := day.Add(20 * time.Minute)
	report, err := store.V2Overview(ctx, Filter{
		SiteID: site, Timezone: "UTC", Now: now,
		Start: day.Format(dateLayout), End: day.Format(dateLayout), Dashboard: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := report.Overview.Today
	if !got.BounceRateAvailable || got.PV != 2 || got.Visits != 1 ||
		got.Sessions != 1 || got.BounceRate != 1 || got.Coverage == nil ||
		got.Coverage.Reason != "redis_realtime" {
		t.Fatalf("overview today after midnight continuation = %+v coverage=%+v", got, got.Coverage)
	}
	raw, err := json.Marshal(report.Overview)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Today map[string]json.RawMessage `json:"today"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.Today["bounce_rate_available"]) != "true" || string(wire.Today["bounce_rate"]) != "1" {
		t.Fatalf("overview wire lost bounce rate after midnight continuation: %s", raw)
	}
}
