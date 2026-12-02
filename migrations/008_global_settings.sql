CREATE TABLE IF NOT EXISTS app_settings (
  setting_key VARCHAR(64) NOT NULL,
  setting_value TEXT NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (setting_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT INTO app_settings(setting_key,setting_value,updated_at)
VALUES
  ('raw_event_retention_days','90',UTC_TIMESTAMP(3)),
  ('detail_retention_days','180',UTC_TIMESTAMP(3)),
  ('aggregate_retention_days','0',UTC_TIMESTAMP(3)),
  ('ip_fact_retention_days','30',UTC_TIMESTAMP(3)),
  ('visitor_retention_days','0',UTC_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE setting_key=VALUES(setting_key);
