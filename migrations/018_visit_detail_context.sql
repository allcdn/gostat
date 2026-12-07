ALTER TABLE sessions
  ADD COLUMN IF NOT EXISTS user_agent VARCHAR(2048) NOT NULL DEFAULT '' AFTER browser,
  ADD KEY IF NOT EXISTS idx_sessions_site_visitor_time (site_id, visitor_key, started_at, id);

ALTER TABLE visitor_first_seen
  ADD COLUMN IF NOT EXISTS first_source_type VARCHAR(32) NOT NULL DEFAULT '' AFTER first_bucket,
  ADD COLUMN IF NOT EXISTS first_source_domain VARCHAR(255) NOT NULL DEFAULT '' AFTER first_source_type,
  ADD COLUMN IF NOT EXISTS first_referrer VARCHAR(2048) NOT NULL DEFAULT '' AFTER first_source_domain;

UPDATE visitor_first_seen f
JOIN (
  SELECT site_id,visitor_key,entry_source_type,entry_source_domain,entry_referrer
  FROM (
    SELECT s.site_id,s.visitor_key,s.entry_source_type,s.entry_source_domain,s.entry_referrer,
      ROW_NUMBER() OVER (PARTITION BY s.site_id,s.visitor_key ORDER BY s.started_at,s.id) AS session_row_number
    FROM sessions s
    WHERE s.is_robot=0
  ) ranked_sessions
  WHERE session_row_number=1
) first_session ON first_session.site_id=f.site_id AND first_session.visitor_key=f.visitor_key
SET f.first_source_type=first_session.entry_source_type,
  f.first_source_domain=first_session.entry_source_domain,
  f.first_referrer=first_session.entry_referrer
WHERE f.first_source_type='' AND f.first_source_domain='' AND f.first_referrer='';
