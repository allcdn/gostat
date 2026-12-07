package ingest

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"gostat/internal/domain"
)

func TestTrustedClientIPUsesValidatedHeaderChain(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Set("Forwarded", `for=198.51.100.8, for=10.0.0.9`)
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.2")
	r.Header.Set("X-Real-IP", "192.0.2.9")
	got := ResolveTrustedClientIP(r, trusted)
	if got.Source != "forwarded" || got.Addr.String() != "198.51.100.8" {
		t.Fatalf("Forwarded client = %+v", got)
	}

	r.Header.Del("Forwarded")
	got = ResolveTrustedClientIP(r, trusted)
	if got.Source != "xff" || got.Addr.String() != "203.0.113.9" {
		t.Fatalf("XFF client = %+v", got)
	}

	r.Header.Del("X-Forwarded-For")
	got = ResolveTrustedClientIP(r, trusted)
	if got.Source != "x_real_ip" || got.Addr.String() != "192.0.2.9" {
		t.Fatalf("X-Real-IP client = %+v", got)
	}
}

func TestTrustedClientIPRejectsUntrustedPeerAndMalformedChain(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "8.8.8.8:1234"
	r.Header.Set("X-Forwarded-For", "1.1.1.1")
	if got := ResolveTrustedClientIP(r, trusted); got.Source != "tcp" || got.Addr.String() != "8.8.8.8" {
		t.Fatalf("untrusted peer used header: %+v", got)
	}
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, invalid")
	if got := ResolveTrustedClientIP(r, trusted); got.Source != "tcp" || got.Addr.String() != "10.0.0.2" {
		t.Fatalf("malformed chain did not fall back: %+v", got)
	}
}

func TestForwardedPriority(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Add("Forwarded", `for=10.0.0.7;proto=https, for=unknown`)
	r.Header.Add("Forwarded", `by=proxy;For="[2606:4700:4700::1111]:443", for=1.1.1.1`)
	r.Header.Set("X-Forwarded-For", "8.8.8.8, 10.0.0.1")
	r.Header.Set("X-Real-IP", "9.9.9.9")
	got := ResolveClientIP(r)
	if got.Source != "forwarded" || got.Addr.String() != "2606:4700:4700::1111" || got.Version != 6 {
		t.Fatalf("unexpected client IP: %+v", got)
	}
}

func TestXFFFallback(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("Forwarded", `for="[2001:db8::1]:443", for=_proxy`)
	r.Header.Add("X-Forwarded-For", "198.51.100.7, 10.0.0.1")
	r.Header.Add("X-Forwarded-For", "[::ffff:8.8.8.8]:1234, 1.1.1.1")
	r.Header.Set("X-Real-IP", "9.9.9.9")
	got := ResolveClientIP(r)
	if got.Source != "xff" || got.Addr.String() != "8.8.8.8" || got.Version != 4 {
		t.Fatalf("unexpected client IP: %+v", got)
	}
}

func TestXRealIPFallback(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "172.18.0.1:1234"
	r.Header.Set("Forwarded", `ext="edge;for=8.8.8.8, for=1.1.1.1";for="[fd00::1]"`)
	r.Header.Set("X-Forwarded-For", "203.0.113.11, ::ffff:10.0.0.1")
	r.Header.Set("X-Real-IP", "9.9.9.9")
	got := ResolveClientIP(r)
	if got.Source != "x_real_ip" || got.Addr.String() != "9.9.9.9" || got.Version != 4 {
		t.Fatalf("unexpected client IP: %+v", got)
	}
	r.Header.Add("X-Real-IP", "8.8.8.8")
	if got = ResolveClientIP(r); got.Source != "tcp" || got.Addr.String() != "172.18.0.1" {
		t.Fatalf("ambiguous X-Real-IP: %+v", got)
	}
}

func TestNonPublicHeadersFallBackToPrivateTCP(t *testing.T) {
	for _, header := range []string{
		"unknown", "10.0.0.1", "127.0.0.1", "169.254.1.1", "100.64.0.1", "0.1.2.3",
		"192.0.2.1", "198.51.100.2", "203.0.113.3", "198.19.1.1", "224.0.0.1", "240.0.0.1",
		"::ffff:192.0.2.1", "2001:db8::1", "3fff::1", "fd00::1", "fe80::1", "ff02::1",
		"2606:4700:4700::1111%eth0", "[2606:4700:4700::1111]:bad-port",
	} {
		t.Run(header, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/collect", nil)
			r.RemoteAddr = "[::ffff:172.18.0.1]:1234"
			r.Header.Set("Forwarded", `for="`+header+`"`)
			r.Header.Set("X-Forwarded-For", header)
			r.Header.Set("X-Real-IP", header)
			got := ResolveClientIP(r)
			if got.Source != "tcp" || got.Addr.String() != "172.18.0.1" || got.Version != 4 {
				t.Fatalf("unexpected client IP: %+v", got)
			}
		})
	}
}

func TestTCPFallback(t *testing.T) {
	for _, tc := range []struct {
		peer, want string
		version    int
	}{
		{"127.0.0.1:1234", "127.0.0.1", 4},
		{"[::ffff:172.18.0.1]:1234", "172.18.0.1", 4},
		{"fd00::2", "fd00::2", 6},
		{"[fe80::1%eth0]:1234", "fe80::1", 6},
		{"[2001:db8::1]:1234", "2001:db8::1", 6},
	} {
		t.Run(tc.peer, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/collect", nil)
			r.RemoteAddr = tc.peer
			r.Header.Set("X-Real-IP", "unknown")
			got := ResolveClientIP(r)
			if got.Source != "tcp" || got.Addr.String() != tc.want || got.Version != tc.version {
				t.Fatalf("unexpected client IP: %+v", got)
			}
			event, err := (Processor{HMACSecret: []byte("test-only-key")}).Normalize(domain.Event{
				EventName: "page_view", EventID: "event-1", PageViewID: "view-1", VisitorID: "visitor-1", SessionID: "session-1",
				URL: "https://example.test/", IP: got.Addr.String(), IPSource: got.Source, IPVersion: got.Version,
			}, domain.Site{ID: 7, Timezone: "UTC"})
			if err != nil {
				t.Fatal(err)
			}
			msg := event.IngestMessage()
			if msg["event_name"] != "page_view" || msg["ip_address"] != tc.want || event.IPHash == "" {
				t.Fatal("page view missing its TCP address or fingerprint")
			}
		})
	}
}
