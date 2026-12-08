//go:build integration

package mariadb_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/repository/mariadb"
)

func TestSiteMetricCoverageUpgradeFrom025(t *testing.T) {
	repo := mariadb.OpenSiteMetrics025ForTest(t)
	ctx, db := t.Context(), repo.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(q string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if number("SELECT COUNT(*) FROM schema_migrations") != 25 ||
		number("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='site_metric_identity_coverage'") != 0 {
		t.Fatal("升级样本不是 025 基线")
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(loc)
	start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, loc)
	day, hour, now := start.Format(time.DateOnly), start.Add(4*time.Hour).UTC(), start.Add(9*time.Hour+time.Minute)
	exec("UPDATE schema_migrations SET applied_at=? WHERE version='015_metric_identities'", start.AddDate(0, 0, -30).UTC())
	ids := []int64{coverageTestSite(t, db, loc.String()), coverageTestSite(t, db, loc.String())}
	totals := []int64{55000, 97000}
	want := make([]analytics.SiteCounts, len(ids))
	for i, id := range ids {
		n := totals[i]
		exec("INSERT INTO site_members(site_id,user_id,created_at) VALUES(?,1,UTC_TIMESTAMP(3))", id)
		exec(`INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key)
			SELECT ?,?,?,k.kind,LPAD(seq,8,'0') FROM seq_1_to_97000 CROSS JOIN (SELECT 'i' kind UNION ALL SELECT 'v') k
			WHERE seq<=?`, id, day, hour, n)
		exec("INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at) VALUES(?,?,?,?,?,?,?)", id, hour, n, n, n, n, hour)
		exec("INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,updated_at) VALUES(?,?,?,?,?,?,?,?)",
			id, day, n, n, n, n, n, hour)
		want[i] = analytics.SiteCounts{PV: n, UV: n, IP: n, Visits: n}
	}
	if os.Getenv("GOSTAT_TEST_SITE_METRICS_WRITE_COST") == "1" {
		coverageWriteCost(t, repo, now, false)
	}

	// 单连接、无 Redis，记录的是完整列表请求实际读取的行数，不使用优化器估计值或耗时阈值。
	db.SetMaxOpenConns(1)
	rowsRead := func() int64 {
		t.Helper()
		var name string
		var n int64
		if err := db.QueryRowContext(ctx, "SHOW SESSION STATUS LIKE 'Rows_read'").Scan(&name, &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	store := analytics.NewWithBaseURL(db, "")
	cold := func(i int) int64 {
		t.Helper()
		before := rowsRead()
		got, err := store.SiteListMetrics(ctx, 1, ids[i:i+1], now, nil)
		read := rowsRead() - before
		if err != nil || len(got.Sites) != 1 || got.Sites[0].Today == nil || *got.Sites[0].Today != want[i] {
			t.Fatalf("站点 %d 冷读 %+v，期望 %+v：%v", ids[i], got, want[i], err)
		}
		return read
	}
	legacy := []int64{cold(0), cold(1)}
	migrate := func() {
		t.Helper()
		if err := mariadb.Migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	migrate()
	migrate()
	if number("SELECT COUNT(*) FROM site_metric_identity_coverage") != 0 {
		t.Fatal("026 不应在迁移时扫描或填充旧站的覆盖状态")
	}
	const batch = 2048
	var peak int64
	step := func(id int64) bool {
		t.Helper()
		before := rowsRead()
		done, err := mariadb.AdvanceSiteMetricCoverage(ctx, db, id, now, batch)
		peak = max(peak, rowsRead()-before)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	for i, id := range ids {
		if step(id) || number("SELECT members FROM site_metric_identity_coverage WHERE site_id=? AND complete=0", id) != batch {
			t.Fatal("第一批应只提交指定数量的身份")
		}
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := mariadb.AdvanceSiteMetricCoverage(stopped, db, id, now, batch); !errors.Is(err, context.Canceled) {
			t.Fatalf("中断批次: %v", err)
		}
		migrate()
		if mid := cold(i); mid < 2*totals[i] {
			t.Fatalf("未完成的水位不得冒充完整计数，读取 %d 行", mid)
		}
		for _, h := range []int{7, 1} {
			key := fmt.Sprintf("late-%d", h)
			event := mariadb.IngestEvent{SiteID: id, Time: start.Add(time.Duration(h) * time.Hour).UTC(), Timezone: loc.String(),
				EventID: key, PageViewID: key, SessionKey: key, VisitorKey: key, IPHash: key, IPVersion: 4, Path: "/", SourceType: "direct"}
			for range 2 {
				if err := repo.ApplyPageView(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			// 一侧已扫，另一侧未扫。直接插入再删除一个不同身份，模拟清理与乱序事实交错。
			exec("INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key) VALUES(?,?,?,'i','temporary')", id, day, event.Time)
			exec("DELETE FROM metric_identity_hours WHERE site_id=? AND bucket_date=? AND bucket_hour=? AND kind='i' AND identity_key='temporary'", id, day, event.Time)
		}
		want[i] = analytics.SiteCounts{PV: totals[i] + 2, UV: totals[i] + 2, IP: totals[i] + 2, Visits: totals[i] + 2}
	}
	var rounds [2]int
	var finished [2]bool
	for !finished[0] || !finished[1] {
		for i, id := range ids {
			if finished[i] {
				continue
			}
			rounds[i]++
			if rounds[i] > int(2*totals[i])/batch+2 {
				t.Fatal("批次未从持久化的主键继续推进")
			}
			finished[i] = step(id)
		}
	}
	migrate()
	for i, id := range ids {
		n := number("SELECT COUNT(*) FROM metric_identity_hours WHERE site_id=? AND bucket_date=?", id, day)
		if n != 2*(totals[i]+2) || n != number("SELECT members FROM site_metric_identity_coverage WHERE site_id=? AND complete=1 AND cursor_key IS NULL", id) {
			t.Fatal("完成后的计数不等于当天实际身份数")
		}
		for range 2 {
			if !step(id) {
				t.Fatal("重复运行不应重新扫描")
			}
			after := cold(i)
			t.Logf("站点 %d，025 当天身份 %d，批数 %d，冷读 Rows_read %d -> %d，四项指标 %+v", id, totals[i]*2, rounds[i]+1, legacy[i], after, want[i])
			if legacy[i] < totals[i]*2 || after > 64 {
				t.Fatalf("未消除当天冷读扫描：%d -> %d", legacy[i], after)
			}
		}
	}
	t.Logf("单批上限 %d，实测每批最大 Rows_read %d", batch, peak)
	if peak > batch*2+64 {
		t.Fatal("批次读取量随游标增长，未按主键范围续扫")
	}
	if os.Getenv("GOSTAT_TEST_SITE_METRICS_WRITE_COST") == "1" {
		db.SetMaxOpenConns(8)
		coverageWriteCost(t, repo, now, true)
	}
}

func coverageTestSite(t *testing.T, db *sql.DB, zone string) int64 {
	t.Helper()
	result, err := db.ExecContext(t.Context(), `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('list-upgrade','test.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, zone)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// 用真实采集事务对照新身份、重复身份和跨站并发。耗时只用于观测，不设依赖机器速度的断言。
func coverageWriteCost(t *testing.T, repo *mariadb.Store, now time.Time, covered bool) {
	t.Helper()
	for _, mode := range []struct {
		name    string
		workers int
		unique  bool
	}{{"新身份", 1, true}, {"重复身份", 1, false}, {"两站并发新身份", 2, true}} {
		var ids []int64
		hit := func(id int64, seq int) error {
			key, who := fmt.Sprint(seq), "repeat"
			if mode.unique {
				who = key
			}
			return repo.ApplyPageView(t.Context(), mariadb.IngestEvent{SiteID: id, Time: now.UTC(), Timezone: now.Location().String(), EventID: key, PageViewID: key,
				SessionKey: who, VisitorKey: who, IPHash: who, IPVersion: 4, Path: "/", SourceType: "direct"})
		}
		for range mode.workers {
			id := coverageTestSite(t, repo.DB(), now.Location().String())
			ids = append(ids, id)
			if err := hit(id, 0); err != nil {
				t.Fatal(err)
			}
			if covered {
				if done, err := mariadb.AdvanceSiteMetricCoverage(t.Context(), repo.DB(), id, now, 32); err != nil || !done {
					t.Fatalf("成本样本未就绪：%v", err)
				}
			}
		}
		var samples []time.Duration
		const events = 60
		for round := range 5 {
			begin := time.Now()
			errs := make(chan error, len(ids))
			for _, id := range ids {
				go func() {
					for j := 1; j <= events; j++ {
						if err := hit(id, events*round+j); err != nil {
							errs <- err
							return
						}
					}
					errs <- nil
				}()
			}
			for range ids {
				if err := <-errs; err != nil {
					t.Fatal(err)
				}
			}
			samples = append(samples, time.Since(begin)/time.Duration(events*len(ids)))
		}
		slices.Sort(samples)
		t.Logf("026=%v，%s，5 轮每站 %d PV，中位墙钟耗时 %s/PV", covered, mode.name, events, samples[len(samples)/2])
	}
}
