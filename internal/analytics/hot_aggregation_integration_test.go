//go:build integration

package analytics

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/hotstats"
	"gostat/internal/repository/mariadb"
)

func TestRedisAggregationReports(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("GOSTAT_TEST_DB_DSN and GOSTAT_TEST_REDIS_ADDR are not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := mariadb.Migrate(ctx, db.DB()); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 12, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	prefix := fmt.Sprintf("gostat:test:%d", time.Now().UnixNano())
	hot := hotstats.New(client, hotstats.Options{Prefix: prefix, DetailTTL: time.Hour, DedupeTTL: time.Hour})
	now := time.Now().UTC().Truncate(time.Second)
	publicKey := fmt.Sprintf("%032x", time.Now().UnixNano())
	result, err := db.DB().ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES(?,?,?,?,?,?)`, "hot analytics", "hot-analytics.test", "UTC", publicKey, now, now)
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "metric_hll_days", "ip_daily"} {
			_, _ = db.DB().Exec("DELETE FROM "+table+" WHERE site_id=?", siteID)
		}
		_, _ = db.DB().Exec("DELETE FROM sites WHERE id=?", siteID)
		keys, _ := client.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = client.Del(context.Background(), keys...).Err()
		}
	})
	event := hotstats.Event{
		SiteID: siteID, SiteTimezone: "UTC", EventID: "event-1", PageViewID: "view-1",
		VisitorKey: "visitor-1", SessionKey: "session-1", Time: now,
		URL: "https://hot-analytics.test/page", Path: "https://hot-analytics.test/page",
		Host: "https://hot-analytics.test/page", Title: "页面标题", SourceType: "search", SearchEngine: "Google",
		SearchKeyword: "go", Device: "desktop", OS: "Linux", Browser: "Chrome",
		IPHash: "ip-1", IPAddress: "192.0.2.1", Country: "中国", Region: "上海", City: "上海", ISP: "测试",
	}
	previousDay := now.AddDate(0, 0, -1)
	previousEvent := event
	previousEvent.EventID, previousEvent.PageViewID, previousEvent.VisitorKey, previousEvent.SessionKey = "event-0", "view-0", "visitor-0", "session-0"
	previousEvent.IPHash, previousEvent.IPAddress, previousEvent.Time = "ip-0", "192.0.2.3", previousDay
	if err := hot.ApplyPageView(ctx, previousEvent); err != nil {
		t.Fatal(err)
	}
	if err := hot.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	event.EventID, event.PageViewID, event.VisitorKey, event.SessionKey = "event-2", "view-2", "visitor-2", "session-2"
	event.IPHash, event.IPAddress = "ip-2", "192.0.2.2"
	if err := hot.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := hot.ApplyPageLeave(ctx, hotstats.Event{SiteID: siteID, SiteTimezone: "UTC", EventID: "leave-1", SessionKey: "session-1", Time: now.Add(time.Second), DurationMS: 1200}); err != nil {
		t.Fatal(err)
	}
	day := now.Format(dateLayout)
	preloadStore := NewWithBaseURL(db.DB(), "https://hot-analytics.test").EnableHLLOnly().WithHotReader(hot)
	preloadTrend, err := preloadStore.V2Report(ctx, ReportTrend, Filter{
		SiteID: siteID, Timezone: "UTC", Start: day, End: day, Now: now.Add(time.Minute), Granularity: "day",
	})
	if err != nil || preloadTrend.Summary.PV != 2 || preloadTrend.Summary.UV != 2 || preloadTrend.Coverage.Reason != "redis_hot_fallback" {
		t.Fatalf("pre-flush trend=%+v err=%v", preloadTrend, err)
	}
	flusher := hotstats.NewFlusher(client, db.DB(), prefix)
	flusher.SetTiming(0, 0)
	if _, err := flusher.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var hllRows int
	_ = db.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_hll_days WHERE site_id=? AND scope='site'`, siteID).Scan(&hllRows)
	if hllRows == 0 {
		t.Fatal("site HLL estimates were not persisted")
	}
	store := NewWithBaseURL(db.DB(), "https://hot-analytics.test").EnableHLLOnly().WithHotReader(hot)
	filter := Filter{SiteID: siteID, Timezone: "UTC", Start: day, End: day, Now: now.Add(time.Hour), Granularity: "day"}
	trend, err := store.V2Report(ctx, ReportTrend, filter)
	if err != nil {
		t.Fatal(err)
	}
	if trend.Summary.PV != 2 || trend.Summary.UV != 2 || trend.Summary.IP != 2 || trend.Summary.Visits != 2 {
		t.Fatalf("trend summary=%+v", trend.Summary)
	}
	multi := filter
	multi.Start, multi.End = previousDay.Format(dateLayout), now.Format(dateLayout)
	multiTrend, err := store.V2Report(ctx, ReportTrend, multi)
	if err != nil {
		t.Fatal(err)
	}
	if multiTrend.Summary.PV != 3 || multiTrend.Summary.UV != 3 || multiTrend.Summary.IP != 3 || multiTrend.Coverage.Accuracy != "estimated" {
		t.Fatalf("multi-day trend=%+v coverage=%+v", multiTrend.Summary, multiTrend.Coverage)
	}
	page, err := store.V2Report(ctx, ReportPage, filter)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].PV != 2 {
		t.Fatalf("page=%+v err=%v", page.Rows, err)
	}
	ip, err := store.V2Report(ctx, ReportIP, filter)
	if err != nil || len(ip.Rows) != 2 || *ip.TotalRows != 2 {
		t.Fatalf("ip rows=%+v total=%v err=%v", ip.Rows, ip.TotalRows, err)
	}
	realtime, err := store.V2Report(ctx, ReportRealtime, Filter{SiteID: siteID, Timezone: "UTC", Window: 5, Now: now.Add(time.Minute)})
	if err != nil || realtime.Summary.PV != 2 || len(realtime.Rows) != 2 {
		t.Fatalf("realtime=%+v err=%v", realtime, err)
	}
	for _, row := range realtime.Rows {
		if row.Host != "hot-analytics.test" {
			t.Fatalf("realtime host=%q row=%+v", row.Host, row)
		}
		if row.VisitorType != "new" {
			t.Fatalf("realtime visitor type=%q row=%+v", row.VisitorType, row)
		}
	}
	recent, err := store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(recent.Rows) != 2 || recent.Rows[0].Keyword != "go" {
		t.Fatalf("recent=%+v err=%v", recent.Rows, err)
	}
}
