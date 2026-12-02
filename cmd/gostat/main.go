package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/config"
	"gostat/internal/geo"
	"gostat/internal/httpapi"
	"gostat/internal/ingest"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
	"gostat/internal/retention"
	"gostat/internal/worker"
)

func main() {
	if err := run(); err != nil {
		slog.Error("gostat stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	startupCtx, cancel := context.WithTimeout(rootCtx, 30*time.Second)
	defer cancel()

	store, err := mariadb.Open(startupCtx, cfg.DBDSN)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := mariadb.Migrate(startupCtx, store.DB()); err != nil {
		return err
	}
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
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_ = queue.Consume(rootCtx, fmt.Sprintf("worker-%d", id), consumer.Handle)
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := (retention.Service{DB: store.DB(), Store: store}).Run(rootCtx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("retention worker stopped", "error", err)
		}
	}()

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: (&httpapi.Server{
			Store: store, Queue: queue, Geo: geoResolver, GeoUpdater: geoUpdater,
			Processor: ingest.Processor{HMACSecret: []byte(cfg.IPHMACSecret)},
			Analytics: analytics.NewWithBaseURL(store.DB(), cfg.BaseURL), SessionKey: cfg.SessionSecret,
			BaseURL:       cfg.BaseURL,
			SecureCookies: cfg.SecureCookies, TrustProxyHeaders: cfg.TrustProxyHeaders,
			CollectRatePerMinute: cfg.CollectRatePerMinute, LoginRatePerMinute: cfg.LoginRatePerMinute,
			MetricsToken: cfg.MetricsToken, Workers: cfg.Workers,
			RuntimeConfigPath: cfg.RuntimeConfigPath,
			DBDSN:             cfg.DBDSN, RedisAddr: cfg.RedisAddr, RedisPassword: cfg.RedisPassword, RedisDB: cfg.RedisDB,
			GeoIPDBPath: cfg.GeoIPDBPath,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("gostat listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-rootCtx.Done():
	}
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Warn("http shutdown failed", "error", err)
	}
	wg.Wait()
	return nil
}
