-- 完整 URL 和长路径继续用于展示，但不再进入主键和二级索引。
ALTER TABLE dimension_daily
  ADD COLUMN IF NOT EXISTS dimension_hash BINARY(32) NULL AFTER dimension;

UPDATE dimension_daily
SET dimension_hash=UNHEX(SHA2(dimension_key,256))
WHERE dimension_hash IS NULL;

ALTER TABLE dimension_daily
  MODIFY dimension_hash BINARY(32) NOT NULL,
  DROP PRIMARY KEY,
  ADD PRIMARY KEY (site_id,bucket_date,dimension,dimension_hash),
  DROP INDEX IF EXISTS idx_dimension_lookup,
  ADD INDEX idx_dimension_lookup (site_id,dimension,bucket_date,dimension_hash);
