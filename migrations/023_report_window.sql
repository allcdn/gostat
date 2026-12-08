CREATE INDEX IF NOT EXISTS idx_page_report_window
ON page_views(site_id,is_robot,event_time,ip_address,visitor_key);

ALTER TABLE sessions
  ADD COLUMN IF NOT EXISTS report_entry_kind TINYINT
    AS (CASE WHEN is_robot<>0 THEN 2 WHEN entry_source_type='search' AND entry_search_keyword<>'' THEN 1 ELSE 0 END) VIRTUAL,
  ADD INDEX IF NOT EXISTS idx_session_entry_window (site_id,report_entry_kind,started_at,id,visitor_key);
