package httpapi

import (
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
			revalidated := httptest.NewRequest(http.MethodGet, asset.path+"?v=test", nil)
			revalidated.Header.Set("If-None-Match", "W/"+etag)
			cached := httptest.NewRecorder()
			handler.ServeHTTP(cached, revalidated)
			if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 || cached.Header().Get("ETag") != etag {
				t.Fatalf("revalidated asset returned %d (%d bytes)", cached.Code, cached.Body.Len())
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
