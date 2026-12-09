//go:build integration

package hotstats

import (
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestSpiderIndexUpgradeAndBounds(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	ctx := t.Context()
	c := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	defer c.Close()
	s := New(c, Options{Prefix: "gostat:test:" + rand.Text()})
	defer func() {
		keys, err := c.Keys(ctx, s.prefix+":*").Result()
		if err != nil {
			t.Error(err)
		} else if len(keys) > 0 {
			if err := c.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
	}()
	now := time.Now().UTC()
	day := now.Truncate(24 * time.Hour)
	old := day.AddDate(0, 0, -1)
	legacy := s.key("spider-index", "1")
	key := s.key("spider", "1", old.Format(time.DateOnly), "abcdef")
	if err := c.HSet(ctx, key, "bucket_date", old.Format(time.DateOnly), "browser", "Old", "crawls", 3, "first_at", old.Format(time.RFC3339Nano), "last_at", old.Format(time.RFC3339Nano)).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.PExpire(ctx, key, 3*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	entries := []any{key}
	for i := range 2 * spiderLegacyBatch {
		entries = append(entries, s.key("spider", "1", "2000-01-02", fmt.Sprintf("%x", i)))
	}
	if err := c.SAdd(ctx, legacy, entries...).Err(); err != nil {
		t.Fatal(err)
	}
	for _, left := range []int64{65, 1} {
		if _, err := s.ReadSpider(ctx, 1, old, day); err == nil {
			t.Fatal("partially migrated legacy index reported complete")
		}
		if got := c.SCard(ctx, legacy).Val(); got != left {
			t.Fatalf("migration remaining=%d, want %d", got, left)
		}
	}
	rows, err := s.ReadSpider(ctx, 1, old, day)
	if err != nil || len(rows) != 1 || rows[0].Crawls != 3 {
		t.Fatalf("legacy upgrade: %+v, %v", rows, err)
	}
	oldIndex := legacy + ":" + old.Format(time.DateOnly)
	before := c.PTTL(ctx, oldIndex).Val()
	if before <= 0 || before > 3*time.Minute {
		t.Fatalf("legacy TTL %v", before)
	}
	// 新日写入不会续期旧日索引。超过类型预算时返回不可用，不截断为成功。
	for i := range spiderDailyIndexLimit + 3 {
		e := Event{SiteID: 1, SiteTimezone: "UTC", EventID: fmt.Sprint(i), Browser: fmt.Sprint(i), Path: "/", Time: now}
		if err := s.ApplySpiderEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.PTTL(ctx, oldIndex).Val(); got <= 0 || got > before {
		t.Fatalf("old day TTL extended: %v -> %v", before, got)
	}
	if c.Exists(ctx, legacy).Val() != 0 {
		t.Fatal("new writes revived legacy index")
	}
	if n := c.ZCard(ctx, legacy+":"+day.Format(time.DateOnly)).Val(); n != spiderDailyIndexLimit+1 {
		t.Fatalf("unbounded daily index: %d", n)
	}
	if _, err := s.ReadSpider(ctx, 1, day, day.AddDate(0, 0, 1)); err == nil {
		t.Fatal("truncated hot index reported complete")
	}
	if _, err := s.ReadSpider(ctx, 1, old, old.AddDate(0, 0, 367)); err == nil {
		t.Fatal("unbounded date scan")
	}
}
