package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"gostat/internal/domain"
)

const testSiteKey = "0123456789abcdef0123456789abcdef"
const trackerEventBody = `{"site_id":"` + testSiteKey + `","event_name":"page_view","event_id":"event001","visitor_id":"visitor01","session_id":"session01","page_view_id":"pageview01","url":"https://site.test/a","path":"/a","host":"site.test"}`

func TestCollectLookupAndRetryContract(t *testing.T) {
	unavailable := errors.New("private backend failure")
	for _, tc := range []struct {
		name, body, header    string
		dbErr, publishErr     error
		status, reads, writes int
	}{
		{"tracker body", trackerEventBody, "", nil, nil, 204, 1, 1},
		{"matching header", trackerEventBody, strings.ToUpper(testSiteKey), nil, nil, 204, 1, 1},
		{"header only", strings.Replace(trackerEventBody, testSiteKey, "", 1), testSiteKey, nil, nil, 204, 1, 1},
		{"keys disagree", trackerEventBody, strings.Repeat("b", 32), nil, nil, 400, 0, 0},
		{"invalid syntax", strings.Replace(trackerEventBody, testSiteKey, "invalid", 1), "", nil, nil, 400, 0, 0},
		{"trailing document", trackerEventBody + " {}", "", nil, nil, 400, 0, 0},
		{"unregistered", trackerEventBody, "", sql.ErrNoRows, nil, 404, 1, 0},
		{"database offline", trackerEventBody, "", unavailable, nil, 503, 1, 0},
		{"queue unavailable", trackerEventBody, "", nil, unavailable, 503, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			s.ensureRuntimeDefaults()
			r := httptest.NewRequest(http.MethodPost, "/api/collect", strings.NewReader(tc.body))
			r.RemoteAddr = "172.20.0.2:35000"
			r.Header.Set("X-Site-Key", tc.header)
			r.Header.Set("Forwarded", `for="[2606:4700:4700::1111]:1234"`)
			r.Header.Set("X-Forwarded-For", "8.8.8.8")
			w := httptest.NewRecorder()
			var reads, writes int
			var lookupCtx context.Context
			s.collectEvent(w, r, func(ctx context.Context, key string) (domain.Site, error) {
				reads++
				lookupCtx = ctx
				if _, ok := ctx.Deadline(); !ok || key != testSiteKey {
					t.Fatal("unexpected lookup key/deadline")
				}
				return domain.Site{ID: 7, Timezone: "UTC"}, tc.dbErr
			}, func(ctx context.Context, msg map[string]any) (string, error) {
				writes++
				if ctx != lookupCtx || msg["ip_address"] != "2606:4700:4700::1111" || msg["site_id"] != "7" {
					t.Fatal("wrong attribution, site or publishing deadline")
				}
				return "", tc.publishErr
			})
			if w.Code != tc.status || reads != tc.reads || writes != tc.writes {
				t.Fatalf("status=%d reads=%d writes=%d: %s", w.Code, reads, writes, w.Body)
			}
			if tc.status == 503 && (w.Header().Get("Retry-After") != "5" || strings.Contains(w.Body.String(), unavailable.Error())) {
				t.Fatal("unavailable response must carry safe retry information")
			}
			if tc.dbErr != nil && len(s.limiter.windows) != 0 {
				t.Fatal("unsuccessful lookup occupied site quota")
			}
		})
	}
}

func TestRateIdentityAndPrivateGatewayThroughput(t *testing.T) {
	s := &Server{TrustProxyHeaders: true, LoginRatePerMinute: 1, TrustedProxyCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.2/32")}}
	s.ensureRuntimeDefaults()
	r := httptest.NewRequest("POST", "/api/collect", nil)
	r.RemoteAddr = "172.20.0.2:1234"
	r.Header.Set("X-Real-IP", "8.8.4.4")
	r.Header.Set("Forwarded", "for=8.8.8.8")
	r.Header.Set("X-Forwarded-For", "1.1.1.1")
	privatePeer := s.rateIdentity(r)
	if privatePeer.Source != "tcp" || !s.loginAllowed(httptest.NewRecorder(), r) {
		t.Fatal("private peer login")
	}
	r.Header.Set("X-Forwarded-For", "9.9.9.9")
	if s.loginAllowed(httptest.NewRecorder(), r) {
		t.Fatal("untrusted header changed login budget")
	}
	for range 6001 {
		if !s.collectPeerLimiter.Allow(privatePeer.Addr.String(), s.CollectPeerRatePerMinute) ||
			!s.limiter.Allow(testSiteKey+":"+privatePeer.Addr.String(), s.collectSiteLimit(privatePeer)) {
			t.Fatal("default private gateway cannot sustain normal proxy traffic")
		}
	}
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Del("Forwarded")
	r.Header.Del("X-Real-IP")
	r.Header.Set("X-Forwarded-For", "9.9.9.9, 1.1.1.1, 10.0.0.2")
	client := s.rateIdentity(r)
	if client.Source != "xff" || client.Addr.String() != "1.1.1.1" || s.collectSiteLimit(client) != 600 {
		t.Fatal("incorrect verified client or site budget")
	}
	r.Header.Set("X-Forwarded-For", "1.1.1.1, missing-hop")
	if s.rateIdentity(r).Source != "tcp" {
		t.Fatal("malformed trusted hop did not fall back to peer")
	}
	s.TrustProxyHeaders = false
	r.Header.Set("X-Forwarded-For", "1.1.1.1")
	if s.rateIdentity(r).Source != "tcp" {
		t.Fatal("disabled trusted headers affected rate limit")
	}
}

func TestCollectUsesForwardingHeadersForStatsBehindProxy(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	r := httptest.NewRequest(http.MethodPost, "/api/collect", strings.NewReader(trackerEventBody))
	r.RemoteAddr = "203.0.113.20:35000"
	r.Header.Set("Forwarded", "for=8.8.8.8")
	w := httptest.NewRecorder()
	s.collectEvent(w, r, func(context.Context, string) (domain.Site, error) {
		return domain.Site{ID: 7, Timezone: "UTC"}, nil
	}, func(_ context.Context, msg map[string]any) (string, error) {
		if msg["ip_address"] != "8.8.8.8" {
			t.Fatalf("forwarding header did not reach stats IP: %#v", msg["ip_address"])
		}
		return "", nil
	})
	if w.Code != http.StatusNoContent {
		t.Fatalf("collect status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCollectAcknowledgesRobotPageLeaveWithoutPublishing(t *testing.T) {
	s := &Server{}
	s.ensureRuntimeDefaults()
	body := strings.Replace(trackerEventBody, `"page_view"`, `"page_leave"`, 1)
	r := httptest.NewRequest(http.MethodPost, "/api/collect", strings.NewReader(body))
	r.RemoteAddr = "203.0.113.20:35000"
	r.Header.Set("User-Agent", "Mozilla/5.0 HeadlessChrome/130.0.0.0")
	w := httptest.NewRecorder()
	published := false
	s.collectEvent(w, r, func(context.Context, string) (domain.Site, error) {
		return domain.Site{ID: 7, Timezone: "UTC"}, nil
	}, func(context.Context, map[string]any) (string, error) {
		published = true
		return "", nil
	})
	if w.Code != http.StatusNoContent {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if published {
		t.Fatal("robot page leave was published")
	}
}

func TestCollectPeerBudgetPrecedesDatabaseLookup(t *testing.T) {
	s := &Server{CollectPeerRatePerMinute: 1}
	s.ensureRuntimeDefaults()
	for i, want := range []int{404, 429} {
		r := httptest.NewRequest("POST", "/api/collect", strings.NewReader(trackerEventBody))
		r.Header.Set("X-Real-IP", []string{"1.1.1.1", "8.8.8.8"}[i])
		w := httptest.NewRecorder()
		s.collectEvent(w, r, func(context.Context, string) (domain.Site, error) {
			if i != 0 {
				t.Fatal("limited request reached SQL")
			}
			return domain.Site{}, sql.ErrNoRows
		}, nil)
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
	}
}
