//go:build integration

package analytics

import (
	"context"
	"os"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestSourceAnalysisRecentSearchRiseAndInternalPath(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, loc)
	result, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('source-test','source.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String())
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, query := range []string{
			"DELETE FROM dimension_daily WHERE site_id=?",
			"DELETE FROM metric_identity_days WHERE site_id=?",
			"DELETE FROM metric_identity_hours WHERE site_id=?",
			"DELETE FROM dimension_identity_days WHERE site_id=?",
			"DELETE FROM visitor_first_seen WHERE site_id=?",
			"DELETE FROM page_views WHERE site_id=?",
			"DELETE FROM sessions WHERE site_id=?",
			"DELETE FROM sites WHERE id=?",
		} {
			_, _ = db.ExecContext(context.Background(), query, siteID)
		}
	})
	insertDimension := func(day, key, label string, visits, uv, ip int64) {
		t.Helper()
		_, err := db.ExecContext(ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			siteID, day, "source_domain", key, label, visits*2, uv, ip, visits)
		if err != nil {
			t.Fatal(err)
		}
	}
	insertDimension("2026-12-05", "https://old.example.com", "https://old.example.com", 4, 2, 2)
	insertDimension("2026-12-06", "https://old.example.com", "https://old.example.com", 10, 5, 3)
	insertDimension("2026-12-05", "https://down.example.com", "https://down.example.com", 12, 6, 4)
	insertDimension("2026-12-06", "https://down.example.com", "https://down.example.com", 3, 2, 2)
	insertDimension("2026-12-05", "https://gone.example.com", "https://gone.example.com", 6, 5, 4)
	if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
		SiteID: siteID, Timezone: loc.String(), Time: now.UTC(),
		EventID: "internal-event", PageViewID: "internal-page",
		SessionKey: "internal-session", VisitorKey: "internal-visitor",
		IPHash: "internal-ip", IPAddress: "192.0.2.20", IPVersion: 4,
		URL: "https://source.invalid/inside", Path: "https://source.invalid/inside",
		Host: "source.invalid", SourceType: "internal", SourceDomain: "source.invalid",
		SourcePath: "https://source.invalid/inside",
	}); err != nil {
		t.Fatal(err)
	}
	for index, item := range []struct {
		slug, engine, keyword, domain string
	}{
		{"baidu", "百度", "gostat 搜索", "www.baidu.com"},
		{"google", "Google", "website analytics", "www.google.com"},
	} {
		if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
			SiteID: siteID, Timezone: loc.String(), Time: now.UTC().Add(-time.Duration(index) * time.Minute),
			EventID: "search-event-" + item.slug, PageViewID: "search-page-" + item.slug,
			SessionKey: "search-session-" + item.slug, VisitorKey: "search-visitor-" + item.slug,
			IPHash: "search-ip-" + item.slug, IPAddress: "192.0.2." + string(rune('2'+index)), IPVersion: 4,
			URL: "https://source.invalid/landing", Path: "https://source.invalid/landing",
			Host: "source.invalid", Referrer: "https://" + item.domain + "/search",
			SourceType: "search", SourceDomain: item.domain, SearchEngine: item.engine, SearchKeyword: item.keyword,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
		SiteID: siteID, Timezone: loc.String(), Time: now.Add(time.Minute).UTC(),
		EventID: "later-google-event", PageViewID: "later-google-page",
		SessionKey: "internal-session", VisitorKey: "internal-visitor",
		IPHash: "internal-ip", IPAddress: "192.0.2.20", IPVersion: 4,
		URL: "https://source.invalid/inside", Path: "https://source.invalid/inside", Host: "source.invalid",
		Referrer: "https://www.google.com/", SourceType: "search", SourceDomain: "www.google.com", SearchEngine: "Google",
	}); err != nil {
		t.Fatal(err)
	}

	for index, item := range []struct {
		key, keyword, domain string
		at                   time.Time
	}{
		{"search-session-1", "gostat latest", "www.baidu.com", now.Add(-time.Hour)},
		{"search-session-2", "website analytics", "www.google.com", now.Add(-2 * time.Hour)},
	} {
		_, err := db.ExecContext(ctx, `INSERT INTO sessions
			(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,entry_source_type,
			 entry_source_domain,entry_search_keyword,entry_referrer,ip_hash,ip_version,source_type,is_robot)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,0)`,
			siteID, item.key, item.key, item.at.UTC(), item.at.UTC(), "/landing",
			"search", item.domain, item.keyword, "https://"+item.domain+"/search?q="+item.keyword,
			item.key, 4, "search")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = db.ExecContext(ctx, `INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket)
			VALUES(?,?,?,?)`, siteID, item.key, now.AddDate(0, 0, -index-1).UTC(), "2026-12-05")
	}

	store := NewWithBaseURL(db, "https://source.invalid")
	filter := Filter{
		SiteID: siteID, Timezone: loc.String(), Start: "2026-12-06", End: "2026-12-06",
		Now: now.Add(time.Hour), Compare: "previous", Metric: "visits", PageSize: 20,
	}
	engines, err := store.V2Report(ctx, ReportEngine, filter)
	if err != nil {
		t.Fatal(err)
	}
	engineVisits := make(map[string]int64, len(engines.Rows))
	for _, row := range engines.Rows {
		engineVisits[row.Label] = row.Visits
	}
	if len(engines.Rows) != 2 || engineVisits["百度"] != 1 || engineVisits["Google"] != 1 {
		t.Fatalf("search engines = %+v", engines.Rows)
	}
	// 模拟同一个本地自然日内既有升级前数据，也有升级后的聚合。
	if _, err := db.ExecContext(ctx, `DELETE FROM dimension_daily
		WHERE site_id=? AND dimension='search_engine' AND dimension_key='Google'`, siteID); err != nil {
		t.Fatal(err)
	}
	t.Run("partial engine aggregates on the same day", func(t *testing.T) {
		fallbackEngines, err := store.V2Report(ctx, ReportEngine, filter)
		if err != nil {
			t.Fatal(err)
		}
		fallbackRows := make(map[string]ReportRow, len(fallbackEngines.Rows))
		for _, row := range fallbackEngines.Rows {
			fallbackRows[row.Label] = row
		}
		if len(fallbackRows) != 2 || fallbackRows["百度"].Visits != 1 ||
			fallbackRows["Google"].PV != 2 || fallbackRows["Google"].Visits != 1 ||
			fallbackRows["Google"].Accuracy != "exact" || len(fallbackEngines.Warnings) != 0 {
			t.Fatalf("fallback search engines = %+v", fallbackEngines.Rows)
		}
	})
	t.Run("long ranges retain available engine aggregates", func(t *testing.T) {
		longRange := filter
		longRange.Start = "2026-10-01"
		longRange.Compare = ""
		engines, err := store.V2Report(ctx, ReportEngine, longRange)
		if err != nil {
			t.Fatal(err)
		}
		if len(engines.Rows) != 1 || engines.Rows[0].Label != "百度" || len(engines.Warnings) != 1 {
			t.Fatalf("long-range rows = %+v, warnings = %v", engines.Rows, engines.Warnings)
		}
	})
	recent, err := store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent.Rows) != 4 || recent.Rows[0].Keyword != "gostat 搜索" ||
		recent.Rows[0].SearchEngine != "百度" || recent.Rows[0].EntryPath != "https://source.invalid/landing" {
		t.Fatalf("recent searches = %+v", recent.Rows)
	}
	rise, err := store.V2Report(ctx, ReportSourceRise, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(rise.Rows) != 3 || rise.Rows[0].Key != "https://old.example.com" ||
		rise.Rows[0].Visits != 10 || rise.Rows[0].CompareVisits != 4 || rise.Rows[0].ChangePct != 150 {
		t.Fatalf("source rise = %+v", rise.Rows)
	}
	gone := rise.Rows[2]
	if gone.Key != "https://gone.example.com" || gone.Visits != 0 || gone.UV != 0 || gone.IP != 0 ||
		gone.CompareVisits != 6 || gone.CompareUV != 5 || gone.CompareIP != 4 || gone.ChangePct != -100 {
		t.Errorf("source absent from current period = %+v", gone)
	}
	internal, err := store.V2Report(ctx, ReportInternal, Filter{
		SiteID: siteID, Timezone: loc.String(), Start: "2026-12-06", End: "2026-12-06",
		Now: now.Add(time.Hour), Metric: "visits", PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(internal.Rows) != 1 || internal.Rows[0].Dimension != "source_path" ||
		internal.Rows[0].Key != "https://source.invalid/inside" {
		t.Fatalf("internal paths = %+v", internal.Rows)
	}

	t.Run("filtered multi-day comparison reports unavailable data", func(t *testing.T) {
		filtered := filter
		filtered.Start, filtered.Visitor = "2026-12-05", "new"
		rise, err := store.V2Report(ctx, ReportSourceRise, filtered)
		if err != nil || len(rise.Rows) != 0 || rise.Unavailable["rows"] != errJointDimension.Error() {
			t.Fatalf("filtered source rise rows = %+v, unavailable = %v, err = %v", rise.Rows, rise.Unavailable, err)
		}
	})
	t.Run("expired details do not replace retained engine metrics", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, "DELETE FROM page_views WHERE site_id=? AND search_engine='Google'", siteID); err != nil {
			t.Fatal(err)
		}
		engines, err := store.V2Report(ctx, ReportEngine, filter)
		if err != nil {
			t.Fatal(err)
		}
		if len(engines.Rows) != 1 || engines.Rows[0].Label != "百度" || len(engines.Warnings) != 1 {
			t.Fatalf("retained rows = %+v, warnings = %v", engines.Rows, engines.Warnings)
		}
	})
}
