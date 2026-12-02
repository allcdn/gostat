ALTER TABLE users
  CHANGE COLUMN IF EXISTS email username VARCHAR(64) NOT NULL;

UPDATE users
SET username = SUBSTRING_INDEX(username, '@', 1)
WHERE username LIKE '%@%';

ALTER TABLE users
  RENAME INDEX IF EXISTS uq_users_email TO uq_users_username;

UPDATE users
SET username='gostat'
WHERE id=(SELECT id FROM (SELECT MIN(id) AS id FROM users) AS first_user)
  AND username IN ('admin', 'gostat');
