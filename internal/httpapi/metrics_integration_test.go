//go:build integration

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	redisrepo "gostat/internal/repository/redis"
)

func TestMetricsDependencyFailures(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	queue, err := redisrepo.Open(ctx, addr, "", 14)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	client := queue.Client()
	if n, err := client.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatal("metrics integration test needs an empty Redis test DB 14")
	}
	handler := (&Server{Store: store, Queue: queue, MetricsToken: "test-metrics"}).Handler()
	scrape := func(ctx context.Context, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil)
		req.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	const auth = "Bearer test-metrics"
	checkUnavailable := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusServiceUnavailable || strings.TrimSpace(w.Body.String()) != "metrics unavailable" {
			t.Fatalf("expected a failed scrape without any samples, status=%d body=%q", w.Code, w.Body.String())
		}
	}
	if w := scrape(ctx, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated scrape: %d", w.Code)
	}
	checkUnavailable(scrape(ctx, auth)) // 消费组不存在。
	if err := client.XGroupCreateMkStream(ctx, redisrepo.StreamName, redisrepo.GroupName, "0").Err(); err != nil {
		t.Fatal(err)
	}
	defer client.Del(ctx, redisrepo.StreamName)
	// 即使源 Stream 正常，死信读取仍可能失败。
	if ok, err := client.SetNX(ctx, redisrepo.DeadLetterStream, "not-a-stream", 0).Result(); err != nil || !ok {
		t.Fatal("could not set up the test dead-letter key")
	}
	defer client.Del(ctx, redisrepo.DeadLetterStream)
	checkUnavailable(scrape(ctx, auth))
	if err := client.Del(ctx, redisrepo.DeadLetterStream).Err(); err != nil {
		t.Fatal(err)
	}
	if err := store.BootstrapAdmin(ctx, "owner", "report-test-password", "Owner"); err != nil {
		t.Fatal(err)
	}
	w := scrape(ctx, auth)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("healthy scrape: status=%d", w.Code)
	}
	for _, sample := range []string{"gostat_stream_len 0", "gostat_stream_pending 0", "gostat_stream_dead 0", "gostat_users 1", "gostat_sites 1",
		"# TYPE gostat_stream_oldest_age_seconds gauge", "gostat_stream_oldest_age_seconds 0"} {
		if !strings.Contains(w.Body.String(), "\n"+sample+"\n") {
			t.Errorf("missing sample %q", sample)
		}
	}
	t.Run("oldest age", func(t *testing.T) {
		checkStreamOldestAge(t, client, func() *httptest.ResponseRecorder { return scrape(t.Context(), auth) })
	})
	client.AddHook(metricsAgeFault{})
	checkUnavailable(scrape(context.WithValue(ctx, metricsAgeFault{}, true), auth))
	// Redis 读取均成功，但 SQL 连接池耗尽时仍无法提供指标抓取结果。
	store.DB().SetMaxOpenConns(1)
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	outer, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	checkUnavailable(scrape(outer, auth))
	if outer.Err() != nil {
		t.Fatal("metrics relied on the caller deadline")
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	checkUnavailable(scrape(ctx, auth))
}

func checkStreamOldestAge(t *testing.T, client *redis.Client, scrape func() *httptest.ResponseRecorder) {
	t.Helper()
	ctx := t.Context()
	nowMillis := func() int64 {
		t.Helper()
		now, err := client.Time(ctx).Result()
		if err != nil {
			t.Fatal(err)
		}
		return now.UnixMilli()
	}
	const privateEvent, privateIP = "private-metrics-test-event", "192.0.2.63"
	var ids []string
	add := func(stream string, ms int64) string {
		t.Helper()
		id, err := client.XAdd(ctx, &redis.XAddArgs{Stream: stream, ID: strconv.FormatInt(ms, 10) + "-7",
			Values: map[string]any{"event_id": privateEvent, "ip_address": privateIP, "time": "2000-01-01T00:00:00Z"}}).Result()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		return id
	}
	check := func(state string, oldestMS int64) {
		t.Helper()
		before := nowMillis()
		w := scrape()
		after := nowMillis()
		body := w.Body.String()
		for _, marker := range append([]string{privateEvent, privateIP, "2000-01-01"}, ids...) {
			if strings.Contains(body, marker) {
				t.Fatalf("%s: scrape exposed stream data", state)
			}
		}
		_, rest, found := strings.Cut(body, "\ngostat_stream_oldest_age_seconds ")
		value, _, _ := strings.Cut(rest, "\n")
		seconds, err := strconv.ParseFloat(value, 64)
		var minAge, maxAge float64
		if oldestMS != 0 {
			minAge = float64(max(0, before-oldestMS)) / 1000
			maxAge = float64(max(0, after-oldestMS)) / 1000
		}
		if w.Code != http.StatusOK || !found || err != nil || !(seconds >= minAge && seconds <= maxAge) {
			t.Fatalf("%s: status=%d age=%q, want [%g,%g] seconds", state, w.Code, value, minAge, maxAge)
		}
	}
	now := nowMillis()
	firstMS, secondMS := now-90_000, now-15_000
	add(redisrepo.DeadLetterStream, now-600_000)
	first := add(redisrepo.StreamName, firstMS)
	second := add(redisrepo.StreamName, secondMS)
	check("unread", firstMS)
	_, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: redisrepo.GroupName, Consumer: "metrics-test",
		Streams: []string{redisrepo.StreamName, ">"}, Count: 1, Block: -1,
	}).Result()
	if err != nil {
		t.Fatal(err)
	}
	check("pending and unread", firstMS)
	if err := client.XAck(ctx, redisrepo.StreamName, redisrepo.GroupName, first).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.XDel(ctx, redisrepo.StreamName, first).Err(); err != nil {
		t.Fatal(err)
	}
	check("oldest released", secondMS)
	if err := client.XDel(ctx, redisrepo.StreamName, second).Err(); err != nil {
		t.Fatal(err)
	}
	check("drained with dead letters", 0)
	future := now + time.Hour.Milliseconds()
	add(redisrepo.StreamName, future)
	check("clock behind stream ID", future)
}

// 仅让指标流程中的队列年龄读取失败，不修改 Redis ACL。
type metricsAgeFault struct{}

func (metricsAgeFault) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (metricsAgeFault) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (metricsAgeFault) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if ctx.Value(metricsAgeFault{}) == true && len(cmds) >= 4 {
			for _, cmd := range cmds {
				if cmd.Name() == "eval_ro" {
					cmd.Args()[1] = "return redis.error_reply('private-metrics-test-error')"
				}
			}
		}
		return next(ctx, cmds)
	}
}
