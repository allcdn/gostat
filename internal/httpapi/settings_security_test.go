package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"gostat/internal/config"
)

func TestRuntimePasswordsStayWithConfiguredDestination(t *testing.T) {
	current, err := config.RuntimeSettingsFromConfig(config.Config{
		DBDSN:     "owner:old-db-secret@tcp(db:3306)/stats?parseTime=true&timeout=7s",
		RedisAddr: "cache:6379", RedisPassword: "old-redis-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, field                    string
		value                          any
		keepDB, keepRedis, keepOptions bool
	}{
		{"unchanged", "", nil, true, true, true},
		{"database host", "database.host", "other-db", false, true, false},
		{"database port", "database.port", 3307, false, true, false},
		{"database user", "database.user", "reader", false, true, false},
		{"database name", "database.name", "other", false, true, false},
		{"redis host", "redis.host", "other-cache", true, false, true},
		{"redis port", "redis.port", 6380, true, false, true},
		{"redis logical database", "redis.db", 1, true, true, true},
		{"clear database password", "database.clear_password", true, false, true, true},
		{"clear redis password", "redis.clear_password", true, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]map[string]any{
				"database": {"host": "db", "port": 3306, "user": "owner", "name": "stats"},
				"redis":    {"host": "cache", "port": 6379, "db": 0},
			}
			if service, field, ok := strings.Cut(tc.field, "."); ok {
				body[service][field] = tc.value
			}
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			settings, err := decodeRuntimeSettings(httptest.NewRequest("PUT", "/", bytes.NewReader(raw)), current)
			if err != nil {
				t.Fatal(err)
			}
			dsn, err := config.BuildDatabaseDSN(settings.Database)
			if err != nil {
				t.Fatal(err)
			}
			if (settings.Database.Password == current.Database.Password) != tc.keepDB ||
				(settings.Redis.Password == current.Redis.Password) != tc.keepRedis ||
				strings.Contains(dsn, "timeout=7s") != tc.keepOptions {
				t.Fatal("unexpected credential or connection option reuse")
			}
		})
	}
}

func TestCSVSiteNameText(t *testing.T) {
	for _, name := range []string{"=1", "  +1", "-1", "@name", "\ttext", " \n=1", "\ufeff＝1", "＋1", "－1", "＠name"} {
		if csvSiteName(name) != "'"+name {
			t.Errorf("unsafe prefix for %q", name)
		}
	}
	for _, name := range []string{"", " Site", "example.com", "A+B", "Name, Inc.", "'=1", "上海站"} {
		if csvSiteName(name) != name {
			t.Errorf("changed a text name %q", name)
		}
	}
}
