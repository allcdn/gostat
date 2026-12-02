package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"golang.org/x/crypto/bcrypt"
	"gostat/internal/demo"
	"gostat/internal/repository/mariadb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	command := "seed"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		command = os.Args[1]
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	flags := flag.NewFlagSet("gostat-demo", flag.ContinueOnError)
	dsn := flags.String("dsn", os.Getenv("GOSTAT_DB_DSN"), "MariaDB DSN")
	siteID := flags.Int64("site", 1, "explicit demo site id")
	days := flags.Int("days", demo.DefaultDays, "number of local natural days")
	sessions := flags.Int("sessions", demo.DefaultSessions, "sessions per day")
	includeToday := flags.Bool("include-today", true, "include the current local day")
	timeout := flags.Duration("timeout", 15*time.Minute, "maximum time allowed for the import")
	username := flags.String("username", "gostat", "bootstrap admin username (used only for an empty database)")
	password := flags.String("password", "admin123", "bootstrap admin password (used only for an empty database)")
	if err := flags.Parse(os.Args[1:]); err != nil {
		return err
	}
	if strings.TrimSpace(*dsn) == "" {
		return fmt.Errorf("GOSTAT_DB_DSN or -dsn is required")
	}
	db, err := sql.Open("mysql", *dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	if *timeout <= 0 {
		return fmt.Errorf("-timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("connect MariaDB: %w", err)
	}
	if err := mariadb.Migrate(ctx, db); err != nil {
		return err
	}
	if *username == "" || *password == "" {
		return fmt.Errorf("-username and -password are required")
	}

	switch command {
	case "seed":
		if err := bootstrapAdmin(ctx, db, *username, *password); err != nil {
			return err
		}
		result, err := demo.Seed(ctx, db, demo.Options{SiteID: *siteID, Days: *days, Sessions: *sessions, IncludeToday: includeToday})
		if err != nil {
			return err
		}
		printResult("seeded", result)
	case "clean":
		if err := demo.Clean(ctx, db, *siteID); err != nil {
			return err
		}
		fmt.Printf("cleaned site=%d\n", *siteID)
	case "status":
		result, err := demo.Status(ctx, db, *siteID)
		if err != nil {
			return err
		}
		printResult("status", result)
	case "reset":
		if err := bootstrapAdmin(ctx, db, *username, *password); err != nil {
			return err
		}
		if err := demo.Clean(ctx, db, *siteID); err != nil {
			return err
		}
		result, err := demo.Seed(ctx, db, demo.Options{SiteID: *siteID, Days: *days, Sessions: *sessions, IncludeToday: includeToday})
		if err != nil {
			return err
		}
		printResult("reset", result)
	default:
		return fmt.Errorf("unknown command %q; use seed, clean, status or reset", command)
	}
	return nil
}

func printResult(action string, result demo.Result) {
	rangeText := "empty"
	if result.Sessions > 0 {
		rangeText = result.StartedAt.Format("2006-01-02") + ".." + result.EndedAt.Add(-time.Second).Format("2006-01-02")
	}
	fmt.Printf("%s site=%d name=%q range=%s sessions=%d page_views=%d\n",
		action, result.SiteID, result.SiteName, rangeText, result.Sessions, result.PageViews)
}

func bootstrapAdmin(ctx context.Context, db *sql.DB, username, password string) error {
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO users(username,name,password_hash,created_at,updated_at) VALUES(?,?,?,?,?)`,
		strings.TrimSpace(username), "测试管理员", hash, now, now)
	if err != nil {
		return err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	site, err := tx.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES(?,?,?,?,?,?)`, "测试站点[demo]", "demo.gostat.local", "Asia/Shanghai", "0123456789abcdef0123456789abcdef", now, now)
	if err != nil {
		return err
	}
	siteID, err := site.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_members(site_id,user_id,role,created_at) VALUES(?,?,?,?)`, siteID, userID, "owner", now); err != nil {
		return err
	}
	return tx.Commit()
}
