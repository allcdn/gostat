//go:build integration

package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	hll "github.com/axiomhq/hyperloglog"
	_ "github.com/go-sql-driver/mysql"

	"gostat/internal/domain"
)

func TestFreshDatabaseMigration(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_FRESH_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_FRESH_DSN is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	columns, err := db.QueryContext(ctx, `SHOW COLUMNS FROM users`)
	if err != nil {
		t.Fatal(err)
	}
	defer columns.Close()
	foundUsername := false
	for columns.Next() {
		var field, columnType string
		var nullable, key string
		var defaultValue sql.NullString
		var extra string
		if err := columns.Scan(&field, &columnType, &nullable, &key, &defaultValue, &extra); err != nil {
			t.Fatal(err)
		}
		if field == "username" {
			foundUsername = true
		}
		if field == "email" {
			t.Fatal("fresh database still has email column")
		}
	}
	if !foundUsername {
		t.Fatal("fresh database missing username column")
	}
	siteColumns, err := db.QueryContext(ctx, `SHOW COLUMNS FROM sites`)
	if err != nil {
		t.Fatal(err)
	}
	defer siteColumns.Close()
	foundEpoch, foundClearing := false, false
	foundLegacyRetention := false
	for siteColumns.Next() {
		var field, columnType string
		var nullable, key string
		var defaultValue sql.NullString
		var extra string
		if err := siteColumns.Scan(&field, &columnType, &nullable, &key, &defaultValue, &extra); err != nil {
			t.Fatal(err)
		}
		switch field {
		case "analytics_epoch":
			foundEpoch = true
		case "clearing_at":
			foundClearing = true
		case "deleted_at":
			t.Fatal("fresh database still contains deleted_at")
		case "raw_event_retention_days", "detail_retention_days", "aggregate_retention_days", "ip_fact_retention_days", "visitor_retention_days":
			foundLegacyRetention = true
		}
	}
	if !foundEpoch || !foundClearing || foundLegacyRetention {
		t.Fatal("fresh database has incorrect site data clear or legacy retention columns")
	}
	var redundantTables int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.TABLES
		WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN
		('event_definitions','event_facts','conversion_definitions','conversion_facts','click_facts','report_bookmarks')`).Scan(&redundantTables); err != nil || redundantTables != 0 {
		t.Fatalf("redundant tables=%d err=%v", redundantTables, err)
	}
	for _, idx := range []struct{ table, name, columns string }{
		{"page_views", "idx_page_report_window", "site_id,is_robot,event_time,ip_address,visitor_key"},
		{"sessions", "idx_session_entry_window", "site_id,report_entry_kind,started_at,id,visitor_key"},
	} {
		var columns string
		if err := db.QueryRowContext(ctx, `SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX)
			FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND INDEX_NAME=?`,
			idx.table, idx.name).Scan(&columns); err != nil || columns != idx.columns {
			t.Fatalf("%s 索引列=%q，错误=%v", idx.name, columns, err)
		}
	}
	var redundantIndexes int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA=DATABASE() AND
		((TABLE_NAME='sessions' AND INDEX_NAME='idx_sessions_site_visitor') OR
		 (TABLE_NAME='hourly_metrics' AND INDEX_NAME='idx_hourly_bucket') OR
		 (TABLE_NAME='sites' AND INDEX_NAME='idx_sites_domain'))`).Scan(&redundantIndexes); err != nil || redundantIndexes != 0 {
		t.Fatalf("redundant indexes=%d err=%v", redundantIndexes, err)
	}
	store := &Store{db: db}
	loginSuffix, err := store.AdminLoginSuffix(ctx)
	if err != nil || loginSuffix != domain.DefaultAdminLoginSuffix {
		t.Fatalf("default admin login suffix=%q err=%v", loginSuffix, err)
	}
	if saved, err := store.SaveAdminLoginSuffix(ctx, "manage-test-7f3k"); err != nil || saved != "manage-test-7f3k" {
		t.Fatalf("save admin login suffix=%q err=%v", saved, err)
	}
	if loginSuffix, err = store.AdminLoginSuffix(ctx); err != nil || loginSuffix != "manage-test-7f3k" {
		t.Fatalf("read admin login suffix=%q err=%v", loginSuffix, err)
	}
	defer func() {
		_, _ = store.SaveAdminLoginSuffix(context.Background(), domain.DefaultAdminLoginSuffix)
	}()
	settings, err := store.GlobalSettings(ctx)
	if err != nil {
		t.Fatalf("read default global settings: %v", err)
	}
	want := domain.DefaultGlobalSettings()
	if settings.RawEventRetentionDays != want.RawEventRetentionDays ||
		settings.DetailRetentionDays != want.DetailRetentionDays ||
		settings.AggregateRetentionDays != want.AggregateRetentionDays ||
		settings.IPFactRetentionDays != want.IPFactRetentionDays ||
		settings.VisitorRetentionDays != want.VisitorRetentionDays {
		t.Fatalf("default global settings = %+v, want %+v", settings, want)
	}

	updated := domain.GlobalSettings{
		RawEventRetentionDays:  120,
		DetailRetentionDays:    240,
		AggregateRetentionDays: 365,
		IPFactRetentionDays:    60,
		VisitorRetentionDays:   730,
	}
	if err := store.UpdateGlobalSettings(ctx, updated); err != nil {
		t.Fatalf("update global settings: %v", err)
	}
	defer func() {
		if err := store.UpdateGlobalSettings(context.Background(), want); err != nil {
			t.Error(err)
		}
	}()
	settings, err = store.GlobalSettings(ctx)
	if err != nil {
		t.Fatalf("read updated global settings: %v", err)
	}
	if settings.RawEventRetentionDays != updated.RawEventRetentionDays ||
		settings.DetailRetentionDays != updated.DetailRetentionDays ||
		settings.AggregateRetentionDays != updated.AggregateRetentionDays ||
		settings.IPFactRetentionDays != updated.IPFactRetentionDays ||
		settings.VisitorRetentionDays != updated.VisitorRetentionDays {
		t.Fatalf("updated global settings = %+v, want %+v", settings, updated)
	}

	defaultLimits := domain.RuntimeLimits{
		CollectRatePerMinute: 600, CollectPeerRatePerMinute: 240000,
		LoginRatePerMinute: 20, QueryRatePerMinute: 240, ExportRatePerMinute: 12,
	}
	limits, err := store.RuntimeLimits(ctx, defaultLimits)
	if err != nil || limits != defaultLimits {
		t.Fatalf("default runtime limits = %+v, %v", limits, err)
	}
	updatedLimits := domain.RuntimeLimits{
		CollectRatePerMinute: 1200, CollectPeerRatePerMinute: 480000,
		LoginRatePerMinute: 30, QueryRatePerMinute: 360, ExportRatePerMinute: 18,
	}
	if err := store.SaveRuntimeLimits(ctx, updatedLimits); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = store.SaveRuntimeLimits(context.Background(), defaultLimits)
	}()
	limits, err = store.RuntimeLimits(ctx, defaultLimits)
	if err != nil || limits != updatedLimits {
		t.Fatalf("updated runtime limits = %+v, %v", limits, err)
	}
}

func TestPageViewIngestRecordsFirstVisitWithoutCountingPageViews(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	publicKey, err := randomHex(16)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 16, 1, 0, 0, time.UTC)
	result, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('ingest test','ingest-test.example','Asia/Shanghai',?,?,?)`, publicKey, now, now)
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	visitorKey, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	sessionKey, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	firstEventID, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	firstPageViewID, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	event := IngestEvent{
		SiteID: siteID, EventID: firstEventID, PageViewID: firstPageViewID,
		EventName: "page_view", Time: now.Add(-time.Minute), URL: "https://ingest-test.example/first",
		Path: "https://ingest-test.example/first", Host: "ingest-test.example", SourceType: "direct",
		IPHash: strings.Repeat("a", 64), IPAddress: "203.0.113.10", IPVersion: 4,
		VisitorKey: visitorKey, SessionKey: sessionKey,
	}
	store := &Store{db: db}
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatalf("insert first page view: %v", err)
	}
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatalf("replay first page view: %v", err)
	}

	secondEventID, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	secondPageViewID, err := randomHex(32)
	if err != nil {
		t.Fatal(err)
	}
	event.EventID = secondEventID
	event.PageViewID = secondPageViewID
	event.Time = now
	event.Path = "https://ingest-test.example/second"
	event.URL = event.Path
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatalf("insert returning page view: %v", err)
	}

	var pageViews, newVisitors, oldVisitors, firstSeenCount int64
	var firstSeen time.Time
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_views WHERE site_id=? AND visitor_key=?`, siteID, visitorKey).Scan(&pageViews); err != nil {
		t.Fatal(err)
	}
	const localDay = "2026-11-28"
	if err := db.QueryRowContext(ctx, `SELECT new_visitors,old_visitors FROM daily_metrics WHERE site_id=? AND bucket_date=?`, siteID, localDay).Scan(&newVisitors, &oldVisitors); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),MIN(first_valid_at) FROM visitor_first_seen WHERE site_id=? AND visitor_key=?`, siteID, visitorKey).Scan(&firstSeenCount, &firstSeen); err != nil {
		t.Fatal(err)
	}
	if pageViews != 2 || newVisitors != 1 || oldVisitors != 0 || firstSeenCount != 1 || !firstSeen.Equal(event.Time.Add(-time.Minute)) {
		t.Fatalf("page_views=%d new=%d old=%d first_seen_rows=%d first_seen=%s", pageViews, newVisitors, oldVisitors, firstSeenCount, firstSeen)
	}
	// 明细过期后，保留的首次访问事实仍可识别该访客。
	if _, err := db.ExecContext(ctx, `INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket) VALUES(?,?,?,?)`, siteID, "returning", now.AddDate(0, 0, -9), "2026-11-19"); err != nil {
		t.Fatal(err)
	}
	event.EventID, event.PageViewID, event.VisitorKey, event.SessionKey = "again", "again", "returning", "return-session"
	event.IPHash, event.IPAddress = strings.Repeat("b", 64), "203.0.113.11"
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	leave := func(page, session, id string, ms int64) error {
		return store.ApplySessionPageLeave(ctx, siteID, 0, session, page, id, ms, 0, now.Add(time.Second))
	}
	if err := leave("later", "later-session", "early-leave", 9); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("leave before PV must be retriable: %v", err)
	}
	if err := leave(firstPageViewID, "other-session", "wrong", 100); err != nil {
		t.Fatal(err)
	}
	if err := leave(firstPageViewID, sessionKey, "bad-duration", -1); err == nil {
		t.Fatal("invalid storage write was acknowledged")
	}
	for _, item := range []struct {
		page, id string
		ms       int64
	}{{firstPageViewID, "exit-1", 100}, {firstPageViewID, "exit-1", 100}, {firstPageViewID, "exit-duplicate", 100}, {secondPageViewID, "exit-2", 200}} {
		if err := leave(item.page, sessionKey, item.id, item.ms); err != nil {
			t.Fatal(err)
		}
	}
	event.EventID, event.PageViewID, event.VisitorKey, event.SessionKey = "robot", "robot", "robot-visitor", "robot-session"
	event.IsRobot = true
	event.IPHash, event.IPAddress = strings.Repeat("c", 64), "203.0.113.12"
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := leave("robot", "robot-session", "robot-leave", 999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("robot page leave must not find a detail page: %v", err)
	}
	check := func(query string, want int64, args ...any) {
		t.Helper()
		var got int64
		if err := db.QueryRowContext(ctx, query, append([]any{siteID}, args...)...).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s: got %d, want %d", query, got, want)
		}
	}
	check(`SELECT COUNT(*) FROM daily_metrics WHERE site_id=? AND bucket_date=? AND pv=3 AND uv=2 AND ip=2 AND visits=2 AND new_visitors=1 AND old_visitors=1 AND total_duration_ms=300 AND sessions_closed=1`, 1, localDay)
	check(`SELECT COUNT(*) FROM hourly_metrics WHERE site_id=? AND pv=3 AND uv=2 AND ip=2 AND visits=2`, 1)
	check(`SELECT COUNT(*) FROM dimension_daily WHERE site_id=? AND dimension='host' AND pv=3 AND uv=2 AND ip=2`, 1)
	check(`SELECT COUNT(*) FROM visitor_first_seen WHERE site_id=?`, 2)
	check(`SELECT COUNT(*) FROM ip_dimensions WHERE site_id=?`, 2)
	check(`SELECT COUNT(*) FROM page_leave_events WHERE site_id=?`, 2)
	check(`SELECT COUNT(*) FROM spider_events WHERE site_id=?`, 1)
	event.EventID, event.PageViewID, event.VisitorKey, event.SessionKey = "later", "later", "v3", "later-session"
	event.IsRobot = false
	event.Time = now.AddDate(0, 0, 1)
	if err := store.ApplyPageView(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := leave("later", "later-session", "early-leave", 9); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, 11, 29, 0, 0, 0, 0, loc)
	if n, err := store.ExpireIPBatch(ctx, siteID, loc, cutoff, cutoff); err != nil || n != 5 {
		t.Fatalf("IP expiry changed %d rows: %v", n, err)
	}
	if n, err := store.ExpireIPBatch(ctx, siteID, loc, cutoff, cutoff); err != nil || n != 0 {
		t.Fatalf("repeated IP expiry changed %d rows: %v", n, err)
	}
	check(`SELECT COUNT(*) FROM page_views WHERE site_id=? AND ip_address<>''`, 1)
	var encoded []byte
	if err := db.QueryRowContext(ctx, `SELECT sketch FROM ip_sketches WHERE site_id=? AND bucket_date=?`, siteID, localDay).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	sketch := hll.New14()
	if err := sketch.UnmarshalBinary(encoded); err != nil || sketch.Estimate() != 2 {
		t.Fatalf("archived IP estimate=%d: %v", sketch.Estimate(), err)
	}
}
