package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mysql "github.com/go-sql-driver/mysql"
)

type DatabaseSettings struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"-"`
	options  string
}

type RedisSettings struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	DB       int    `json:"db"`
	Password string `json:"-"`
}

type RuntimeSettings struct {
	Database    DatabaseSettings `json:"database"`
	Redis       RedisSettings    `json:"redis"`
	GeoIPDBPath string           `json:"geo_ipdb_path"`
}

type runtimeFile struct {
	DBDSN         string  `json:"db_dsn,omitempty"`
	RedisAddr     string  `json:"redis_addr,omitempty"`
	RedisPassword *string `json:"redis_password,omitempty"`
	RedisDB       *int    `json:"redis_db,omitempty"`
	GeoIPDBPath   string  `json:"geo_ipdb_path,omitempty"`
}

func ApplyRuntimeFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read runtime config: %w", err)
	}
	var file runtimeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("parse runtime config: %w", err)
	}
	if value := strings.TrimSpace(file.DBDSN); value != "" {
		cfg.DBDSN = value
	}
	if value := strings.TrimSpace(file.RedisAddr); value != "" {
		cfg.RedisAddr = value
	}
	if file.RedisPassword != nil {
		cfg.RedisPassword = *file.RedisPassword
	}
	if file.RedisDB != nil {
		cfg.RedisDB = *file.RedisDB
	}
	if value := strings.TrimSpace(file.GeoIPDBPath); value != "" {
		cfg.GeoIPDBPath = value
	}
	return nil
}

func RuntimeSettingsFromConfig(cfg Config) (RuntimeSettings, error) {
	database, err := DatabaseAddress(cfg.DBDSN)
	if err != nil {
		return RuntimeSettings{}, err
	}
	redis, err := RedisAddress(cfg.RedisAddr)
	if err != nil {
		return RuntimeSettings{}, err
	}
	redis.Password = cfg.RedisPassword
	redis.DB = cfg.RedisDB
	return RuntimeSettings{
		Database:    database,
		Redis:       redis,
		GeoIPDBPath: cfg.GeoIPDBPath,
	}, nil
}

func DatabaseAddress(dsn string) (DatabaseSettings, error) {
	parsed, err := mysql.ParseDSN(strings.TrimSpace(dsn))
	if err != nil {
		return DatabaseSettings{}, err
	}
	if parsed.Net == "unix" {
		return DatabaseSettings{Host: parsed.Addr, Port: 3306, Name: parsed.DBName, User: parsed.User, Password: parsed.Passwd, options: parsed.FormatDSN()}, nil
	}
	if parsed.Net != "tcp" && parsed.Net != "tcp4" && parsed.Net != "tcp6" {
		return DatabaseSettings{}, errors.New("数据库连接协议无效")
	}
	host, port, err := splitAddress(parsed.Addr, 3306)
	if err != nil {
		return DatabaseSettings{}, err
	}
	return DatabaseSettings{
		Host: host, Port: port, Name: parsed.DBName, User: parsed.User, Password: parsed.Passwd, options: parsed.FormatDSN(),
	}, nil
}

func RedisAddress(addr string) (RedisSettings, error) {
	host, port, err := splitAddress(addr, 6379)
	if err != nil {
		return RedisSettings{}, err
	}
	return RedisSettings{Host: host, Port: port}, nil
}

func BuildDatabaseDSN(settings DatabaseSettings) (string, error) {
	settings.Host = strings.TrimSpace(settings.Host)
	settings.Name = strings.TrimSpace(settings.Name)
	settings.User = strings.TrimSpace(settings.User)
	if settings.Host == "" || settings.Port < 1 || settings.Port > 65535 {
		return "", errors.New("数据库主机和端口无效")
	}
	if settings.Name == "" || settings.User == "" || strings.Contains(settings.User, ":") {
		return "", errors.New("数据库名称或用户名无效")
	}
	cfg := mysql.NewConfig()
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.InterpolateParams = true
	if err := cfg.Apply(mysql.Charset("utf8mb4", "")); err != nil {
		return "", err
	}
	if settings.options != "" {
		var err error
		cfg, err = mysql.ParseDSN(settings.options)
		if err != nil {
			return "", errors.New("数据库连接参数无效")
		}
	}
	cfg.User, cfg.Passwd, cfg.DBName = settings.User, settings.Password, settings.Name
	if filepath.IsAbs(settings.Host) {
		cfg.Net, cfg.Addr = "unix", settings.Host
	} else {
		if !validHost(settings.Host) {
			return "", errors.New("数据库主机无效")
		}
		if cfg.Net != "tcp4" && cfg.Net != "tcp6" {
			cfg.Net = "tcp"
		}
		cfg.Addr = net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))
	}
	dsn := cfg.FormatDSN()
	if _, err := mysql.ParseDSN(dsn); err != nil {
		return "", errors.New("数据库连接参数无效")
	}
	return dsn, nil
}

func (s *DatabaseSettings) KeepConnectionOptions(current DatabaseSettings) {
	s.options = current.options
}

func BuildRedisAddress(settings RedisSettings) (string, error) {
	settings.Host = strings.TrimSpace(settings.Host)
	if !validHost(settings.Host) || settings.Port < 1 || settings.Port > 65535 {
		return "", errors.New("Redis 主机和端口无效")
	}
	if settings.DB < 0 {
		return "", errors.New("Redis 数据库编号不能为负数")
	}
	return net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port)), nil
}

func validHost(host string) bool {
	return net.ParseIP(host) != nil || (host != "" && !strings.ContainsAny(host, ":/\\[]()@?# \t\r\n"))
}

func SaveRuntimeSettings(path string, settings RuntimeSettings) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("运行配置文件路径不能为空")
	}
	dsn, err := BuildDatabaseDSN(settings.Database)
	if err != nil {
		return err
	}
	redisAddr, err := BuildRedisAddress(settings.Redis)
	if err != nil {
		return err
	}
	redisDB := settings.Redis.DB
	file := runtimeFile{
		DBDSN: dsn, RedisAddr: redisAddr, RedisPassword: &settings.Redis.Password,
		RedisDB: &redisDB, GeoIPDBPath: strings.TrimSpace(settings.GeoIPDBPath),
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".runtime-config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func splitAddress(value string, fallbackPort int) (string, int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", 0, errors.New("地址不能为空")
	}
	host, portText, err := net.SplitHostPort(value)
	if err != nil {
		if !validHost(value) {
			return "", 0, errors.New("连接地址无效")
		}
		host = value
		portText = strconv.Itoa(fallbackPort)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, errors.New("端口无效")
	}
	return strings.Trim(host, "[]"), port, nil
}
