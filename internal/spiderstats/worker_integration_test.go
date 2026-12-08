//go:build integration

package spiderstats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestRollupReadAndResume(t *testing.T) {
	db, site := fixture(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, -29)
	seed := func(n int, offset int64, at time.Time, robot int) {
		t.Helper()
		_, err := db.Exec(fmt.Sprintf(`INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,browser,ip_hash,ip_address,ip_version,is_robot)
			SELECT ?,seq+?,seq+?,0,'v',?,IF(seq%%2=0,'/SHARED','/shared'),'test.invalid','direct',IF(seq%%2=0,'Alpha','Beta'),'unused',
			IF(seq%%3=0,'192.0.2.1','192.0.2.2'),4,? FROM seq_1_to_%d`, n), site, offset, offset, at.UTC(), robot)
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(zone *time.Location) (Row, []Row, error) {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return Read(ctx, tx, site, start.In(zone), today.AddDate(0, 0, 1).In(zone), now)
	}
	step := func() {
		t.Helper()
		if _, err := Step(ctx, db, site); err != nil {
			t.Fatal(err)
		}
	}
	seed(batchSize+17, 0, start.Add(time.Hour), 1)
	seed(8, 2000, start, 0)
	if _, _, err := read(loc); !errors.Is(err, ErrBuilding) {
		t.Fatalf("unbounded/backfill response: %v", err)
	}
	step()
	total, rows, err := read(loc)
	if err != nil || len(rows) != 2 || total.Crawls != batchSize+17 || total.Pages != 1 || total.IPs != 2 {
		t.Fatalf("summary plus tail %+v %v %v", total, rows, err)
	}
	seed(5, 3000, today.Add(time.Minute), 1)
	step()
	step()
	step()
	total, rows, err = read(loc)
	if err != nil || total.Crawls != batchSize+22 || total.Pages != 1 || total.IPs != 2 || len(rows) != 2 {
		t.Fatalf("replay/dedup %+v %v", total, err)
	}
	var buckets, stored int
	if err = db.QueryRow("SELECT COUNT(*),SUM(crawls) FROM spider_daily WHERE site_id=?", site).Scan(&buckets, &stored); err != nil || buckets != 4 || stored != batchSize+22 {
		t.Fatalf("materialization %d %d %v", buckets, stored, err)
	}
	if _, err = db.Exec("UPDATE sites SET timezone='UTC' WHERE id=?", site); err != nil {
		t.Fatal(err)
	}
	if _, _, err = read(time.UTC); !errors.Is(err, ErrBuilding) {
		t.Fatalf("incorrect zone reused: %v", err)
	}
	for i := 0; i < 5; i++ {
		step()
	}
	var zone string
	if err = db.QueryRow("SELECT zone FROM spider_rollup_state WHERE site_id=?", site).Scan(&zone); err != nil || zone != "UTC" {
		t.Fatal("zone rebuild", zone, err)
	}
	seed(tailLimit+10, 4000, today, 1)
	stale, _, err := read(time.UTC)
	if err != nil || stale.LastComplete.IsZero() || stale.Crawls == 0 {
		t.Fatal("published summary lost during burst", stale, err)
	}
	step()
	caught, _, err := read(time.UTC)
	if err != nil || !caught.LastComplete.IsZero() || caught.Crawls != batchSize+22+tailLimit+10 {
		t.Fatalf("burst did not converge: %+v %v", caught, err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE app_settings SET setting_value='1' WHERE setting_key='aggregate_retention_days'"); err != nil {
		t.Fatal(err)
	}
	expired, _, err := Read(ctx, tx, site, start.UTC(), start.AddDate(0, 0, 2).UTC(), now)
	if err != nil || expired.Crawls != 0 || expired.IPs != 0 || expired.Pages != 0 {
		t.Fatalf("expired summary still visible before cleanup: %+v %v", expired, err)
	}
}

func TestSealWaitsForEarlierUncommittedPage(t *testing.T) {
	db, site := fixture(t)
	ctx := t.Context()
	const insert = `INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,browser,ip_hash,ip_version,is_robot)
		VALUES(?,?,?,0,'v',UTC_TIMESTAMP(3),'/','test.invalid','direct','bot','',4,1)`
	first, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback()
	var id int64
	if err := first.QueryRowContext(ctx, "SELECT id FROM sites WHERE id=? LOCK IN SHARE MODE", site).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := first.ExecContext(ctx, insert, site, "lower", "lower"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, insert, site, "higher", "higher"); err != nil {
		t.Fatal(err)
	}
	blocked, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	if err := seal(blocked, db, site); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("advanced past uncommitted lower ID: %v", err)
	}
	if err := first.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := Step(ctx, db, site); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT SUM(crawls) FROM spider_daily WHERE site_id=?", site).Scan(&n); err != nil || n != 2 {
		t.Fatalf("expected both pages once, got %d %v", n, err)
	}
}

func fixture(t *testing.T) (*sql.DB, int64) {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx := context.Background()
	store, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db := store.DB()
	t.Cleanup(func() { store.Close() })
	if err = mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES('spider-test','test.invalid','Asia/Shanghai',REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range strings.Fields("spider_rollup_state spider_daily spider_words spider_members page_views") {
			if _, err := db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
			t.Error(err)
		}
	})
	return db, id
}

func TestSpiderBitmapMatchesDistinct(t *testing.T) {
	db, site := fixture(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Now().In(loc)
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
	start := end.AddDate(0, 0, -30)
	count := 4096
	if os.Getenv("GOSTAT_TEST_SPIDER_VOLUME") == "1" {
		count = 131072
	}
	seed := func(n, offset int) {
		q := fmt.Sprintf(`INSERT INTO page_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,browser,ip_hash,ip_address,ip_version,is_robot)
			SELECT ?,seq+?,seq+?,0,'v',TIMESTAMPADD(DAY,seq%%30,?),CONCAT('/p/',seq%%701),'test.invalid','direct',
			CONCAT('bot',seq%%7),'',CONCAT('192.0.',(seq DIV 256)%%2,'.',seq%%255),4,1 FROM seq_1_to_%d`, n)
		if _, err := db.Exec(q, site, offset, offset, start.UTC()); err != nil {
			t.Fatal(err)
		}
	}
	seed(count, 0)
	for {
		more, err := Step(ctx, db, site)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	// 未汇总的 40 条记录须与现有位图合并，其中大部分页面和 IP 已经出现过。
	seed(40, count)
	for _, begin := range []time.Time{start, end.AddDate(0, 0, -1)} {
		cut := start.AddDate(0, 0, 3)
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now()
		total, rows, err := Read(ctx, tx, site, begin, end, cut.AddDate(0, 0, 30))
		elapsed := time.Since(at)
		if err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		check, err := tx.QueryContext(ctx, `SELECT browser,COUNT(*),COUNT(DISTINCT path),COUNT(DISTINCT IF(event_time>=?,ip_address,NULL)) FROM page_views
			WHERE site_id=? AND is_robot=1 AND event_time>=? AND event_time<? GROUP BY browser WITH ROLLUP`, cut.UTC(), site, begin.UTC(), end.UTC())
		if err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		got := map[string]Row{"": total}
		for _, row := range rows {
			got[row.Name] = row
		}
		for check.Next() {
			var name sql.NullString
			var c, p, i int64
			if err = check.Scan(&name, &c, &p, &i); err != nil {
				break
			}
			v, ok := got[name.String]
			if !ok || v.Crawls != c || v.Pages != p || v.IPs != i {
				t.Errorf("bitmap %q %+v != %d/%d/%d", name.String, v, c, p, i)
			}
			delete(got, name.String)
		}
		err = errors.Join(err, check.Err(), check.Close())
		tx.Rollback()
		if err != nil || len(got) != 0 {
			t.Fatal("distinct comparison", err, got)
		}
		t.Logf("%d spider events; %d-day DB report, no Redis: %v", count+40, int(end.Sub(begin).Hours()/24), elapsed)
	}
}
