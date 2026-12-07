//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/repository/mariadb"
)

func TestIPPrivacyAtReadTime(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	cutoff := today.AddDate(0, 0, -1)
	if _, err := store.DB().ExecContext(ctx, "UPDATE app_settings SET setting_value='1' WHERE setting_key='ip_fact_retention_days'"); err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSite(ctx, 2, "Other", "other.test", loc.String(), strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	const expired, boundary, live, foreign = "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"
	for i, hit := range []struct {
		site    int64
		at      time.Time
		address string
	}{
		{1, cutoff.Add(-time.Millisecond), expired}, {1, cutoff, boundary}, {1, now.Add(-time.Minute), live}, {other.ID, now.Add(-time.Minute), foreign},
	} {
		key := fmt.Sprintf("%064x", i+1)
		if err := store.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: hit.site, Timezone: loc.String(), Time: hit.at.UTC(), EventID: key, PageViewID: key,
			SessionKey: key, VisitorKey: key, IPHash: key, IPAddress: hit.address, IPVersion: 4, SourceType: "direct",
			Path: "https://site.test/p", URL: "https://site.test/p", Host: "site.test"}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			// 延迟到达的离开事件会使此会话在今天保持活跃，但不会刷新页面对应的 IP。
			if err := store.ApplySessionPageLeave(ctx, 1, 0, key, key, "late-leave", 1000, 10, now.Add(-time.Second).UTC()); err != nil {
				t.Fatal(err)
			}
		}
	}
	report := func(t *testing.T, kind, query string) analytics.Report {
		t.Helper()
		result := adminRequest(handler, "GET", "/api/admin/v2/report/"+kind+"?site_id=1"+query, session, "", false)
		var out analytics.Report
		if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: %d %s", kind, result.Code, result.Body)
		}
		return out
	}
	dateRange := "&start=" + cutoff.AddDate(0, 0, -1).Format(time.DateOnly) + "&end=" + today.Format(time.DateOnly)
	t.Run("IP report boundary and pagination", func(t *testing.T) {
		for i, want := range []string{boundary, live} {
			page := report(t, "ip", fmt.Sprintf("%s&page=%d&page_size=1", dateRange, i+1))
			if page.TotalRows == nil || *page.TotalRows != 2 || len(page.Rows) != 1 || page.Rows[0].Key != want {
				t.Fatalf("IP page %d should contain only in-retention addresses, got %v", i+1, page.Rows)
			}
		}
		for _, addr := range []string{expired, foreign} {
			got := report(t, "ip", dateRange+"&ip="+url.QueryEscape(addr))
			if len(got.Rows) != 0 || got.TotalRows == nil || *got.TotalRows != 0 {
				t.Error("retired or foreign address matched")
			}
		}
	})
	t.Run("live address and filter after late leave", func(t *testing.T) {
		got := report(t, "realtime", "&window=30")
		found, redacted := false, false
		for _, row := range got.Rows {
			switch row.IPDisplay {
			case live:
				found = true
			case "":
				redacted = true
			default:
				t.Errorf("unexpected realtime address %q", row.IPDisplay)
			}
		}
		if !found || !redacted {
			t.Error("expected a current address and an expired session without an address")
		}
		for _, tc := range []struct {
			address string
			count   int64
		}{{expired, 0}, {foreign, 0}, {live, 1}} {
			got = report(t, "realtime", "&window=30&ip="+url.QueryEscape(tc.address))
			if got.TotalRows == nil || *got.TotalRows != tc.count || int64(len(got.Rows)) != tc.count || got.Summary.PV != tc.count {
				t.Errorf("wrong realtime IP filter count for %q", tc.address)
			}
		}
	})
	t.Run("ordinary session history", func(t *testing.T) {
		record := adminRequest(handler, "GET", "/api/admin/v2/report/visits?site_id=1"+dateRange, session, "", false)
		if record.Code != 200 || strings.Contains(record.Body.String(), "ip_display") || strings.Contains(record.Body.String(), "192.0.2.") {
			t.Fatal("address or address column in session history")
		}
		record = adminRequest(handler, "GET", "/api/admin/v2/report/visits?site_id=1"+dateRange+"&ip="+expired, session, "", false)
		if record.Code != 400 {
			t.Fatal("historical address filtering enabled")
		}
	})
}
