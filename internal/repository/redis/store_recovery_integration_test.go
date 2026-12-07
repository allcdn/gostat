//go:build integration

package redisrepo

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	"gostat/internal/worker"
)

func TestQueueMariaDBLeaveRecoversAfterPoolTimeout(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	q := testQueue(t)
	ctx := t.Context()
	store, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	db := store.DB()
	db.SetMaxOpenConns(1)
	held, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	// 这些表只会在当前连接上遮蔽真实表。让该连接保持占用，
	// 可使首次投递时的 BeginTx 在任何写入前超时。
	for _, query := range []string{
		`CREATE TEMPORARY TABLE sites (id BIGINT PRIMARY KEY, timezone VARCHAR(64), analytics_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0, clearing_at DATETIME(3) NULL)`,
		`CREATE TEMPORARY TABLE sessions (id BIGINT PRIMARY KEY, site_id BIGINT, session_key VARCHAR(64), started_at DATETIME(3),
			last_seen_at DATETIME(3), ended_at DATETIME(3), page_views INT, exit_path TEXT, duration_ms BIGINT DEFAULT 0,
			scroll_depth INT DEFAULT 0, is_bounce BOOL)`,
		`CREATE TEMPORARY TABLE page_views (site_id BIGINT, page_view_id VARCHAR(64), session_id BIGINT,
			path TEXT, left_at DATETIME(3), is_robot BOOL, duration_ms BIGINT, scroll_depth INT, PRIMARY KEY(site_id, page_view_id))`,
		`CREATE TEMPORARY TABLE page_leave_events (site_id BIGINT, page_view_id VARCHAR(64), event_id VARCHAR(64),
			duration_ms BIGINT, scroll_depth INT, received_at DATETIME(3), PRIMARY KEY(site_id,page_view_id))`,
		`CREATE TEMPORARY TABLE daily_metrics (site_id BIGINT, bucket_date DATE, total_duration_ms BIGINT,
			sessions_closed BIGINT, pv_depth_total BIGINT, PRIMARY KEY(site_id,bucket_date))`,
		`INSERT INTO sites VALUES(1,'UTC',0,NULL)`,
		`INSERT INTO sessions(id,site_id,session_key,started_at,last_seen_at,page_views)
			VALUES(2,1,'test-session','2025-12-01 16:00:00','2025-12-01 16:00:00',1)`,
		`INSERT INTO page_views(site_id,page_view_id,session_id,path,is_robot) VALUES(1,'test-page',2,'/test',0)`,
		`INSERT INTO daily_metrics VALUES(1,'2025-12-01',0,0,0)`,
	} {
		if _, err := held.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}

	mustGroup(t, q)
	received := time.Date(2025, 12, 1, 16, 5, 0, 123000000, time.UTC)
	ev := domain.Event{SiteID: 1, EventName: "page_leave", EventID: "test-leave", PageViewID: "test-page",
		SessionID: "test-session", ReceivedAt: received, DurationMS: 3100, ScrollDepth: 43}
	id := mustPublish(t, q, ev.IngestMessage())
	handle := (worker.Consumer{Store: store}).Handle
	var firstErr error
	err = q.readNew(ctx, "before-restart", -1, func(ctx context.Context, msg redis.XMessage) error {
		short, cancel := context.WithTimeout(ctx, 35*time.Millisecond)
		defer cancel()
		firstErr = handle(short, msg)
		return firstErr
	})
	if err != nil || !errors.Is(firstErr, context.DeadlineExceeded) || db.Stats().WaitCount == 0 {
		t.Fatalf("expected a pending delivery after DB pool timeout: redis=%v store=%v", err, firstErr)
	}
	assertLengths(t, q, 1, 1)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	age(t, q, id)
	// 新建的客户端不包含进程内重试状态。
	restart, err := Open(ctx, os.Getenv("GOSTAT_TEST_REDIS_ADDR"), "", q.client.Options().DB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restart.Close() })
	restart.stream, restart.dead, restart.poll = q.stream, q.dead, q.poll
	mustGroup(t, restart)
	runConsumer(t, restart, "after-restart", handle)
	waitUntil(t, func() bool { return q.client.XLen(ctx, q.stream).Val() == 0 })
	assertLengths(t, q, 0, 0)
	var left, ended, stored time.Time
	var duration, closed int
	err = db.QueryRowContext(ctx, `SELECT p.left_at,s.ended_at,e.received_at,s.duration_ms,d.sessions_closed
		FROM page_views p JOIN sessions s ON s.id=p.session_id
		JOIN page_leave_events e ON e.site_id=p.site_id AND e.page_view_id=p.page_view_id
		JOIN daily_metrics d ON d.site_id=p.site_id WHERE e.event_id='test-leave'`).Scan(&left, &ended, &stored, &duration, &closed)
	if err != nil || !left.Equal(received) || !ended.Equal(received) || !stored.Equal(received) || duration != 3100 || closed != 1 {
		t.Fatalf("recovered leave: left=%v ended=%v received=%v duration=%d closed=%d (%v)", left, ended, stored, duration, closed, err)
	}
}
