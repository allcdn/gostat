package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gostat/internal/analytics"
)

func siteMetricsTestIDs(n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	return strings.Join(ids, ",")
}

func TestSiteMetricsBatchBounds(t *testing.T) {
	limit := siteMetricsTestIDs(analytics.MaxSiteMetricsBatch)
	for _, test := range []struct {
		query string
		want  []int64
	}{
		{"site_ids=9223372036854775807", []int64{9223372036854775807}},
		{"site_ids=3%2C1", []int64{3, 1}},
		{"site_ids=" + limit, nil},
	} {
		values, err := url.ParseQuery(test.query)
		if err != nil {
			t.Fatal(err)
		}
		got, err := siteMetricIDs(values)
		if err != nil || test.want != nil && !slices.Equal(got, test.want) || test.want == nil && len(got) != analytics.MaxSiteMetricsBatch {
			t.Fatalf("%s 返回 %v，错误 %v", test.query, got, err)
		}
	}
	for _, query := range []string{"", "site_ids=", "site_ids=0", "site_ids=-1", "site_ids=1,", "site_ids=1,,2", "site_ids=a",
		"site_ids=2,02", "site_ids=1&site_ids=2", "site_ids=9223372036854775808", "site_ids=" + limit + ",51", "site_ids=" + strings.Repeat("0", 1000) + "1"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/admin/v2/site-metrics?"+query, nil)
		(&Server{}).v2SiteMetrics(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"invalid_site"`) {
			t.Fatalf("无效编号返回 %d %s", w.Code, w.Body.String())
		}
	}
}

func TestSiteMetricsRequiresSession(t *testing.T) {
	handler := (&Server{}).Handler()
	for _, query := range []string{"site_ids=1,2", "site_ids="} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/api/admin/v2/site-metrics?"+query, nil)
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"unauthorized"`) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("未登录请求返回 %d %s", w.Code, w.Body.String())
		}
	}
}
