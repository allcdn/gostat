package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr                  string
	BaseURL               string
	DBDSN                 string
	RedisAddr             string
	RedisPassword         string
	RedisDB               int
	RuntimeConfigPath     string
	SessionSecret         string
	IPHMACSecret          string
	GeoIPDBPath           string
	AdminUsername         string
	AdminPassword         string
	ShutdownTimeout       time.Duration
	SecureCookies         bool
	TrustProxyHeaders     bool
	CollectRatePerMinute  int
	LoginRatePerMinute    int
	MetricsToken          string
	AdminBootstrapEnabled bool
	Workers               int
}

func Load() (Config, error) {
	runtimeConfigPath := env("GOSTAT_RUNTIME_CONFIG_PATH", "./data/runtime-config.json")
	cfg := Config{
		Addr:                  env("GOSTAT_ADDR", ":8080"),
		BaseURL:               strings.TrimRight(env("GOSTAT_BASE_URL", "http://localhost:8080"), "/"),
		DBDSN:                 env("GOSTAT_DB_DSN", "gostat:gostat@tcp(127.0.0.1:3306)/gostat?parseTime=true&loc=UTC&charset=utf8mb4"),
		RedisAddr:             env("GOSTAT_REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword:         os.Getenv("GOSTAT_REDIS_PASSWORD"),
		SessionSecret:         os.Getenv("GOSTAT_SESSION_SECRET"),
		IPHMACSecret:          os.Getenv("GOSTAT_IP_HMAC_SECRET"),
		GeoIPDBPath:           env("GOSTAT_GEO_IPDB_PATH", "./data/qqwry.ipdb"),
		AdminUsername:         env("GOSTAT_ADMIN_USERNAME", "gostat"),
		AdminPassword:         env("GOSTAT_ADMIN_PASSWORD", "admin123"),
		ShutdownTimeout:       10 * time.Second,
		MetricsToken:          os.Getenv("GOSTAT_METRICS_TOKEN"),
		TrustProxyHeaders:     envBool("GOSTAT_TRUST_PROXY_HEADERS", true),
		AdminBootstrapEnabled: envBool("GOSTAT_ADMIN_BOOTSTRAP_ENABLED", true),
		Workers:               envInt("GOSTAT_WORKERS", 4),
		RuntimeConfigPath:     runtimeConfigPath,
	}
	redisDB, err := strconv.Atoi(env("GOSTAT_REDIS_DB", "0"))
	if err != nil {
		redisDB = -1
	}
	cfg.RedisDB = redisDB
	if err := ApplyRuntimeFile(&cfg, runtimeConfigPath); err != nil {
		return Config{}, err
	}
	if cfg.RedisDB < 0 {
		return Config{}, errors.New("Redis DB must be a non-negative integer")
	}
	cfg.SecureCookies = envBool("GOSTAT_SECURE_COOKIES", strings.HasPrefix(cfg.BaseURL, "https://"))
	cfg.CollectRatePerMinute = envInt("GOSTAT_COLLECT_RATE_PER_MINUTE", 600)
	cfg.LoginRatePerMinute = envInt("GOSTAT_LOGIN_RATE_PER_MINUTE", 20)
	if cfg.CollectRatePerMinute < 1 || cfg.LoginRatePerMinute < 1 {
		return Config{}, errors.New("rate limits must be positive")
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
	if cfg.AdminBootstrapEnabled && (strings.TrimSpace(cfg.AdminUsername) == "" || cfg.AdminPassword == "") {
		return Config{}, errors.New("GOSTAT_ADMIN_USERNAME and GOSTAT_ADMIN_PASSWORD are required when admin bootstrap is enabled")
	}
	if _, _, err := net.SplitHostPort(cfg.Addr); err != nil {
		return Config{}, fmt.Errorf("invalid GOSTAT_ADDR: %w", err)
	}
	if _, err := time.ParseDuration("10s"); err != nil {
		return Config{}, err
	}
	return cfg, nil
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
