//go:build integration

package analytics

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/ingest"
	"gostat/internal/repository/mariadb"
	"gostat/internal/worker"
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
			"DELETE FROM daily_metrics WHERE site_id=?",
			"DELETE FROM hourly_metrics WHERE site_id=?",
			"DELETE FROM ip_dimensions WHERE site_id=?",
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
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			siteID, day, "source_domain", key, key, label, visits*2, uv, ip, visits)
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

	store := NewWithBaseURL(db, "https://stats.invalid")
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
		f := filter
		f.PageSize, f.TableView = 1, true
		for _, page := range []int{2, 3} {
			f.Page = page
			r, err := store.V2Report(ctx, ReportEngine, f)
			if err != nil || len(r.Warnings) != 0 || (page == 2 && (len(r.Rows) != 1 || r.Rows[0].Key != fallbackEngines.Rows[1].Key)) ||
				(page == 3 && len(r.Rows) != 0) {
				t.Fatalf("engine fallback page %d: rows=%+v, warnings=%v, err=%v", page, r.Rows, r.Warnings, err)
			}
		}
	})
	t.Run("many historical engine names do not truncate the selected day", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `INSERT INTO page_views
			(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,search_engine,ip_hash,ip_version)
			SELECT ?,CONCAT('past-event-',seq),CONCAT('past-view-',seq),0,'past',?,'/','source.invalid',
				'search',CONCAT('A-historical-',seq),'past',4 FROM seq_1_to_65`, siteID, now.AddDate(0, 0, -1).UTC())
		if err != nil {
			t.Fatal(err)
		}
		results, err := store.V2Report(ctx, ReportEngine, filter)
		if err != nil || len(results.Warnings) != 0 || len(results.Rows) != 2 {
			t.Fatalf("rows=%+v warnings=%v err=%v", results.Rows, results.Warnings, err)
		}
		for _, row := range results.Rows {
			if visits, ok := engineVisits[row.Label]; !ok || row.Visits != visits || row.Accuracy != "exact" {
				t.Fatalf("engine outside window or visits lost: %+v", row)
			}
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
	t.Run("recent search filters, session URLs and stable cursor", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `UPDATE sessions SET host='article.invalid',entry_path='/old-entry',exit_path='/old-exit',
			device='tablet',os='Android',browser='Firefox',country='中国',region='上海',
			entry_search_keyword='同一搜索',started_at=?,last_seen_at=?
			WHERE site_id=? AND session_key IN ('search-session-1','search-session-2')`, now.UTC(), now.UTC(), siteID); err != nil {
			t.Fatal(err)
		}
		f := filter
		f.Compare, f.Source, f.Device, f.OS, f.Browser, f.Region, f.VisitorType = "", "search", "tablet", "Android", "Firefox", "中国 / 上海", "old"
		f.Keyword, f.PageSize = "同一搜索", 1
		first, err := store.V2Report(ctx, ReportRecentSearch, f)
		if err != nil || len(first.Rows) != 1 || first.Rows[0].EntryPath != "https://article.invalid/old-entry" || first.NextCursor == "" {
			t.Fatalf("first page=%+v cursor=%q err=%v", first.Rows, first.NextCursor, err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO sessions
			(site_id,session_key,visitor_key,started_at,last_seen_at,host,entry_path,entry_source_type,entry_search_keyword,device,os,browser,country,region,ip_hash,ip_version,source_type)
			SELECT site_id,'new-arrival',visitor_key,started_at,last_seen_at,'',entry_path,entry_source_type,entry_search_keyword,device,os,browser,country,region,ip_hash,ip_version,source_type
			FROM sessions WHERE site_id=? AND session_key='search-session-1'`, siteID); err != nil {
			t.Fatal(err)
		}
		f.Cursor = first.NextCursor
		second, err := store.V2Report(ctx, ReportRecentSearch, f)
		if err != nil || len(second.Rows) != 1 || second.Rows[0].Key == first.Rows[0].Key || second.NextCursor != "" {
			t.Fatalf("second page=%+v cursor=%q err=%v", second.Rows, second.NextCursor, err)
		}
		f.Cursor = "invalid"
		if _, err := store.V2Report(ctx, ReportRecentSearch, f); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("invalid cursor: %v", err)
		}
		f.Cursor, f.Keyword, f.PageSize = "", "", 20
		for _, change := range []func(*Filter){
			func(f *Filter) { f.Source = "direct" }, func(f *Filter) { f.Region = "其他" },
			func(f *Filter) { f.Browser = "Chrome" }, func(f *Filter) { f.OS = "Windows" },
			func(f *Filter) { f.Device = "desktop" }, func(f *Filter) { f.VisitorType = "new" },
		} {
			other := f
			change(&other)
			r, err := store.V2Report(ctx, ReportRecentSearch, other)
			if err != nil || len(r.Rows) != 0 {
				t.Errorf("unmatched filters: %d rows, err=%v", len(r.Rows), err)
			}
		}
		live := filter
		live.Now, live.Device = now.Add(time.Minute), "tablet"
		for _, kind := range []string{ReportRealtime, ReportVisits, ReportRecentSearch} {
			r, err := store.V2Report(ctx, kind, live)
			if err != nil || len(r.Rows) != 3 || r.Rows[0].EntryPath != "https://source.invalid/old-entry" ||
				r.Rows[1].EntryPath != "https://article.invalid/old-entry" || (kind != ReportRecentSearch && r.Rows[1].ExitPath != "https://article.invalid/old-exit") {
				t.Errorf("%s legacy paths=%+v err=%v", kind, r.Rows, err)
			}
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
	t.Run("compare every source before ranking and paging", func(t *testing.T) {
		var values []string
		var args []any
		for i := 0; i < MaxPageSize+1; i++ {
			for _, day := range []string{"2026-12-05", "2026-12-06"} {
				count := 12
				if i == MaxPageSize {
					count = 2
					if day == "2026-12-06" {
						count = 8
					}
				}
				host := fmt.Sprintf("https://rank-%04d.invalid", i)
				values = append(values, "(?,?,'source_domain',UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))")
				args = append(args, siteID, day, host, host, host, count, count, count, count)
			}
		}
		_, err := db.ExecContext(ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES `+strings.Join(values, ","), args...)
		if err != nil {
			t.Fatal(err)
		}
		page := filter
		page.PageSize = 1
		for _, metric := range []string{"visits", "uv", "ip"} {
			page.Metric = metric
			r, err := store.V2Report(ctx, ReportSourceRise, page)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Rows) != 1 || r.Rows[0].Key != "https://rank-0500.invalid" || r.Rows[0].ChangePct != 300 ||
				r.Rows[0].CompareVisits != 2 || r.TotalRows == nil || *r.TotalRows < MaxPageSize+1 {
				t.Errorf("%s: rows=%+v total=%v", metric, r.Rows, r.TotalRows)
			}
		}
		page.Page, page.PageSize = 3, MaxPageSize
		r, err := store.V2Report(ctx, ReportSourceRise, page)
		if err != nil || len(r.Rows) != 0 || r.TotalRows == nil || *r.TotalRows < MaxPageSize+1 {
			t.Errorf("empty page: rows=%d total=%v err=%v", len(r.Rows), r.TotalRows, err)
		}
	})
	t.Run("mobile terms from collector to reports", func(t *testing.T) {
		at := now.AddDate(0, 0, 2)
		consumer := worker.Consumer{Store: repo}
		for i, hit := range []struct{ referrer, session, ua string }{
			{"https://m.baidu.com/s?word=%E5%A4%A9%E6%B0%94", "a", "Android Mobile"},
			{"https://m.baidu.com/", "b", "Android Mobile"},
			{"https://quark.sm.cn/s?q=maps", "c", "Android Mobile"},
			{"https://m.sogou.com/web/searchList.jsp?keyword=robot", "d", "Baiduspider/2.0"},
			{"https://source.invalid/landing?q=next", "c", "Android Mobile"},
		} {
			id := fmt.Sprintf("mobile-%d", i)
			ev, err := (ingest.Processor{}).Normalize(domain.Event{
				EventID: id, PageViewID: id, EventName: "page_view", SessionID: "mobile-" + hit.session,
				VisitorID: "visitor-" + hit.session, URL: "https://source.invalid/landing", UserAgent: hit.ua,
				IP: "192.0.2.21", Referrer: hit.referrer,
			}, domain.Site{ID: siteID, Timezone: loc.String()})
			if err != nil {
				t.Fatal(err)
			}
			ev.ReceivedAt = at.Add(time.Duration(i) * time.Minute)
			if err := consumer.Handle(ctx, redis.XMessage{Values: ev.IngestMessage()}); err != nil {
				t.Fatal(err)
			}
		}
		f := Filter{SiteID: siteID, Timezone: loc.String(), Start: at.Format(time.DateOnly), End: at.Format(time.DateOnly),
			Now: at.Add(time.Hour), Metric: "visits", PageSize: 20}
		for kind, want := range map[string]map[string]int64{
			ReportEngine: {"百度": 2, "夸克": 1}, ReportKeyword: {"天气": 1, "maps": 1},
		} {
			r, err := store.V2Report(ctx, kind, f)
			if err != nil || len(r.Rows) != len(want) {
				t.Fatalf("%s rows=%+v err=%v", kind, r.Rows, err)
			}
			for _, row := range r.Rows {
				if n, ok := want[row.Label]; !ok || row.Visits != n || row.UV != n || row.IP != 1 {
					t.Errorf("%s row=%+v", kind, row)
				}
			}
		}
		r, err := store.V2Report(ctx, ReportRecentSearch, f)
		if err != nil || len(r.Rows) != 2 || r.Rows[0].SearchEngine != "夸克" || r.Rows[0].Keyword != "maps" ||
			r.Rows[0].Referrer != "https://quark.sm.cn/s" || r.Rows[1].SearchEngine != "百度" || r.Rows[1].Keyword != "天气" {
			t.Fatalf("recent searches=%+v err=%v", r.Rows, err)
		}
	})
}
