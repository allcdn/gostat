-- 分区后精确成员核对必须同时命中日期、维度哈希和 kind，避免按整日身份范围回表。
ALTER TABLE dimension_identity_days
  DROP INDEX IF EXISTS idx_dimension_identity_lookup,
  ADD INDEX idx_dimension_identity_lookup
    (site_id,dimension,bucket_date,dimension_hash,kind);
