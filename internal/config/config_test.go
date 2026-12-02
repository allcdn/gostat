package config

import "testing"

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
		t.Fatalf("default admin = %q/%q", cfg.AdminUsername, cfg.AdminPassword)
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
