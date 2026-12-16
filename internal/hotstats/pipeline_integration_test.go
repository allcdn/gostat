//go:build integration

package hotstats

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

type pipelineFixture struct {
	store *Store
	flush *Flusher
	db    *sql.DB
	event Event
}

func newPipelineFixture(t testing.TB) pipelineFixture {
	t.Helper()
	ctx := t.Context()
	dsn, addr := os.Getenv("GOSTAT_TEST_DB_DSN"), os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("integration services are not configured")
	}
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 12, MaxRetries: -1, ContextTimeoutEnabled: true})
	prefix := "gostat:test:" + rand.Text()
	store := New(client, Options{Prefix: prefix})
	now := time.Now().UTC().Truncate(time.Second)
	res, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('pipeline','pipeline.test','UTC',?,?,?)`, rand.Text(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	site, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "metric_hll_days", "ip_daily", "spider_daily"} {
			if _, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=?", site); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM sites WHERE id=?", site); err != nil {
			t.Error(err)
		}
		keys, err := client.Keys(ctx, prefix+":*").Result()
		if err != nil {
			t.Error(err)
		} else if len(keys) > 0 {
			if err := client.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
		_ = client.Close()
	})
	return pipelineFixture{store: store, db: db, flush: NewFlusher(client, db, prefix).SetTiming(0, time.Second),
		event: Event{SiteID: site, SiteTimezone: "UTC", Time: now, EventID: "view-event", PageViewID: "first-page",
			SessionKey: "session", VisitorKey: "visitor", Path: "/page", Host: "pipeline.test", URL: "https://pipeline.test/page",
			SourceType: "direct", IPHash: "test-ip", IPAddress: "192.0.2.1"}}
}

func BenchmarkHotViewLeave(b *testing.B) {
	f := newPipelineFixture(b)
	e := f.event
	b.ResetTimer()
	for i := range b.N {
		e.PageViewID = strconv.Itoa(i)
		e.EventID = "v" + e.PageViewID
		e.SessionKey = strconv.Itoa(i / 3)
		if err := f.store.ApplyPageView(b.Context(), e); err != nil {
			b.Fatal(err)
		}
		e.EventID = "l" + e.PageViewID
		if err := f.store.ApplyPageLeave(b.Context(), e); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
}

func BenchmarkHotFlushBatch(b *testing.B) {
	f := newPipelineFixture(b)
	ctx := b.Context()
	e := f.event
	for i := range 12 {
		e.EventID, e.PageViewID, e.SessionKey = strconv.Itoa(i), strconv.Itoa(i), strconv.Itoa(i)
		e.Path = "https://pipeline.test/p/" + e.PageViewID
		if err := f.store.ApplyPageView(ctx, e); err != nil {
			b.Fatal(err)
		}
	}
	index := f.store.key("dirty", "index")
	sets, err := f.store.client.ZRange(ctx, index, 0, -1).Result()
	if err != nil || len(sets) == 0 {
		b.Fatal("missing dirty sets", err)
	}
	members, err := f.store.client.SUnion(ctx, sets...).Result()
	if err != nil {
		b.Fatal(err)
	}
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		pipe := f.store.client.TxPipeline()
		pipe.SAdd(ctx, sets[0], members)
		pipe.ZAdd(ctx, index, redis.Z{Member: sets[0], Score: 0})
		if _, err := pipe.Exec(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := f.flush.FlushOnce(ctx); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(len(members)), "keys/batch")
}

type interleavedRead struct {
	key   string
	after func()
}

func (h interleavedRead) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h interleavedRead) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "hgetall" && cmd.Args()[1] == h.key {
			h.after()
		}
		return err
	}
}

func (h interleavedRead) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		for _, cmd := range cmds {
			if err == nil && cmd.Name() == "hgetall" && cmd.Args()[1] == h.key {
				h.after()
			}
		}
		return err
	}
}

type interleavedZScan struct {
	called bool
	after  func()
}

func (h *interleavedZScan) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *interleavedZScan) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil && cmd.Name() == "zscan" && !h.called {
			h.called = true
			h.after()
		}
		return err
	}
}

func (h *interleavedZScan) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		for _, cmd := range cmds {
			if err == nil && cmd.Name() == "zscan" && !h.called {
				h.called = true
				h.after()
			}
		}
		return err
	}
}

func TestFlusherReadsCountersAndHLLFromOneSnapshot(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	e := f.event
	if err := f.store.ApplyPageView(ctx, e); err != nil {
		t.Fatal(err)
	}
	key := f.store.key("agg", "day", strconv.FormatInt(e.SiteID, 10), e.Time.Format(time.DateOnly))
	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12, MaxRetries: -1})
	defer reader.Close()
	e.EventID, e.PageViewID, e.VisitorKey, e.SessionKey = "next", "next", "next", "next"
	writes := 0
	reader.AddHook(interleavedRead{key: key, after: func() {
		writes++
		if err := f.store.ApplyPageView(ctx, e); err != nil {
			t.Fatal(err)
		}
	}})
	f.flush.client = reader
	conn, err := f.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, _, err := f.flush.processKeys(ctx, conn, []string{key}); err != nil {
		t.Fatal(err)
	}
	var pv, uv int
	err = f.db.QueryRowContext(ctx, "SELECT pv,uv FROM daily_metrics WHERE site_id=?", e.SiteID).Scan(&pv, &uv)
	if err != nil || writes != 1 || pv != 1 || uv != 1 {
		t.Fatalf("first snapshot PV/UV=%d/%d, interleaved writes=%d, %v", pv, uv, writes, err)
	}
	f.flush.client = f.store.client
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	err = f.db.QueryRowContext(ctx, "SELECT pv,uv FROM daily_metrics WHERE site_id=?", e.SiteID).Scan(&pv, &uv)
	if err != nil || pv != 2 || uv != 2 {
		t.Fatalf("next snapshot PV/UV=%d/%d, %v", pv, uv, err)
	}
}

func TestFlusherResumesClaimAfterSQLFailure(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	dayKey := f.store.key("agg", "day", strconv.FormatInt(f.event.SiteID, 10), f.event.Time.Format(time.DateOnly))
	f.flush.batch = 1
	// 占用行锁，在 Redis 领取后打断真实的落库事务。
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO daily_metrics(site_id,bucket_date,updated_at) VALUES(?,?,?)", f.event.SiteID, f.event.Time.Format(time.DateOnly), f.event.Time); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	_, err = f.flush.FlushOnce(short)
	cancel()
	if err == nil {
		t.Fatal("flush unexpectedly wrote locked row")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	sets, err := f.store.client.ZRange(ctx, f.store.key("dirty", "index"), 0, -1).Result()
	if err != nil || len(sets) != 1 || !strings.HasPrefix(sets[0], f.store.key("dirty", "processing")+":") {
		t.Fatalf("interrupted claim not discoverable: %v, %v", sets, err)
	}
	if member, err := f.store.client.SIsMember(ctx, sets[0], dayKey).Result(); err != nil || !member {
		t.Fatalf("uncommitted day missing from claim: %v, %v", member, err)
	}
	f.event.EventID, f.event.PageViewID = "next-event", "next-page"
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	restart := NewFlusher(f.store.client, f.db, f.store.prefix).SetTiming(0, time.Second)
	if _, err := restart.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var pv int
	if err := f.db.QueryRowContext(ctx, "SELECT pv FROM daily_metrics WHERE site_id=?", f.event.SiteID).Scan(&pv); err != nil || pv != 2 {
		t.Fatalf("recovered PV = %d, %v", pv, err)
	}
}

func TestDailySnapshotLivesThroughSiteDayAndFlushGrace(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// 夏令时回拨日有 25 小时，低流量站点可能在这期间长时间没有访问。
	e := f.event
	e.Time = time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	e.SiteTimezone = loc.String()
	f.store.now = func() time.Time { return e.Time }
	if err := f.store.ApplyPageView(ctx, e); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(e.SiteID, 10)
	for _, key := range []string{f.store.key("agg", "day", site, "2026-11-01"), f.store.key("hll", site, "2026-11-01", "v", "site")} {
		ttl, err := f.store.client.TTL(ctx, key).Result()
		if err != nil || ttl < 31*time.Hour-time.Second || ttl > 31*time.Hour {
			t.Errorf("day snapshot %s TTL = %s, %v", key, ttl, err)
		}
	}
}

func TestHotSessionRefreshAndIndexPruning(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	e := f.event
	site := strconv.FormatInt(e.SiteID, 10)
	if err := f.store.ApplyPageView(ctx, e); err != nil {
		t.Fatal(err)
	}
	active := f.store.key("session-active", site, e.SessionKey)
	if err := f.store.client.Expire(ctx, active, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	index := f.store.key("sessions", site, "active")
	if err := f.store.client.ZAdd(ctx, index, redis.Z{Member: "expired", Score: float64(e.Time.Add(-48 * time.Hour).UnixMilli())}).Err(); err != nil {
		t.Fatal(err)
	}
	e.EventID, e.PageViewID = "another-event", "another-page"
	if err := f.store.ApplyPageView(ctx, e); err != nil {
		t.Fatal(err)
	}
	if ttl, err := f.store.client.TTL(ctx, active).Result(); err != nil || ttl < 29*time.Minute {
		t.Errorf("session marker after activity TTL=%s, %v", ttl, err)
	}
	if n, err := f.store.client.ZCard(ctx, index).Result(); err != nil || n != 1 {
		t.Errorf("active index retains expired sessions: %d, %v", n, err)
	}
}

func TestFlusherRecoversInterruptedBatch(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	f.db.SetMaxOpenConns(1)
	held, err := f.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	result, err := f.flush.FlushOnce(short)
	cancel()
	_ = held.Close()
	if !errors.Is(err, context.DeadlineExceeded) || result != (FlushResult{}) {
		t.Fatalf("interrupted flush = %+v, %v", result, err)
	}
	restart := NewFlusher(f.store.client, f.db, f.store.prefix).SetTiming(0, time.Second)
	restart.batch = 2
	for range 2 {
		if _, err := restart.FlushOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var pv int
	if err := f.db.QueryRowContext(ctx, "SELECT pv FROM daily_metrics WHERE site_id=?", f.event.SiteID).Scan(&pv); err != nil || pv != 1 {
		t.Fatalf("PV after restart = %d, %v", pv, err)
	}
}

func TestFlusherIndexErrorIsReported(t *testing.T) {
	f := newPipelineFixture(t)
	if err := f.store.client.Set(t.Context(), f.store.key("dirty", "index"), "unreadable", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.flush.FlushOnce(t.Context()); err == nil {
		t.Fatal("dirty index read failed but flush reported success")
	}
}

func TestFlusherErrorsAndLogsOmitRedisKeys(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	address, fingerprint := "192.0.2.59", strings.Repeat("abcd", 16)
	key := f.store.key("agg", "ip", strconv.FormatInt(f.event.SiteID, 10), f.event.Time.Format(time.DateOnly), address+"-"+fingerprint)
	if err := f.store.client.Set(ctx, key, "invalid hash", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	dirty := f.store.key("dirty", "fixture")
	if err := f.store.client.SAdd(ctx, dirty, key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.client.ZAdd(ctx, f.store.key("dirty", "index"), redis.Z{Member: dirty, Score: 0}).Err(); err != nil {
		t.Fatal(err)
	}
	_, err := f.flush.FlushOnce(ctx)
	if err == nil {
		t.Fatal("expected snapshot read failure")
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	f.flush.Run(short)
	cancel()
	if logs.Len() == 0 {
		t.Fatal("expected flusher error log")
	}
	for _, diagnostic := range []string{err.Error(), logs.String()} {
		if strings.Contains(diagnostic, address) || strings.Contains(diagnostic, fingerprint) || strings.Contains(diagnostic, key) {
			t.Error("flush diagnostic contains an IP address or fingerprint")
		}
	}
}

func TestFlusherAcceptsLongEntryURL(t *testing.T) {
	f := newPipelineFixture(t)
	f.event.Path = "https://pipeline.test/" + strings.Repeat("a", 700)
	f.event.URL = f.event.Path
	if err := f.store.ApplyPageView(t.Context(), f.event); err != nil {
		t.Fatal(err)
	}
	if _, err := f.flush.FlushOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	var key, label string
	if err := f.db.QueryRowContext(t.Context(), "SELECT dimension_key,label FROM dimension_daily WHERE site_id=? AND dimension='entry_path'", f.event.SiteID).Scan(&key, &label); err != nil || key != f.event.Path || label != key[:512] {
		t.Fatalf("stored entry key length=%d label length=%d err=%v", len(key), len(label), err)
	}
}

func TestFlusherRecreatedCountersCannotShrinkHistory(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	e := f.event
	apply := func(id string) {
		t.Helper()
		e.EventID, e.PageViewID, e.VisitorKey, e.SessionKey = id, id, id, id
		if err := f.store.ApplyPageView(ctx, e); err != nil {
			t.Fatal(err)
		}
		if _, err := f.flush.FlushOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apply("one")
	apply("two")
	for _, pattern := range []string{"agg:*", "hll:*"} {
		keys, err := f.store.client.Keys(ctx, f.store.key(pattern)).Result()
		if err != nil || len(keys) == 0 {
			t.Fatalf("snapshot keys missing, %v", err)
		}
		if err := f.store.client.Del(ctx, keys...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	apply("three")
	for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "ip_daily"} {
		var pv, uv, visits int
		err := f.db.QueryRowContext(ctx, "SELECT MIN(pv),MIN(uv),MIN(visits) FROM "+table+" WHERE site_id=?", e.SiteID).Scan(&pv, &uv, &visits)
		if err != nil || pv != 2 || uv != 2 || visits != 2 {
			t.Errorf("%s after eviction: %d/%d/%d, %v", table, pv, uv, visits, err)
		}
	}
	var uv int
	if err := f.db.QueryRowContext(ctx, "SELECT estimate FROM metric_hll_days WHERE site_id=? AND kind='v' AND scope='site'", e.SiteID).Scan(&uv); err != nil || uv != 2 {
		t.Errorf("persisted UV estimate=%d, %v", uv, err)
	}
}

func TestHotWriteFailureDoesNotReplayPartialCounters(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	id := strconv.FormatInt(f.event.SiteID, 10)
	day := f.event.Time.Format(time.DateOnly)
	ipSketch := f.store.key("hll", id, day, "i", "site")
	if err := f.store.client.Set(ctx, ipSketch, "not an HLL", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ApplyPageView(ctx, f.event); err == nil {
		t.Fatal("expected HLL read failure")
	}
	dayKey := f.store.key("agg", "day", id, day)
	if n, err := f.store.client.Exists(ctx, dayKey, f.store.key("event", id, f.event.EventID)).Result(); err != nil || n != 0 {
		t.Errorf("partial counters or success marker=%d, %v", n, err)
	}
	if err := f.store.client.Del(ctx, ipSketch).Err(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.store.ApplyPageView(ctx, f.event); err != nil {
			t.Fatal(err)
		}
	}
	if pv, err := f.store.client.HGet(ctx, dayKey, "pv").Int(); err != nil || pv != 1 {
		t.Errorf("PV after repaired retry=%d, %v", pv, err)
	}
}

func TestFlusherSkipsClearingAndDeletedSites(t *testing.T) {
	for _, change := range []string{"UPDATE sites SET clearing_at=UTC_TIMESTAMP() WHERE id=?", "DELETE FROM sites WHERE id=?"} {
		f := newPipelineFixture(t)
		ctx := t.Context()
		if err := f.store.ApplyPageView(ctx, f.event); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.ExecContext(ctx, change, f.event.SiteID); err != nil {
			t.Fatal(err)
		}
		result, err := f.flush.FlushOnce(ctx)
		if err != nil || result != (FlushResult{}) {
			t.Errorf("unwritable site flush = %+v, %v", result, err)
		}
		for _, table := range []string{"daily_metrics", "metric_hll_days", "dimension_daily", "ip_daily"} {
			var count int
			if err := f.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE site_id=?", f.event.SiteID).Scan(&count); err != nil || count != 0 {
				t.Errorf("%s rows for unwritable site=%d, %v", table, count, err)
			}
		}
	}
}

func TestLateLeavesCloseSessionOnceOnItsStartDay(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	first := f.event
	first.SiteTimezone = "Asia/Shanghai"
	first.Time = time.Date(2026, 12, 8, 15, 59, 50, 0, time.UTC)
	second := first
	second.EventID, second.PageViewID, second.Time = "second-event", "second-page", first.Time.Add(5*time.Second)
	leave := first
	leave.EventID, leave.DurationMS, leave.Time = "first-leave", 1000, first.Time.Add(12*time.Second)
	if err := f.store.ApplyPageLeave(ctx, leave); !errors.Is(err, domain.ErrPageViewPending) {
		t.Errorf("leave before matching view = %v", err)
	}
	for _, view := range []Event{first, second} {
		if err := f.store.ApplyPageView(ctx, view); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"first-leave", "first-leave", "same-page-retry"} {
		leave.EventID = id
		if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
			t.Fatal(err)
		}
	}
	leave.EventID, leave.PageViewID, leave.DurationMS = "second-leave", second.PageViewID, 2000
	leave.Time = leave.Time.Add(time.Second)
	if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
		t.Fatal(err)
	}
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var pv, closed, duration int
	if err := f.db.QueryRowContext(ctx, "SELECT pv,sessions_closed,total_duration_ms FROM daily_metrics WHERE site_id=? AND bucket_date='2026-12-08'", first.SiteID).Scan(&pv, &closed, &duration); err != nil || pv != 2 || closed != 1 || duration != 3000 {
		t.Errorf("start day PV/closed/duration = %d/%d/%d, %v", pv, closed, duration, err)
	}
	var sessions, bounces, cardClosed, cardDuration int
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces,card_closed,card_duration_ms
		FROM hourly_metrics WHERE site_id=? AND bucket_hour=?`, first.SiteID, first.Time.UTC().Truncate(time.Hour)).
		Scan(&sessions, &bounces, &cardClosed, &cardDuration); err != nil ||
		sessions != 1 || bounces != 0 || cardClosed != 1 || cardDuration != 3000 {
		t.Errorf("start hour card = %d/%d/%d/%d, %v", sessions, bounces, cardClosed, cardDuration, err)
	}
	rows, err := f.store.ReadSessions(ctx, first.SiteID, leave.Time.Add(-time.Second), leave.Time.Add(time.Second), 10)
	if err != nil || len(rows) != 1 || rows[0].DurationMS != 3000 || !rows[0].LastSeenAt.Equal(leave.Time) {
		t.Errorf("sessions in leave window = %+v, %v", rows, err)
	}
}

func TestSpiderBucketFollowsSiteMidnight(t *testing.T) {
	f := newPipelineFixture(t)
	e := f.event
	e.SiteTimezone, e.Browser = "Asia/Shanghai", "Googlebot"
	e.Time = time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	if err := f.store.ApplySpiderEvent(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := f.flush.FlushOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	var day string
	if err := f.db.QueryRowContext(t.Context(), "SELECT DATE_FORMAT(bucket_date,'%Y-%m-%d') FROM spider_daily WHERE site_id=?", e.SiteID).Scan(&day); err != nil || day != "2026-12-09" {
		t.Fatalf("spider bucket = %s, %v", day, err)
	}
}

func TestHotCardSnapshotTracksBounceAndDuration(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	first := f.event
	first.SessionKey, first.VisitorKey, first.IPHash = "card-session", "card-visitor", "card-ip"
	first.EventID, first.PageViewID = "card-view-1", "card-page-1"
	second := first
	second.EventID, second.PageViewID = "card-view-2", "card-page-2"
	second.Time = first.Time.Add(time.Minute)
	one := f.event
	one.SessionKey, one.VisitorKey, one.IPHash = "one-page-session", "one-page-visitor", "one-page-ip"
	one.EventID, one.PageViewID = "one-view", "one-page"
	one.Time = first.Time.Add(2 * time.Minute)

	for _, event := range []Event{first, second, one} {
		if err := f.store.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	for _, leave := range []Event{
		{EventID: "card-leave", SessionKey: second.SessionKey, PageViewID: second.PageViewID, Time: second.Time.Add(time.Second), DurationMS: 1500},
		{EventID: "one-leave", SessionKey: one.SessionKey, PageViewID: one.PageViewID, Time: one.Time.Add(time.Second), DurationMS: 4000},
	} {
		leave.SiteID, leave.SiteTimezone = f.event.SiteID, f.event.SiteTimezone
		if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
			t.Fatal(err)
		}
	}

	hot, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, first.Time, first.Time.Add(3*time.Minute), "UTC", "day")
	if err != nil {
		t.Fatal(err)
	}
	if !hot.CardAvailable || hot.CardSessions != 2 || hot.CardBounces != 1 || hot.CardClosed != 2 || hot.CardDurationMS != 5500 {
		t.Fatalf("hot card = %+v", hot)
	}
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var sessions, bounces, closed, duration int64
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces,card_closed,card_duration_ms
		FROM hourly_metrics WHERE site_id=? AND bucket_hour=?`, f.event.SiteID, first.Time.UTC().Truncate(time.Hour)).
		Scan(&sessions, &bounces, &closed, &duration); err != nil {
		t.Fatal(err)
	}
	if sessions != 2 || bounces != 1 || closed != 2 || duration != 5500 {
		t.Fatalf("flushed card = %d/%d/%d/%d", sessions, bounces, closed, duration)
	}
}

func TestHotCardRangeRequiresEveryHour(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	first := f.event
	first.SessionKey, first.VisitorKey, first.IPHash = "card-hour-one", "visitor-hour-one", "ip-hour-one"
	first.EventID, first.PageViewID = "card-hour-one-view", "card-hour-one-page"
	second := f.event
	second.SessionKey, second.VisitorKey, second.IPHash = "card-hour-two", "visitor-hour-two", "ip-hour-two"
	second.EventID, second.PageViewID = "card-hour-two-view", "card-hour-two-page"
	second.Time = first.Time.Add(2 * time.Hour)
	for _, event := range []Event{first, second} {
		if err := f.store.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	site := strconv.FormatInt(f.event.SiteID, 10)
	hourKey := f.store.key("agg", "hour", site, second.Time.Format("2006010215"))
	if err := f.store.client.HSet(ctx, hourKey, "card_complete", "0").Err(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"card_sessions", "card_multi_sessions", "card_closed", "card_duration_ms"} {
		if err := f.store.client.HDel(ctx, hourKey, field).Err(); err != nil {
			t.Fatal(err)
		}
	}
	hot, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, first.Time, second.Time.Add(time.Hour), "UTC", "hour")
	if err != nil || hot.CardAvailable {
		t.Fatalf("部分小时卡片不得视为完整: %+v err=%v", hot, err)
	}
}

func TestLegacyHotCardSnapshotIsNotPersistedAsVerified(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(f.event.SiteID, 10)
	day := f.store.key("agg", "day", site, f.event.Time.Format(time.DateOnly))
	hour := f.store.key("agg", "hour", site, f.event.Time.Format("2006010215"))
	for _, key := range []string{day, hour} {
		if err := f.store.client.HSet(ctx, key, "card_complete", "1").Err(); err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"card_sessions", "card_multi_sessions", "card_closed", "card_duration_ms"} {
			if err := f.store.client.HDel(ctx, key, field).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var sessions sql.NullInt64
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions FROM hourly_metrics
		WHERE site_id=? AND bucket_hour=?`, f.event.SiteID, f.event.Time.UTC().Truncate(time.Hour)).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions.Valid {
		t.Fatalf("legacy card was persisted as verified: %+v", sessions)
	}
}

func TestFlusherKeepsBounceFromLargerSessionSnapshot(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	hour := f.event.Time.UTC().Truncate(time.Hour)
	site := strconv.FormatInt(f.event.SiteID, 10)
	if _, err := f.db.ExecContext(ctx, `INSERT INTO hourly_metrics
		(site_id,bucket_hour,pv,uv,ip,visits,card_sessions,card_bounces,card_closed,card_duration_ms,updated_at)
		VALUES(?,?,10,10,10,10,10,1,5,1000,?)`, f.event.SiteID, hour, hour.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	key := f.store.key("agg", "hour", site, hour.Format("2006010215"))
	if err := f.store.client.HSet(ctx, key,
		"pv", 5, "visits", 5, "card_complete", 1, "card_sessions", 5,
		"card_multi_sessions", 5, "card_closed", 2, "card_duration_ms", 500).Err(); err != nil {
		t.Fatal(err)
	}
	uvKey := f.store.key("hll", site, hour.Format("2006010215"), "v", "site")
	ipKey := f.store.key("hll", site, hour.Format("2006010215"), "i", "site")
	if err := f.store.client.PFAdd(ctx, uvKey, "visitor").Err(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.client.PFAdd(ctx, ipKey, "ip").Err(); err != nil {
		t.Fatal(err)
	}
	conn, err := f.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimPrefix(key, f.store.prefix+":"), ":")
	if err := f.flush.flushHour(ctx, tx, key, parts); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var sessions, bounces, closed, duration int64
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces,card_closed,card_duration_ms
		FROM hourly_metrics WHERE site_id=? AND bucket_hour=?`, f.event.SiteID, hour).
		Scan(&sessions, &bounces, &closed, &duration); err != nil {
		t.Fatal(err)
	}
	if sessions != 10 || bounces != 1 || closed != 5 || duration != 1000 {
		t.Fatalf("stale smaller snapshot changed durable card: %d/%d/%d/%d", sessions, bounces, closed, duration)
	}
}

func TestBackfillCardSnapshotsFromLegacySessions(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	first := f.event
	first.SessionKey, first.VisitorKey, first.IPHash = "legacy-card-session", "legacy-card-visitor", "legacy-card-ip"
	first.EventID, first.PageViewID = "legacy-card-view-1", "legacy-card-page-1"
	second := first
	second.EventID, second.PageViewID = "legacy-card-view-2", "legacy-card-page-2"
	second.Time = first.Time.Add(time.Minute)
	one := f.event
	one.SessionKey, one.VisitorKey, one.IPHash = "legacy-one-session", "legacy-one-visitor", "legacy-one-ip"
	one.EventID, one.PageViewID = "legacy-one-view", "legacy-one-page"
	one.Time = first.Time.Add(2 * time.Minute)
	for _, event := range []Event{first, second, one} {
		if err := f.store.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	for _, leave := range []Event{
		{EventID: "legacy-card-leave", SessionKey: second.SessionKey, PageViewID: second.PageViewID, Time: second.Time.Add(time.Second), DurationMS: 1500},
		{EventID: "legacy-one-leave", SessionKey: one.SessionKey, PageViewID: one.PageViewID, Time: one.Time.Add(time.Second), DurationMS: 4000},
	} {
		leave.SiteID, leave.SiteTimezone = f.event.SiteID, f.event.SiteTimezone
		if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
			t.Fatal(err)
		}
	}

	site := strconv.FormatInt(f.event.SiteID, 10)
	dayKey := f.store.key("agg", "day", site, first.Time.Format("2006-01-02"))
	hourKey := f.store.key("agg", "hour", site, first.Time.Format("2006010215"))
	for _, key := range []string{first.SessionKey, one.SessionKey} {
		if err := f.store.client.HSet(ctx, f.store.key("session", site, key), "card_counted", "0").Err(); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key, "card_complete", "0").Err(); err != nil {
			t.Fatal(err)
		}
		if err := f.store.client.HDel(ctx, key, "card_sessions", "card_multi_sessions", "card_closed", "card_duration_ms").Err(); err != nil {
			t.Fatal(err)
		}
	}

	f.store.now = func() time.Time { return first.Time.Add(time.Hour) }
	result, err := f.store.BackfillCardSnapshots(ctx, []domain.Site{{ID: f.event.SiteID, Timezone: "UTC"}})
	if err != nil || result.Sites != 1 || result.Completed != 1 || result.Incomplete != 0 {
		t.Fatalf("backfill result=%+v err=%v", result, err)
	}
	third := first
	third.EventID, third.PageViewID, third.Time = "legacy-card-view-3", "legacy-card-page-3", first.Time.Add(3*time.Minute)
	if err := f.store.ApplyPageView(ctx, third); err != nil {
		t.Fatal(err)
	}
	if complete, err := f.store.client.HGet(ctx, dayKey, "card_complete").Result(); err != nil || complete != "1" {
		t.Fatalf("post-backfill page invalidated card: complete=%q err=%v", complete, err)
	}
	hot, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, first.Time, first.Time.Add(3*time.Minute), "UTC", "day")
	if err != nil || !hot.CardAvailable || hot.CardSessions != 2 || hot.CardBounces != 1 || hot.CardClosed != 2 || hot.CardDurationMS != 5500 {
		t.Fatalf("backfilled hot card=%+v err=%v", hot, err)
	}
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var sessions, bounces, closed, duration int64
	if err := f.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces,card_closed,card_duration_ms
		FROM hourly_metrics WHERE site_id=? AND bucket_hour=?`, f.event.SiteID, first.Time.UTC().Truncate(time.Hour)).
		Scan(&sessions, &bounces, &closed, &duration); err != nil {
		t.Fatal(err)
	}
	if sessions != 2 || bounces != 1 || closed != 2 || duration != 5500 {
		t.Fatalf("backfilled flushed card = %d/%d/%d/%d", sessions, bounces, closed, duration)
	}
}

func TestBackfillCardSnapshotsConvergesWithTrafficDuringScan(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	first := f.event
	first.SessionKey, first.VisitorKey, first.IPHash = "scan-session", "scan-visitor", "scan-ip"
	first.EventID, first.PageViewID = "scan-view-1", "scan-page-1"
	if err := f.store.ApplyPageView(ctx, first); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(first.SiteID, 10)
	dayKey := f.store.key("agg", "day", site, first.Time.Format(time.DateOnly))
	hourKey := f.store.key("agg", "hour", site, first.Time.UTC().Truncate(time.Hour).Format("2006010215"))
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key, "card_complete", "0").Err(); err != nil {
			t.Fatal(err)
		}
		if err := f.store.client.HDel(ctx, key, "card_sessions", "card_multi_sessions", "card_closed", "card_duration_ms").Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.client.HSet(ctx, f.store.key("session", site, first.SessionKey), "card_counted", "0").Err(); err != nil {
		t.Fatal(err)
	}

	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12, MaxRetries: -1})
	defer reader.Close()
	reader.AddHook(&interleavedZScan{after: func() {
		live := first
		live.SessionKey, live.VisitorKey, live.IPHash = "live-session", "live-visitor", "live-ip"
		live.EventID, live.PageViewID = "live-view", "live-page"
		live.Time = first.Time.Add(time.Minute)
		if err := f.store.ApplyPageView(ctx, live); err != nil {
			t.Fatal(err)
		}
	}})
	store := *f.store
	store.client = reader
	result, err := store.BackfillCardSnapshots(ctx, []domain.Site{{ID: first.SiteID, Timezone: "UTC"}})
	if err != nil || result.Completed != 1 || result.Incomplete != 0 {
		t.Fatalf("backfill result=%+v err=%v", result, err)
	}
	for _, key := range []string{dayKey, hourKey} {
		values, err := f.store.client.HMGet(ctx, key, "visits", "card_sessions", "card_complete").Result()
		if err != nil || fmt.Sprint(values[0]) != "2" || fmt.Sprint(values[1]) != "2" || fmt.Sprint(values[2]) != "1" {
			t.Fatalf("card after concurrent traffic = %v, err=%v", values, err)
		}
	}
}

func TestBackfillCardSnapshotsRepairsHourWhenDayIsComplete(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(f.event.SiteID, 10)
	hourKey := f.store.key("agg", "hour", site, f.event.Time.UTC().Truncate(time.Hour).Format("2006010215"))
	if err := f.store.client.HSet(ctx, hourKey, "card_complete", "0").Err(); err != nil {
		t.Fatal(err)
	}
	result, err := f.store.BackfillCardSnapshots(ctx, []domain.Site{{ID: f.event.SiteID, Timezone: "UTC"}})
	if err != nil || result.Completed != 1 || result.Incomplete != 0 {
		t.Fatalf("hour repair result=%+v err=%v", result, err)
	}
	if complete, err := f.store.client.HGet(ctx, hourKey, "card_complete").Result(); err != nil || complete != "1" {
		t.Fatalf("hour card complete=%q err=%v", complete, err)
	}
}

func TestBackfillSessionCardIsIdempotentWithLivePageViews(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(f.event.SiteID, 10)
	dayKey := f.store.key("agg", "day", site, f.event.Time.Format(time.DateOnly))
	hourKey := f.store.key("agg", "hour", site, f.event.Time.UTC().Truncate(time.Hour).Format("2006010215"))
	sessionKey := f.store.key("session", site, f.event.SessionKey)
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key, "card_complete", "0").Err(); err != nil {
			t.Fatal(err)
		}
		if err := f.store.client.HDel(ctx, key, "card_sessions", "card_multi_sessions", "card_closed", "card_duration_ms").Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.client.HSet(ctx, sessionKey, "card_counted", "0").Err(); err != nil {
		t.Fatal(err)
	}
	if status, err := backfillSessionCard.Run(ctx, f.store.client, []string{sessionKey, dayKey, hourKey}, f.event.SiteID).Int(); err != nil || status != 1 {
		t.Fatalf("first backfill status=%d err=%v", status, err)
	}
	if status, err := backfillSessionCard.Run(ctx, f.store.client, []string{sessionKey, dayKey, hourKey}, f.event.SiteID).Int(); err != nil || status != 0 {
		t.Fatalf("replayed backfill status=%d err=%v", status, err)
	}

	second := f.event
	second.EventID, second.PageViewID, second.Time = "live-view-2", "live-page-2", f.event.Time.Add(time.Minute)
	if err := f.store.ApplyPageView(ctx, second); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{dayKey, hourKey} {
		status, err := finalizeCardBucket.Run(ctx, f.store.client, []string{key}).Int()
		if err != nil || status != 1 {
			t.Fatalf("finalize %s status=%d err=%v", key, status, err)
		}
		values, err := f.store.client.HMGet(ctx, key, "card_sessions", "card_multi_sessions", "card_complete").Result()
		if err != nil || fmt.Sprint(values[0]) != "1" || fmt.Sprint(values[1]) != "1" || fmt.Sprint(values[2]) != "1" {
			t.Fatalf("card after live page view = %v, err=%v", values, err)
		}
	}
}
