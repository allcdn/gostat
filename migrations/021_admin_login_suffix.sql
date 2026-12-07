INSERT INTO app_settings(setting_key,setting_value,updated_at)
VALUES('admin_login_suffix','',UTC_TIMESTAMP(3))
ON DUPLICATE KEY UPDATE setting_key=VALUES(setting_key);
