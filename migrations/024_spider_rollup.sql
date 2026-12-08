CREATE TABLE IF NOT EXISTS spider_rollup_state (
  site_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  zone VARCHAR(64) NOT NULL,
  through_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  target_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  completed_at DATETIME(3) NULL,
  salt BINARY(32) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS spider_daily (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  browser VARCHAR(64) NOT NULL,
  crawls BIGINT UNSIGNED NOT NULL,
  first_at DATETIME(3) NOT NULL,
  last_at DATETIME(3) NOT NULL,
  PRIMARY KEY(site_id,bucket_date,browser)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS spider_members (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  site_id BIGINT UNSIGNED NOT NULL,
  kind TINYINT UNSIGNED NOT NULL,
  digest BINARY(32) NOT NULL,
  last_day DATE NOT NULL,
  UNIQUE KEY uq_spider_member(site_id,kind,digest),
  KEY idx_spider_member_expiry(site_id,kind,last_day)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS spider_words (
  site_id BIGINT UNSIGNED NOT NULL,
  kind TINYINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  browser VARCHAR(64) NOT NULL,
  word_no BIGINT UNSIGNED NOT NULL,
  mask BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY(site_id,kind,bucket_date,browser,word_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

ALTER TABLE page_views ADD INDEX IF NOT EXISTS idx_spider_cursor (site_id,is_robot,id), ALGORITHM=INPLACE, LOCK=NONE;
