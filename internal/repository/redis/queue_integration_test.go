//go:build integration

package redisrepo

import (
	"context"
	"crypto/rand"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

func testQueue(t *testing.T) *Queue {
	t.Helper()
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	var db int
	if value := os.Getenv("GOSTAT_TEST_REDIS_DB"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			t.Fatal("invalid GOSTAT_TEST_REDIS_DB")
		}
		db = n
	}
	q, err := Open(t.Context(), addr, "", db)
	if err != nil {
		t.Fatal(err)
	}
	q.stream = "gostat:test:" + rand.Text()
	q.dead = "{" + q.stream + "}:dead"
	q.poll = 10 * time.Millisecond
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := q.client.Del(ctx, q.stream, q.dead, q.stream+":dead").Err(); err != nil {
			t.Error(err)
		}
		_ = q.Close()
	})
	return q
}

func mustGroup(t *testing.T, q *Queue) {
	t.Helper()
	if err := q.EnsureGroup(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func mustPublish(t *testing.T, q *Queue, values map[string]any) string {
	t.Helper()
	id, err := q.Publish(t.Context(), values)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCachedSiteFallsBackToMemoryAfterRedisEviction(t *testing.T) {
	q := testQueue(t)
	site := domain.Site{
		ID: 91, Name: "缓存站点", Domain: "cache.example", Timezone: "UTC",
		PublicKey: "cache-fallback-site", AnalyticsEpoch: 3,
	}
	if err := q.PutSite(t.Context(), site); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = q.DeleteSite(context.Background(), site.PublicKey)
	})
	if err := q.client.Del(t.Context(), q.siteKey(site.PublicKey)).Err(); err != nil {
		t.Fatal(err)
	}
	got, err := q.CachedSite(t.Context(), site.PublicKey)
	if err != nil || got.ID != site.ID || got.PublicKey != site.PublicKey {
		t.Fatalf("cached site fallback = %+v err=%v", got, err)
	}
	q.forgetSite(site.PublicKey)
	if _, err := q.CachedSite(t.Context(), site.PublicKey); !errors.Is(err, redis.Nil) {
		t.Fatalf("expected Redis miss after forgetting memory fallback, got %v", err)
	}
}

func TestCollectorDoesNotReuseChangedOrRevokedDirectoryFromMemory(t *testing.T) {
	writer, collector := testQueue(t), testQueue(t)
	ctx := t.Context()
	site := domain.Site{ID: time.Now().UnixNano(), PublicKey: rand.Text(), Timezone: "UTC"}
	id := strconv.FormatInt(site.ID, 10)
	t.Cleanup(func() {
		_ = writer.DeleteSite(context.Background(), site.PublicKey)
		_ = writer.client.Del(context.Background(), "gostat:site-epoch:"+id, "gostat:site-block:"+id).Err()
	})
	for _, change := range []string{"update", "revoke", "clear"} {
		if err := writer.PutSite(ctx, site); err != nil {
			t.Fatal(err)
		}
		if _, err := collector.CachedSite(ctx, site.PublicKey); err != nil {
			t.Fatal(err)
		}
		switch change {
		case "update":
			site.Timezone = "Asia/Shanghai"
			if err := writer.PutSite(ctx, site); err != nil {
				t.Fatal(err)
			}
			if err := writer.client.Del(ctx, writer.siteKey(site.PublicKey)).Err(); err != nil {
				t.Fatal(err)
			}
		case "revoke":
			if err := writer.DeleteSite(ctx, site.PublicKey); err != nil {
				t.Fatal(err)
			}
		case "clear":
			if err := writer.PurgeSite(ctx, site.PublicKey, site.ID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := collector.CachedSite(ctx, site.PublicKey); !errors.Is(err, redis.Nil) {
			t.Fatalf("%s: 另一采集进程不应沿用旧站点配置，err=%v", change, err)
		}
	}
}

func TestRuntimeStatsReportsRedisMemoryPolicy(t *testing.T) {
	q := testQueue(t)
	stats, err := q.RuntimeStats(t.Context())
	if err != nil || stats.MaxMemoryPolicy == "" || stats.UsedMemory <= 0 {
		t.Fatalf("runtime stats = %+v err=%v", stats, err)
	}
	configured, err := q.client.ConfigGet(t.Context(), "maxmemory-policy").Result()
	if err != nil || stats.MaxMemoryPolicy != fmt.Sprint(configured["maxmemory-policy"]) {
		t.Fatalf("policy = %q configured=%v err=%v", stats.MaxMemoryPolicy, configured, err)
	}
}

func TestNormalizeTTLsUpdatesExistingKeysAndMigratesLegacyVisitors(t *testing.T) {
	q := testQueue(t)
	legacy := "gostat:visitor:2:legacy-visitor"
	newKey := "gostat:visitor-first:2:legacy-visitor"
	aggregate := "gostat:agg:day:2:" + time.Now().UTC().AddDate(0, 0, -3).Format(time.DateOnly)
	t.Cleanup(func() {
		_ = q.client.Del(context.Background(), legacy, newKey, aggregate).Err()
	})
	if err := q.client.HSet(t.Context(), legacy, "first_seen", "2026-12-01T00:00:00Z").Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.client.Expire(t.Context(), legacy, 72*time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.client.HSet(t.Context(), aggregate, "pv", 1).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.client.Expire(t.Context(), aggregate, 72*time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.NormalizeTTLs(t.Context(), TTLPolicy{
		DetailTTL: 24 * time.Hour, AggregateTTL: 6 * time.Hour, DedupeTTL: time.Hour,
	}); err != nil {
		t.Fatal(err)
	}
	if typ, err := q.client.Type(t.Context(), newKey).Result(); err != nil || typ != "string" {
		t.Fatalf("migrated visitor type=%q err=%v", typ, err)
	}
	if exists, err := q.client.Exists(t.Context(), legacy).Result(); err != nil || exists != 0 {
		t.Fatalf("legacy visitor remains exists=%d err=%v", exists, err)
	}
	ttl, err := q.client.TTL(t.Context(), aggregate).Result()
	if err != nil || ttl > 6*time.Hour || ttl <= 0 {
		t.Fatalf("aggregate TTL=%s err=%v", ttl, err)
	}
}

func take(t *testing.T, q *Queue, owner string, n int) []redis.XMessage {
	t.Helper()
	streams, err := q.client.XReadGroup(t.Context(), &redis.XReadGroupArgs{
		Group: GroupName, Consumer: owner, Streams: []string{q.stream, ">"}, Count: int64(n), Block: -1,
	}).Result()
	if err != nil || len(streams) != 1 || len(streams[0].Messages) != n {
		t.Fatalf("read %d messages: %v (%v)", n, streams, err)
	}
	return streams[0].Messages
}

func pending(t *testing.T, q *Queue, id string) redis.XPendingExt {
	t.Helper()
	p, err := q.client.XPendingExt(t.Context(), &redis.XPendingExtArgs{
		Stream: q.stream, Group: GroupName, Start: id, End: id, Count: 1,
	}).Result()
	if err != nil || len(p) != 1 {
		t.Fatalf("expected pending %s, got %v (%v)", id, p, err)
	}
	return p[0]
}

func age(t *testing.T, q *Queue, id string) {
	t.Helper()
	setIdle(t, q, id, time.Hour)
}

func setIdle(t *testing.T, q *Queue, id string, idle time.Duration) {
	t.Helper()
	p := pending(t, q, id)
	if err := q.client.Do(t.Context(), "XCLAIM", q.stream, GroupName, p.Consumer, 0, id, "IDLE", idle.Milliseconds(), "JUSTID").Err(); err != nil {
		t.Fatal(err)
	}
}

func assertLengths(t *testing.T, q *Queue, length, outstanding int64) {
	t.Helper()
	n, err := q.client.XLen(t.Context(), q.stream).Result()
	if err != nil || n != length {
		t.Fatalf("stream length = %d, want %d (%v)", n, length, err)
	}
	p, err := q.client.XPending(t.Context(), q.stream, GroupName).Result()
	if err != nil || p.Count != outstanding {
		t.Fatalf("pending = %v, want %d (%v)", p, outstanding, err)
	}
}

func runConsumer(t *testing.T, q *Queue, name string, fn handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- q.Consume(ctx, name, fn) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("consumer stopped: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("consumer failed to stop")
		}
	})
}

func waitUntil(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for queue state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestQueueConcurrentBackpressureAndRelease(t *testing.T) {
	q := testQueue(t)
	q.limit = 8
	mustGroup(t, q)
	values := map[string]any{"event_id": "test-id"}
	id := mustPublish(t, q, values)
	msg := take(t, q, "busy", 1)[0]
	type result struct {
		id  string
		err error
	}
	const writers = 40
	start, results := make(chan struct{}), make(chan result, writers)
	for range writers {
		go func() {
			<-start
			id, err := q.Publish(t.Context(), values)
			results <- result{id, err}
		}()
	}
	close(start)
	want := []string{id}
	for range writers {
		r := <-results
		switch {
		case r.err == nil:
			want = append(want, r.id)
		case !errors.Is(r.err, ErrQueueFull):
			t.Fatal(r.err)
		}
	}
	if len(want) != q.limit {
		t.Fatalf("accepted %d, want %d", len(want), q.limit)
	}
	assertLengths(t, q, int64(q.limit), 1)
	entries, err := q.client.XRange(t.Context(), q.stream, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(entries))
	for i, entry := range entries {
		got[i] = entry.ID
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("admitted entries %v, retained %v", want, got)
	}
	if err := q.handle(t.Context(), "busy", 1, 0, msg, func(context.Context, redis.XMessage) error { return nil }); err != nil {
		t.Fatal(err)
	}
	assertLengths(t, q, int64(q.limit-1), 0)
	mustPublish(t, q, values)
	if _, err := q.Publish(t.Context(), values); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("capacity after refill: %v", err)
	}
}

func TestQueueUpgradeKeepsPendingAndUnread(t *testing.T) {
	q := testQueue(t)
	ctx := t.Context()
	if err := q.client.XGroupCreateMkStream(ctx, q.stream, GroupName, "0").Err(); err != nil {
		t.Fatal(err)
	}
	const count = 263
	values := map[string]any{"event_id": "legacy"}
	for range count {
		mustPublish(t, q, values)
	}
	msgs := take(t, q, "legacy", count-1)
	acks := make([]string, 0, len(msgs))
	for i, msg := range msgs {
		if i != 0 && i != 130 {
			acks = append(acks, msg.ID)
		}
	}
	if err := q.client.XAck(ctx, q.stream, GroupName, acks...).Err(); err != nil {
		t.Fatal(err)
	}
	last, err := q.client.XRevRangeN(ctx, q.stream, "+", "-", 1).Result()
	if err != nil {
		t.Fatal(err)
	}
	oldDead, err := q.client.XAdd(ctx, &redis.XAddArgs{Stream: q.stream + ":dead", Values: values}).Result()
	if err != nil {
		t.Fatal(err)
	}
	q.limit = 4
	mustGroup(t, q)
	for {
		more, err := q.cleanAcknowledged(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	assertLengths(t, q, 3, 2)
	if pending(t, q, msgs[0].ID).Consumer != "legacy" || pending(t, q, msgs[130].ID).Consumer != "legacy" {
		t.Fatal("ownership changed during legacy cleanup")
	}
	if got := take(t, q, "new", 1)[0].ID; got != last[0].ID {
		t.Fatalf("unread ID = %s, want %s", got, last[0].ID)
	}
	mustPublish(t, q, values)
	dlq, err := q.client.XRange(ctx, q.dead, "-", "+").Result()
	if err != nil || len(dlq) != 1 || dlq[0].ID != oldDead {
		t.Fatalf("legacy DLQ not preserved: %v (%v)", dlq, err)
	}
}

func TestQueueCrashReclaimPastBusyPage(t *testing.T) {
	q := testQueue(t)
	mustGroup(t, q)
	values := map[string]any{"event_id": "crash-test"}
	for range scanCount + 1 {
		mustPublish(t, q, values)
	}
	const owner = "work/0/shared"
	batch := take(t, q, owner, scanCount+1)
	last := batch[scanCount]
	age(t, q, last.ID)
	started, release := make(chan string, 1), make(chan struct{})
	runConsumer(t, q, "shared", func(ctx context.Context, msg redis.XMessage) error {
		started <- msg.ID
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	})
	select {
	case id := <-started:
		if id != last.ID {
			t.Fatalf("claimed active message %s", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ready entry behind busy PEL page was starved")
	}
	for _, stale := range []error{nil, driver.ErrBadConn} {
		if err := q.handle(t.Context(), owner, 1, 0, last, func(context.Context, redis.XMessage) error { return stale }); err != nil {
			t.Fatal(err)
		}
	}
	if p := pending(t, q, last.ID); p.Consumer != owner || p.RetryCount != 2 {
		t.Fatalf("stale completion changed newer claim: %+v", p)
	}
	close(release)
	waitUntil(t, func() bool { return q.client.XLen(t.Context(), q.stream).Val() == scanCount })
	assertLengths(t, q, scanCount, scanCount)
}

func TestQueueTemporaryStoreFailureRecovers(t *testing.T) {
	q := testQueue(t)
	q.backoff = 45 * time.Millisecond
	// 在消费组创建前发布消息，模拟 Redis 丢失消费组状态后的情况。
	id := mustPublish(t, q, map[string]any{"event_id": "store-recovery"})
	type call struct {
		id string
		at time.Time
	}
	calls := make(chan call, MaxDeliveries+1)
	n := 0
	runConsumer(t, q, "restarted", func(_ context.Context, msg redis.XMessage) error {
		calls <- call{msg.ID, time.Now()}
		n++
		if n <= 2 {
			return driver.ErrBadConn
		}
		return nil
	})
	var last time.Time
	for i := range 3 {
		select {
		case c := <-calls:
			if c.id != id {
				t.Fatalf("attempt %d replaced %s with %s", i+1, id, c.id)
			}
			if i > 0 && c.at.Sub(last) < time.Duration(i)*q.backoff-time.Millisecond {
				t.Fatalf("retry %d after %v", i, c.at.Sub(last))
			}
			last = c.at
		case <-time.After(5 * time.Second):
			t.Fatal("store recovery not retried")
		}
	}
	waitUntil(t, func() bool { return q.client.XLen(t.Context(), q.stream).Val() == 0 })
	assertLengths(t, q, 0, 0)
	if count, err := q.client.XLen(t.Context(), q.dead).Result(); err != nil || count != 0 {
		t.Fatalf("unexpected dead letters: %d (%v)", count, err)
	}
}

func TestQueueFirstMissingPageRetriesOnNextSweep(t *testing.T) {
	q := testQueue(t)
	mustGroup(t, q)
	ctx := t.Context()
	leave := map[string]any{"event_name": "page_leave"}
	early := mustPublish(t, q, leave)
	orphan := mustPublish(t, q, leave)
	dbDown := mustPublish(t, q, leave)
	view := mustPublish(t, q, map[string]any{"event_name": "page_view"})
	calls := make(map[string]int)
	handle := func(_ context.Context, msg redis.XMessage) error {
		calls[msg.ID]++
		switch {
		case msg.ID == orphan, msg.ID == early && calls[view] == 0:
			return domain.ErrPageViewPending
		case msg.ID == dbDown && calls[dbDown] == 1:
			return driver.ErrBadConn
		}
		return nil
	}
	if err := q.readNew(ctx, "first", -1, handle); err != nil {
		t.Fatal(err)
	}
	assertLengths(t, q, 3, 3)
	if calls[view] != 1 {
		t.Fatal("the later view was not processed")
	}
	for _, id := range []string{early, orphan, dbDown} {
		setIdle(t, q, id, 150*time.Millisecond)
	}
	sweep := func() {
		t.Helper()
		if err := q.reclaim(ctx, "replacement", &pendingSweep{}, handle); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	assertLengths(t, q, 2, 2)
	if calls[early] != 2 || calls[orphan] != 2 || calls[dbDown] != 1 {
		t.Fatalf("short retry calls: merged=%d orphan=%d db=%d", calls[early], calls[orphan], calls[dbDown])
	}
	// 数据库错误等待一次常规退避即可；两次失败的离开事件需要两次退避。
	for _, id := range []string{orphan, dbDown} {
		setIdle(t, q, id, q.backoff+time.Second)
	}
	sweep()
	assertLengths(t, q, 1, 1)
	if calls[orphan] != 2 || calls[dbDown] != 2 {
		t.Fatalf("normal retry calls: orphan=%d db=%d", calls[orphan], calls[dbDown])
	}
	for range MaxDeliveries - 2 {
		age(t, q, orphan)
		sweep()
	}
	assertLengths(t, q, 0, 0)
	dead, err := q.client.XRange(ctx, q.dead, "-", "+").Result()
	if err != nil || len(dead) != 1 || calls[orphan] != MaxDeliveries || dead[0].Values["_source_id"] != orphan || dead[0].Values["_attempts"] != strconv.Itoa(MaxDeliveries) {
		t.Fatalf("orphan made %d calls, dead letters=%v (%v)", calls[orphan], dead, err)
	}
	if dead[0].Values["_error_code"] != "page_view_missing" {
		t.Fatalf("orphan dead letter reason = %v", dead[0].Values["_error_code"])
	}
}

func TestQueueDeadLetterFailureKeepsOriginal(t *testing.T) {
	for _, tc := range []struct {
		mode, wantCode string
		lastErr        error
	}{
		{"wrongtype", "processing_timeout", context.DeadlineExceeded},
		{"full", "page_view_missing", domain.ErrPageViewPending},
		{"xadd", "processing_failed", driver.ErrBadConn},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			q := testQueue(t)
			q.deadLimit = 1
			mustGroup(t, q)
			ctx := t.Context()
			var occupied string
			var err error
			switch tc.mode {
			case "wrongtype":
				err = q.client.Set(ctx, q.dead, "test-fault", 0).Err()
			case "full":
				occupied, err = q.client.XAdd(ctx, &redis.XAddArgs{Stream: q.dead, Values: map[string]any{"event_id": "prior"}}).Result()
			case "xadd":
				q.deadLimit = 2
				_, err = q.client.XAdd(ctx, &redis.XAddArgs{
					Stream: q.dead, ID: "18446744073709551615-18446744073709551615", Values: map[string]any{"event_id": "last-id"},
				}).Result()
			}
			if err != nil {
				t.Fatal(err)
			}
			id := mustPublish(t, q, map[string]any{"event_id": "bad-event", "ip_address": "192.0.2.19", "_error": "old-private-marker"})
			calls := 0
			fail := func(context.Context, redis.XMessage) error {
				calls++
				if calls == MaxDeliveries {
					return fmt.Errorf("private-test-marker: %w", tc.lastErr)
				}
				return errors.New("driver: private-test-marker")
			}
			if err := q.readNew(ctx, "worker", -1, fail); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= MaxDeliveries; i++ {
				assertLengths(t, q, 1, 1)
				got := pending(t, q, id).Consumer
				if failures, waiting := ownerState(got); failures != i || !waiting {
					t.Fatalf("delivery %d parked as %q", i, got)
				}
				if calls != i {
					t.Fatalf("%d store calls, want %d", calls, i)
				}
				age(t, q, id)
				err := q.reclaim(ctx, "replacement", &pendingSweep{}, fail)
				if i < MaxDeliveries-1 && err != nil {
					t.Fatal(err)
				}
				if i >= MaxDeliveries-1 {
					prefix := map[string]string{"full": "DLQFULL", "wrongtype": "WRONGTYPE", "xadd": "The stream has exhausted"}[tc.mode]
					if !redis.HasErrorPrefix(err, prefix) {
						t.Fatalf("expected %s failure, got %v", tc.mode, err)
					}
				}
			}
			assertLengths(t, q, 1, 1)
			if tc.mode != "full" {
				err = q.client.Del(ctx, q.dead).Err()
			} else {
				if old, err := q.client.XRange(ctx, q.dead, "-", "+").Result(); err != nil || len(old) != 1 || old[0].ID != occupied {
					t.Fatalf("existing dead letter lost: %v (%v)", old, err)
				}
				err = q.client.XDel(ctx, q.dead, occupied).Err()
			}
			if err != nil {
				t.Fatal(err)
			}
			restarted, err := Open(ctx, q.client.Options().Addr, "", q.client.Options().DB)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = restarted.Close() })
			restarted.stream, restarted.dead, restarted.deadLimit = q.stream, q.dead, q.deadLimit
			mustGroup(t, restarted)
			age(t, q, id)
			if err := restarted.reclaim(ctx, "recovered", &pendingSweep{}, fail); err != nil {
				t.Fatal(err)
			}
			assertLengths(t, q, 0, 0)
			entries, err := q.client.XRange(ctx, q.dead, "-", "+").Result()
			if err != nil || len(entries) != 1 || calls != MaxDeliveries {
				t.Fatalf("dead letters = %v, calls = %d (%v)", entries, calls, err)
			}
			v := entries[0].Values
			if v["_error_code"] != tc.wantCode {
				t.Errorf("after recovery: _error_code = %v, want %s", v["_error_code"], tc.wantCode)
			}
			if v["_attempts"] != strconv.Itoa(MaxDeliveries) || v["_error"] != "processing_failed" || v["_source_id"] != id || v["event_id"] != "bad-event" || v["ip_address"] != nil {
				t.Fatalf("incorrect dead letter: %v", v)
			}
		})
	}
}

func TestQueueFullDeadLetterStreamAllowsNewDeliveries(t *testing.T) {
	q := testQueue(t)
	q.deadLimit = 1
	mustGroup(t, q)
	ctx := t.Context()
	if err := q.client.XAdd(ctx, &redis.XAddArgs{Stream: q.dead, Values: map[string]any{"event_id": "prior"}}).Err(); err != nil {
		t.Fatal(err)
	}
	const backlog = 2 * readCount
	for range backlog {
		mustPublish(t, q, map[string]any{"event_id": "poison"})
	}
	// 前一个工作器已处理失败四次，这批消息现在都应重试。
	for _, msg := range take(t, q, "retry/"+strconv.Itoa(MaxDeliveries-1), backlog) {
		age(t, q, msg.ID)
	}
	good := mustPublish(t, q, map[string]any{"event_id": "healthy"})
	beforeGood := make(chan int, 1)
	retries := 0
	runConsumer(t, q, "replacement", func(_ context.Context, msg redis.XMessage) error {
		if msg.ID == good {
			beforeGood <- retries
			return nil
		}
		retries++
		return driver.ErrBadConn
	})
	select {
	case n := <-beforeGood:
		if n > readCount {
			t.Fatalf("processed %d failing retries before the unread event, want at most one batch (%d)", n, readCount)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unread event stalled behind full dead-letter stream")
	}
	waitUntil(t, func() bool { return q.client.XLen(ctx, q.stream).Val() == backlog })
	assertLengths(t, q, backlog, backlog)
}

func TestQueueLegacyAttemptsAndDeadLetterReplay(t *testing.T) {
	q := testQueue(t)
	mustGroup(t, q)
	ctx := t.Context()
	mustPublish(t, q, map[string]any{"event_id": "legacy", "_attempts": strconv.Itoa(MaxDeliveries - 1)})
	calls := 0
	if err := q.readNew(ctx, "worker", -1, func(context.Context, redis.XMessage) error {
		calls++
		return driver.ErrBadConn
	}); err != nil {
		t.Fatal(err)
	}
	dead, err := q.client.XRange(ctx, q.dead, "-", "+").Result()
	if err != nil || len(dead) != 1 || calls != 1 {
		t.Fatalf("legacy retry did not exhaust its original budget: %d calls, %v (%v)", calls, dead, err)
	}
	mustPublish(t, q, dead[0].Values)
	if err := q.readNew(ctx, "worker", -1, func(context.Context, redis.XMessage) error {
		calls++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.client.XLen(ctx, q.dead).Result(); err != nil || n != 1 || calls != 2 {
		t.Fatalf("redriven event: %d store calls, %d dead letters (%v)", calls, n, err)
	}
	assertLengths(t, q, 0, 0)
}

func TestEnsureGroupPrunesOnlyObsoleteRobotLeaves(t *testing.T) {
	q := testQueue(t)
	entries := []map[string]any{
		{"event_id": "robot-leave", "event_name": "page_leave", "is_robot": "true", "_error_code": "page_view_missing"},
		{"event_id": "human-leave", "event_name": "page_leave", "is_robot": "false", "_error_code": "page_view_missing"},
		{"event_id": "robot-other-error", "event_name": "page_leave", "is_robot": "true", "_error_code": "processing_failed"},
		{"event_id": "robot-view", "event_name": "page_view", "is_robot": "true", "_error_code": "page_view_missing"},
	}
	for _, values := range entries {
		if err := q.client.XAdd(t.Context(), &redis.XAddArgs{Stream: q.dead, Values: values}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	mustGroup(t, q)
	remaining, err := q.client.XRange(t.Context(), q.dead, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 3 {
		t.Fatalf("remaining dead letters = %d, want 3", len(remaining))
	}
	for _, entry := range remaining {
		if entry.Values["event_id"] == "robot-leave" {
			t.Fatal("obsolete robot page leave was not removed")
		}
	}
}

func TestDeadLetterRetentionTrimsOnlyExpiredEntries(t *testing.T) {
	q := testQueue(t)
	now := time.Now().UTC()
	expiredID := fmt.Sprintf("%d-0", now.Add(-time.Duration(DeadLetterRetentionDays+1)*24*time.Hour).UnixMilli())
	retainedID := fmt.Sprintf("%d-0", now.Add(-24*time.Hour).UnixMilli())
	for _, entry := range []struct{ id, eventID string }{{expiredID, "expired"}, {retainedID, "retained"}} {
		if err := q.client.XAdd(t.Context(), &redis.XAddArgs{
			Stream: q.dead,
			ID:     entry.id,
			Values: map[string]any{"event_id": entry.eventID},
		}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.trimDeadLetters(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	entries, err := q.client.XRange(t.Context(), q.dead, "-", "+").Result()
	if err != nil || len(entries) != 1 || entries[0].Values["event_id"] != "retained" {
		t.Fatalf("retained dead letters = %v (%v)", entries, err)
	}
}
