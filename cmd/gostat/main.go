package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/config"
	"gostat/internal/domain"
	"gostat/internal/geo"
	"gostat/internal/httpapi"
	"gostat/internal/ingest"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
	"gostat/internal/retention"
	"gostat/internal/spiderstats"
	"gostat/internal/worker"
)

func main() {
	production := flag.Bool("production", false, "validate production settings before starting")
	version := flag.Bool("version", false, "print build version and platform")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *version {
		versionText := "(devel)"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
			versionText = info.Main.Version
		}
		fmt.Printf("gostat %s %s/%s %s\n", versionText, runtime.GOOS, runtime.GOARCH, runtime.Version())
		return
	}
	if err := run(*production); err != nil {
		slog.Error("gostat stopped", "error", err)
		os.Exit(1)
	}
}

func run(production bool) error {
	cfg, err := loadConfig(production)
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	connectCtx, cancelConnect := context.WithTimeout(rootCtx, 30*time.Second)
	store, err := mariadb.Open(connectCtx, cfg.DBDSN)
	cancelConnect()
	if err != nil {
		return err
	}
	defer store.Close()
	migrateCtx, cancelMigration := context.WithTimeout(rootCtx, cfg.MigrationTimeout)
	err = mariadb.Migrate(migrateCtx, store.DB())
	cancelMigration()
	if err != nil {
		return err
	}
	startupCtx, cancel := context.WithTimeout(rootCtx, 30*time.Second)
	defer cancel()
	limits, err := store.RuntimeLimits(startupCtx, domain.RuntimeLimits{
		CollectRatePerMinute: cfg.CollectRatePerMinute, CollectPeerRatePerMinute: cfg.CollectPeerRatePerMinute,
		LoginRatePerMinute: cfg.LoginRatePerMinute, QueryRatePerMinute: cfg.QueryRatePerMinute,
		ExportRatePerMinute: cfg.ExportRatePerMinute,
	})
	if err != nil {
		return fmt.Errorf("load runtime limits: %w", err)
	}
	cfg.CollectRatePerMinute = limits.CollectRatePerMinute
	cfg.CollectPeerRatePerMinute = limits.CollectPeerRatePerMinute
	cfg.LoginRatePerMinute = limits.LoginRatePerMinute
	cfg.QueryRatePerMinute = limits.QueryRatePerMinute
	cfg.ExportRatePerMinute = limits.ExportRatePerMinute
	if cfg.AdminBootstrapEnabled {
		if err := store.BootstrapAdmin(startupCtx, cfg.AdminUsername, cfg.AdminPassword, "管理员"); err != nil {
			return err
		}
	}
	queue, err := redisrepo.Open(startupCtx, cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer queue.Close()
	if err := queue.EnsureGroup(startupCtx); err != nil {
		return fmt.Errorf("create redis consumer group: %w", err)
	}
	geoResolver := geo.New(cfg.GeoIPDBPath)
	if err := geoResolver.Load(); err != nil {
		slog.Warn("ipdb unavailable; geo reports will use unknown", "error", err)
	} else {
		loaded, source := geoResolver.Status()
		slog.Info("ipdb loaded", "loaded", loaded, "source", source)
	}

	consumer := worker.Consumer{Store: store}
	var wg sync.WaitGroup
	geoUpdater, err := geo.NewUpdater(geoResolver, cfg.RuntimeConfigPath+".ipdb-update.json")
	if err != nil {
		slog.Warn("read ipdb update settings", "error", err)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		geoUpdater.Run(rootCtx)
	}()
	workerCount := cfg.Workers
	wg.Add(1)
	go func() { defer wg.Done(); spiderstats.Run(rootCtx, store.DB()) }()
	wg.Add(1)
	go func() { defer wg.Done(); store.RunOverviewSessionBackfill(rootCtx) }()
	wg.Add(1)
	go func() { defer wg.Done(); mariadb.RunSiteMetricCoverage(rootCtx, store.DB()) }()
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if err := queue.Consume(rootCtx, fmt.Sprintf("worker-%d", id), consumer.Handle); err != nil && !errors.Is(err, context.Canceled) {
				slog.Error("ingestion worker stopped", "worker", id, "error", err)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := (retention.Service{DB: store.DB()}).Run(rootCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("retention worker stopped", "error", err)
		}
	}()

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: (&httpapi.Server{
			Store: store, Queue: queue, ReportCache: httpapi.NewReportCache(queue.Client(), cfg.SessionSecret+"\x00"+cfg.DBDSN), Geo: geoResolver, GeoUpdater: geoUpdater,
			Processor: ingest.Processor{HMACSecret: []byte(cfg.IPHMACSecret)},
			Analytics: analytics.NewWithBaseURL(store.DB(), cfg.BaseURL), SessionKey: cfg.SessionSecret,
			BaseURL:       cfg.BaseURL,
			SecureCookies: cfg.SecureCookies, TrustProxyHeaders: cfg.TrustProxyHeaders,
			TrustedProxyCIDRs: cfg.TrustedProxyCIDRs, CollectPeerRatePerMinute: cfg.CollectPeerRatePerMinute,
			CollectRatePerMinute: cfg.CollectRatePerMinute, LoginRatePerMinute: cfg.LoginRatePerMinute,
			QueryRatePerMinute: cfg.QueryRatePerMinute, ExportRatePerMinute: cfg.ExportRatePerMinute,
			MetricsToken: cfg.MetricsToken, Workers: cfg.Workers,
			RuntimeConfigPath: cfg.RuntimeConfigPath,
			DBDSN:             cfg.DBDSN, RedisAddr: cfg.RedisAddr, RedisPassword: cfg.RedisPassword, RedisDB: cfg.RedisDB,
			GeoIPDBPath: cfg.GeoIPDBPath,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("gostat listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	var serveErr error
	select {
	case err := <-errCh:
		serveErr = err
	case <-rootCtx.Done():
	}
	stop()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Warn("http shutdown failed", "error", err)
		serveErr = errors.Join(serveErr, fmt.Errorf("shutdown HTTP server: %w", err))
	}
	wg.Wait()
	return serveErr
}

func loadConfig(production bool) (config.Config, error) {
	if err := config.LoadEnvFile(); err != nil {
		return config.Config{}, fmt.Errorf("load configuration file: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return config.Config{}, err
	}
	if production {
		if err := cfg.ValidateProduction(); err != nil {
			return config.Config{}, err
		}
	}
	return cfg, nil
}
