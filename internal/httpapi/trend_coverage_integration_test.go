//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/analytics"
	"gostat/internal/hotstats"
	"gostat/internal/reportcache"
)

func TestTrendHTTPPartialHourIsNotCached(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	db, ns := bootstrapTestStore(t)
	_, session := reportTestSession(t, db)
	c := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1})
	defer c.Close()
	h := (&Server{Store: db, Analytics: analytics.NewWithBaseURL(db.DB(), "").EnableHLLOnly(), ReportCache: NewReportCache(c, ns)}).Handler()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.DB().ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE sites SET timezone='Asia/Shanghai' WHERE id=1")
	exec("INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,updated_at) VALUES(1,'2026-12-09',4,4,1,4,4,UTC_TIMESTAMP(3))")
	addHour := func(hour int64) {
		exec("INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at) VALUES(1,?,2,2,1,2,UTC_TIMESTAMP(3))", time.Date(2026, 12, 8, int(hour), 0, 0, 0, time.UTC))
	}
	addHour(17)
	path := "/api/admin/v2/report/trend?site_id=1&start=2026-12-09&end=2026-12-09"
	read := func(path, cache string) analytics.Report {
		t.Helper()
		res := adminRequest(h, http.MethodGet, path, session, "", false)
		var r analytics.Report
		if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("X-Gostat-Cache") != cache || json.Unmarshal(res.Body.Bytes(), &r) != nil {
			t.Fatalf("HTTP=%d cache=%s body=%s", res.Code, res.Header().Get("X-Gostat-Cache"), res.Body.String())
		}
		return r
	}
	r := read(path, reportcache.Bypass)
	if r.Summary.PV != 4 || len(r.Series) != 1 || r.Series[0].PV != 2 || len(r.Warnings) == 0 || r.Unavailable["series"] != "" {
		t.Fatal(r)
	}
	r = read(path+"&granularity=day&compare=previous", reportcache.Bypass)
	if r.Granularity != "day" || len(r.Rows) != 1 || r.Rows[0].PV != 4 || r.Unavailable["summary.compare"] != "detail_coverage_unavailable" {
		t.Fatal(r)
	}
	addHour(18)
	for _, cache := range []string{reportcache.Miss, reportcache.Hit} {
		r = read(path, cache)
		if len(r.Series) != 2 || len(r.Warnings) != 0 || len(r.Rows) != 2 || r.Summary.PV != 4 || r.Granularity != "hour" {
			t.Fatal(r)
		}
	}
	for _, kind := range []string{"new", "old"} {
		r = read(path+"&visitor="+kind, reportcache.Bypass)
		if r.Unavailable["summary"] != "detail_coverage_unavailable" || len(r.Rows)+len(r.Series) != 0 {
			t.Fatal(r)
		}
	}
	for _, g := range []struct {
		key string
		n   int
	}{{"new", 1}, {"old", 3}} {
		exec("INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(1,'2026-12-09',?,UNHEX(SHA2(?,256)),?,?,?,?,1,?,UTC_TIMESTAMP(3))", hotstats.VisitorCohortDimension, g.key, g.key, g.key, g.n, g.n, g.n)
	}
	for _, g := range []struct {
		key string
		n   int64
	}{{"new", 1}, {"old", 3}} {
		r = read(path+"&visitor="+g.key, reportcache.Miss)
		if r.Granularity != "day" || r.Summary.UV != g.n || r.Summary.Visits != g.n || len(r.Rows) != 1 || r.Rows[0].PV != g.n || r.Rows[0].IP != 1 || len(r.Unavailable) != 0 {
			t.Fatal(r)
		}
	}
}
