package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

const DefaultEnvFile = "gostat.env"

// LoadEnvFile 读取默认配置文件。进程环境变量优先于文件中的同名配置。
func LoadEnvFile() error {
	path := strings.TrimSpace(os.Getenv("GOSTAT_ENV_FILE"))
	if path == "" {
		path = DefaultEnvFile
	}
	return loadEnvFile(path)
}

func loadEnvFile(path string) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("打开配置文件失败：%w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := scanner.Text()
		if lineNumber == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export") && len(line) > len("export") &&
			(line[len("export")] == ' ' || line[len("export")] == '\t') {
			line = strings.TrimSpace(line[len("export"):])
		}

		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !validEnvKey(key) {
			return fmt.Errorf("%s 第 %d 行格式无效，应为 KEY=VALUE", path, lineNumber)
		}
		value, err = parseEnvValue(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("%s 第 %d 行：%w", path, lineNumber, err)
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("设置配置项 %s 失败：%w", key, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("读取配置文件失败：%w", err)
	}
	return nil
}

func validEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		ch := key[i]
		if ch == '_' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || i > 0 && ch >= '0' && ch <= '9' {
			continue
		}
		return false
	}
	return true
}

func parseEnvValue(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if value[0] != '\'' && value[0] != '"' {
		return value, nil
	}
	if len(value) < 2 || value[len(value)-1] != value[0] {
		return "", errors.New("引号未闭合")
	}
	return value[1 : len(value)-1], nil
}
