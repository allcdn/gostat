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
	body, err := os.ReadFile("ingest.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		`if dim == "page" && strings.TrimSpace(e.Title) != ""`,
		`label = strings.TrimSpace(e.Title)`,
		`label=IF(VALUES(label)='',label,VALUES(label))`,
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("page dimension label handling missing %q", want)
		}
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
	body, err := os.ReadFile("ingest.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	for _, want := range []string{
		`if dim == "page" || dim == "host" || dim == "source_domain" || dim == "source_path"`,
		`key = absoluteKey(key, e.URL)`,
		`key = stripQueryFromURL(e.Path)`,
		`key = absoluteKey(key, e.Referrer)`,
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
		"if !e.IsRobot {",
		"INSERT INTO visitor_first_seen",
		"INSERT INTO ip_dimensions",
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
