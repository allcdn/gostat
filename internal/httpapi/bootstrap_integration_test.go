//go:build integration

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/analytics"
	"gostat/internal/config"
	"gostat/internal/repository/mariadb"
)

// 测试账号需要在隔离测试实例上拥有 CREATE/DROP DATABASE 权限。
// 每个测试独占自己的数据库结构，包括用户、设置和自增 ID。
func bootstrapTestStore(t *testing.T) (*mariadb.Store, string) {
	t.Helper()
	return bootstrapTestStoreWithSuffix(t, "")
}

func TestLoginBoundsDatabasePoolWait(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	store.DB().SetMaxOpenConns(1)
	held, err := store.DB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Second)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"owner","password":"test-password"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	(&Server{Store: store}).Handler().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "authentication_unavailable") || ctx.Err() != nil {
		t.Fatalf("login did not handle the database wait within its own deadline: %d, caller deadline %v", w.Code, ctx.Err())
	}
}

func bootstrapTestStoreWithSuffix(t *testing.T, dbSuffix string) (*mariadb.Store, string) {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_BOOTSTRAP_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_BOOTSTRAP_DSN is not set")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid bootstrap test DSN")
	}
	ctx := t.Context()
	control, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "gostat_bootstrap_test_" + hex.EncodeToString(suffix[:]) + dbSuffix
	if _, err := control.DB().ExecContext(ctx, "CREATE DATABASE "+cfg.DBName+" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := control.DB().ExecContext(cleanup, "DROP DATABASE "+cfg.DBName); err != nil {
			t.Error(err)
		}
	})
	store, err := mariadb.Open(ctx, cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := mariadb.Migrate(ctx, store.DB()); err != nil {
		t.Fatal(err)
	}
	return store, cfg.FormatDSN()
}

func adminRequest(handler http.Handler, method, path, session, body string, csrf bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if session != "" {
		req.AddCookie(&http.Cookie{Name: "gostat_session", Value: session})
	}
	if csrf {
		token := strings.Repeat("c", 64)
		req.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
		req.Header.Set("X-CSRF-Token", token)
	}
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, req)
	return result
}

func TestBootstrapAdminLegacyBindingAndAccess(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	hash, err := bcrypt.GenerateFromPassword([]byte("existing-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.DB().ExecContext(ctx, `INSERT INTO users(id,username,name,password_hash,created_at,updated_at)
		VALUES(11,'existing','First',?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3)),(12,'owner','Second',?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, hash, hash)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, 12, "=1+1", "example.test", "Asia/Shanghai", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BootstrapAdmin(ctx, "owner", "different-password", "Replacement"); err != nil {
		t.Fatal(err)
	}
	if err := store.BootstrapDemoAdmin(ctx, "owner", "admin123"); err != nil {
		t.Fatal(err)
	}
	binder, err := os.ReadFile("../../deploy/bind-legacy-admin.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, step := range []struct{ id, affected int64 }{{999, 0}, {11, 1}, {12, 0}, {11, 0}} {
		if _, err := conn.ExecContext(ctx, "SET @gostat_admin_id = ?", step.id); err != nil {
			t.Fatal(err)
		}
		result, err := conn.ExecContext(ctx, string(binder))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := result.RowsAffected(); err != nil || got != step.affected {
			t.Fatalf("bind %d: affected %d, err %v", step.id, got, err)
		}
	}
	handler := (&Server{Store: store, Analytics: analytics.NewWithBaseURL(store.DB(), "https://example.test")}).Handler()
	for _, user := range []struct {
		name  string
		admin bool
	}{{"existing", true}, {"owner", false}} {
		t.Run(user.name, func(t *testing.T) {
			principal, actualHash, err := store.FindUser(ctx, user.name)
			if err != nil || string(actualHash) != string(hash) {
				t.Fatal("existing credential changed")
			}
			session, err := store.CreateAuthSession(ctx, principal.ID, actualHash)
			if err != nil {
				t.Fatal(err)
			}
			get := func(path string) *httptest.ResponseRecorder {
				return adminRequest(handler, "GET", path, session, "", false)
			}
			boot := get("/api/admin/bootstrap")
			var info struct {
				DeploymentAdmin bool `json:"deployment_admin"`
			}
			if boot.Code != 200 || json.Unmarshal(boot.Body.Bytes(), &info) != nil || info.DeploymentAdmin != user.admin {
				t.Fatalf("bootstrap did not expose correct permissions: %d", boot.Code)
			}
			if got := get("/api/admin/dashboard?view=online").Code; got != 410 {
				t.Fatalf("retired report: %d", got)
			}
			if got := get("/api/dashboard/data").Code; got != 404 {
				t.Fatalf("unregistered route: %d", got)
			}
			if user.admin {
				if got := get("/api/admin/global-settings").Code; got != 200 {
					t.Fatalf("global settings: %d", got)
				}
				if got := get("/api/admin/runtime-status").Code; got != 200 {
					t.Fatalf("runtime status: %d", got)
				}
				if got := get("/api/admin/v2/report/ip?site_id=1").Code; got != 403 {
					t.Fatalf("cross-site IP: %d", got)
				}
				if got := get("/api/admin/export?site_id=1").Code; got != 403 {
					t.Fatalf("cross-site CSV: %d", got)
				}
				return
			}
			for _, endpoint := range []struct{ method, path string }{
				{"GET", "global-settings"}, {"PUT", "global-settings"}, {"GET", "runtime-settings"},
				{"PUT", "login-settings"},
				{"POST", "runtime-settings/test"}, {"PUT", "runtime-settings"}, {"GET", "ipdb-updates"},
				{"PUT", "ipdb-updates"}, {"POST", "ipdb-updates"}, {"GET", "runtime-status"}, {"PUT", "runtime-limits"},
			} {
				if got := adminRequest(handler, endpoint.method, "/api/admin/"+endpoint.path, session, "{}", true).Code; got != 403 {
					t.Fatalf("%s %s: %d", endpoint.method, endpoint.path, got)
				}
			}
			if got := get("/api/admin/audit").Code; got != 200 {
				t.Fatalf("own account audit: %d", got)
			}
			if site.ID != 1 {
				t.Fatal("unexpected test site")
			}
			export := get("/api/admin/export?site_id=1&start=2020-01-01&end=2020-01-02")
			records, err := csv.NewReader(export.Body).ReadAll()
			if export.Code != 200 || err != nil || len(records) != 2 || len(records[1]) != 11 ||
				records[1][0] != "'=1+1" || records[0][7] != "coverage_start" || records[0][10] != "accuracy_status" ||
				records[1][7] == "" || records[1][8] == "" || records[1][9] != "partial" || records[1][10] != "estimated" {
				t.Fatalf("CSV scope/coverage: status=%d records=%v err=%v", export.Code, records, err)
			}
			if got := adminRequest(handler, "POST", "/api/auth/logout", session, "", false).Code; got != 403 {
				t.Fatalf("logout without CSRF: %d", got)
			}
			if got := get("/api/admin/audit").Code; got != 200 {
				t.Fatal("unverified logout revoked session")
			}
			other, err := store.CreateAuthSession(ctx, principal.ID, actualHash)
			if err != nil {
				t.Fatal(err)
			}
			changed := adminRequest(handler, "POST", "/api/admin/password", session, `{"current_password":"existing-password","new_password":"new-test-password"}`, true)
			if changed.Code != 204 {
				t.Fatalf("change password: %d", changed.Code)
			}
			for _, key := range []string{session, other} {
				if _, err := store.UserBySession(ctx, key); !mariadb.IsNotFound(err) {
					t.Fatal("rotation left a session valid")
				}
			}
			if _, err := store.CreateAuthSession(ctx, principal.ID, actualHash); !mariadb.IsNotFound(err) {
				t.Fatal("login verified against obsolete password issued a session")
			}
		})
	}
}

func TestBootstrapAdminDemoCLI(t *testing.T) {
	store, dsn := bootstrapTestStoreWithSuffix(t, "_demo")
	seed := func(username string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "go", "run", "../../cmd/gostat-demo", "seed", "-username", username, "-days", "1", "-sessions", "1")
		cmd.Env = append(os.Environ(), "GOSTAT_DB_DSN="+dsn, "GOSTAT_DEMO_CONFIRM_TARGET=")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("demo seed: %v: %s", err, output)
		}
	}
	seed("gostat")
	ctx := t.Context()
	user, initial, err := store.FindUser(ctx, "gostat")
	if err != nil || bcrypt.CompareHashAndPassword(initial, []byte("admin123")) != nil {
		t.Fatal("fresh demo login failed")
	}
	admin, err := store.IsDeploymentAdmin(ctx, user.ID)
	if err != nil || !admin {
		t.Fatal("fresh demo did not bind the deployment admin")
	}
	sites, err := store.SitesForUser(ctx, user.ID)
	if err != nil || len(sites) != 1 || sites[0].Name != "测试站点[demo]" || sites[0].Domain != "demo.gostat.local" {
		t.Fatal("demo site or membership missing")
	}
	rotated, err := bcrypt.GenerateFromPassword([]byte("rotated-demo-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePassword(ctx, user.ID, initial, rotated); err != nil {
		t.Fatal(err)
	}
	seed("different")
	after, actual, err := store.FindUser(ctx, "gostat")
	if err != nil || after != user || string(actual) != string(rotated) {
		t.Fatal("repeated demo seed replaced account or password")
	}
	if _, _, err := store.FindUser(ctx, "different"); !mariadb.IsNotFound(err) {
		t.Fatal("repeated demo seed created another account")
	}
}

func TestBootstrapDefaultAdminLogin(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	t.Setenv("GOSTAT_RUNTIME_CONFIG_PATH", t.TempDir()+"/config.json")
	t.Setenv("GOSTAT_ADMIN_USERNAME", "")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "")
	t.Setenv("GOSTAT_SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("GOSTAT_IP_HMAC_SECRET", strings.Repeat("i", 32))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BootstrapAdmin(t.Context(), cfg.AdminUsername, cfg.AdminPassword, "管理员"); err != nil {
		t.Fatal(err)
	}
	w := adminRequest((&Server{Store: store}).Handler(), http.MethodPost, "/api/auth/login", "", `{"username":"gostat","password":"admin123"}`, false)
	if w.Code != http.StatusOK {
		t.Fatalf("default admin login status = %d", w.Code)
	}
}

func TestBootstrapAdminPreservesChangedPasswordAcrossRestart(t *testing.T) {
	store, dsn := bootstrapTestStore(t)
	ctx := t.Context()
	const initial = "initial-test-password"
	const changed = "rotated-test-password"
	if err := store.BootstrapAdmin(ctx, "first", initial, "First"); err != nil {
		t.Fatal(err)
	}
	user, oldHash, err := store.FindUser(ctx, "first")
	if err != nil {
		t.Fatal(err)
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(changed), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePassword(ctx, user.ID, oldHash, newHash); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	for _, name := range []string{"first", "different-configured-name"} {
		if err := restarted.BootstrapAdmin(ctx, name, initial, "Changed"); err != nil {
			t.Fatal(err)
		}
	}
	after, hash, err := restarted.FindUser(ctx, "first")
	if err != nil || after != user || string(hash) != string(newHash) ||
		bcrypt.CompareHashAndPassword(hash, []byte(changed)) != nil || bcrypt.CompareHashAndPassword(hash, []byte(initial)) == nil {
		t.Fatal("restart changed the established account or password")
	}
	var users, sites, owners int
	if err := restarted.DB().QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM sites),(SELECT COUNT(*) FROM site_members)").Scan(&users, &sites, &owners); err != nil {
		t.Fatal(err)
	}
	if users != 1 || sites != 1 || owners != 1 {
		t.Fatalf("restart created records: users=%d sites=%d memberships=%d", users, sites, owners)
	}
}

func TestBootstrapAdminConcurrentFirstStart(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	if _, err := store.DB().ExecContext(ctx, "ALTER TABLE sites AUTO_INCREMENT=17"); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"first-instance", "second-instance"} {
		go func() {
			<-start
			results <- store.BootstrapAdmin(ctx, name, "initial-test-password", "First")
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	var users, sites, owners int
	if err := store.DB().QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM sites),(SELECT COUNT(*) FROM site_members m JOIN users u ON m.user_id=u.id JOIN sites s ON m.site_id=s.id WHERE s.id=17 AND m.role='owner')").Scan(&users, &sites, &owners); err != nil {
		t.Fatal(err)
	}
	if users != 1 || sites != 1 || owners != 1 {
		t.Fatalf("first start: users=%d sites=%d linked owners=%d", users, sites, owners)
	}
}
