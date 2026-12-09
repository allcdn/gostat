//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/httpapi"
	"gostat/internal/ingest"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
	"gostat/internal/worker"
)

// 使用 -benchtime=Nx 指定精确的页面浏览/离开事件对数量。
// 流量仅通过私有 httptest 监听器传输。Redis DB 13 必须为空。
func BenchmarkCollectionPipeline(b *testing.B) {
	rate, err := strconv.Atoi(os.Getenv("GOSTAT_TEST_PIPELINE_PV_PER_SEC"))
	if err != nil || rate <= 0 {
		b.Skip("set GOSTAT_TEST_PIPELINE_PV_PER_SEC to run the paced pipeline benchmark")
	}
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || !strings.HasSuffix(cfg.DBName, "_test") || os.Getenv("GOSTAT_TEST_REDIS_ADDR") == "" {
		b.Fatal("set isolated GOSTAT_TEST_DB_DSN (database ending in _test) and GOSTAT_TEST_REDIS_ADDR")
	}
	ctx := b.Context()
	store, err := mariadb.Open(ctx, dsn)
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	if err := mariadb.Migrate(ctx, store.DB()); err != nil {
		b.Fatal(err)
	}
	queue, err := redisrepo.Open(ctx, os.Getenv("GOSTAT_TEST_REDIS_ADDR"), "", 13)
	if err != nil {
		b.Fatal(err)
	}
	defer queue.Close()
	if n, err := queue.Client().DBSize(ctx).Result(); err != nil || n != 0 {
		b.Fatal("pipeline benchmark needs an empty Redis test DB 13")
	}
	if err := queue.EnsureGroup(ctx); err != nil {
		b.Fatal(err)
	}
	defer queue.Client().Del(ctx, redisrepo.StreamName, redisrepo.DeadLetterStream)
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		b.Fatal(err)
	}
	key := hex.EncodeToString(token[:])
	res, err := store.DB().ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('pipeline benchmark','pipeline.example','UTC',?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, key)
	if err != nil {
		b.Fatal(err)
	}
	siteID, err := res.LastInsertId()
	if err != nil {
		b.Fatal(err)
	}
	defer cleanPipelineSite(b, store.DB(), siteID)
	site, err := store.SiteByPublicKey(ctx, key)
	if err != nil {
		b.Fatal(err)
	}
	if err := queue.PutSite(ctx, site); err != nil {
		b.Fatal(err)
	}
	server := httptest.NewServer((&httpapi.Server{Store: store, Queue: queue, TrustProxyHeaders: true,
		CollectRatePerMinute: 1000000, Processor: ingest.Processor{HMACSecret: token[:]}}).Handler())
	defer server.Close()
	client := server.Client()
	client.Timeout = 10 * time.Second
	workerCtx, stopWorkers := context.WithCancel(ctx)
	var consumers sync.WaitGroup
	var dbLatency, httpLatency pipelineHistogram
	var dbCalls atomic.Int64
	var missingPage atomic.Int64
	defer func() { stopWorkers(); consumers.Wait() }()
	for id := range 4 {
		consumers.Add(1)
		go func() {
			defer consumers.Done()
			handle := (worker.Consumer{Store: store}).Handle
			_ = queue.Consume(workerCtx, fmt.Sprintf("bench-%d", id), func(ctx context.Context, msg redis.XMessage) error {
				started := time.Now()
				err := handle(ctx, msg)
				dbLatency.observe(started)
				dbCalls.Add(1)
				if errors.Is(err, sql.ErrNoRows) && msg.Values["event_name"] == "page_leave" {
					missingPage.Add(1)
				}
				return err
			})
		}()
	}
	var errors, bodyBytes atomic.Int64
	var clients sync.WaitGroup
	jobs := make(chan int)
	for range 16 {
		clients.Add(1)
		go func() {
			defer clients.Done()
			for i := range jobs {
				page := strconv.Itoa(i)
				ev := domain.Event{SiteKey: key, PageViewID: page, VisitorID: strconv.Itoa((i / 3) % 4096),
					SessionID: strconv.Itoa(i / 3), URL: "https://pipeline.example/p/" + strconv.Itoa(i%40),
					Host: "pipeline.example", Referrer: "https://ref.example/", Title: "test", Screen: "1080x720", Language: "zh-CN"}
				for _, name := range []string{"page_view", "page_leave"} {
					ev.EventName, ev.EventID = name, name+page
					body, err := json.Marshal(ev)
					if err != nil {
						errors.Add(1)
						continue
					}
					req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/collect", bytes.NewReader(body))
					if err != nil {
						errors.Add(1)
						continue
					}
					req.Header.Set("Content-Type", "application/json")
					// 使用模拟的公开格式请求头进行归因；所有请求都发送到 server.URL。
					req.Header.Set("X-Forwarded-For", fmt.Sprintf("8.8.8.%d", 1+i%200))
					begin := time.Now()
					response, err := client.Do(req)
					if err != nil {
						errors.Add(1)
						continue
					}
					_, _ = io.Copy(io.Discard, response.Body)
					response.Body.Close()
					if response.StatusCode != http.StatusNoContent {
						errors.Add(1)
					}
					bodyBytes.Add(int64(len(body)))
					httpLatency.observe(begin)
				}
			}
		}()
	}
	b.ResetTimer()
	begin := time.Now()
	var maxBacklog int64
	for i := range b.N {
		time.Sleep(time.Until(begin.Add(time.Duration(i) * time.Second / time.Duration(rate))))
		jobs <- i
		if i%rate == 0 {
			backlog, err := queue.Client().XLen(ctx, redisrepo.StreamName).Result()
			if err == nil {
				maxBacklog = max(maxBacklog, backlog)
			}
		}
	}
	close(jobs)
	clients.Wait()
	sent := time.Now()
	if errors.Load() != 0 {
		b.Fatalf("%d HTTP errors among %d events", errors.Load(), 2*b.N)
	}
	drainDeadline := sent.Add(3 * time.Minute)
	for {
		backlog, err := queue.Client().XLen(ctx, redisrepo.StreamName).Result()
		if err != nil {
			b.Fatal(err)
		}
		maxBacklog = max(maxBacklog, backlog)
		if backlog == 0 {
			break
		}
		if time.Now().After(drainDeadline) {
			b.Fatalf("backlog at drain deadline: %d", backlog)
		}
		time.Sleep(100 * time.Millisecond)
	}
	drained := time.Now()
	b.StopTimer()
	dead, err := queue.Client().XLen(ctx, redisrepo.DeadLetterStream).Result()
	if err != nil || dead != 0 {
		b.Fatalf("dead-letter entries=%d: %v", dead, err)
	}
	var pv, leaves, visits, uv, ip int
	err = store.DB().QueryRowContext(ctx, `SELECT COUNT(*),COUNT(left_at),COUNT(DISTINCT session_id),
		COUNT(DISTINCT visitor_key),COUNT(DISTINCT ip_hash) FROM page_views WHERE site_id=?`, siteID).Scan(&pv, &leaves, &visits, &uv, &ip)
	if err != nil || pv != b.N || leaves != b.N || visits != (b.N+2)/3 || uv != min(4096, visits) || ip != min(200, b.N) {
		b.Fatalf("PV=%d merged leaves=%d visits=%d UV=%d IP=%d: %v", pv, leaves, visits, uv, ip, err)
	}
	b.ReportMetric(float64(b.N)/sent.Sub(begin).Seconds(), "HTTP-PV/s")
	b.ReportMetric(httpLatency.percentile(95, int64(2*b.N)), "HTTP-p95-ms")
	b.ReportMetric(httpLatency.percentile(99, int64(2*b.N)), "HTTP-p99-ms")
	b.ReportMetric(dbLatency.percentile(95, dbCalls.Load()), "store-p95-ms")
	b.ReportMetric(dbLatency.percentile(99, dbCalls.Load()), "store-p99-ms")
	b.ReportMetric(float64(dbCalls.Load()-int64(2*b.N)), "store-retries")
	b.ReportMetric(float64(missingPage.Load()), "leave-before-view")
	b.ReportMetric(drained.Sub(begin).Seconds(), "end-to-end-s")
	b.ReportMetric(float64(b.N)/drained.Sub(begin).Seconds(), "drained-PV/s")
	b.ReportMetric(float64(bodyBytes.Load())/float64(2*b.N), "bytes/event")
	b.ReportMetric(float64(maxBacklog), "max-sampled-backlog")
	b.ReportMetric(drained.Sub(sent).Seconds(), "drain-s")
}

func cleanPipelineSite(b *testing.B, db *sql.DB, siteID int64) {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// 在创建站点后、启动工作器前注册延迟清理：先停止写入方。
	for _, table := range []string{"page_leave_events", "dimension_identity_days", "metric_identity_hours",
		"metric_identity_days", "dimension_daily", "hourly_metrics", "daily_metrics", "ip_dimensions",
		"visitor_first_seen", "page_views", "sessions"} {
		for {
			result, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=? LIMIT 2048", siteID)
			if err != nil {
				b.Errorf("clean benchmark site %d table %s: %v", siteID, table, err)
				return
			}
			n, err := result.RowsAffected()
			if err != nil {
				b.Error(err)
				return
			}
			if n < 2048 {
				break
			}
		}
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM sites WHERE id=?", siteID); err != nil {
		b.Errorf("clean benchmark site %d: %v", siteID, err)
	}
}

type pipelineHistogram [15002]atomic.Int64

func (h *pipelineHistogram) observe(start time.Time) {
	h[min(time.Since(start).Milliseconds()+1, int64(len(h)-1))].Add(1)
}

func (h *pipelineHistogram) percentile(p, n int64) float64 {
	var sum int64
	for i := range h {
		sum += h[i].Load()
		if sum*100 >= n*p {
			return float64(i)
		}
	}
	return 0
}
