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

func TestVisitorCohortReportCache(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	db, ns := bootstrapTestStore(t)
	_, session := reportTestSession(t, db)
	c := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1})
	defer c.Close()
	s := &Server{Store: db, Analytics: analytics.NewWithBaseURL(db.DB(), "").EnableHLLOnly(), ReportCache: NewReportCache(c, ns)}
	handler := s.Handler()
	day := time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	path := "/api/admin/v2/report/visitor?site_id=1&view=table&start=" + day + "&end=" + day
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.DB().ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at) VALUES(1,?,7,3,2,5,3,0,UTC_TIMESTAMP(3))", day)
	read := func(query, status string) analytics.Report {
		t.Helper()
		res := adminRequest(handler, http.MethodGet, path+query, session, "", false)
		var r analytics.Report
		if err := json.Unmarshal(res.Body.Bytes(), &r); err != nil || res.Code != 200 || res.Header().Get("X-Gostat-Cache") != status {
			t.Fatalf("visitor request: HTTP=%d cache=%q err=%v", res.Code, res.Header().Get("X-Gostat-Cache"), err)
		}
		return r
	}
	for range 2 {
		r := read("", reportcache.Bypass)
		if r.Unavailable["rows"] == "" || r.Summary.UV != 3 || r.Summary.Visits != 5 {
			t.Fatal("未知分类必须保留流量且不缓存")
		}
	}
	for _, g := range []struct {
		k                  string
		pv, uv, ip, visits int
	}{{"new", 2, 1, 1, 1}, {"old", 5, 2, 2, 4}} {
		exec("INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES(1,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))", day, hotstats.VisitorCohortDimension, g.k, g.k, g.k, g.pv, g.uv, g.ip, g.visits)
	}
	for _, q := range []string{"", "&visitor=new", "&visitor=old"} {
		a := read(q, reportcache.Miss)
		b := read(q, reportcache.Hit)
		if len(a.Unavailable) != 0 || a.Summary.PV != b.Summary.PV || !a.UpdatedAt.Equal(b.UpdatedAt) || q == "" && a.Summary.PV != 7 || q == "&visitor=new" && a.Summary.PV != 2 || q == "&visitor=old" && a.Summary.PV != 5 {
			t.Fatalf("缓存分类 %q: %+v %v", q, a.Summary, a.Unavailable)
		}
	}
}
