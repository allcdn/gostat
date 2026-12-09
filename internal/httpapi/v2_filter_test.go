package httpapi

import (
	"errors"
	"net/http/httptest"
	"testing"

	"gostat/internal/analytics"
	"gostat/internal/domain"
)

func TestV2FilterRejectsMalformedPageNumbers(t *testing.T) {
	for _, name := range []string{"page", "root_page"} {
		for _, value := range []string{"0", "-1", "1.5", "1e2", "999999999999999999999"} {
			r := httptest.NewRequest("GET", "/api/admin/v2/report/domain?"+name+"="+value, nil)
			if _, _, err := (&Server{}).v2Filter(r, domain.Site{Timezone: "UTC"}); !errors.Is(err, analytics.ErrInvalidFilter) {
				t.Errorf("%s=%s: got %v, want invalid filter", name, value, err)
			}
		}
	}
}

func TestV2FilterAcceptsLegacyRealtimeWindowParam(t *testing.T) {
	request := httptest.NewRequest("GET", "/api/admin/v2/report/realtime?realtime_window=30", nil)
	filter, _, err := (&Server{}).v2Filter(request, domain.Site{Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if filter.Window != 30 {
		t.Fatalf("window=%d, want 30", filter.Window)
	}
}

func TestV2FilterReadsRootDomain(t *testing.T) {
	request := httptest.NewRequest("GET", "/api/admin/v2/report/domain?root_domain=example.com&root_page=2", nil)
	filter, _, err := (&Server{}).v2Filter(request, domain.Site{Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if filter.RootDomain != "example.com" {
		t.Fatalf("root_domain=%q, want example.com", filter.RootDomain)
	}
	if filter.RootPage != 2 {
		t.Fatalf("root_page=%d, want 2", filter.RootPage)
	}
}
