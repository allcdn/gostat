package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gostat/internal/domain"
)

func TestCSRFRejectsMutatingRequestWithoutToken(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	handler := s.requireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodPost, "/api/admin/sites", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}

func TestCSRFAcceptsMatchingHeaderAndCookie(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	handler := s.requireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodPost, "/api/admin/sites", nil)
	request.AddCookie(&http.Cookie{Name: csrfCookieName, Value: "01234567890123456789012345678901"})
	request.Header.Set("X-CSRF-Token", "01234567890123456789012345678901")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
}

func TestRateLimiterWindow(t *testing.T) {
	limiter := newRateLimiter()
	if !limiter.Allow("client", 2, time.Minute) {
		t.Fatal("first request should pass")
	}
	if !limiter.Allow("client", 2, time.Minute) {
		t.Fatal("second request should pass")
	}
	if limiter.Allow("client", 2, time.Minute) {
		t.Fatal("third request should be rejected")
	}
}

func TestCollectOriginDoesNotRestrictSiteDomain(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	request := httptest.NewRequest(http.MethodPost, "/api/collect", nil)
	request.Header.Set("Origin", "https://unrelated.example")
	request.RemoteAddr = "127.0.0.1:45678"
	response := httptest.NewRecorder()
	if !s.collectAllowed(response, request, domain.Site{ID: 1, Domain: "localhost"}) {
		t.Fatalf("expected any origin to be accepted: %s", response.Body.String())
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "https://unrelated.example" {
		t.Fatalf("cors origin = %q", got)
	}
}

func TestCollectAcceptsArbitraryWebsiteDomain(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	request := httptest.NewRequest(http.MethodPost, "/api/collect", nil)
	request.Header.Set("Origin", "https://customer-other-site.example")
	request.RemoteAddr = "203.0.113.20:45678"
	response := httptest.NewRecorder()
	if !s.collectAllowed(response, request, domain.Site{ID: 99, Domain: "registered-site.example"}) {
		t.Fatalf("expected arbitrary website origin to be accepted: %s", response.Body.String())
	}
}
