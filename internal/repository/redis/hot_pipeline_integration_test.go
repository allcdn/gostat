//go:build integration

package redisrepo

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/hotstats"
	"gostat/internal/ingest"
	"gostat/internal/worker"
)

func TestPurgeSiteOnlyRemovesOwnedKeys(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	site := domain.Site{ID: time.Now().UnixMicro(), PublicKey: rand.Text()}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	target := fmt.Sprintf("gostat:session:%d:visitor", site.ID)
	other := fmt.Sprintf("gostat:session:%d:tab:%d:visitor", site.ID+1, site.ID)
	spiderIndex := fmt.Sprintf("gostat:spider-index:%d", site.ID)
	dirty := "gostat:dirty:" + rand.Text()
	t.Cleanup(func() {
		_ = q.client.Del(context.Background(), target, other, spiderIndex, dirty, fmt.Sprintf("gostat:site-block:%d", site.ID)).Err()
	})
	if err := q.client.MSet(ctx, target, "own", other, "other", spiderIndex, "own").Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.client.SAdd(ctx, dirty, target, other).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.PurgeSite(ctx, site.PublicKey, site.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := q.client.Exists(ctx, target, spiderIndex).Result(); err != nil || n != 0 {
		t.Errorf("target keys remaining = %d, %v", n, err)
	}
	if v, err := q.client.Get(ctx, other).Result(); err != nil || v != "other" {
		t.Errorf("other site session = %q, %v", v, err)
	}
	if m, err := q.client.SMembers(ctx, dirty).Result(); err != nil || len(m) != 1 || m[0] != other {
		t.Errorf("dirty members after purge = %v, %v", m, err)
	}
	if _, err := q.CachedSite(ctx, site.PublicKey); !errors.Is(err, redis.Nil) {
		t.Errorf("purged site resolved through cache, err=%v", err)
	}
}

func TestQueueHotLeaveWaitsForView(t *testing.T) {
	q := testQueue(t)
	mustGroup(t, q)
	ctx := t.Context()
	site := domain.Site{ID: time.Now().UnixMicro(), Timezone: "UTC", PublicKey: rand.Text()}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.PurgeSite(context.Background(), site.PublicKey, site.ID) })
	handle := (worker.Consumer{Hot: hotstats.New(q.Client(), hotstats.Options{})}).Handle
	process := ingest.Processor{HMACSecret: []byte("test")}
	for _, kind := range []string{"page_leave", "page_view"} {
		e, err := process.Normalize(domain.Event{EventName: kind, EventID: kind, PageViewID: "one", SessionID: "session", VisitorID: "visitor", URL: "https://audit.test/page", IP: "192.0.2.1", DurationMS: 37}, site)
		if err != nil {
			t.Fatal(err)
		}
		id := mustPublish(t, q, e.IngestMessage())
		if err := q.readNew(ctx, "audit", -1, handle); err != nil {
			t.Fatal(err)
		}
		assertLengths(t, q, 1, 1)
		if kind == "page_leave" {
			age(t, q, id)
		}
	}
	if err := q.reclaim(ctx, "new-worker", &pendingSweep{}, handle); err != nil {
		t.Fatal(err)
	}
	assertLengths(t, q, 0, 0)
	if d, err := q.client.HGet(ctx, fmt.Sprintf("gostat:session:%d:session", site.ID), "duration_ms").Int(); err != nil || d != 37 {
		t.Fatalf("reclaimed duration=%d err=%v", d, err)
	}
}

func TestRestartNormalizesOnlyExcessTTL(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	site := domain.Site{ID: time.Now().UnixMicro(), Timezone: "Asia/Shanghai", PublicKey: rand.Text()}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.PurgeSite(context.Background(), site.PublicKey, site.ID) })
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	// 明天的桶模拟午夜前后工作器与启动扫描交错，也让测试不依赖运行时刻。
	at := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
	hot := hotstats.New(q.client, hotstats.Options{})
	for i, bucket := range []time.Time{now, at} {
		id := strconv.Itoa(i)
		err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: site.ID, SiteTimezone: site.Timezone, Time: bucket, EventID: id,
			PageViewID: id, SessionKey: id, VisitorKey: id, IPHash: "test", IPAddress: "192.0.2.1"})
		if err != nil {
			t.Fatal(err)
		}
	}
	id := strconv.FormatInt(site.ID, 10)
	soon := []string{"gostat:session:" + id + ":0", "gostat:event:" + id + ":0", "gostat:page-owner:" + id + ":0", "gostat:session-active:" + id + ":0"}
	for _, key := range soon {
		if ok, err := q.client.Expire(ctx, key, 20*time.Second).Result(); err != nil || !ok {
			t.Fatalf("set near expiry = %v, %v", ok, err)
		}
	}
	legacy := "gostat:visitor:" + id + ":short"
	if err := q.client.HSet(ctx, legacy, "first_seen", now.UTC().Format(time.RFC3339Nano)).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.client.Expire(ctx, legacy, 20*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	noExpiry := "gostat:leave:" + id + ":legacy"
	if err := q.client.Set(ctx, noExpiry, "1", 0).Err(); err != nil {
		t.Fatal(err)
	}
	orphan := "gostat:dirty:processing:" + rand.Text()
	if err := q.client.SAdd(ctx, orphan, "gostat:agg:day:"+id+":"+now.Format(time.DateOnly)).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = q.client.Del(context.Background(), orphan).Err()
		_ = q.client.ZRem(context.Background(), "gostat:dirty:index", orphan).Err()
	})
	var buckets []string
	for _, bucket := range []time.Time{now, at} {
		day := bucket.Format(time.DateOnly)
		buckets = append(buckets, "gostat:agg:day:"+id+":"+day, "gostat:hll:"+id+":"+day+":v:site")
	}
	before := make(map[string]time.Duration)
	for _, key := range buckets {
		before[key], err = q.client.PTTL(ctx, key).Result()
		if err != nil {
			t.Fatal(err)
		}
	}
	restarted, err := Open(ctx, q.client.Options().Addr, "", q.client.Options().DB)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err := restarted.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := restarted.NormalizeTTLs(ctx, TTLPolicy{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range append(soon, "gostat:visitor-first:"+id+":short") {
		if ttl, err := q.client.PTTL(ctx, key).Result(); err != nil || ttl <= 0 || ttl > 20*time.Second {
			t.Errorf("near expiry key TTL=%s, %v", ttl, err)
		}
	}
	for _, key := range buckets {
		if ttl, err := q.client.PTTL(ctx, key).Result(); err != nil || ttl > before[key] || ttl < before[key]-2*time.Second {
			t.Errorf("bucket TTL before=%s after=%s, %v", before[key], ttl, err)
		}
	}
	if ttl, err := q.client.TTL(ctx, noExpiry).Result(); err != nil || ttl <= 0 || ttl > time.Hour {
		t.Errorf("previously persistent dedupe TTL=%s, %v", ttl, err)
	}
	if score, err := q.client.ZScore(ctx, "gostat:dirty:index", orphan).Result(); err != nil || score != 0 {
		t.Errorf("legacy processing set not recovered: %v", err)
	}
}

func TestHotWorkerHonorsSiteGenerationAfterClear(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	site := domain.Site{ID: time.Now().UnixMicro(), PublicKey: rand.Text(), Timezone: "UTC", AnalyticsEpoch: 3}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.PurgeSite(context.Background(), site.PublicKey, site.ID) })
	handle := (worker.Consumer{Hot: hotstats.New(q.client, hotstats.Options{})}).Handle
	e, err := (ingest.Processor{HMACSecret: []byte("test")}).Normalize(domain.Event{
		EventName: "page_view", EventID: "before", VisitorID: "visitor", SessionID: "session", PageViewID: "before", URL: "https://audit.test/", IP: "192.0.2.1",
	}, site)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(ev domain.Event) {
		t.Helper()
		if err := handle(ctx, redis.XMessage{Values: ev.IngestMessage()}); err != nil {
			t.Fatal(err)
		}
	}
	apply(e)
	if err := q.PurgeSite(ctx, site.PublicKey, site.ID); err != nil {
		t.Fatal(err)
	}
	site.AnalyticsEpoch++
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	fresh := e
	fresh.AnalyticsEpoch, fresh.EventID, fresh.PageViewID = site.AnalyticsEpoch, "fresh", "fresh"
	apply(fresh)
	id := strconv.FormatInt(site.ID, 10)
	day := e.ReceivedAt.Format(time.DateOnly)
	key := "gostat:agg:day:" + id + ":" + day
	if n, err := q.client.HGet(ctx, key, "pv").Int(); err != nil || n != 1 {
		t.Errorf("new epoch PV immediately after directory refresh=%d, %v", n, err)
	}
	if err := q.client.Del(ctx, "gostat:site-block:"+id).Err(); err != nil {
		t.Fatal(err)
	}
	e.EventID, e.PageViewID = "late", "late"
	apply(e)
	if n, err := q.client.Exists(ctx, "gostat:event:"+id+":late").Result(); err != nil || n != 0 {
		t.Errorf("old epoch was applied after block expired: %d, %v", n, err)
	}
	e.EventName, e.PageViewID, e.EventID = "page_leave", "fresh", "stale-leave"
	apply(e)
	e.EventName, e.IsRobot, e.EventID = "page_view", true, "stale-spider"
	apply(e)
	if n, err := q.client.Exists(ctx, "gostat:leave:"+id+":stale-leave", "gostat:spider-event:"+id+":stale-spider").Result(); err != nil || n != 0 {
		t.Errorf("stale leave or spider was applied: %d, %v", n, err)
	}
}
