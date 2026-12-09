//go:build integration

package hotstats

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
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
