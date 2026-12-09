//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	"gostat/internal/retention"
	"gostat/internal/spiderstats"
)

func TestSiteDataClearAndHardDelete(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		key := fmt.Sprintf("clear-event-%d", i)
		if err := store.ApplyPageView(ctx, mariadb.IngestEvent{
			SiteID: 1, AnalyticsEpoch: site.AnalyticsEpoch, Timezone: site.Timezone, Time: time.Now().UTC().Add(time.Duration(i) * time.Second),
			EventID: key, PageViewID: key, SessionKey: "clear-session", VisitorKey: "clear-visitor",
			UserAgent: "clear-test", IPHash: strings.Repeat("a", 64), IPAddress: "192.0.2.10", IPVersion: 4,
			SourceType: "direct", URL: "https://localhost/clear", Path: "/clear", Host: "localhost",
		}); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: 1, AnalyticsEpoch: site.AnalyticsEpoch, Time: time.Now().UTC(),
		EventID: "clear-robot", PageViewID: "clear-robot", SessionKey: "robot", VisitorKey: "robot", IsRobot: true,
		Path: "/robot", Browser: "bot", IPAddress: "192.0.2.12", IPVersion: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := spiderstats.Step(ctx, store.DB(), 1); err != nil {
		t.Fatal(err)
	}
	bad := adminRequest(handler, http.MethodPost, "/api/admin/sites/1/clear-data", session, `{"confirmation":"wrong"}`, true)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("wrong confirmation status=%d body=%s", bad.Code, bad.Body.String())
	}
	confirmation, err := json.Marshal(map[string]string{"confirmation": site.Domain})
	if err != nil {
		t.Fatal(err)
	}
	created := adminRequest(handler, http.MethodPost, "/api/admin/sites/1/clear-data", session, string(confirmation), true)
	var job domain.SiteDataClearJob
	if created.Code != http.StatusAccepted || json.Unmarshal(created.Body.Bytes(), &job) != nil || job.ID <= 0 || job.Status != "scheduled" {
		t.Fatalf("create clear job: %d %s", created.Code, created.Body.String())
	}
	clearing, err := store.SiteForUser(ctx, 1, 1)
	if err != nil || clearing.ClearingAt == nil || clearing.AnalyticsEpoch != site.AnalyticsEpoch+1 {
		t.Fatalf("site not marked clearing: %+v err=%v", clearing, err)
	}
	collectBody := fmt.Sprintf(`{"site_id":%q,"event_name":"page_view","event_id":"blocked-event","page_view_id":"blocked-page","visitor_id":"blocked-visitor","session_id":"blocked-session","url":"https://localhost/","path":"/","host":"localhost"}`, site.PublicKey)
	blocked := adminRequest(handler, http.MethodPost, "/api/collect", "", collectBody, false)
	if blocked.Code != http.StatusServiceUnavailable || !strings.Contains(blocked.Body.String(), "site_data_clearing") {
		t.Fatalf("collection during clear: %d %s", blocked.Code, blocked.Body.String())
	}

	// 在独占测试库中让首次进度写入失败，随后重试同一个清空任务。
	tables := []string{
		"metric_identity_days", "metric_identity_hours", "site_metric_identity_coverage", "dimension_identity_days", "page_leave_events",
		"spider_events", "visitor_first_seen", "ip_sketches", "daily_metrics", "hourly_metrics", "dimension_daily",
		"ip_dimensions", "page_views", "sessions", "spider_daily", "spider_members", "spider_words", "spider_rollup_state",
	}
	countRows := func(table string) int64 {
		t.Helper()
		var n int64
		if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE site_id=1").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firstBatch := countRows("metric_identity_days")
	if firstBatch == 0 {
		t.Fatal("expected identity rows before clear")
	}
	var expectedTotal int64
	for _, table := range tables {
		expectedTotal += countRows(table)
	}
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER fail_clear_progress BEFORE UPDATE ON site_data_clear_jobs
		FOR EACH ROW BEGIN IF NEW.deleted_rows>OLD.deleted_rows THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test progress failure'; END IF; END`); err != nil {
		t.Fatal(err)
	}
	store.DB().SetMaxOpenConns(1)
	runRetention(t, retention.Service{DB: store.DB()})
	waitRetention(t, func() bool {
		current, err := store.SiteDataClearJobForUser(ctx, 1, 1, job.ID)
		return err == nil && current.Status == "failed" && current.DeletedRows == 0
	})
	if retained := countRows("metric_identity_days"); retained != firstBatch {
		t.Fatalf("unrecorded batch removed rows: retained=%d want=%d", retained, firstBatch)
	}
	if _, err := store.DB().ExecContext(ctx, "DROP TRIGGER fail_clear_progress"); err != nil {
		t.Fatal(err)
	}
	retried, err := store.ScheduleSiteDataClear(ctx, 1, 1)
	if err != nil || retried.ID != job.ID || retried.Status != "scheduled" {
		t.Fatalf("retry=%+v err=%v", retried, err)
	}
	waitRetention(t, func() bool {
		read := adminRequest(handler, http.MethodGet, fmt.Sprintf("/api/admin/sites/1/clear-data/%d", job.ID), session, "", false)
		var current domain.SiteDataClearJob
		return read.Code == http.StatusOK && json.Unmarshal(read.Body.Bytes(), &current) == nil && current.Status == "complete" && current.DeletedRows == expectedTotal
	})
	cleared, err := store.SiteForUser(ctx, 1, 1)
	if err != nil || cleared.ClearingAt != nil || cleared.AnalyticsEpoch != site.AnalyticsEpoch+1 {
		t.Fatalf("site not restored after clear: %+v err=%v", cleared, err)
	}
	for _, table := range tables {
		if count := countRows(table); count != 0 {
			t.Fatalf("%s count=%d", table, count)
		}
	}
	var clearAudits int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs
		WHERE target_type='site' AND target_id=1 AND action='site.data.clear.complete'`).Scan(&clearAudits); err != nil || clearAudits != 1 {
		t.Fatalf("clear completion audit=%d err=%v", clearAudits, err)
	}

	if err := store.ApplyPageView(ctx, mariadb.IngestEvent{
		SiteID: 1, AnalyticsEpoch: cleared.AnalyticsEpoch, Timezone: cleared.Timezone, Time: time.Now().UTC(),
		EventID: "after-clear", PageViewID: "after-clear", SessionKey: "after-session", VisitorKey: "after-visitor",
		UserAgent: "after-clear", IPHash: strings.Repeat("b", 64), IPAddress: "192.0.2.11", IPVersion: 4,
		SourceType: "direct", URL: "https://localhost/after", Path: "/after", Host: "localhost",
	}); err != nil {
		t.Fatalf("new collection after clear: %v", err)
	}

	removed := adminRequest(handler, http.MethodDelete, "/api/admin/sites/1", session, "", true)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("hard delete site: %d %s", removed.Code, removed.Body.String())
	}
	var sites, members int
	if err := store.DB().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM sites WHERE id=1),
		(SELECT COUNT(*) FROM site_members WHERE site_id=1)`).Scan(&sites, &members); err != nil {
		t.Fatal(err)
	}
	if sites != 0 || members != 0 {
		t.Fatalf("hard delete left site metadata: sites=%d members=%d", sites, members)
	}
	waitRetention(t, func() bool {
		var remaining, audits int
		err := store.DB().QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM sessions WHERE site_id=1)+
			(SELECT COUNT(*) FROM page_views WHERE site_id=1),
			(SELECT COUNT(*) FROM audit_logs WHERE target_type='site' AND target_id=1 AND action='site.delete.complete')`).Scan(&remaining, &audits)
		return err == nil && remaining == 0 && audits == 1
	})
}
