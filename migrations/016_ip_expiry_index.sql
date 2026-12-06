ALTER TABLE page_views
  ADD COLUMN IF NOT EXISTS has_ip_fact TINYINT(1) AS (ip_hash<>'' OR ip_address<>'') VIRTUAL,
  ADD INDEX IF NOT EXISTS idx_page_ip_expiry (site_id,has_ip_fact,event_time);
