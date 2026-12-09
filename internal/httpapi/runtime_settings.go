package httpapi

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"gostat/internal/config"
	"gostat/internal/geo"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
)

func (s *Server) configuredConnections() (config.RuntimeSettings, bool, error) {
	active := config.Config{
		DBDSN: s.DBDSN, RedisAddr: s.RedisAddr, RedisPassword: s.RedisPassword, RedisDB: s.RedisDB,
		GeoIPDBPath: s.GeoIPDBPath,
	}
	saved := active
	if err := config.ApplyRuntimeFile(&saved, s.RuntimeConfigPath); err != nil {
		return config.RuntimeSettings{}, false, err
	}
	settings, err := config.RuntimeSettingsFromConfig(saved)
	if err != nil {
		return config.RuntimeSettings{}, false, err
	}
	current, err := config.RuntimeSettingsFromConfig(active)
	return settings, current != settings, err
}

func (s *Server) runtimeSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, pending, err := s.configuredConnections()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "runtime_settings_error", "读取连接设置失败，请刷新页面后重试")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		config.RuntimeSettings
		RestartRequired bool `json:"restart_required"`
	}{settings, pending})
}

func (s *Server) testRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	settings, ok := s.runtimeSettingsInput(w, r)
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"checks": testRuntimeConnections(r.Context(), settings)})
	}
}

func (s *Server) saveRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	s.runtimeSettingsMu.Lock()
	defer s.runtimeSettingsMu.Unlock()
	settings, ok := s.runtimeSettingsInput(w, r)
	if !ok {
		return
	}
	checks := testRuntimeConnections(r.Context(), settings)
	for _, result := range checks {
		if !result.OK {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "runtime_check_failed", "message": "连接测试未通过，配置尚未保存",
				"request_id": w.Header().Get("X-Request-ID"), "checks": checks,
			})
			return
		}
	}
	if strings.TrimSpace(s.RuntimeConfigPath) == "" {
		jsonError(w, http.StatusInternalServerError, "runtime_settings_error", "运行配置保存路径未设置，请检查服务端环境配置")
		return
	}
	if err := config.SaveRuntimeSettings(s.RuntimeConfigPath, settings); err != nil {
		jsonError(w, http.StatusInternalServerError, "runtime_settings_error", "保存连接设置失败，请稍后重试")
		return
	}
	_, pending, err := s.configuredConnections()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "runtime_settings_error", "连接设置已写入，但读取确认失败，请刷新后检查")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "runtime.connections.update", "global", 0, `{"restart_required":`+strconv.FormatBool(pending)+`}`)
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "restart_required": pending, "checks": checks})
}

func (s *Server) runtimeSettingsInput(w http.ResponseWriter, r *http.Request) (config.RuntimeSettings, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	current, _, err := s.configuredConnections()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "runtime_settings_error", "读取连接设置失败，请刷新页面后重试")
		return config.RuntimeSettings{}, false
	}
	settings, err := decodeRuntimeSettings(r, current)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_runtime_settings", "连接设置格式无效，请检查填写内容")
		return config.RuntimeSettings{}, false
	}
	return settings, true
}

type runtimeCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func testRuntimeConnections(ctx context.Context, settings config.RuntimeSettings) []runtimeCheck {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	checks := make([]runtimeCheck, 0, 3)
	dsn, err := config.BuildDatabaseDSN(settings.Database)
	if err != nil {
		checks = append(checks, runtimeCheck{Name: "database", OK: false, Message: "MariaDB 连接参数无效，请检查主机、端口、数据库名和用户名"})
	} else {
		db, openErr := mariadb.Open(ctx, dsn)
		if openErr != nil {
			checks = append(checks, runtimeCheck{Name: "database", OK: false, Message: "MariaDB 连接失败，请检查地址、账号、密码和访问权限"})
		} else {
			checks = append(checks, runtimeCheck{Name: "database", OK: true, Message: "MariaDB 连接成功"})
			_ = db.Close()
		}
	}
	redisAddr, err := config.BuildRedisAddress(settings.Redis)
	if err != nil {
		checks = append(checks, runtimeCheck{Name: "redis", OK: false, Message: "Redis 连接参数无效，请检查主机、端口和数据库编号"})
	} else {
		queue, openErr := redisrepo.Open(ctx, redisAddr, settings.Redis.Password, settings.Redis.DB)
		if openErr != nil {
			checks = append(checks, runtimeCheck{Name: "redis", OK: false, Message: "Redis 连接失败，请检查地址、密码和访问权限"})
		} else {
			checks = append(checks, runtimeCheck{Name: "redis", OK: true, Message: "Redis 连接成功"})
			_ = queue.Close()
		}
	}
	if info, err := os.Stat(settings.GeoIPDBPath); err != nil || !info.Mode().IsRegular() {
		checks = append(checks, runtimeCheck{Name: "geo_ipdb", OK: false, Message: "IP 地址库文件不存在或不可读，请检查路径和文件权限"})
	} else if err := geo.New(settings.GeoIPDBPath).Load(); err != nil {
		checks = append(checks, runtimeCheck{Name: "geo_ipdb", OK: false, Message: "IP 地址库格式无法读取，请确认使用 QQWry IPDB 标准版"})
	} else {
		checks = append(checks, runtimeCheck{Name: "geo_ipdb", OK: true, Message: "IP 地址库可正常读取"})
	}
	return checks
}

func decodeRuntimeSettings(r *http.Request, current config.RuntimeSettings) (config.RuntimeSettings, error) {
	var body struct {
		Database struct {
			Host          string `json:"host"`
			Port          int    `json:"port"`
			Name          string `json:"name"`
			User          string `json:"user"`
			Password      string `json:"password"`
			ClearPassword bool   `json:"clear_password"`
		} `json:"database"`
		Redis struct {
			Host          string `json:"host"`
			Port          int    `json:"port"`
			DB            int    `json:"db"`
			Password      string `json:"password"`
			ClearPassword bool   `json:"clear_password"`
		} `json:"redis"`
		GeoIPDBPath string `json:"geo_ipdb_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		return config.RuntimeSettings{}, err
	}
	body.Database.Host = strings.TrimSpace(body.Database.Host)
	body.Database.Name = strings.TrimSpace(body.Database.Name)
	body.Database.User = strings.TrimSpace(body.Database.User)
	body.Redis.Host = strings.TrimSpace(body.Redis.Host)
	body.GeoIPDBPath = strings.TrimSpace(body.GeoIPDBPath)
	settings := config.RuntimeSettings{
		Database: config.DatabaseSettings{
			Host: body.Database.Host, Port: body.Database.Port, Name: body.Database.Name,
			User: body.Database.User, Password: body.Database.Password,
		},
		Redis: config.RedisSettings{
			Host: body.Redis.Host, Port: body.Redis.Port, DB: body.Redis.DB, Password: body.Redis.Password,
		},
		GeoIPDBPath: body.GeoIPDBPath,
	}
	sameDatabase := settings.Database.Host == current.Database.Host && settings.Database.Port == current.Database.Port &&
		settings.Database.User == current.Database.User && settings.Database.Name == current.Database.Name
	if sameDatabase {
		settings.Database.KeepConnectionOptions(current.Database)
	}
	if body.Database.ClearPassword {
		settings.Database.Password = ""
	} else if sameDatabase && settings.Database.Password == "" {
		settings.Database.Password = current.Database.Password
	}
	if body.Redis.ClearPassword {
		settings.Redis.Password = ""
	} else if settings.Redis.Host == current.Redis.Host && settings.Redis.Port == current.Redis.Port && settings.Redis.Password == "" {
		settings.Redis.Password = current.Redis.Password
	}
	return settings, nil
}
