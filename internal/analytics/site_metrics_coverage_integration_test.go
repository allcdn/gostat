//go:build integration

package analytics

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestSiteListMetricsCoverageLifecycle(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	day := f.day.Format(dateLayout)
	members := func(want int64, present bool) {
		t.Helper()
		rows, err := f.siteMetricIdentityCoverage(t.Context(), []int64{id}, day)
		got, ok := rows[id]
		if err != nil || ok != present || got != want {
			t.Fatalf("coverage (%d, %t), want (%d, %t): %v", got, ok, want, present, err)
		}
	}
	f.hit(t, id, f.day, "first", "v", "i", "s", false)
	f.hit(t, id, f.day, "first", "v", "i", "s", false)
	f.hit(t, id, f.day.Add(time.Minute), "again", "v", "i", "s", false)
	f.hit(t, id, f.day, "robot", "r", "r", "r", true)
	members(0, false)
	if done, err := mariadb.AdvanceSiteMetricCoverage(t.Context(), f.db, id, f.day, 8); err != nil || !done {
		t.Fatalf("首次覆盖 %v: %v", done, err)
	}
	members(2, true)
	f.hit(t, id, f.day.Add(time.Hour), "later", "v", "i", "s", false)
	members(4, true)

	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM metric_identity_hours WHERE site_id=? AND bucket_hour=? AND kind='i'", id, f.day); err != nil {
		t.Fatal(err)
	}
	view := *f.Store
	view.readTx = tx
	rows, err := view.siteMetricIdentityCoverage(t.Context(), []int64{id}, day)
	if err != nil || rows[id] != 3 {
		t.Fatalf("uncommitted coverage %v: %v", rows, err)
	}
	members(4, true)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	members(4, true)

	f.exec(t, "DELETE FROM metric_identity_hours WHERE site_id=? AND bucket_hour=? AND kind='i'", id, f.day)
	members(3, true)
	f.exec(t, "DELETE FROM daily_metrics WHERE site_id=?", id)
	f.hit(t, id, f.day.Add(2*time.Hour), "late", "other", "other", "other", false)
	members(5, true) // 重建日汇总不等于删除仍存在的小时身份。
	checkSiteList(t, f.Store, []int64{id}, f.day.Add(3*time.Hour))
	f.exec(t, "UPDATE metric_identity_hours SET identity_key='moved' WHERE site_id=? AND identity_key='other'", id)
	members(0, false)
	f.exec(t, "DELETE FROM metric_identity_hours WHERE site_id=?", id)
	if done, err := mariadb.AdvanceSiteMetricCoverage(t.Context(), f.db, id, f.day, 8); err != nil || !done {
		t.Fatalf("清理后覆盖 %v: %v", done, err)
	}
	members(0, true)
}

func TestSiteListMetricsColdReadRows(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	f.hit(t, id, f.day, "first", "first", "first", "first", false)
	if done, err := mariadb.AdvanceSiteMetricCoverage(t.Context(), f.db, id, f.day, 8); err != nil || !done {
		t.Fatalf("首次覆盖 %v: %v", done, err)
	}
	tx, err := f.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const identities = 55000
	exec(`INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key)
		SELECT ?,?,?,k.kind,seq FROM seq_1_to_55000 CROSS JOIN (SELECT 'i' kind UNION ALL SELECT 'v') k`,
		id, f.day.Format(dateLayout), f.day)
	exec("UPDATE hourly_metrics SET pv=pv+?,uv=uv+?,ip=ip+? WHERE site_id=? AND bucket_hour=?", identities, identities, identities, id, f.day)
	exec("UPDATE daily_metrics SET pv=pv+?,uv=uv+?,ip=ip+?,new_visitors=new_visitors+? WHERE site_id=? AND bucket_date=?",
		identities, identities, identities, identities, id, f.day.Format(dateLayout))

	view := *f.Store
	view.readTx = tx
	rowsRead := func() int64 {
		t.Helper()
		var name string
		var n int64
		if err := tx.QueryRowContext(t.Context(), "SHOW SESSION STATUS LIKE 'Rows_read'").Scan(&name, &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	read := func() int64 {
		t.Helper()
		before := rowsRead()
		got, err := view.SiteListMetrics(t.Context(), 1, []int64{id}, f.day.Add(2*time.Hour), nil)
		cost := rowsRead() - before
		want := SiteCounts{PV: identities + 1, UV: identities + 1, IP: identities + 1, Visits: 1}
		if err != nil || len(got.Sites) != 1 || got.Sites[0].Today == nil || *got.Sites[0].Today != want {
			t.Fatalf("cold snapshot %+v, want %+v: %v", got, want, err)
		}
		return cost
	}
	covered := read()
	exec("DELETE FROM site_metric_identity_coverage WHERE site_id=? AND bucket_date=?", id, f.day.Format(dateLayout))
	legacy := read()
	t.Logf("hourly identity rows %d, cold SELECT rows read with coverage %d, without coverage %d", 2*(identities+1), covered, legacy)
	if covered > 256 || legacy < 2*identities {
		t.Fatalf("unexpected cold read costs: covered %d, legacy %d", covered, legacy)
	}
}

func TestSiteListMetricsConcurrentFirstIdentity(t *testing.T) {
	f := newSiteMetricsFixture(t)
	ids := []int64{f.site(t, "UTC"), f.site(t, "UTC")}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	inserted, resume, result := make(chan struct{}, 2), make(chan struct{}), make(chan error, 2)
	for _, id := range ids {
		go func() {
			tx, err := f.db.BeginTx(ctx, nil)
			if err == nil {
				defer tx.Rollback()
				_, err = tx.ExecContext(ctx, `INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key)
					VALUES(?,?,?,'v','first')`, id, f.day, f.day)
			}
			inserted <- struct{}{}
			<-resume
			if err == nil {
				_, err = tx.ExecContext(ctx, "INSERT INTO daily_metrics(site_id,bucket_date,updated_at) VALUES(?,?,?)", id, f.day, f.day)
			}
			if err == nil {
				err = tx.Commit()
			}
			result <- err
		}()
	}
	<-inserted
	<-inserted
	close(resume)
	for range ids {
		if err := <-result; err != nil {
			t.Errorf("并发写入首条身份: %v", err)
		}
	}
}

func TestSiteListMetricsCoverageCursorDeleted(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	for _, key := range []string{"a", "b", "c"} {
		f.hit(t, id, f.day, key, key, key, key, false)
	}
	step := func(limit int, want bool) {
		t.Helper()
		if done, err := mariadb.AdvanceSiteMetricCoverage(t.Context(), f.db, id, f.day, limit); done != want || err != nil {
			t.Fatalf("推进覆盖 %v，期望 %v：%v", done, want, err)
		}
	}
	step(2, false)
	f.exec(t, `DELETE FROM metric_identity_hours WHERE site_id=? AND bucket_date=? AND bucket_hour=? AND kind='v' AND identity_key='b'`,
		id, f.day, f.day)
	var count int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM site_metric_identity_coverage WHERE site_id=? AND complete=0 AND cursor_key IS NULL`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("已清理的水位不能残留身份键：%v", err)
	}
	step(2, false)
	step(2, false)
	step(2, true)
	view, err := f.siteMetricIdentityCoverage(t.Context(), []int64{id}, f.day.Format(dateLayout))
	if err != nil || view[id] != 5 {
		t.Fatalf("游标作废后重新扫描的身份数 %+v：%v", view, err)
	}
	checkSiteList(t, f.Store, []int64{id}, f.day.Add(time.Hour))
}

func TestSiteListMetricsCoverageConcurrentWriters(t *testing.T) {
	f := newSiteMetricsFixture(t)
	id := f.site(t, "UTC")
	middle := f.day.Add(4 * time.Hour)
	f.hit(t, id, middle, "one", "v", "i", "s", false)
	f.exec(t, `INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key)
		SELECT ?,?,?,'i',seq FROM seq_1_to_80`, id, f.day, middle)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			for {
				done, err := mariadb.AdvanceSiteMetricCoverage(ctx, f.db, id, f.day, 4)
				if done || err != nil {
					results <- err
					return
				}
			}
		}()
	}
	for i := range 16 {
		at := middle.Add(time.Duration(i%2*2-1) * time.Hour)
		// 将较早和较晚的键写进同一个统计日，交错已扫与尚未扫的主键区域。
		f.exec(t, `INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key)
			VALUES(?,?,?,'i',?)`, id, f.day, at, i)
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	rows, err := f.siteMetricIdentityCoverage(t.Context(), []int64{id}, f.day.Format(dateLayout))
	if err != nil || rows[id] != 98 {
		t.Fatalf("并发推进和写入后的覆盖 %+v：%v", rows, err)
	}
}
