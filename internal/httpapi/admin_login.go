package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"gostat/internal/domain"
)

const (
	adminLoginSuffixCacheTTL     = 5 * time.Second
	adminLoginSuffixLookupBudget = 500 * time.Millisecond
)

func (s *Server) adminLoginSuffix(ctx context.Context) (string, error) {
	if s.Store == nil {
		return domain.DefaultAdminLoginSuffix, nil
	}
	now := time.Now()
	s.adminLoginMu.RLock()
	if s.adminLoginSuffixExpires.After(now) {
		suffix := s.adminLoginSuffixValue
		s.adminLoginMu.RUnlock()
		return suffix, nil
	}
	s.adminLoginMu.RUnlock()

	s.adminLoginMu.Lock()
	defer s.adminLoginMu.Unlock()
	if s.adminLoginSuffixExpires.After(time.Now()) {
		return s.adminLoginSuffixValue, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, adminLoginSuffixLookupBudget)
	defer cancel()
	suffix, err := s.Store.AdminLoginSuffix(callCtx)
	if err != nil {
		return "", err
	}
	s.adminLoginSuffixValue = suffix
	s.adminLoginSuffixExpires = time.Now().Add(adminLoginSuffixCacheTTL)
	return suffix, nil
}

func (s *Server) setAdminLoginSuffixCache(suffix string) {
	s.adminLoginMu.Lock()
	defer s.adminLoginMu.Unlock()
	s.adminLoginSuffixValue = suffix
	s.adminLoginSuffixExpires = time.Now().Add(adminLoginSuffixCacheTTL)
}

func (s *Server) loginPageByPath(w http.ResponseWriter, r *http.Request) {
	expected, err := s.adminLoginPathForRequest(r)
	if err != nil {
		http.Error(w, "登录入口暂时不可用，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path != expected {
		s.notFoundPage(w, r)
		return
	}
	s.loginPage(w, r)
}

func (s *Server) adminLoginPathForRequest(r *http.Request) (string, error) {
	suffix, err := s.adminLoginSuffix(r.Context())
	if err != nil {
		return "", err
	}
	return domain.AdminLoginPath(suffix), nil
}

func (s *Server) updateAdminLoginSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var body struct {
		Suffix *string `json:"suffix"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Suffix == nil {
		jsonError(w, http.StatusBadRequest, "invalid_login_suffix", "请填写后台登录后缀")
		return
	}
	suffix, err := domain.NormalizeAdminLoginSuffix(*body.Suffix)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_login_suffix", err.Error())
		return
	}
	if s.Store == nil {
		jsonError(w, http.StatusServiceUnavailable, "login_settings_unavailable", "登录入口设置暂时不可用")
		return
	}
	suffix, err = s.Store.SaveAdminLoginSuffix(r.Context(), suffix)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "login_settings_error", "保存登录入口设置失败，请稍后重试")
		return
	}
	s.setAdminLoginSuffixCache(suffix)
	s.Store.Audit(r.Context(), userFrom(r).ID, "admin.login.suffix.update", "global", 0, `{"changed":true}`)
	path := domain.AdminLoginPath(suffix)
	writeJSON(w, http.StatusOK, map[string]any{
		"suffix": suffix, "login_path": path,
		"login_url": strings.TrimRight(s.publicBaseURL(r), "/") + path,
	})
}
