//go:build integration

package retention

import (
	"context"
	"crypto/rand"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
	"gostat/internal/spiderstats"
)

// Cleanup changes global settings and claims jobs from all sites. Use a private schema.
func retentionTestStore(t *testing.T) *mariadb.Store {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_BOOTSTRAP_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_BOOTSTRAP_DSN is not set")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid bootstrap test DSN")
	}
	control, err := mariadb.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	cfg.DBName = "gostat_retention_test_" + strings.ToLower(rand.Text())
	if _, err := control.DB().ExecContext(t.Context(), "CREATE DATABASE "+cfg.DBName+" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := control.DB().ExecContext(ctx, "DROP DATABASE "+cfg.DBName); err != nil {
			t.Error(err)
		}
	})
	store, err := mariadb.Open(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := mariadb.Migrate(t.Context(), store.DB()); err != nil {
		t.Fatal(err)
	}
	return store
}

func execTestSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSpiderEventIPExpiresAtSiteMidnight(t *testing.T) {
	store := retentionTestStore(t)
	ctx, db := t.Context(), store.DB()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	policy := domain.DefaultGlobalSettings()
	cutoff := today.AddDate(0, 0, -policy.IPFactRetentionDays)
	execTestSQL(t, db, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('spider','spider.test','Asia/Shanghai','spider',UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`)
	for i, at := range []time.Time{cutoff.Add(-time.Millisecond), cutoff} {
		execTestSQL(t, db, `INSERT INTO spider_events(site_id,event_id,event_time,browser,path_hash,ip_hash)
			VALUES(1,UNHEX(SHA2(?,256)),?,'bot',UNHEX(SHA2(?,256)),UNHEX(SHA2(?,256)))`, i, at.UTC(), i, i)
	}
	job, err := store.ScheduleGlobalSettings(ctx, policy)
	if err != nil {
		t.Fatal(err)
	}
	svc := Service{DB: db}
	for range 2 {
		if err := svc.Cleanup(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var old, kept int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(IF(event_time<? AND LENGTH(ip_hash)=0,1,NULL)),
		COUNT(IF(event_time=? AND ip_hash=UNHEX(SHA2('1',256)),1,NULL)) FROM spider_events WHERE site_id=1`,
		cutoff.UTC(), cutoff.UTC()).Scan(&old, &kept); err != nil || old != 1 || kept != 1 {
		t.Fatalf("scrubbed before midnight=%d, original at midnight=%d, want 1/1; err=%v", old, kept, err)
	}
	if got, err := store.RetentionJob(ctx, job.ID); err != nil || got.DeletedRows != 1 || got.Status != "complete" {
		t.Fatalf("IP scrub progress: %+v, err=%v", got, err)
	}
	if _, err := spiderstats.Step(ctx, db, 1); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	total, _, err := spiderstats.Read(ctx, tx, 1, cutoff.AddDate(0, 0, -1), cutoff.AddDate(0, 0, 1), now)
	if err != nil || total.Crawls != 2 || total.Pages != 2 || total.IPs != 1 {
		t.Fatalf("rollup after IP scrub: %+v, err=%v", total, err)
	}
}

func TestFailedHardDeleteResumesWithoutRetryingLiveSite(t *testing.T) {
	store := retentionTestStore(t)
	ctx, db := t.Context(), store.DB()
	if err := store.BootstrapAdmin(ctx, "owner", "retention-test-password", "Owner"); err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSite(ctx, 1, "live", "live.test", "UTC", "live")
	if err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, db, `INSERT INTO spider_events(site_id,event_id,event_time,browser,path_hash)
		VALUES(1,UNHEX(SHA2('one',256)),UTC_TIMESTAMP(3),'bot',UNHEX(SHA2('/',256)))`)
	execTestSQL(t, db, `INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,received_at)
		VALUES(1,'one','one',1,UTC_TIMESTAMP(3)),(?,'two','two',1,UTC_TIMESTAMP(3))`, other.ID)
	if err := store.HardDeleteSite(ctx, 1, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ScheduleSiteDataClear(ctx, 1, other.ID, other.Domain, nil); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, db, `CREATE TRIGGER fail_clear BEFORE DELETE ON page_leave_events FOR EACH ROW
		SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='fixture: batch unavailable'`)
	svc := Service{DB: db}
	for range 2 {
		if err := svc.clearSiteData(ctx); err == nil {
			t.Fatal("expected SQL batch failure")
		}
	}
	check := func(site int64, wantState string, wantAttempts, wantRows, wantLeft, wantAudits int) {
		t.Helper()
		var state string
		var attempts, processed, remaining, audits int
		err := db.QueryRowContext(ctx, `SELECT j.status,j.attempt_count,j.deleted_rows,
			(SELECT COUNT(*) FROM page_leave_events WHERE site_id=j.site_id),
			(SELECT COUNT(*) FROM audit_logs WHERE target_type='site' AND target_id=j.site_id AND action='site.delete.complete')
			FROM site_data_clear_jobs j WHERE j.site_id=?`, site).Scan(&state, &attempts, &processed, &remaining, &audits)
		if err != nil || state != wantState || attempts != wantAttempts || processed != wantRows || remaining != wantLeft || audits != wantAudits {
			t.Fatalf("site %d: state=%s attempts=%d processed=%d remaining=%d audits=%d, err=%v; want %s/%d/%d/%d/%d",
				site, state, attempts, processed, remaining, audits, err, wantState, wantAttempts, wantRows, wantLeft, wantAudits)
		}
	}
	execTestSQL(t, db, "DROP TRIGGER fail_clear")
	if err := svc.clearSiteData(ctx); err != nil {
		t.Fatal(err)
	}
	check(1, "failed", 1, 1, 1, 0)
	check(other.ID, "failed", 1, 0, 1, 0)
	execTestSQL(t, db, "UPDATE site_data_clear_jobs SET finished_at=UTC_TIMESTAMP(3)-INTERVAL 1 HOUR WHERE status='failed'")
	for range 2 {
		if err := svc.clearSiteData(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check(1, "complete", 2, 2, 0, 1)
	check(other.ID, "failed", 1, 0, 1, 0)
}
