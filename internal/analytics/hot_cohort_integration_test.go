//go:build integration

package analytics

import (
	"fmt"
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestHotVisitorBucketTotalsAndBoundaries(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, hot := reportReadRedis(t)
	id := f.site(t, "UTC")
	site := f.Store.EnableHLLOnly().WithHotReader(hot)
	start := dateAt(time.Now(), time.UTC)
	put := func(visitor string, day int) {
		t.Helper()
		key := fmt.Sprintf("%s%d", visitor, day)
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: id, SiteTimezone: "UTC", Time: start.AddDate(0, 0, day), EventID: key, PageViewID: key, VisitorKey: visitor, SessionKey: key, IPHash: "ip"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, visitor := range []string{"a", "b"} {
		for i := range 3 {
			put(visitor, i)
		}
	}
	put("outside", 3)
	filter := Filter{SiteID: id, Timezone: "UTC", Start: start.Format(dateLayout), End: start.AddDate(0, 0, 2).Format(dateLayout)}
	read := func(kind string) Report {
		t.Helper()
		r, err := site.V2Report(t.Context(), kind, filter)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, kind := range []string{ReportActivity, ReportLoyalty} {
		filter.Visitor = "new"
		r := read(kind)
		if len(r.Rows) != 1 || r.Rows[0].UV != 2 || r.Rows[0].Key != "3" || r.Rows[0].Share != 1 {
			t.Fatalf("%s: unexpected visitor buckets: %+v", kind, r.Rows)
		}
		if kind == ReportActivity && r.Rows[0].ActiveDays != 6 || kind == ReportLoyalty && r.Rows[0].Visits != 6 {
			t.Fatalf("%s: incorrect total: %+v", kind, r.Rows)
		}
	}
	filter.Visitor = ""
	f.exec(t, "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,updated_at) VALUES(?,?,8,4,3,8,UTC_TIMESTAMP(3))", id, filter.Start)
	if r := read(ReportLoyalty); r.Summary.Visits != 8 || len(r.Warnings) == 0 || r.Coverage.State != "partial" {
		t.Fatalf("truncated cohort without notice: summary=%+v coverage=%+v", r.Summary, r.Coverage)
	}
	if err := client.Del(t.Context(), fmt.Sprintf("%s:sessions:%d:active", prefix, id)).Err(); err != nil {
		t.Fatal(err)
	}
	if r := read(ReportActivity); r.Summary.Visits != 8 || r.Unavailable["rows"] == "" || r.TotalRows != nil {
		t.Fatal("expired session distribution was reported as an exact zero")
	}
}
