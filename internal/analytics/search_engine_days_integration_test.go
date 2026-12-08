//go:build integration

package analytics

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestSearchEngineDaysV2Report(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	repo, err := mariadb.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	store := NewWithBaseURL(db, "https://engine-days.invalid")
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	cut, err := store.identityCutover(t.Context())
	if err != nil || !cut.Valid {
		t.Fatalf("身份迁移时间：%v，错误：%v", cut, err)
	}
	start := dateAt(cut.Time, loc).AddDate(0, 0, 2)
	day := func(n int) time.Time { return start.AddDate(0, 0, n) }
	seed := func(t *testing.T) Filter {
		t.Helper()
		res, err := db.ExecContext(t.Context(), `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
			VALUES('engine-days','engine-days.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String())
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for _, table := range []string{"dimension_identity_days", "dimension_daily", "metric_identity_days",
				"metric_identity_hours", "daily_metrics", "hourly_metrics", "visitor_first_seen", "page_views", "sessions"} {
				if _, err := db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
					t.Errorf("清理站点 %d 的 %s：%v", id, table, err)
				}
			}
			if _, err := db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
				t.Error(err)
			}
		})
		// 本地零点后的访问在 UTC 仍属前一天。百度跨完整日和缺口日重复，Google 只在两个缺口日出现。
		for i, h := range []struct {
			d                            int
			engine, visitor, ip, session string
			robot                        bool
		}{
			{0, "百度", "a", "x", "first", false}, {0, "百度", "b", "x", "second", false},
			{1, "百度", "a", "x", "next", false},
			{2, "百度", "a", "x", "repeat", false}, {2, "百度", "a", "x", "repeat", false},
			{2, "Google", "a", "z", "google-early", false}, {2, "Google", "bot", "bot", "crawler", true},
			{3, "百度", "a", "x", "middle", false},
			{29, "百度", "c", "y", "last", false}, {29, "Google", "d", "y", "google-late", false},
		} {
			key := fmt.Sprintf("hit-%d", i)
			err := repo.ApplyPageView(t.Context(), mariadb.IngestEvent{
				SiteID: id, Timezone: loc.String(), Time: day(h.d).Add(time.Duration(i+1) * time.Minute).UTC(),
				EventID: key, PageViewID: key, VisitorKey: h.visitor, IPHash: h.ip, IPVersion: 4, SessionKey: h.session,
				Path: "https://engine-days.invalid/p", Host: "engine-days.invalid", SourceType: "search", SearchEngine: h.engine, IsRobot: h.robot,
			})
			if err != nil {
				t.Fatalf("写入站点 %d 的 %s：%v", id, key, err)
			}
		}
		return Filter{SiteID: id, Timezone: loc.String(), Start: day(0).Format(time.DateOnly), End: day(29).Format(time.DateOnly),
			Now: day(30), Metric: "visits", TableView: true, PageSize: 20}
	}
	change := func(t *testing.T, want int64, query string, args ...any) {
		t.Helper()
		res, err := db.ExecContext(t.Context(), query, args...)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := res.RowsAffected(); err != nil || n != want {
			t.Fatalf("%s：影响 %d 行，期望 %d，错误：%v", query, n, want, err)
		}
	}
	withGaps := func(t *testing.T) Filter {
		t.Helper()
		f := seed(t)
		// 只移除两个缺口日的 Google 汇总，百度汇总、搜索来源总量和成员事实均不动。
		change(t, 2, `DELETE FROM dimension_daily WHERE site_id=? AND dimension='search_engine'
			AND label='Google' AND bucket_date IN (?,?)`, f.SiteID, day(2).Format(time.DateOnly), day(29).Format(time.DateOnly))
		return f
	}
	expire := func(t *testing.T, f Filter) {
		t.Helper()
		change(t, 3, "DELETE FROM page_views WHERE site_id=? AND event_time<?", f.SiteID, day(2).UTC())
		change(t, 3, "DELETE FROM sessions WHERE site_id=? AND started_at<?", f.SiteID, day(2).UTC())
	}
	type counts struct {
		engine             string
		pv, uv, ip, visits int64
		accuracy           string
	}
	read := func(t *testing.T, f Filter, aggregatesOnly bool) []counts {
		t.Helper()
		r, err := store.V2Report(t.Context(), ReportEngine, f)
		if err != nil || r.Unavailable["rows"] != "" {
			t.Fatalf("站点 %d 第 %d 页：%v，错误：%v", f.SiteID, f.Page, r.Unavailable, err)
		}
		if aggregatesOnly {
			if !strings.Contains(strings.Join(r.Warnings, " "), "仅展示已完成汇总的数据") {
				t.Fatalf("缺少已汇总数据警告：%v", r.Warnings)
			}
		} else if len(r.Warnings) != 0 {
			t.Fatalf("站点 %d 第 %d 页出现意外警告：%v", f.SiteID, f.Page, r.Warnings)
		}
		var got []counts
		for _, row := range r.Rows {
			if row.Dimension != "search_engine" || row.Key != row.Label {
				t.Fatalf("引擎维度或展示键不一致：%+v", row)
			}
			got = append(got, counts{row.Label, row.PV, row.UV, row.IP, row.Visits, row.Accuracy})
		}
		return got
	}
	check := func(t *testing.T, got, want []counts) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("引擎行：%+v；期望：%+v", got, want)
		}
	}

	// 对照站没有任何引擎日汇总，只能从全量明细取数；先用手算值核对，再用于各分支对账。
	control := seed(t)
	change(t, 7, "DELETE FROM dimension_daily WHERE site_id=? AND dimension='search_engine'", control.SiteID)
	full := read(t, control, false)
	check(t, full, []counts{{"百度", 7, 3, 2, 6, "exact"}, {"Google", 2, 2, 2, 2, "exact"}})

	t.Run("retained members and two gap days", func(t *testing.T) {
		f := withGaps(t)
		expire(t, f)
		check(t, read(t, f, false), full)
		f.PageSize = 1
		for i := range full {
			f.Page = i + 1
			check(t, read(t, f, false), full[i:i+1])
		}
		f.Page = len(full) + 1
		check(t, read(t, f, false), nil)
	})
	t.Run("gap day missing session", func(t *testing.T) {
		f := withGaps(t)
		expire(t, f)
		change(t, 1, "DELETE FROM sessions WHERE site_id=? AND session_key='repeat'", f.SiteID)
		want := slices.Clone(full)
		want[0].visits, want[0].accuracy = 5, "estimated"
		check(t, read(t, f, false), want)
	})
	t.Run("gap day missing IP", func(t *testing.T) {
		f := withGaps(t)
		expire(t, f)
		change(t, 1, "UPDATE page_views SET ip_hash='' WHERE site_id=? AND visitor_key='d'", f.SiteID)
		want := slices.Clone(full)
		want[1].ip, want[1].accuracy = 1, "estimated"
		check(t, read(t, f, false), want)
	})
	t.Run("missing clean day member with full detail", func(t *testing.T) {
		f := withGaps(t)
		// 同日仍有成员 a；少掉的 b 只来过这一次，混算和简单检查非空都会漏掉它。
		change(t, 1, `DELETE FROM dimension_identity_days WHERE site_id=? AND bucket_date=?
			AND dimension='search_engine' AND kind='v' AND identity_key='b'`, f.SiteID, day(0).Format(time.DateOnly))
		check(t, read(t, f, false), full)
	})
	t.Run("incomplete gap returns aggregates and warning", func(t *testing.T) {
		f := withGaps(t)
		expire(t, f)
		// 将后一个缺口的一条明细错放到前一个缺口：整段 PV 不变，但两个自然日都对不上。
		change(t, 1, "UPDATE page_views SET event_time=? WHERE site_id=? AND visitor_key='d'", day(2).Add(time.Hour).UTC(), f.SiteID)
		check(t, read(t, f, true), full[:1])
		change(t, 1, "DELETE FROM page_views WHERE site_id=? AND visitor_key='d'", f.SiteID)
		check(t, read(t, f, true), full[:1])
		f.PageSize, f.Page = 1, 3
		check(t, read(t, f, true), nil)
	})
}
