//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
)

func TestAdminLoginSuffixEntryAndSettings(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	if err := store.BootstrapAdmin(ctx, "owner", "admin-login-password", "Owner"); err != nil {
		t.Fatal(err)
	}
	user, hash, err := store.FindUser(ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreateAuthSession(ctx, user.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	handler := (&Server{Store: store}).Handler()

	if got := adminRequest(handler, http.MethodGet, "/login", "", "", false); got.Code != http.StatusOK {
		t.Fatalf("default login page status=%d", got.Code)
	}
	if got := adminRequest(handler, http.MethodGet, "/manage-test-7f3k", "", "", false); got.Code != http.StatusNotFound {
		t.Fatalf("unconfigured custom login status=%d", got.Code)
	}

	saved := adminRequest(handler, http.MethodPut, "/api/admin/login-settings", session,
		`{"suffix":"manage-test-7f3k"}`, true)
	if saved.Code != http.StatusOK {
		t.Fatalf("save login suffix status=%d body=%s", saved.Code, saved.Body.String())
	}
	var savedBody struct {
		Suffix    string `json:"suffix"`
		LoginPath string `json:"login_path"`
	}
	if json.Unmarshal(saved.Body.Bytes(), &savedBody) != nil ||
		savedBody.Suffix != "manage-test-7f3k" || savedBody.LoginPath != "/manage-test-7f3k" {
		t.Fatalf("save login suffix response=%s", saved.Body.String())
	}

	if got := adminRequest(handler, http.MethodGet, "/login", "", "", false); got.Code != http.StatusNotFound {
		t.Fatalf("old login page status=%d", got.Code)
	}
	if got := adminRequest(handler, http.MethodGet, "/manage-test-7f3k", "", "", false); got.Code != http.StatusOK {
		t.Fatalf("custom login page status=%d", got.Code)
	}
	publicConfig := adminRequest(handler, http.MethodGet, "/api/auth/config", "", "", false)
	if publicConfig.Code != http.StatusNotFound {
		t.Fatalf("retired auth config status=%d body=%s", publicConfig.Code, publicConfig.Body.String())
	}
	redirect := adminRequest(handler, http.MethodGet, "/", "", "", false)
	if redirect.Code != http.StatusNotFound || redirect.Header().Get("Location") != "" ||
		strings.Contains(redirect.Body.String(), "manage-test-7f3k") {
		t.Fatalf("unauthorized page leaked login path: status=%d location=%q", redirect.Code, redirect.Header().Get("Location"))
	}

	invalid := adminRequest(handler, http.MethodPut, "/api/admin/login-settings", session,
		`{"suffix":"bad/suffix"}`, true)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid login suffix status=%d body=%s", invalid.Code, invalid.Body.String())
	}
	if suffix, err := store.AdminLoginSuffix(ctx); err != nil || suffix != "manage-test-7f3k" {
		t.Fatalf("invalid save changed suffix=%q err=%v", suffix, err)
	}

	reset := adminRequest(handler, http.MethodPut, "/api/admin/login-settings", session,
		`{"suffix":""}`, true)
	if reset.Code != http.StatusOK {
		t.Fatalf("reset login suffix status=%d body=%s", reset.Code, reset.Body.String())
	}
	if got := adminRequest(handler, http.MethodGet, "/login", "", "", false); got.Code != http.StatusOK {
		t.Fatalf("restored login page status=%d", got.Code)
	}
	if suffix, err := store.AdminLoginSuffix(ctx); err != nil || suffix != domain.DefaultAdminLoginSuffix {
		t.Fatalf("reset suffix=%q err=%v", suffix, err)
	}
}

func TestAdminLoginSuffixLookupUsesBoundedCache(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	ctx := t.Context()
	server := &Server{Store: store}
	handler := server.Handler()

	if got := adminRequest(handler, http.MethodGet, "/path-scan-cache-test", "", "", false); got.Code != http.StatusNotFound {
		t.Fatalf("initial scan status=%d", got.Code)
	}
	server.adminLoginMu.RLock()
	cachedSuffix, expires := server.adminLoginSuffixValue, server.adminLoginSuffixExpires
	server.adminLoginMu.RUnlock()
	if cachedSuffix != domain.DefaultAdminLoginSuffix || !expires.After(time.Now()) {
		t.Fatalf("cached suffix=%q expires=%v", cachedSuffix, expires)
	}

	const hidden = "cache-test-9k2m"
	if _, err := store.SaveAdminLoginSuffix(ctx, hidden); err != nil {
		t.Fatal(err)
	}
	if got := adminRequest(handler, http.MethodGet, "/"+hidden, "", "", false); got.Code != http.StatusNotFound {
		t.Fatalf("fresh cache unexpectedly exposed the direct database change: status=%d", got.Code)
	}
	if got := adminRequest(handler, http.MethodGet, "/login", "", "", false); got.Code != http.StatusOK {
		t.Fatalf("fresh cache unexpectedly retired the default login: status=%d", got.Code)
	}

	server.adminLoginMu.Lock()
	server.adminLoginSuffixExpires = time.Now().Add(-time.Second)
	server.adminLoginMu.Unlock()
	if got := adminRequest(handler, http.MethodGet, "/"+hidden, "", "", false); got.Code != http.StatusOK {
		t.Fatalf("expired cache did not reload the custom login: status=%d", got.Code)
	}
	if got := adminRequest(handler, http.MethodGet, "/login", "", "", false); got.Code != http.StatusNotFound {
		t.Fatalf("expired cache did not retire the default login: status=%d", got.Code)
	}
}
