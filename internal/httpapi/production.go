package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"gostat/internal/domain"
	redisrepo "gostat/internal/repository/redis"
)

const csrfCookieName = "gostat_csrf"

type rateWindow struct {
	start time.Time
	count int
}

type rateLimiter struct {
	mu      sync.Mutex
	windows map[string]rateWindow
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: make(map[string]rateWindow)}
}

func (l *rateLimiter) Allow(key string, limit int, window time.Duration) bool {
	if limit <= 0 {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.windows[key]
	if current.start.IsZero() || now.Sub(current.start) >= window {
		current = rateWindow{start: now}
	}
	if current.count >= limit {
		l.windows[key] = current
		return false
	}
	current.count++
	l.windows[key] = current
	if len(l.windows) > 100_000 {
		for k, value := range l.windows {
			if now.Sub(value.start) >= window {
				delete(l.windows, k)
			}
		}
	}
	return true
}

func (s *Server) ensureRuntimeDefaults() {
	if s.limiter == nil {
		s.limiter = newRateLimiter()
	}
	if s.loginLimiter == nil {
		s.loginLimiter = newRateLimiter()
	}
	if s.CollectRatePerMinute <= 0 {
		s.CollectRatePerMinute = 600
	}
	if s.LoginRatePerMinute <= 0 {
		s.LoginRatePerMinute = 20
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

func (s *Server) clientKey(r *http.Request) string {
	if s.TrustProxyHeaders {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			return strings.TrimSpace(strings.Split(forwarded, ",")[0])
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			return realIP
		}
	}
	host := r.RemoteAddr
	if index := strings.LastIndex(host, ":"); index > 0 {
		host = host[:index]
	}
	return host
}

func (s *Server) collectAllowed(w http.ResponseWriter, r *http.Request, site domain.Site) bool {
	origin := r.Header.Get("Origin")
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	key := fmt.Sprintf("%d:%s", site.ID, s.clientKey(r))
	if !s.limiter.Allow(key, s.CollectRatePerMinute, time.Minute) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "rate_limited", "采集请求过于频繁")
		return false
	}
	return true
}

func (s *Server) loginAllowed(w http.ResponseWriter, r *http.Request) bool {
	key := s.clientKey(r)
	if !s.loginLimiter.Allow(key, s.LoginRatePerMinute, time.Minute) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "rate_limited", "登录尝试过于频繁")
		return false
	}
	return true
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if s.MetricsToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.MetricsToken)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	streamLen, _ := s.Queue.Client().XLen(r.Context(), redisrepo.StreamName).Result()
	pendingInfo, _ := s.Queue.Client().XPending(r.Context(), redisrepo.StreamName, redisrepo.GroupName).Result()
	var pending int64
	if pendingInfo != nil {
		pending = pendingInfo.Count
	}
	var users, sites int64
	_ = s.Store.DB().QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users`).Scan(&users)
	_ = s.Store.DB().QueryRowContext(r.Context(), `SELECT COUNT(*) FROM sites WHERE deleted_at IS NULL`).Scan(&sites)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_len Current Redis stream length.\n# TYPE gostat_stream_len gauge\ngostat_stream_len %d\n", streamLen)
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_pending Pending consumer messages.\n# TYPE gostat_stream_pending gauge\ngostat_stream_pending %d\n", pending)
	_, _ = fmt.Fprintf(w, "# HELP gostat_users Total users.\n# TYPE gostat_users gauge\ngostat_users %d\n", users)
	_, _ = fmt.Fprintf(w, "# HELP gostat_sites Active sites.\n# TYPE gostat_sites gauge\ngostat_sites %d\n", sites)
	var dead int64
	dead, _ = s.Queue.Client().XLen(r.Context(), redisrepo.DeadLetterStream).Result()
	_, _ = fmt.Fprintf(w, "# HELP gostat_stream_dead Dead-letter messages.\n# TYPE gostat_stream_dead gauge\ngostat_stream_dead %d\n", dead)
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
