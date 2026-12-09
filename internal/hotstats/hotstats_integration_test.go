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
	publicKey := fmt.Sprintf("%032x", time.Now().UnixNano())
	result, err := db.DB().ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES(?,?,?,?,?,?)`, "hotstats", "hotstats.test", "UTC", publicKey,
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
		Host: "https://hotstats.test/page", Title: "页面标题", SourceType: "direct", Device: "desktop",
		OS: "Linux", Browser: "Chrome", Screen: "1920x1080", Language: "zh-CN",
		IPHash: "ip-1", IPAddress: "192.0.2.1", Country: "中国", Region: "上海", City: "上海", ISP: "测试运营商",
	}
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if typ, err := client.Type(ctx, store.key("visitor-first", fmt.Sprint(siteID), "visitor-1")).Result(); err != nil || typ != "string" {
		t.Fatalf("visitor first key type=%q err=%v, want string", typ, err)
	}
	if got, err := client.HGet(ctx, store.key("session", fmt.Sprint(siteID), "session-1"), "visitor_type").Result(); err != nil || got != "new" {
		t.Fatalf("stored first visitor type=%q err=%v", got, err)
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
		if session.Host != "hotstats.test" {
			t.Fatalf("session host=%q, want hotstats.test", session.Host)
		}
		if session.VisitorType != "new" {
			t.Fatalf("new visitor type=%q in %+v", session.VisitorType, session)
		}
	}
	hotRange, err := store.ReadSiteAggregateRange(ctx, siteID, now, now.Add(time.Hour), "UTC", "hour")
	if err != nil || hotRange.PV != 2 || hotRange.UV != 2 || hotRange.IP != 2 || hotRange.Visits != 2 {
		t.Fatalf("hot aggregate range=%+v err=%v", hotRange, err)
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
	aggregateKey := store.key("agg", "day", fmt.Sprint(siteID), day)
	if err := client.Del(ctx, aggregateKey).Err(); err != nil {
		t.Fatal(err)
	}
	evictedDirty := store.key("dirty", "evicted-key")
	if err := client.SAdd(ctx, evictedDirty, aggregateKey).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.ZAdd(ctx, store.key("dirty", "index"), redis.Z{
		Score: float64(now.Add(-time.Hour).UnixMilli()), Member: evictedDirty,
	}).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := flusher.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.DB().QueryRowContext(ctx, `SELECT pv,uv,ip,visits FROM daily_metrics WHERE site_id=? AND bucket_date=?`,
		siteID, day).Scan(&pv, &uv, &ip, &visits); err != nil {
		t.Fatal(err)
	}
	if pv != 2 || uv != 2 || ip != 2 || visits != 2 {
		t.Fatalf("evicted hot key overwrote daily metrics=%d/%d/%d/%d", pv, uv, ip, visits)
	}
	event.EventID, event.PageViewID, event.SessionKey = "event-3", "view-3", "session-3"
	event.VisitorKey, event.Time = "visitor-1", now.Add(2*time.Minute)
	if err := client.Del(ctx, store.key("visitor-first", fmt.Sprint(siteID), "visitor-1")).Err(); err != nil {
		t.Fatal(err)
	}
	event.VisitorCreated = now.Add(-time.Hour)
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
	if got, err := client.HGet(ctx, store.key("session", fmt.Sprint(siteID), "session-3"), "visitor_type").Result(); err != nil || got != "old" {
		t.Fatalf("stored returning visitor type=%q err=%v", got, err)
	}
	searchEvent := event
	searchEvent.EventID, searchEvent.PageViewID = "search-event", "search-view"
	searchEvent.SessionKey, searchEvent.VisitorKey = "search-session", "search-visitor"
	searchEvent.Time = now.Add(3 * time.Minute)
	searchEvent.URL, searchEvent.Path = "https://hotstats.test/search-landing", "https://hotstats.test/search-landing"
	searchEvent.SourceType, searchEvent.SourceDomain = "search", "www.baidu.com"
	searchEvent.SearchEngine, searchEvent.SearchKeyword = "百度", "统计"
	if err := store.ApplyPageView(ctx, searchEvent); err != nil {
		t.Fatal(err)
	}
	followEvent := searchEvent
	followEvent.EventID, followEvent.PageViewID = "follow-event", "follow-view"
	followEvent.Time = now.Add(4 * time.Minute)
	followEvent.URL, followEvent.Path = "https://hotstats.test/next", "https://hotstats.test/next"
	followEvent.SourceType, followEvent.SourceDomain = "internal", ""
	followEvent.SearchEngine, followEvent.SearchKeyword = "", ""
	if err := store.ApplyPageView(ctx, followEvent); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 25; index++ {
		noise := followEvent
		noise.EventID = fmt.Sprintf("noise-event-%d", index)
		noise.PageViewID = fmt.Sprintf("noise-view-%d", index)
		noise.SessionKey = fmt.Sprintf("noise-session-%d", index)
		noise.VisitorKey = fmt.Sprintf("noise-visitor-%d", index)
		noise.Time = now.Add(time.Duration(5+index) * time.Minute)
		noise.SourceType, noise.SourceDomain = "direct", ""
		if err := store.ApplyPageView(ctx, noise); err != nil {
			t.Fatal(err)
		}
	}
	recent, total, err := store.ReadRecentSearchSessions(ctx, siteID, now, now.Add(5*time.Minute), "", 10, 0)
	if err != nil || total != 1 || len(recent) != 1 || recent[0].SearchKeyword != "统计" || recent[0].SearchEngine != "百度" {
		t.Fatalf("recent search sessions=%+v total=%d err=%v", recent, total, err)
	}
	if recent[0].EntryPath != "https://hotstats.test/search-landing" {
		t.Fatalf("search entry was overwritten: %+v", recent[0])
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
	long := event
	long.SessionKey, long.VisitorKey = "long-session", "long-visitor"
	for index := 0; index < 25; index++ {
		long.EventID = fmt.Sprintf("long-event-%d", index)
		long.PageViewID = fmt.Sprintf("long-view-%d", index)
		long.Time = now.Add(time.Duration(index) * time.Second)
		if err := store.ApplyPageView(ctx, long); err != nil {
			t.Fatal(err)
		}
	}
	if length, err := client.LLen(ctx, store.key("session-pages", fmt.Sprint(siteID), "long-session")).Result(); err != nil || length != 20 {
		t.Fatalf("session pages length=%d err=%v, want 20", length, err)
	}
}
