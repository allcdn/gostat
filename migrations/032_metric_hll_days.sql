-- 跨日唯一数使用每日 HLL 快照，避免在 MariaDB 保存逐访客身份事实。
CREATE TABLE IF NOT EXISTS metric_hll_days (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  kind CHAR(1) NOT NULL,
  scope VARCHAR(191) NOT NULL,
  precision_bits TINYINT UNSIGNED NOT NULL,
  sketch MEDIUMBLOB NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id,bucket_date,kind,scope),
  KEY idx_metric_hll_lookup (site_id,kind,scope,bucket_date)
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_general_ci;

CREATE TABLE IF NOT EXISTS ip_daily (
  site_id BIGINT UNSIGNED NOT NULL,
  bucket_date DATE NOT NULL,
  ip_address VARCHAR(45) NOT NULL,
  country VARCHAR(128) NOT NULL DEFAULT '',
  region VARCHAR(128) NOT NULL DEFAULT '',
  city VARCHAR(128) NOT NULL DEFAULT '',
  isp VARCHAR(128) NOT NULL DEFAULT '',
  pv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  uv BIGINT UNSIGNED NOT NULL DEFAULT 0,
  visits BIGINT UNSIGNED NOT NULL DEFAULT 0,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (site_id,bucket_date,ip_address),
  KEY idx_ip_daily_rank (site_id,bucket_date,pv)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
