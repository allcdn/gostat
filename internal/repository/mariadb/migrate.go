package mariadb

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"gostat/migrations"
)

func Migrate(ctx context.Context, db *sql.DB) error {
	if err := migrateFiles(ctx, db, migrations.Files); err != nil {
		return err
	}
	if _, err := EnsureDailyPartitions(ctx, db, time.Now()); err != nil {
		return fmt.Errorf("ensure daily partitions: %w", err)
	}
	return nil
}

func migrateFiles(ctx context.Context, db *sql.DB, files fs.FS) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version VARCHAR(128) NOT NULL PRIMARY KEY,
		applied_at DATETIME(3) NOT NULL
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var lock sql.NullInt64
	// 分区和索引迁移可能需要重建大表，多实例启动时给首个实例留足执行时间。
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK('gostat_schema_migrations', 600)`).Scan(&lock); err != nil {
		return fmt.Errorf("acquire migration lock: %w", err)
	}
	if !lock.Valid || lock.Int64 != 1 {
		return fmt.Errorf("acquire migration lock: timeout")
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(release, `SELECT RELEASE_LOCK('gostat_schema_migrations')`)
	}()
	entries, err := fs.Glob(files, "*.sql")
	if err != nil {
		return fmt.Errorf("glob migrations: %w", err)
	}
	sort.Strings(entries)
	convergesDaily := false
	for _, name := range entries {
		if strings.TrimSuffix(name, ".sql") == "029_daily_time_partitions" {
			convergesDaily = true
			break
		}
	}
	for _, name := range entries {
		version := strings.TrimSuffix(name, ".sql")
		var exists int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if exists > 0 {
			continue
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", version, err)
		}
		for _, statement := range migrationStatements(string(body)) {
			if strings.TrimSpace(statement) == "" {
				continue
			}
			if convergesDaily && supersededInitialTimePartition(version, statement) {
				continue
			}
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("apply migration %s: %w", version, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, UTC_TIMESTAMP(3))`, version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}

func supersededInitialTimePartition(version, statement string) bool {
	if version != "027_database_partitioning" {
		return false
	}
	normalized := strings.Join(strings.Fields(statement), " ")
	for _, table := range timePartitionTables {
		if strings.HasPrefix(normalized, "ALTER TABLE "+table.name+" PARTITION BY RANGE COLUMNS(") {
			return true
		}
	}
	return false
}

func splitSQL(input string) []string {
	parts := make([]string, 0, 32)
	var current strings.Builder
	inSingle, inDouble, escaped := false, false, false
	for _, r := range input {
		if escaped {
			current.WriteRune(r)
			escaped = false
			continue
		}
		if (inSingle || inDouble) && r == '\\' {
			current.WriteRune(r)
			escaped = true
			continue
		}
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case ';':
			if !inSingle && !inDouble {
				parts = append(parts, current.String())
				current.Reset()
				continue
			}
		}
		current.WriteRune(r)
	}
	if strings.TrimSpace(current.String()) != "" {
		parts = append(parts, current.String())
	}
	return parts
}

func migrationStatements(input string) []string {
	return splitSQL(input)
}
