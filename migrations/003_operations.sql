ALTER TABLE sites ADD COLUMN IF NOT EXISTS deleted_at DATETIME(3) NULL AFTER visitor_retention_days;
CREATE INDEX IF NOT EXISTS idx_sites_deleted ON sites (deleted_at);
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at DATETIME(3) NULL AFTER password_hash;

