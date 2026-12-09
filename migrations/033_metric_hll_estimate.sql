-- Redis 原生 HLL 编码与 Go HLL 库不兼容，MariaDB 只保存每日估算值；
-- 跨日查询优先从 Redis 合并，历史窗口再回落到每日估算上界。
ALTER TABLE metric_hll_days
  ADD COLUMN IF NOT EXISTS estimate BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER precision_bits,
  MODIFY COLUMN sketch MEDIUMBLOB NULL;
