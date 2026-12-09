package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"gostat/internal/domain"
)

func TestSecurityHeaders(t *testing.T) {
	s := &Server{}
	handler := s.securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("code = %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff header")
	}
	if rec.Header().Get("Permissions-Policy") == "" {
		t.Fatal("missing permissions policy")
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") ||
		strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("admin CSP permits inline scripts: %q", csp)
	}

	login := httptest.NewRecorder()
	handler.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/login", nil))
	if csp := login.Header().Get("Content-Security-Policy"); strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("login CSP contains inline allowances: %q", csp)
	}

	api := httptest.NewRecorder()
	handler.ServeHTTP(api, httptest.NewRequest(http.MethodPost, "/api/collect", nil))
	if api.Header().Get("Cache-Control") != "no-store" || api.Header().Get("Content-Security-Policy") != "" ||
		api.Header().Get("Permissions-Policy") != "" {
		t.Fatalf("API headers = %v", api.Header())
	}
}

func TestDashboardAssetURLsUseEmbeddedContentVersions(t *testing.T) {
	rec := httptest.NewRecorder()
	serveEmbeddedHTML(rec, "index.html", http.StatusOK)
	body := rec.Body.String()
	if strings.Contains(body, "__GOSTAT_") {
		t.Fatal("dashboard still contains asset version placeholders")
	}
	for _, asset := range []string{"theme.js", "app.css", "reports.css", "app.js"} {
		version := embeddedAssetVersion(asset)
		if version == "missing" || !strings.Contains(body, "/assets/"+asset+"?v="+version) {
			t.Fatalf("%s is not referenced with its embedded content version", asset)
		}
	}
}

func TestLoginPageUsesStrictContentSecurityPolicy(t *testing.T) {
	s := &Server{}
	response := httptest.NewRecorder()
	s.loginPage(response, httptest.NewRequest(http.MethodGet, "/xionger549", nil))
	csp := response.Header().Get("Content-Security-Policy")
	if response.Code != http.StatusOK || strings.Contains(csp, "unsafe-inline") ||
		!strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("login page status=%d csp=%q", response.Code, csp)
	}
}

func TestCollectPreflightWorksWithoutSiteOrJSON(t *testing.T) {
	server := &Server{}
	server.ensureRuntimeDefaults()
	request := httptest.NewRequest(http.MethodOptions, "/api/collect", nil)
	request.Header.Set("Origin", "https://unrelated.example")
	request.Header.Set("Access-Control-Request-Method", "POST")
	request.RemoteAddr = "203.0.113.20:45678"
	response := httptest.NewRecorder()
	server.collect(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "https://unrelated.example" {
		t.Fatalf("cors origin = %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
		t.Fatalf("allowed methods = %q", got)
	}
	if got := response.Header().Get("Access-Control-Max-Age"); got != "86400" {
		t.Fatalf("preflight max age = %q", got)
	}
}

func TestStaticAssetsEmbeddedFromWeb(t *testing.T) {
	s := &Server{}
	handler := s.static()
	assets := []struct {
		path        string
		contentType string
	}{
		{path: "/assets/app.js", contentType: "application/javascript"},
		{path: "/assets/app.css", contentType: "text/css"},
		{path: "/assets/reports.css", contentType: "text/css"},
		{path: "/assets/theme.js", contentType: "application/javascript"},
		{path: "/assets/login.js", contentType: "application/javascript"},
		{path: "/assets/tracker-test.js", contentType: "application/javascript"},
		{path: "/assets/tracker.js", contentType: "application/javascript"},
	}
	for _, asset := range assets {
		t.Run(asset.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, asset.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("code = %d", rec.Code)
			}
			if rec.Body.Len() == 0 {
				t.Fatal("asset is empty")
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, asset.contentType) {
				t.Fatalf("content type = %q, want prefix %q", got, asset.contentType)
			}
			etag := rec.Header().Get("ETag")
			if etag == "" || rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
				t.Fatal("missing cache validator or incorrect body length")
			}
			if rec.Header().Get("Cache-Control") != "public, max-age=300" {
				t.Fatalf("unversioned cache control = %q", rec.Header().Get("Cache-Control"))
			}
			revalidated := httptest.NewRequest(http.MethodGet, asset.path+"?v=test", nil)
			revalidated.Header.Set("If-None-Match", "W/"+etag)
			cached := httptest.NewRecorder()
			handler.ServeHTTP(cached, revalidated)
			if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 || cached.Header().Get("ETag") != etag {
				t.Fatalf("revalidated asset returned %d (%d bytes)", cached.Code, cached.Body.Len())
			}
			if cached.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
				t.Fatalf("versioned cache control = %q", cached.Header().Get("Cache-Control"))
			}
			head := httptest.NewRecorder()
			handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, asset.path, nil))
			if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != rec.Header().Get("Content-Length") {
				t.Fatal("HEAD did not describe the GET representation")
			}
		})
	}
}

func TestNotFoundPageUsesHTMLForNavigationAndJSONForAPI(t *testing.T) {
	s := &Server{}

	htmlRec := httptest.NewRecorder()
	s.notFoundPage(htmlRec, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
	if htmlRec.Code != http.StatusNotFound {
		t.Fatalf("html code = %d", htmlRec.Code)
	}
	if !strings.Contains(htmlRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("html content type = %q", htmlRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(htmlRec.Body.String(), "这个页面不存在") {
		t.Fatal("missing html not-found body")
	}

	apiReq := httptest.NewRequest(http.MethodGet, "/api/does-not-exist", nil)
	apiReq.Header.Set("Accept", "application/json")
	apiRec := httptest.NewRecorder()
	s.notFoundPage(apiRec, apiReq)
	if apiRec.Code != http.StatusNotFound {
		t.Fatalf("api code = %d", apiRec.Code)
	}
	if !strings.Contains(apiRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("api content type = %q", apiRec.Header().Get("Content-Type"))
	}
}

func TestAPI404TakesPrecedenceOverJSONAccept(t *testing.T) {
	s := &Server{}
	request := httptest.NewRequest(http.MethodGet, "/api/not-found", nil)
	request.Header.Set("Accept", "application/json")
	response := httptest.NewRecorder()
	s.notFoundPage(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d", response.Code)
	}
	if !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content type = %q", response.Header().Get("Content-Type"))
	}
}

func TestValidateGlobalSettings(t *testing.T) {
	valid := domain.DefaultGlobalSettings()
	if err := validateGlobalSettings(valid); err != nil {
		t.Fatalf("default settings should be valid: %v", err)
	}

	tests := []struct {
		name   string
		change func(*domain.GlobalSettings)
	}{
		{name: "raw below minimum", change: func(settings *domain.GlobalSettings) { settings.RawEventRetentionDays = 0 }},
		{name: "raw above maximum", change: func(settings *domain.GlobalSettings) { settings.RawEventRetentionDays = 3651 }},
		{name: "detail shorter than raw", change: func(settings *domain.GlobalSettings) {
			settings.RawEventRetentionDays = 90
			settings.DetailRetentionDays = 89
		}},
		{name: "ip below minimum", change: func(settings *domain.GlobalSettings) { settings.IPFactRetentionDays = 0 }},
		{name: "aggregate negative", change: func(settings *domain.GlobalSettings) { settings.AggregateRetentionDays = -1 }},
		{name: "visitor negative", change: func(settings *domain.GlobalSettings) { settings.VisitorRetentionDays = -1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings := valid
			test.change(&settings)
			if err := validateGlobalSettings(settings); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestGeoStatusReadyWithoutResolver(t *testing.T) {
	s := &Server{}
	if s.geoStatusReady() {
		t.Fatal("server without resolver must not report geo ready")
	}
}

func TestNormalizeSiteFields(t *testing.T) {
	name, domainName, timezone, err := normalizeSiteFields(" 测试站点 ", " Example.COM ", "")
	if err != nil || name != "测试站点" || domainName != "example.com" || timezone != "Asia/Shanghai" {
		t.Fatalf("normalized fields = %q %q %q %v", name, domainName, timezone, err)
	}
	for _, test := range []struct{ name, domain, timezone string }{
		{"", "example.com", "Asia/Shanghai"},
		{strings.Repeat("站", 121), "example.com", "Asia/Shanghai"},
		{"站点", "https://example.com/path", "Asia/Shanghai"},
		{"站点", "example.com", "Mars/Olympus"},
	} {
		if _, _, _, err := normalizeSiteFields(test.name, test.domain, test.timezone); err == nil {
			t.Fatalf("accepted invalid site fields %+v", test)
		}
	}
}

func TestHealthDoesNotDependOnDatabaseOrRedis(t *testing.T) {
	response := httptest.NewRecorder()
	(&Server{}).health(response, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"ok"`) {
		t.Fatalf("health response = %d %s", response.Code, response.Body.String())
	}
}

func TestReportErrorDistinguishesCancellationAndTimeout(t *testing.T) {
	cancelled := httptest.NewRequest(http.MethodGet, "/api/admin/v2/report/trend", nil).WithContext(context.Background())
	cancelContext, cancel := context.WithCancel(cancelled.Context())
	cancel()
	cancelled = cancelled.WithContext(cancelContext)
	cancelledResponse := httptest.NewRecorder()
	reportError(cancelledResponse, cancelled, "trend", context.Canceled)
	if cancelledResponse.Body.Len() != 0 {
		t.Fatalf("cancelled request body = %q", cancelledResponse.Body.String())
	}

	timedOut := httptest.NewRequest(http.MethodGet, "/api/admin/v2/report/trend", nil)
	timedOutResponse := httptest.NewRecorder()
	reportError(timedOutResponse, timedOut, "trend", context.DeadlineExceeded)
	if timedOutResponse.Code != http.StatusGatewayTimeout {
		t.Fatalf("timeout status = %d", timedOutResponse.Code)
	}
}

func TestGlobalSettingsAuditMetadataShape(t *testing.T) {
	settings := domain.GlobalSettings{
		RawEventRetentionDays:  90,
		DetailRetentionDays:    180,
		AggregateRetentionDays: 0,
		IPFactRetentionDays:    30,
		VisitorRetentionDays:   0,
	}
	metadata := globalSettingsAuditMetadata(settings)
	var decoded map[string]int
	if err := json.Unmarshal([]byte(metadata), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 5 || decoded["detail_retention_days"] != 180 {
		t.Fatalf("unexpected audit metadata: %s", metadata)
	}
}
