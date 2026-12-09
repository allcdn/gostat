//go:build integration

package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/analytics"
	"gostat/internal/hotstats"
	"gostat/internal/reportcache"
	"gostat/internal/repository/mariadb"
)

func TestDashboardCacheKeepsHistoricalCardGap(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	db, ns := bootstrapTestStore(t)
	_, session := reportTestSession(t, db)
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, MaxRetries: -1})
	defer client.Close()
	s := &Server{Store: db, Analytics: analytics.NewWithBaseURL(db.DB(), "").EnableHLLOnly(), ReportCache: NewReportCache(client, ns)}
	handler := s.Handler()
	// 让站点处于白天，避免两次实际 HTTP 查询之间恰好跨越自然日。
	now := time.Now().UTC()
	zone := "UTC"
	if now.Hour() < 6 || now.Hour() >= 18 {
		zone = "Etc/GMT-12"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().ExecContext(t.Context(), "UPDATE sites SET timezone=? WHERE id=1", zone); err != nil {
		t.Fatal(err)
	}
	today := now.In(loc)
	for _, day := range []time.Time{today.AddDate(0, 0, -1), today} {
		_, err := db.DB().ExecContext(t.Context(), "INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,updated_at) VALUES(1,?,1,1,1,1,1,?)", day.Format(time.DateOnly), day.Add(-time.Minute).UTC())
		if err != nil {
			t.Fatal(err)
		}
		// 本例只缺昨日同刻的小时明细；两个自然日的访客分类都有已核实的 PV 覆盖。
		if _, err := db.DB().ExecContext(t.Context(), `INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(1,?,?,UNHEX(SHA2('new',256)),'new','new',1,1,1,1,?)`, day.Format(time.DateOnly), hotstats.VisitorCohortDimension, day.Add(-time.Minute).UTC()); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/admin/v2/overview?site_id=1&view=dashboard&start=" + today.AddDate(0, 0, -29).Format(time.DateOnly) + "&end=" + today.Format(time.DateOnly)
	first := adminRequest(handler, http.MethodGet, path, session, "", false)
	var report analytics.Report
	if err := json.Unmarshal(first.Body.Bytes(), &report); err != nil || first.Code != http.StatusOK || report.Overview == nil || report.Summary.PV != 2 || len(report.Unavailable) != 1 || report.Unavailable["overview.yesterday_at_now"] != "detail_coverage_unavailable" {
		t.Fatalf("日摘要或昨日同刻覆盖标记不符：HTTP %d，PV=%d，缺失=%v，err=%v", first.Code, report.Summary.PV, report.Unavailable, err)
	}
	second := adminRequest(handler, http.MethodGet, path, session, "", false)
	if first.Header().Get("X-Gostat-Cache") != reportcache.Miss || second.Header().Get("X-Gostat-Cache") != reportcache.Hit || second.Header().Get("Cache-Control") != "no-store" || second.Code != http.StatusOK || !bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
		t.Fatalf("昨日同刻缺少明细时应复用同一带提示的概况快照，首次 %s，再次 %s", first.Header().Get("X-Gostat-Cache"), second.Header().Get("X-Gostat-Cache"))
	}
}

func TestCachedSiteListAndDashboard(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未指定隔离 Redis")
	}
	store, ns := bootstrapTestStore(t)
	_, session := reportTestSession(t, store)
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 11, ContextTimeoutEnabled: true, MaxRetries: -1})
	defer client.Close()
	cache := NewReportCache(client, ns)
	s := &Server{Store: store, ReportCache: cache}
	handler, ctx := s.Handler(), t.Context()
	site, err := store.SiteForUser(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	y, m, d := time.Now().In(loc).Date()
	yesterday := time.Date(y, m, d-1, 12, 0, 0, 0, loc)
	add := func(id string) {
		t.Helper()
		if err := store.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: site.ID, AnalyticsEpoch: site.AnalyticsEpoch, Timezone: site.Timezone,
			Time: yesterday.UTC(), EventID: id, PageViewID: id, SessionKey: id, VisitorKey: id, IPHash: "shared",
			SourceType: "direct", URL: "https://site.test/a", Path: "https://site.test/a", Host: "site.test"}); err != nil {
			t.Fatal(err)
		}
	}
	var lastCache string
	get := func(path string, want int) []byte {
		t.Helper()
		res := adminRequest(handler, "GET", path, session, "", false)
		lastCache = res.Header().Get("X-Gostat-Cache")
		if res.Code != want || res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: HTTP %d", path, res.Code)
		}
		return res.Body.Bytes()
	}
	list := func(ids string) analytics.SiteMetricsSnapshot {
		t.Helper()
		var v analytics.SiteMetricsSnapshot
		if err := json.Unmarshal(get("/api/admin/v2/site-metrics?site_ids="+ids, 200), &v); err != nil || v.Sites == nil || v.UpdatedAt.IsZero() {
			t.Fatalf("列表快照无效: %v", err)
		}
		return v
	}
	overview := "/api/admin/v2/overview?site_id=1&start=" + yesterday.Format("2006-01-02") + "&end=" + yesterday.Format("2006-01-02")
	report := func(view string) analytics.Report {
		t.Helper()
		var v analytics.Report
		if err := json.Unmarshal(get(overview+"&view="+view, 200), &v); err != nil || v.Overview == nil {
			t.Fatalf("概况报表无效: %v", err)
		}
		return v
	}
	path := func(kind string) string {
		return "/api/admin/v2/report/" + kind + "?site_id=1&start=" + yesterday.Format(time.DateOnly) + "&end=" + yesterday.Format(time.DateOnly)
	}
	aggregate := func(query string) analytics.Report {
		t.Helper()
		var v analytics.Report
		if err := json.Unmarshal(get(query, 200), &v); err != nil || v.UpdatedAt.IsZero() {
			t.Fatalf("标准报表无效：%v", err)
		}
		return v
	}
	add("first")
	a, b := list("1"), report("dashboard")
	sourceTable := path("source") + "&view=table"
	source := aggregate(sourceTable)
	if lastCache != reportcache.Miss || len(source.Series) != 0 || len(source.Rows) == 0 {
		t.Fatal("来源表格视图应首次回源且不查询时间序列")
	}
	if hit := aggregate(sourceTable); lastCache != reportcache.Hit || !reflect.DeepEqual(hit, source) {
		t.Fatal("普通报表未复用包含原截止时间的完整结果")
	}
	if full := aggregate(path("source")); lastCache != reportcache.Miss || len(full.Series) == 0 || !reflect.DeepEqual(full.Rows, source.Rows) || !reflect.DeepEqual(full.Summary, source.Summary) {
		t.Fatal("完整来源报表错误复用表格视图，或表格数据与完整视图不一致")
	}
	trendPath := path("trend")
	trend := aggregate(trendPath)
	if lastCache != reportcache.Miss || len(trend.Series) == 0 || len(trend.Rows) == 0 {
		t.Fatal("首次趋势缺少实际序列或明细")
	}
	add("second")
	if hit := aggregate(trendPath); lastCache != reportcache.Hit || !reflect.DeepEqual(hit, trend) || hit.Summary.PV != 1 {
		t.Fatal("趋势快照更新了截止时间或计数")
	}
	if filtered := aggregate(trendPath + "&compare=previous"); lastCache != reportcache.Miss || filtered.Summary.PV != 2 {
		t.Fatal("对比选项错误复用了普通趋势数据")
	}
	for _, kind := range []string{"ip", "visits", "recent_search", "realtime"} {
		aggregate(path(kind))
		if lastCache != reportcache.Bypass {
			t.Fatalf("%s 不应写入或读取共享快照", kind)
		}
	}
	get(trendPath+"&view=table", http.StatusBadRequest)
	if hit := list("1"); lastCache != reportcache.Hit || !hit.UpdatedAt.Equal(a.UpdatedAt) || hit.Sites[0].Yesterday.PV != 1 {
		t.Fatalf("列表命中未保留原数据和截止时间: %+v", hit)
	}
	if hit := report("dashboard"); lastCache != reportcache.Hit || !hit.UpdatedAt.Equal(b.UpdatedAt) || hit.Summary.PV != 1 || hit.Overview.Rankings == nil {
		t.Fatal("概况未重用原快照")
	}
	if full := report("full"); lastCache != reportcache.Bypass || full.Summary.PV != 2 || full.Overview.Rankings != nil {
		t.Fatal("完整视图错误复用了精简概况")
	}
	policy, err := store.GlobalSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ScheduleGlobalSettings(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if hit := list("1"); lastCache != reportcache.Miss || hit.Sites[0].Yesterday.PV != 2 {
		t.Fatal("保存策略换代后仍命中旧列表")
	}
	if hit := report("dashboard"); lastCache != reportcache.Miss || hit.Summary.PV != 2 {
		t.Fatal("保存策略换代后仍命中旧概况")
	}
	if out := aggregate(trendPath); lastCache != reportcache.Miss || out.Summary.PV != 2 {
		t.Fatal("新保存策略仍复用旧趋势")
	}
	second, err := store.CreateSite(ctx, 1, "Second", "second.test", "UTC", "second-site")
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(second.ID, 10)
	other := list(id)
	batch := list(id + ",1")
	if len(batch.Sites) != 2 || batch.Sites[0].SiteID != 1 || batch.UpdatedAt.Equal(other.UpdatedAt) ||
		!list("1,"+id).UpdatedAt.Equal(batch.UpdatedAt) {
		t.Fatal("不同生成时刻的行不能拼成同批快照，编号顺序不应改变命中结果")
	}
	if _, err := store.DB().ExecContext(ctx, "DELETE FROM site_members WHERE site_id=1 AND user_id=1"); err != nil {
		t.Fatal(err)
	}
	if rows := list("1," + id).Sites; len(rows) != 1 || rows[0].SiteID != second.ID {
		t.Fatal("列表缓存向已撤销权限的用户展示了数据")
	}
	get(overview+"&view=dashboard", http.StatusForbidden)
	get(trendPath, http.StatusForbidden)
	if _, err := store.DB().ExecContext(ctx, "INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(1,1,'owner',UTC_TIMESTAMP(3))"); err != nil {
		t.Fatal(err)
	}
	// Redis 读写失败只跳过缓存，不把异常当作零值或延长旧快照寿命。
	down := redis.NewClient(&redis.Options{Addr: addr, DB: 11})
	_ = down.Close()
	handler = (&Server{Store: store, ReportCache: NewReportCache(down, ns)}).Handler()
	add("third")
	if hit := list("1"); lastCache != reportcache.Bypass || hit.Sites[0].Yesterday.PV != 3 {
		t.Fatal("Redis 不可用时列表没有回退到数据库")
	}
	if hit := report("dashboard"); lastCache != reportcache.Bypass || hit.Summary.PV != 3 {
		t.Fatal("Redis 不可用时概况没有回退到数据库")
	}
	if out := aggregate(trendPath); lastCache != reportcache.Bypass || out.Summary.PV != 3 {
		t.Fatal("Redis 不可用时趋势没有回退到数据库")
	}
	handler = s.Handler()
	confirm, _ := json.Marshal(map[string]string{"confirmation": site.Domain})
	if res := adminRequest(handler, "POST", "/api/admin/sites/1/clear-data", session, string(confirm), true); res.Code != http.StatusAccepted {
		t.Fatalf("清空请求: HTTP %d", res.Code)
	}
	if rows := list("1").Sites; len(rows) != 1 || rows[0].Today != nil || rows[0].Yesterday != nil {
		t.Fatal("清空期间不应展示旧统计")
	}
	get(overview+"&view=dashboard", http.StatusConflict)
	get(trendPath, http.StatusConflict)
	if res := adminRequest(handler, "DELETE", "/api/admin/sites/"+id, session, "", true); res.Code != http.StatusNoContent || len(list(id).Sites) != 0 {
		t.Fatal("删除后不应通过列表缓存访问该站点")
	}
}
