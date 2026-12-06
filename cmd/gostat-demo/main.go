package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/internal/config"
	"gostat/internal/demo"
	"gostat/internal/repository/mariadb"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := config.LoadEnvFile(); err != nil {
		return err
	}
	command := "seed"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		command = os.Args[1]
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	flags := flag.NewFlagSet("gostat-demo", flag.ContinueOnError)
	dsn := flags.String("dsn", os.Getenv("GOSTAT_DB_DSN"), "MariaDB DSN")
	siteID := flags.Int64("site", 1, "explicit demo site id")
	confirmation := flags.String("confirm-target", os.Getenv("GOSTAT_DEMO_CONFIRM_TARGET"), "database:site id for writes outside a dedicated demo database")
	days := flags.Int("days", demo.DefaultDays, "number of local natural days")
	sessions := flags.Int("sessions", demo.DefaultSessions, "sessions per day")
	includeToday := flags.Bool("include-today", true, "include the current local day")
	timeout := flags.Duration("timeout", 15*time.Minute, "maximum time allowed for the import")
	username := flags.String("username", "gostat", "bootstrap admin username (used only for an empty database)")
	password := flags.String("password", "admin123", "bootstrap admin password (used only for an empty database)")
	if err := flags.Parse(os.Args[1:]); err != nil {
		return err
	}
	dedicated, err := validateTarget(command, *dsn, *siteID, *confirmation)
	if err != nil {
		return err
	}
	if *timeout <= 0 {
		return fmt.Errorf("-timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	store, err := mariadb.Open(ctx, *dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	db := store.DB()
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	if command != "status" {
		if err := mariadb.Migrate(ctx, db); err != nil {
			return err
		}
	}

	switch command {
	case "seed", "reset":
		if dedicated {
			if err := store.BootstrapDemoAdmin(ctx, *username, *password); err != nil {
				return err
			}
		}
		result, err := demo.Seed(ctx, db, demo.Options{SiteID: *siteID, Days: *days, Sessions: *sessions, IncludeToday: includeToday})
		if err != nil {
			return err
		}
		printResult(command, result)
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
	}
	return nil
}

func validateTarget(command, dsn string, siteID int64, confirmation string) (bool, error) {
	switch command {
	case "seed", "clean", "reset", "status":
	default:
		return false, fmt.Errorf("unknown command %q; use seed, clean, status or reset", command)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" || siteID <= 0 {
		return false, fmt.Errorf("a MariaDB DSN with an explicit database and a positive site id are required")
	}
	dedicated := strings.HasSuffix(cfg.DBName, "_demo")
	if !dedicated && command != "status" && confirmation != cfg.DBName+":"+strconv.FormatInt(siteID, 10) {
		return false, fmt.Errorf("this operation replaces site data; confirm the database and site with -confirm-target '%s:%d'", cfg.DBName, siteID)
	}
	return dedicated, nil
}

func printResult(action string, result demo.Result) {
	rangeText := "empty"
	if result.Sessions > 0 {
		rangeText = result.StartedAt.Format("2006-01-02") + ".." + result.EndedAt.Add(-time.Second).Format("2006-01-02")
	}
	fmt.Printf("%s site=%d name=%q range=%s sessions=%d page_views=%d\n",
		action, result.SiteID, result.SiteName, rangeText, result.Sessions, result.PageViews)
}
