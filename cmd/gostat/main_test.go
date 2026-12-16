package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfigReadsEnvironmentFile(t *testing.T) {
	clearMainEnvForTest(t,
		"GOSTAT_BASE_URL", "GOSTAT_DB_DSN", "GOSTAT_SESSION_SECRET", "GOSTAT_IP_HMAC_SECRET",
		"GOSTAT_METRICS_TOKEN", "GOSTAT_RUNTIME_CONFIG_PATH", "GOSTAT_REDIS_DB",
	)
	path := filepath.Join(t.TempDir(), "gostat.env")
	body := strings.Join([]string{
		"GOSTAT_BASE_URL=https://stats.example.org",
		"GOSTAT_DB_DSN=app:password@tcp(127.0.0.1:3306)/gostat",
		"GOSTAT_SESSION_SECRET=01234567890123456789012345678901",
		"GOSTAT_IP_HMAC_SECRET=abcdefghijabcdefghijabcdefghij01",
		"GOSTAT_METRICS_TOKEN=" + strings.Repeat("3", 64),
		"GOSTAT_ADMIN_PASSWORD=first-install-password",
		"GOSTAT_RUNTIME_CONFIG_PATH=" + filepath.Join(t.TempDir(), "runtime-config.json"),
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSTAT_ENV_FILE", path)
	t.Setenv("GOSTAT_ADDR", "127.0.0.1:18081")
	t.Setenv("GOSTAT_REDIS_ADDR", "127.0.0.1:6379")
	t.Setenv("GOSTAT_WORKERS", "1")
	t.Setenv("GOSTAT_MIGRATION_TIMEOUT", "30m")
	t.Setenv("GOSTAT_TRUST_PROXY_HEADERS", "false")
	t.Setenv("GOSTAT_TRUSTED_PROXY_CIDRS", "")

	cfg, err := loadConfig(true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://stats.example.org" {
		t.Fatalf("base URL = %q", cfg.BaseURL)
	}
}

func TestLoadConfigRejectsMalformedEnvironmentFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gostat.env")
	if err := os.WriteFile(path, []byte("INVALID\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSTAT_ENV_FILE", path)

	if _, err := loadConfig(false); err == nil || !strings.Contains(err.Error(), "KEY=VALUE") {
		t.Fatalf("error = %v, want configuration format error", err)
	}
}

func clearMainEnvForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		value, exists := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if exists {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}
