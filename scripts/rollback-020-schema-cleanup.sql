-- 仅恢复已删除的空表、字段和索引，不恢复历史数据。
-- 执行前先回滚应用代码，并在备份或维护窗口内运行。

CREATE TABLE IF NOT EXISTS event_definitions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  event_key VARCHAR(120) NOT NULL,
  event_name VARCHAR(160) NOT NULL,
  category VARCHAR(64) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_event_definition (site_id, event_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS event_facts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  event_id CHAR(64) NOT NULL,
  event_key VARCHAR(120) NOT NULL,
  event_name VARCHAR(160) NOT NULL,
  event_time DATETIME(3) NOT NULL,
  visitor_key CHAR(64) NOT NULL,
  session_key CHAR(64) NOT NULL,
  page_path VARCHAR(2048) NOT NULL DEFAULT '',
  properties_json LONGTEXT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_event_fact (site_id, event_id),
  KEY idx_event_fact_site_time (site_id, event_time),
  KEY idx_event_fact_key_time (site_id, event_key, event_time)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS conversion_definitions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  conversion_key VARCHAR(120) NOT NULL,
  conversion_name VARCHAR(160) NOT NULL,
  steps_json LONGTEXT NOT NULL,
  enabled TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_conversion_definition (site_id, conversion_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS conversion_facts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  conversion_key VARCHAR(120) NOT NULL,
  visitor_key CHAR(64) NOT NULL,
  session_key CHAR(64) NOT NULL,
  completed_at DATETIME(3) NOT NULL,
  step_count INT UNSIGNED NOT NULL DEFAULT 1,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_conversion_fact_site_time (site_id, completed_at),
  KEY idx_conversion_fact_key_time (site_id, conversion_key, completed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS click_facts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  event_id CHAR(64) NOT NULL,
  page_path VARCHAR(2048) NOT NULL,
  x_percent DECIMAL(6,3) NOT NULL,
  y_percent DECIMAL(6,3) NOT NULL,
  viewport_width INT UNSIGNED NOT NULL,
  viewport_height INT UNSIGNED NOT NULL,
  target_selector VARCHAR(512) NOT NULL DEFAULT '',
  clicked_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_click_event (site_id, event_id),
  KEY idx_click_site_path_time (site_id, page_path(191), clicked_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS report_bookmarks (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id BIGINT UNSIGNED NOT NULL,
  site_id BIGINT UNSIGNED NOT NULL,
  report_type VARCHAR(64) NOT NULL,
  filters_json LONGTEXT NOT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_report_bookmarks_user (user_id, site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

ALTER TABLE sites
  ADD COLUMN IF NOT EXISTS raw_event_retention_days INT UNSIGNED NOT NULL DEFAULT 90 AFTER public_key,
  ADD COLUMN IF NOT EXISTS detail_retention_days INT UNSIGNED NOT NULL DEFAULT 180 AFTER raw_event_retention_days,
  ADD COLUMN IF NOT EXISTS aggregate_retention_days INT UNSIGNED NOT NULL DEFAULT 0 AFTER detail_retention_days,
  ADD COLUMN IF NOT EXISTS ip_fact_retention_days INT UNSIGNED NOT NULL DEFAULT 30 AFTER aggregate_retention_days,
  ADD COLUMN IF NOT EXISTS visitor_retention_days INT UNSIGNED NOT NULL DEFAULT 0 AFTER ip_fact_retention_days,
  ADD KEY IF NOT EXISTS idx_sites_domain (domain);

ALTER TABLE sessions ADD KEY IF NOT EXISTS idx_sessions_site_visitor (site_id, visitor_key);
ALTER TABLE hourly_metrics ADD KEY IF NOT EXISTS idx_hourly_bucket (bucket_hour);
