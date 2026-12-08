//go:build integration

package reportcache

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

func TestRedisSnapshotLifetimeAndPurgeFence(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1, ContextTimeoutEnabled: true})
	defer client.Close()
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
