//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
)

func directoryTestQueue(t *testing.T) *redisrepo.Queue {
	t.Helper()
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	q, err := redisrepo.Open(t.Context(), addr, "", 12)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return q
}

func TestSiteRotationRetiresPreviousDirectoryEntry(t *testing.T) {
	q := directoryTestQueue(t)
	store, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	ctx := t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	defer q.DeleteSite(ctx, site.PublicKey)
	handler := (&Server{Store: store, Queue: q}).Handler()
	w := adminRequest(handler, http.MethodPost, "/api/admin/sites/1/rotate-key", session, "", true)
	var rotated domain.Site
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rotated) != nil || rotated.PublicKey == site.PublicKey {
		t.Fatalf("rotation HTTP %d", w.Code)
	}
	defer q.DeleteSite(ctx, rotated.PublicKey)
	if _, err := q.CachedSite(ctx, site.PublicKey); !redisrepo.IsSiteCacheMiss(err) {
		t.Fatal("previous key still present in site directory")
	}
	if current, err := q.CachedSite(ctx, rotated.PublicKey); err != nil || current.ID != site.ID {
		t.Fatalf("replacement directory entry unavailable: %v", err)
	}
	const writers = 4
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, writers)
	for range writers {
		go func() {
			<-start
			responses <- adminRequest(handler, http.MethodPost, "/api/admin/sites/1/rotate-key", session, "", true)
		}()
	}
	close(start)
	keys := map[string]bool{rotated.PublicKey: true}
	for range writers {
		w := <-responses
		var changed domain.Site
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &changed) != nil || keys[changed.PublicKey] {
			t.Errorf("concurrent rotation HTTP %d or duplicate returned key", w.Code)
		}
		keys[changed.PublicKey] = true
		defer q.DeleteSite(ctx, changed.PublicKey)
	}
	current, err := store.SiteForUser(ctx, 1, site.ID)
	if err != nil || !keys[current.PublicKey] {
		t.Fatal("final key was not returned to its owner")
	}
	for key := range keys {
		entry, err := q.CachedSite(ctx, key)
		if key == current.PublicKey {
			if err != nil || entry.ID != site.ID {
				t.Fatal("committed key missing after concurrent rotations")
			}
		} else if !redisrepo.IsSiteCacheMiss(err) {
			t.Fatal("obsolete directory entry after concurrent rotations")
		}
	}
}

func TestSiteMemberReadAndOwnerWrites(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at)
		SELECT 'reader','Reader',password_hash,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3) FROM users WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	reader, hash, err := store.FindUser(ctx, "reader")
	if err != nil {
		t.Fatal(err)
	}
	readSession, err := store.CreateAuthSession(ctx, reader.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(1,?,'viewer',UTC_TIMESTAMP(3))`, reader.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, membership := range []struct {
		session string
		owner   bool
	}{{session, true}, {readSession, false}} {
		w := adminRequest(handler, http.MethodGet, "/api/admin/bootstrap", membership.session, "", false)
		var bootstrap struct {
			Sites []struct {
				CanManage *bool  `json:"can_manage"`
				PublicKey string `json:"public_key"`
			} `json:"sites"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &bootstrap) != nil || len(bootstrap.Sites) != 1 {
			t.Fatalf("bootstrap HTTP %d", w.Code)
		}
		got := bootstrap.Sites[0]
		if got.CanManage == nil || *got.CanManage != membership.owner || got.PublicKey != site.PublicKey {
			t.Fatal("bootstrap capability or tracking key missing")
		}
	}
	if w := adminRequest(handler, http.MethodGet, "/api/admin/v2/report/trend?site_id=1", readSession, "", false); w.Code != http.StatusOK {
		t.Fatalf("viewer report HTTP %d", w.Code)
	}
	const updated = `{"name":"Updated","domain":"updated.test","timezone":"UTC"}`
	const path = "/api/admin/sites/1"
	for _, req := range []struct{ method, suffix, body string }{
		{http.MethodPut, "", updated}, {http.MethodPost, "/rotate-key", ""},
		{http.MethodPost, "/clear-data", `{"confirmation":"localhost"}`}, {http.MethodDelete, "", ""},
	} {
		w := adminRequest(handler, req.method, path+req.suffix, readSession, req.body, true)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"site_owner_required"`) {
			t.Fatalf("viewer %s %s HTTP %d", req.method, req.suffix, w.Code)
		}
	}
	after, err := store.SiteForUser(ctx, reader.ID, site.ID)
	if err != nil || after != site {
		t.Fatal("read-only requests changed the site")
	}
	if w := adminRequest(handler, http.MethodPut, path, session, updated, true); w.Code != http.StatusOK {
		t.Fatalf("owner edit HTTP %d", w.Code)
	}
	w := adminRequest(handler, http.MethodPost, path+"/clear-data", session, `{"confirmation":"localhost"}`, true)
	after, err = store.SiteForUser(ctx, 1, site.ID)
	if w.Code != http.StatusBadRequest || err != nil || after.ClearingAt != nil || after.AnalyticsEpoch != site.AnalyticsEpoch {
		t.Fatalf("obsolete confirmation HTTP %d, epoch %d", w.Code, after.AnalyticsEpoch)
	}
}

func TestDirectoryRefreshHoldsSiteSnapshotUntilReplacement(t *testing.T) {
	q := directoryTestQueue(t)
	store, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	ctx := t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.DeleteSite(ctx, site.PublicKey)
	loaded, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- store.RefreshSiteConfigs(ctx, func(ctx context.Context, sites []domain.Site) error {
			close(loaded)
			select {
			case <-release:
				return q.ReplaceSiteCache(ctx, sites)
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-loaded:
	case err := <-done:
		t.Fatalf("directory snapshot failed: %v", err)
	}
	// 暂停在读完快照、替换 Redis 之前。已有行和主键间隙都必须受到保护。
	for _, write := range []func(context.Context) error{
		func(ctx context.Context) error {
			_, err := store.RotateSiteKey(ctx, 1, site.ID, strings.Repeat("a", 32), q.DeleteSite)
			return err
		},
		func(ctx context.Context) error {
			_, err := store.CreateSite(ctx, 1, "New", "new.test", "UTC", strings.Repeat("b", 32))
			return err
		},
	} {
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		err := write(short)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("writer crossed an unpublished directory snapshot: %v", err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	handler := (&Server{Store: store, Queue: q}).Handler()
	w := adminRequest(handler, http.MethodPost, "/api/admin/sites/1/rotate-key", session, "", true)
	var rotated domain.Site
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &rotated) != nil {
		t.Fatalf("rotation after refresh HTTP %d", w.Code)
	}
	defer q.DeleteSite(ctx, rotated.PublicKey)
	if _, err := q.CachedSite(ctx, site.PublicKey); !redisrepo.IsSiteCacheMiss(err) {
		t.Fatal("retired key reappeared after refresh")
	}
}

type directoryFault struct{ command string }

func (directoryFault) DialHook(next redis.DialHook) redis.DialHook { return next }
func (f directoryFault) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if f.command == "pipeline" {
			return errors.New("fixture directory publication unavailable")
		}
		return next(ctx, cmds)
	}
}
func (f directoryFault) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == f.command {
			return errors.New("fixture directory unavailable")
		}
		return next(ctx, cmd)
	}
}

func TestCommittedSiteReturnedWhenDirectoryPublicationFails(t *testing.T) {
	q := directoryTestQueue(t)
	store, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	ctx := t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.PutSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	defer q.DeleteSite(ctx, site.PublicKey)
	q.Client().AddHook(directoryFault{"pipeline"})
	handler := (&Server{Store: store, Queue: q}).Handler()
	const updated = `{"name":"Updated","domain":"updated.test","timezone":"UTC"}`
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/admin/sites", updated}, {http.MethodPut, "/api/admin/sites/1", updated},
		{http.MethodPost, "/api/admin/sites/1/rotate-key", ""},
	} {
		w := adminRequest(handler, req.method, req.path, session, req.body, true)
		var result struct {
			Error     string             `json:"error"`
			RequestID string             `json:"request_id"`
			Site      mariadb.MemberSite `json:"site"`
		}
		if w.Code != http.StatusServiceUnavailable || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
			result.Error != "site_cache_pending" || result.RequestID == "" || !result.Site.CanManage {
			t.Fatalf("%s %s returned HTTP %d without saved site", req.method, req.path, w.Code)
		}
		saved, err := store.SiteForUser(ctx, 1, result.Site.ID)
		if err != nil || saved.Domain != "updated.test" || saved.PublicKey != result.Site.PublicKey {
			t.Fatal("response differs from committed configuration")
		}
	}
	if _, err := q.CachedSite(ctx, site.PublicKey); !redisrepo.IsSiteCacheMiss(err) {
		t.Fatal("retired key revived after replacement publication failed")
	}
}

func TestSiteCleanupFailureCanRetry(t *testing.T) {
	broken, healthy := directoryTestQueue(t), directoryTestQueue(t)
	broken.Client().AddHook(directoryFault{"scan"})
	store, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	first := (&Server{Store: store, Queue: broken}).Handler()
	retry := (&Server{Store: store, Queue: healthy}).Handler()
	ctx := t.Context()
	for _, operation := range []struct{ method, suffix string }{{http.MethodPost, "/clear-data"}, {http.MethodDelete, ""}} {
		t.Run(operation.method, func(t *testing.T) {
			key, err := randomSiteKey()
			if err != nil {
				t.Fatal(err)
			}
			site, err := store.CreateSite(ctx, 1, "Clear", "clear.test", "UTC", key)
			if err != nil {
				t.Fatal(err)
			}
			if err := healthy.PutSite(ctx, site); err != nil {
				t.Fatal(err)
			}
			defer healthy.DeleteSite(ctx, key)
			path := fmt.Sprintf("/api/admin/sites/%d%s", site.ID, operation.suffix)
			const body = `{"confirmation":"clear.test"}`
			w := adminRequest(first, operation.method, path, session, body, true)
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"site_cache_cleanup_failed"`) {
				t.Fatalf("cleanup failure HTTP %d", w.Code)
			}
			paused, err := store.SiteForUser(ctx, 1, site.ID)
			if err != nil || paused.ClearingAt == nil || paused.AnalyticsEpoch != site.AnalyticsEpoch+1 {
				t.Fatal("cleanup failure lost site or failed to pause it")
			}
			var jobID int64
			if err := store.DB().QueryRowContext(ctx, `SELECT id FROM site_data_clear_jobs WHERE site_id=? AND status='failed'`, site.ID).Scan(&jobID); err != nil {
				t.Fatal(err)
			}
			w = adminRequest(retry, operation.method, path, session, body, true)
			if operation.method == http.MethodPost {
				var job domain.SiteDataClearJob
				if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &job) != nil || job.ID != jobID || job.Attempts != 2 || job.Status != "scheduled" {
					t.Fatalf("clear retry HTTP %d, job %+v", w.Code, job)
				}
			} else if _, err := store.SiteForUser(ctx, 1, site.ID); w.Code != http.StatusNoContent || !mariadb.IsNotFound(err) {
				t.Fatalf("delete retry HTTP %d", w.Code)
			}
			if _, err := healthy.CachedSite(ctx, key); !redisrepo.IsSiteCacheMiss(err) {
				t.Fatal("directory lookup still returned old entry after cleanup")
			}
		})
	}
}

func TestExportWaitsForSiteClear(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	if _, err := store.ScheduleSiteDataClear(t.Context(), 1, 1, "localhost", nil); err != nil {
		t.Fatal(err)
	}
	w := adminRequest(handler, http.MethodGet, "/api/admin/export?site_id=1", session, "", false)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"site_data_clearing"`) || w.Header().Get("Content-Disposition") != "" {
		t.Fatalf("export during clear: HTTP %d, attachment=%q", w.Code, w.Header().Get("Content-Disposition"))
	}
}

func TestSiteRequestAuditFailureRollsBackMutation(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, session := reportTestSession(t, store)
	ctx := t.Context()
	before, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER unavailable_site_audit BEFORE INSERT ON audit_logs
		FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='fixture audit unavailable'`); err != nil {
		t.Fatal(err)
	}
	const update = `{"name":"Edited","domain":"edited.test","timezone":"UTC"}`
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/admin/sites", update}, {http.MethodPut, "/api/admin/sites/1", update},
		{http.MethodPost, "/api/admin/sites/1/rotate-key", ""}, {http.MethodPost, "/api/admin/sites/1/clear-data", `{"confirmation":"localhost"}`},
		{http.MethodDelete, "/api/admin/sites/1", ""},
	} {
		if w := adminRequest(handler, req.method, req.path, session, req.body, true); w.Code != http.StatusInternalServerError {
			t.Fatalf("failed audit during %s %s HTTP %d", req.method, req.path, w.Code)
		}
	}
	sites, err := store.SitesForUser(ctx, 1)
	if err != nil || len(sites) != 1 || sites[0].Site != before {
		t.Fatal("audit failure changed site configuration")
	}
	var jobs int
	if err := store.DB().QueryRowContext(ctx, "SELECT COUNT(*) FROM site_data_clear_jobs").Scan(&jobs); err != nil || jobs != 0 {
		t.Fatal("audit failure left a scheduled clear")
	}
}
