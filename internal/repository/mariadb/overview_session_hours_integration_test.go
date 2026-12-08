//go:build integration

package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/migrations"
)

// OpenOverview024ForTest 建立只执行到 024 的独立测试库，并提供一次真实的定时回填供跨包验证。
func OpenOverview024ForTest(t *testing.T) (*Store, func(context.Context, time.Time) error) {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_BOOTSTRAP_DSN")
	if dsn == "" {
		t.Skip("未设置 GOSTAT_TEST_BOOTSTRAP_DSN")
	}
	ctx := t.Context()
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("隔离测试数据库连接配置无效")
	}
	control, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	suffix, err := randomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "gostat_overview_upgrade_" + suffix
	if _, err := control.db.ExecContext(ctx, "CREATE DATABASE "+cfg.DBName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := control.db.ExecContext(cleanup, "DROP DATABASE "+cfg.DBName); err != nil {
			t.Error(err)
		}
	})
	repo, err := Open(ctx, cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	base := fstest.MapFS{}
	for _, name := range names {
		if name >= "025_" {
			break
		}
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		base[name] = &fstest.MapFile{Data: data}
	}
	if len(base) != 24 {
		t.Fatalf("旧库应包含 24 个迁移，实际 %d", len(base))
	}
	if err := migrateFiles(ctx, repo.db, base); err != nil {
		t.Fatal(err)
	}
	return repo, repo.backfillRecentOverviewHours
}

func TestOverviewSessionHourBackfill(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("未设置 GOSTAT_TEST_DB_DSN")
	}
	ctx := t.Context()
	repo, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	if err := Migrate(ctx, repo.db); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) sql.Result {
		t.Helper()
		r, err := repo.db.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	id, err := exec(`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('overview-backfill','test.invalid','Asia/Kathmandu',REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`).LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"page_leave_events", "sessions", "page_views", "hourly_metrics", "daily_metrics",
			"metric_identity_days", "metric_identity_hours", "dimension_daily", "dimension_identity_days", "visitor_first_seen"} {
			if _, err := repo.db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
				t.Error(err)
			}
		}
		if _, err := repo.db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
			t.Error(err)
		}
	})
	loc, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	first := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, loc).UTC().Truncate(time.Hour)
	hour := first.Add(2 * time.Hour)
	t.Run("首小时探测不阻塞其他会话", func(t *testing.T) {
		at := first.Add(-2 * time.Hour)
		tx, err := repo.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		// 另一个消费者已插入会话，但还没写到小时表。建桶探测不能等待它的会话索引锁。
		e := IngestEvent{SiteID: id, Time: at, Timezone: loc.String(), SessionKey: "uncommitted",
			VisitorKey: "visitor", IPHash: "ip", IPVersion: 4, Path: "/", SourceType: "direct"}
		if _, _, err := findOrCreateSession(ctx, tx, e); err != nil {
			t.Fatal(err)
		}
		e.SessionKey, e.EventID, e.PageViewID = "concurrent", "concurrent", "concurrent"
		limit, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := repo.ApplyPageView(limit, e); err != nil {
			t.Fatalf("首次建桶不应被未提交的其他会话阻塞：%v", err)
		}
		var sessions int
		if err := repo.db.QueryRowContext(ctx, "SELECT card_sessions FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", id, at).Scan(&sessions); err != nil || sessions != 1 {
			t.Fatalf("未提交的会话不应进入新小时：会话 %d，错误 %v", sessions, err)
		}
	})
	write := func(at time.Time, key, session string) error {
		return repo.ApplyPageView(ctx, IngestEvent{SiteID: id, Timezone: loc.String(), Time: at.UTC(), EventID: key,
			PageViewID: key, SessionKey: session, VisitorKey: "visitor", IPHash: "ip", IPVersion: 4, Path: "/", SourceType: "direct"})
	}
	current := now.UTC().Truncate(time.Hour)
	for _, v := range []struct {
		at  time.Time
		key string
	}{{first.Add(-time.Hour), "too-old"}, {first, "edge"}, {hour, "target"}, {hour.Add(time.Hour), "lost"}, {current, "live"}} {
		if err := write(v.at, v.key, v.key); err != nil {
			t.Fatal(err)
		}
	}
	exec("DELETE FROM sessions WHERE site_id=? AND session_key='lost'", id)
	exec("UPDATE hourly_metrics SET card_sessions=NULL,card_bounces=0,card_closed=0,card_duration_ms=0 WHERE site_id=?", id)
	check := func(at time.Time, want int64, bounces, closed, duration int64) {
		t.Helper()
		var sessions sql.NullInt64
		var b, c, d int64
		err := repo.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces,card_closed,card_duration_ms
			FROM hourly_metrics WHERE site_id=? AND bucket_hour=?`, id, at).Scan(&sessions, &b, &c, &d)
		if err != nil || sessions.Valid != (want >= 0) || (sessions.Valid && sessions.Int64 != want) || b != bounces || c != closed || d != duration {
			t.Fatalf("%v：得到 %+v/%d/%d/%d，期望 %d/%d/%d/%d：%v", at, sessions, b, c, d, want, bounces, closed, duration, err)
		}
	}
	if err := repo.backfillRecentOverviewHours(ctx, now); err != nil {
		t.Fatal(err)
	}
	check(first.Add(-time.Hour), -1, 0, 0, 0)
	check(first, 1, 1, 0, 0)
	check(hour, 1, 1, 0, 0)
	check(hour.Add(time.Hour), -1, 0, 0, 0)
	check(current, -1, 0, 0, 0)

	// 多实例重启会重复领取同一个小时。让两次回填与迟到的第二次浏览、首次离开争用这条记录。
	exec("UPDATE hourly_metrics SET card_sessions=NULL WHERE site_id=? AND bucket_hour=?", id, hour)
	start := make(chan struct{})
	work := []func() error{
		func() error { return repo.backfillOverviewSessionHour(ctx, id, hour) },
		func() error { return repo.backfillOverviewSessionHour(ctx, id, hour) },
		func() error { return write(current.Add(time.Minute), "late", "target") },
		func() error {
			return repo.ApplySessionPageLeave(ctx, id, 0, "target", "target", "leave", 2300, 80, now)
		},
	}
	type result struct {
		i   int
		err error
	}
	done := make(chan result, len(work))
	for i, run := range work {
		go func() { <-start; done <- result{i, run()} }()
	}
	close(start)
	var retry []int
	for range work {
		r := <-done
		if r.err != nil {
			var conflict *mysql.MySQLError
			if !errors.As(r.err, &conflict) || (conflict.Number != 1020 && conflict.Number != 1213) {
				t.Errorf("并发任务 %d 失败：%v", r.i, r.err)
				continue
			}
			retry = append(retry, r.i)
		}
	}
	if t.Failed() {
		return
	}
	// 队列会重投回滚的事件，后台会重试未完成的小时。这里只重放明确回滚的并发冲突。
	for _, i := range retry {
		if err := work[i](); err != nil {
			t.Fatal(err)
		}
	}
	check(hour, 1, 0, 1, 2300)
	// 已覆盖小时的保存周期独立于会话明细。
	exec("DELETE FROM sessions WHERE site_id=? AND session_key='target'", id)
	if err := repo.backfillOverviewSessionHour(ctx, id, hour); err != nil {
		t.Fatal(err)
	}
	check(hour, 1, 0, 1, 2300)
	exec("DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", id, hour)
	if err := repo.backfillOverviewSessionHour(ctx, id, hour); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := repo.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", id, hour).Scan(&n); err != nil || n != 0 {
		t.Fatalf("已清理的小时被重建：行数 %d，错误 %v", n, err)
	}
}
