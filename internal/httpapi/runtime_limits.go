package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"gostat/internal/domain"
	redisrepo "gostat/internal/repository/redis"
)

type usageWindow struct {
	mu       sync.Mutex
	start    time.Time
	approved int64
	rejected int64
	keys     map[string]int64
}

type usageView struct {
	Approved        int64   `json:"approved"`
	Rejected        int64   `json:"rejected"`
	ActiveKeys      int     `json:"active_keys"`
	PeakKeyRequests int64   `json:"peak_key_requests"`
	Remaining       int64   `json:"remaining"`
	Utilization     float64 `json:"utilization"`
}

func (u *usageWindow) record(key string, allowed bool, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.start.IsZero() || now.Sub(u.start) >= time.Minute {
		u.start = now.Truncate(time.Minute)
		u.approved = 0
		u.rejected = 0
		u.keys = make(map[string]int64)
	}
	if !allowed {
		u.rejected++
		return
	}
	u.approved++
	if u.keys == nil {
		u.keys = make(map[string]int64)
	}
	u.keys[key]++
}

func (u *usageWindow) snapshot(limit int, now time.Time) usageView {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := usageView{Remaining: int64(limit)}
	if u.start.IsZero() || now.Sub(u.start) >= time.Minute {
		return out
	}
	out.Approved = u.approved
	out.Rejected = u.rejected
	out.ActiveKeys = len(u.keys)
	for _, count := range u.keys {
		if count > out.PeakKeyRequests {
			out.PeakKeyRequests = count
		}
	}
	out.Remaining = max(0, int64(limit)-out.PeakKeyRequests)
	if limit > 0 {
		out.Utilization = min(1, float64(out.PeakKeyRequests)/float64(limit))
	}
	return out
}

func (s *Server) runtimeLimitDefaults() domain.RuntimeLimits {
	return domain.RuntimeLimits{
		CollectRatePerMinute: s.CollectRatePerMinute, CollectPeerRatePerMinute: s.CollectPeerRatePerMinute,
		LoginRatePerMinute: s.LoginRatePerMinute, QueryRatePerMinute: s.QueryRatePerMinute,
		ExportRatePerMinute: s.ExportRatePerMinute,
	}
}

func (s *Server) runtimeLimitSnapshot() domain.RuntimeLimits {
	s.runtimeLimitsMu.RLock()
	limits := s.runtimeLimits
	s.runtimeLimitsMu.RUnlock()
	if limits.CollectRatePerMinute <= 0 || limits.CollectPeerRatePerMinute <= 0 ||
		limits.LoginRatePerMinute <= 0 || limits.QueryRatePerMinute <= 0 || limits.ExportRatePerMinute <= 0 {
		return s.runtimeLimitDefaults()
	}
	return limits
}

func (s *Server) persistRuntimeLimits(ctx context.Context, limits domain.RuntimeLimits) error {
	// 串行保存并应用限额；数据库写入期间，其他请求仍可读取上次成功的配置。
	s.runtimeLimitsSaveMu.Lock()
	defer s.runtimeLimitsSaveMu.Unlock()
	if err := s.Store.SaveRuntimeLimits(ctx, limits); err != nil {
		return err
	}
	s.runtimeLimitsMu.Lock()
	s.runtimeLimits = limits
	s.runtimeLimitsMu.Unlock()
	return nil
}

func (s *Server) runtimeUsage(kind string) *usageWindow {
	switch kind {
	case "collect":
		return &s.collectUsage
	case "collect_peer":
		return &s.collectPeerUsage
	case "login":
		return &s.loginUsage
	case "query":
		return &s.queryUsage
	case "export":
		return &s.exportUsage
	default:
		return nil
	}
}

func (s *Server) recordRuntimeUsage(kind, key string, allowed bool) {
	if usage := s.runtimeUsage(kind); usage != nil {
		usage.record(key, allowed, time.Now())
	}
}

func (s *Server) runtimeStatus(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	limits := s.runtimeLimitSnapshot()
	queueStatus := map[string]any{"available": false}
	if s.Queue != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		status, err := s.Queue.Status(ctx)
		stats, statsErr := s.Queue.RuntimeStats(ctx)
		cancel()
		if err == nil {
			queueStatus = map[string]any{
				"available": true, "stream_length": status.Length, "pending": status.Pending,
				"dead": status.Dead, "dead_retention_days": redisrepo.DeadLetterRetentionDays,
				"oldest_age_seconds": status.OldestAge.Seconds(),
			}
		}
		if statsErr == nil {
			queueStatus["maxmemory_policy"] = stats.MaxMemoryPolicy
			queueStatus["maxmemory"] = stats.MaxMemory
			queueStatus["used_memory"] = stats.UsedMemory
			queueStatus["evicted_keys"] = stats.EvictedKeys
		}
	}
	var users, sites int64
	countError := ""
	if s.Store != nil {
		err := s.Store.DB().QueryRowContext(r.Context(), `SELECT
			(SELECT COUNT(*) FROM users),
			(SELECT COUNT(*) FROM sites)`).Scan(&users, &sites)
		if err != nil {
			countError = "counts_unavailable"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"limits": limits,
		"usage": map[string]usageView{
			"collect":      s.collectUsage.snapshot(limits.CollectRatePerMinute, now),
			"collect_peer": s.collectPeerUsage.snapshot(limits.CollectPeerRatePerMinute, now),
			"login":        s.loginUsage.snapshot(limits.LoginRatePerMinute, now),
			"query":        s.queryUsage.snapshot(limits.QueryRatePerMinute, now),
			"export":       s.exportUsage.snapshot(limits.ExportRatePerMinute, now),
		},
		"queue":       queueStatus,
		"aggregation": s.aggregationStatus(r.Context(), true),
		"counts":      map[string]any{"users": users, "sites": sites, "error": countError},
		"process": map[string]any{
			"base_url": s.BaseURL, "workers": s.Workers,
			"trust_proxy_headers": s.TrustProxyHeaders && len(s.TrustedProxyCIDRs) > 0,
			"secure_cookies":      s.SecureCookies, "metrics_enabled": s.MetricsToken != "",
			"geo_ready": s.geoStatusReady(), "runtime_config_path": s.RuntimeConfigPath,
			"geo_ipdb_path": s.GeoIPDBPath,
		},
		"updated_at": now.UTC(),
	})
}

func validateRuntimeLimits(limits domain.RuntimeLimits) error {
	for _, item := range []struct {
		name  string
		value int
		max   int
	}{
		{"网站采集限额", limits.CollectRatePerMinute, 1_000_000},
		{"来源地址总限额", limits.CollectPeerRatePerMinute, 10_000_000},
		{"登录尝试限额", limits.LoginRatePerMinute, 100_000},
		{"报表查询限额", limits.QueryRatePerMinute, 1_000_000},
		{"数据导出限额", limits.ExportRatePerMinute, 100_000},
	} {
		if item.value < 1 || item.value > item.max {
			return errors.New(item.name + "需为 1 至 " + strconv.Itoa(item.max) + " 次/分钟")
		}
	}
	return nil
}

func (s *Server) updateRuntimeLimits(w http.ResponseWriter, r *http.Request) {
	var limits domain.RuntimeLimits
	if err := decodeJSON(r, &limits); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_runtime_limits", "访问限流设置格式无效，请检查填写内容")
		return
	}
	if err := validateRuntimeLimits(limits); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_runtime_limits", err.Error())
		return
	}
	if err := s.persistRuntimeLimits(r.Context(), limits); err != nil {
		jsonError(w, http.StatusInternalServerError, "runtime_limits_error", "保存访问限流设置失败，请稍后重试")
		return
	}
	userID := userFrom(r).ID
	s.Store.Audit(r.Context(), userID, "runtime.limits.update", "global", 0,
		`{"collect":`+strconv.Itoa(limits.CollectRatePerMinute)+
			`,"collect_peer":`+strconv.Itoa(limits.CollectPeerRatePerMinute)+
			`,"login":`+strconv.Itoa(limits.LoginRatePerMinute)+
			`,"query":`+strconv.Itoa(limits.QueryRatePerMinute)+
			`,"export":`+strconv.Itoa(limits.ExportRatePerMinute)+`}`)
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "limits": limits})
}
