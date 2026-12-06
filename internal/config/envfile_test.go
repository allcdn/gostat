package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadEnvFileParsesSupportedSyntax(t *testing.T) {
	clearEnvForTest(t, "GOSTAT_ENV_TEST_PLAIN", "GOSTAT_ENV_TEST_SINGLE", "GOSTAT_ENV_TEST_DOUBLE", "GOSTAT_ENV_TEST_EMPTY")
	path := filepath.Join(t.TempDir(), DefaultEnvFile)
	body := strings.Join([]string{
		"# 注释",
		"",
		"export GOSTAT_ENV_TEST_PLAIN=plain",
		"GOSTAT_ENV_TEST_SINGLE='single value'",
		"GOSTAT_ENV_TEST_DOUBLE=\"double value\"",
		"GOSTAT_ENV_TEST_EMPTY=",
	}, "\n")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSTAT_ENV_FILE", path)

	if err := LoadEnvFile(); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"GOSTAT_ENV_TEST_PLAIN":  "plain",
		"GOSTAT_ENV_TEST_SINGLE": "single value",
		"GOSTAT_ENV_TEST_DOUBLE": "double value",
		"GOSTAT_ENV_TEST_EMPTY":  "",
	} {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestLoadEnvFileKeepsProcessEnvironmentPrecedence(t *testing.T) {
	const key = "GOSTAT_ENV_TEST_PRECEDENCE"
	t.Setenv(key, "from-process")
	path := filepath.Join(t.TempDir(), DefaultEnvFile)
	if err := os.WriteFile(path, []byte(key+"=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOSTAT_ENV_FILE", path)

	if err := LoadEnvFile(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv(key); got != "from-process" {
		t.Fatalf("%s = %q, want process value", key, got)
	}
}

func TestLoadEnvFileAllowsMissingFile(t *testing.T) {
	t.Setenv("GOSTAT_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	if err := LoadEnvFile(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadEnvFileRejectsMalformedInput(t *testing.T) {
	for _, tt := range []struct {
		name, body, want string
	}{
		{"missing equals", "# 第一行\nINVALID\n", "第 2 行"},
		{"unclosed quote", "GOSTAT_ENV_TEST_BAD='value\n", "引号未闭合"},
		{"invalid key", "1INVALID=value\n", "格式无效"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), DefaultEnvFile)
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GOSTAT_ENV_FILE", path)
			err := LoadEnvFile()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func clearEnvForTest(t *testing.T, keys ...string) {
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
