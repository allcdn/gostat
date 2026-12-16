package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadMigrationTimeout(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	for _, input := range []string{"0s", "-1s", "invalid"} {
		t.Setenv("GOSTAT_MIGRATION_TIMEOUT", input)
		if _, err := Load(); err == nil {
			t.Errorf("accepted migration timeout %q", input)
		}
	}
	t.Setenv("GOSTAT_MIGRATION_TIMEOUT", "2h")
	cfg, err := Load()
	if err != nil || cfg.MigrationTimeout != 2*time.Hour {
		t.Fatalf("migration timeout %v: %v", cfg.MigrationTimeout, err)
	}
}

func TestLoadRequiresSecrets(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "password")
	if _, err := Load(); err == nil {
		t.Fatal("expected missing session secret to fail")
	}
}

func TestLoadValidatesRedisDB(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "password")
	t.Setenv("GOSTAT_REDIS_DB", "not-a-number")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid redis db to fail")
	}
}

func TestLoadUsesCompactRedisTTLDefaults(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "test-password")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RedisDetailTTL != 24*time.Hour || cfg.RedisAggregateTTL != 6*time.Hour || cfg.RedisDedupeTTL != time.Hour {
		t.Fatalf("redis TTL defaults = detail=%s aggregate=%s dedupe=%s", cfg.RedisDetailTTL, cfg.RedisAggregateTTL, cfg.RedisDedupeTTL)
	}
}

func TestLoadUsesUsernameDefaults(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_ADMIN_USERNAME", "")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminUsername != "gostat" || cfg.AdminPassword != "admin123" {
		t.Fatal("unexpected default bootstrap credentials")
	}
}

func TestLoadReadsUsernameOverride(t *testing.T) {
	t.Setenv("GOSTAT_SESSION_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_IP_HMAC_SECRET", "01234567890123456789012345678901")
	t.Setenv("GOSTAT_ADMIN_USERNAME", "custom-admin")
	t.Setenv("GOSTAT_ADMIN_PASSWORD", "custom-password")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminUsername != "custom-admin" || cfg.AdminPassword != "custom-password" {
		t.Fatalf("override admin = %q/%q", cfg.AdminUsername, cfg.AdminPassword)
	}
}

func TestNativeProductionSettings(t *testing.T) {
	valid := Config{
		Addr: "127.0.0.1:18081", BaseURL: "https://stats.example.org:8443", DBDSN: "app:p@tcp(127.0.0.1:3306)/stats",
		SessionSecret: "separate-session-secret", IPHMACSecret: "separate-hmac-secret",
		MetricsToken: strings.Repeat("3", 64),
	}
	if err := valid.ValidateProduction(); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"http://stats.example.org", "https://stats.example.invalid", "https:///missing",
		"https://stats.example.org/path", "https://user@stats.example.org", "https://stats.example.org/?test=1", "https://stats.example.org/#fragment"} {
		cfg := valid
		cfg.BaseURL = origin
		if err := cfg.ValidateProduction(); err == nil {
			t.Errorf("accepted origin %q", origin)
		}
	}
	for _, dsn := range []string{"bad", "gostat:gostat@tcp(localhost)/stats", "app:REPLACE_DB_PASSWORD@tcp(localhost)/stats", "app:p@tcp(localhost)/"} {
		cfg := valid
		cfg.DBDSN = dsn
		if err := cfg.ValidateProduction(); err == nil {
			t.Error("accepted an incomplete database setting")
		}
	}
	cfg := valid
	cfg.IPHMACSecret = cfg.SessionSecret
	if err := cfg.ValidateProduction(); err == nil {
		t.Error("accepted identical secrets")
	}
	for _, change := range []struct {
		name  string
		value string
	}{
		{name: "empty", value: ""},
		{name: "short", value: strings.Repeat("3", 63)},
		{name: "non-hex", value: strings.Repeat("g", 64)},
		{name: "same as session secret", value: "separate-session-secret"},
		{name: "same as IP HMAC secret", value: "separate-hmac-secret"},
	} {
		cfg := valid
		cfg.MetricsToken = change.value
		if err := cfg.ValidateProduction(); err == nil {
			t.Errorf("accepted %s metrics token", change.name)
		}
	}
	for _, addr := range []string{":18081", "0.0.0.0:18081", "localhost:18081", "127.0.0.1"} {
		cfg := valid
		cfg.Addr = addr
		if err := cfg.ValidateProduction(); err == nil {
			t.Errorf("accepted non-loopback production address %q", addr)
		}
	}
	cfg = valid
	cfg.TrustProxyHeaders = true
	if err := cfg.ValidateProduction(); err == nil {
		t.Error("accepted trusted proxy headers without trusted CIDRs")
	}
	cfg = valid
	cfg.AdminBootstrapEnabled = true
	cfg.AdminUsername = "gostat"
	cfg.AdminPassword = "admin123"
	if err := cfg.ValidateProduction(); err == nil {
		t.Error("accepted default bootstrap password")
	}
	cfg.AdminPassword = "first-install-password"
	if err := cfg.ValidateProduction(); err != nil {
		t.Fatalf("rejected explicit bootstrap password: %v", err)
	}
	cfg.AdminPassword = "short"
	if err := cfg.ValidateProduction(); err == nil {
		t.Error("accepted short bootstrap password")
	}
}
