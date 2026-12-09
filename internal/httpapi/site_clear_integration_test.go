//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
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

func TestLatestSiteClearIsReadOnlyAndRetryBoundToJob(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, owner := reportTestSession(t, store)
	ctx := t.Context()
	const path = `/api/admin/sites/1/clear-data`
	read := func(session string, status int) domain.SiteDataClearJob {
		t.Helper()
		w := adminRequest(handler, http.MethodGet, path+"/latest", session, "", false)
		var job domain.SiteDataClearJob
		if w.Code != status || (status == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &job) != nil) ||
			(status == http.StatusNoContent && w.Body.Len() != 0) {
			t.Fatalf("latest HTTP %d, want %d: %s", w.Code, status, w.Body.String())
		}
		return job
	}
	post := func(session, body string, status int) domain.SiteDataClearJob {
		t.Helper()
		w := adminRequest(handler, http.MethodPost, path, session, body, true)
		var job domain.SiteDataClearJob
		if w.Code != status || (status == http.StatusAccepted && json.Unmarshal(w.Body.Bytes(), &job) != nil) {
			t.Fatalf("clear POST HTTP %d, want %d: %s", w.Code, status, w.Body.String())
		}
		return job
	}
	read("", http.StatusUnauthorized)
	read(owner, http.StatusNoContent)
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at)
		SELECT 'reader','Reader',password_hash,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3) FROM users WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	u, hash, err := store.FindUser(ctx, "reader")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := store.CreateAuthSession(ctx, u.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	const confirmation = `{"confirmation":"localhost"}`
	job := post(owner, confirmation, http.StatusAccepted)
	read(reader, http.StatusNotFound)
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(1,?,'viewer',UTC_TIMESTAMP(3))`, u.ID); err != nil {
		t.Fatal(err)
	}
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	claim := func() domain.SiteDataClearJob {
		t.Helper()
		j, ok, err := mariadb.ClaimSiteDataClearJob(ctx, conn)
		if err != nil || !ok || j.ID != job.ID {
			t.Fatalf("claim job: %+v, found=%v, err=%v", j, ok, err)
		}
		return j
	}
	claim()
	if j := read(reader, http.StatusOK); j.ID != job.ID || j.Status != "running" {
		t.Fatalf("viewer read: %+v", j)
	}
	if err := mariadb.FailSiteDataClear(ctx, conn, job.ID, nil); err != nil {
		t.Fatal(err)
	}
	retry := fmt.Sprintf(`{"confirmation":"localhost","retry_job_id":%d}`, job.ID)
	post(reader, retry, http.StatusForbidden)
	post(owner, fmt.Sprintf(`{"confirmation":"localhost","retry_job_id":%d}`, job.ID+1), http.StatusConflict)
	for _, session := range []string{reader, owner} {
		if j := read(session, http.StatusOK); j.Status != "failed" || j.ID != job.ID || j.Attempts != 1 {
			t.Fatalf("read restarted a failed task: %+v", j)
		}
	}
	if j := post(owner, retry, http.StatusAccepted); j.ID != job.ID || j.Attempts != 2 {
		t.Fatalf("retry did not resume the confirmed job: %+v", j)
	}
	post(owner, retry, http.StatusConflict)
	if err := mariadb.CompleteSiteDataClear(ctx, conn, claim()); err != nil {
		t.Fatal(err)
	}
	before, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	post(owner, retry, http.StatusConflict)
	if j := read(reader, http.StatusOK); j.ID != job.ID || j.Attempts != 2 || j.Status != "complete" {
		t.Fatalf("stale retry changed the completed task: %+v", j)
	}
	after, err := store.SiteForUser(ctx, 1, 1)
	if err != nil || after.ClearingAt != nil || before.AnalyticsEpoch != after.AnalyticsEpoch {
		t.Fatalf("stale retry opened a new clear: epoch=%d, err=%v", after.AnalyticsEpoch, err)
	}
	next := post(owner, confirmation, http.StatusAccepted)
	if j := read(reader, http.StatusOK); j.ID != next.ID || j.ID <= job.ID || j.SiteID != 1 {
		t.Fatalf("latest did not select the newest job: %+v", j)
	}
}

func TestInterruptedSiteClearPreparationCanBeConfirmedAgain(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := store.ScheduleSiteDataClear(ctx, 1, 1, "localhost", func(context.Context, domain.Site) error {
		cancel()
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted preparation: %v", err)
	}
	const path = `/api/admin/sites/1/clear-data`
	latest := func() domain.SiteDataClearJob {
		t.Helper()
		w := adminRequest(handler, http.MethodGet, path+"/latest", session, "", false)
		var job domain.SiteDataClearJob
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &job) != nil {
			t.Fatalf("latest HTTP %d", w.Code)
		}
		return job
	}
	j := latest()
	if j.Status != "preparing" || j.Attempts != 1 {
		t.Fatalf("interrupted task not persisted: %+v", j)
	}
	body := fmt.Sprintf(`{"confirmation":"localhost","retry_job_id":%d}`, j.ID)
	if w := adminRequest(handler, http.MethodPost, path, session, body, true); w.Code != http.StatusConflict {
		t.Fatalf("retry while preparation could still be active: HTTP %d", w.Code)
	}
	if _, err := store.DB().ExecContext(t.Context(), `UPDATE site_data_clear_jobs SET created_at=UTC_TIMESTAMP(3)-INTERVAL 1 MINUTE WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	if stale := latest(); stale.Status != "failed" || stale.Attempts != 1 || stale.ID != j.ID {
		t.Fatalf("expired preparation not available for explicit retry: %+v", stale)
	}
	if w := adminRequest(handler, http.MethodPost, path, session, body, true); w.Code != http.StatusAccepted {
		t.Fatalf("resume interrupted preparation: HTTP %d", w.Code)
	}
	if resumed := latest(); resumed.ID != j.ID || resumed.Attempts != 2 || resumed.Status != "scheduled" || resumed.StartedAt != nil {
		t.Fatalf("resumed task: %+v", resumed)
	}
}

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
	retried, err := store.ScheduleSiteDataClear(ctx, 1, 1, site.Domain, nil)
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
