package ingest

import (
	"net/http/httptest"
	"testing"
)

func TestForwardedPriority(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("Forwarded", `for="[2001:db8::1]:443";proto=https`)
	r.Header.Set("X-Forwarded-For", "203.0.113.10, 10.0.0.1")
	r.Header.Set("X-Real-IP", "198.51.100.8")
	got := ResolveClientIP(r)
	if got.Source != "forwarded" || got.Addr.String() != "2001:db8::1" || got.Version != 6 {
		t.Fatalf("unexpected client IP: %+v", got)
	}
}

func TestXFFFallback(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, 10.0.0.1")
	got := ResolveClientIP(r)
	if got.Source != "xff" || got.Addr.String() != "198.51.100.7" || got.Version != 4 {
		t.Fatalf("unexpected client IP: %+v", got)
	}
}

func TestTCPFallback(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("X-Real-IP", "unknown")
	got := ResolveClientIP(r)
	if got.Source != "tcp" || got.Addr.String() != "127.0.0.1" {
		t.Fatalf("unexpected client IP: %+v", got)
	}
}
