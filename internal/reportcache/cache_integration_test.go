//go:build integration

package reportcache

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

func TestConcurrentLoadAndRefresh(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	const readers = 12
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1, ContextTimeoutEnabled: true, MinIdleConns: readers})
	defer client.Close()
	ctx := t.Context()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	c := New(client, t.Name()+time.Now().String(), "trend")
	k, _ := c.ReportKey(domain.Site{ID: 14}, 0, "today", "trend", []byte("period"))
	defer c.Purge(context.Background(), 14)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	when := time.Now().UTC()
	v := Value{At: when, Data: json.RawMessage(`{"pv":42}`)}
	load := func(ctx context.Context) (Value, bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return v, true, nil
		case <-ctx.Done():
			return Value{}, false, ctx.Err()
		}
	}
	results := make(chan error, readers)
	statuses := make(chan string, readers)
	for range readers {
		go func() {
			value, status, err := c.Load(ctx, k, when, load)
			statuses <- status
			if err == nil && (!value.At.Equal(when) || string(value.Data) != string(v.Data)) {
				err = errors.New("合并查询丢失统计截止时刻或正文")
			}
			results <- err
		}()
	}
	<-started
	close(release)
	for range readers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		counts := map[string]int{}
		for range readers {
			counts[<-statuses]++
		}
		t.Fatalf("并发冷启动回源 %d 次：%v", calls.Load(), counts)
	}

	v.At = time.Now().Add(-TTL * 3 / 4)
	c.Write(ctx, c.Read(ctx, []Key{k}, when), map[Key]Value{k: v})
	refreshing, finish := make(chan struct{}), make(chan struct{})
	fresh := func(ctx context.Context) (Value, bool, error) {
		close(refreshing)
		select {
		case <-finish:
			return Value{At: time.Now(), Data: json.RawMessage(`{"pv":43}`)}, true, nil
		case <-ctx.Done():
			return Value{}, false, ctx.Err()
		}
	}
	cached, status, err := c.Load(ctx, k, time.Now(), fresh)
	if err != nil || status != Hit || !cached.At.Equal(v.At) {
		t.Fatalf("提前刷新时未保留有效快照：%v，%s", err, status)
	}
	<-refreshing
	next, leader := c.claim(fillKey{k, c.Read(ctx, []Key{k}, time.Now()).fences[k]})
	if leader {
		t.Fatal("后台刷新仍在进行时被重复领取")
	}
	c.Purge(ctx, 14)
	close(finish)
	<-next.done
	if len(c.Read(ctx, []Key{k}, time.Now()).Hits) != 0 {
		t.Fatal("清空期间启动的刷新写回了数据")
	}
	failed := errors.New("数据库查询失败")
	_, status, err = c.Load(ctx, k, time.Now(), func(context.Context) (Value, bool, error) {
		return Value{}, false, failed
	})
	if !errors.Is(err, failed) || status != Bypass || len(c.Read(ctx, []Key{k}, time.Now()).Hits) != 0 {
		t.Fatalf("错误被缓存或错误状态丢失：%v，%s", err, status)
	}
	lookup := c.Read(ctx, []Key{k}, time.Now())
	id := fillKey{k, lookup.fences[k]}
	first, leader := c.claim(id)
	if !leader {
		t.Fatal("前次回源未释放")
	}
	waiter, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_, _, err = c.Load(waiter, k, time.Now(), func(context.Context) (Value, bool, error) {
		t.Fatal("已取消的等待者又发起了查询")
		return Value{}, false, nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待者未按请求截止时间退出：%v", err)
	}
	var retries atomic.Int32
	for range readers {
		go func() {
			_, _, err := c.Load(ctx, k, time.Now(), func(context.Context) (Value, bool, error) {
				retries.Add(1)
				return Value{At: time.Now(), Data: json.RawMessage(`{"pv":44}`)}, true, nil
			})
			results <- err
		}()
	}
	c.finish(id, first, true)
	for range readers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := retries.Load(); got != 1 {
		t.Fatalf("首请求取消后同时回源 %d 次", got)
	}
}

func TestRedisSnapshotLifetimeAndPurgeFence(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	c, ctx := New(client, t.Name(), "trend"), t.Context()
	site := domain.Site{ID: 81, AnalyticsEpoch: 1}
	k := c.Key(site, 3, "today", nil)
	v := c.Key(site, 3, "today", []byte("overview"))
	r, _ := c.ReportKey(site, 3, "today", "trend", []byte("hour"))
	defer client.Del(ctx, k.address, v.address, r.address, k.fence)
	now := time.Now().UTC()
	keys := []Key{k, v, r}
	first := c.Read(ctx, keys, now)
	values := map[Key]Value{k: {At: now.Add(-10 * time.Second), Data: json.RawMessage(`{"pv":1}`)}, v: {At: now, Data: json.RawMessage(`{"pv":2}`)}, r: {At: now, Data: json.RawMessage(`{"pv":3}`)}}
	c.Write(ctx, first, values)
	hit := c.Read(ctx, keys, now)
	if len(hit.Hits) != len(keys) || string(hit.Hits[k].Data) != `{"pv":1}` || !hit.Hits[k].At.Equal(values[k].At) {
		t.Fatalf("未命中原样快照: %v", hit.Hits)
	}
	if ttl := client.PTTL(ctx, k.address).Val(); ttl <= 0 || ttl > TTL-10*time.Second {
		t.Fatalf("缓存有效期被从写入时刻重新延长: %s", ttl)
	}
	if len(c.Read(ctx, keys, now.Add(TTL)).Hits) != 0 || len(c.Read(ctx, keys, now.Add(-time.Minute)).Hits) != 0 {
		t.Fatal("过期或未来快照仍可读")
	}
	c.Purge(ctx, site.ID)
	c.Write(ctx, first, values)
	if client.Exists(ctx, k.address, v.address, r.address).Val() != 0 {
		t.Fatal("清空前已开始的查询回写了已删除的快照")
	}
	fresh := c.Read(ctx, keys, now)
	c.Write(ctx, fresh, values)
	if len(c.Read(ctx, keys, now).Hits) != len(keys) {
		t.Fatal("清空后不能写入新快照")
	}
	if err := client.Set(ctx, k.address, "broken", TTL).Err(); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Read(ctx, keys, now).Hits[k]; ok {
		t.Fatal("损坏的快照不能命中")
	}
}

func TestEvictedFenceCannotRestorePrePurgeSnapshot(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
	c, ctx := New(client, t.Name()), t.Context()
	site := domain.Site{ID: 82}
	k := c.Key(site, 1, "today", nil)
	defer client.Del(ctx, k.address, k.fence)
	now := time.Now().UTC()
	old := c.Read(ctx, []Key{k}, now)
	c.Purge(ctx, site.ID)
	// allkeys-lfu 可以单独淘汰失效标记，数据槽位仍然存在。
	if err := client.Del(ctx, k.fence).Err(); err != nil {
		t.Fatal(err)
	}
	values := map[Key]Value{k: {At: now, Data: json.RawMessage(`{"pv":1}`)}}
	c.Write(ctx, old, values)
	fresh := c.Read(ctx, []Key{k}, now)
	if !fresh.Available() || len(fresh.Hits) != 0 {
		t.Fatal("pre-purge fill survived fence eviction")
	}
	c.Write(ctx, fresh, values)
	if len(c.Read(ctx, []Key{k}, now).Hits) != 1 {
		t.Fatal("a fresh fill could not recover after eviction")
	}
	if err := client.Del(ctx, k.fence).Err(); err != nil {
		t.Fatal(err)
	}
	if len(c.Read(ctx, []Key{k}, now).Hits) != 0 {
		t.Fatal("slot outlived its invalidation marker")
	}
}
