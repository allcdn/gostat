package httpapi

import (
	"container/list"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"gostat/internal/config"
	"gostat/internal/ingest"
	redisrepo "gostat/internal/repository/redis"
)

const csrfCookieName = "gostat_csrf"

const maxRateLimiterEntries = 100_000

type rateWindow struct {
	key   string
	start time.Time
	count int
}

type rateLimiter struct {
	mu       sync.Mutex
	windows  map[string]*list.Element
	byStart  list.List
	capacity int
	now      func() time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: make(map[string]*list.Element), capacity: maxRateLimiterEntries, now: time.Now}
}

func (l *rateLimiter) Allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	elem := l.windows[key]
	if elem == nil {
		// 长度相同的窗口按开始时间顺序过期。需要时复用一个已过期的槽位；
		// 槽位已满时绝不能重置仍有效客户端的配额。
		if oldest := l.byStart.Front(); oldest != nil && now.Sub(oldest.Value.(*rateWindow).start) >= time.Minute {
			elem = oldest
			delete(l.windows, elem.Value.(*rateWindow).key)
		} else if len(l.windows) >= l.capacity {
			return false
		} else {
			elem = l.byStart.PushBack(&rateWindow{})
		}
		*elem.Value.(*rateWindow) = rateWindow{key: key, start: now}
		l.windows[key] = elem
		l.byStart.MoveToBack(elem)
	}
	current := elem.Value.(*rateWindow)
	if now.Sub(current.start) >= time.Minute {
		current.start, current.count = now, 0
		l.byStart.MoveToBack(elem)
	}
	if current.count >= limit {
		return false
	}
	current.count++
	return true
}

func (s *Server) ensureRuntimeDefaults() {
	if s.limiter == nil {
		s.limiter = newRateLimiter()
	}
	if s.loginLimiter == nil {
		s.loginLimiter = newRateLimiter()
	}
	if s.collectPeerLimiter == nil {
		s.collectPeerLimiter = newRateLimiter()
	}
	if s.adminReadLimiter == nil {
		s.adminReadLimiter = newRateLimiter()
	}
	if s.CollectPeerRatePerMinute <= 0 {
		s.CollectPeerRatePerMinute = config.DefaultCollectPeerRate
	}
	if s.CollectRatePerMinute <= 0 {
		s.CollectRatePerMinute = config.DefaultCollectRate
	}
	if s.LoginRatePerMinute <= 0 {
		s.LoginRatePerMinute = config.DefaultLoginRate
	}
	if s.QueryRatePerMinute <= 0 {
		s.QueryRatePerMinute = config.DefaultQueryRate
	}
	if s.ExportRatePerMinute <= 0 {
		s.ExportRatePerMinute = config.DefaultExportRate
	}
}

func csrfToken(r *http.Request) string {
	if value, ok := r.Context().Value(csrfKey).(string); ok {
		return value
	}
	if cookie, err := r.Cookie(csrfCookieName); err == nil {
		return cookie.Value
	}
	return ""
}

func (s *Server) issueCSRF(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(csrfCookieName); err == nil && len(cookie.Value) == 64 {
		return cookie.Value
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookieName, Value: token, Path: "/", HttpOnly: false,
		SameSite: http.SameSiteLaxMode, Secure: s.SecureCookies || r.TLS != nil, MaxAge: 7 * 24 * 3600,
	})
	return token
}

func (s *Server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := s.issueCSRF(w, r)
		r = r.WithContext(context.WithValue(r.Context(), csrfKey, token))
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("X-CSRF-Token")
		cookie, err := r.Cookie(csrfCookieName)
		if err != nil || header == "" || cookie.Value == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(header)) != 1 {
			jsonError(w, http.StatusForbidden, "csrf_failed", "请求校验失败，请刷新页面后重试")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateIdentity(r *http.Request) ingest.ClientIP {
	peer := ingest.ResolveClientIP(&http.Request{RemoteAddr: r.RemoteAddr})
	if !s.TrustProxyHeaders || !s.trustedPeer(peer.Addr) {
		return peer
	}
	// 安全判断统一使用一个入口地址头。从传输层对端向客户端方向遍历，
	// 遇到第一个不可信的代理节点时停止。
	lines := r.Header.Values("X-Forwarded-For")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		for {
			k := strings.LastIndexByte(line, ',')
			addr, err := netip.ParseAddr(strings.TrimSpace(line[k+1:]))
			if err != nil || addr.Zone() != "" || addr.IsUnspecified() || addr.IsMulticast() {
				return peer
			}
			addr = addr.Unmap()
			if !s.trustedPeer(addr) {
				version := 6
				if addr.Is4() {
					version = 4
				}
				return ingest.ClientIP{Addr: addr, Source: "xff", Version: version}
			}
			if k < 0 {
				break
			}
			line = line[:k]
		}
	}
	return peer
}

func (s *Server) trustedPeer(addr netip.Addr) bool {
	for _, prefix := range s.TrustedProxyCIDRs {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Server) collectSiteLimit(identity ingest.ClientIP) int {
	if identity.Source == "tcp" && (identity.Addr.IsPrivate() || identity.Addr.IsLoopback() || s.trustedPeer(identity.Addr)) {
		// Docker 网关可能代表整个站点的流量。配额仅由传输层对端决定，
		// 绝不由调用方提供的请求头决定。
		return s.CollectPeerRatePerMinute
	}
	return s.CollectRatePerMinute
}

func (s *Server) limitedRead(kind string, perMinute int, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := kind + ":" + strconv.FormatInt(userFrom(r).ID, 10)
		if !s.adminReadLimiter.Allow(key, perMinute) {
			w.Header().Set("Retry-After", "60")
			jsonError(w, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后重试")
			return
		}
		next(w, r)
	}
}

func collectCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Site-Key")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	}
}

func (s *Server) loginAllowed(w http.ResponseWriter, r *http.Request) bool {
	key := s.rateIdentity(r).Addr.String()
	if !s.loginLimiter.Allow(key, s.LoginRatePerMinute) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "rate_limited", "登录尝试过于频繁")
		return false
	}
	return true
}

func (s *Server) requireDeploymentAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, err := s.Store.IsDeploymentAdmin(r.Context(), userFrom(r).ID)
		if err != nil {
			jsonError(w, http.StatusServiceUnavailable, "authorization_unavailable", "无法读取管理员权限")
			return
		}
		if !allowed {
			jsonError(w, http.StatusForbidden, "deployment_admin_required", "需要部署管理员权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if s.MetricsToken == "" {
		http.NotFound(w, r)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.MetricsToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	pipe := s.Queue.Client().Pipeline()
	streamLen := pipe.XLen(ctx, redisrepo.StreamName)
	pending := pipe.XPending(ctx, redisrepo.StreamName, redisrepo.GroupName)
	dead := pipe.XLen(ctx, redisrepo.DeadLetterStream)
	oldest := s.Queue.PipeOldestAgeMillis(ctx, pipe)
	_, pipeErr := pipe.Exec(ctx)
	ageMillis, ageErr := oldest.Int64()
	if pipeErr != nil || ageErr != nil || pending.Val() == nil {
		http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	var users, sites int64
	err := s.Store.DB().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM users),
		(SELECT COUNT(*) FROM sites WHERE deleted_at IS NULL)`).Scan(&users, &sites)
	if err != nil {
		http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_len Current Redis stream length.\n# TYPE gostat_stream_len gauge\ngostat_stream_len %d\n", streamLen.Val())
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_pending Pending consumer messages.\n# TYPE gostat_stream_pending gauge\ngostat_stream_pending %d\n", pending.Val().Count)
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_oldest_age_seconds Time since Redis received the oldest entry in the ingestion stream.\n# TYPE gostat_stream_oldest_age_seconds gauge\ngostat_stream_oldest_age_seconds %g\n", float64(ageMillis)/1000)
	_, _ = fmt.Fprintf(w, "# HELP gostat_users Total users.\n# TYPE gostat_users gauge\ngostat_users %d\n", users)
	_, _ = fmt.Fprintf(w, "# HELP gostat_sites Active sites.\n# TYPE gostat_sites gauge\ngostat_sites %d\n", sites)
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_dead Dead-letter messages.\n# TYPE gostat_stream_dead gauge\ngostat_stream_dead %d\n", dead.Val())
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.DB().PingContext(ctx); err != nil {
		jsonError(w, http.StatusServiceUnavailable, "database_not_ready", "数据库不可用")
		return
	}
	if err := s.Queue.Client().Ping(ctx).Err(); err != nil {
		jsonError(w, http.StatusServiceUnavailable, "redis_not_ready", "缓存不可用")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func parseSiteID(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "siteID"), 10, 64)
}
