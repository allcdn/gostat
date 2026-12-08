//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	"gostat/internal/retention"
	"gostat/internal/spiderstats"
)

type savedRetention struct {
	JobID   int64                 `json:"job_id"`
	Version int64                 `json:"config_version"`
	Policy  domain.GlobalSettings `json:"retention"`
}

func waitRetention(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for retention")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func runRetention(t *testing.T, service retention.Service) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- service.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("stop worker: %v", err)
		}
	})
}

func TestRetentionSettingsJob(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	service := retention.Service{DB: store.DB()}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO auth_sessions(id,user_id,expires_at,created_at)
		VALUES(REPEAT('e',64),1,UTC_TIMESTAMP(3)-INTERVAL 1 DAY,UTC_TIMESTAMP(3)-INTERVAL 8 DAY)`); err != nil {
		t.Fatal(err)
	}
	if err := service.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var expiredSessions int
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_sessions WHERE id=REPEAT('e',64)`).Scan(&expiredSessions); err != nil || expiredSessions != 0 {
		t.Fatalf("expired session cleanup count=%d err=%v", expiredSessions, err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,received_at)
		VALUES(1,'old','old',1,UTC_TIMESTAMP(3)-INTERVAL 5 DAY),(1,'keep','keep',1,UTC_TIMESTAMP(3))`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO metric_identity_days(site_id,bucket_date,kind,identity_key)
		VALUES(1,UTC_DATE()-INTERVAL 40 DAY,'i','old-ip')`); err != nil {
		t.Fatal(err)
	}
	const body = `{"raw_event_retention_days":2,"detail_retention_days":180,"aggregate_retention_days":0,"ip_fact_retention_days":30,"visitor_retention_days":0}`
	save := adminRequest(handler, http.MethodPut, "/api/admin/global-settings", session, body, true)
	var saved savedRetention
	if save.Code != 200 || json.Unmarshal(save.Body.Bytes(), &saved) != nil || saved.JobID <= 0 || saved.Version != saved.JobID ||
		saved.Policy.RawEventRetentionDays != 2 || saved.Policy.UpdatedAt.IsZero() {
		t.Fatalf("save: %d %s", save.Code, save.Body.String())
	}
	read := func(id int64) (job mariadb.RetentionJob) {
		t.Helper()
		path := fmt.Sprintf("/api/admin/retention-jobs/%d", id)
		w := adminRequest(handler, http.MethodGet, path, session, "", false)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &job) != nil || job.ID != id {
			t.Fatalf("read job: %d %s", w.Code, w.Body.String())
		}
		return job
	}
	if job := read(saved.JobID); job.Status != "scheduled" || job.FinishedAt != nil {
		t.Fatalf("queued job: %+v", job)
	}
	runRetention(t, service)
	waitRetention(t, func() bool { return read(saved.JobID).Status == "complete" })
	if job := read(saved.JobID); job.DeletedRows != 2 || job.FinishedAt == nil {
		t.Fatalf("completed job: %+v", job)
	}
	var archived bool
	if err := store.DB().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ip_sketches WHERE site_id=1 AND algorithm=?)
		AND NOT EXISTS(SELECT 1 FROM metric_identity_days WHERE site_id=1 AND kind='i')`, domain.IPArchiveAlgorithm).Scan(&archived); err != nil || !archived {
		t.Fatalf("IP archive: archived=%t err=%v", archived, err)
	}
	var remaining string
	if err := store.DB().QueryRowContext(ctx, "SELECT GROUP_CONCAT(event_id) FROM page_leave_events WHERE site_id=1").Scan(&remaining); err != nil || remaining != "keep" {
		t.Fatalf("remaining=%q, err=%v", remaining, err)
	}
	// 工作器当前处于空闲状态，下一次定期扫描在六小时后。
	save = adminRequest(handler, http.MethodPut, "/api/admin/global-settings", session, body, true)
	var next savedRetention
	if save.Code != 200 || json.Unmarshal(save.Body.Bytes(), &next) != nil || next.JobID <= saved.JobID {
		t.Fatalf("second save: %d %s", save.Code, save.Body.String())
	}
	waitRetention(t, func() bool { return read(next.JobID).Status == "complete" })
	if job := read(next.JobID); job.DeletedRows != 0 {
		t.Fatalf("repeated pass: %+v", job)
	}
	for _, tc := range []struct {
		id, session string
		code        int
	}{{"0", session, 400}, {"invalid", session, 400}, {"999999", session, 404}, {"1", "", 401}} {
		w := adminRequest(handler, http.MethodGet, "/api/admin/retention-jobs/"+tc.id, tc.session, "", false)
		if w.Code != tc.code {
			t.Fatalf("read job %q: HTTP %d, want %d", tc.id, w.Code, tc.code)
		}
	}
}

func TestSpiderSummaryRetention(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	for _, age := range []int{40, 10, 0} {
		key := fmt.Sprintf("retention-bot-%d", age)
		if err := store.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: site.ID, AnalyticsEpoch: site.AnalyticsEpoch,
			Timezone: site.Timezone, Time: now.AddDate(0, 0, -age).UTC(), EventID: key, PageViewID: key, SessionKey: key, VisitorKey: key,
			Path: "/" + key, Browser: "bot", IsRobot: true, IPAddress: fmt.Sprintf("192.0.2.%d", age+1), IPVersion: 4}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := spiderstats.Step(ctx, store.DB(), site.ID); err != nil {
		t.Fatal(err)
	}
	check := func(wantDays, wantPages, wantIPs int) {
		t.Helper()
		var days, pages, ips, pageWords, ipWords int
		err := store.DB().QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM spider_daily WHERE site_id=1),
			(SELECT COUNT(*) FROM spider_members WHERE site_id=1 AND kind=0),
			(SELECT COUNT(*) FROM spider_members WHERE site_id=1 AND kind=1),
			(SELECT COUNT(*) FROM spider_words WHERE site_id=1 AND kind=0),
			(SELECT COUNT(*) FROM spider_words WHERE site_id=1 AND kind=1)`).Scan(&days, &pages, &ips, &pageWords, &ipWords)
		if err != nil || days != wantDays || pages != wantPages || ips != wantIPs || pageWords != wantPages || ipWords != wantIPs {
			t.Fatalf("actual days/members/words: %d %d %d %d %d: %v", days, pages, ips, pageWords, ipWords, err)
		}
	}
	check(3, 3, 2)
	if _, err := store.DB().ExecContext(ctx, `UPDATE app_settings SET setting_value=CASE setting_key WHEN 'ip_fact_retention_days' THEN '5' ELSE '20' END
		WHERE setting_key IN ('aggregate_retention_days','ip_fact_retention_days')`); err != nil {
		t.Fatal(err)
	}
	day := now.AddDate(0, 0, -40).Format(time.DateOnly)
	resp := adminRequest(handler, http.MethodGet, "/api/admin/v2/report/spider?site_id=1&start="+day+"&end="+day, session, "", false)
	var body struct{ Unavailable map[string]string }
	if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &body) != nil || body.Unavailable["spider"] != "spider_retention" {
		t.Fatalf("expired interval before physical cleanup: %d %s", resp.Code, resp.Body.String())
	}
	check(3, 3, 2)
	if err := (retention.Service{DB: store.DB()}).Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	check(2, 2, 1)
}

func TestRetentionSettingsValidationAndRefresh(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	get := func() savedRetention {
		t.Helper()
		w := adminRequest(handler, http.MethodGet, "/api/admin/global-settings", session, "", false)
		saved := savedRetention{Version: -1}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil {
			t.Fatalf("get settings: %d %s", w.Code, w.Body.String())
		}
		return saved
	}
	if got := get(); got.Version != 0 || got.Policy.DetailRetentionDays != 180 {
		t.Fatalf("fresh settings: %+v", got)
	}
	// 旧版策略即使不再符合 PUT 的校验规则，也必须能按保存值读取。
	for key, days := range map[string]int{"aggregate_retention_days": 10, "visitor_retention_days": 30} {
		if _, err := store.DB().ExecContext(ctx, `UPDATE app_settings SET setting_value=? WHERE setting_key=?`, days, key); err != nil {
			t.Fatal(err)
		}
	}
	result, err := store.DB().ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,started_at)
		VALUES(0,'config',UTC_TIMESTAMP(3),'scheduled',UTC_TIMESTAMP(3))`)
	if err != nil {
		t.Fatal(err)
	}
	legacyID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	legacy := get()
	if legacy.Version != legacyID || legacy.Policy.AggregateRetentionDays != 10 || legacy.Policy.VisitorRetentionDays != 30 {
		t.Fatalf("legacy settings: %+v", legacy)
	}
	valid := map[string]any{"raw_event_retention_days": 90, "detail_retention_days": 180, "aggregate_retention_days": 180,
		"visitor_retention_days": 30, "ip_fact_retention_days": 30}
	put := func(body map[string]any, want int) savedRetention {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := adminRequest(handler, http.MethodPut, "/api/admin/global-settings", session, string(data), true)
		if w.Code != want {
			t.Fatalf("PUT %s: %d %s", data, w.Code, w.Body.String())
		}
		var saved savedRetention
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &saved) != nil {
			t.Fatalf("invalid save response: %s", w.Body.String())
		}
		return saved
	}
	for key := range valid {
		body := maps.Clone(valid)
		delete(body, key)
		put(body, 400)
		body[key] = nil
		put(body, 400)
	}
	body := maps.Clone(valid)
	body["aggregate_retention_days"] = 179
	put(body, 400)
	var pointers, jobs int
	if err := store.DB().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM app_settings WHERE setting_key IN ('retention_job_id','retention_next_sweep_at')),
		(SELECT COUNT(*) FROM retention_runs)`).Scan(&pointers, &jobs); err != nil || pointers != 0 || jobs != 1 || get() != legacy {
		t.Fatalf("read or rejected PUT changed policy: pointers=%d jobs=%d err=%v", pointers, jobs, err)
	}
	saved := put(valid, 200)
	if saved.JobID <= legacyID || saved.Version != saved.JobID || get().Version != saved.JobID {
		t.Fatalf("finite aggregate equal to detail: %+v", saved)
	}
	valid["aggregate_retention_days"], valid["visitor_retention_days"] = 0, 0
	saved = put(valid, 200)
	if got := get(); got.Version != saved.JobID || got.Policy != saved.Policy || got.Policy.AggregateRetentionDays != 0 || got.Policy.VisitorRetentionDays != 0 {
		t.Fatalf("explicit zero: saved=%+v read=%+v", saved, got)
	}
	// 入队失败时，必须同时回滚设置修改和旧任务的替代状态。
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER fail_enqueue BEFORE INSERT ON retention_runs FOR EACH ROW
		SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='test enqueue failure'`); err != nil {
		t.Fatal(err)
	}
	valid["visitor_retention_days"] = 730
	put(valid, 500)
	job, err := store.RetentionJob(ctx, saved.JobID)
	if err != nil || job.Status != "scheduled" || get().Policy != saved.Policy || get().Version != saved.JobID {
		t.Fatalf("enqueue rollback: %+v err=%v", job, err)
	}
}

func TestRetentionSupersedesRunningAndLegacyJobs(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	service := retention.Service{DB: store.DB()}
	if err := store.BootstrapAdmin(ctx, "owner", "retention-test-password", "Owner"); err != nil {
		t.Fatal(err)
	}
	// 升级前的队列没有版本指针，因此只能获取最新策略。
	for _, q := range []string{
		`INSERT INTO retention_runs(site_id,category,cutoff,status,started_at) VALUES
			(0,'config',UTC_TIMESTAMP(3),'scheduled',UTC_TIMESTAMP(3)),(0,'config',UTC_TIMESTAMP(3),'scheduled',UTC_TIMESTAMP(3))`,
		`UPDATE app_settings SET setting_value='1' WHERE setting_key='raw_event_retention_days'`,
		`INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,received_at)
			VALUES(1,'old','old',1,UTC_TIMESTAMP(3)-INTERVAL 5 DAY)`,
	} {
		if _, err := store.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// 在领取任务后、首个批次执行前暂停，并使用此测试结构中的 sites 表。
	gate, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if _, err := gate.ExecContext(ctx, `LOCK TABLES sites WRITE`); err != nil {
		t.Fatal(err)
	}
	defer gate.ExecContext(ctx, `UNLOCK TABLES`)
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- service.Cleanup(workerCtx) }()
	waitRetention(t, func() bool {
		job, err := store.RetentionJob(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		return job.Status == "running"
	})
	other, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err := service.Cleanup(other); err != nil {
		t.Fatalf("second cleaner should yield the lock: %v", err)
	}
	next, err := store.ScheduleGlobalSettings(ctx, domain.DefaultGlobalSettings())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.ExecContext(ctx, `UNLOCK TABLES`); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		job, err := store.RetentionJob(ctx, id)
		if err != nil || job.Status != "superseded" || job.FinishedAt == nil || job.DeletedRows != 0 {
			t.Fatalf("superseded job %d: %+v, %v", id, job, err)
		}
	}
	if err := service.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	var kept int
	job, err := store.RetentionJob(ctx, next.ID)
	if err != nil || job.Status != "complete" || job.DeletedRows != 0 {
		t.Fatalf("replacement job: %+v, %v", job, err)
	}
	if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM page_leave_events`).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("extended retention lost a row: kept=%d, %v", kept, err)
	}
}

func TestRetentionConcurrentSaves(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	type result struct {
		id   int64
		days int
		err  error
	}
	const writers = 6
	results := make(chan result, writers)
	start := make(chan struct{})
	for i := range writers {
		go func() {
			<-start
			policy := domain.DefaultGlobalSettings()
			policy.RawEventRetentionDays = i + 1
			job, err := store.ScheduleGlobalSettings(ctx, policy)
			results <- result{job.ID, policy.RawEventRetentionDays, err}
		}()
	}
	close(start)
	var newest result
	saves := map[int64]int{}
	for range writers {
		res := <-results
		if res.err != nil {
			t.Error(res.err)
			continue
		}
		saves[res.id] = res.days
		if res.id > newest.id {
			newest = res
		}
	}
	policy, version, err := store.GlobalSettingsWithVersion(ctx)
	if err != nil || len(saves) != writers || version != newest.id || policy.RawEventRetentionDays != newest.days {
		t.Fatalf("concurrent saves: versions=%v current=%d policy=%+v err=%v", saves, version, policy, err)
	}
	for id := range saves {
		job, err := store.RetentionJob(ctx, id)
		if err != nil || id == version && (job.Status != "scheduled" || job.FinishedAt != nil) ||
			id != version && (job.Status != "superseded" || job.FinishedAt == nil) {
			t.Fatalf("job %d after concurrent saves: %+v %v", id, job, err)
		}
	}
}

func TestRetentionResumesCommittedBatches(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES
			('one','one.test','UTC','one',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3)),('two','two.test','UTC','two',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`,
		`INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,received_at) VALUES
			(1,'one','one',1,UTC_TIMESTAMP(3)-INTERVAL 100 DAY),(2,'two','two',1,UTC_TIMESTAMP(3)-INTERVAL 100 DAY)`,
	} {
		if _, err := store.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	job, err := store.ScheduleGlobalSettings(ctx, domain.DefaultGlobalSettings())
	if err != nil {
		t.Fatal(err)
	}
	gate, err := store.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback()
	var key string
	if err := gate.QueryRowContext(ctx, `SELECT event_id FROM page_leave_events WHERE site_id=2 FOR UPDATE`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	service := retention.Service{DB: store.DB()}
	go func() { done <- service.Cleanup(workerCtx) }()
	waitRetention(t, func() bool {
		got, err := store.RetentionJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status == "running" && got.DeletedRows == 1
	})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted pass: %v", err)
	}
	if err := gate.Rollback(); err != nil {
		t.Fatal(err)
	}
	runRetention(t, service)
	waitRetention(t, func() bool {
		got, err := store.RetentionJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status == "complete" && got.DeletedRows == 2 && got.FinishedAt != nil
	})
	var remaining, audited int
	if err := store.DB().QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM page_leave_events),
		(SELECT SUM(deleted_rows) FROM retention_runs WHERE category='page_leave_events')`).Scan(&remaining, &audited); err != nil || remaining != 0 || audited != 2 {
		t.Fatalf("restart: remaining=%d audited=%d err=%v", remaining, audited, err)
	}
}

func TestRetentionFailedJobAndMaintenanceRetry(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	service := retention.Service{DB: store.DB()}
	for _, q := range []string{
		`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES('one','one.test','UTC','one',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`,
		`INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,received_at) VALUES(1,'one','one',1,UTC_TIMESTAMP(3)-INTERVAL 100 DAY)`,
		`CREATE TRIGGER fail_batch BEFORE DELETE ON page_leave_events FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='db private error'`,
	} {
		if _, err := store.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	job, err := store.ScheduleGlobalSettings(ctx, domain.DefaultGlobalSettings())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Cleanup(ctx); err == nil {
		t.Fatal("expected a failed pass")
	}
	got, err := store.RetentionJob(ctx, job.ID)
	if err != nil || got.Status != "failed" || got.FinishedAt == nil || got.DeletedRows != 0 ||
		!strings.Contains(got.Error, "page_leave_events") || strings.Contains(got.Error, "db private error") {
		t.Fatalf("failed job: %+v, %v", got, err)
	}
	var retrySeconds, remaining int
	if err := store.DB().QueryRowContext(ctx, `SELECT TIMESTAMPDIFF(SECOND,UTC_TIMESTAMP(3),setting_value),
		(SELECT COUNT(*) FROM page_leave_events) FROM app_settings WHERE setting_key='retention_next_sweep_at'`).Scan(&retrySeconds, &remaining); err != nil ||
		retrySeconds < 50 || retrySeconds > 60 || remaining != 1 {
		t.Fatalf("maintenance retry in %ds remaining=%d, %v", retrySeconds, remaining, err)
	}
	// 仅推进此测试结构中已持久化的维护截止时间。
	for _, q := range []string{`DROP TRIGGER fail_batch`, `UPDATE app_settings SET setting_value=UTC_TIMESTAMP(3) WHERE setting_key='retention_next_sweep_at'`} {
		if _, err := store.DB().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	runRetention(t, service)
	waitRetention(t, func() bool {
		var complete bool
		if err := store.DB().QueryRowContext(ctx, `SELECT setting_value>UTC_TIMESTAMP(3)+INTERVAL 5 HOUR AND
			NOT EXISTS(SELECT 1 FROM page_leave_events) FROM app_settings WHERE setting_key='retention_next_sweep_at'`).Scan(&complete); err != nil {
			t.Fatal(err)
		}
		return complete
	})
	again, err := store.RetentionJob(ctx, job.ID)
	if err != nil || again.Status != "failed" || again.FinishedAt == nil || !again.FinishedAt.Equal(*got.FinishedAt) || again.DeletedRows != 0 {
		t.Fatalf("maintenance changed terminal job: %+v %v", again, err)
	}
}
