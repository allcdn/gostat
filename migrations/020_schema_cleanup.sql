ALTER TABLE sessions
  DROP INDEX IF EXISTS idx_sessions_site_visitor;

ALTER TABLE hourly_metrics
  DROP INDEX IF EXISTS idx_hourly_bucket;

ALTER TABLE sites
  DROP INDEX IF EXISTS idx_sites_domain,
  DROP COLUMN IF EXISTS raw_event_retention_days,
  DROP COLUMN IF EXISTS detail_retention_days,
  DROP COLUMN IF EXISTS aggregate_retention_days,
  DROP COLUMN IF EXISTS ip_fact_retention_days,
  DROP COLUMN IF EXISTS visitor_retention_days;

DROP TABLE IF EXISTS click_facts;
DROP TABLE IF EXISTS conversion_facts;
DROP TABLE IF EXISTS conversion_definitions;
DROP TABLE IF EXISTS event_facts;
DROP TABLE IF EXISTS event_definitions;
DROP TABLE IF EXISTS report_bookmarks;
