package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/analytics"
	"gostat/internal/domain"
	"gostat/internal/geo"
	"gostat/internal/ingest"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
	webassets "gostat/web"
)

type Server struct {
	Store                *mariadb.Store
	Queue                *redisrepo.Queue
	Geo                  geo.Resolver
	GeoUpdater           *geo.Updater
	Processor            ingest.Processor
	Analytics            *analytics.Store
	RuntimeConfigPath    string
	runtimeSettingsMu    sync.Mutex
	DBDSN                string
	RedisAddr            string
	RedisPassword        string
	RedisDB              int
	GeoIPDBPath          string
	BaseURL              string
	SessionKey           string
	SecureCookies        bool
	TrustProxyHeaders    bool
	CollectRatePerMinute int
	LoginRatePerMinute   int
	MetricsToken         string
	Workers              int
	limiter              *rateLimiter
	loginLimiter         *rateLimiter
	Dev                  bool
}

type ctxKey string

const userKey ctxKey = "user"
const csrfKey ctxKey = "csrf"

func globalSettingsAuditMetadata(settings domain.GlobalSettings) string {
	metadata, _ := json.Marshal(map[string]int{
		"raw_event_retention_days": settings.RawEventRetentionDays,
		"detail_retention_days":    settings.DetailRetentionDays,
		"aggregate_retention_days": settings.AggregateRetentionDays,
		"ip_fact_retention_days":   settings.IPFactRetentionDays,
		"visitor_retention_days":   settings.VisitorRetentionDays,
	})
	return string(metadata)
}

func (s *Server) Handler() http.Handler {
	s.ensureRuntimeDefaults()
	r := chi.NewRouter()
	r.Use(s.recoverer)
	r.Use(s.securityHeaders)
	r.Get("/login", s.loginPage)
	r.Get("/api/health", s.health)
	r.Get("/api/ready", s.ready)
	r.Get("/metrics", s.metrics)
	r.Post("/api/auth/login", s.login)
	r.Post("/api/auth/logout", s.logout)
	r.Get("/tracker-test", s.trackingTestPage)
	r.Handle("/api/collect", http.HandlerFunc(s.collect))
	r.Handle("/assets/*", s.static())
	r.NotFound(s.notFoundPage)
	r.Group(func(admin chi.Router) {
		admin.Use(s.requireUser)
		admin.Use(s.requireCSRF)
		admin.Get("/", s.dashboardPage)
		admin.Get("/api/admin/bootstrap", s.bootstrap)
		admin.Get("/api/admin/v2/overview", s.v2Overview)
		admin.Get("/api/admin/v2/report/{reportType}", s.v2Report)
		admin.Get("/api/admin/dashboard", s.dashboardData)
		admin.Get("/api/admin/global-settings", s.globalSettings)
		admin.Put("/api/admin/global-settings", s.updateGlobalSettings)
		admin.Get("/api/admin/runtime-settings", s.runtimeSettings)
		admin.Post("/api/admin/runtime-settings/test", s.testRuntimeSettings)
		admin.Put("/api/admin/runtime-settings", s.saveRuntimeSettings)
		admin.Get("/api/admin/ipdb-updates", s.ipdbUpdateStatus)
		admin.Put("/api/admin/ipdb-updates", s.saveIPDBSchedule)
		admin.Post("/api/admin/ipdb-updates", s.startIPDBUpdate)
		admin.Post("/api/admin/sites", s.createSite)
		admin.Put("/api/admin/sites/{siteID}", s.updateSite)
		admin.Post("/api/admin/sites/{siteID}/rotate-key", s.rotateSiteKey)
		admin.Delete("/api/admin/sites/{siteID}", s.deleteSite)
		admin.Post("/api/admin/password", s.changePassword)
		admin.Get("/api/admin/audit", s.auditLog)
		admin.Get("/api/admin/export", s.export)
		for _, item := range analytics.Navigation {
			if item.Slug != "overview" && item.Slug != "settings" {
				admin.Get("/"+item.Slug, s.dashboardPage)
			}
		}
		for _, route := range []string{
			"/source", "/engine", "/keyword", "/external", "/internal",
			"/page", "/landing", "/domain", "/clickmap", "/journey",
			"/event", "/conversion", "/path", "/region", "/environment",
			"/visitor", "/realtime", "/trend", "/settings",
			"/search", "/pages", "/domains", "/events", "/paths", "/regions",
			"/visits", "/compare", "/online", "/new_visitors",
			"/new-visitors",
		} {
			admin.Get(route, s.dashboardPage)
		}
		admin.HandleFunc("/analysis/*", s.dashboardPage)
		admin.HandleFunc("/settings/*", s.dashboardPage)
		admin.HandleFunc("/user", s.dashboardPage)
		admin.HandleFunc("/user/", s.dashboardPage)
		admin.HandleFunc("/user/*", s.dashboardPage)
	})
	return r
}

func (s *Server) static() http.Handler {
	return http.StripPrefix("/assets/", serveFiles(webassets.Files))
}

func serveFiles(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "app.js"
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(name, ".css") {
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		} else if strings.HasSuffix(name, ".js") {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = w.Write(data)
	})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	data, _ := fs.ReadFile(webassets.Files, "login.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) dashboardPage(w http.ResponseWriter, r *http.Request) {
	data, _ := fs.ReadFile(webassets.Files, "index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) trackingTestPage(w http.ResponseWriter, r *http.Request) {
	data, _ := fs.ReadFile(webassets.Files, "tracker-test.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) notFoundPage(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
		jsonError(w, http.StatusNotFound, "not_found", "请求的资源不存在")
		return
	}
	data, _ := fs.ReadFile(webassets.Files, "404.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(data)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.loginAllowed(w, r) {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_request", "请求格式无效")
		return
	}
	u, hash, err := s.Store.FindUser(r.Context(), body.Username)
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(body.Password)) != nil {
		jsonError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确")
		return
	}
	key, err := s.Store.CreateAuthSession(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "session_error", "无法创建会话")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "gostat_session", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600, Secure: s.SecureCookies || r.TLS != nil})
	csrf := s.issueCSRF(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf_token": csrf})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("gostat_session"); err == nil {
		_ = s.Store.DeleteAuthSession(r.Context(), cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "gostat_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("gostat_session")
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonError(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			} else {
				http.Redirect(w, r, "/login", http.StatusFound)
			}
			return
		}
		u, err := s.Store.UserBySession(r.Context(), cookie.Value)
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonError(w, http.StatusUnauthorized, "unauthorized", "登录已过期")
			} else {
				http.Redirect(w, r, "/login", http.StatusFound)
			}
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	sites, err := s.Store.SitesForUser(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "sites_error", "读取站点失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": u, "sites": sites, "geo_ready": s.geoStatusReady(),
		"csrf_token": csrfToken(r), "base_url": s.publicBaseURL(r),
	})
}

func (s *Server) publicBaseURL(r *http.Request) string {
	base := strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	if base != "" {
		return base
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) dashboardData(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	siteID, err := intQuery(r, "site_id")
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	site, err := s.Store.SiteForUser(r.Context(), u.ID, siteID)
	if err != nil {
		jsonError(w, http.StatusForbidden, "forbidden", "无权访问该站点")
		return
	}
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().UTC()
	rng, err := analytics.ParseRange(r.URL.Query().Get("start"), r.URL.Query().Get("end"), loc, now)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "date_range_too_large", err.Error())
		return
	}
	view := r.URL.Query().Get("view")
	if view == "" {
		view = "overview"
	}
	payload := domain.DashboardPayload{Site: site, Title: view, UpdatedAt: now}
	payload.Coverage = domain.Coverage{Start: rng.Start, End: rng.End, State: "partial", Accuracy: "estimated"}
	switch view {
	case "overview":
		overview, err := s.Analytics.Overview(r.Context(), site.ID, loc, now)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "overview_error", "读取概览失败")
			return
		}
		payload.Overview = overview
		payload.Coverage = overview.Coverage
		payload.Metrics = overviewRowsMetric(overview)
		payload.Series = overview.Trend
		payload.Rows = overview.TopReferrers
	case "online":
		since := now.Add(-5 * time.Minute)
		payload.Rows, payload.TotalIP, err = s.Analytics.OnlineSessions(r.Context(), site.ID, since, 30)
		payload.Metrics = domain.MetricSet{UV: payload.TotalIP, IP: payload.TotalIP, Visits: payload.TotalIP}
	case "visits", "recent_search":
		payload.Rows, err = s.Analytics.RecentVisits(r.Context(), site.ID, rng, 100)
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	case "heat":
		payload.Rows, payload.TotalIP, err = s.Analytics.Dimension(r.Context(), site.ID, "page", rng, 50)
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	case "compare":
		previous := analytics.Range{Start: rng.Start.Add(-rng.End.Sub(rng.Start)), End: rng.Start}
		payload.Rows, err = s.Analytics.Compare(r.Context(), site.ID, rng, previous)
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	case "new_visitors":
		overview, overviewErr := s.Analytics.Overview(r.Context(), site.ID, loc, now)
		if overviewErr != nil {
			err = overviewErr
			break
		}
		payload.Rows = []domain.DimensionRow{
			{Key: "new", Label: "新访客", UV: overview.NewVisitors, IP: overview.NewVisitors},
			{Key: "old", Label: "老访客", UV: overview.OldVisitors, IP: overview.OldVisitors},
		}
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	case "loyalty":
		payload.Rows, err = s.Analytics.RetentionBuckets(r.Context(), site.ID, rng)
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	case "activity":
		payload.Rows, err = s.Analytics.ActivityBuckets(r.Context(), site.ID, rng)
		payload.Metrics, _ = s.Analytics.Metrics(r.Context(), site.ID, rng)
	default:
		payload.Metrics, err = s.Analytics.Metrics(r.Context(), site.ID, rng)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "metrics_error", "读取指标失败")
			return
		}
		payload.Series, _ = s.Analytics.Trend(r.Context(), site.ID, rng, rng.End.Sub(rng.Start) <= 48*time.Hour)
		dim := analytics.Dimensions[view]
		if dim != "" {
			payload.Rows, payload.TotalIP, err = s.Analytics.Dimension(r.Context(), site.ID, dim, rng, 50)
			if err != nil {
				jsonError(w, http.StatusInternalServerError, "dimension_error", "读取维度数据失败")
				return
			}
		}
		if view == "source_rise" || view == "page_rise" {
			previous := analytics.Range{Start: rng.Start.Add(-rng.End.Sub(rng.Start)), End: rng.Start}
			prevRows, _, prevErr := s.Analytics.Dimension(r.Context(), site.ID, dim, previous, 100)
			if prevErr == nil {
				prev := make(map[string]int64, len(prevRows))
				for _, item := range prevRows {
					prev[item.Key] = item.UV
				}
				for i := range payload.Rows {
					payload.Rows[i].Prev = prev[payload.Rows[i].Key]
					payload.Rows[i].Delta = payload.Rows[i].UV - payload.Rows[i].Prev
					payload.Rows[i].ChangePct = analytics.ChangePercent(payload.Rows[i].UV, payload.Rows[i].Prev)
				}
			}
		}
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "dashboard_error", "读取分析数据失败")
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func overviewRowsMetric(o domain.Overview) domain.MetricSet {
	if len(o.Rows) == 0 {
		return domain.MetricSet{}
	}
	return o.Rows[0].MetricSet
}

func (s *Server) globalSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.Store.GlobalSettings(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "读取全局设置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"retention": settings,
		"runtime": map[string]any{
			"base_url":                s.BaseURL,
			"workers":                 s.Workers,
			"trust_proxy_headers":     s.TrustProxyHeaders,
			"collect_rate_per_minute": s.CollectRatePerMinute,
			"login_rate_per_minute":   s.LoginRatePerMinute,
			"metrics_enabled":         s.MetricsToken != "",
			"secure_cookies":          s.SecureCookies,
			"geo_ready":               s.geoStatusReady(),
			"runtime_config_path":     s.RuntimeConfigPath,
			"geo_ipdb_path":           s.GeoIPDBPath,
		},
	})
}

func (s *Server) updateGlobalSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RawEventRetentionDays  int `json:"raw_event_retention_days"`
		DetailRetentionDays    int `json:"detail_retention_days"`
		AggregateRetentionDays int `json:"aggregate_retention_days"`
		IPFactRetentionDays    int `json:"ip_fact_retention_days"`
		VisitorRetentionDays   int `json:"visitor_retention_days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_request", "请求格式无效")
		return
	}
	settings := domain.GlobalSettings{
		RawEventRetentionDays:  body.RawEventRetentionDays,
		DetailRetentionDays:    body.DetailRetentionDays,
		AggregateRetentionDays: body.AggregateRetentionDays,
		IPFactRetentionDays:    body.IPFactRetentionDays,
		VisitorRetentionDays:   body.VisitorRetentionDays,
	}
	if err := validateGlobalSettings(settings); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_retention", err.Error())
		return
	}
	if err := s.Store.UpdateGlobalSettings(r.Context(), settings); err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "更新全局设置失败")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "global.retention.update", "global", 0, globalSettingsAuditMetadata(settings))
	current, err := s.Store.GlobalSettings(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "读取全局设置失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"retention": current})
}

func validateGlobalSettings(settings domain.GlobalSettings) error {
	if settings.RawEventRetentionDays < 1 || settings.RawEventRetentionDays > 3650 {
		return fmt.Errorf("原始事件保存周期必须在 1 至 3650 天之间")
	}
	if settings.DetailRetentionDays < settings.RawEventRetentionDays || settings.DetailRetentionDays > 3650 {
		return fmt.Errorf("会话明细不能短于原始事件周期，且不能超过 3650 天")
	}
	if settings.IPFactRetentionDays < 1 || settings.IPFactRetentionDays > 3650 {
		return fmt.Errorf("IP 指纹保存周期必须在 1 至 3650 天之间")
	}
	if settings.AggregateRetentionDays < 0 || settings.AggregateRetentionDays > 3650 {
		return fmt.Errorf("聚合数据保存周期必须在 0 至 3650 天之间")
	}
	if settings.VisitorRetentionDays < 0 || settings.VisitorRetentionDays > 3650 {
		return fmt.Errorf("访客首次事实保存周期必须在 0 至 3650 天之间")
	}
	return nil
}

func (s *Server) geoStatusReady() bool {
	if s.Geo == nil {
		return false
	}
	loaded, _ := s.Geo.Status()
	return loaded
}

func (s *Server) createSite(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var body struct {
		Name     string `json:"name"`
		Domain   string `json:"domain"`
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" || strings.TrimSpace(body.Domain) == "" {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点名称和域名不能为空")
		return
	}
	if body.Timezone == "" {
		body.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(body.Timezone); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_timezone", "时区无效")
		return
	}
	var key string
	for i := 0; i < 5; i++ {
		candidate, err := randomSiteKey()
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "key_error", "无法生成站点密钥")
			return
		}
		exists, err := s.Store.PublicKeyExists(r.Context(), candidate)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, "key_error", "无法校验站点密钥")
			return
		}
		if !exists {
			key = candidate
			break
		}
	}
	if key == "" {
		jsonError(w, http.StatusInternalServerError, "key_error", "无法生成唯一站点密钥")
		return
	}
	site, err := s.Store.CreateSite(r.Context(), u.ID, strings.TrimSpace(body.Name), strings.ToLower(strings.TrimSpace(body.Domain)), body.Timezone, key)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "create_site_error", "创建站点失败")
		return
	}
	writeJSON(w, http.StatusCreated, site)
}

func randomSiteKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) siteFromQuery(w http.ResponseWriter, r *http.Request) (domain.Site, error) {
	u := userFrom(r)
	siteID, err := intQuery(r, "site_id")
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return domain.Site{}, err
	}
	site, err := s.Store.SiteForUser(r.Context(), u.ID, siteID)
	if err != nil {
		jsonError(w, http.StatusForbidden, "forbidden", "无权访问该站点")
		return domain.Site{}, err
	}
	return site, nil
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	site, err := s.siteFromQuery(w, r)
	if err != nil {
		return
	}
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		loc = time.UTC
	}
	rng, err := analytics.ParseRange(r.URL.Query().Get("start"), r.URL.Query().Get("end"), loc, time.Now())
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_range", "日期范围无效")
		return
	}
	metrics, err := s.Analytics.Metrics(r.Context(), site.ID, rng)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "export_error", "导出失败")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="gostat-report.csv"`)
	csvWriter := csv.NewWriter(w)
	_ = csvWriter.WriteAll([][]string{
		{"site", "start", "end", "pv", "uv", "ip", "visits"},
		{site.Name, rng.Start.Format(time.RFC3339), rng.End.Format(time.RFC3339),
			strconv.FormatInt(metrics.PV, 10), strconv.FormatInt(metrics.UV, 10),
			strconv.FormatInt(metrics.IP, 10), strconv.FormatInt(metrics.Visits, 10)},
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	status := map[string]any{"status": "ok", "time": time.Now().UTC()}
	if err := s.Store.DB().PingContext(r.Context()); err != nil {
		status["status"] = "degraded"
		status["database"] = "unavailable"
	}
	if err := s.Queue.Client().Ping(r.Context()).Err(); err != nil {
		status["status"] = "degraded"
		status["redis"] = "unavailable"
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) collect(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		s.collectAllowed(w, r, domain.Site{})
		return
	}
	if r.Method != http.MethodPost {
		jsonError(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 POST")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var ev domain.Event
	if err := decodeJSON(r, &ev); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_event", "事件格式无效")
		return
	}
	site, err := s.Store.SiteByPublicKey(r.Context(), r.Header.Get("X-Site-Key"))
	if err != nil {
		// The tracker also passes the public site key in the JSON body.
		site, err = s.Store.SiteByPublicKey(r.Context(), ev.SiteKey)
	}
	if !s.collectAllowed(w, r, site) {
		return
	}
	if err != nil {
		jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		return
	}
	client := ingest.ResolveClientIP(r)
	ev.IP = client.Addr.String()
	ev.IPSource = client.Source
	ev.IPVersion = client.Version
	ev.UserAgent = r.UserAgent()
	ev, err = s.Processor.Normalize(ev, site)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_event", err.Error())
		return
	}
	if s.Geo != nil {
		info := s.Geo.Lookup(client.Addr)
		ev.GeoCountry, ev.GeoRegion, ev.GeoCity, ev.GeoDistrict, ev.GeoISP, ev.GeoStatus = info.Country, info.Region, info.City, info.District, info.ISP, info.Status
	}
	if _, err := s.Queue.Publish(r.Context(), ev.IngestMessage()); err != nil {
		jsonError(w, http.StatusServiceUnavailable, "queue_unavailable", "采集队列暂时不可用")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recover() != nil {
				jsonError(w, http.StatusInternalServerError, "internal_error", "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src *")
		} else if r.URL.Path == "/tracker-test" {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src *; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		} else {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		}
		if s.SecureCookies {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func userFrom(r *http.Request) domain.User { return r.Context().Value(userKey).(domain.User) }

func intQuery(r *http.Request, key string) (int64, error) {
	return strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
}

func decodeJSON(r *http.Request, out any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func jsonError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message, "request_id": ""})
}

var _ = errors.Is
var _ = redis.Nil
