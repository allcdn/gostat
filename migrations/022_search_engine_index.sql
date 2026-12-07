CREATE INDEX IF NOT EXISTS idx_page_views_site_search_engine
ON page_views(site_id, search_engine, event_time);
