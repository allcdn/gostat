//go:build integration

package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/repository/mariadb"
)

func reportTestSession(t *testing.T, store *mariadb.Store) (http.Handler, string) {
	t.Helper()
	ctx := t.Context()
	if err := store.BootstrapAdmin(ctx, "owner", "report-test-password", "Owner"); err != nil {
		t.Fatal(err)
	}
	user, hash, err := store.FindUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateAuthSession(ctx, user.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{Store: store, Analytics: analytics.NewWithBaseURL(store.DB(), "https://site.test")}
	return server.Handler(), session
}

func TestQueryAndExportRateLimitsPerAccount(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	_, first := reportTestSession(t, store)
	ctx := t.Context()
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at)
		SELECT 'other','Other',password_hash,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3) FROM users WHERE username='owner'`); err != nil {
		t.Fatal(err)
	}
	other, hash, err := store.FindUser(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateAuthSession(ctx, other.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	handler := (&Server{Store: store, Analytics: analytics.NewWithBaseURL(store.DB(), "https://site.test"),
		QueryRatePerMinute: 1, ExportRatePerMinute: 1}).Handler()
	const query = "/api/admin/v2/overview?site_id=1"
	const export = "/api/admin/export?site_id=1"
	for _, tc := range []struct {
		session, path string
		status        int
	}{
		{"", query, 401}, {first, query, 200}, {first, "/api/admin/v2/report/trend?site_id=1", 429},
		{first, export, 200}, {first, export, 429}, {second, query, 403}, {second, export, 403},
	} {
		w := adminRequest(handler, "GET", tc.path, tc.session, "", false)
		if w.Code != tc.status || w.Code == 429 && w.Header().Get("Retry-After") != "60" {
			t.Fatalf("%s: status=%d, expected %d", tc.path, w.Code, tc.status)
		}
	}
}

func TestExportMatchesOverviewAcrossLocalDays(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2025, 11, 1, 0, 0, 0, 0, loc)
	next := day.AddDate(0, 0, 1)
	if _, err := store.DB().ExecContext(ctx, "UPDATE sites SET name=?,timezone=? WHERE id=1", "  =test,site", loc.String()); err != nil {
		t.Fatal(err)
	}
	// 模拟一个在夏令时切换前已经具备身份覆盖数据的部署。
	if _, err := store.DB().ExecContext(ctx, "UPDATE schema_migrations SET applied_at=? WHERE version='015_metric_identities'", day.AddDate(0, 0, -1).UTC()); err != nil {
		t.Fatal(err)
	}
	for i, hit := range []struct {
		at                       time.Time
		visitor, session, device string
	}{
		{next.Add(-10 * time.Minute), "v1", "s1", "mobile"}, {next.Add(5 * time.Minute), "v1", "s1", "mobile"},
		{next.Add(20 * time.Minute), "v2", "s2", "desktop"}, {next.Add(3 * time.Hour), "v1", "s3", "mobile"},
	} {
		key := fmt.Sprintf("%064x", i+1)
		if err := store.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: 1, Timezone: loc.String(), Time: hit.at.UTC(), EventID: key, PageViewID: key,
			SessionKey: hit.session, VisitorKey: hit.visitor, IPHash: "shared", IPAddress: "192.0.2.1", IPVersion: 4, Device: hit.device,
			URL: "https://site.test/p", Path: "https://site.test/p", Host: "site.test", SourceType: "direct"}); err != nil {
			t.Fatal(err)
		}
	}
	query := "?site_id=1&start=2025-11-01&end=2025-11-02"
	for _, mode := range []string{"full", "dashboard", "invalid"} {
		response := adminRequest(handler, "GET", "/api/admin/v2/overview"+query+"&view="+mode, session, "", false)
		if mode == "invalid" {
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid overview view: status %d", response.Code)
			}
			continue
		}
		var payload struct {
			Overview map[string]json.RawMessage `json:"overview"`
			Rows     []json.RawMessage          `json:"rows"`
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &payload) != nil || payload.Rows == nil || payload.Overview["regions"] == nil ||
			(payload.Overview["rankings"] != nil) != (mode == "dashboard") || (payload.Overview["top_landing"] != nil) != (mode == "full") {
			t.Fatalf("invalid %s overview response, status %d", mode, response.Code)
		}
	}
	for _, tc := range []struct {
		filter string
		counts [4]int64
	}{
		{"", [4]int64{4, 2, 1, 3}}, {"&device=mobile", [4]int64{3, 1, 1, 2}},
	} {
		export := adminRequest(handler, "GET", "/api/admin/export"+query+tc.filter, session, "", false)
		overview := adminRequest(handler, "GET", "/api/admin/v2/overview"+query+tc.filter, session, "", false)
		var report analytics.Report
		records, err := csv.NewReader(export.Body).ReadAll()
		if export.Code != 200 || overview.Code != 200 || json.Unmarshal(overview.Body.Bytes(), &report) != nil || err != nil || len(records) != 2 || len(records[1]) != 11 {
			t.Fatalf("filter=%q CSV=%d overview=%d CSV parser=%v", tc.filter, export.Code, overview.Code, err)
		}
		r, s := records[1], report.Summary
		if r[0] != "'  =test,site" || r[1] != day.Format(time.RFC3339) || r[2] != next.AddDate(0, 0, 1).Format(time.RFC3339) ||
			[4]int64{s.PV, s.UV, s.IP, s.Visits} != tc.counts {
			t.Fatalf("filter=%q range/counts: %v %+v", tc.filter, r, s)
		}
		for i, n := range tc.counts {
			if r[i+3] != strconv.FormatInt(n, 10) {
				t.Fatalf("filter=%q CSV counts: %v", tc.filter, r)
			}
		}
		c := s.Coverage
		if c == nil || r[7] != c.Start.Format(time.RFC3339) || r[8] != c.End.Format(time.RFC3339) || r[9] != c.State || r[10] != c.Accuracy ||
			r[9] != "complete" || r[10] != "exact" {
			t.Fatalf("filter=%q CSV coverage: %v overview=%+v", tc.filter, r, c)
		}
	}
}
