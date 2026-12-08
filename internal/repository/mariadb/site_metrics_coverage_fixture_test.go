//go:build integration

package mariadb

import (
	"testing"
	"testing/fstest"

	"gostat/migrations"
)

// 复用已隔离的 024 升级库，用正式迁移器推进到 025，保留没有 026 表和触发器的写入环境。
func OpenSiteMetrics025ForTest(t *testing.T) *Store {
	t.Helper()
	repo, _ := OpenOverview024ForTest(t)
	const name = "025_overview_session_hours.sql"
	body, err := migrations.Files.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateFiles(t.Context(), repo.db, fstest.MapFS{name: &fstest.MapFile{Data: body}}); err != nil {
		t.Fatal(err)
	}
	return repo
}
