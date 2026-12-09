package mariadb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/domain"
)

type Store struct {
	db *sql.DB
}

type IngestEvent struct {
	SiteID         int64
	AnalyticsEpoch uint64
	Timezone       string
	EventID        string
	PageViewID     string
	EventName      string
	Time           time.Time
	URL            string
	Path           string
	Host           string
	Title          string
	Referrer       string
	SourceType     string
	SourceDomain   string
	SourcePath     string
	SearchEngine   string
	SearchKeyword  string
	Device         string
	OS             string
	Browser        string
	UserAgent      string
	Screen         string
	Language       string
	IPHash         string
	IPAddress      string
	IPVersion      int
	Country        string
	Region         string
	City           string
	District       string
	ISP            string
	GeoStatus      string
	DurationMS     int64
	ScrollDepth    int
	IsRobot        bool
	VisitorKey     string
	SessionKey     string
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mariadb: %w", err)
	}
	db.SetMaxOpenConns(40)
	db.SetMaxIdleConns(20)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping mariadb: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) DB() *sql.DB  { return s.db }

func (s *Store) BootstrapAdmin(ctx context.Context, username, password, name string) error {
	return s.bootstrapFirstAdmin(ctx, username, password, name, "示例网站", "localhost")
}

func (s *Store) BootstrapDemoAdmin(ctx context.Context, username, password string) error {
	return s.bootstrapFirstAdmin(ctx, username, password, "测试管理员", "测试站点[demo]", "demo.gostat.local")
}

func (s *Store) bootstrapFirstAdmin(ctx context.Context, username, password, name, siteName, siteDomain string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 此单例在迁移 008 后即存在，即使尚未创建任何用户也是如此。
	// 建立事务读取快照前，先对该行加锁。
	var lock string
	if err := tx.QueryRowContext(ctx, `SELECT setting_value FROM app_settings WHERE setting_key='raw_event_retention_days' FOR UPDATE`).Scan(&lock); err != nil {
		return fmt.Errorf("lock admin bootstrap: %w", err)
	}
	var initialized bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users) OR EXISTS(SELECT 1 FROM app_settings WHERE setting_key='deployment_admin_user_id')`).Scan(&initialized); err != nil {
		return fmt.Errorf("check admin bootstrap: %w", err)
	}
	if initialized {
		return nil
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" || len(password) > 72 {
		return errors.New("initial admin requires a username and a nonempty password of at most 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}
	key, err := randomHex(16)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at) VALUES(?,?,?,?,?)`, username, name, hash, now, now)
	if err != nil {
		return fmt.Errorf("insert admin: %w", err)
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES(?,?,?,?,?,?)`, siteName, siteDomain, "Asia/Shanghai", key, now, now)
	if err != nil {
		return fmt.Errorf("insert demo site: %w", err)
	}
	siteID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(?,?,'owner',?)`, siteID, userID, now); err != nil {
		return fmt.Errorf("insert demo membership: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at) VALUES('deployment_admin_user_id',?,?)`, userID, now); err != nil {
		return fmt.Errorf("record deployment admin: %w", err)
	}
	return tx.Commit()
}

func (s *Store) IsDeploymentAdmin(ctx context.Context, userID int64) (bool, error) {
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_settings WHERE setting_key='deployment_admin_user_id' AND setting_value=?)`, strconv.FormatInt(userID, 10)).Scan(&allowed)
	return allowed, err
}

func (s *Store) FindUser(ctx context.Context, username string) (domain.User, []byte, error) {
	var u domain.User
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,username,name,password_hash,created_at FROM users WHERE username=?`, username).Scan(&u.ID, &u.Username, &u.Name, &hash, &u.CreatedAt)
	return u, hash, err
}

func (s *Store) FindUserByID(ctx context.Context, userID int64) (domain.User, []byte, error) {
	var u domain.User
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,username,name,password_hash,created_at FROM users WHERE id=?`, userID).Scan(&u.ID, &u.Username, &u.Name, &hash, &u.CreatedAt)
	return u, hash, err
}

func (s *Store) CreateAuthSession(ctx context.Context, userID int64, verifiedHash []byte) (string, error) {
	key, err := randomHex(32)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	// 将会话签发与密码轮换串行化，包括在密码修改前刚完成 bcrypt 校验的登录请求。
	result, err := s.db.ExecContext(ctx, `INSERT INTO auth_sessions(id,user_id,expires_at,created_at)
		SELECT ?,id,?,? FROM users WHERE id=? AND password_hash=? LOCK IN SHARE MODE`, key, now.Add(7*24*time.Hour), now, userID, verifiedHash)
	if err != nil {
		return "", err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		if err != nil {
			return "", err
		}
		return "", sql.ErrNoRows
	}
	return key, nil
}

func (s *Store) UserBySession(ctx context.Context, key string) (domain.User, error) {
	var u domain.User
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,u.name,u.created_at FROM auth_sessions a JOIN users u ON u.id=a.user_id WHERE a.id=? AND a.expires_at>UTC_TIMESTAMP(3)`, key).Scan(&u.ID, &u.Username, &u.Name, &u.CreatedAt)
	return u, err
}

func (s *Store) DeleteAuthSession(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE id=?`, key)
	return err
}

type MemberSite struct {
	domain.Site
	CanManage bool `json:"can_manage"`
}

var ErrSiteOwnerRequired = errors.New("site owner required")

const memberSiteSelect = `SELECT s.id,s.name,s.domain,s.timezone,s.public_key,s.analytics_epoch,s.clearing_at,s.created_at,s.updated_at,m.role='owner'
	FROM sites s JOIN site_members m ON m.site_id=s.id WHERE m.user_id=?`

func (s *Store) SitesForUser(ctx context.Context, userID int64) ([]MemberSite, error) {
	rows, err := s.db.QueryContext(ctx, memberSiteSelect+" ORDER BY s.id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sites := make([]MemberSite, 0)
	for rows.Next() {
		var canManage bool
		site, err := scanSite(rows, &canManage)
		if err != nil {
			return nil, err
		}
		sites = append(sites, MemberSite{Site: site, CanManage: canManage})
	}
	return sites, rows.Err()
}

func lockOwnedSite(ctx context.Context, tx *sql.Tx, userID, siteID int64) (domain.Site, error) {
	var owner bool
	site, err := scanSite(tx.QueryRowContext(ctx, memberSiteSelect+" AND s.id=? FOR UPDATE", userID, siteID), &owner)
	if err == nil && !owner {
		return domain.Site{}, ErrSiteOwnerRequired
	}
	return site, err
}

func (s *Store) SiteForUser(ctx context.Context, userID, siteID int64) (domain.Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.name,s.domain,s.timezone,s.public_key,s.analytics_epoch,s.clearing_at,s.created_at,s.updated_at FROM sites s JOIN site_members m ON m.site_id=s.id WHERE m.user_id=? AND s.id=?`, userID, siteID)
	return scanSite(row)
}

// ReportSiteForUser 同次读取成员关系、清空代次与保存策略，命中报表缓存也必须重新核权。
func (s *Store) ReportSiteForUser(ctx context.Context, userID, siteID int64) (domain.Site, int64, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.name,s.domain,s.timezone,s.public_key,s.analytics_epoch,s.clearing_at,s.created_at,s.updated_at,COALESCE(p.setting_value,'0')
		FROM sites s JOIN site_members m ON m.site_id=s.id LEFT JOIN app_settings p ON p.setting_key=?
		WHERE m.user_id=? AND s.id=?`, RetentionVersionKey, userID, siteID)
	var raw string
	site, err := scanSite(row, &raw)
	version, parseErr := strconv.ParseInt(raw, 10, 64)
	if parseErr != nil {
		version = -1 // 策略指针损坏时直接回源，不复用旧快照。
	}
	return site, version, err
}

type scanner interface{ Scan(...any) error }

func scanSite(row scanner, extra ...any) (domain.Site, error) {
	var site domain.Site
	var clearingAt sql.NullTime
	fields := []any{&site.ID, &site.Name, &site.Domain, &site.Timezone, &site.PublicKey, &site.AnalyticsEpoch, &clearingAt, &site.CreatedAt, &site.UpdatedAt}
	err := row.Scan(append(fields, extra...)...)
	if clearingAt.Valid {
		site.ClearingAt = &clearingAt.Time
	}
	return site, err
}

func (s *Store) SiteByPublicKey(ctx context.Context, key string) (domain.Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,name,domain,timezone,public_key,analytics_epoch,clearing_at,created_at,updated_at FROM sites WHERE public_key=?`, key)
	return scanSite(row)
}

// AllSiteConfigs 供后台预热 Redis 站点目录，不进入采集请求路径。
func (s *Store) AllSiteConfigs(ctx context.Context) ([]domain.Site, error) {
	return scanSiteConfigs(s.db.QueryContext(ctx, allSiteConfigsSelect))
}

const allSiteConfigsSelect = `SELECT id,name,domain,timezone,public_key,analytics_epoch,clearing_at,created_at,updated_at
	FROM sites FORCE INDEX (PRIMARY) ORDER BY id`

// RefreshSiteConfigs 在全量目录替换完成前保护已读站点及主键间隙，避免覆盖并发编辑、换密钥和新建。
func (s *Store) RefreshSiteConfigs(ctx context.Context, replace func(context.Context, []domain.Site) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	sites, err := scanSiteConfigs(tx.QueryContext(ctx, allSiteConfigsSelect+" LOCK IN SHARE MODE"))
	if err != nil {
		return err
	}
	if err := replace(ctx, sites); err != nil {
		return err
	}
	return tx.Commit()
}

func scanSiteConfigs(rows *sql.Rows, err error) ([]domain.Site, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []domain.Site
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

func (s *Store) PublicKeyExists(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE public_key=?`, key).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateSite(ctx context.Context, userID int64, name, domainName, timezone, publicKey string) (domain.Site, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Site{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES(?,?,?,?,?,?)`, name, domainName, timezone, publicKey, now, now)
	if err != nil {
		return domain.Site{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.Site{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(?,?,'owner',?)`, id, userID, now); err != nil {
		return domain.Site{}, err
	}
	site, err := readSiteByID(ctx, tx, id)
	if err != nil {
		return domain.Site{}, err
	}
	if err := auditSiteChange(ctx, tx, userID, site.ID, "site.create"); err != nil {
		return domain.Site{}, err
	}
	return site, tx.Commit()
}

func (s *Store) GlobalSettings(ctx context.Context) (domain.GlobalSettings, error) {
	return readGlobalSettings(ctx, s.db)
}

func readGlobalSettings(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (domain.GlobalSettings, error) {
	rows, err := q.QueryContext(ctx, `SELECT setting_key,setting_value,updated_at FROM app_settings
		WHERE setting_key IN ('raw_event_retention_days','detail_retention_days','aggregate_retention_days','ip_fact_retention_days','visitor_retention_days')
		ORDER BY setting_key`)
	if err != nil {
		return domain.GlobalSettings{}, err
	}
	defer rows.Close()
	values := map[string]int{}
	var updatedAt time.Time
	for rows.Next() {
		var key, raw string
		var changed time.Time
		if err := rows.Scan(&key, &raw, &changed); err != nil {
			return domain.GlobalSettings{}, err
		}
		value, err := strconv.Atoi(raw)
		if err != nil {
			return domain.GlobalSettings{}, fmt.Errorf("parse setting %s: %w", key, err)
		}
		values[key] = value
		if changed.After(updatedAt) {
			updatedAt = changed
		}
	}
	if err := rows.Err(); err != nil {
		return domain.GlobalSettings{}, err
	}
	result := domain.DefaultGlobalSettings()
	if value, ok := values["raw_event_retention_days"]; ok {
		result.RawEventRetentionDays = value
	}
	if value, ok := values["detail_retention_days"]; ok {
		result.DetailRetentionDays = value
	}
	if value, ok := values["aggregate_retention_days"]; ok {
		result.AggregateRetentionDays = value
	}
	if value, ok := values["ip_fact_retention_days"]; ok {
		result.IPFactRetentionDays = value
	}
	if value, ok := values["visitor_retention_days"]; ok {
		result.VisitorRetentionDays = value
	}
	result.UpdatedAt = updatedAt
	return result, nil
}

func (s *Store) UpdateGlobalSettings(ctx context.Context, settings domain.GlobalSettings) error {
	_, err := s.ScheduleGlobalSettings(ctx, settings)
	return err
}

func (s *Store) UpdateSite(ctx context.Context, userID, siteID int64, name, domainName, timezone string) (domain.Site, error) {
	return s.changeSite(ctx, userID, siteID, "site.update", nil,
		`UPDATE sites SET name=?,domain=?,timezone=?,updated_at=UTC_TIMESTAMP(3) WHERE id=?`, name, domainName, timezone, siteID)
}

func (s *Store) RotateSiteKey(ctx context.Context, userID, siteID int64, key string, retire func(context.Context, string) error) (domain.Site, error) {
	return s.changeSite(ctx, userID, siteID, "site.key.rotate", retire,
		`UPDATE sites SET public_key=?,updated_at=UTC_TIMESTAMP(3) WHERE id=?`, key, siteID)
}

const siteByIDSelect = `SELECT id,name,domain,timezone,public_key,analytics_epoch,clearing_at,created_at,updated_at FROM sites WHERE id=?`

func readSiteByID(ctx context.Context, tx *sql.Tx, siteID int64) (domain.Site, error) {
	return scanSite(tx.QueryRowContext(ctx, siteByIDSelect, siteID))
}

func auditSiteChange(ctx context.Context, tx *sql.Tx, userID, siteID int64, action string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(user_id,action,target_type,target_id,metadata_json,created_at)
		VALUES(?,?,'site',?,'',UTC_TIMESTAMP(3))`, userID, action, siteID)
	return err
}

func (s *Store) changeSite(ctx context.Context, userID, siteID int64, action string, retire func(context.Context, string) error, query string, args ...any) (domain.Site, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Site{}, err
	}
	defer tx.Rollback()
	previous, err := lockOwnedSite(ctx, tx, userID, siteID)
	if err != nil {
		return domain.Site{}, err
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return domain.Site{}, err
	}
	site, err := readSiteByID(ctx, tx, siteID)
	if err != nil {
		return domain.Site{}, err
	}
	if err := auditSiteChange(ctx, tx, userID, siteID, action); err != nil {
		return domain.Site{}, err
	}
	if retire != nil {
		if err := retire(ctx, previous.PublicKey); err != nil {
			return domain.Site{}, err
		}
	}
	return site, tx.Commit()
}

// PublishSiteConfig 在更新采集目录时锁定当前站点，防止慢请求在删除或换密钥后写回旧配置。
func (s *Store) PublishSiteConfig(ctx context.Context, siteID int64, publish func(context.Context, domain.Site) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	site, err := scanSite(tx.QueryRowContext(ctx, siteByIDSelect+" LOCK IN SHARE MODE", siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := publish(ctx, site); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdatePassword(ctx context.Context, userID int64, previous, hash []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=?,password_changed_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3) WHERE id=? AND password_hash=?`, hash, userID, previous)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id=?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Audit(ctx context.Context, userID int64, action, targetType string, targetID int64, metadata string) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO audit_logs(user_id,action,target_type,target_id,metadata_json,created_at)
		VALUES(?,?,?,?,?,UTC_TIMESTAMP(3))`, userID, action, targetType, targetID, metadata)
}

func (s *Store) AuditLogs(ctx context.Context, userID int64, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT action,target_type,target_id,metadata_json,created_at
		FROM audit_logs WHERE user_id=? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]map[string]any, 0)
	for rows.Next() {
		var action, targetType, metadata string
		var targetID sql.NullInt64
		var createdAt time.Time
		if err := rows.Scan(&action, &targetType, &targetID, &metadata, &createdAt); err != nil {
			return nil, err
		}
		result = append(result, map[string]any{
			"action": action, "target_type": targetType, "target_id": targetID.Int64,
			"metadata": metadata, "created_at": createdAt,
		})
	}
	return result, rows.Err()
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }
