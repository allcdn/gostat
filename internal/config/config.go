package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr                     string
	BaseURL                  string
	DBDSN                    string
	RedisAddr                string
	RedisPassword            string
	RedisDB                  int
	RedisDetailTTL           time.Duration
	RedisAggregateTTL        time.Duration
	RedisDedupeTTL           time.Duration
	RedisFlushInterval       time.Duration
	RuntimeConfigPath        string
	SessionSecret            string
	IPHMACSecret             string
	GeoIPDBPath              string
	AdminUsername            string
	AdminPassword            string
	ShutdownTimeout          time.Duration
	MigrationTimeout         time.Duration
	SecureCookies            bool
	TrustProxyHeaders        bool
	TrustedProxyCIDRs        []netip.Prefix
	CollectRatePerMinute     int
	CollectPeerRatePerMinute int
	LoginRatePerMinute       int
	QueryRatePerMinute       int
	ExportRatePerMinute      int
	MetricsToken             string
	AdminBootstrapEnabled    bool
	Workers                  int
	RedisAggregation         bool
}

func Load() (Config, error) {
	runtimeConfigPath := env("GOSTAT_RUNTIME_CONFIG_PATH", "./data/runtime-config.json")
	cfg := Config{
		Addr:                  env("GOSTAT_ADDR", ":8080"),
		BaseURL:               strings.TrimRight(env("GOSTAT_BASE_URL", "http://localhost:8080"), "/"),
		DBDSN:                 env("GOSTAT_DB_DSN", "gostat:gostat@tcp(127.0.0.1:3306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4&interpolateParams=true"),
		RedisAddr:             env("GOSTAT_REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:         os.Getenv("GOSTAT_REDIS_PASSWORD"),
		SessionSecret:         os.Getenv("GOSTAT_SESSION_SECRET"),
		IPHMACSecret:          os.Getenv("GOSTAT_IP_HMAC_SECRET"),
		GeoIPDBPath:           env("GOSTAT_GEO_IPDB_PATH", "./data/qqwry.ipdb"),
		AdminUsername:         env("GOSTAT_ADMIN_USERNAME", "gostat"),
		AdminPassword:         os.Getenv("GOSTAT_ADMIN_PASSWORD"),
		ShutdownTimeout:       10 * time.Second,
		MetricsToken:          os.Getenv("GOSTAT_METRICS_TOKEN"),
		TrustProxyHeaders:     envBool("GOSTAT_TRUST_PROXY_HEADERS", true),
		AdminBootstrapEnabled: envBool("GOSTAT_ADMIN_BOOTSTRAP_ENABLED", true),
		Workers:               envInt("GOSTAT_WORKERS", 4),
		RedisAggregation:      envBool("GOSTAT_REDIS_AGGREGATION", true),
		RuntimeConfigPath:     runtimeConfigPath,
	}
	if cfg.AdminPassword == "" {
		cfg.AdminPassword = "admin123"
	}
	migrationTimeout, err := time.ParseDuration(env("GOSTAT_MIGRATION_TIMEOUT", "30m"))
	if err != nil || migrationTimeout <= 0 {
		return Config{}, errors.New("GOSTAT_MIGRATION_TIMEOUT must be a positive duration")
	}
	cfg.MigrationTimeout = migrationTimeout
	redisDB, err := strconv.Atoi(env("GOSTAT_REDIS_DB", "0"))
	if err != nil {
		redisDB = -1
	}
	cfg.RedisDB = redisDB
	cfg.RedisDetailTTL, err = time.ParseDuration(env("GOSTAT_REDIS_DETAIL_TTL", "24h"))
	if err != nil || cfg.RedisDetailTTL < time.Hour {
		return Config{}, errors.New("GOSTAT_REDIS_DETAIL_TTL must be a duration of at least 1h")
	}
	cfg.RedisFlushInterval, err = time.ParseDuration(env("GOSTAT_REDIS_FLUSH_INTERVAL", "1m"))
	if err != nil || cfg.RedisFlushInterval < 10*time.Second {
		return Config{}, errors.New("GOSTAT_REDIS_FLUSH_INTERVAL must be at least 10s")
	}
	cfg.RedisAggregateTTL, err = time.ParseDuration(env("GOSTAT_REDIS_AGGREGATE_TTL", "6h"))
	if err != nil || cfg.RedisAggregateTTL < 5*time.Minute || cfg.RedisAggregateTTL < 3*cfg.RedisFlushInterval {
		return Config{}, errors.New("GOSTAT_REDIS_AGGREGATE_TTL must be at least max(5m, 3× flush interval)")
	}
	cfg.RedisDedupeTTL, err = time.ParseDuration(env("GOSTAT_REDIS_DEDUPE_TTL", "1h"))
	if err != nil || cfg.RedisDedupeTTL < 10*time.Minute {
		return Config{}, errors.New("GOSTAT_REDIS_DEDUPE_TTL must be at least 10m")
	}
	if err := ApplyRuntimeFile(&cfg, runtimeConfigPath); err != nil {
		return Config{}, err
	}
	if cfg.RedisDB < 0 {
		return Config{}, errors.New("redis DB must be a non-negative integer")
	}
	cfg.SecureCookies = strings.HasPrefix(cfg.BaseURL, "https://") || envBool("GOSTAT_SECURE_COOKIES", false)
	for _, rate := range []struct {
		name     string
		target   *int
		fallback int
	}{
		{"GOSTAT_COLLECT_RATE_PER_MINUTE", &cfg.CollectRatePerMinute, DefaultCollectRate},
		{"GOSTAT_COLLECT_PEER_RATE_PER_MINUTE", &cfg.CollectPeerRatePerMinute, DefaultCollectPeerRate},
		{"GOSTAT_LOGIN_RATE_PER_MINUTE", &cfg.LoginRatePerMinute, DefaultLoginRate},
		{"GOSTAT_QUERY_RATE_PER_MINUTE", &cfg.QueryRatePerMinute, DefaultQueryRate},
		{"GOSTAT_EXPORT_RATE_PER_MINUTE", &cfg.ExportRatePerMinute, DefaultExportRate},
	} {
		value, err := strconv.Atoi(env(rate.name, strconv.Itoa(rate.fallback)))
		if err != nil || value < 1 {
			return Config{}, fmt.Errorf("%s must be a positive integer", rate.name)
		}
		*rate.target = value
	}
	if cfg.Workers < 1 || cfg.Workers > 64 {
		return Config{}, errors.New("GOSTAT_WORKERS must be between 1 and 64")
	}

	if cfg.SessionSecret == "" {
		return Config{}, errors.New("GOSTAT_SESSION_SECRET is required")
	}
	if cfg.IPHMACSecret == "" {
		return Config{}, errors.New("GOSTAT_IP_HMAC_SECRET is required")
	}
	if len(cfg.SessionSecret) < 32 || len(cfg.IPHMACSecret) < 32 {
		return Config{}, errors.New("session and IP HMAC secrets must be at least 32 characters")
	}
	cfg.TrustedProxyCIDRs, err = trustedProxyPrefixes()
	if err != nil {
		return Config{}, err
	}
	if _, _, err := net.SplitHostPort(cfg.Addr); err != nil {
		return Config{}, fmt.Errorf("invalid GOSTAT_ADDR: %w", err)
	}
	return cfg, nil
}

const (
	DefaultCollectRate     = 600
	DefaultCollectPeerRate = 240_000
	DefaultLoginRate       = 20
	DefaultQueryRate       = 240
	DefaultExportRate      = 12
)

// ValidateProduction 在服务迁移数据库或创建管理员之前，检查外部可访问源地址和最终生效的设置。
func (cfg Config) ValidateProduction() error {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || strings.EqualFold(u.Hostname(), "stats.example.invalid") ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("set GOSTAT_BASE_URL to the public HTTPS origin, e.g. https://stats.your-domain.tld")
	}
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return errors.New("GOSTAT_ADDR must be a loopback address such as 127.0.0.1:18081")
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || !addr.IsLoopback() {
		return errors.New("GOSTAT_ADDR must listen on a loopback address in production")
	}
	if cfg.TrustProxyHeaders && len(cfg.TrustedProxyCIDRs) == 0 {
		return errors.New("set GOSTAT_TRUSTED_PROXY_CIDRS or disable GOSTAT_TRUST_PROXY_HEADERS in production")
	}
	db, err := DatabaseAddress(cfg.DBDSN)
	if err != nil || db.Name == "" || db.User == "" || db.Password == "" || db.Password == "gostat" || db.Password == "REPLACE_DB_PASSWORD" {
		return errors.New("configure the MariaDB connection in GOSTAT_DB_DSN or the saved runtime settings")
	}
	if cfg.AdminBootstrapEnabled {
		username := strings.TrimSpace(cfg.AdminUsername)
		if username == "" || len(username) > 64 {
			return errors.New("set GOSTAT_ADMIN_USERNAME before the first production start")
		}
		if len(cfg.AdminPassword) < 8 || len(cfg.AdminPassword) > 72 || cfg.AdminPassword == "admin123" {
			return errors.New("set GOSTAT_ADMIN_PASSWORD to a non-default value of 8 to 72 bytes before the first production start")
		}
	}
	if cfg.SessionSecret == cfg.IPHMACSecret {
		return errors.New("use separate GOSTAT_SESSION_SECRET and GOSTAT_IP_HMAC_SECRET values")
	}
	if len(cfg.MetricsToken) != 64 {
		return errors.New("set GOSTAT_METRICS_TOKEN to a 64-hex-character random value from openssl rand -hex 32")
	}
	if _, err := hex.DecodeString(cfg.MetricsToken); err != nil {
		return errors.New("GOSTAT_METRICS_TOKEN must be the 64-hex-character output of openssl rand -hex 32")
	}
	if cfg.MetricsToken == cfg.SessionSecret || cfg.MetricsToken == cfg.IPHMACSecret {
		return errors.New("use a separate GOSTAT_METRICS_TOKEN value")
	}
	return nil
}

func trustedProxyPrefixes() ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	raw := strings.TrimSpace(os.Getenv("GOSTAT_TRUSTED_PROXY_CIDRS"))
	if raw == "" {
		return nil, nil
	}
	for _, text := range strings.Split(raw, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(text))
		if err != nil {
			return nil, errors.New("invalid CIDR in GOSTAT_TRUSTED_PROXY_CIDRS")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}
