package httpapi

import (
	"testing"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/domain"
)

func TestReportSnapshotIdentityAndPrivacy(t *testing.T) {
	s := Server{ReportCache: NewReportCache(nil, "test")}
	site := domain.Site{ID: 3, Timezone: "Asia/Shanghai"}
	beforeMidnight := time.Date(2026, 12, 7, 15, 59, 55, 0, time.UTC)
	f := analytics.Filter{SiteID: site.ID, Now: beforeMidnight, Start: "2026-11-09", End: "2026-12-07", TableView: true}
	const base = "https://stats.example"
	k, ok := s.reportSnapshotKey(site, 7, analytics.ReportPage, f, base)
	if !ok {
		t.Fatal("受访排行未启用快照")
	}
	for _, change := range []func(*analytics.Filter){
		func(v *analytics.Filter) { v.TableView = false },
		func(v *analytics.Filter) { v.Page = 2 },
		func(v *analytics.Filter) { v.Sort, v.Order = "uv", "desc" },
		func(v *analytics.Filter) { v.Start = "2026-12-01" },
		func(v *analytics.Filter) { v.Visitor = "old" },
		func(v *analytics.Filter) { v.Now = beforeMidnight.Add(5 * time.Second) },
	} {
		v := f
		change(&v)
		if changed, allowed := s.reportSnapshotKey(site, 7, analytics.ReportPage, v, base); !allowed || changed == k {
			t.Fatalf("不同的视图、分页、排序、筛选或本地日期不能命中相同快照: %+v", v)
		}
	}
	v := f
	v.Now = beforeMidnight.Add(time.Second)
	if same, ok := s.reportSnapshotKey(site, 7, analytics.ReportPage, v, base); !ok || k != same {
		t.Fatal("同一站点日期的请求不应因时钟变化失去命中")
	}
	for _, kind := range []string{analytics.ReportIP, analytics.ReportVisits, analytics.ReportRealtime, analytics.ReportRecentSearch, analytics.ReportOverview, "unknown"} {
		if _, allowed := s.reportSnapshotKey(site, 7, kind, f, base); allowed {
			t.Fatalf("%s 不应复用聚合快照", kind)
		}
	}
	for _, change := range []func(*analytics.Filter){
		func(v *analytics.Filter) { v.IP = "192.0.2.1" },
		func(v *analytics.Filter) { v.EntryPath = "/private" },
		func(v *analytics.Filter) { v.Keyword = "search" },
		func(v *analytics.Filter) { v.Cursor = "cursor" },
	} {
		v := f
		change(&v)
		if _, allowed := s.reportSnapshotKey(site, 7, analytics.ReportPage, v, base); allowed {
			t.Fatal("不应缓存可识别访问的筛选")
		}
	}
	if _, allowed := s.reportSnapshotKey(site, -1, analytics.ReportPage, f, base); allowed {
		t.Fatal("无法核验保存策略时不应命中缓存")
	}
}
