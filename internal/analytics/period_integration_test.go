//go:build integration

package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	"gostat/internal/spiderstats"
)

func TestReportIdentityPeriods(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
	exec := func(query string, args ...any) sql.Result {
		t.Helper()
		result, err := db.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	site := func() int64 {
		t.Helper()
		id, err := exec(`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
			VALUES('analytics-test','test.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String()).LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, table := range []string{"daily_metrics", "hourly_metrics", "dimension_daily", "metric_identity_days", "metric_identity_hours", "dimension_identity_days", "visitor_first_seen", "page_views", "sessions", "ip_dimensions", "ip_sketches"} {
				if _, err := db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
					t.Error(err)
				}
			}
			if _, err := db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
				t.Error(err)
			}
		})
		return id
	}
	id, other := site(), site()
	store := NewWithBaseURL(db, "https://test.invalid")
	applied, err := store.identityCutover(ctx)
	if err != nil || !applied.Valid {
		t.Fatalf("cutover %v: %v", applied, err)
	}
	day := dateAt(applied.Time, loc).AddDate(0, 0, 2)
	n := 0
	hit := func(siteID int64, at time.Time, visitor, ip, device, source, session string, robot bool) {
		t.Helper()
		n++
		key := fmt.Sprintf("%064x", n)
		if session == "" {
			session = key
		}
		err := repo.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: siteID, Timezone: at.Location().String(), Time: at.UTC(), EventID: key, PageViewID: key,
			SessionKey: session, VisitorKey: visitor, IPHash: ip, IPAddress: "192.0.2.1", IPVersion: 4, Device: device, URL: "https://test.invalid/p",
			Path: "https://test.invalid/p", Host: "test.invalid", SourceType: source, IsRobot: robot})
		if err != nil {
			t.Fatal(err)
		}
	}
	view := func(at time.Time, visitor, ip, device string, robot bool) {
		hit(id, at, visitor, ip, device, "direct", "", robot)
	}
	firstSeen := func(siteID int64, key string, at time.Time) {
		exec("INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket) VALUES(?,?,?,?)", siteID, key, at.UTC(), at.Format(dateLayout))
	}
	firstSeen(id, "b", day.AddDate(0, 0, -8))
	firstSeen(id, "inactive", day.AddDate(0, 0, -8))
	firstSeen(other, "d", day.AddDate(0, 0, -8))
	view(day.Add(65*time.Second), "a", "x", "mobile", false)
	view(day.Add(85*time.Second), "a", "x", "mobile", false)
	view(day.Add(time.Hour+time.Minute), "a", "x", "mobile", false)
	view(day.Add(time.Hour+2*time.Minute), "b", "y", "desktop", false)
	view(day.Add(time.Hour+15*time.Minute), "c", "z", "desktop", false)
	view(day.Add(3*time.Minute), "bot", "bot", "mobile", true)
	next := day.AddDate(0, 0, 1)
	view(next.Add(time.Minute), "c", "z", "desktop", false)
	view(next.Add(2*time.Minute), "d", "w", "mobile", false)
	filter := Filter{SiteID: id, Timezone: loc.String(), Start: day.Format(dateLayout), End: next.Format(dateLayout), Now: next.Add(time.Hour + 15*time.Minute), Granularity: "week"}
	run := func(t *testing.T, kind string, f Filter) Report {
		t.Helper()
		report, err := store.V2Report(ctx, kind, f)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		return report
	}
	check := func(t *testing.T, s Summary, pv, uv, ip, visits int64) {
		t.Helper()
		if s.PV != pv || s.UV != uv || s.IP != ip || s.Visits != visits {
			t.Errorf("got %+v, want PV/UV/IP/visits %d/%d/%d/%d", s, pv, uv, ip, visits)
		}
	}
	t.Run("table view preserves report payload and visible charts", func(t *testing.T) {
		for _, kind := range []string{
			ReportOverview, ReportTrend, ReportRealtime, ReportVisits, ReportSource, ReportEngine, ReportKeyword,
			ReportRecentSearch, ReportExternal, ReportInternal, ReportSourceRise, ReportDomain, ReportPage, ReportLanding,
			ReportJourney, ReportPath, ReportRegion, ReportEnvironment, ReportBrowser, ReportDevice, ReportOS, ReportISP,
			ReportLanguage, ReportResolution, ReportVisitor, ReportActivity, ReportLoyalty, ReportIP, ReportSpider,
		} {
			f := filter
			f.Now, f.Granularity, f.Compare, f.PageSize = next.Add(3*time.Minute), "day", "previous", 1
			full := run(t, kind, f)
			f.TableView = true
			table := run(t, kind, f)
			switch kind {
			case ReportOverview, ReportTrend, ReportRealtime:
				if len(full.Series) == 0 {
					t.Fatalf("%s fixture is missing its chart", kind)
				}
			default:
				if table.Series == nil || len(table.Series) != 0 || (full.Granularity != "" && len(full.Series) == 0) {
					t.Fatalf("%s series: full=%d table=%v", kind, len(full.Series), table.Series)
				}
				full.Series = []SeriesPoint{}
			}
			if !reflect.DeepEqual(table, full) {
				t.Errorf("%s table view changed report data", kind)
			}
		}
	})
	t.Run("path predecessor across dates and simultaneous page views", func(t *testing.T) {
		f := filter
		f.SiteID, f.End, f.PageSize = site(), f.Start, 2
		exec(`INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,ip_hash,ip_version,is_robot)
			SELECT ?,seq,seq,IF(seq=6,34,33),'reader',
				TIMESTAMPADD(MINUTE,CASE seq WHEN 1 THEN -2 WHEN 2 THEN -1 WHEN 6 THEN 1 WHEN 7 THEN 1440 ELSE 0 END,?),
				CONCAT('/p',seq),'test.invalid','direct','fingerprint',4,seq IN (2,4)
			FROM seq_1_to_7 ORDER BY seq`, f.SiteID, day.UTC())
		first := run(t, ReportPath, f)
		f.Page = 2
		second := run(t, ReportJourney, f)
		keys := make([]string, 0, 3)
		for _, row := range append(first.Rows, second.Rows...) {
			if row.Visits != 1 {
				t.Fatalf("unexpected transition count %d", row.Visits)
			}
			keys = append(keys, row.Key)
		}
		want := []string{transitionKey("https://test.invalid/p1", "https://test.invalid/p3"),
			transitionKey("https://test.invalid/p3", "https://test.invalid/p5"), transitionKey("", "https://test.invalid/p6")}
		if !reflect.DeepEqual(keys, want) || len(first.Rows) != 2 || len(second.Rows) != 1 {
			t.Fatalf("path pages: %q", keys)
		}
	})
	t.Run("spider totals include all types and deduplicate shared paths and IPs", func(t *testing.T) {
		f := filter
		f.SiteID, f.End = site(), f.Start
		empty := run(t, ReportSpider, f)
		if empty.Spider == nil || *empty.Spider != (SpiderSummary{}) || len(empty.Rows) != 0 {
			t.Fatalf("unexpected empty spider report: %+v", empty.Spider)
		}
		exec(`INSERT INTO spider_events(site_id,event_id,event_time,browser,path_hash,ip_hash)
			SELECT ?,UNHEX(SHA2(seq,256)),?,
				CASE seq WHEN 1 THEN '' WHEN 102 THEN 'bot-002' ELSE CONCAT('bot-',LPAD(seq,3,'0')) END,
				UNHEX(SHA2(IF(seq=1,'/first','/shared'),256)),UNHEX(SHA2('192.0.2.2',256))
			FROM seq_1_to_102`, f.SiteID, day.UTC())
		r := run(t, ReportSpider, f)
		want := SpiderSummary{CrawlerTypes: 101, CrawlCount: 102, CrawlPages: 2, CrawlerIPs: 1}
		if r.Spider == nil || *r.Spider != want || r.SpiderRuleVersion != domain.RobotRuleVersion || len(r.Rows) != 100 || r.Rows[0].Label != "bot-002" ||
			r.Rows[0].CrawlCount != 2 || r.Rows[0].Share != share(2, 101) || r.Rows[1].Label != "其他蜘蛛/爬虫" {
			t.Fatalf("unexpected spider totals %+v, rule=%q, rows %d", r.Spider, r.SpiderRuleVersion, len(r.Rows))
		}
	})
	t.Run("IP pagination and legacy geography", func(t *testing.T) {
		f := filter
		f.SiteID, f.End, f.PageSize = site(), f.Start, 1
		exec(`INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,ip_hash,ip_address,ip_version,country,region,isp,is_robot)
			SELECT ?,seq,seq,0,CASE seq WHEN 2 THEN 'other' WHEN 4 THEN 'READER' ELSE 'reader' END,?,'/','test.invalid','direct','hash',
				IF(seq<=2,'192.0.2.1','192.0.2.2'),4,IF(seq=2,'B','A'),'page-region','page-isp',seq=5 FROM seq_1_to_5`, f.SiteID, day.UTC())
		exec(`INSERT INTO ip_dimensions(site_id,ip_address,country,region,isp,updated_at)
			VALUES(?,'192.0.2.2','dimension-country','','dimension-isp',?)`, f.SiteID, day.UTC())
		first := run(t, ReportIP, f)
		f.Page = 2
		second := run(t, ReportIP, f)
		f.Page = 3
		empty := run(t, ReportIP, f)
		for _, page := range []Report{first, second, empty} {
			if page.TotalRows == nil || *page.TotalRows != 2 {
				t.Fatal("IP page lost total")
			}
		}
		if len(first.Rows) != 1 || len(second.Rows) != 1 || len(empty.Rows) != 0 {
			t.Fatal("incorrect IP pagination")
		}
		a, b := first.Rows[0], second.Rows[0]
		if a.Key != "192.0.2.1" || a.UV != 2 || a.PV != 2 || a.Country != "B" || a.Province != "page-region" ||
			b.Key != "192.0.2.2" || b.UV != 1 || b.PV != 2 || b.Country != "dimension-country" || b.Province != "" || b.ISP != "dimension-isp" {
			t.Fatalf("incorrect IP geography or grouped metrics: %+v %+v", a, b)
		}
	})
	t.Run("period and series", func(t *testing.T) {
		for _, grain := range []string{"week", "month"} {
			f := filter
			f.Granularity = grain
			r := run(t, ReportVisitor, f)
			check(t, r.Summary, 7, 4, 4, 7)
			if r.Coverage.State != "complete" || r.Coverage.Accuracy != "exact" || !r.Coverage.Start.Equal(day) || !r.Coverage.End.Equal(next.AddDate(0, 0, 1)) ||
				r.Rows[0].UV != 3 || r.Rows[1].UV != 1 || len(r.Series) != 1 || r.Series[0].UV != 4 || r.Series[0].IP != 4 || r.Series[0].NewVisitors != 3 || r.Series[0].OldVisitors != 1 {
				t.Fatalf("%s report %+v", grain, r)
			}
		}
		f := filter
		f.Granularity, f.Compare = "day", "previous"
		r := run(t, ReportTrend, f)
		if len(r.Series) != 2 || r.Series[0].UV != 3 || r.Series[1].UV != 2 || r.Summary.ComparePV != 0 || r.Summary.CompareCoverage == nil {
			t.Fatal(r)
		}
	})
	t.Run("dimension rank and filter", func(t *testing.T) {
		f := filter
		f.Sort = "uv"
		r := run(t, ReportDevice, f)
		if len(r.Rows) != 2 || r.Rows[0].Key != "desktop" || r.Rows[0].UV != 2 || r.Rows[0].IP != 2 || r.Rows[1].Key != "mobile" || r.Rows[1].UV != 2 {
			t.Fatal(r.Rows)
		}
		f.Device = "mobile"
		r = run(t, ReportTrend, f)
		check(t, r.Summary, 4, 2, 2, 4)
		if len(r.Series) != 1 || r.Series[0].UV != 2 || r.Series[0].PV != 4 {
			t.Fatal(r.Series)
		}
	})
	t.Run("multi-day ranks retain missing members and order before pagination", func(t *testing.T) {
		id := site()
		r := resolvedFilter{Filter: Filter{SiteID: id}, StartAt: day, EndAt: day.AddDate(0, 0, 2), Loc: loc}
		dims := []string{"device", "page"}
		for _, dim := range dims {
			for _, fact := range []struct {
				date          time.Time
				key           string
				pv            int
				visitors, ips []string
			}{
				{day, "a", 3, []string{"shared", "two"}, []string{"shared", "east"}},
				{next, "a", 3, []string{"SHARED", "two"}, []string{"east", "west"}},
				{day, "b", 2, []string{"one", "two"}, []string{"shared"}},
				{next, "b", 2, []string{"three", "four"}, []string{"shared"}},
			} {
				date := fact.date.Format(dateLayout)
				exec(`INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
					VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP())`, id, date, dim, fact.key, fact.key, fact.key, fact.pv, len(fact.visitors), len(fact.ips), fact.pv)
				for _, members := range []struct {
					kind string
					keys []string
				}{{"v", fact.visitors}, {"i", fact.ips}} {
					for _, key := range members.keys {
						exec(`INSERT INTO dimension_identity_days(site_id,bucket_date,dimension,dimension_hash,kind,identity_key)
							VALUES(?,?,?,UNHEX(SHA2(?,256)),?,?)`, id, date, dim, fact.key, members.kind, key)
					}
				}
			}
			// 旧键只有日汇总，UV 和 IP 都应参与排名。
			exec(`INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
				VALUES(?,?,?,UNHEX(SHA2('c',256)),'c','c',5,3,2,5,UTC_TIMESTAMP())`, id, day.Format(dateLayout), dim)
		}
		type ranked struct {
			key, accuracy      string
			pv, uv, ip, visits int64
		}
		first := ranked{"a", "exact", 6, 2, 3, 6}
		second := ranked{"b", "exact", 4, 4, 1, 4}
		legacy := ranked{"c", "estimated", 5, 3, 2, 5}
		assertRow := func(dimensions []string, sort, direction string, page int, device string, want ...ranked) {
			t.Helper()
			f := Filter{SiteID: id, Sort: sort, Order: direction, PageSize: 1, Page: page, Device: device}
			rows, _, err := store.dimensionRows(ctx, ReportEnvironment, f, r, Summary{}, dimensions, "pv")
			if err != nil {
				t.Fatal(err)
			}
			var got []ranked
			for _, row := range rows {
				got = append(got, ranked{row.Label, row.Accuracy, row.PV, row.UV, row.IP, row.Visits})
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%v %s %s page=%d filter=%q: got %+v, want %+v", dimensions, sort, direction, page, device, got, want)
			}
		}
		for _, dim := range dims {
			assertRow([]string{dim}, "pv", "desc", 2, "", legacy)
			assertRow([]string{dim}, "uv", "desc", 1, "", second)
			assertRow([]string{dim}, "uv", "desc", 2, "", legacy)
			assertRow([]string{dim}, "ip", "desc", 1, "", first)
			assertRow([]string{dim}, "ip", "asc", 2, "", legacy)
		}
		assertRow([]string{"device"}, "ip", "desc", 1, "b", second)
		assertRow([]string{"device"}, "ip", "desc", 2, "b")
		assertRow(dims, "uv", "desc", 2, "", second)
		// 只删一类成员中的一天；已知去重数降至日最大值，整行应转为估算。
		exec(`DELETE FROM dimension_identity_days WHERE site_id=? AND bucket_date=? AND dimension_hash=UNHEX(SHA2('a',256)) AND kind='i'`,
			id, next.Format(dateLayout))
		partial := ranked{"a", "estimated", 6, 2, 2, 6}
		for _, dim := range dims {
			assertRow([]string{dim}, "ip", "desc", 1, "", partial)
			assertRow([]string{dim}, "uv", "asc", 1, "", partial)
			// 超过探测上限后切换为大榜查询，仍需在分页前纳入旧键和缺失的成员。
			exec(`INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
				SELECT ?,?,?,UNHEX(SHA2(CONCAT('other-',seq),256)),CONCAT('other-',seq),'other',1,1,1,1,UTC_TIMESTAMP() FROM seq_1_to_520`,
				id, day.Format(dateLayout), dim)
			assertRow([]string{dim}, "uv", "desc", 1, "", second)
			assertRow([]string{dim}, "uv", "desc", 2, "", legacy)
			assertRow([]string{dim}, "ip", "desc", 1, "", partial)
		}
	})
	t.Run("source classification labels are Chinese", func(t *testing.T) {
		r := run(t, ReportSource, filter)
		if len(r.Rows) == 0 {
			t.Fatal("expected source classification rows")
		}
		for _, row := range r.Rows {
			want := map[string]string{
				"direct": "直接访问", "search": "搜索引擎", "external": "外部链接", "internal": "站内跳转", "unknown": "未知",
			}[row.Key]
			if want == "" || row.Label != want {
				t.Fatalf("source row key=%q label=%q, want %q", row.Key, row.Label, want)
			}
		}
	})
	t.Run("overview cutoff and realtime", func(t *testing.T) {
		r := run(t, ReportOverview, filter)
		check(t, r.Overview.YesterdayAtNow, 4, 2, 2, 4)
		if !r.Overview.YesterdayEnd.Equal(day.Add(time.Hour + 15*time.Minute)) {
			t.Fatal(r.Overview.YesterdayEnd)
		}
		f := filter
		f.Now = next.Add(2 * time.Minute)
		check(t, run(t, ReportOverview, f).Overview.YesterdayAtNow, 2, 1, 1, 2)
		f.Now, f.Window = day.Add(2*time.Minute), 1
		live := run(t, ReportRealtime, f)
		check(t, live.Summary, 2, 1, 1, 2)
		if len(live.Series) != 1 || live.Series[0].PV != 2 || live.Series[0].Visits != 2 {
			t.Fatal(live.Series)
		}
	})
	t.Run("realtime fractional bounds agree for hits, sessions and IP", func(t *testing.T) {
		f := filter
		f.SiteID, f.Window = site(), 5
		end := day.Add(12*time.Hour + 123*time.Millisecond)
		start := end.Add(-5 * time.Minute)
		for i, at := range []time.Time{start, end, end.Add(time.Millisecond)} {
			key := fmt.Sprintf("edge-%d", i)
			hit(f.SiteID, at, key, key, "mobile", "direct", key, false)
		}
		for _, delta := range []time.Duration{0, time.Nanosecond, time.Microsecond} {
			f.Now = end.Add(delta)
			want := start
			if delta > 0 {
				want = end
			}
			for _, ip := range []string{"", "192.0.2.1"} {
				f.IP = ip
				r := run(t, ReportRealtime, f)
				check(t, r.Summary, 1, 1, 1, 1)
				if r.TotalRows == nil || *r.TotalRows != 1 || len(r.Rows) != 1 ||
					r.Rows[0].StartedAt != want.Format(time.RFC3339) || r.Rows[0].IPDisplay != "192.0.2.1" {
					t.Fatalf("delta=%s filtered=%t: wrong boundary session or address", delta, f.IP != "")
				}
				if !r.UpdatedAt.Equal(f.Now) || !r.Coverage.Start.Equal(start.Add(delta)) || !r.Coverage.End.Equal(f.Now) {
					t.Fatal("SQL rounding changed the reported window")
				}
				var seriesPV int64
				for _, p := range r.Series {
					seriesPV += p.PV
					if p.PV != 0 && !p.Start.Equal(want.Truncate(time.Minute)) {
						t.Fatalf("delta=%s: PV assigned to the wrong boundary minute", delta)
					}
				}
				if seriesPV != 1 {
					t.Fatalf("delta=%s: missing or duplicate PV in series", delta)
				}
			}
		}
	})
	t.Run("overview and site list respect sub-microsecond live cutoff", func(t *testing.T) {
		f := filter
		f.SiteID, f.Dashboard, f.End = site(), true, f.Start
		cut := day.Add(12*time.Hour + 123*time.Millisecond)
		for d, at := range []time.Time{cut.AddDate(0, 0, -1), cut} {
			for i, delta := range []time.Duration{-time.Millisecond, 0, time.Millisecond} {
				key := fmt.Sprintf("card-%d-%d", d, i)
				hit(f.SiteID, at.Add(delta), key, key, "mobile", "direct", key, false)
			}
		}
		for i, delta := range []time.Duration{0, time.Nanosecond, time.Millisecond + time.Nanosecond} {
			f.Now = cut.Add(delta)
			want := int64(i + 1)
			counts, err := store.siteMetricsToday(ctx, []int64{f.SiteID}, day, f.Now, applied)
			if err != nil || counts[f.SiteID] != (SiteCounts{PV: want, UV: want, IP: want, Visits: want}) {
				t.Fatalf("delta=%s: site counts %+v, error %v", delta, counts[f.SiteID], err)
			}
			for _, device := range []string{"", "mobile"} {
				f.Device = device
				r := run(t, ReportOverview, f)
				for _, card := range []Summary{r.Overview.Today, r.Overview.YesterdayAtNow} {
					check(t, card, want, want, want, want)
					if card.NewVisitors != want || card.OldVisitors != 0 || (device == "" && !card.BounceRateAvailable) {
						t.Fatalf("delta=%s device=%q: cutoff disagrees for cohorts or sessions", delta, device)
					}
				}
				if !r.UpdatedAt.Equal(f.Now) || !r.Overview.YesterdayEnd.Equal(f.Now.AddDate(0, 0, -1)) {
					t.Fatal("overview exposed the SQL cutoff instead of the requested instant")
				}
			}
		}
	})
	t.Run("dashboard matches full overview and keeps ranked ties stable", func(t *testing.T) {
		f := filter
		f.SiteID = site()
		for _, at := range []time.Time{day, next} {
			for i := 0; i < 12; i++ {
				path := fmt.Sprintf("https://test.invalid/p%02d", i)
				key := fmt.Sprintf("%s-%02d", at.Format(dateLayout), i)
				e := mariadb.IngestEvent{SiteID: f.SiteID, Timezone: loc.String(), Time: at.Add(time.Duration(i) * time.Minute).UTC(),
					EventID: key, PageViewID: key, SessionKey: key, VisitorKey: "reader", IPHash: "shared", IPAddress: "192.0.2.1", IPVersion: 4,
					URL: path, Path: path, Host: "test.invalid", Title: fmt.Sprintf("页面 %02d", i), SourceType: "search",
					SourceDomain: "www.baidu.com", SearchKeyword: key, Region: "上海", ISP: "电信", Screen: "1024x768", Language: "zh-CN", Device: "mobile"}
				if err := repo.ApplyPageView(ctx, e); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, scope := range []string{"period", "one filtered day", "filtered period"} {
			g := f
			if scope != "period" {
				g.Device = "mobile"
			}
			if scope == "one filtered day" {
				g.End = g.Start
			}
			full := run(t, ReportOverview, g)
			g.Dashboard = true
			compact := run(t, ReportOverview, g)
			o := full.Overview
			if !reflect.DeepEqual(full.Summary, compact.Summary) || !reflect.DeepEqual(full.Series, compact.Series) ||
				!reflect.DeepEqual(o.Regions, compact.Overview.Regions) || !reflect.DeepEqual(o.YesterdayAtNow, compact.Overview.YesterdayAtNow) ||
				compact.Overview.OverviewRankings != nil || len(compact.Rows) != 0 {
				t.Fatalf("%s: inconsistent overview", scope)
			}
			for name, rows := range map[string][]ReportRow{"top_sources": o.TopSources, "top_keywords": o.TopKeywords, "top_pages": o.TopPages,
				"top_isp": o.TopISP, "top_language": o.TopLanguage, "top_resolution": o.TopResolution} {
				got := compact.Overview.Rankings[name]
				if got == nil || len(got) != len(rows) || full.Unavailable["overview."+name] != compact.Unavailable["overview."+name] {
					t.Fatalf("%s %s: changed ranking coverage or row count", scope, name)
				}
				for i, row := range rows {
					want := OverviewRankRow{Key: row.Key, Label: row.Label, PV: row.PV, Visits: row.Visits, Share: row.Share}
					if got[i] != want {
						t.Fatalf("%s %s row %d: got %+v, want %+v", scope, name, i, got[i], want)
					}
				}
			}
			if scope == "period" && (len(o.TopPages) != 10 || o.TopPages[9].Key != "https://test.invalid/p09" || o.TopPages[9].UV != 1 || o.TopPages[9].IP != 1) {
				t.Fatalf("unexpected tenth row: %+v", o.TopPages)
			}
		}
		// 成员过期后，分页仍保留日汇总的候选行及估算标记。
		exec("DELETE FROM dimension_identity_days WHERE site_id=? AND dimension='page'", f.SiteID)
		f.Page, f.PageSize, f.Sort, f.Order = 2, 1, "pv", "desc"
		rows := run(t, ReportPage, f).Rows
		if len(rows) != 1 || rows[0].Key != "https://test.invalid/p01" || rows[0].Accuracy != "estimated" || rows[0].PV != 2 || rows[0].UV != 1 || rows[0].IP != 1 {
			t.Fatal(rows)
		}
	})
	t.Run("site list counts across a skipped local midnight", func(t *testing.T) {
		zone, err := time.LoadLocation("America/Santiago")
		if err != nil {
			t.Fatal(err)
		}
		id := site()
		end := time.Date(2024, 9, 9, 0, 0, 0, 0, zone)
		start := end.AddDate(0, 0, -1)
		// 圣地亚哥在这天从 23:59:59 跳至 01:00:00；第一条、最后一条记录分别验证左右边界。
		hit(id, start, "a", "x", "mobile", "direct", "", false)
		hit(id, end.Add(-2*time.Hour), "b", "y", "mobile", "direct", "", false)
		hit(id, end, "next", "next", "mobile", "direct", "", false)
		counts, err := store.siteMetricsYesterday(ctx, []int64{id}, start, end, applied)
		if err != nil || counts[id] != (SiteCounts{PV: 2, UV: 2, IP: 2, Visits: 2}) {
			t.Fatalf("昨日指标 %+v，错误 %v", counts[id], err)
		}
		got := counts[id]
		checkSiteCard(t, store, id, start, end, &got)
	})
	t.Run("visit detail context", func(t *testing.T) {
		contextSite := site()
		const (
			visitorKey   = "repeat-visitor"
			userAgentOne = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/126.0.0.0 Safari/537.36"
			userAgentTwo = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) Version/17.5 Mobile/15E148 Safari/604.1"
		)
		firstAt := day.Add(10 * time.Minute)
		firstLastAt := day.Add(20 * time.Minute)
		secondAt := day.Add(30 * time.Minute)
		detailHit := func(at time.Time, event, page, session, userAgent, sourceType, sourceDomain, referrer string) {
			t.Helper()
			if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
				SiteID: contextSite, Timezone: loc.String(), Time: at.UTC(), EventID: event, PageViewID: event,
				SessionKey: session, VisitorKey: visitorKey, IPHash: strings.Repeat("9", 64), IPAddress: "192.0.2.9", IPVersion: 4,
				UserAgent: userAgent, URL: "https://test.invalid" + page, Path: "https://test.invalid" + page, Host: "test.invalid",
				SourceType: sourceType, SourceDomain: sourceDomain, Referrer: referrer,
			}); err != nil {
				t.Fatal(err)
			}
		}
		detailHit(firstAt, "context-1", "/first", "context-session-1", userAgentOne, "external", "ref.example", "https://ref.example/article")
		detailHit(firstLastAt, "context-2", "/first-next", "context-session-1", userAgentOne, "direct", "", "")
		detailHit(secondAt, "context-3", "/second", "context-session-2", userAgentTwo, "search", "www.baidu.com", "https://www.baidu.com/s?wd=gostat")

		f := Filter{SiteID: contextSite, Timezone: loc.String(), Start: day.Format(dateLayout), End: day.Format(dateLayout), Now: secondAt.Add(time.Minute), Window: 30}
		assertContext := func(report Report) {
			t.Helper()
			if len(report.Rows) != 2 {
				t.Fatalf("context rows = %d, want 2: %+v", len(report.Rows), report.Rows)
			}
			rowByPath := make(map[string]ReportRow, len(report.Rows))
			for _, row := range report.Rows {
				rowByPath[row.EntryPath] = row
			}
			first := rowByPath["https://test.invalid/first"]
			second := rowByPath["https://test.invalid/second"]
			if first.UserAgent != userAgentOne || second.UserAgent != userAgentTwo ||
				first.FirstSeenAt != firstAt.In(loc).Format(time.RFC3339) ||
				second.FirstSeenAt != firstAt.In(loc).Format(time.RFC3339) ||
				first.PreviousSeenAt != "" || second.PreviousSeenAt != firstLastAt.In(loc).Format(time.RFC3339) ||
				first.FirstSourceType != "external" || first.FirstSourceDomain != "ref.example" ||
				first.FirstReferrer != "https://ref.example/article" ||
				first.TodayVisitNumber != 1 || second.TodayVisitNumber != 2 {
				t.Fatalf("unexpected visit context: first=%+v second=%+v", first, second)
			}
		}
		assertContext(run(t, ReportRealtime, f))
		assertContext(run(t, ReportVisits, f))
		for _, tc := range []struct{ visitor, path string }{{"new", "/first"}, {"old", "/second"}} {
			f.VisitorType = tc.visitor
			rows := run(t, ReportVisits, f).Rows
			if len(rows) != 1 || rows[0].EntryPath != "https://test.invalid"+tc.path {
				t.Fatalf("historical %s filter returned %d sessions", tc.visitor, len(rows))
			}
		}
		f.VisitorType, f.Window, f.Now = "new", 5, firstLastAt.Add(time.Minute)
		live := run(t, ReportRealtime, f)
		if len(live.Rows) != 1 || live.Summary.PV != 1 || live.Rows[0].EntryPath != "https://test.invalid/first" {
			t.Fatal("live new visitor lost the session that started before the window")
		}
	})
	t.Run("partial day summary", func(t *testing.T) {
		got, err := store.partialSummary(ctx, id, day, day.Add(12*time.Hour+37*time.Minute), nil, true)
		if err != nil {
			t.Fatal(err)
		}
		check(t, got, 5, 3, 3, 5)
	})
	t.Run("source comparisons deduplicate each period and apply joint filters", func(t *testing.T) {
		f := Filter{SiteID: site(), Timezone: loc.String(), Start: day.AddDate(0, 0, 2).Format(dateLayout),
			End: day.AddDate(0, 0, 3).Format(dateLayout), Now: day.AddDate(0, 0, 4), Compare: "previous"}
		for d, visitors := range [][]int{{0, 1}, {1, 2}, {0, 1, 2}, {1, 2, 3, 4}} {
			for _, v := range visitors {
				key := fmt.Sprintf("source-%d-%d", d, v)
				if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
					SiteID: f.SiteID, Timezone: f.Timezone, Time: day.AddDate(0, 0, d).Add(time.Hour).UTC(),
					EventID: key, PageViewID: key, SessionKey: key, VisitorKey: fmt.Sprint(v), IPHash: fmt.Sprint(v),
					Device: "mobile", Country: "中国", Region: "上海", Host: "test.invalid", URL: "https://test.invalid/", Path: "/",
					Referrer: "https://ref.invalid/", SourceType: "external", SourceDomain: "ref.invalid",
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, metric := range []string{"uv", "ip"} {
			f.Metric = metric
			r := run(t, ReportSourceRise, f)
			if len(r.Rows) != 1 || r.Rows[0].UV != 5 || r.Rows[0].IP != 5 || r.Rows[0].CompareUV != 3 ||
				r.Rows[0].CompareIP != 3 || r.Rows[0].CompareVisits != 4 || r.Rows[0].Visits != 7 || r.Rows[0].ChangePct != 66.67 || r.Rows[0].Accuracy != "exact" {
				t.Fatalf("multi-day %s: %+v", metric, r.Rows)
			}
		}
		f.Start, f.Source, f.Region = f.End, "external", "中国 / 上海"
		r := run(t, ReportSourceRise, f)
		if len(r.Rows) != 1 || r.Rows[0].Key != "https://ref.invalid" || r.Rows[0].IP != 4 || r.Rows[0].CompareIP != 3 {
			t.Fatalf("single-day combination rows=%+v unavailable=%v", r.Rows, r.Unavailable)
		}
		f.Order = "invalid"
		if _, err := store.V2Report(ctx, ReportSourceRise, f); !errors.Is(err, ErrInvalidSort) {
			t.Errorf("invalid order: %v", err)
		}
		f.Order, f.Sort = "", "invalid"
		if _, err := store.V2Report(ctx, ReportSourceRise, f); !errors.Is(err, ErrInvalidSort) {
			t.Errorf("invalid sort: %v", err)
		}
		f.Source, f.Sort, f.Start = "", "", day.AddDate(0, 0, 2).Format(dateLayout)
		regional := run(t, ReportRegion, f)
		check(t, regional.Summary, 7, 5, 5, 7)
		// 同一站点可同时包含用原文键导入的演示数据和采集生成的编码键。
		exec(`UPDATE dimension_identity_days i JOIN dimension_daily d ON d.site_id=i.site_id AND d.bucket_date=i.bucket_date
			AND d.dimension='region' AND i.dimension='region' AND i.dimension_hash=UNHEX(SHA2(d.dimension_key,256))
			SET i.dimension_hash=UNHEX(SHA2(d.label,256)) WHERE i.site_id=? AND i.bucket_date=?`, f.SiteID, f.Start)
		exec(`UPDATE dimension_daily SET dimension_key=label,dimension_hash=UNHEX(SHA2(label,256)) WHERE site_id=? AND bucket_date=? AND dimension='region'`, f.SiteID, f.Start)
		exec(`INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,'region',UNHEX(SHA2(?,256)),?,?,1,1,1,1,UTC_TIMESTAMP(3))`, f.SiteID, f.End, f.Region, f.Region, f.Region)
		exec(`INSERT INTO dimension_identity_days(site_id,bucket_date,dimension,dimension_hash,kind,identity_key,first_page_id)
			SELECT site_id,bucket_date,dimension,UNHEX(SHA2(?,256)),kind,identity_key,first_page_id FROM dimension_identity_days
			WHERE site_id=? AND bucket_date=? AND dimension='region' AND identity_key='1'`, f.Region, f.SiteID, f.End)
		regional = run(t, ReportRegion, f)
		check(t, regional.Summary, 8, 5, 5, 8)
		if len(regional.Rows) != 1 || regional.Rows[0].Label != f.Region || regional.Rows[0].UV != 5 || regional.Rows[0].IP != 5 || regional.Rows[0].Accuracy != "exact" {
			t.Fatalf("mixed text keys: %+v", regional.Rows)
		}
	})
	t.Run("session durations distinguish zero from a missing leave", func(t *testing.T) {
		visitSite := site()
		start := day.Add(11 * time.Hour)
		hit(visitSite, start, "pending-visitor", "p", "desktop", "direct", "no-leave", false)
		hit(visitSite, start.Add(time.Minute), "return-visitor", "r", "desktop", "direct", "zero-leave", false)
		var pageView string
		if err := db.QueryRowContext(ctx, "SELECT page_view_id FROM page_views WHERE site_id=? AND visitor_key='return-visitor'", visitSite).Scan(&pageView); err != nil {
			t.Fatal(err)
		}
		if err := repo.ApplySessionPageLeave(ctx, visitSite, 0, "zero-leave", pageView, "left-zero", 0, 0, start.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = db.Exec("DELETE FROM page_leave_events WHERE site_id=?", visitSite) })
		f := Filter{SiteID: visitSite, Timezone: loc.String(), Start: day.Format(dateLayout), End: day.Format(dateLayout), Now: start.Add(2 * time.Minute), Window: 5}
		for _, kind := range []string{ReportRealtime, ReportVisits} {
			r := run(t, kind, f)
			if len(r.Rows) != 2 {
				t.Fatalf("%s: expected two sessions, got %d", kind, len(r.Rows))
			}
			for i, row := range r.Rows {
				data, err := json.Marshal(row)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]any
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				d, present := fields["duration"]
				if i == 0 && (!present || d != 0.0) || i == 1 && present {
					t.Errorf("%s row %d: duration=%v present=%t", kind, i, d, present)
				}
			}
		}
	})
	t.Run("hourly cohorts and fractional UTC boundaries", func(t *testing.T) {
		f := filter
		f.End, f.Granularity = f.Start, "hour"
		r := run(t, ReportTrend, f)
		if len(r.Series) != 2 || r.Series[0].NewVisitors != 1 || r.Series[0].OldVisitors != 0 ||
			r.Series[1].NewVisitors != 1 || r.Series[1].OldVisitors != 2 || r.Series[1].Coverage.Accuracy != "exact" {
			t.Fatal(r.Series)
		}
		ktm, err := time.LoadLocation("Asia/Kathmandu")
		if err != nil {
			t.Fatal(err)
		}
		f.SiteID, f.Timezone = site(), ktm.String()
		exec("UPDATE sites SET timezone=? WHERE id=?", f.Timezone, f.SiteID)
		start := civilDate(day, ktm)
		end := start.AddDate(0, 0, 1)
		for _, at := range []time.Time{start.Add(-time.Minute), start.Add(5 * time.Minute), start.Add(50 * time.Minute), end.Add(-time.Minute), end.Add(time.Minute)} {
			hit(f.SiteID, at, "same", "same", "mobile", "direct", "", false)
		}
		r = run(t, ReportTrend, f)
		check(t, r.Summary, 3, 1, 1, 3)
		if len(r.Unavailable) != 0 || len(r.Series) != 3 || !r.Series[0].Start.Equal(start) || !r.Series[2].End.Equal(end) {
			t.Fatal(r)
		}
		for _, p := range r.Series {
			if p.PV != 1 || p.IP != 1 || p.OldVisitors != 1 || p.Coverage.Accuracy != "exact" {
				t.Fatal(p)
			}
		}
	})
	t.Run("same hit intersection and component availability", func(t *testing.T) {
		jointSite := site()
		hit(jointSite, day, "v1", "shared", "mobile", "direct", "s1", false)
		hit(jointSite, day.Add(time.Minute), "v2", "shared", "desktop", "search", "s2", false)
		// s2 的第二次访问也符合移动设备/直接访问筛选条件，但没有开启新的访问。
		hit(jointSite, day.Add(2*time.Minute), "v2", "shared", "mobile", "direct", "s2", false)
		f := filter
		f.SiteID, f.Start, f.End = jointSite, day.Format(dateLayout), day.Format(dateLayout)
		f.Device, f.Source = "mobile", "search"
		for _, kind := range []string{ReportTrend, ReportDevice, ReportVisitor} {
			r := run(t, kind, f)
			check(t, r.Summary, 0, 0, 0, 0)
			if r.Unavailable["summary"] != "" || r.Coverage.Accuracy != "exact" || len(r.Series) != 1 || r.Series[0].PV != 0 {
				t.Fatalf("disjoint %s: %+v", kind, r)
			}
			if kind == ReportDevice && len(r.Rows) != 0 {
				t.Fatal(r.Rows)
			}
		}
		f.Source = "direct"
		r := run(t, ReportPage, f)
		check(t, r.Summary, 2, 2, 1, 1)
		if len(r.Rows) != 1 || r.Rows[0].Visits != 1 || r.Rows[0].UV != 2 || r.Rows[0].IP != 1 {
			t.Fatal(r)
		}
		r = run(t, ReportLanding, f)
		if len(r.Rows) != 1 || r.Rows[0].Visits != 1 || r.Rows[0].PV != 1 {
			t.Fatal(r)
		}
		contract := func(r Report, want map[string]string) {
			t.Helper()
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				Unavailable map[string]string `json:"unavailable"`
				Rows        []json.RawMessage `json:"rows"`
			}
			if err = json.Unmarshal(data, &response); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(response.Unavailable, want) || response.Rows == nil ||
				(len(want) == 0 && strings.Contains(string(data), `"unavailable":`)) {
				t.Fatalf("%s: unavailable=%v, rows=%v, want %v", r.Type, response.Unavailable, response.Rows, want)
			}
		}
		contract(r, nil)
		f.Compare = "previous"
		r = run(t, ReportTrend, f)
		contract(r, map[string]string{"summary.compare": "detail_coverage_unavailable", "series.compare": "detail_coverage_unavailable"})
		if r.Summary.CompareCoverage.Accuracy != "unavailable" || r.Coverage.Accuracy != "exact" || r.Rows[0].PV != 2 {
			t.Fatal(r)
		}
		f.Compare = ""
		for _, kind := range []string{ReportJourney, ReportPath, ReportIP} {
			r = run(t, kind, f)
			contract(r, nil)
			if len(r.Rows) == 0 {
				t.Fatalf("%s lost matching rows", kind)
			}
			if kind == ReportIP && (r.Rows[0].PV != 2 || r.Rows[0].UV != 2 || *r.TotalRows != 1) {
				t.Fatal(r)
			}
		}
		contract(run(t, ReportSpider, f), map[string]string{"rows": "joint_dimension_unavailable", "spider": "joint_dimension_unavailable"})
		f.End = next.Format(dateLayout)
		overviewFilter := f
		overviewFilter.Now, overviewFilter.Compare = next.AddDate(0, 0, 3).Add(time.Hour), "previous"
		want := map[string]string{}
		for _, module := range []string{"summary", "series", "rows", "summary.compare", "series.compare", "overview.new_visitors", "overview.old_visitors",
			"overview.top_sources", "overview.top_keywords", "overview.top_pages", "overview.top_landing", "overview.regions", "overview.top_isp", "overview.top_language", "overview.top_resolution"} {
			want[module] = "joint_dimension_unavailable"
		}
		for _, module := range []string{"overview.today", "overview.yesterday", "overview.yesterday_at_now", "overview.forecast"} {
			want[module] = "detail_coverage_unavailable"
		}
		contract(run(t, ReportOverview, overviewFilter), want)
		for _, kind := range []string{ReportTrend, ReportVisitor, ReportPage} {
			g := f
			r = run(t, kind, g)
			if r.Unavailable["summary"] != "joint_dimension_unavailable" || r.Unavailable["rows"] != "joint_dimension_unavailable" ||
				r.Unavailable["series"] != "joint_dimension_unavailable" || r.Coverage.Accuracy != "unavailable" || len(r.Series)+len(r.Rows) != 0 {
				t.Fatalf("unsupported %s: %+v", kind, r)
			}
		}
		f.Source = ""
		r = run(t, ReportOverview, f)
		check(t, r.Summary, 2, 2, 1, 1)
		if r.Unavailable["summary"] != "" || len(r.Series) != 1 || len(r.Overview.TopPages) != 0 ||
			r.Unavailable["overview.top_pages"] != "joint_dimension_unavailable" || r.Unavailable["overview.top_landing"] != "joint_dimension_unavailable" ||
			r.Unavailable["rows"] != "joint_dimension_unavailable" {
			t.Fatal(r)
		}
		r = run(t, ReportDevice, f)
		if len(r.Rows) != 1 || r.Rows[0].Key != "mobile" || r.Rows[0].UV != 2 {
			t.Fatal(r)
		}
		f.Device = ""
		r = run(t, ReportExternal, f)
		if len(r.Unavailable) != 0 || len(r.Rows) != 0 {
			t.Fatal(r)
		}
		f.Device, f.Source, f.End = "mobile", "search", f.Start
		view, rf, release, err := store.resolveReport(ctx, f, false)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err = view.requireDetail(ctx, rf, rf.StartAt, rf.EndAt); err != nil {
			t.Fatal(err)
		}
		exec("DELETE FROM page_views WHERE site_id=? AND visitor_key='v1'", jointSite)
		snap, err := view.jointSummary(ctx, rf, rf.StartAt, rf.EndAt, []dimensionFilter{{"device", "mobile"}, {"source_type", "direct"}})
		if err != nil || snap.PV != 2 {
			t.Fatalf("snapshot changed under cleanup: %+v %v", snap, err)
		}
		r = run(t, ReportDevice, f)
		if r.Unavailable["summary"] != "detail_coverage_unavailable" || len(r.Rows)+len(r.Series) != 0 {
			t.Fatal(r)
		}
	})
	t.Run("missing hourly buckets", func(t *testing.T) {
		f := filter
		f.SiteID, f.End, f.Granularity = site(), f.Start, "hour"
		hit(f.SiteID, day.Add(time.Minute), "early", "one", "mobile", "direct", "", false)
		hit(f.SiteID, day.Add(time.Hour+time.Minute), "late", "two", "mobile", "direct", "", false)
		cutoff := day.Add(time.Hour + 30*time.Minute)
		s, err := store.partialSummary(ctx, f.SiteID, day, cutoff, nil, true)
		if err != nil || s.PV != 2 || s.Coverage.Accuracy != "exact" {
			t.Fatalf("%+v %v", s, err)
		}
		exec("DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", f.SiteID, day.UTC())
		s, err = store.partialSummary(ctx, f.SiteID, day, cutoff, nil, true)
		if err != nil || s.Coverage.State != "partial" || s.Coverage.Accuracy != "estimated" {
			t.Fatalf("%+v %v", s, err)
		}
		r := run(t, ReportTrend, f)
		if r.Summary.PV != 2 || len(r.Series) != 1 || !r.Series[0].Start.Equal(day.Add(time.Hour)) || r.Series[0].PV != 1 ||
			len(r.Rows) != 1 || r.Rows[0].PV != 1 || r.Granularity != "hour" || len(r.Unavailable) != 0 || len(r.Warnings) == 0 {
			t.Fatal(r)
		}
	})
	t.Run("missing identities and aggregates only", func(t *testing.T) {
		exec("DELETE FROM visitor_first_seen WHERE site_id=? AND visitor_key='d'", id)
		r := run(t, ReportVisitor, filter)
		if r.Rows[0].UV != 2 || r.Rows[1].UV != 1 || r.Coverage.State != "partial" || r.Coverage.Accuracy == "exact" {
			t.Fatal(r)
		}
		exec("DELETE FROM metric_identity_days WHERE site_id=? AND kind='i' AND bucket_date=?", id, next.Format(dateLayout))
		r = run(t, ReportTrend, filter)
		if r.Summary.UV != 4 || r.Summary.IP != 3 || r.Coverage.State != "partial" || r.Coverage.Accuracy == "exact" {
			t.Fatal(r.Summary, r.Coverage)
		}
		old := day.AddDate(0, 0, -10)
		for i := 0; i < 2; i++ {
			exec(`INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at)
				VALUES(?,?,12,8,4,10,3,5,UTC_TIMESTAMP(3))`, other, old.AddDate(0, 0, i).Format(dateLayout))
		}
		f := filter
		f.SiteID, f.Start, f.End = other, old.AddDate(0, 0, -1).Format(dateLayout), old.AddDate(0, 0, 1).Format(dateLayout)
		r = run(t, ReportVisitor, f)
		check(t, r.Summary, 24, 8, 4, 20)
		if r.Coverage.Accuracy != "estimated" || !r.Coverage.Start.Equal(old) || r.Rows[0].UV != 3 || r.Rows[1].UV != 5 {
			t.Fatal(r)
		}
	})
	t.Run("query plans", func(t *testing.T) { checkIdentityPlans(t, ctx, db) })
	t.Run("address retention and same page IP selection", func(t *testing.T) {
		privateSite := site()
		cutoff, err := store.ipAddressCutoff(ctx, privateSite)
		if err != nil {
			t.Fatal(err)
		}
		seed := func(at time.Time, session, addr string, bot bool) {
			t.Helper()
			n++
			key := fmt.Sprintf("%064x", n)
			if err := repo.ApplyPageView(ctx, mariadb.IngestEvent{
				SiteID: privateSite, Timezone: loc.String(), Time: at.UTC(), EventID: key, PageViewID: key,
				SessionKey: session, VisitorKey: session, IPHash: key, IPAddress: addr, IPVersion: 4, IsRobot: bot,
				Device: "desktop", SourceType: "direct", URL: "https://test.invalid/p", Path: "/p", Host: "test.invalid",
			}); err != nil {
				t.Fatal(err)
			}
		}
		const one, two = "192.0.2.1", "192.0.2.2"
		before := cutoff.Add(-time.Millisecond)
		seed(before, "expired", one, false)
		seed(cutoff, "boundary", one, false)
		seed(before, "bot1", one, true)
		seed(cutoff, "bot2", two, true)
		seed(cutoff, "bot3", "", true)
		if _, err := spiderstats.Step(ctx, db, privateSite); err != nil {
			t.Fatal(err)
		}
		f := Filter{SiteID: privateSite, Timezone: loc.String(), Now: before, Start: before.In(loc).Format(dateLayout), End: cutoff.In(loc).Format(dateLayout)}
		r := run(t, ReportIP, f)
		if r.TotalRows == nil || *r.TotalRows != 1 || len(r.Rows) != 1 || r.Rows[0].PV != 1 {
			t.Fatal("address used an expired PV or a caller-controlled retention clock")
		}
		f.Page, f.PageSize = 2, 1
		r = run(t, ReportIP, f)
		if r.TotalRows == nil || *r.TotalRows != 1 || len(r.Rows) != 0 {
			t.Fatal("empty page count included expired PVs")
		}
		r = run(t, ReportSpider, f)
		if r.Spider == nil || r.Spider.CrawlCount != 3 || r.Spider.CrawlerIPs != 1 || len(r.Rows) != 1 || r.Rows[0].CrawlerIPs != 1 {
			t.Fatal("spider address count included expired or empty addresses")
		}
		f.Page = 1
		r = run(t, ReportVisits, f)
		if r.NextCursor == "" || len(r.Rows) != 1 {
			t.Fatal("expected a second session page")
		}
		f.Cursor = r.NextCursor
		for _, page := range []Report{r, run(t, ReportVisits, f)} {
			data, err := json.Marshal(page)
			if err != nil || len(page.Rows) != 1 || strings.Contains(string(data), "ip_display") || strings.Contains(string(data), one) {
				t.Fatal("session history exposed an address or lost a cursor row")
			}
		}
		now := dateAt(time.Now(), loc).Add(12 * time.Hour)
		const earlier = "192.0.2.3"
		seed(now.Add(-5*time.Minute-time.Millisecond), "moving", earlier, false)
		seed(now.Add(-5*time.Minute), "moving", one, false)
		seed(now.Add(-time.Minute), "moving", two, false)
		f = Filter{SiteID: privateSite, Timezone: loc.String(), Now: now, Window: 5}
		for _, tc := range []struct {
			filter, displayed string
			pv, sessions      int64
		}{{"", two, 2, 1}, {one, one, 1, 1}, {two, two, 1, 1}, {earlier, "", 0, 0}} {
			f.IP = tc.filter
			r = run(t, ReportRealtime, f)
			if tc.filter == "" && (r.Summary.UV != 1 || r.Summary.IP != 2 || r.Summary.Visits != 1) {
				t.Fatalf("repeated visitor/session across minutes: %+v", r.Summary)
			}
			var seriesPV int64
			for _, p := range r.Series {
				seriesPV += p.PV
			}
			if r.TotalRows == nil || *r.TotalRows != tc.sessions || int64(len(r.Rows)) != tc.sessions ||
				r.Summary.PV != tc.pv || seriesPV != tc.pv || (tc.sessions == 1 && r.Rows[0].IPDisplay != tc.displayed) {
				t.Fatalf("address filter %q: got %d rows, summary PV %d, series PV %d; want %d rows, %d PV", tc.filter, len(r.Rows), r.Summary.PV, seriesPV, tc.sessions, tc.pv)
			}
		}
	})
}

func checkIdentityPlans(t *testing.T, ctx context.Context, db *sql.DB) {
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	tables := []string{"metric_identity_days", "dimension_identity_days", "dimension_daily", "visitor_first_seen"}
	var replacements []string
	for _, table := range tables {
		// MariaDB 不允许用 CREATE TEMPORARY TABLE LIKE 复制分区表。
		// 固定名称的普通夹具表仍位于隔离测试库，并在本轮结束时删除。
		exec("DROP TABLE IF EXISTS plan_" + table)
		exec("CREATE TABLE plan_" + table + " LIKE " + table)
		defer exec("DROP TABLE plan_" + table)
		replacements = append(replacements, table, "plan_"+table)
	}
	exec(`INSERT INTO plan_metric_identity_days SELECT s.seq,DATE_ADD('2026-01-01',INTERVAL d.seq-1 DAY),
		IF(n.seq%2=1,'v','i'),LPAD(HEX(n.seq),64,'0'),n.seq FROM seq_1_to_4 s CROSS JOIN seq_1_to_90 d CROSS JOIN seq_1_to_64 n`)
	for _, dim := range []string{"device", "page"} {
		exec(`INSERT INTO plan_dimension_identity_days SELECT site_id,bucket_date,?,
			UNHEX(SHA2(CONCAT('device-',(first_page_id DIV 2)%16),256)),kind,identity_key,first_page_id FROM plan_metric_identity_days`, dim)
		exec(`INSERT INTO plan_dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			SELECT site_id,bucket_date,?,UNHEX(SHA2(CONCAT('device-',(first_page_id DIV 2)%16),256)),CONCAT('device-',(first_page_id DIV 2)%16),'device',4,2,2,2,bucket_date FROM plan_metric_identity_days
			GROUP BY site_id,bucket_date,(first_page_id DIV 2)%16`, dim)
	}
	exec(`INSERT INTO plan_visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket)
		SELECT site_id,identity_key,MIN(bucket_date),MIN(bucket_date) FROM plan_metric_identity_days WHERE kind='v' GROUP BY site_id,identity_key`)
	rewrite := strings.NewReplacer(replacements...)
	explain := func(name, query string, args []any) {
		t.Helper()
		// JSON 执行计划的条件中可能包含二进制维度哈希。
		rows, err := conn.QueryContext(ctx, "ANALYZE "+rewrite.Replace(query), args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		values := make([]sql.NullString, len(columns))
		dest := make([]any, len(columns))
		plan := make(map[string]*sql.NullString, len(columns))
		for i, column := range columns {
			dest[i], plan[column] = &values[i], &values[i]
		}
		seen := map[string]bool{}
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			table := plan["table"].String
			if table != "i" && table != "d" && table != "f" {
				continue
			}
			seen[table] = true
			t.Logf("%s %s: %s %s len=%s refs=%s est=%s actual=%s %s", name, table,
				plan["type"].String, plan["key"].String, plan["key_len"].String, plan["ref"].String,
				plan["rows"].String, plan["r_rows"].String, plan["Extra"].String)
			if !plan["key"].Valid {
				t.Errorf("%s: unindexed base table %s", name, table)
			}
			if table == "f" && (plan["key"].String != "PRIMARY" || plan["type"].String != "eq_ref") {
				t.Errorf("%s: first-seen lookup requires one visitor primary key", name)
			}
			if (name == "filtered" && table == "d" || (name == "rank page pv" || name == "rank small") && table == "i") && strings.Count(plan["ref"].String, ",") < 3 {
				t.Errorf("%s: expected site, date, dimension and hash lookup", name)
			}
			if strings.HasPrefix(name, "rank device") && table == "i" && (plan["key"].String != "idx_dimension_identity_lookup" || plan["type"].String != "range") {
				t.Errorf("%s: expected a range scan on the dimension lookup index", name)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !seen["d"] || (strings.HasPrefix(name, "rank") && !seen["i"]) || (!strings.HasPrefix(name, "rank") && !seen["f"]) {
			t.Fatalf("%s: missing base table in plan: %v", name, seen)
		}
	}
	start := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 7)
	r := resolvedFilter{Filter: Filter{SiteID: 2}, StartAt: start, EndAt: end}
	for _, tc := range []struct {
		name    string
		filters []dimensionFilter
	}{{"period", nil}, {"filtered", []dimensionFilter{{"device", "device-3"}}}} {
		query, args := periodIdentityQuery(2, start, end, 0, tc.filters, true)
		explain(tc.name, query, args)
	}
	for _, dim := range []string{"device", "page"} {
		for _, sort := range []string{"pv", "uv", "ip"} {
			query, args := rankQuery(r, []string{dim}, nil, sort, sort+" DESC,dimension,dimension_key", 10, 2, true, false)
			explain("rank "+dim+" "+sort, query, args)
		}
	}
	query, args := rankQuery(r, []string{"page"}, nil, "ip", "ip DESC,dimension,dimension_key", 10, 2, true, true)
	explain("rank small", query, args)
}
