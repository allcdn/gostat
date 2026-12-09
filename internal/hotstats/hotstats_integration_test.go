//go:build integration

package hotstats

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/repository/mariadb"
)

func TestRedisHotAggregationFlush(t *testing.T) {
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
	store := New(client, Options{Prefix: prefix, DetailTTL: time.Hour, DedupeTTL: time.Hour})
	now := time.Now().UTC().Truncate(time.Second)
	result, err := db.DB().ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES(?,?,?,?,?,?)`, "hotstats", "hotstats.test", "UTC", fmt.Sprintf("%032x", now.UnixNano()),
		now, now)
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "metric_hll_days", "ip_daily", "spider_daily"} {
			_, _ = db.DB().Exec("DELETE FROM "+table+" WHERE site_id=?", siteID)
		}
		_, _ = db.DB().Exec("DELETE FROM sites WHERE id=?", siteID)
		keys, _ := client.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = client.Del(context.Background(), keys...).Err()
		}
	})
	event := Event{
		SiteID: siteID, SiteTimezone: "UTC", EventID: "event-1", PageViewID: "view-1",
		VisitorKey: "visitor-1", SessionKey: "session-1", Time: now,
		URL: "https://hotstats.test/page", Path: "https://hotstats.test/page",
		Host: "hotstats.test", Title: "页面标题", SourceType: "direct", Device: "desktop",
		OS: "Linux", Browser: "Chrome", Screen: "1920x1080", Language: "zh-CN",
		IPHash: "ip-1", IPAddress: "192.0.2.1", Country: "中国", Region: "上海", City: "上海", ISP: "测试运营商",
	}
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	event.EventID, event.PageViewID, event.VisitorKey, event.SessionKey = "event-2", "view-2", "visitor-2", "session-2"
	event.IPHash = "ip-2"
	event.IPAddress = "192.0.2.2"
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyPageLeave(ctx, Event{
		SiteID: siteID, SiteTimezone: "UTC", EventID: "leave-1", SessionKey: "session-1",
		Time: now.Add(time.Minute), DurationMS: 1234, ScrollDepth: 60,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyPageLeave(ctx, Event{
		SiteID: siteID, SiteTimezone: "UTC", EventID: "leave-1", SessionKey: "session-1",
		Time: now.Add(time.Minute), DurationMS: 1234, ScrollDepth: 60,
	}); err != nil {
		t.Fatal(err)
	}
	realtime, err := store.ReadRealtime(ctx, siteID, now.Truncate(time.Minute), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if realtime.PV != 2 || realtime.UV != 2 || realtime.IP != 2 || realtime.Visits != 2 {
		t.Fatalf("redis realtime=%+v", realtime)
	}
	sessions, err := store.ReadSessions(ctx, siteID, now.Add(-time.Minute), now.Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].IPAddress != "192.0.2.2" && sessions[1].IPAddress != "192.0.2.2" {
		t.Fatalf("redis sessions=%+v", sessions)
	}
	for _, session := range sessions {
		if session.VisitorType != "new" {
			t.Fatalf("new visitor type=%q in %+v", session.VisitorType, session)
		}
	}
	flusher := NewFlusher(client, db.DB(), prefix)
	flusher.delay = 0
	flusher.now = func() time.Time { return now.Add(2 * time.Minute) }
	flushed, err := flusher.FlushOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if flushed.Aggregates == 0 || flushed.Sketches == 0 {
		t.Fatalf("unexpected flush result: %+v", flushed)
	}
	day := now.Format(time.DateOnly)
	var pv, uv, ip, visits, closed, duration int64
	if err := db.DB().QueryRowContext(ctx, `SELECT pv,uv,ip,visits,sessions_closed,total_duration_ms
		FROM daily_metrics WHERE site_id=? AND bucket_date=?`, siteID, day).
		Scan(&pv, &uv, &ip, &visits, &closed, &duration); err != nil {
		t.Fatal(err)
	}
	if pv != 2 || uv != 2 || ip != 2 || visits != 2 || closed != 1 || duration != 1234 {
		t.Fatalf("daily metrics=%d/%d/%d/%d/%d/%d", pv, uv, ip, visits, closed, duration)
	}
	var dimensionPV, dimensionUV, dimensionVisits int64
	if err := db.DB().QueryRowContext(ctx, `SELECT pv,uv,visits FROM dimension_daily
		WHERE site_id=? AND bucket_date=? AND dimension='page'`, siteID, day).
		Scan(&dimensionPV, &dimensionUV, &dimensionVisits); err != nil {
		t.Fatal(err)
	}
	if dimensionPV != 2 || dimensionUV != 2 || dimensionVisits != 2 {
		t.Fatalf("page dimension=%d/%d/%d", dimensionPV, dimensionUV, dimensionVisits)
	}
	var sketches int
	if err := db.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_hll_days WHERE site_id=? AND bucket_date=?`,
		siteID, day).Scan(&sketches); err != nil {
		t.Fatal(err)
	}
	if sketches < 4 {
		t.Fatalf("stored sketches=%d, want at least 4", sketches)
	}
	var ipRows int
	if err := db.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM ip_daily WHERE site_id=? AND bucket_date=?`, siteID, day).Scan(&ipRows); err != nil {
		t.Fatal(err)
	}
	if ipRows != 2 {
		t.Fatalf("stored IP rows=%d, want 2", ipRows)
	}
	event.EventID, event.PageViewID, event.SessionKey = "event-3", "view-3", "session-3"
	event.VisitorKey, event.Time = "visitor-1", now.Add(2*time.Minute)
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	sessions, err = store.ReadSessions(ctx, siteID, now.Add(-time.Minute), now.Add(3*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	foundOld := false
	for _, session := range sessions {
		if session.SessionKey == "session-3" && session.VisitorType == "old" {
			foundOld = true
		}
	}
	if !foundOld {
		t.Fatalf("returning visitor type not resolved: %+v", sessions)
	}
	if err := store.ApplySpiderEvent(ctx, Event{
		SiteID: siteID, EventID: "spider-1", Time: now, Path: "https://hotstats.test/bot",
		Browser: "Googlebot", IPHash: "bot-ip",
	}); err != nil {
		t.Fatal(err)
	}
	spiders, err := store.ReadSpider(ctx, siteID, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || len(spiders) != 1 || spiders[0].Crawls != 1 {
		t.Fatalf("spider rows=%+v err=%v", spiders, err)
	}
}
