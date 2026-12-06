package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeSettingsRoundTripAndFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime-config.json")
	input := RuntimeSettings{
		Database: DatabaseSettings{
			Host: "db.internal", Port: 3307, Name: "gostat", User: "gostat", Password: "db-password",
		},
		Redis:       RedisSettings{Host: "redis.internal", Port: 6380, DB: 2, Password: "redis-password"},
		GeoIPDBPath: "/data/qqwry.ipdb",
	}
	if err := SaveRuntimeSettings(path, input); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("runtime config mode = %o, want 600", info.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "db-password") || !strings.Contains(string(body), "redis-password") {
		t.Fatal("runtime config must preserve connection passwords for restart")
	}
	cfg := Config{
		DBDSN: "old:old@tcp(old:3306)/old?parseTime=true", RedisAddr: "old:6379",
		GeoIPDBPath: "old.ipdb",
	}
	if err := ApplyRuntimeFile(&cfg, path); err != nil {
		t.Fatal(err)
	}
	got, err := RuntimeSettingsFromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Database.Host != input.Database.Host || got.Database.Port != input.Database.Port ||
		got.Database.Name != input.Database.Name || got.Database.Password != input.Database.Password {
		t.Fatalf("database settings = %+v", got.Database)
	}
	if got.Redis.Host != input.Redis.Host || got.Redis.Port != input.Redis.Port ||
		got.Redis.DB != input.Redis.DB || got.Redis.Password != input.Redis.Password {
		t.Fatalf("redis settings = %+v", got.Redis)
	}
	if got.GeoIPDBPath != input.GeoIPDBPath {
		t.Fatalf("geo path = %q", got.GeoIPDBPath)
	}
}

func TestBuildDatabaseAndRedisAddress(t *testing.T) {
	dsn, err := BuildDatabaseDSN(DatabaseSettings{
		Host: "127.0.0.1", Port: 13306, Name: "gostat", User: "gostat", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := DatabaseAddress(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dsn, "interpolateParams=true") || !strings.Contains(dsn, "charset=utf8mb4") {
		t.Fatal("missing UTF-8 driver defaults")
	}
	legacy := database
	legacy.options = "gostat@tcp(db:3306)/gostat?parseTime=true&charset=utf8mb4&interpolateParams=false"
	if saved, err := BuildDatabaseDSN(legacy); err != nil || strings.Contains(saved, "interpolateParams=true") {
		t.Fatal("editing a legacy connection changed its parameter mode", err)
	}
	if database.Host != "127.0.0.1" || database.Port != 13306 || database.Password != "secret" {
		t.Fatalf("database = %+v", database)
	}
	addr, err := BuildRedisAddress(RedisSettings{Host: "127.0.0.1", Port: 16379, DB: 3})
	if err != nil {
		t.Fatal(err)
	}
	redis, err := RedisAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	if redis.Host != "127.0.0.1" || redis.Port != 16379 {
		t.Fatalf("redis = %+v", redis)
	}
}

func TestLoadUsesSavedRedisDBAndKeepsUnspecifiedEnvironmentFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime-config.json")
	if err := os.WriteFile(path, []byte(`{"redis_db":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSTAT_RUNTIME_CONFIG_PATH", path)
	t.Setenv("GOSTAT_REDIS_DB", "4")
	t.Setenv("GOSTAT_REDIS_PASSWORD", "env-password")
	t.Setenv("GOSTAT_SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("GOSTAT_IP_HMAC_SECRET", strings.Repeat("i", 32))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RedisDB != 0 || cfg.RedisPassword != "env-password" {
		t.Fatal("saved Redis DB should take precedence while omitted fields use the environment")
	}
}

func TestRuntimeSettingsRedactPasswordsAndPreserveDatabaseOptions(t *testing.T) {
	dsn := "gostat:db-password@tcp(db:3306)/gostat?parseTime=true&timeout=2s&tls=skip-verify"
	database, err := DatabaseAddress(dsn)
	if err != nil {
		t.Fatal(err)
	}
	settings := RuntimeSettings{Database: database, Redis: RedisSettings{Password: "redis-password"}}
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "password") || strings.Contains(string(data), "skip-verify") {
		t.Fatal("runtime API payload discloses credentials or DSN options")
	}
	settings.Database.Host = "new-db"
	updated, err := BuildDatabaseDSN(settings.Database)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"tcp(new-db:3306)", "timeout=2s", "tls=skip-verify"} {
		if !strings.Contains(updated, value) {
			t.Errorf("updated connection should preserve %s", value)
		}
	}
}
