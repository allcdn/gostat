//go:build integration

package mariadb

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"gostat/internal/domain"
)

func TestFreshDatabaseMigration(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_FRESH_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_FRESH_DSN is not set")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	columns, err := db.QueryContext(ctx, `SHOW COLUMNS FROM users`)
	if err != nil {
		t.Fatal(err)
	}
	defer columns.Close()
	foundUsername := false
	for columns.Next() {
		var field, columnType string
		var nullable, key string
		var defaultValue sql.NullString
		var extra string
		if err := columns.Scan(&field, &columnType, &nullable, &key, &defaultValue, &extra); err != nil {
			t.Fatal(err)
		}
		if field == "username" {
			foundUsername = true
		}
		if field == "email" {
			t.Fatal("fresh database still has email column")
		}
	}
	if !foundUsername {
		t.Fatal("fresh database missing username column")
	}
	store := &Store{db: db}
	settings, err := store.GlobalSettings(ctx)
	if err != nil {
		t.Fatalf("read default global settings: %v", err)
	}
	want := domain.DefaultGlobalSettings()
	if settings.RawEventRetentionDays != want.RawEventRetentionDays ||
		settings.DetailRetentionDays != want.DetailRetentionDays ||
		settings.AggregateRetentionDays != want.AggregateRetentionDays ||
		settings.IPFactRetentionDays != want.IPFactRetentionDays ||
		settings.VisitorRetentionDays != want.VisitorRetentionDays {
		t.Fatalf("default global settings = %+v, want %+v", settings, want)
	}

	updated := domain.GlobalSettings{
		RawEventRetentionDays:  120,
		DetailRetentionDays:    240,
		AggregateRetentionDays: 365,
		IPFactRetentionDays:    60,
		VisitorRetentionDays:   730,
	}
	if err := store.UpdateGlobalSettings(ctx, updated); err != nil {
		t.Fatalf("update global settings: %v", err)
	}
	settings, err = store.GlobalSettings(ctx)
	if err != nil {
		t.Fatalf("read updated global settings: %v", err)
	}
	if settings.RawEventRetentionDays != updated.RawEventRetentionDays ||
		settings.DetailRetentionDays != updated.DetailRetentionDays ||
		settings.AggregateRetentionDays != updated.AggregateRetentionDays ||
		settings.IPFactRetentionDays != updated.IPFactRetentionDays ||
		settings.VisitorRetentionDays != updated.VisitorRetentionDays {
		t.Fatalf("updated global settings = %+v, want %+v", settings, updated)
	}
}
