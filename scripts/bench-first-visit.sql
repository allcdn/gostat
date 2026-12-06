-- 使用 MariaDB 客户端在已完成迁移的隔离测试库中运行。
-- 连接关闭后，两个临时表都会自动删除。
CREATE TEMPORARY TABLE bench_views LIKE page_views;
CREATE TEMPORARY TABLE bench_first LIKE visitor_first_seen;
INSERT INTO bench_views(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,source_type,ip_hash,ip_version)
SELECT 1,seq,seq,seq,MOD(seq,10000),'2026-11-01','https://example.test/','example.test','direct',MOD(seq,2000),4
FROM seq_1_to_50000;
INSERT INTO bench_first(site_id,visitor_key,first_valid_at,first_bucket)
SELECT 1,MOD(seq,10000),'2026-11-01','2026-11-01' FROM seq_1_to_10000;
ANALYZE TABLE bench_views,bench_first;
SELECT COUNT(*) FROM bench_views WHERE site_id=1 AND visitor_key='5000';
SELECT first_bucket FROM bench_first WHERE site_id=1 AND visitor_key='5000';
ANALYZE FORMAT=JSON SELECT COUNT(*) FROM bench_views WHERE site_id=1 AND visitor_key='5000';
ANALYZE FORMAT=JSON SELECT first_bucket FROM bench_first WHERE site_id=1 AND visitor_key='5000';
