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
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"gostat/internal/analytics"
	"gostat/internal/config"
	"gostat/internal/domain"
	"gostat/internal/geo"
	"gostat/internal/hotstats"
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
	if production {
		warnInsecureProductionPermissions(cfg)
	}
	slog.Info("runtime mode", "redis_aggregation", cfg.RedisAggregation, "workers", cfg.Workers)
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
	if production && cfg.RedisAggregation {
		if err := queue.ValidatePersistence(startupCtx); err != nil {
			return fmt.Errorf("validate Redis persistence: %w", err)
		}
	}
	if err := queue.EnsureGroup(startupCtx); err != nil {
		return fmt.Errorf("create redis consumer group: %w", err)
	}
	refreshSites := func(ctx context.Context) error {
		return store.RefreshSiteConfigs(ctx, queue.ReplaceSiteCache)
	}
	if err := refreshSites(startupCtx); err != nil {
		return fmt.Errorf("warm site cache: %w", err)
	}
	geoResolver := geo.New(cfg.GeoIPDBPath)
	if err := geoResolver.Load(); err != nil {
		slog.Warn("ipdb unavailable; geo reports will use unknown", "error", err)
	} else {
		loaded, source := geoResolver.Status()
		slog.Info("ipdb loaded", "loaded", loaded, "source", source)
	}

	var hotStore *hotstats.Store
	var flusher *hotstats.Flusher
	if cfg.RedisAggregation {
		hotStore = hotstats.New(queue.Client(), hotstats.Options{
			DetailTTL:    cfg.RedisDetailTTL,
			AggregateTTL: cfg.RedisAggregateTTL,
			DedupeTTL:    cfg.RedisDedupeTTL,
		})
		flusher = hotstats.NewFlusher(queue.Client(), store.DB(), "gostat").SetTiming(5*time.Second, cfg.RedisFlushInterval)
		// 升级前的热聚合键没有会话质量字段；在 HTTP 监听和消费者启动前
		// 从仍有明细的会话索引补一次，避免旧站点当天继续显示“—”。
		backfillCtx, cancelBackfill := context.WithTimeout(rootCtx, 2*time.Minute)
		sites, backfillErr := store.AllSiteConfigs(backfillCtx)
		if backfillErr == nil {
			result, err := hotStore.BackfillCardSnapshots(backfillCtx, sites)
			if err != nil {
				slog.Warn("概况会话质量补录未完成", "error", err)
			} else if result.Sites > 0 {
				slog.Info("概况会话质量补录完成", "sites", result.Sites,
					"completed", result.Completed, "incomplete", result.Incomplete)
			}
		} else {
			slog.Warn("读取站点目录失败，跳过概况会话质量补录", "error", backfillErr)
		}
		cancelBackfill()
	}
	consumer := worker.Consumer{Store: store, Hot: hotStore}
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
	wg.Add(1)
	go func() {
		defer wg.Done()
		queue.RunSiteCacheRefresh(rootCtx, refreshSites)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := queue.NormalizeTTLs(rootCtx, redisrepo.TTLPolicy{
			DetailTTL: cfg.RedisDetailTTL, AggregateTTL: cfg.RedisAggregateTTL,
			DedupeTTL: cfg.RedisDedupeTTL,
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("Redis TTL 归一化未完成，重启后会重试", "error", err)
		}
	}()
	if flusher != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			flusher.Run(rootCtx)
		}()
	}
	workerCount := cfg.Workers
	wg.Add(1)
	go func() { defer wg.Done(); store.RunOverviewSessionBackfill(rootCtx) }()
	if cfg.RedisAggregation {
		wg.Add(1)
		go func() { defer wg.Done(); runHotCardBackfill(rootCtx, store, hotStore) }()
	}
	if !cfg.RedisAggregation {
		wg.Add(1)
		go func() { defer wg.Done(); spiderstats.Run(rootCtx, store.DB()) }()
		wg.Add(1)
		go func() { defer wg.Done(); mariadb.RunSiteMetricCoverage(rootCtx, store.DB()) }()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		mariadb.RunDailyPartitionMaintenance(rootCtx, store.DB(), 24*time.Hour)
	}()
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

	analyticsStore := analytics.NewWithBaseURL(store.DB(), cfg.BaseURL)
	if cfg.RedisAggregation {
		analyticsStore.EnableHLLOnly().WithHotReader(hotStore)
	}
	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: (&httpapi.Server{
			Store: store, Queue: queue, ReportCache: httpapi.NewReportCache(queue.Client(), cfg.SessionSecret+"\x00"+cfg.DBDSN+"\x00"+fmt.Sprint(cfg.RedisAggregation)), Geo: geoResolver, GeoUpdater: geoUpdater,
			Processor: ingest.Processor{HMACSecret: []byte(cfg.IPHMACSecret)},
			Analytics: analyticsStore, SessionKey: cfg.SessionSecret,
			BaseURL:       cfg.BaseURL,
			SecureCookies: cfg.SecureCookies, TrustProxyHeaders: cfg.TrustProxyHeaders,
			TrustedProxyCIDRs: cfg.TrustedProxyCIDRs, CollectPeerRatePerMinute: cfg.CollectPeerRatePerMinute,
			CollectRatePerMinute: cfg.CollectRatePerMinute, LoginRatePerMinute: cfg.LoginRatePerMinute,
			QueryRatePerMinute: cfg.QueryRatePerMinute, ExportRatePerMinute: cfg.ExportRatePerMinute,
			MetricsToken: cfg.MetricsToken, Workers: cfg.Workers,
			RuntimeConfigPath: cfg.RuntimeConfigPath,
			DBDSN:             cfg.DBDSN, RedisAddr: cfg.RedisAddr, RedisPassword: cfg.RedisPassword, RedisDB: cfg.RedisDB,
			RedisAggregation: cfg.RedisAggregation, RedisDetailTTL: cfg.RedisDetailTTL,
			RedisAggregateTTL: cfg.RedisAggregateTTL, RedisDedupeTTL: cfg.RedisDedupeTTL,
			RedisFlushInterval: cfg.RedisFlushInterval,
			GeoIPDBPath:        cfg.GeoIPDBPath,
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

func warnInsecureProductionPermissions(cfg config.Config) {
	envFile := os.Getenv("GOSTAT_ENV_FILE")
	if envFile == "" {
		envFile = config.DefaultEnvFile
	}
	paths := []string{envFile}
	for _, file := range []string{cfg.RuntimeConfigPath, cfg.GeoIPDBPath} {
		if file == "" {
			continue
		}
		paths = append(paths, filepath.Dir(file), file)
	}
	seen := make(map[string]struct{})
	for _, candidate := range paths {
		path := filepath.Clean(candidate)
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		mode := info.Mode().Perm()
		if mode&0o077 != 0 {
			kind := "配置文件"
			if info.IsDir() {
				kind = "数据目录"
			}
			slog.Warn("生产文件权限过宽", "kind", kind, "path", path, "mode", fmt.Sprintf("%04o", mode))
		}
	}
}

// runHotCardBackfill 只处理启动恢复未完成的今日/昨日热快照。成功后目标键会被跳过，
// 失败则保留 card_complete=0 并在下一轮重试。
func runHotCardBackfill(ctx context.Context, store *mariadb.Store, hot *hotstats.Store) {
	const interval = 5 * time.Minute
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		batchCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		sites, err := store.AllSiteConfigs(batchCtx)
		if err == nil {
			result, backfillErr := hot.BackfillCardSnapshots(batchCtx, sites)
			if backfillErr != nil && batchCtx.Err() == nil {
				slog.Warn("概况热卡片周期恢复未完成", "error", backfillErr)
			} else if result.Completed > 0 {
				slog.Info("概况热卡片周期恢复完成", "sites", result.Sites,
					"completed", result.Completed, "incomplete", result.Incomplete)
			}
		} else if batchCtx.Err() == nil {
			slog.Warn("读取站点目录失败，跳过概况热卡片周期恢复", "error", err)
		}
		cancel()
		timer.Reset(interval)
	}
}
