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
	SiteID          int64
	EventID         string
	PageViewID      string
	EventName       string
	Time            time.Time
	URL             string
	Path            string
	Host            string
	Title           string
	Referrer        string
	SourceType      string
	SourceDomain    string
	SourcePath      string
	SearchEngine    string
	SearchKeyword   string
	Device          string
	OS              string
	Browser         string
	Screen          string
	Language        string
	IPHash          string
	IPAddress       string
	IPVersion       int
	Country         string
	Region          string
	City            string
	District        string
	ISP             string
	GeoStatus       string
	DurationMS      int64
	ScrollDepth     int
	IsRobot         bool
	VisitorKey      string
	SessionKey      string
	EventKey        string
	EventProperties string
	ConversionKey   string
	ConversionStep  int
	ClickXPercent   float64
	ClickYPercent   float64
	ViewportWidth   int
	ViewportHeight  int
	TargetSelector  string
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
	username = strings.TrimSpace(username)
	if username == "" {
		return fmt.Errorf("admin username is required")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		if err := s.ensureDefaultAdmin(ctx, username, password); err != nil {
			return err
		}
		return nil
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at) VALUES(?,?,?,?,?)`, username, name, hash, now, now)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("insert admin: %w", err)
	}
	userID, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES(?,?,?,?,?,?)`, "示例网站", "localhost", "Asia/Shanghai", key, now, now); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("insert demo site: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(1,?,?,?)`, userID, "owner", now); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("insert demo membership: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ensureDefaultAdmin(ctx context.Context, username, password string) error {
	var id int64
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,password_hash FROM users WHERE username=?`, username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return s.createDefaultAdmin(ctx, username, password)
	}
	if err != nil {
		return fmt.Errorf("load bootstrap admin: %w", err)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil {
		return nil
	}
	next, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash bootstrap password: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash=?,password_changed_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3) WHERE id=?`, next, id); err != nil {
		return fmt.Errorf("reset bootstrap password: %w", err)
	}
	return nil
}

func (s *Store) createDefaultAdmin(ctx context.Context, username, password string) error {
	var userID int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM users ORDER BY id LIMIT 1`).Scan(&userID); err != nil {
		return fmt.Errorf("find existing admin: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash default admin password: %w", err)
	}
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at)
		VALUES(?,?,?,?,?)`, username, "管理员", hash, now, now)
	if err != nil {
		return fmt.Errorf("create default admin: %w", err)
	}
	newUserID, err := res.LastInsertId()
	if err != nil {
		return fmt.Errorf("read default admin id: %w", err)
	}
	var siteID int64
	if err := s.db.QueryRowContext(ctx, `SELECT site_id FROM site_members WHERE user_id=? ORDER BY site_id LIMIT 1`, userID).Scan(&siteID); err != nil {
		return fmt.Errorf("find default admin site: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at)
		SELECT site_id,?,role,UTC_TIMESTAMP(3) FROM site_members WHERE user_id=? AND site_id=?
		ON DUPLICATE KEY UPDATE role=VALUES(role)`, newUserID, userID, siteID); err != nil {
		return fmt.Errorf("grant default admin site: %w", err)
	}
	return nil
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

func (s *Store) CreateAuthSession(ctx context.Context, userID int64) (string, error) {
	key, err := randomHex(32)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO auth_sessions(id,user_id,expires_at,created_at) VALUES(?,?,?,?)`, key, userID, now.Add(7*24*time.Hour), now); err != nil {
		return "", err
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

func (s *Store) SitesForUser(ctx context.Context, userID int64) ([]domain.Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id,s.name,s.domain,s.timezone,s.public_key,s.raw_event_retention_days,s.detail_retention_days,s.aggregate_retention_days,s.ip_fact_retention_days,s.visitor_retention_days,s.created_at,s.updated_at FROM sites s JOIN site_members m ON m.site_id=s.id WHERE m.user_id=? AND s.deleted_at IS NULL ORDER BY s.id`, userID)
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

func (s *Store) SiteForUser(ctx context.Context, userID, siteID int64) (domain.Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id,s.name,s.domain,s.timezone,s.public_key,s.raw_event_retention_days,s.detail_retention_days,s.aggregate_retention_days,s.ip_fact_retention_days,s.visitor_retention_days,s.created_at,s.updated_at FROM sites s JOIN site_members m ON m.site_id=s.id WHERE m.user_id=? AND s.id=? AND s.deleted_at IS NULL`, userID, siteID)
	return scanSite(row)
}

type scanner interface{ Scan(...any) error }

func scanSite(row scanner) (domain.Site, error) {
	var site domain.Site
	err := row.Scan(&site.ID, &site.Name, &site.Domain, &site.Timezone, &site.PublicKey, &site.RawEventRetentionDays, &site.DetailRetentionDays, &site.AggregateRetentionDays, &site.IPFactRetentionDays, &site.VisitorRetentionDays, &site.CreatedAt, &site.UpdatedAt)
	return site, err
}

func (s *Store) SiteByPublicKey(ctx context.Context, key string) (domain.Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,name,domain,timezone,public_key,raw_event_retention_days,detail_retention_days,aggregate_retention_days,ip_fact_retention_days,visitor_retention_days,created_at,updated_at FROM sites WHERE public_key=? AND deleted_at IS NULL`, key)
	return scanSite(row)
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
	res, err := tx.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES(?,?,?,?,?,?)`, name, domainName, timezone, publicKey, now, now)
	if err != nil {
		_ = tx.Rollback()
		return domain.Site{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		_ = tx.Rollback()
		return domain.Site{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(?,?,'owner',?)`, id, userID, now); err != nil {
		_ = tx.Rollback()
		return domain.Site{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Site{}, err
	}
	return s.SiteForUser(ctx, userID, id)
}

func (s *Store) GlobalSettings(ctx context.Context) (domain.GlobalSettings, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT setting_key,setting_value,updated_at FROM app_settings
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	values := map[string]int{
		"raw_event_retention_days": settings.RawEventRetentionDays,
		"detail_retention_days":    settings.DetailRetentionDays,
		"aggregate_retention_days": settings.AggregateRetentionDays,
		"ip_fact_retention_days":   settings.IPFactRetentionDays,
		"visitor_retention_days":   settings.VisitorRetentionDays,
	}
	for key, value := range values {
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(setting_key,setting_value,updated_at)
			VALUES(?,?,UTC_TIMESTAMP(3)) ON DUPLICATE KEY UPDATE setting_value=VALUES(setting_value),updated_at=VALUES(updated_at)`,
			key, strconv.Itoa(value)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO retention_runs(site_id,category,cutoff,status,started_at)
		VALUES(0,'config',UTC_TIMESTAMP(3),'scheduled',UTC_TIMESTAMP(3))`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) UpdateSite(ctx context.Context, userID, siteID int64, name, domainName, timezone string) (domain.Site, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sites s JOIN site_members m ON m.site_id=s.id
		SET s.name=?,s.domain=?,s.timezone=?,s.updated_at=UTC_TIMESTAMP(3)
		WHERE s.id=? AND m.user_id=? AND s.deleted_at IS NULL`, name, domainName, timezone, siteID, userID)
	if err != nil {
		return domain.Site{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return domain.Site{}, sql.ErrNoRows
	}
	return s.SiteForUser(ctx, userID, siteID)
}

func (s *Store) RotateSiteKey(ctx context.Context, userID, siteID int64, key string) (domain.Site, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE sites s JOIN site_members m ON m.site_id=s.id
		SET s.public_key=?,s.updated_at=UTC_TIMESTAMP(3)
		WHERE s.id=? AND m.user_id=? AND s.deleted_at IS NULL`, key, siteID, userID)
	if err != nil {
		return domain.Site{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return domain.Site{}, sql.ErrNoRows
	}
	return s.SiteForUser(ctx, userID, siteID)
}

func (s *Store) SoftDeleteSite(ctx context.Context, userID, siteID int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sites s JOIN site_members m ON m.site_id=s.id
		SET s.deleted_at=UTC_TIMESTAMP(3),s.updated_at=UTC_TIMESTAMP(3)
		WHERE s.id=? AND m.user_id=? AND s.deleted_at IS NULL`, siteID, userID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) UpdatePassword(ctx context.Context, userID int64, hash []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash=?,password_changed_at=UTC_TIMESTAMP(3),updated_at=UTC_TIMESTAMP(3) WHERE id=?`, hash, userID)
	return err
}

func (s *Store) DeleteOtherAuthSessions(ctx context.Context, userID int64, keep string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id=? AND id<>?`, userID, keep)
	return err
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
