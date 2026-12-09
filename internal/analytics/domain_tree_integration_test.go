//go:build integration

package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestDomainReportFiltersAndGroupsByRegistrableRoot(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('domain-tree-test','domain-tree.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String())
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM dimension_daily WHERE site_id=?", siteID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM dimension_identity_days WHERE site_id=?", siteID)
		_, _ = db.ExecContext(context.Background(), "DELETE FROM sites WHERE id=?", siteID)
	})
	day := "2026-12-08"
	for _, item := range []struct {
		host string
		pv   int64
		uv   int64
		ip   int64
	}{
		{"https://example.com", 5, 2, 2},
		{"https://www.example.com", 9, 4, 3},
		{"https://api.example.com", 7, 3, 2},
		{"https://shop.example.com.cn", 11, 5, 4},
		{"https://www.example.com.cn", 4, 2, 2},
		{"https://shop.demo.gostat.local.cn", 3, 1, 1},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			siteID, day, "host", item.host, item.host, item.host, item.pv, item.uv, item.ip, item.pv); err != nil {
			t.Fatal(err)
		}
	}
	identity := 0
	insertIdentity := func(host, kind string, count int) {
		t.Helper()
		sharedKey := fmt.Sprintf("%064x", map[string]int{"v": 900, "i": 901}[kind])
		for index := 0; index < count; index++ {
			identity++
			key := fmt.Sprintf("%064x", identity)
			if index == 0 {
				key = sharedKey
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO dimension_identity_days
				(site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
				VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?)`,
				siteID, day, "host", host, kind, key); err != nil {
				t.Fatal(err)
			}
		}
	}
	insertIdentity("https://example.com", "v", 2)
	insertIdentity("https://www.example.com", "v", 4)
	insertIdentity("https://api.example.com", "v", 3)
	insertIdentity("https://example.com", "i", 2)
	insertIdentity("https://www.example.com", "i", 3)
	insertIdentity("https://api.example.com", "i", 2)
	store := NewWithBaseURL(db, "https://domain-tree.invalid")
	report, err := store.Pages(ctx, Filter{
		SiteID: siteID, Start: day, End: day, Timezone: loc.String(),
		ReportType: ReportDomain, PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRoot != "" || len(report.Rows) != 0 {
		t.Fatalf("default root=%q rows=%#v, want collapsed roots", report.DomainRoot, report.Rows)
	}
	if len(report.DomainRoots) != 3 || report.DomainRoots[0].Key != "example.com" || report.DomainRoots[0].Domains != 3 ||
		report.DomainRoots[0].PV != 21 || report.DomainRoots[0].UV != 7 || report.DomainRoots[0].IP != 5 ||
		report.DomainRoots[0].Accuracy != "exact" {
		t.Fatalf("domain roots=%#v", report.DomainRoots)
	}
	report, err = store.Pages(ctx, Filter{
		SiteID: siteID, Start: day, End: day, Timezone: loc.String(),
		ReportType: ReportDomain, RootDomain: "example.com", PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRoot != "example.com" {
		t.Fatalf("selected root=%q, want example.com", report.DomainRoot)
	}
	if len(report.Rows) != 3 {
		t.Fatalf("rows=%d, want 3: %#v", len(report.Rows), report.Rows)
	}
	if report.DomainRootSummary == nil || report.DomainRootSummary.PV != 21 || report.DomainRootSummary.UV != 7 ||
		report.DomainRootSummary.IP != 5 || report.DomainRootSummary.Accuracy != "exact" {
		t.Fatalf("root summary=%#v", report.DomainRootSummary)
	}
	for _, row := range report.Rows {
		if row.Key != "https://example.com" && row.Key != "https://www.example.com" && row.Key != "https://api.example.com" {
			t.Fatalf("unexpected host under example.com: %q", row.Key)
		}
	}
	hllReport, err := NewWithBaseURL(db, "https://domain-tree.invalid").EnableHLLOnly().Pages(ctx, Filter{
		SiteID: siteID, Start: day, End: day, Timezone: loc.String(),
		ReportType: ReportDomain, RootDomain: "example.com", PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hllReport.Rows) != 3 {
		t.Fatalf("HLL rows=%#v, want only example.com hosts", hllReport.Rows)
	}
	report, err = store.Pages(ctx, Filter{
		SiteID: siteID, Start: day, End: day, Timezone: loc.String(),
		ReportType: ReportDomain, RootDomain: "shop.example.com.cn", PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRoot != "example.com.cn" || len(report.Rows) != 2 {
		t.Fatalf("root=%q rows=%#v", report.DomainRoot, report.Rows)
	}
	report, err = store.Pages(ctx, Filter{
		SiteID: siteID, Start: day, End: day, Timezone: loc.String(),
		ReportType: ReportDomain, RootPage: 2, PageSize: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRootPage != 2 || report.DomainRootsTotal != 3 || len(report.DomainRoots) != 1 ||
		report.DomainRoots[0].Key != "example.com.cn" {
		t.Fatalf("root page=%d total=%d roots=%#v", report.DomainRootPage, report.DomainRootsTotal, report.DomainRoots)
	}
}

func TestDomainTreeGlobalRankingAndIndependentPages(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.exec(t, `INSERT INTO dimension_daily
		(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,?,'host',UNHEX(SHA2(host,256)),host,host,200-n,n,MOD(n+3,25)+1,MOD(n+7,25)+1,UTC_TIMESTAMP()
		FROM (SELECT seq n, CONCAT('https://www.r',LPAD(seq,2,'0'),'.test') host FROM seq_1_to_25) h`, id, f.day)
	f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
		SELECT d.site_id,d.bucket_date,'host',d.dimension_hash,'v',seq FROM dimension_daily d JOIN seq_1_to_25 ON seq<=d.uv WHERE site_id=?
		UNION ALL SELECT d.site_id,d.bucket_date,'host',d.dimension_hash,'i',seq FROM dimension_daily d JOIN seq_1_to_25 ON seq<=d.ip WHERE site_id=?`, id, id)
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), TableView: true, PageSize: 20}
	for _, tc := range []struct{ metric, order, first, next string }{
		{"pv", "desc", "r01.test", "r21.test"}, {"uv", "desc", "r25.test", "r05.test"},
		{"ip", "desc", "r21.test", "r01.test"}, {"visits", "desc", "r17.test", "r22.test"},
		{"uv", "asc", "r01.test", "r21.test"},
	} {
		t.Run(tc.metric+"-"+tc.order, func(t *testing.T) {
			g := filter
			g.Metric, g.Order = tc.metric, tc.order
			seen := map[string]bool{}
			for page, want := range []string{tc.first, tc.next} {
				g.RootPage = page + 1
				report, err := f.V2Report(t.Context(), ReportDomain, g)
				if err != nil {
					t.Fatal(err)
				}
				if report.DomainRootsTotal != 25 || len(report.DomainRoots) == 0 || report.DomainRoots[0].Key != want {
					t.Fatalf("page %d first=%v, want %s (total=%d)", page+1, report.DomainRoots, want, report.DomainRootsTotal)
				}
				for _, root := range report.DomainRoots {
					if root.Accuracy != "exact" {
						t.Fatalf("unreconciled root %s: %+v", root.Key, root)
					}
					if seen[root.Key] {
						t.Fatalf("duplicate %s on page %d", root.Key, page+1)
					}
					seen[root.Key] = true
				}
			}
			if len(seen) != 25 {
				t.Fatalf("paged roots=%d", len(seen))
			}
		})
	}
	filter.Metric, filter.RootDomain = "pv", "r25.test"
	report, err := f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRoot != filter.RootDomain || report.DomainRootSummary == nil || len(report.Rows) != 1 || report.Rows[0].Key != "https://www.r25.test" {
		t.Fatalf("off-page expansion: selected=%q summary=%v rows=%v", report.DomainRoot, report.DomainRootSummary, report.Rows)
	}
	if report.DomainRootSelf != nil {
		t.Fatalf("unexpected apex traffic: %+v", report.DomainRootSelf)
	}
	filter.Sort, filter.Order = "ip", "asc"
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || len(report.DomainRoots) == 0 || report.DomainRoots[0].Key != "r22.test" {
		t.Fatalf("explicit sort: %v, %v", report.DomainRoots, err)
	}
}

func TestDomainTreeCanonicalHostRows(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	next := f.day.AddDate(0, 0, 1)
	for _, item := range []struct {
		key string
		day time.Time
		pv  int
	}{
		{"https://api.example.com:8443/old/path", f.day, 8}, {"HTTP://Api.Example.Com./next", next, 6},
		{"api.example.com", f.day, 4}, {"http://example.com:80/path", f.day, 3},
		{"https://[2001:0db8::1]:443/path", f.day, 2}, {"http://2001:db8::1", next, 1},
	} {
		f.exec(t, `INSERT INTO dimension_daily (site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,'host',UNHEX(SHA2(?,256)),?,?,?,1,1,1,UTC_TIMESTAMP())`, id, item.day, item.key, item.key, item.key, item.pv)
		f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
			VALUES(?,?,'host',UNHEX(SHA2(?,256)),'v','shared')`, id, item.day, item.key)
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: next.Format(dateLayout), RootDomain: "example.com", TableView: true, PageSize: 1}
	report, err := f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalRows == nil || *report.TotalRows != 2 || report.DomainRootSummary == nil || report.DomainRootSummary.PV != 21 || report.DomainRootSummary.UV != 1 || report.DomainRootSummary.IP != 4 || report.DomainRootSummary.Accuracy != "estimated" {
		t.Fatalf("canonical root: total=%v summary=%+v", report.TotalRows, report.DomainRootSummary)
	}
	if len(report.Rows) != 1 || report.Rows[0].Key != "https://api.example.com" || report.Rows[0].PV != 18 || report.Rows[0].UV != 1 || report.Rows[0].IP != 3 {
		t.Fatalf("canonical host: %+v", report.Rows)
	}
	if report.DomainRootSelf == nil || report.DomainRootSelf.Host != "example.com" || report.DomainRootSelf.PV != 3 || report.DomainRootSelf.Key != "http://example.com" || report.DomainRootSummary.UVAccuracy != "exact" || report.DomainRootSummary.IPAccuracy != "estimated" {
		t.Fatalf("off-page apex/accuracy: %+v, %+v", report.DomainRootSelf, report.DomainRootSummary)
	}
	var wire struct {
		Self struct {
			Host string `json:"host"`
			PV   int64  `json:"pv"`
		} `json:"domain_root_self"`
		Roots []struct {
			UVAccuracy string `json:"uv_accuracy"`
			IPAccuracy string `json:"ip_accuracy"`
		} `json:"domain_roots"`
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Self.Host != "example.com" || wire.Self.PV != 3 || len(wire.Roots) != 1 || wire.Roots[0].UVAccuracy != "exact" || wire.Roots[0].IPAccuracy != "estimated" {
		t.Fatalf("JSON contract: %+v", wire)
	}
	hll := NewWithBaseURL(f.db, "").EnableHLLOnly()
	estimate, err := hll.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || estimate.DomainRootSummary == nil || estimate.DomainRootSummary.UV != 4 || estimate.DomainRootSummary.UVAccuracy != "estimated" {
		t.Fatalf("HLL-only with legacy members: %+v, %v", estimate.DomainRootSummary, err)
	}
	filter.Page = 2
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) != 1 || report.Rows[0].Key != "http://example.com" || report.Rows[0].PV != 3 {
		t.Fatalf("apex row: %+v", report.Rows)
	}
	if report.DomainRootSelf == nil || *report.DomainRootSelf != report.Rows[0] {
		t.Fatalf("apex row and separate field disagree: %+v, %+v", report.DomainRootSelf, report.Rows[0])
	}
	filter.Page, filter.RootDomain = 1, "[2001:db8::1]"
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRoot != "2001:db8::1" || report.DomainRootSummary == nil || report.DomainRootSummary.Key != "https://[2001:db8::1]" || len(report.Rows) != 1 || report.Rows[0].Key != "https://[2001:db8::1]" || report.Rows[0].PV != 3 {
		t.Fatalf("IPv6: selected=%q summary=%+v rows=%v", report.DomainRoot, report.DomainRootSummary, report.Rows)
	}
}

func TestDomainTreeRanksReconciledCounts(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.exec(t, `INSERT INTO dimension_daily (site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,DATE_ADD(?,INTERVAL days.seq-1 DAY),'host',UNHEX(SHA2(host,256)),host,host,10,IF(n=25,2,3),1,1,UTC_TIMESTAMP()
		FROM seq_1_to_2 days CROSS JOIN (SELECT seq n,CONCAT('https://r',LPAD(seq,2,'0'),'.test') host FROM seq_1_to_25) h`, id, f.day)
	f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
		SELECT d.site_id,d.bucket_date,'host',d.dimension_hash,'v',IF(d.dimension_key='https://r25.test',CONCAT(d.bucket_date,':',seq),seq)
		FROM dimension_daily d JOIN seq_1_to_3 ON seq<=d.uv WHERE d.site_id=?`, id)
	f.exec(t, `INSERT INTO daily_metrics (site_id,bucket_date,pv,uv,ip,visits,updated_at)
		SELECT site_id,bucket_date,SUM(pv),5,1,SUM(visits),UTC_TIMESTAMP() FROM dimension_daily WHERE site_id=? GROUP BY site_id,bucket_date`, id)
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.AddDate(0, 0, 1).Format(dateLayout), Metric: "uv", TableView: true}
	report, err := f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.DomainRoots) != 20 || report.DomainRoots[0].Key != "r25.test" || report.DomainRoots[0].UV != 4 || report.DomainRoots[0].UVAccuracy != "exact" || report.DomainRoots[1].Key != "r01.test" || report.DomainRoots[1].UV != 3 {
		t.Fatalf("rank by reconciled count: %+v", report.DomainRoots)
	}
	filter.Metric, filter.Sort = "pv", "uv"
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || len(report.DomainRoots) != 20 || report.DomainRoots[0].Key != "r25.test" || report.DomainRoots[0].Share != 0.04 {
		t.Fatalf("UV sort with PV share: %v, %v", report.DomainRoots, err)
	}
}

func TestDomainTreeCandidateLimit(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.exec(t, `INSERT INTO dimension_daily (site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,?,'host',UNHEX(SHA2(host,256)),host,host,pv,1,1,1,UTC_TIMESTAMP()
		FROM (SELECT CONCAT('https://r',LPAD(seq,4,'0'),'.test') host, 5002-seq pv FROM seq_1_to_5001) h`, id, f.day)
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.AddDate(0, 0, -365).Format(dateLayout), End: f.day.Format(dateLayout), TableView: true, RootPage: 26, RootDomain: "r5000.test", PageSize: 20}
	hll := NewWithBaseURL(f.db, "").EnableHLLOnly()
	report, err := hll.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if !report.DomainRootsTruncated || report.DomainRootsTotal != 5000 || len(report.DomainRoots) != 20 || report.DomainRoots[0].Key != "r0501.test" || !strings.Contains(strings.Join(report.Warnings, " "), "5000") || report.DomainRoot != filter.RootDomain || len(report.Rows) != 1 {
		t.Fatalf("bounded domain listing: truncated=%v total=%d page size=%d selected=%q warnings=%v", report.DomainRootsTruncated, report.DomainRootsTotal, len(report.DomainRoots), report.DomainRoot, report.Warnings)
	}
	filter.RootDomain = "r5001.test"
	report, err = hll.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || !report.DomainRootsTruncated || report.DomainRoot != "" || len(report.Rows) != 0 {
		t.Fatalf("discarded root=%q, err=%v", report.DomainRoot, err)
	}
	f.exec(t, `DELETE FROM dimension_daily WHERE site_id=? AND dimension_key='https://r0001.test'`, id)
	filter.Metric = "uv"
	start := time.Now()
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	t.Logf("5000 tied host keys, 366-day UV ranking: %v", time.Since(start).Round(time.Millisecond))
	if err != nil || report.DomainRootsTruncated || report.DomainRootsTotal != 5000 || report.DomainRoot != filter.RootDomain || len(report.DomainRoots) != 20 || report.DomainRoots[0].Key != "r0502.test" {
		t.Fatalf("exactly 5000: truncated=%v selected=%q err=%v", report.DomainRootsTruncated, report.DomainRoot, err)
	}
}

func TestDomainTreeCoverageByDayAndKey(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for day := 0; day < 2; day++ {
		at := f.day.AddDate(0, 0, day)
		f.exec(t, `INSERT INTO dimension_daily (site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,'host',UNHEX(SHA2('example.com',256)),'example.com','example.com',5,2,1,1,UTC_TIMESTAMP())`, id, at)
		// UV 身份记录分别为 3 和 1，总数碰巧等于日计数 2+2。
		f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
			SELECT ?,?,'host',UNHEX(SHA2('example.com',256)),'v',seq FROM seq_1_to_3 WHERE seq<=?`, id, at, 3-2*day)
		f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
			VALUES(?,?,'host',UNHEX(SHA2('example.com',256)),'i','shared')`, id, at)
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.AddDate(0, 0, 1).Format(dateLayout), RootDomain: "example.com", Metric: "ip", TableView: true}
	report, err := f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []*ReportRow{report.DomainRootSummary, report.DomainRootSelf} {
		if g == nil || g.UV != 4 || g.IP != 1 || g.UVAccuracy != "estimated" || g.IPAccuracy != "exact" {
			t.Fatalf("day coverage: %+v", g)
		}
	}
}

func TestDomainTreeFilteredHosts(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for i, host := range []string{"a.api.example.com", "example.com", "other.test", "a.api.example.com"} {
		device, visitor := "mobile", "shared"
		if i == 2 {
			device, visitor = "desktop", "other"
		}
		key := fmt.Sprintf("%064x", i+1)
		err := f.repo.ApplyPageView(t.Context(), mariadb.IngestEvent{SiteID: id, Timezone: "UTC", Time: f.day.Add(time.Duration(i+1) * time.Hour), EventID: key, PageViewID: key, SessionKey: key, VisitorKey: visitor, IPHash: "same-ip", IPVersion: 4, Device: device, URL: "https://" + host + "/p", Path: "https://" + host + "/p", Host: host, SourceType: "direct"})
		if err != nil {
			t.Fatal(err)
		}
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), Device: "mobile", RootDomain: "example.com", Metric: "uv", TableView: true}
	report, err := f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil {
		t.Fatal(err)
	}
	if report.DomainRootsTotal != 1 || len(report.Rows) != 2 || report.DomainRootSummary == nil || report.DomainRootSummary.PV != 3 || report.DomainRootSummary.Visits != 3 || report.DomainRootSummary.UV != 1 || report.DomainRootSummary.IP != 1 || report.DomainRootSummary.Accuracy != "exact" {
		t.Fatalf("filtered domain: roots=%v rows=%v summary=%+v", report.DomainRoots, report.Rows, report.DomainRootSummary)
	}
	hll := NewWithBaseURL(f.db, "").EnableHLLOnly()
	legacy, err := hll.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || legacy.DomainRootSummary == nil || legacy.DomainRootSummary.UV != 1 || legacy.DomainRootSummary.Accuracy != "exact" {
		t.Fatalf("verified legacy day in HLL mode: %+v, %v", legacy, err)
	}
	filter.End = f.day.AddDate(0, 0, 1).Format(dateLayout)
	report, err = f.V2Report(t.Context(), ReportDomain, filter)
	if err != nil || report.Unavailable["rows"] != "joint_dimension_unavailable" || len(report.DomainRoots)+len(report.Rows) != 0 {
		t.Fatalf("filtered multiday: %+v, %v", report, err)
	}
}

func TestDomainTreeLongRangeReadBudget(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.exec(t, `INSERT INTO dimension_daily (site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,DATE_ADD(?, INTERVAL days.seq-1 DAY),'host',UNHEX(SHA2(host,256)),host,host,1,1,1,1,UTC_TIMESTAMP()
		FROM seq_1_to_366 days CROSS JOIN (SELECT CONCAT('https://r',LPAD(seq,2,'0'),'.test') host FROM seq_1_to_25) h`, id, f.day)
	f.exec(t, `INSERT INTO dimension_identity_days (site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
		SELECT d.site_id,d.bucket_date,'host',d.dimension_hash,k.kind,'shared' FROM dimension_daily d
		CROSS JOIN (SELECT 'v' kind UNION ALL SELECT 'i') k WHERE d.site_id=?`, id)
	f.exec(t, `INSERT INTO daily_metrics (site_id,bucket_date,pv,uv,ip,visits,updated_at)
		SELECT site_id,bucket_date,SUM(pv),1,1,SUM(visits),UTC_TIMESTAMP() FROM dimension_daily WHERE site_id=? GROUP BY site_id,bucket_date`, id)
	f.exec(t, `INSERT INTO metric_identity_days (site_id,bucket_date,kind,identity_key)
		SELECT d.site_id,d.bucket_date,k.kind,'shared' FROM daily_metrics d CROSS JOIN (SELECT 'v' kind UNION ALL SELECT 'i') k WHERE d.site_id=?`, id)
	view, release, err := f.readSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	status := func(query string) int64 {
		t.Helper()
		var name string
		var n int64
		if err := view.readTx.QueryRowContext(t.Context(), query).Scan(&name, &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const readStatus = "SHOW SESSION STATUS LIKE 'Rows_read'"
	const selectStatus = "SHOW SESSION STATUS LIKE 'Com_select'"
	for _, days := range []int{7, 30, 366} {
		for _, metric := range []string{"pv", "uv", "ip", "visits"} {
			filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.AddDate(0, 0, days-1).Format(dateLayout), RootDomain: "r25.test", PageSize: 20, Metric: metric, TableView: true}
			reads, selects := status(readStatus), status(selectStatus)
			start := time.Now()
			report, err := view.V2Report(t.Context(), ReportDomain, filter)
			elapsed := time.Since(start)
			reads, selects = status(readStatus)-reads, status(selectStatus)-selects
			if err != nil || len(report.DomainRoots) != 20 || report.DomainRootSummary == nil || report.DomainRootSummary.UV != 1 || report.DomainRootSummary.PV != int64(days) {
				t.Fatalf("%d days %s: %v, %v", days, metric, report.DomainRootSummary, err)
			}
			t.Logf("%d days %s: %d SELECT, %d rows read, %v", days, metric, selects, reads, elapsed.Round(time.Millisecond))
			if selects > 7 || reads > int64(days*25*12) {
				t.Fatalf("%d-day %s page: %d SELECTs, %d rows read", days, metric, selects, reads)
			}
		}
	}
}
