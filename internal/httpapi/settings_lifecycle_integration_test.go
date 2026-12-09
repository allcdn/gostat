//go:build integration

package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gostat/internal/domain"
)

func TestVersionedRetentionSavesAndAuditRollback(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	_, version, err := store.GlobalSettingsWithVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/global-settings"
	body := func(version int64, days int) string {
		return fmt.Sprintf(`{"config_version":%d,"raw_event_retention_days":%d,"detail_retention_days":180,
			"aggregate_retention_days":0,"ip_fact_retention_days":30,"visitor_retention_days":0}`, version, days)
	}
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, days := range []int{45, 90} {
		go func() {
			<-start
			responses <- adminRequest(handler, http.MethodPut, path, session, body(version, days), true)
		}()
	}
	close(start)
	var saved savedRetention
	conflicts := 0
	for range 2 {
		w := <-responses
		switch w.Code {
		case http.StatusOK:
			if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
				t.Error(err)
			}
		case http.StatusConflict:
			if strings.Contains(w.Body.String(), `"retention_version_conflict"`) {
				conflicts++
			}
		default:
			t.Errorf("versioned save HTTP %d", w.Code)
		}
	}
	if saved.JobID == 0 || saved.JobID != saved.Version || conflicts != 1 {
		t.Fatalf("expected one saved policy and one conflict, job=%d conflicts=%d", saved.JobID, conflicts)
	}
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER unavailable_retention_audit BEFORE INSERT ON audit_logs
		FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='fixture audit unavailable'`); err != nil {
		t.Fatal(err)
	}
	w := adminRequest(handler, http.MethodPut, path, session, body(saved.Version, 7), true)
	current, currentVersion, err := store.GlobalSettingsWithVersion(ctx)
	if w.Code != http.StatusInternalServerError || err != nil || currentVersion != saved.Version || current.RawEventRetentionDays != saved.Policy.RawEventRetentionDays {
		t.Fatalf("failed save changed version/policy: HTTP %d, version %d", w.Code, currentVersion)
	}
	var jobs, audits int
	if err := store.DB().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM retention_runs WHERE site_id=0 AND category='config' AND status='scheduled'),
		(SELECT COUNT(*) FROM audit_logs WHERE action='global.retention.update' AND target_id=?)`, saved.Version).Scan(&jobs, &audits); err != nil || jobs != 1 || audits != 1 {
		t.Fatalf("saved jobs=%d, audits=%d, err=%v", jobs, audits, err)
	}
}

func TestConcurrentRuntimeLimitsMatchPersistedValues(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	s := &Server{Store: store}
	handler := s.Handler()
	const writers = 8
	start := make(chan struct{})
	statuses := make(chan int, writers)
	for i := range writers {
		limits := s.runtimeLimitDefaults()
		limits.QueryRatePerMinute += i + 1
		limits.LoginRatePerMinute += i + 1
		raw, err := json.Marshal(limits)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			statuses <- adminRequest(handler, http.MethodPut, "/api/admin/runtime-limits", session, string(raw), true).Code
		}()
	}
	close(start)
	for range writers {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("limit save HTTP %d", status)
		}
	}
	stored, err := store.RuntimeLimits(t.Context(), domain.RuntimeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, router := range []http.Handler{handler, s.Handler()} {
		w := adminRequest(router, http.MethodGet, "/api/admin/runtime-status", session, "", false)
		var got struct {
			Limits domain.RuntimeLimits `json:"limits"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Limits != stored {
			t.Fatal("active limits differ from the committed settings")
		}
	}
}
