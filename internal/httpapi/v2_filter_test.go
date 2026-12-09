package httpapi

import (
	"net/http/httptest"
	"testing"

	"gostat/internal/domain"
)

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
