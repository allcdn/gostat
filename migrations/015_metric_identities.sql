CREATE TABLE IF NOT EXISTS metric_identity_days (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  kind CHAR(1) NOT NULL,
  identity_key CHAR(64) NOT NULL,
  first_page_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (site_id,bucket_date,kind,identity_key),
  KEY idx_identity_day_expiry (site_id,kind,bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_general_ci;

CREATE TABLE IF NOT EXISTS metric_identity_hours (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  bucket_hour DATETIME NOT NULL,
  kind CHAR(1) NOT NULL,
  identity_key CHAR(64) NOT NULL,
  first_page_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (site_id,bucket_date,bucket_hour,kind,identity_key),
  KEY idx_identity_hour_expiry (site_id,kind,bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_general_ci;

CREATE TABLE IF NOT EXISTS dimension_identity_days (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  dimension VARCHAR(32) NOT NULL,
  dimension_hash BINARY(32) NOT NULL,
  kind CHAR(1) NOT NULL,
  identity_key CHAR(64) NOT NULL,
  first_page_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (site_id,bucket_date,dimension,dimension_hash,kind,identity_key),
  KEY idx_dimension_identity_lookup (site_id,dimension,bucket_date),
  KEY idx_dimension_identity_expiry (site_id,kind,bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_general_ci;

CREATE INDEX IF NOT EXISTS idx_page_leave_retention ON page_leave_events(site_id,received_at);
CREATE INDEX IF NOT EXISTS idx_ip_dimension_retention ON ip_dimensions(site_id,updated_at);
