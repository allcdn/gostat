//go:build integration

package mariadb

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

func TestDatabasePartitionLayoutAndMaintenance(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{
		"page_views", "sessions", "page_leave_events", "visitor_first_seen",
		"ip_dimensions", "spider_members",
	} {
		var method, expression string
		var count int
		if err := db.QueryRowContext(ctx, `SELECT MAX(PARTITION_METHOD),MAX(PARTITION_EXPRESSION),
			COUNT(DISTINCT PARTITION_NAME)
			FROM information_schema.PARTITIONS
			WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=?`, table).Scan(&method, &expression, &count); err != nil {
			t.Fatalf("%s partition metadata: %v", table, err)
		}
		if method != "HASH" || expression != "`site_id`" || count != 32 {
			t.Fatalf("%s method=%q expression=%q partitions=%d", table, method, expression, count)
		}
	}

	wantHorizon := dailyPartitionHorizon(time.Now())
	for _, table := range timePartitionTables {
		var rangeMethod, subMethod, expression string
		var partitions int
		if err := db.QueryRowContext(ctx, `SELECT MAX(PARTITION_METHOD),COALESCE(MAX(SUBPARTITION_METHOD),''),
			MAX(PARTITION_EXPRESSION),COUNT(DISTINCT PARTITION_NAME)
			FROM information_schema.PARTITIONS
			WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=?`, table.name).
			Scan(&rangeMethod, &subMethod, &expression, &partitions); err != nil {
			t.Fatalf("%s partition metadata: %v", table.name, err)
		}
		if rangeMethod != "RANGE COLUMNS" || subMethod != "" || expression != "`"+table.column+"`" || partitions < dailyPartitionLookahead+1 {
			t.Fatalf("%s range=%q sub=%q expression=%q partitions=%d",
				table.name, rangeMethod, subMethod, expression, partitions)
		}
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		state, err := readPartitionState(ctx, conn, table)
		conn.Close()
		if err != nil {
			t.Fatalf("%s partition boundary: %v", table.name, err)
		}
		if !state.daily || !state.hasMax || state.latest.Before(wantHorizon) {
			t.Fatalf("%s daily=%v latest=%s hasMax=%v horizon=%s", table.name, state.daily, state.latest, state.hasMax, wantHorizon)
		}
	}

	for table, want := range map[string]string{
		"page_views":     "id,site_id",
		"sessions":       "id,site_id",
		"spider_members": "id,site_id",
	} {
		var columns string
		if err := db.QueryRowContext(ctx, `SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX)
			FROM information_schema.STATISTICS
			WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND INDEX_NAME='PRIMARY'`, table).Scan(&columns); err != nil {
			t.Fatal(err)
		}
		if columns != want {
			t.Fatalf("%s primary key=%q want=%q", table, columns, want)
		}
	}

	var triggers, foreignKeys int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.TRIGGERS
		WHERE TRIGGER_SCHEMA=DATABASE() AND EVENT_OBJECT_TABLE='metric_identity_hours'`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS
		WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME='site_metric_identity_coverage'`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if triggers != 3 || foreignKeys != 1 {
		t.Fatalf("identity triggers=%d coverage foreign keys=%d", triggers, foreignKeys)
	}

	const probe = "partition_maintenance_probe"
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+quoteIdentifier(probe)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+quoteIdentifier(probe)+` (
		site_id BIGINT UNSIGNED NOT NULL,
		bucket_date DATE NOT NULL,
		PRIMARY KEY(site_id,bucket_date)
	) ENGINE=InnoDB`); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+quoteIdentifier(probe))
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	future := time.Date(2027, 5, 15, 12, 0, 0, 0, time.UTC)
	spec := timePartitionTable{name: probe, column: "bucket_date"}
	horizon := dailyPartitionHorizon(future)
	created, err := rebuildDailyPartitions(ctx, conn, spec, horizon)
	if err != nil {
		t.Fatal(err)
	}
	if created != dailyPartitionLookahead+1 {
		t.Fatalf("created partitions=%d want=%d", created, dailyPartitionLookahead+1)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO `+quoteIdentifier(probe)+` VALUES(1,'2027-05-20')`); err != nil {
		t.Fatal(err)
	}
	var rowsInDay int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quoteIdentifier(probe)+` PARTITION (p20270520)`).Scan(&rowsInDay); err != nil {
		t.Fatal(err)
	}
	if rowsInDay != 1 {
		t.Fatalf("rows in p20270520=%d", rowsInDay)
	}
	extendedHorizon := horizon.AddDate(0, 0, 10)
	created, err = ensureDailyPartitions(ctx, conn, spec, extendedHorizon)
	if err != nil || created != 10 {
		t.Fatalf("extended partitions=%d err=%v", created, err)
	}
	created, err = ensureDailyPartitions(ctx, conn, spec, extendedHorizon)
	if err != nil || created != 0 {
		t.Fatalf("second partition maintenance created=%d err=%v", created, err)
	}
}
