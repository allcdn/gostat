-- 每站最多保存一个自然日。旧站由后台按主键分批核对，迁移不读取任何存量身份。
CREATE TABLE IF NOT EXISTS site_metric_identity_coverage (
  site_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  bucket_date DATE NULL,
  members BIGINT UNSIGNED NOT NULL DEFAULT 0,
  complete TINYINT(1) NOT NULL DEFAULT 0,
  cursor_hour DATETIME NULL,
  cursor_kind CHAR(1) NULL,
  cursor_key CHAR(64) NULL,
  CONSTRAINT fk_site_metric_coverage_site FOREIGN KEY (site_id) REFERENCES sites(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=ascii COLLATE=ascii_general_ci;

-- 即使还没有日基线，事实变动也和后台争用同一个站点主键，不能漏掉跨越首批的事务。
-- 已核对的是倒序游标及其右侧。未扫区域由后续批次计入。
CREATE TRIGGER IF NOT EXISTS site_metric_member_insert
AFTER INSERT ON metric_identity_hours FOR EACH ROW
  INSERT INTO site_metric_identity_coverage(site_id) VALUES(NEW.site_id)
  ON DUPLICATE KEY UPDATE members=members+IF(bucket_date=NEW.bucket_date AND (complete OR
    (cursor_key IS NOT NULL AND (NEW.bucket_hour,NEW.kind,NEW.identity_key)>=(cursor_hour,cursor_kind,cursor_key))),1,0);

-- 网站物理删除后仍需分批删除旧事实，此时不得重建进度行。
-- 若游标本身被删除，也擦除副本。下一批从头核对，不发布这段未完成的计数。
CREATE TRIGGER IF NOT EXISTS site_metric_member_delete
AFTER DELETE ON metric_identity_hours FOR EACH ROW
  INSERT INTO site_metric_identity_coverage(site_id)
  SELECT id FROM sites WHERE id=OLD.site_id
  ON DUPLICATE KEY UPDATE
    members=members-IF(bucket_date=OLD.bucket_date AND (complete OR
      (cursor_key IS NOT NULL AND (OLD.bucket_hour,OLD.kind,OLD.identity_key)>=(cursor_hour,cursor_kind,cursor_key))),1,0),
    cursor_key=IF(bucket_date=OLD.bucket_date AND
      (OLD.bucket_hour,OLD.kind,OLD.identity_key)=(cursor_hour,cursor_kind,cursor_key),NULL,cursor_key);

-- 普通幂等写没有改主键，不访问进度行。非常规主键迁移只撤销受影响的基线。
CREATE TRIGGER IF NOT EXISTS site_metric_member_move
AFTER UPDATE ON metric_identity_hours FOR EACH ROW
  INSERT INTO site_metric_identity_coverage(site_id)
  SELECT id FROM sites WHERE id IN (OLD.site_id,NEW.site_id) AND
    (OLD.site_id,OLD.bucket_date,OLD.bucket_hour,OLD.kind,OLD.identity_key)<>
    (NEW.site_id,NEW.bucket_date,NEW.bucket_hour,NEW.kind,NEW.identity_key) ORDER BY id
  ON DUPLICATE KEY UPDATE complete=0,members=0,cursor_hour=NULL,cursor_kind=NULL,cursor_key=NULL;
