package httpapi

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func (s *Server) updateSite(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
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
	if _, err := time.LoadLocation(body.Timezone); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_timezone", "时区无效")
		return
	}
	site, err := s.Store.UpdateSite(r.Context(), u.ID, siteID, strings.TrimSpace(body.Name), strings.ToLower(strings.TrimSpace(body.Domain)), body.Timezone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_update_failed", "站点更新失败")
		}
		return
	}
	s.Store.Audit(r.Context(), u.ID, "site.update", "site", site.ID, "")
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) rotateSiteKey(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		jsonError(w, http.StatusInternalServerError, "key_error", "无法生成站点密钥")
		return
	}
	site, err := s.Store.RotateSiteKey(r.Context(), userFrom(r).ID, siteID, hex.EncodeToString(buf))
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "key_error", "站点密钥更新失败")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "site.key.rotate", "site", siteID, "")
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	if err := s.Store.SoftDeleteSite(r.Context(), userFrom(r).ID, siteID); err != nil {
		jsonError(w, http.StatusInternalServerError, "site_delete_failed", "站点删除失败")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "site.delete", "site", siteID, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil || len(body.NewPassword) < 12 {
		jsonError(w, http.StatusBadRequest, "invalid_password", "新密码至少需要 12 个字符")
		return
	}
	if !s.loginLimiter.Allow("password:"+s.clientKey(r), s.LoginRatePerMinute, time.Minute) {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "rate_limited", "密码修改请求过于频繁")
		return
	}
	u := userFrom(r)
	_, hash, err := s.Store.FindUserByID(r.Context(), u.ID)
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(body.CurrentPassword)) != nil {
		jsonError(w, http.StatusBadRequest, "invalid_password", "当前密码不正确")
		return
	}
	hash, err = bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "password_error", "密码更新失败")
		return
	}
	if err := s.Store.UpdatePassword(r.Context(), u.ID, hash); err != nil {
		jsonError(w, http.StatusInternalServerError, "password_error", "密码更新失败")
		return
	}
	s.Store.Audit(r.Context(), u.ID, "user.password.change", "user", u.ID, "")
	if session, err := r.Cookie("gostat_session"); err == nil {
		_ = s.Store.DeleteOtherAuthSessions(r.Context(), u.ID, session.Value)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.AuditLogs(r.Context(), userFrom(r).ID, 100)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "audit_error", "审计日志读取失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}
