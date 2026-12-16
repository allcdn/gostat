package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/analytics"
	"gostat/internal/domain"
	"gostat/internal/geo"
	"gostat/internal/ingest"
	"gostat/internal/reportcache"
	"gostat/internal/repository/mariadb"
	redisrepo "gostat/internal/repository/redis"
	webassets "gostat/web"
)

type Server struct {
	Store                    *mariadb.Store
	Queue                    *redisrepo.Queue
	ReportCache              *reportcache.Cache
	Geo                      geo.Resolver
	GeoUpdater               *geo.Updater
	Processor                ingest.Processor
	Analytics                *analytics.Store
	RuntimeConfigPath        string
	runtimeSettingsMu        sync.Mutex
	runtimeLimitsSaveMu      sync.Mutex
	runtimeLimitsMu          sync.RWMutex
	runtimeLimits            domain.RuntimeLimits
	collectUsage             usageWindow
	collectPeerUsage         usageWindow
	loginUsage               usageWindow
	queryUsage               usageWindow
	exportUsage              usageWindow
	adminLoginMu             sync.RWMutex
	adminLoginSuffixValue    string
	adminLoginSuffixExpires  time.Time
	DBDSN                    string
	RedisAddr                string
	RedisPassword            string
	RedisDB                  int
	RedisAggregation         bool
	RedisDetailTTL           time.Duration
	RedisAggregateTTL        time.Duration
	RedisDedupeTTL           time.Duration
	RedisFlushInterval       time.Duration
	GeoIPDBPath              string
	BaseURL                  string
	SessionKey               string
	SecureCookies            bool
	TrustProxyHeaders        bool
	CollectRatePerMinute     int
	LoginRatePerMinute       int
	QueryRatePerMinute       int
	ExportRatePerMinute      int
	MetricsToken             string
	Workers                  int
	limiter                  *rateLimiter
	collectPeerLimiter       *rateLimiter
	CollectPeerRatePerMinute int
	loginLimiter             *rateLimiter
	adminReadLimiter         *rateLimiter
	TrustedProxyCIDRs        []netip.Prefix
	Dev                      bool
}

type ctxKey string

const userKey ctxKey = "user"
const csrfKey ctxKey = "csrf"
const requestIDKey ctxKey = "request_id"

const loginContentSecurityPolicy = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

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
	r.Use(s.requestID)
	r.Use(s.recoverer)
	r.Use(s.securityHeaders)
	r.Get("/login", s.loginPageByPath)
	r.With(requestDeadline(2*time.Second)).Get("/api/health", s.health)
	r.Get("/api/ready", s.ready)
	r.Get("/metrics", s.metrics)
	r.With(requestDeadline(5*time.Second)).Post("/api/auth/login", s.login)
	r.Get("/tracker-test", s.trackingTestPage)
	r.Handle("/api/collect", http.HandlerFunc(s.collect))
	r.Handle("/assets/*", s.static())
	r.NotFound(s.notFoundPage)
	r.Group(func(admin chi.Router) {
		admin.Use(requestDeadline(20 * time.Second))
		admin.Use(s.requireUser)
		admin.Use(s.requireCSRF)
		admin.Post("/api/auth/logout", s.logout)
		admin.Get("/", s.dashboardPage)
		admin.Get("/api/admin/bootstrap", s.bootstrap)
		admin.Get("/api/admin/v2/site-metrics", s.limitedRead("query", s.v2SiteMetrics))
		admin.Get("/api/admin/v2/overview", s.limitedRead("query", s.v2Overview))
		admin.Get("/api/admin/v2/report/{reportType}", s.limitedRead("query", s.v2Report))
		admin.Get("/api/admin/dashboard", func(w http.ResponseWriter, _ *http.Request) {
			jsonError(w, http.StatusGone, "endpoint_retired", "请使用 /api/admin/v2/ 报表接口")
		})
		admin.Group(func(global chi.Router) {
			global.Use(s.requireDeploymentAdmin)
			global.Get("/api/admin/global-settings", s.globalSettings)
			global.Put("/api/admin/global-settings", s.updateGlobalSettings)
			global.Put("/api/admin/login-settings", s.updateAdminLoginSettings)
			global.Get("/api/admin/runtime-status", s.runtimeStatus)
			global.Put("/api/admin/runtime-limits", s.updateRuntimeLimits)
			global.Get("/api/admin/retention-jobs/{jobID}", s.retentionJob)
			global.Get("/api/admin/runtime-settings", s.runtimeSettings)
			global.Post("/api/admin/runtime-settings/test", s.testRuntimeSettings)
			global.Put("/api/admin/runtime-settings", s.saveRuntimeSettings)
			global.Get("/api/admin/ipdb-updates", s.ipdbUpdateStatus)
			global.Put("/api/admin/ipdb-updates", s.saveIPDBSchedule)
			global.Post("/api/admin/ipdb-updates", s.startIPDBUpdate)
		})
		admin.Post("/api/admin/sites", s.createSite)
		admin.Put("/api/admin/sites/{siteID}", s.updateSite)
		admin.Post("/api/admin/sites/{siteID}/rotate-key", s.rotateSiteKey)
		admin.Post("/api/admin/sites/{siteID}/clear-data", s.clearSiteData)
		admin.Get("/api/admin/sites/{siteID}/clear-data/latest", s.limitedRead("query", s.siteDataClearJob))
		admin.Get("/api/admin/sites/{siteID}/clear-data/{jobID}", s.limitedRead("query", s.siteDataClearJob))
		admin.Delete("/api/admin/sites/{siteID}", s.deleteSite)
		admin.Post("/api/admin/password", s.changePassword)
		admin.Get("/api/admin/audit", s.auditLog)
		admin.Get("/api/admin/export", s.limitedRead("export", s.export))
		for _, item := range analytics.Navigation {
			if item.Slug != "overview" && item.Slug != "settings" {
				admin.Get("/"+item.Slug, s.dashboardPage)
			}
		}
		for _, route := range []string{
			"/source", "/engine", "/keyword", "/external", "/internal",
			"/page", "/landing", "/domain", "/journey",
			"/path", "/region", "/environment",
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

func requestDeadline(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func (s *Server) static() http.Handler {
	return http.StripPrefix("/assets/", serveFiles(webassets.Files))
}

var dummyPasswordHash = []byte("$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy")

func serveFiles(fsys fs.FS) http.Handler {
	type representation struct {
		data   []byte
		etag   string
		length string
	}
	describe := func(data []byte) representation {
		return representation{data: data, etag: fmt.Sprintf(`"%x"`, sha256.Sum256(data)), length: strconv.Itoa(len(data))}
	}
	type asset struct {
		mime     string
		identity representation
		gzip     func() (representation, error)
	}
	var cache sync.Map // 缓存中只会存入不可变嵌入式文件系统中已存在的文件。
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "app.js"
		}
		cached, ok := cache.Load(name)
		if !ok {
			data, err := fs.ReadFile(fsys, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			a := &asset{identity: describe(data)}
			switch {
			case strings.HasSuffix(name, ".css"):
				a.mime = "text/css; charset=utf-8"
			case strings.HasSuffix(name, ".js"):
				a.mime = "application/javascript; charset=utf-8"
			}
			if a.mime == "" {
				a.mime = http.DetectContentType(data)
			} else {
				a.gzip = sync.OnceValues(func() (representation, error) {
					encoded, err := gzipAsset(data)
					if err != nil {
						return representation{}, err
					}
					return describe(encoded), nil
				})
			}
			cached, _ = cache.LoadOrStore(name, a)
		}
		a := cached.(*asset)
		rep := a.identity
		rangeHeader := r.Header.Get("Range")
		encoding := "identity"
		if a.gzip != nil {
			w.Header().Add("Vary", "Accept-Encoding")
			preferIdentity := rangeHeader != ""
			if preferIdentity {
				ifRange := strings.TrimSpace(r.Header.Get("If-Range"))
				preferIdentity = ifRange == "" || ifRange == a.identity.etag
			}
			encoding = assetEncoding(r.Header.Values("Accept-Encoding"), preferIdentity)
			switch encoding {
			case "":
				http.Error(w, "no acceptable encoding", http.StatusNotAcceptable)
				return
			case "gzip":
				var err error
				rep, err = a.gzip()
				if err != nil {
					http.Error(w, "asset encoding failed", http.StatusInternalServerError)
					return
				}
				// 多段响应本身不是 gzip 流；客户端选择 gzip 时发送完整压缩内容。
				if strings.Contains(rangeHeader, ",") {
					r = r.Clone(r.Context())
					r.Header.Del("Range")
					rangeHeader = ""
				}
			}
		}
		w.Header().Set("Content-Type", a.mime)
		w.Header().Set("ETag", rep.etag)
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		if r.Method == http.MethodGet && rangeHeader == "" && r.Header.Get("If-Match") == "" && r.Header.Get("If-None-Match") == "" {
			if encoding == "gzip" {
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", rep.length)
			_, _ = w.Write(rep.data)
			return
		}
		if encoding == "gzip" {
			w = gzipAssetResponseWriter{w}
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(rep.data))
	})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", loginContentSecurityPolicy)
	serveEmbeddedHTML(w, "login.html", http.StatusOK)
}

func (s *Server) dashboardPage(w http.ResponseWriter, r *http.Request) {
	serveEmbeddedHTML(w, "index.html", http.StatusOK)
}

func (s *Server) trackingTestPage(w http.ResponseWriter, r *http.Request) {
	serveEmbeddedHTML(w, "tracker-test.html", http.StatusOK)
}

func (s *Server) notFoundPage(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
		jsonError(w, http.StatusNotFound, "not_found", "请求的资源不存在")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		loginPath, err := s.adminLoginPathForRequest(r)
		if err == nil && loginPath != "/login" && r.URL.Path == loginPath {
			s.loginPage(w, r)
			return
		}
	}
	serveEmbeddedHTML(w, "404.html", http.StatusNotFound)
}

func serveEmbeddedHTML(w http.ResponseWriter, name string, status int) {
	data, err := fs.ReadFile(webassets.Files, name)
	if err != nil {
		http.Error(w, "页面资源不可用", http.StatusInternalServerError)
		return
	}
	if name == "index.html" {
		data = replaceAssetVersions(data)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func replaceAssetVersions(data []byte) []byte {
	for placeholder, asset := range map[string]string{
		"__GOSTAT_THEME_JS_VERSION__":    "theme.js",
		"__GOSTAT_APP_CSS_VERSION__":     "app.css",
		"__GOSTAT_REPORTS_CSS_VERSION__": "reports.css",
		"__GOSTAT_APP_JS_VERSION__":      "app.js",
	} {
		data = bytes.ReplaceAll(data, []byte(placeholder), []byte(embeddedAssetVersion(asset)))
	}
	return data
}

func embeddedAssetVersion(name string) string {
	data, err := fs.ReadFile(webassets.Files, name)
	if err != nil {
		return "missing"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.loginAllowed(w, r) {
		return
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		jsonError(w, http.StatusUnsupportedMediaType, "json_required", "登录请求必须使用 JSON")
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
	username := strings.TrimSpace(body.Username)
	password := []byte(body.Password)
	passwordValid := len(password) <= 72
	if !passwordValid {
		password = []byte("invalid")
	}
	if username == "" || len(username) > 64 {
		jsonError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确")
		return
	}
	u, hash, err := s.Store.FindUser(r.Context(), username)
	if err != nil && !mariadb.IsNotFound(err) {
		jsonError(w, http.StatusServiceUnavailable, "authentication_unavailable", "认证服务暂时不可用")
		return
	}
	if err != nil {
		hash = dummyPasswordHash
	}
	passwordOK := bcrypt.CompareHashAndPassword(hash, password) == nil
	if err != nil || !passwordValid || !passwordOK {
		jsonError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确")
		return
	}
	key, err := s.Store.CreateAuthSession(r.Context(), u.ID, hash)
	if mariadb.IsNotFound(err) {
		jsonError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确")
		return
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "session_error", "无法创建会话")
		return
	}
	csrf, err := s.issueCSRF(w, r)
	if err != nil {
		_ = s.Store.DeleteAuthSession(r.Context(), key)
		jsonError(w, http.StatusInternalServerError, "csrf_error", "无法创建请求校验令牌")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "gostat_session", Value: key, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600, Secure: s.SecureCookies || r.TLS != nil})
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf_token": csrf})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("gostat_session"); err == nil {
		if err := s.Store.DeleteAuthSession(r.Context(), cookie.Value); err != nil {
			jsonError(w, http.StatusServiceUnavailable, "session_error", "退出失败，请重试")
			return
		}
	}
	s.expireSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) expireSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "gostat_session", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.SecureCookies || r.TLS != nil})
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("gostat_session")
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonError(w, http.StatusUnauthorized, "unauthorized", "请先登录")
			} else {
				s.notFoundPage(w, r)
			}
			return
		}
		u, err := s.Store.UserBySession(r.Context(), cookie.Value)
		if err != nil {
			if !mariadb.IsNotFound(err) {
				jsonError(w, http.StatusServiceUnavailable, "authentication_unavailable", "认证服务暂时不可用")
				return
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				jsonError(w, http.StatusUnauthorized, "unauthorized", "登录已过期")
			} else {
				s.notFoundPage(w, r)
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
	deploymentAdmin, err := s.Store.IsDeploymentAdmin(r.Context(), u.ID)
	if err != nil {
		jsonError(w, http.StatusServiceUnavailable, "authorization_unavailable", "无法读取管理员权限")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": u, "sites": sites, "deployment_admin": deploymentAdmin, "geo_ready": s.geoStatusReady(),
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

func (s *Server) globalSettings(w http.ResponseWriter, r *http.Request) {
	settings, version, err := s.Store.GlobalSettingsWithVersion(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "读取设置失败，请稍后重试")
		return
	}
	loginSuffix, err := s.Store.AdminLoginSuffix(r.Context())
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "读取登录入口设置失败，请稍后重试")
		return
	}
	loginPath := domain.AdminLoginPath(loginSuffix)
	limits := s.runtimeLimitSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"retention":      settings,
		"config_version": version,
		"aggregation":    s.aggregationStatus(r.Context(), false),
		"admin_login": map[string]any{
			"suffix": loginSuffix, "login_path": loginPath,
			"login_url": strings.TrimRight(s.publicBaseURL(r), "/") + loginPath,
		},
		"runtime": map[string]any{
			"base_url":                     s.BaseURL,
			"workers":                      s.Workers,
			"trust_proxy_headers":          s.TrustProxyHeaders && len(s.TrustedProxyCIDRs) > 0,
			"collect_rate_per_minute":      limits.CollectRatePerMinute,
			"collect_peer_rate_per_minute": limits.CollectPeerRatePerMinute,
			"login_rate_per_minute":        limits.LoginRatePerMinute,
			"query_rate_per_minute":        limits.QueryRatePerMinute,
			"export_rate_per_minute":       limits.ExportRatePerMinute,
			"metrics_enabled":              s.MetricsToken != "",
			"secure_cookies":               s.SecureCookies,
			"geo_ready":                    s.geoStatusReady(),
			"runtime_config_path":          s.RuntimeConfigPath,
			"geo_ipdb_path":                s.GeoIPDBPath,
		},
	})
}

func (s *Server) aggregationStatus(ctx context.Context, checkPersistence bool) map[string]any {
	detailTTL := s.RedisDetailTTL
	if detailTTL <= 0 {
		detailTTL = 24 * time.Hour
	}
	flushInterval := s.RedisFlushInterval
	if flushInterval <= 0 {
		flushInterval = time.Minute
	}
	aggregateTTL := s.RedisAggregateTTL
	if aggregateTTL <= 0 {
		aggregateTTL = 6 * time.Hour
	}
	dedupeTTL := s.RedisDedupeTTL
	if dedupeTTL <= 0 {
		dedupeTTL = time.Hour
	}
	status := map[string]any{
		"enabled":                s.RedisAggregation,
		"detail_ttl_seconds":     int64(detailTTL / time.Second),
		"aggregate_ttl_seconds":  int64(aggregateTTL / time.Second),
		"dedupe_ttl_seconds":     int64(dedupeTTL / time.Second),
		"flush_interval_seconds": int64(flushInterval / time.Second),
		"persistence_required":   s.RedisAggregation,
	}
	if !checkPersistence || !s.RedisAggregation || s.Queue == nil {
		return status
	}
	statsCtx, statsCancel := context.WithTimeout(ctx, 800*time.Millisecond)
	stats, statsErr := s.Queue.RuntimeStats(statsCtx)
	statsCancel()
	if statsErr == nil {
		status["maxmemory_policy"] = stats.MaxMemoryPolicy
		status["maxmemory"] = stats.MaxMemory
		status["used_memory"] = stats.UsedMemory
		status["evicted_keys"] = stats.EvictedKeys
		status["eviction_protected"] = stats.MaxMemory == 0 || stats.MaxMemoryPolicy == "noeviction"
	}
	checkCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	if err := s.Queue.ValidatePersistence(checkCtx); err != nil {
		status["persistence_ready"] = false
		status["persistence_status"] = "unavailable"
		// 保留旧字段供尚未升级的前端读取，语义已包含 AOF 与淘汰保护。
		status["aof_ready"] = false
		status["aof_status"] = "unavailable"
	} else {
		status["persistence_ready"] = true
		status["persistence_status"] = "ready"
		status["aof_ready"] = true
		status["aof_status"] = "ready"
	}
	return status
}

func (s *Server) updateGlobalSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ConfigVersion          *int64 `json:"config_version"`
		RawEventRetentionDays  *int   `json:"raw_event_retention_days"`
		DetailRetentionDays    *int   `json:"detail_retention_days"`
		AggregateRetentionDays *int   `json:"aggregate_retention_days"`
		IPFactRetentionDays    *int   `json:"ip_fact_retention_days"`
		VisitorRetentionDays   *int   `json:"visitor_retention_days"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_request", "请求格式无效")
		return
	}
	if body.RawEventRetentionDays == nil || body.DetailRetentionDays == nil || body.AggregateRetentionDays == nil ||
		body.IPFactRetentionDays == nil || body.VisitorRetentionDays == nil {
		jsonError(w, http.StatusBadRequest, "invalid_retention", "请提交完整的数据保存周期设置")
		return
	}
	settings := domain.GlobalSettings{
		RawEventRetentionDays:  *body.RawEventRetentionDays,
		DetailRetentionDays:    *body.DetailRetentionDays,
		AggregateRetentionDays: *body.AggregateRetentionDays,
		IPFactRetentionDays:    *body.IPFactRetentionDays,
		VisitorRetentionDays:   *body.VisitorRetentionDays,
	}
	if err := validateGlobalSettings(settings); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_retention", err.Error())
		return
	}
	if body.ConfigVersion != nil && *body.ConfigVersion < 0 {
		jsonError(w, http.StatusBadRequest, "invalid_retention", "配置版本无效")
		return
	}
	job, err := s.Store.SaveRetentionSettings(r.Context(), settings, body.ConfigVersion, userFrom(r).ID, globalSettingsAuditMetadata(settings))
	if errors.Is(err, mariadb.ErrRetentionVersionConflict) {
		jsonError(w, http.StatusConflict, "retention_version_conflict", "保存周期已被修改，请重新读取设置后再保存")
		return
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "settings_error", "更新数据保存周期失败，请稍后重试")
		return
	}
	settings.UpdatedAt = job.ScheduledAt
	writeJSON(w, http.StatusOK, map[string]any{"retention": settings, "config_version": job.ID, "job_id": job.ID})
}

func (s *Server) retentionJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "jobID"), 10, 64)
	if err != nil || id <= 0 {
		jsonError(w, http.StatusBadRequest, "invalid_job", "清理任务编号无效")
		return
	}
	job, err := s.Store.RetentionJob(r.Context(), id)
	if mariadb.IsNotFound(err) {
		jsonError(w, http.StatusNotFound, "job_not_found", "清理任务不存在或已被删除")
		return
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "job_error", "读取清理进度失败，请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func validateGlobalSettings(settings domain.GlobalSettings) error {
	if settings.RawEventRetentionDays < 1 || settings.RawEventRetentionDays > 3650 {
		return fmt.Errorf("原始访问事件的保存周期需为 1 至 3650 天")
	}
	if settings.DetailRetentionDays < settings.RawEventRetentionDays || settings.DetailRetentionDays > 3650 {
		return fmt.Errorf("访问会话明细不能短于原始访问事件，且不能超过 3650 天")
	}
	if settings.IPFactRetentionDays < 1 || settings.IPFactRetentionDays > 3650 {
		return fmt.Errorf("IP 去重记录的保存周期需为 1 至 3650 天")
	}
	if settings.AggregateRetentionDays < 0 || settings.AggregateRetentionDays > 3650 {
		return fmt.Errorf("统计汇总数据的保存周期需为 0 至 3650 天")
	}
	if settings.AggregateRetentionDays > 0 && settings.AggregateRetentionDays < settings.DetailRetentionDays {
		return fmt.Errorf("有限的统计汇总周期不能短于访问会话明细")
	}
	if settings.VisitorRetentionDays < 0 || settings.VisitorRetentionDays > 3650 {
		return fmt.Errorf("访客首次访问的保存周期需为 0 至 3650 天")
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
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点配置格式无效")
		return
	}
	name, domainName, timezone, err := normalizeSiteFields(body.Name, body.Domain, body.Timezone)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", err.Error())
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
	site, err := s.Store.CreateSite(r.Context(), u.ID, name, domainName, timezone, key)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "create_site_error", "创建站点失败")
		return
	}
	s.siteSaved(w, r, http.StatusCreated, site)
}

func normalizeSiteFields(name, domainName, timezone string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	domainName = strings.ToLower(strings.TrimSpace(domainName))
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", "", "", errors.New("站点名称须为 1 至 120 个非控制字符")
	}
	if domainName == "" || utf8.RuneCountInString(domainName) > 255 ||
		strings.IndexFunc(domainName, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 ||
		strings.ContainsAny(domainName, " /\\?#@,") || strings.Contains(domainName, "://") {
		return "", "", "", errors.New("请输入不含协议、路径和查询参数的网站域名")
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return "", "", "", errors.New("时区无效")
	}
	return name, domainName, timezone, nil
}

func randomSiteKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) siteFromQuery(w http.ResponseWriter, r *http.Request) (domain.Site, int64, error) {
	u := userFrom(r)
	siteID, err := intQuery(r, "site_id")
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return domain.Site{}, 0, err
	}
	site, version, err := s.Store.ReportSiteForUser(r.Context(), u.ID, siteID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusForbidden, "forbidden", "无权访问该站点")
		} else {
			jsonError(w, http.StatusServiceUnavailable, "site_lookup_unavailable", "站点信息暂时不可用")
		}
		return domain.Site{}, 0, err
	}
	return site, version, nil
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	site, _, err := s.siteFromQuery(w, r)
	if err != nil {
		return
	}
	if site.ClearingAt != nil {
		jsonError(w, http.StatusConflict, "site_data_clearing", "站点数据正在清空，请稍后重试")
		return
	}
	filter, _, err := s.v2Filter(r, site)
	if err != nil {
		reportError(w, r, "export", err)
		return
	}
	rng, err := exportRange(filter)
	if err != nil {
		reportError(w, r, "export", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	metrics, err := s.Analytics.ReportSummary(ctx, filter)
	if err != nil {
		reportError(w, r, "export", err)
		return
	}
	if metrics.Coverage == nil {
		jsonError(w, http.StatusInternalServerError, "export_error", "导出失败")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="gostat-report.csv"`)
	csvWriter := csv.NewWriter(w)
	counts := []string{strconv.FormatInt(metrics.PV, 10), strconv.FormatInt(metrics.UV, 10), strconv.FormatInt(metrics.IP, 10), strconv.FormatInt(metrics.Visits, 10)}
	if metrics.Coverage.Accuracy == "unavailable" {
		counts = []string{"", "", "", ""}
	}
	_ = csvWriter.WriteAll([][]string{
		{"site", "start", "end", "pv", "uv", "ip", "visits", "coverage_start", "coverage_end", "coverage_state", "accuracy_status"},
		{csvSiteName(site.Name), rng.Start.Format(time.RFC3339), rng.End.Format(time.RFC3339),
			counts[0], counts[1], counts[2], counts[3],
			metrics.Coverage.Start.Format(time.RFC3339), metrics.Coverage.End.Format(time.RFC3339),
			metrics.Coverage.State, metrics.Coverage.Accuracy},
	})
}

func exportRange(filter analytics.Filter) (analytics.Range, error) {
	loc, err := time.LoadLocation(filter.Timezone)
	if err != nil {
		return analytics.Range{}, analytics.ErrInvalidDateRange
	}
	start, err := time.ParseInLocation("2006-01-02", filter.Start, loc)
	if err != nil {
		return analytics.Range{}, analytics.ErrInvalidDateRange
	}
	end, err := time.ParseInLocation("2006-01-02", filter.End, loc)
	if err != nil || end.Before(start) {
		return analytics.Range{}, analytics.ErrInvalidDateRange
	}
	end = end.AddDate(0, 0, 1)
	if end.After(start.AddDate(0, 0, analytics.MaxReportDays)) {
		return analytics.Range{}, analytics.ErrDateRangeTooLong
	}
	return analytics.Range{Start: start, End: end}, nil
}

func csvSiteName(name string) string {
	trimmed := strings.TrimLeftFunc(name, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
	if strings.ContainsAny(name[:len(name)-len(trimmed)], "\r\n\t") ||
		strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
		return "'" + name
	}
	return name
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().UTC()})
}

func (s *Server) collect(w http.ResponseWriter, r *http.Request) {
	var lookup func(context.Context, string) (domain.Site, error)
	if s.Queue != nil {
		lookup = s.Queue.CachedSite
	} else if s.Store != nil {
		// 兼容没有 Redis 的单元测试或显式诊断实例；生产启动始终配置 Queue。
		lookup = s.Store.SiteByPublicKey
	}
	s.collectEvent(w, r, lookup, func(ctx context.Context, values map[string]any) (string, error) {
		if s.Queue == nil {
			return "", errors.New("queue is not configured")
		}
		return s.Queue.Publish(ctx, values)
	})
}

func (s *Server) collectEvent(w http.ResponseWriter, r *http.Request, lookup func(context.Context, string) (domain.Site, error), publish func(context.Context, map[string]any) (string, error)) {
	collectCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		jsonError(w, http.StatusMethodNotAllowed, "method_not_allowed", "仅支持 POST")
		return
	}
	identity := s.rateIdentity(r)
	clientKey := identity.Addr.String()
	// 即使调用方轮换站点密钥，外层限制仍会约束 SQL 工作量。
	limits := s.runtimeLimitSnapshot()
	peerAllowed := s.collectPeerLimiter.Allow(clientKey, limits.CollectPeerRatePerMinute)
	s.recordRuntimeUsage("collect_peer", clientKey, peerAllowed)
	if !peerAllowed {
		collectRateLimited(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var ev domain.Event
	if err := decodeJSON(r, &ev); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_event", "事件格式无效")
		return
	}
	key := ev.SiteKey
	if header := r.Header.Get("X-Site-Key"); header != "" {
		if key != "" && !strings.EqualFold(key, header) {
			jsonError(w, http.StatusBadRequest, "conflicting_site_key", "站点标识不一致")
			return
		}
		key = header
	}
	if len(key) != 32 {
		jsonError(w, http.StatusBadRequest, "invalid_site_key", "站点标识无效")
		return
	}
	if _, err := hex.DecodeString(key); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site_key", "站点标识无效")
		return
	}
	key = strings.ToLower(key)
	if ev.EventName != "page_view" && ev.EventName != "page_leave" {
		jsonError(w, http.StatusBadRequest, "invalid_event", "不支持的事件类型")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if lookup == nil {
		jsonError(w, http.StatusServiceUnavailable, "site_cache_unavailable", "站点配置缓存暂不可用")
		return
	}
	site, err := lookup(ctx, key)
	if err != nil {
		if mariadb.IsNotFound(err) || redisrepo.IsSiteCacheMiss(err) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			w.Header().Set("Retry-After", "5")
			jsonError(w, http.StatusServiceUnavailable, "site_lookup_unavailable", "站点配置暂时不可用")
		}
		return
	}
	if site.ClearingAt != nil {
		w.Header().Set("Retry-After", "5")
		jsonError(w, http.StatusServiceUnavailable, "site_data_clearing", "站点统计数据正在清空，请稍后重试")
		return
	}
	// 只有已注册站点才能占用站点级限流器的槽位。
	siteKey := key + ":" + clientKey
	siteAllowed := s.limiter.Allow(siteKey, s.collectSiteLimit(identity))
	s.recordRuntimeUsage("collect", siteKey, siteAllowed)
	if !siteAllowed {
		collectRateLimited(w)
		return
	}
	// IP 统计直接读取代理/CDN 转发头；入口 Nginx 必须清洗客户端自带的同名头。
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
	// 机器人离开事件不参与真实流量或蜘蛛页面统计，直接确认以避免制造孤立死信。
	if ev.IsRobot && ev.EventName == "page_leave" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.Geo != nil {
		info := s.Geo.Lookup(client.Addr)
		ev.GeoCountry, ev.GeoRegion, ev.GeoCity, ev.GeoDistrict, ev.GeoISP, ev.GeoStatus = info.Country, info.Region, info.City, info.District, info.ISP, info.Status
	}
	if _, err := publish(ctx, ev.IngestMessage()); err != nil {
		w.Header().Set("Retry-After", "5")
		jsonError(w, http.StatusServiceUnavailable, "queue_unavailable", "采集队列暂时不可用")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func collectRateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	jsonError(w, http.StatusTooManyRequests, "rate_limited", "采集请求过于频繁")
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				slog.ErrorContext(r.Context(), "http handler panic",
					"request_id", requestIDFrom(r), "method", r.Method, "path", r.URL.Path,
					"panic_type", fmt.Sprintf("%T", value), "stack", string(debug.Stack()))
				jsonError(w, http.StatusInternalServerError, "internal_error", "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isAPI := strings.HasPrefix(r.URL.Path, "/api/")
		isAsset := strings.HasPrefix(r.URL.Path, "/assets/")
		if isAPI {
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		} else if r.URL.Path == "/metrics" {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if s.SecureCookies {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if isAPI || r.URL.Path == "/metrics" || isAsset {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if r.URL.Path == "/tracker-test" {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		} else if strings.HasPrefix(r.URL.Path, "/login") {
			w.Header().Set("Content-Security-Policy", loginContentSecurityPolicy)
		} else {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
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
	if err := dec.Decode(out); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func jsonError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message, "request_id": w.Header().Get("X-Request-ID")})
}
