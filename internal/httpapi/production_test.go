package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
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
	token := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	request.AddCookie(&http.Cookie{Name: csrfCookieName, Value: token})
	request.Header.Set("X-CSRF-Token", token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
}

func TestCSRFRejectsShortMatchingToken(t *testing.T) {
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
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
}

func TestRequestIDMiddlewarePopulatesResponses(t *testing.T) {
	s := &Server{}
	handler := s.requestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonError(w, http.StatusBadRequest, "invalid", "无效请求")
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	requestID := response.Header().Get("X-Request-ID")
	if len(requestID) != 32 {
		t.Fatalf("request id = %q", requestID)
	}
	var body struct {
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.RequestID != requestID {
		t.Fatalf("body request_id = %q, header = %q", body.RequestID, requestID)
	}
}

func TestDummyPasswordHashIsValid(t *testing.T) {
	if err := bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte("invalid")); err == nil {
		t.Fatal("dummy password hash unexpectedly accepted test password")
	}
}

func TestRateLimiterWindow(t *testing.T) {
	limiter := newRateLimiter()
	if !limiter.Allow("client", 2) {
		t.Fatal("first request should pass")
	}
	if !limiter.Allow("client", 2) {
		t.Fatal("second request should pass")
	}
	if limiter.Allow("client", 2) {
		t.Fatal("third request should be rejected")
	}
}

func TestRateLimiterFullPreservesQuotasAndReusesExpiredSlots(t *testing.T) {
	limiter := newRateLimiter()
	limiter.capacity = 2
	now := time.Unix(0, 0)
	limiter.now = func() time.Time { return now }
	if !limiter.Allow("a", 2) {
		t.Fatal("initial request")
	}
	now = now.Add(time.Second)
	if !limiter.Allow("b", 2) || limiter.Allow("c", 2) || !limiter.Allow("a", 2) || limiter.Allow("a", 2) {
		t.Fatal("full table must deny new keys and preserve live quotas")
	}
	now = now.Add(59 * time.Second)
	if !limiter.Allow("a", 2) || limiter.Allow("c", 2) {
		t.Fatal("existing key did not start a new window at exact expiry")
	}
	now = now.Add(time.Second)
	if !limiter.Allow("c", 2) || limiter.Allow("b", 2) || !limiter.Allow("a", 2) || limiter.Allow("a", 2) || len(limiter.windows) != 2 {
		t.Fatal("oldest expired slot should be available without evicting live quotas")
	}
}

func TestCollectOriginDoesNotRestrictSiteDomain(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	request := httptest.NewRequest(http.MethodPost, "/api/collect", nil)
	request.Header.Set("Origin", "https://unrelated.example")
	request.RemoteAddr = "127.0.0.1:45678"
	response := httptest.NewRecorder()
	collectCORS(response, request)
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
	collectCORS(response, request)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != request.Header.Get("Origin") {
		t.Fatalf("CORS origin = %q", got)
	}
}
