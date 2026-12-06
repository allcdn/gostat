-- 在目标部署数据库的 MariaDB 客户端中，先将
-- @gostat_admin_id 设置为已核实的 users.id，再 SOURCE 此文件。
-- 主键约束只允许首次绑定成功，并可处理并发执行。
INSERT INTO app_settings (setting_key, setting_value, updated_at)
SELECT 'deployment_admin_user_id', CAST(id AS CHAR), UTC_TIMESTAMP(3)
FROM users
WHERE id = @gostat_admin_id
  AND NOT EXISTS (SELECT 1 FROM app_settings WHERE setting_key = 'deployment_admin_user_id');
