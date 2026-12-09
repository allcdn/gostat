//go:build integration

package mariadb

import (
	"context"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/migrations"
)

func TestUpgradeFrom014WithRetainedData(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_BOOTSTRAP_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_BOOTSTRAP_DSN is not set")
	}
	ctx := t.Context()
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid isolated bootstrap DSN")
	}
	control, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	suffix, err := randomHex(8)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "gostat_upgrade_test_" + suffix
	if _, err := control.DB().ExecContext(ctx, "CREATE DATABASE "+cfg.DBName); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := control.DB().ExecContext(cleanup, "DROP DATABASE "+cfg.DBName); err != nil {
			t.Error(err)
		}
	}()
	repo, err := Open(ctx, cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	db := repo.DB()
	base := fstest.MapFS{}
	names, err := fs.Glob(migrations.Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= "015_" {
			break
		}
		data, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		base[name] = &fstest.MapFile{Data: data}
	}
	if len(base) != 14 {
		t.Fatalf("expected 14 baseline migrations, got %d", len(base))
	}
	if err := migrateFiles(ctx, db, base); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO ip_sketches(site_id,bucket_date,algorithm,precision_bits,secret_version,sketch,coverage_start,coverage_end,created_at)
			VALUES(1,'2025-01-01','old',14,1,'baseline','2025-01-01','2025-01-01',UTC_TIMESTAMP(3))`,
		`INSERT INTO daily_metrics(site_id,bucket_date,pv,ip,updated_at) VALUES(1,'2025-01-01',8,3,UTC_TIMESTAMP(3))`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := Migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var blob string
	var pv, ip, facts int
	err = db.QueryRowContext(ctx, `SELECT s.sketch,d.pv,d.ip,(SELECT COUNT(*) FROM metric_identity_days)
		FROM ip_sketches s JOIN daily_metrics d USING(site_id,bucket_date) WHERE s.algorithm='old'`).Scan(&blob, &pv, &ip, &facts)
	if err != nil || blob != "baseline" || pv != 8 || ip != 3 || facts != 0 {
		t.Fatalf("upgraded archive %q, PV/IP %d/%d, memberships %d: %v", blob, pv, ip, facts, err)
	}
}
