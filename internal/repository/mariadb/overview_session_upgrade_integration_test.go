//go:build integration

package mariadb_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/repository/mariadb"
)

func TestOverviewSessionUpgradeFrom024(t *testing.T) {
	repo, backfill := mariadb.OpenOverview024ForTest(t)
	ctx := t.Context()
	db := repo.DB()
	exec := func(query string, args ...any) sql.Result {
		t.Helper()
		r, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	id, err := exec(`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('升级测试','test.invalid','UTC',REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`).LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if count(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE()
		AND table_name='hourly_metrics' AND column_name='card_sessions'`) != 0 {
		t.Fatal("旧库不应存在概况会话字段")
	}
	today := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 3)
	yesterday := today.AddDate(0, 0, -1)
	morning := yesterday.Add(2 * time.Hour)
	evening := yesterday.Add(18 * time.Hour)
	now := today.Add(12*time.Hour + 30*time.Minute)
	for _, old := range []struct {
		key      string
		at       time.Time
		ended    any
		duration int
	}{{"past", yesterday.AddDate(0, 0, -5), nil, 0}, {"morning", morning, nil, 1200},
		{"evening", evening, evening.Add(time.Minute), 6000}, {"today", today.Add(9 * time.Hour), nil, 0}} {
		exec(`INSERT INTO sessions(site_id,session_key,visitor_key,started_at,last_seen_at,ended_at,entry_path,
			page_views,duration_ms,ip_hash,ip_version,source_type) VALUES(?,?,?,?,?,?,'/',1,?,?,4,'direct')`,
			id, old.key, old.key, old.at, old.at, old.ended, old.duration, old.key)
	}
	// 先在真正的旧表里写入互相可核对的明细和聚合；此时不能调用依赖 025 字段的新采集路径。
	for _, query := range []string{
		`INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,ip_hash,ip_version)
			SELECT site_id,session_key,session_key,id,visitor_key,started_at,'/','test.invalid','direct',ip_hash,4 FROM sessions WHERE site_id=?`,
		`INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket)
			SELECT site_id,visitor_key,started_at,DATE(started_at) FROM sessions WHERE site_id=?`,
		`INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key,first_page_id)
			SELECT site_id,DATE(event_time),event_time,kind,visitor_key,id FROM page_views
			CROSS JOIN (SELECT 'i' kind UNION ALL SELECT 'v') k WHERE site_id=?`,
		`INSERT INTO metric_identity_days(site_id,bucket_date,kind,identity_key,first_page_id)
			SELECT site_id,bucket_date,kind,identity_key,first_page_id FROM metric_identity_hours WHERE site_id=?`,
		`INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
			SELECT site_id,started_at,1,1,1,1,started_at FROM sessions WHERE site_id=?`,
		`INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,sessions_closed,total_duration_ms,updated_at)
			SELECT site_id,DATE(started_at),COUNT(*),COUNT(*),COUNT(*),COUNT(*),COUNT(*),COUNT(ended_at),
			SUM(IF(ended_at IS NULL,0,duration_ms)),MAX(started_at) FROM sessions WHERE site_id=? GROUP BY site_id,DATE(started_at)`,
	} {
		exec(query, id)
	}
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT COUNT(*) FROM hourly_metrics WHERE site_id=? AND card_sessions IS NULL", id); n != 4 {
		t.Fatalf("迁移启动后应保留 4 个未核验小时，实际 %d", n)
	}
	store := analytics.NewWithBaseURL(db, "")
	read := func() *analytics.OverviewBlock {
		t.Helper()
		filter := analytics.Filter{SiteID: id, Timezone: "UTC", Start: today.Format(time.DateOnly), End: today.Format(time.DateOnly), Now: now}
		report, err := store.V2Overview(ctx, filter)
		if err != nil {
			t.Fatal(err)
		}
		return report.Overview
	}
	checkUnknown := func(card analytics.Summary, pv, visits int64) {
		t.Helper()
		if card.PV != pv || card.Visits != visits || card.BounceRateAvailable || card.Coverage == nil ||
			card.Coverage.State != "partial" || card.Coverage.Reason != "incomplete_session_coverage" {
			t.Fatalf("旧小时应保留 PV=%d、访问次数=%d，且比率未知：%+v，覆盖 %+v", pv, visits, card, card.Coverage)
		}
	}
	checkCovered := func(card analytics.Summary, pv, visits int64, bounce, duration float64) {
		t.Helper()
		if card.PV != pv || card.Visits != visits || !card.BounceRateAvailable ||
			card.BounceRate != bounce || card.AvgDuration != duration || card.Coverage == nil || card.Coverage.Accuracy != "exact" {
			t.Fatalf("期望 PV/访问次数 %d/%d、跳出率/平均时长 %g/%g：%+v，覆盖 %+v", pv, visits, bounce, duration, card, card.Coverage)
		}
	}
	before := read()
	checkUnknown(before.Today, 1, 1)
	checkUnknown(before.Yesterday, 2, 2)
	checkUnknown(before.YesterdayAtNow, 1, 1)
	wire, err := json.Marshal(before)
	var cards map[string]json.RawMessage
	if err != nil || json.Unmarshal(wire, &cards) != nil {
		t.Fatalf("概况编码失败：%v", err)
	}
	for _, name := range []string{"today", "yesterday", "yesterday_at_now", "forecast"} {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(cards[name], &fields); err != nil || string(fields["bounce_rate"]) != "null" || string(fields["avg_duration"]) != "null" {
			t.Fatalf("%s 的未知指标必须为 null：%s", name, cards[name])
		}
	}
	late := mariadb.IngestEvent{SiteID: id, Timezone: "UTC", Time: today.Add(11 * time.Hour), EventID: "late", PageViewID: "late",
		SessionKey: "morning", VisitorKey: "morning", IPHash: "morning", IPVersion: 4, Path: "/", SourceType: "direct"}
	leave := func(page string, duration int64, at time.Time) error {
		return repo.ApplySessionPageLeave(ctx, id, 0, "morning", page, "leave-"+page, duration, 80, at)
	}
	if err := leave("late", 800, late.Time); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("先于浏览到达的离开应可重投：%v", err)
	}
	if err := repo.ApplyPageView(ctx, late); err != nil {
		t.Fatal(err)
	}
	if err := leave("late", 800, late.Time); err != nil {
		t.Fatal(err)
	}
	pending := read()
	checkUnknown(pending.Today, 2, 1)
	checkUnknown(pending.Yesterday, 2, 2)
	checkUnknown(pending.YesterdayAtNow, 1, 1)

	// 固定最早小时的行锁，让后台先提交较晚小时。在未完成的回填旁发起真正的三卡查询。
	lock, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	var visits int
	if err := lock.QueryRowContext(ctx, "SELECT visits FROM hourly_metrics WHERE site_id=? AND bucket_hour=? FOR UPDATE", id, morning).Scan(&visits); err != nil {
		t.Fatal(err)
	}
	batch, cancel := context.WithTimeout(ctx, 10*time.Second)
	done := make(chan struct{})
	var batchErr error
	go func() { defer close(done); batchErr = backfill(batch, now) }()
	defer func() { lock.Rollback(); cancel(); <-done }()
	for count("SELECT COUNT(card_sessions) FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", id, evening) == 0 {
		select {
		case <-done:
			t.Fatalf("较晚小时未回填：%v", batchErr)
		case <-time.After(10 * time.Millisecond):
		}
	}
	during := read()
	checkCovered(during.Today, 2, 1, 1, 0)
	checkUnknown(during.Yesterday, 2, 2)
	checkUnknown(during.YesterdayAtNow, 1, 1)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	<-done
	if batchErr != nil {
		t.Fatal(batchErr)
	}
	after := read()
	checkCovered(after.Today, 2, 1, 1, 0)
	checkCovered(after.Yesterday, 2, 2, 0.5, 4)
	checkCovered(after.YesterdayAtNow, 1, 1, 0, 2)
	for range 2 {
		// 较早发生的另一页离开在回填后才到达；重复投递不能再增加已结束会话数或时长。
		if err := leave("morning", 2000, morning.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := repo.ApplyPageView(ctx, late); err != nil {
			t.Fatal(err)
		}
		if err := mariadb.Migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
		if err := backfill(ctx, now); err != nil {
			t.Fatal(err)
		}
		got := read()
		checkCovered(got.Today, 2, 1, 1, 0)
		checkCovered(got.Yesterday, 2, 2, 0.5, 5)
		checkCovered(got.YesterdayAtNow, 1, 1, 0, 4)
	}
	if n := count("SELECT COUNT(card_sessions) FROM hourly_metrics WHERE site_id=? AND bucket_hour<?", id, yesterday); n != 0 {
		t.Fatalf("近期回填不应重算更早的小时，实际 %d", n)
	}
}
