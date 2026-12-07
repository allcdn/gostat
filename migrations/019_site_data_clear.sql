ALTER TABLE sites
  ADD COLUMN IF NOT EXISTS analytics_epoch BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER visitor_retention_days,
  ADD COLUMN IF NOT EXISTS clearing_at DATETIME(3) NULL AFTER analytics_epoch;

CREATE TABLE IF NOT EXISTS site_data_clear_jobs (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  requested_by BIGINT UNSIGNED NOT NULL,
  status VARCHAR(16) NOT NULL,
  deleted_rows BIGINT UNSIGNED NOT NULL DEFAULT 0,
  attempt_count INT UNSIGNED NOT NULL DEFAULT 1,
  error_text TEXT NULL,
  created_at DATETIME(3) NOT NULL,
  started_at DATETIME(3) NULL,
  finished_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  KEY idx_site_clear_jobs_site (site_id, id),
  KEY idx_site_clear_jobs_status (status, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

DELETE FROM metric_identity_days WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM metric_identity_hours WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM dimension_identity_days WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM page_leave_events WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM visitor_first_seen WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM ip_sketches WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM daily_metrics WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM hourly_metrics WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM dimension_daily WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM event_facts WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM conversion_facts WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM click_facts WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM ip_dimensions WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM page_views WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM sessions WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM event_definitions WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM conversion_definitions WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM report_bookmarks WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM retention_runs WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM site_data_clear_jobs WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM site_members WHERE site_id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL);
DELETE FROM sites WHERE deleted_at IS NOT NULL;

ALTER TABLE sites
  DROP INDEX IF EXISTS idx_sites_deleted,
  DROP COLUMN IF EXISTS deleted_at;
