ALTER TABLE page_views
  ADD COLUMN IF NOT EXISTS ip_address VARCHAR(45) NOT NULL DEFAULT '' AFTER ip_hash,
  ADD KEY IF NOT EXISTS idx_page_views_site_ip_address (site_id, ip_address, event_time);

CREATE TABLE IF NOT EXISTS ip_dimensions (
  site_id BIGINT UNSIGNED NOT NULL,
  ip_address VARCHAR(45) NOT NULL,
  country VARCHAR(128) NOT NULL DEFAULT '',
  region VARCHAR(128) NOT NULL DEFAULT '',
  city VARCHAR(128) NOT NULL DEFAULT '',
  isp VARCHAR(128) NOT NULL DEFAULT '',
  ip_version TINYINT UNSIGNED NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id, ip_address),
  KEY idx_ip_dimensions_site_region (site_id, country, region, city)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
