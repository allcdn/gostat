//go:build integration

package analytics

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	hll "github.com/axiomhq/hyperloglog"
	"github.com/go-sql-driver/mysql"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

// 显式指定已有样本库；每个连接均强制只读，不迁移、不生成数据。选择有流量的一天与概况卡逐站对账。
func TestSiteListMetricsReadOnlyParity(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_SITE_METRICS_READONLY_DSN")
	if dsn == "" {
		t.Skip("未指定只读对账样本库")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("只读对账连接配置无效")
	}
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["tx_read_only"] = "1"
	ctx := t.Context()
	repo, err := mariadb.Open(ctx, cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	db := repo.DB()
	var user int64
	var zone string
	var bucket, updated time.Time
	err = db.QueryRowContext(ctx, `SELECT m.user_id,s.timezone,d.bucket_date,d.updated_at FROM daily_metrics d
		JOIN sites s ON s.id=d.site_id JOIN site_members m ON m.site_id=s.id
		WHERE d.pv>0 AND s.clearing_at IS NULL ORDER BY d.bucket_date DESC,s.id,m.user_id LIMIT 1`).Scan(&user, &zone, &bucket, &updated)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	zones := map[int64]*time.Location{}
	var ids []int64
	rows, err := db.QueryContext(ctx, `SELECT s.id,s.timezone FROM sites s JOIN site_members m ON m.site_id=s.id
		WHERE m.user_id=? AND s.clearing_at IS NULL ORDER BY s.id LIMIT ?`, user, MaxSiteMetricsBatch)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id, &zone); err != nil {
			t.Fatal(err)
		}
		zones[id], err = time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	s := NewWithBaseURL(db, "")
	start := civilDate(bucket, loc)
	next := start.AddDate(0, 0, 1)
	noonCut := start.Add(12*time.Hour + 15*time.Minute)
	cuts := []time.Time{noonCut, noonCut.Add(123456789 * time.Nanosecond), next.Add(-time.Millisecond), next.Add(-time.Nanosecond), next}
	if !updated.Before(start) && updated.Before(next) {
		cuts = append(cuts, updated.Truncate(time.Second), updated.Add(-31*time.Millisecond), updated, updated.Add(time.Nanosecond), updated.Add(time.Millisecond))
	}
	for _, now := range cuts {
		began := time.Now()
		snapshot, err := s.SiteListMetrics(ctx, user, ids, now, nil)
		batchTime := time.Since(began)
		result := snapshot.Sites
		if err != nil || len(result) != len(ids) {
			t.Fatalf("对账返回 %d/%d 个网站，错误 %v", len(result), len(ids), err)
		}
		var today, yesterday SiteCounts
		began = time.Now()
		for _, entry := range result {
			local := now.In(zones[entry.SiteID])
			day := dateAt(local, local.Location())
			checkSiteCard(t, s, entry.SiteID, day, local, entry.Today)
			checkSiteCard(t, s, entry.SiteID, day.AddDate(0, 0, -1), day, entry.Yesterday)
			for _, pair := range [][2]*SiteCounts{{&today, entry.Today}, {&yesterday, entry.Yesterday}} {
				pair[0].PV += pair[1].PV
				pair[0].UV += pair[1].UV
				pair[0].IP += pair[1].IP
				pair[0].Visits += pair[1].Visits
			}
		}
		t.Logf("%s，%d 站批量 %v，逐卡对账 %v，今日 %+v，昨日 %+v", now.In(loc).Format(time.RFC3339Nano), len(ids), batchTime, time.Since(began), today, yesterday)
	}
}

func checkSiteCard(t *testing.T, s *Store, id int64, start, end time.Time, got *SiteCounts) {
	t.Helper()
	card, err := s.cardSummary(t.Context(), id, start, end)
	if err != nil {
		t.Fatal(err)
	}
	want := SiteCounts{PV: card.PV, UV: card.UV, IP: card.IP, Visits: card.Visits}
	if got == nil || *got != want {
		t.Fatalf("站点 %d，[%s, %s) 列表 %+v，概况卡 %+v", id, start, end, got, want)
	}
}

type siteMetricsFixture struct {
	*Store
	repo *mariadb.Store
	day  time.Time
}

func newSiteMetricsFixture(t *testing.T) siteMetricsFixture {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	repo, err := mariadb.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	if err := mariadb.Migrate(t.Context(), repo.DB()); err != nil {
		t.Fatal(err)
	}
	s := NewWithBaseURL(repo.DB(), "")
	cut, err := s.identityCutover(t.Context())
	if err != nil || !cut.Valid {
		t.Fatalf("identity migration: %v, %v", cut, err)
	}
	return siteMetricsFixture{s, repo, dateAt(cut.Time, time.UTC).AddDate(0, 0, 3)}
}

func (f siteMetricsFixture) exec(t *testing.T, query string, args ...any) sql.Result {
	t.Helper()
	result, err := f.db.ExecContext(t.Context(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func (f siteMetricsFixture) site(t *testing.T, zone string) int64 {
	t.Helper()
	id, err := f.exec(t, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('list-test','list.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, zone).LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"site_members", "page_views", "sessions", "metric_identity_days", "metric_identity_hours",
			"dimension_daily", "dimension_identity_days", "hourly_metrics", "daily_metrics", "visitor_first_seen", "ip_sketches", "retention_runs"} {
			if _, err := f.db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
				t.Error(err)
			}
		}
		if _, err := f.db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
			t.Error(err)
		}
	})
	f.exec(t, "INSERT INTO site_members(site_id,user_id,created_at) VALUES(?,1,UTC_TIMESTAMP(3))", id)
	return id
}

func (f siteMetricsFixture) hit(t *testing.T, id int64, at time.Time, key, visitor, ip, session string, bot bool) {
	t.Helper()
	err := f.repo.ApplyPageView(t.Context(), mariadb.IngestEvent{SiteID: id, Timezone: at.Location().String(), Time: at.UTC(),
		EventID: key, PageViewID: key, VisitorKey: visitor, SessionKey: session, IPHash: ip, IPVersion: 4, IsRobot: bot,
		Path: "https://list.invalid/", Host: "list.invalid", SourceType: "direct"})
	if err != nil {
		t.Fatal(err)
	}
}

func checkSiteList(t *testing.T, s *Store, ids []int64, now time.Time) []SiteMetrics {
	t.Helper()
	got, err := s.SiteListMetrics(t.Context(), 1, ids, now, nil)
	if err != nil || len(got.Sites) != len(ids) || !got.UpdatedAt.Equal(now) {
		t.Fatalf("批量返回 %d/%d 站，截止 %v，错误 %v", len(got.Sites), len(ids), got.UpdatedAt, err)
	}
	day := dateAt(now, now.Location())
	for i, row := range got.Sites {
		if row.SiteID != ids[i] {
			t.Fatalf("返回站点 %d，期望 %d", row.SiteID, ids[i])
		}
		checkSiteCard(t, s, row.SiteID, day, now, row.Today)
		checkSiteCard(t, s, row.SiteID, day.AddDate(0, 0, -1), day, row.Yesterday)
	}
	return got.Sites
}

func TestSiteListMetricsEdgeParity(t *testing.T) {
	f := newSiteMetricsFixture(t)
	edge := f.day.Add(12 * time.Hour)
	first, middle, last := edge.Add(time.Minute), edge.Add(5*time.Minute), edge.Add(10*time.Minute)
	var ids []int64
	for range 6 {
		id := f.site(t, "UTC")
		ids = append(ids, id)
		f.hit(t, id, f.day, "full-1", "shared", "shared", "full", false)
		f.hit(t, id, last, "last", "last", "last", "last", false)
		f.hit(t, id, first, "first", "shared", "shared", "first", false)
		f.hit(t, id, middle, "middle", "middle", "middle", "middle", false)
		// 迟到的整小时页面复用较晚事件先创建的会话。
		f.hit(t, id, f.day.Add(time.Minute), "full-2", "full-only", "full-only", "last", false)
		f.hit(t, id, last.Add(time.Minute), "bot", "bot", "bot", "bot", true)
	}
	// 删除中间的明细，保留末条页面和末次会话。
	f.exec(t, "DELETE FROM page_views WHERE site_id=? AND page_view_id='middle'", ids[1])
	f.exec(t, "DELETE FROM sessions WHERE site_id=? AND session_key='middle'", ids[2])
	f.exec(t, "UPDATE page_views SET ip_hash='' WHERE site_id=? AND page_view_id='middle'", ids[3])
	f.exec(t, "DELETE FROM metric_identity_hours WHERE site_id=? AND bucket_hour=? AND identity_key='full-only'", ids[4], f.day)
	f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=? AND bucket_hour=?", ids[5], f.day)

	for _, now := range []time.Time{edge, middle, last, last.Add(time.Nanosecond), edge.Add(50 * time.Minute)} {
		t.Run(now.Format("15:04:05.999999999"), func(t *testing.T) {
			checkSiteList(t, f.Store, ids, now)
		})
	}
	applied, err := f.identityCutover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	checked, err := f.siteMetricsDailyToday(t.Context(), ids, f.day, last.Add(time.Nanosecond), applied)
	if err != nil || len(checked) != 1 || checked[ids[0]].PV != 5 {
		t.Fatalf("只有完整站点可以复用日汇总，返回 %+v，错误 %v", checked, err)
	}
}

func TestSiteListMetricsMissingDaily(t *testing.T) {
	f := newSiteMetricsFixture(t)
	loc, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	day := civilDate(f.day, loc)
	hour := day.UTC().Truncate(time.Hour).Add(time.Hour).In(loc)
	cut := hour.Add(time.Hour + time.Minute)
	var ids []int64
	for i, at := range []time.Time{cut, hour, hour, day, cut.Add(-time.Millisecond)} {
		id := f.site(t, loc.String())
		ids = append(ids, id)
		f.hit(t, id, at, "page", "v", "i", "s", false)
		f.exec(t, "DELETE FROM daily_metrics WHERE site_id=?", id)
		switch i {
		case 0:
			f.hit(t, id, day.Add(-time.Millisecond), "previous", "prior", "prior", "prior", false)
			f.hit(t, id, day.AddDate(0, 0, 1), "next", "next", "next", "next", false)
			f.hit(t, id, day, "bot", "bot", "bot", "bot", true)
		case 1:
			f.exec(t, "DELETE FROM metric_identity_hours WHERE site_id=?", id)
		case 2:
			f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=?", id)
		case 3:
			f.exec(t, "DELETE FROM sessions WHERE site_id=?", id)
		case 4:
			f.exec(t, "DELETE FROM page_views WHERE site_id=?", id)
		}
	}
	rows := checkSiteList(t, f.Store, ids, cut)
	for i, want := range []SiteCounts{{}, {PV: 1, UV: 1, IP: 1, Visits: 1}, {UV: 1, IP: 1}, {PV: 1, UV: 1, IP: 1}, {Visits: 1}} {
		if *rows[i].Today != want {
			t.Fatalf("站点 %d，今日 %+v，期望 %+v", ids[i], rows[i].Today, want)
		}
	}
}

func TestSiteListMetricsCutover(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for i := range 3 {
		k := fmt.Sprint(i)
		if i == 2 {
			// 日汇总先过期，迟到的页面重新建行，保留的身份事实可以多于新行的计数。
			f.exec(t, "DELETE FROM daily_metrics WHERE site_id=?", id)
		}
		f.hit(t, id, f.day.Add(time.Duration(i)*time.Hour), k, k, k, k, false)
	}
	for _, cut := range []time.Time{{}, f.day.Add(time.Millisecond), f.day} {
		t.Run(cut.Format(time.RFC3339Nano), func(t *testing.T) {
			tx, err := f.db.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if cut.IsZero() {
				_, err = tx.Exec("DELETE FROM schema_migrations WHERE version=?", identityMigration)
			} else {
				_, err = tx.Exec("UPDATE schema_migrations SET applied_at=? WHERE version=?", cut, identityMigration)
			}
			if err != nil {
				t.Fatal(err)
			}
			view := *f.Store
			view.readTx = tx
			want := int64(3)
			if cut.IsZero() {
				want = 1
			}
			for _, now := range []time.Time{f.day.Add(3 * time.Hour), f.day.AddDate(0, 0, 1)} {
				row := checkSiteList(t, &view, []int64{id}, now)[0]
				v := row.Today
				if now.Hour() == 0 {
					v = row.Yesterday
				}
				if v.UV != want || v.IP != want {
					t.Fatalf("截止 %s，UV/IP %d/%d，期望 %d", now, v.UV, v.IP, want)
				}
			}
		})
	}
}

func TestSiteListMetricsConcentratedTail(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	cut := f.day.Add(8*time.Hour + time.Minute)
	for i := range 65 {
		key := fmt.Sprint(i)
		f.hit(t, id, cut, key, fmt.Sprint(i%9), fmt.Sprint(i%4), key, false)
	}
	f.hit(t, id, cut.Add(-time.Millisecond), "late", "1", "1", "1", false)
	f.hit(t, id, cut.Add(-time.Hour), "older", "8", "3", "8", false)
	f.hit(t, id, cut.Add(2*time.Hour), "future", "future", "future", "future", false)
	for _, now := range []time.Time{cut, cut.Add(time.Nanosecond)} {
		got := checkSiteList(t, f.Store, []int64{id}, now)[0]
		want := SiteCounts{PV: 2, UV: 2, IP: 2}
		if now.After(cut) {
			want = SiteCounts{PV: 67, UV: 9, IP: 4, Visits: 65}
		}
		if *got.Today != want {
			t.Fatalf("截止 %s，今日 %+v，期望 %+v", now, got.Today, want)
		}
	}
}

func TestSiteListMetricsAuditedRetention(t *testing.T) {
	f := newSiteMetricsFixture(t)
	rebuilt, expired := f.site(t, "UTC"), f.site(t, "UTC")
	next := f.day.AddDate(0, 0, 1)
	for _, id := range []int64{rebuilt, expired} {
		f.hit(t, id, f.day, "first", "a", "a", "one", false)
		f.hit(t, id, f.day.Add(time.Hour), "second", "b", "b", "two", false)
	}
	// 日、小时汇总同时重建时，PV 小计仍可相符；清理审计能区分仍有旧身份的日期。
	f.exec(t, "DELETE FROM daily_metrics WHERE site_id=?", rebuilt)
	f.exec(t, "DELETE FROM hourly_metrics WHERE site_id=?", rebuilt)
	f.exec(t, "DELETE FROM metric_identity_days WHERE site_id=? AND kind='v' AND identity_key='a'", expired)
	for i, id := range []int64{rebuilt, expired} {
		f.exec(t, `INSERT INTO retention_runs(site_id,category,cutoff,deleted_rows,status,started_at,finished_at)
			VALUES(?,?,?,1,'complete',?,?)`, id, []string{"daily_metrics", "uv_metric_identity_days"}[i], next, next, next)
	}
	f.hit(t, rebuilt, f.day.Add(2*time.Hour), "late", "c", "c", "three", false)
	f.hit(t, expired, f.day.Add(2*time.Hour), "late", "a", "a", "three", false)
	ids := []int64{rebuilt, expired}
	today := checkSiteList(t, f.Store, ids, f.day.Add(3*time.Hour))
	yesterday := checkSiteList(t, f.Store, ids, next)
	if today[1].Today.UV != 2 || yesterday[0].Yesterday.UV != 3 || yesterday[1].Yesterday.UV != 3 {
		t.Fatalf("清理后今日 UV %d，昨日日汇总 UV %d/%d", today[1].Today.UV, yesterday[0].Yesterday.UV, yesterday[1].Yesterday.UV)
	}
}

func TestSiteListMetricsFullBatch(t *testing.T) {
	f := newSiteMetricsFixture(t)
	var ids []int64
	for range MaxSiteMetricsBatch {
		id := f.site(t, "UTC")
		ids = append(ids, id)
		f.hit(t, id, f.day, "page", "v", "i", "s", false)
	}
	rows := checkSiteList(t, f.Store, ids, f.day.Add(time.Hour))
	for _, row := range rows {
		if *row.Today != (SiteCounts{PV: 1, UV: 1, IP: 1, Visits: 1}) {
			t.Fatalf("站点 %d 的今日指标 %+v", row.SiteID, row.Today)
		}
	}
}

func TestSiteListMetricsSkippedDate(t *testing.T) {
	f := newSiteMetricsFixture(t)
	loc, err := time.LoadLocation("Pacific/Apia")
	if err != nil {
		t.Fatal(err)
	}
	id := f.site(t, loc.String())
	end := time.Date(2011, 12, 31, 0, 0, 0, 0, loc)
	// 萨摩亚跳过了 12 月 30 日，旧时区仍可能留下这个日期的日汇总。
	f.hit(t, id, end.Add(-time.Hour), "local", "local", "local", "local", false)
	f.hit(t, id, end.UTC().Add(-time.Hour), "previous-zone", "old", "old", "old", false)
	row := checkSiteList(t, f.Store, []int64{id}, end)[0]
	if row.Yesterday.PV != 2 {
		t.Fatalf("跨跳日的昨日 PV 为 %d", row.Yesterday.PV)
	}
}

func TestSiteListMetricsYesterdayArchives(t *testing.T) {
	f := newSiteMetricsFixture(t)
	exact, partial := f.site(t, "UTC"), f.site(t, "UTC")
	archive := hll.New14()
	for _, key := range []string{"b", "archived-1", "archived-2"} {
		archive.Insert([]byte(key))
	}
	blob, err := archive.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	day := f.day.Format(dateLayout)
	for _, id := range []int64{exact, partial} {
		for i, key := range []string{"a", "b"} {
			f.hit(t, id, f.day.Add(time.Duration(i)*time.Minute), key, key, key, key, false)
		}
		data := blob
		if id == exact {
			data = []byte("invalid") // 身份完整时概况卡无需解码草图。
		}
		f.exec(t, `INSERT INTO ip_sketches(site_id,bucket_date,algorithm,precision_bits,secret_version,sketch,coverage_start,coverage_end,acked_through,created_at)
			VALUES(?,?,?,14,1,?,?,?,?,UTC_TIMESTAMP(3))`, id, day, domain.IPArchiveAlgorithm, data, day, day, day)
	}
	f.exec(t, "DELETE FROM visitor_first_seen WHERE site_id=? AND visitor_key='b'", partial)
	now := f.day.AddDate(0, 0, 1)
	got, err := f.SiteListMetrics(t.Context(), 1, []int64{exact, partial}, now, nil)
	if err != nil || len(got.Sites) != 2 {
		t.Fatalf("archive batch: %d sites, err %v", len(got.Sites), err)
	}
	for i, row := range got.Sites {
		checkSiteCard(t, f.Store, row.SiteID, f.day, now, row.Yesterday)
		if want := []int64{2, 4}[i]; row.Yesterday.IP != want {
			t.Fatalf("site %d IP %d, want %d", row.SiteID, row.Yesterday.IP, want)
		}
	}
}
