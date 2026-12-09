package mariadb

import (
	"os"
	"strings"
	"testing"

	"gostat/internal/domain"
)

func TestUsernameMigrationNormalizesLegacyEmail(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/007_username_auth.sql")
	if err != nil {
		t.Fatal(err)
	}
	statements := migrationStatements(string(body))
	if len(statements) != 4 {
		t.Fatalf("statement count = %d, want 4", len(statements))
	}
	joined := strings.Join(statements, "\n")
	if !strings.Contains(joined, "CHANGE COLUMN IF EXISTS email username") {
		t.Fatal("missing legacy email to username conversion")
	}
	if !strings.Contains(joined, "SUBSTRING_INDEX(username, '@', 1)") {
		t.Fatal("missing legacy email prefix migration")
	}
	if !strings.Contains(joined, "RENAME INDEX IF EXISTS uq_users_email TO uq_users_username") {
		t.Fatal("missing username index rename")
	}
}

func TestGlobalSettingsMigrationDefaults(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/008_global_settings.sql")
	if err != nil {
		t.Fatal(err)
	}
	statements := migrationStatements(string(body))
	if len(statements) != 2 {
		t.Fatalf("statement count = %d, want 2", len(statements))
	}
	if !strings.Contains(statements[1], "ON DUPLICATE KEY UPDATE setting_key=VALUES(setting_key)") {
		t.Fatal("global settings seed must not overwrite existing values")
	}
	for _, key := range []string{"raw_event_retention_days", "detail_retention_days", "aggregate_retention_days", "ip_fact_retention_days", "visitor_retention_days"} {
		if !strings.Contains(statements[1], key) {
			t.Fatalf("global settings seed missing %s", key)
		}
	}
	settings := domain.DefaultGlobalSettings()
	if settings.RawEventRetentionDays != 90 || settings.DetailRetentionDays != 180 || settings.AggregateRetentionDays != 0 || settings.IPFactRetentionDays != 30 || settings.VisitorRetentionDays != 0 {
		t.Fatalf("unexpected defaults: %+v", settings)
	}
}

func TestPageDimensionLabelKeepsPathKeyAndUsesTitle(t *testing.T) {
	body, err := os.ReadFile("../../dimensionfacts/facts.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		`if name == "page" && strings.TrimSpace(e.Title) != ""`,
		`label = strings.TrimSpace(e.Title)`,
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("page dimension label handling missing %q", want)
		}
	}
	body, err = os.ReadFile("ingest.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `label=IF(VALUES(label)='',label,VALUES(label))`) {
		t.Fatal("MariaDB dimension upsert must preserve non-empty labels")
	}
}

func TestFullPageURLMigrationWidensDimensionKey(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/009_full_page_urls.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "dimension_key VARBINARY(2048) NOT NULL") {
		t.Fatal("migration must widen dimension_key for full URLs")
	}
}

func TestIngestDimensionKeysUseAbsoluteURLs(t *testing.T) {
	body, err := os.ReadFile("../../dimensionfacts/facts.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		`case "host":`,
		`key = AbsoluteKey(key, e.URL)`,
		`key = StripQuery(key)`,
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("absolute URL ingest handling missing %q", want)
		}
	}
}

func TestFullURLBackfillMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/010_backfill_full_urls.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"d.dimension='page'",
		"d.dimension IN ('host','source_domain')",
		"d.dimension='source_path'",
		"CONCAT('http://'",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("full URL backfill missing %q", want)
		}
	}
}

func TestFactPathBackfillMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/012_backfill_fact_paths.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"s.entry_path",
		"s.exit_path",
		"p.path",
		"p.source_path",
		"c.page_path",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("fact path backfill missing %q", want)
		}
	}
}

func TestIPDetailsMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/013_ip_details.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS ip_address VARCHAR(45)",
		"CREATE TABLE IF NOT EXISTS ip_dimensions",
		"PRIMARY KEY (site_id, ip_address)",
		"idx_page_views_site_ip_address",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("IP details migration missing %q", want)
		}
	}
}

func TestVisitDetailCursorMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/014_visit_detail_cursor.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"ALTER TABLE sessions",
		"idx_sessions_site_last_seen",
		"(site_id, last_seen_at, id)",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("visit detail cursor migration missing %q", want)
		}
	}
}

func TestVisitDetailContextMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/018_visit_detail_context.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS user_agent VARCHAR(2048)",
		"idx_sessions_site_visitor_time",
		"first_source_type VARCHAR(32)",
		"first_source_domain VARCHAR(255)",
		"first_referrer VARCHAR(2048)",
		"ROW_NUMBER() OVER (PARTITION BY s.site_id,s.visitor_key",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("visit detail context migration missing %q", want)
		}
	}
}

func TestSiteDataClearMigrationRemovesSoftDelete(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/019_site_data_clear.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"analytics_epoch BIGINT UNSIGNED",
		"clearing_at DATETIME(3)",
		"CREATE TABLE IF NOT EXISTS site_data_clear_jobs",
		"DELETE FROM sites WHERE deleted_at IS NOT NULL",
		"DROP INDEX IF EXISTS idx_sites_deleted",
		"DROP COLUMN IF EXISTS deleted_at",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("site data clear migration missing %q", want)
		}
	}
}

func TestSchemaCleanupMigrationDropsRedundantObjects(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/020_schema_cleanup.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"DROP INDEX IF EXISTS idx_sessions_site_visitor",
		"DROP INDEX IF EXISTS idx_hourly_bucket",
		"DROP INDEX IF EXISTS idx_sites_domain",
		"DROP COLUMN IF EXISTS raw_event_retention_days",
		"DROP TABLE IF EXISTS click_facts",
		"DROP TABLE IF EXISTS conversion_facts",
		"DROP TABLE IF EXISTS conversion_definitions",
		"DROP TABLE IF EXISTS event_facts",
		"DROP TABLE IF EXISTS event_definitions",
		"DROP TABLE IF EXISTS report_bookmarks",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("schema cleanup migration missing %q", want)
		}
	}
}

func TestAdminLoginSuffixMigration(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/021_admin_login_suffix.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"INSERT INTO app_settings(setting_key,setting_value,updated_at)",
		"VALUES('admin_login_suffix','',UTC_TIMESTAMP(3))",
		"ON DUPLICATE KEY UPDATE setting_key=VALUES(setting_key)",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("admin login suffix migration missing %q", want)
		}
	}
	rollback, err := os.ReadFile("../../../scripts/rollback-021-admin-login-suffix.sql")
	if err != nil {
		t.Fatal(err)
	}
	rollbackSource := string(rollback)
	for _, want := range []string{
		"DELETE FROM app_settings WHERE setting_key='admin_login_suffix'",
		"DELETE FROM schema_migrations WHERE version='021_admin_login_suffix'",
	} {
		if !strings.Contains(rollbackSource, want) {
			t.Fatalf("admin login suffix rollback missing %q", want)
		}
	}
}

func TestRobotFactsStayOutsideFirstSeenAndIPDimensions(t *testing.T) {
	body, err := os.ReadFile("ingest.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"if e.IsRobot {",
		"applySpiderEvent(ctx, tx, e)",
		"if !e.IsRobot {",
		"INSERT INTO visitor_first_seen",
		"INSERT INTO ip_dimensions",
		"INSERT INTO spider_events",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("robot isolation missing %q", want)
		}
	}
	if strings.Count(source, "INSERT INTO ip_dimensions") != 1 {
		t.Fatal("IP dimensions must only be written from the real-traffic branch")
	}
}

func TestIPRetentionClearsAddressAndDimension(t *testing.T) {
	body, err := os.ReadFile("../../retention/service.go")
	if err != nil {
		t.Fatal(err)
	}
	scrub, err := os.ReadFile("sketch.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body) + string(scrub)
	for _, want := range []string{
		"SET ip_address=''",
		"DELETE FROM ip_dimensions",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("IP retention is missing %q", want)
		}
	}
}

func TestRobotPageLeaveDoesNotUpdateRealAggregates(t *testing.T) {
	body, err := os.ReadFile("ingest.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	if !strings.Contains(source, "p.left_at,p.is_robot") || !strings.Contains(source, "if !robot {") {
		t.Fatal("page leave aggregation must exclude robot page views")
	}
}

func TestDatabasePartitionMigrationKeepsGlobalIdentityKeys(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/027_database_partitioning.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"ALTER TABLE page_views",
		"ADD PRIMARY KEY (id,site_id)",
		"ALTER TABLE sessions",
		"ALTER TABLE spider_members",
		"PARTITION BY HASH(site_id) PARTITIONS 32",
		"PARTITION BY RANGE COLUMNS(bucket_date)",
		"PARTITION BY RANGE COLUMNS(bucket_hour)",
		"SUBPARTITION BY HASH(site_id) SUBPARTITIONS 4",
		"PARTITION pMAXVALUE VALUES LESS THAN (MAXVALUE)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("partition migration missing %q", want)
		}
	}
	if strings.Contains(text, "DROP PARTITION") {
		t.Fatal("partition migration must not drop retention data")
	}
}

func TestPartitionDimensionLookupIncludesExactMemberKeys(t *testing.T) {
	body, err := os.ReadFile("../../../migrations/028_dimension_identity_partition_index.sql")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"DROP INDEX IF EXISTS idx_dimension_identity_lookup",
		"(site_id,dimension,bucket_date,dimension_hash,kind)",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("partition lookup index migration missing %q", want)
		}
	}
}

func TestDailyPartitionMigrationConvergesAfterSchemaMigrations(t *testing.T) {
	migration, err := os.ReadFile("../../../migrations/029_daily_time_partitions.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(migration), "EnsureDailyPartitions") {
		t.Fatal("daily partition migration does not identify the post-migration convergence step")
	}
	body, err := os.ReadFile("migrate.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		"migrateFiles(ctx, db, migrations.Files)",
		"EnsureDailyPartitions(ctx, db, time.Now())",
		"ensure daily partitions",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("migration finalization missing %q", want)
		}
	}
}

func TestCapacityMigrationsSeparateBotsAndCompactDimensions(t *testing.T) {
	for _, tc := range []struct {
		file string
		want []string
	}{
		{"../../../migrations/030_spider_events.sql", []string{
			"CREATE TABLE IF NOT EXISTS spider_events",
			"path_hash BINARY(32)",
			"ip_hash VARBINARY(32)",
			"event_through_id",
			"DROP INDEX IF EXISTS idx_page_views_site_path",
			"DROP INDEX IF EXISTS idx_page_views_site_host",
			"DROP INDEX IF EXISTS idx_page_views_site_ip",
			"DROP INDEX IF EXISTS idx_sessions_site_ip",
		}},
		{"../../../migrations/031_dimension_daily_hash.sql", []string{
			"ADD COLUMN IF NOT EXISTS dimension_hash BINARY(32)",
			"UNHEX(SHA2(dimension_key,256))",
			"PRIMARY KEY (site_id,bucket_date,dimension,dimension_hash)",
			"idx_dimension_lookup (site_id,dimension,bucket_date,dimension_hash)",
		}},
		{"../../../migrations/032_metric_hll_days.sql", []string{
			"CREATE TABLE IF NOT EXISTS metric_hll_days",
			"CREATE TABLE IF NOT EXISTS ip_daily",
			"PRIMARY KEY (site_id,bucket_date,kind,scope)",
		}},
		{"../../../migrations/033_metric_hll_estimate.sql", []string{
			"ADD COLUMN IF NOT EXISTS estimate BIGINT UNSIGNED",
			"MODIFY COLUMN sketch MEDIUMBLOB NULL",
		}},
	} {
		body, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		source := string(body)
		for _, want := range tc.want {
			if !strings.Contains(source, want) {
				t.Fatalf("%s missing %q", tc.file, want)
			}
		}
	}
}

func TestInitialMonthlyTimePartitionsAreSkippedBeforeDailyConvergence(t *testing.T) {
	monthly := `ALTER TABLE daily_metrics
		PARTITION BY RANGE COLUMNS(bucket_date)
		SUBPARTITION BY HASH(site_id) SUBPARTITIONS 4 (
			PARTITION p202611 VALUES LESS THAN ('2026-12-01')
		)`
	if !supersededInitialTimePartition("027_database_partitioning", monthly) {
		t.Fatal("monthly time partition was not identified as superseded")
	}
	hash := `ALTER TABLE page_views PARTITION BY HASH(site_id) PARTITIONS 32`
	if supersededInitialTimePartition("027_database_partitioning", hash) {
		t.Fatal("site hash partition must remain in the initial migration")
	}
	if supersededInitialTimePartition("028_dimension_identity_partition_index", monthly) {
		t.Fatal("other migrations must not be filtered")
	}
}
