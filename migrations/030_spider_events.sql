-- 机器人只保存汇总所需的紧凑事实，不再写入宽页面明细和会话表。
CREATE TABLE IF NOT EXISTS spider_events (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id BIGINT UNSIGNED NOT NULL,
  event_id BINARY(32) NOT NULL,
  event_time DATETIME(3) NOT NULL,
  browser VARCHAR(64) NOT NULL,
  path_hash BINARY(32) NOT NULL,
  ip_hash VARBINARY(32) NOT NULL DEFAULT '',
  PRIMARY KEY (id,site_id),
  UNIQUE KEY uq_spider_events_event (site_id,event_id),
  KEY idx_spider_events_cursor (site_id,id),
  KEY idx_spider_events_retention (site_id,event_time)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
  PARTITION BY HASH(site_id) PARTITIONS 32;

-- 新旧事实使用独立游标，避免切换时把 spider_events.id 与历史 page_views.id 混用。
ALTER TABLE spider_rollup_state
  ADD COLUMN IF NOT EXISTS event_through_id BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER target_id,
  ADD COLUMN IF NOT EXISTS event_target_id BIGINT UNSIGNED NOT NULL DEFAULT 0 AFTER event_through_id;

-- 页面路径、主机和 IP 哈希索引没有当前查询入口；爬虫改读 spider_events 后旧游标索引也不再需要。
ALTER TABLE page_views
  DROP INDEX IF EXISTS idx_page_views_site_path,
  DROP INDEX IF EXISTS idx_page_views_site_host,
  DROP INDEX IF EXISTS idx_page_views_site_ip,
  DROP INDEX IF EXISTS idx_spider_cursor;

ALTER TABLE sessions
  DROP INDEX IF EXISTS idx_sessions_site_ip;
