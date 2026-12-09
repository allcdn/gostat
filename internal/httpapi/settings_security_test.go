package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gostat/internal/config"
	"gostat/internal/domain"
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

func TestSavingEquivalentConnectionsDoesNotRequireRestart(t *testing.T) {
	s := &Server{
		DBDSN:     "owner:fixture@tcp(db:3306)/stats?loc=UTC&timeout=2s&parseTime=true&charset=utf8mb4",
		RedisAddr: "cache:6379", RuntimeConfigPath: t.TempDir() + "/connections.json",
	}
	settings, pending, err := s.configuredConnections()
	if err != nil || pending {
		t.Fatalf("initial restart_required=%t, err=%v", pending, err)
	}
	if err := config.SaveRuntimeSettings(s.RuntimeConfigPath, settings); err != nil {
		t.Fatal(err)
	}
	_, pending, err = s.configuredConnections()
	if err != nil || pending {
		t.Fatalf("unchanged connections: restart_required=%t, err=%v", pending, err)
	}
	settings.Database.Password = "updated-fixture"
	if err := config.SaveRuntimeSettings(s.RuntimeConfigPath, settings); err != nil {
		t.Fatal(err)
	}
	if _, pending, err := s.configuredConnections(); err != nil || !pending {
		t.Fatalf("changed credential: restart_required=%t, err=%v", pending, err)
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

func TestNewPasswordLengthUsesUTF8Bytes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
		valid    bool
	}{
		{"seven ASCII bytes", "1234567", false},
		{"eight ASCII bytes", "12345678", true},
		{"seventy-two ASCII bytes", strings.Repeat("a", 72), true},
		{"seventy-three ASCII bytes", strings.Repeat("a", 73), false},
		{"two Chinese characters", "密码", false},
		{"three Chinese characters", "统计码", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validNewPassword(tc.password); got != tc.valid {
				t.Fatalf("validNewPassword(%q) = %t, want %t", tc.password, got, tc.valid)
			}
		})
	}
}

func TestRuntimeLimitsValidation(t *testing.T) {
	valid := domain.RuntimeLimits{
		CollectRatePerMinute: 600, CollectPeerRatePerMinute: 240000,
		LoginRatePerMinute: 20, QueryRatePerMinute: 240, ExportRatePerMinute: 12,
	}
	if err := validateRuntimeLimits(valid); err != nil {
		t.Fatal(err)
	}
	for _, limits := range []domain.RuntimeLimits{
		{CollectRatePerMinute: 0, CollectPeerRatePerMinute: 1, LoginRatePerMinute: 1, QueryRatePerMinute: 1, ExportRatePerMinute: 1},
		{CollectRatePerMinute: 1, CollectPeerRatePerMinute: -1, LoginRatePerMinute: 1, QueryRatePerMinute: 1, ExportRatePerMinute: 1},
		{CollectRatePerMinute: 1, CollectPeerRatePerMinute: 1, LoginRatePerMinute: 100001, QueryRatePerMinute: 1, ExportRatePerMinute: 1},
	} {
		if err := validateRuntimeLimits(limits); err == nil {
			t.Fatalf("accepted invalid runtime limits %+v", limits)
		}
	}
}

func TestUsageWindowTracksMinuteAndResets(t *testing.T) {
	var usage usageWindow
	now := time.Date(2026, 12, 6, 8, 0, 20, 0, time.UTC)
	usage.record("a", true, now)
	usage.record("a", true, now)
	usage.record("b", true, now)
	usage.record("c", false, now)
	view := usage.snapshot(3, now)
	if view.Approved != 3 || view.Rejected != 1 || view.ActiveKeys != 2 ||
		view.PeakKeyRequests != 2 || view.Remaining != 1 || view.Utilization != 2.0/3.0 {
		t.Fatalf("usage = %+v", view)
	}
	view = usage.snapshot(3, now.Add(time.Minute))
	if view.Approved != 0 || view.Rejected != 0 || view.Remaining != 3 {
		t.Fatalf("expired usage = %+v", view)
	}
}
