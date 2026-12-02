ALTER TABLE sessions
  ADD KEY IF NOT EXISTS idx_sessions_site_last_seen (site_id, last_seen_at, id);
