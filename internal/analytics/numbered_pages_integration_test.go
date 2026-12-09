//go:build integration

package analytics

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"gostat/internal/domain"
	"gostat/internal/hotstats"
	"gostat/internal/repository/mariadb"
)

func TestNumberedPageRankings(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	const base = "https://page.invalid/"
	insert := `INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,?,'page',UNHEX(SHA2(k,256)),k,'same title',IF(n<=2,35,33-n),n,n,n,UTC_TIMESTAMP()
		FROM (SELECT seq n,CONCAT(?,CASE seq WHEN 1 THEN 'A' WHEN 2 THEN 'a' ELSE LPAD(seq,2,'0') END) k FROM seq_1_to_18) pages`
	f.exec(t, insert, id, f.day, base)
	f.exec(t, insert, f.site(t, "UTC"), f.day, "https://other.invalid/")
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.AddDate(0, 0, 1).Format(dateLayout), TableView: true}
	keys := []string{base + "A", base + "a"}
	for i := 3; i <= 18; i++ {
		keys = append(keys, fmt.Sprintf("%s%02d", base, i))
	}
	for _, tc := range []struct {
		name  string
		store *Store
	}{{"historical", f.Store}, {"hll", NewWithBaseURL(f.db, "").EnableHLLOnly()}} {
		t.Run(tc.name, func(t *testing.T) {
			for _, q := range []struct {
				metric, order string
				page, size    int
				want          []string
			}{
				{"pv", "desc", 1, 3, keys[:3]}, {"pv", "desc", 2, 3, keys[3:6]},
				{"pv", "desc", 6, 3, keys[15:]}, {"pv", "desc", 7, 3, nil},
				{"pv", "desc", MaxReportPage, 3, nil}, {"uv", "desc", 2, 2, []string{keys[15], keys[14]}},
				{"ip", "asc", 2, 2, keys[2:4]}, {"visits", "asc", 4, 5, keys[15:]},
			} {
				g := filter
				g.Metric, g.Order, g.Page, g.PageSize = q.metric, q.order, q.page, q.size
				r, err := tc.store.V2Report(t.Context(), ReportPage, g)
				if err != nil {
					t.Fatalf("%s %s page %d: %v", q.metric, q.order, q.page, err)
				}
				var got []string
				for _, row := range r.Rows {
					got = append(got, row.Key)
				}
				if !slices.Equal(got, q.want) || (r.TotalRows != nil && *r.TotalRows != int64(len(keys))) {
					t.Errorf("%s %s page %d: keys=%v total=%v, want %v", q.metric, q.order, q.page, got, r.TotalRows, q.want)
				}
			}
		})
	}
}

func TestNumberedFilteredKeyword(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	const term = "two words"
	for i, key := range []string{term, domain.DimensionKey(term)} {
		f.exec(t, `INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,'search_keyword',UNHEX(SHA2(?,256)),?,?,4,2,1,3,UTC_TIMESTAMP())`,
			id, f.day.AddDate(0, 0, i-1), key, key, term)
	}
	store := NewWithBaseURL(f.db, "").EnableHLLOnly()
	g := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), TableView: true, Keyword: term, PageSize: 1}
	for _, days := range []int{1, 2} {
		g.Start = f.day.AddDate(0, 0, 1-days).Format(dateLayout)
		for page := 1; page <= 2; page++ {
			g.Page = page
			r, err := store.V2Report(t.Context(), ReportKeyword, g)
			if err != nil || r.Unavailable["rows"] != "" || r.Summary.PV != int64(4*days) || (page == 2 && len(r.Rows) != 0) ||
				(page == 1 && (len(r.Rows) != 1 || r.Rows[0].Label != term || r.Rows[0].PV != r.Summary.PV || r.Rows[0].Visits != r.Summary.Visits)) {
				t.Fatalf("%d days page %d: rows=%+v summary PV=%d unavailable=%v err=%v", days, page, r.Rows, r.Summary.PV, r.Unavailable, err)
			}
		}
	}
}

func TestNumberedReportPageLimit(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.exec(t, `INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
		SELECT ?,?,'browser',UNHEX(SHA2(seq,256)),seq,seq,seq,seq,seq,seq,UTC_TIMESTAMP() FROM seq_1_to_501`, id, f.day)
	g := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), TableView: true, Page: MaxReportPage, PageSize: 1}
	r, err := f.V2Report(t.Context(), ReportBrowser, g)
	if err != nil || len(r.Rows) != 1 || r.Rows[0].Key != "2" {
		t.Fatalf("page %d: rows=%v err=%v", g.Page, r.Rows, err)
	}
	g.Page++
	for _, kind := range []string{ReportSource, ReportEngine, ReportKeyword, ReportExternal, ReportInternal, ReportSourceRise,
		ReportPage, ReportDomain, ReportLanding, ReportJourney, ReportPath, ReportRegion, ReportEnvironment,
		ReportBrowser, ReportDevice, ReportOS, ReportISP, ReportLanguage, ReportResolution, ReportIP, ReportRealtime} {
		if _, err := f.V2Report(t.Context(), kind, g); !errors.Is(err, ErrPageOutOfRange) {
			t.Errorf("%s page %d: %v", kind, g.Page, err)
		}
	}
	g.Page, g.RootPage = 1, MaxReportPage+1
	if _, err := f.V2Report(t.Context(), ReportDomain, g); !errors.Is(err, ErrPageOutOfRange) {
		t.Errorf("root page %d: %v", g.RootPage, err)
	}
}

func TestNumberedFilteredLanding(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	const base = "https://landing.invalid/"
	for _, hit := range []struct{ device, path string }{{"desktop", "b"}, {"mobile", "c"}, {"desktop", "a"}} {
		err := f.repo.ApplyPageView(t.Context(), mariadb.IngestEvent{SiteID: id, Timezone: "UTC", Time: f.day,
			EventID: hit.path, PageViewID: hit.path, VisitorKey: hit.path, SessionKey: hit.path, IPHash: hit.path, IPVersion: 4,
			Device: hit.device, Path: base + hit.path, URL: base + hit.path, Host: "landing.invalid", SourceType: "direct"})
		if err != nil {
			t.Fatal(err)
		}
	}
	s := NewWithBaseURL(f.db, "").EnableHLLOnly()
	g := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), TableView: true, Device: "desktop", PageSize: 1}
	for i, want := range []string{base + "a", base + "b", ""} {
		g.Page = i + 1
		r, err := s.V2Report(t.Context(), ReportLanding, g)
		if err != nil || r.Unavailable["rows"] != "" || (want == "" && len(r.Rows) != 0) || (want != "" && (len(r.Rows) != 1 || r.Rows[0].Key != want)) {
			t.Fatalf("page %d: rows=%v unavailable=%v err=%v", g.Page, r.Rows, r.Unavailable, err)
		}
	}
	g.Start, g.Page = f.day.AddDate(0, 0, -1).Format(dateLayout), 1
	r, err := s.V2Report(t.Context(), ReportLanding, g)
	if err != nil || r.Unavailable["rows"] != errJointDimension.Error() || len(r.Rows) != 0 || r.TotalRows != nil {
		t.Errorf("unavailable intersection: rows=%v unavailable=%v err=%v", r.Rows, r.Unavailable, err)
	}
}

func TestNumberedSourceRiseOrder(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for _, site := range []struct {
		key               string
		previous, current int
	}{{"down", 6, 2}, {"up", 2, 8}, {"tie-b", 4, 4}, {"tie-a", 4, 4}, {"small", 0, 4}} {
		host := "https://" + site.key + ".invalid"
		for day, count := range []int{site.previous, site.current} {
			f.exec(t, `INSERT INTO dimension_daily(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
				VALUES(?,?,'source_domain',UNHEX(SHA2(?,256)),?,?,?,?,?,?,UTC_TIMESTAMP())`,
				id, f.day.AddDate(0, 0, day-1), host, host, host, count, count, count, count)
		}
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), PageSize: 2, TableView: true}
	for _, q := range []struct {
		order string
		page  int
		want  []string
	}{{"asc", 1, []string{"down", "tie-a"}}, {"asc", 2, []string{"tie-b", "up"}}, {"asc", 3, nil},
		{"desc", 1, []string{"up", "tie-a"}}, {"desc", 2, []string{"tie-b", "down"}}} {
		g := filter
		g.Order, g.Page = q.order, q.page
		r, err := f.V2Report(t.Context(), ReportSourceRise, g)
		if err != nil || r.TotalRows == nil || *r.TotalRows != 4 || len(r.Rows) != len(q.want) {
			t.Fatalf("%s page %d: rows=%d total=%v err=%v", q.order, q.page, len(r.Rows), r.TotalRows, err)
		}
		for i, key := range q.want {
			if r.Rows[i].Key != "https://"+key+".invalid" || r.Rows[i].Rank != (q.page-1)*g.PageSize+i+1 {
				t.Errorf("%s page %d: rank %d key %s, want %s", q.order, q.page, r.Rows[i].Rank, r.Rows[i].Key, key)
			}
		}
	}
}

func TestNumberedIPFilteredTotal(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for i, ip := range []string{"192.0.2.2", "198.51.100.1", "192.0.2.1", "192.0.2.1"} {
		key := fmt.Sprint(i)
		f.hit(t, id, f.day, key, key, key, key, false)
		f.exec(t, "UPDATE page_views SET ip_address=? WHERE site_id=? AND event_id=?", ip, id, key)
	}
	filter := Filter{SiteID: id, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), IP: "192.0.2.", PageSize: 1, TableView: true}
	for i, want := range []string{"192.0.2.1", "192.0.2.2", ""} {
		g := filter
		g.Page = i + 1
		r, err := f.V2Report(t.Context(), ReportIP, g)
		if err != nil || r.TotalRows == nil || *r.TotalRows != 2 || (want == "" && len(r.Rows) != 0) || (want != "" && (len(r.Rows) != 1 || r.Rows[0].Key != want)) {
			t.Fatalf("page %d: rows=%v total=%v err=%v", g.Page, r.Rows, r.TotalRows, err)
		}
	}
	filter.Device, filter.Start = "desktop", f.day.AddDate(0, 0, -1).Format(dateLayout)
	r, err := f.V2Report(t.Context(), ReportIP, filter)
	if err != nil || r.TotalRows != nil || len(r.Rows) != 0 || r.Unavailable["rows"] != errJointDimension.Error() || r.Unavailable["total"] != errJointDimension.Error() {
		t.Errorf("unavailable intersection: rows=%d total=%v unavailable=%v err=%v", len(r.Rows), r.TotalRows, r.Unavailable, err)
	}
}

func TestNumberedRealtimePages(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	_, _, hot := reportReadRedis(t)
	now := time.Now().UTC().Truncate(time.Minute)
	for i, key := range []string{"first", "second", "third"} {
		at := now.Add(time.Duration(min(i, 1)-2) * time.Minute)
		f.hit(t, id, at, key, key, key, key, false)
		if err := hot.ApplyPageView(t.Context(), hotstats.Event{SiteID: id, SiteTimezone: "UTC", Time: at, EventID: key,
			PageViewID: key, VisitorKey: key, SessionKey: key, IPHash: key}); err != nil {
			t.Fatal(err)
		}
	}
	for name, s := range map[string]*Store{"sql": f.Store, "redis": NewWithBaseURL(f.db, "").WithHotReader(hot)} {
		t.Run(name, func(t *testing.T) {
			g := Filter{SiteID: id, Timezone: "UTC", Now: now, Window: 5}
			all, err := s.V2Report(t.Context(), ReportRealtime, g)
			if err != nil || len(all.Rows) != 3 {
				t.Fatalf("full window: rows=%d err=%v", len(all.Rows), err)
			}
			g.PageSize = 2
			for _, page := range []int{2, 3} {
				g.Page = page
				r, err := s.V2Report(t.Context(), ReportRealtime, g)
				if err != nil || r.TotalRows == nil || *r.TotalRows != 3 || (page == 3 && len(r.Rows) != 0) ||
					(page == 2 && (len(r.Rows) != 1 || r.Rows[0].Key != all.Rows[2].Key)) {
					t.Fatalf("page %d: rows=%v total=%v err=%v", page, r.Rows, r.TotalRows, err)
				}
			}
		})
	}
}
