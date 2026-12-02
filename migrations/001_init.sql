CREATE TABLE IF NOT EXISTS users (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  username VARCHAR(64) NOT NULL,
  name VARCHAR(120) NOT NULL,
  password_hash VARBINARY(255) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_username (username)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS sites (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  name VARCHAR(120) NOT NULL,
  domain VARCHAR(255) NOT NULL,
  timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
  public_key CHAR(32) NOT NULL,
  raw_event_retention_days INT UNSIGNED NOT NULL DEFAULT 90,
  detail_retention_days INT UNSIGNED NOT NULL DEFAULT 180,
  aggregate_retention_days INT UNSIGNED NOT NULL DEFAULT 0,
  ip_fact_retention_days INT UNSIGNED NOT NULL DEFAULT 30,
  visitor_retention_days INT UNSIGNED NOT NULL DEFAULT 0,
  created_at DATETIME(3) NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_sites_public_key (public_key),
  KEY idx_sites_domain (domain)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS site_members (
  site_id BIGINT UNSIGNED NOT NULL,
  user_id BIGINT UNSIGNED NOT NULL,
  role VARCHAR(24) NOT NULL DEFAULT 'owner',
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, user_id),
  KEY idx_site_members_user (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS sessions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  session_key CHAR(64) NOT NULL,
  visitor_key CHAR(64) NOT NULL,
  started_at DATETIME(3) NOT NULL,
  last_seen_at DATETIME(3) NOT NULL,
  ended_at DATETIME(3) NULL,
  entry_path VARCHAR(2048) NOT NULL,
  exit_path VARCHAR(2048) NULL,
  page_views INT UNSIGNED NOT NULL DEFAULT 0,
  duration_ms BIGINT UNSIGNED NOT NULL DEFAULT 0,
  scroll_depth TINYINT UNSIGNED NOT NULL DEFAULT 0,
  is_bounce TINYINT(1) NOT NULL DEFAULT 0,
  is_robot TINYINT(1) NOT NULL DEFAULT 0,
  ip_hash CHAR(64) NOT NULL,
  ip_version TINYINT UNSIGNED NOT NULL,
  source_type VARCHAR(32) NOT NULL,
  source_domain VARCHAR(255) NOT NULL DEFAULT '',
  device VARCHAR(32) NOT NULL DEFAULT '',
  os VARCHAR(64) NOT NULL DEFAULT '',
  browser VARCHAR(64) NOT NULL DEFAULT '',
  country VARCHAR(128) NOT NULL DEFAULT '',
  region VARCHAR(128) NOT NULL DEFAULT '',
  city VARCHAR(128) NOT NULL DEFAULT '',
  isp VARCHAR(128) NOT NULL DEFAULT '',
  host VARCHAR(255) NOT NULL DEFAULT '',
  entry_source_type VARCHAR(32) NOT NULL DEFAULT '',
  entry_source_domain VARCHAR(255) NOT NULL DEFAULT '',
  entry_search_keyword VARCHAR(255) NOT NULL DEFAULT '',
  entry_referrer VARCHAR(2048) NOT NULL DEFAULT '',
  PRIMARY KEY (id),
  UNIQUE KEY uq_sessions_key (site_id, session_key),
  KEY idx_sessions_site_time (site_id, started_at),
  KEY idx_sessions_site_last_seen (site_id, last_seen_at, id),
  KEY idx_sessions_site_visitor (site_id, visitor_key),
  KEY idx_sessions_site_ip (site_id, ip_hash, started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS page_views (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  event_id CHAR(64) NOT NULL,
  page_view_id CHAR(64) NOT NULL,
  session_id BIGINT UNSIGNED NOT NULL,
  visitor_key CHAR(64) NOT NULL,
  event_time DATETIME(3) NOT NULL,
  path VARCHAR(2048) NOT NULL,
  host VARCHAR(255) NOT NULL,
  title VARCHAR(512) NOT NULL DEFAULT '',
  referrer VARCHAR(2048) NOT NULL DEFAULT '',
  source_type VARCHAR(32) NOT NULL,
  source_domain VARCHAR(255) NOT NULL DEFAULT '',
  source_path VARCHAR(2048) NOT NULL DEFAULT '',
  search_engine VARCHAR(64) NOT NULL DEFAULT '',
  search_keyword VARCHAR(255) NOT NULL DEFAULT '',
  device VARCHAR(32) NOT NULL DEFAULT '',
  os VARCHAR(64) NOT NULL DEFAULT '',
  browser VARCHAR(64) NOT NULL DEFAULT '',
  screen VARCHAR(32) NOT NULL DEFAULT '',
  language VARCHAR(64) NOT NULL DEFAULT '',
  ip_hash CHAR(64) NOT NULL,
  ip_version TINYINT UNSIGNED NOT NULL,
  country VARCHAR(128) NOT NULL DEFAULT '',
  region VARCHAR(128) NOT NULL DEFAULT '',
  city VARCHAR(128) NOT NULL DEFAULT '',
  district VARCHAR(128) NOT NULL DEFAULT '',
  isp VARCHAR(128) NOT NULL DEFAULT '',
  geo_status VARCHAR(32) NOT NULL DEFAULT 'unknown',
  duration_ms BIGINT UNSIGNED NOT NULL DEFAULT 0,
  scroll_depth TINYINT UNSIGNED NOT NULL DEFAULT 0,
  is_robot TINYINT(1) NOT NULL DEFAULT 0,
  left_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_page_views_event (site_id, event_id),
  UNIQUE KEY uq_page_views_view (site_id, page_view_id),
  KEY idx_page_views_site_time (site_id, event_time),
  KEY idx_page_views_site_path (site_id, path(191), event_time),
  KEY idx_page_views_site_host (site_id, host, event_time),
  KEY idx_page_views_site_ip (site_id, ip_hash, event_time),
  KEY idx_page_views_site_session (site_id, session_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS page_leave_events (
  site_id BIGINT UNSIGNED NOT NULL,
  page_view_id CHAR(64) NOT NULL,
  event_id CHAR(64) NOT NULL,
  duration_ms BIGINT UNSIGNED NOT NULL,
  scroll_depth TINYINT UNSIGNED NOT NULL DEFAULT 0,
  received_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, page_view_id),
  UNIQUE KEY uq_page_leave_event (site_id, event_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS visitor_first_seen (
  site_id BIGINT UNSIGNED NOT NULL,
  visitor_key CHAR(64) NOT NULL,
  first_valid_at DATETIME(3) NOT NULL,
  first_bucket DATE NOT NULL,
  version INT UNSIGNED NOT NULL DEFAULT 1,
  PRIMARY KEY (site_id, visitor_key),
  KEY idx_first_seen_site_time (site_id, first_valid_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS ip_sketches (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  algorithm VARCHAR(32) NOT NULL,
  precision_bits TINYINT UNSIGNED NOT NULL,
  secret_version INT UNSIGNED NOT NULL,
  sketch LONGBLOB NOT NULL,
  coverage_start DATE NOT NULL,
  coverage_end DATE NOT NULL,
  acked_through DATE NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, bucket_date),
  KEY idx_ip_sketch_coverage (site_id, coverage_end)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS daily_metrics (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  pv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  uv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ip BIGINT UNSIGNED NOT NULL DEFAULT 0,
  visits BIGINT UNSIGNED NOT NULL DEFAULT 0,
  new_visitors BIGINT UNSIGNED NOT NULL DEFAULT 0,
  old_visitors BIGINT UNSIGNED NOT NULL DEFAULT 0,
  total_duration_ms BIGINT UNSIGNED NOT NULL DEFAULT 0,
  sessions_closed BIGINT UNSIGNED NOT NULL DEFAULT 0,
  pv_depth_total BIGINT UNSIGNED NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS hourly_metrics (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_hour DATETIME NOT NULL,
  pv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  uv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ip BIGINT UNSIGNED NOT NULL DEFAULT 0,
  visits BIGINT UNSIGNED NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, bucket_hour),
  KEY idx_hourly_bucket (bucket_hour)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS dimension_daily (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  dimension VARCHAR(32) NOT NULL,
  dimension_key VARCHAR(255) NOT NULL,
  label VARCHAR(512) NOT NULL,
  pv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  uv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  ip BIGINT UNSIGNED NOT NULL DEFAULT 0,
  visits BIGINT UNSIGNED NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, bucket_date, dimension, dimension_key),
  KEY idx_dimension_lookup (site_id, dimension, bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS retention_runs (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  category VARCHAR(32) NOT NULL,
  cutoff DATETIME(3) NOT NULL,
  deleted_rows BIGINT UNSIGNED NOT NULL DEFAULT 0,
  status VARCHAR(24) NOT NULL,
  error_text TEXT NULL,
  started_at DATETIME(3) NOT NULL,
  finished_at DATETIME(3) NULL,
  PRIMARY KEY (id),
  KEY idx_retention_site_time (site_id, started_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS auth_sessions (
  id CHAR(64) NOT NULL,
  user_id BIGINT UNSIGNED NOT NULL,
  expires_at DATETIME(3) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_auth_sessions_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

