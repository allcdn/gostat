package httpapi

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/repository/mariadb"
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
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点配置格式无效")
		return
	}
	if strings.TrimSpace(body.Timezone) == "" {
		jsonError(w, http.StatusBadRequest, "invalid_site", "时区无效")
		return
	}
	name, domainName, timezone, err := normalizeSiteFields(body.Name, body.Domain, body.Timezone)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", err.Error())
		return
	}
	site, err := s.Store.UpdateSite(r.Context(), u.ID, siteID, name, domainName, timezone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_update_failed", "站点更新失败")
		}
		return
	}
	if s.Queue != nil {
		if err := s.Queue.PutSite(r.Context(), site); err != nil {
			slog.WarnContext(r.Context(), "site cache refresh failed after update", "site_id", site.ID, "error", err)
		}
	}
	s.ReportCache.Purge(r.Context(), site.ID)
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
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "key_error", "站点密钥更新失败")
		}
		return
	}
	if s.Queue != nil {
		if err := s.Queue.PutSite(r.Context(), site); err != nil {
			slog.WarnContext(r.Context(), "site cache refresh failed after key rotation", "site_id", site.ID, "error", err)
		}
	}
	s.ReportCache.Purge(r.Context(), siteID)
	s.Store.Audit(r.Context(), userFrom(r).ID, "site.key.rotate", "site", siteID, "")
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	site, err := s.Store.SiteForUser(r.Context(), userFrom(r).ID, siteID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_delete_failed", "站点删除失败")
		}
		return
	}
	if err := s.Store.HardDeleteSite(r.Context(), userFrom(r).ID, siteID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_delete_failed", "站点删除失败")
		}
		return
	}
	if s.Queue != nil {
		_ = s.Queue.PurgeSite(r.Context(), site.PublicKey, site.ID)
	}
	s.ReportCache.Purge(r.Context(), siteID)
	s.Store.Audit(r.Context(), userFrom(r).ID, "site.delete", "site", siteID, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) clearSiteData(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	var body struct {
		Confirmation string `json:"confirmation"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_confirmation", "清空确认格式无效")
		return
	}
	u := userFrom(r)
	site, err := s.Store.SiteForUser(r.Context(), u.ID, siteID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_clear_failed", "站点数据清空失败")
		}
		return
	}
	if !strings.EqualFold(strings.TrimSpace(body.Confirmation), site.Domain) {
		jsonError(w, http.StatusBadRequest, "invalid_confirmation", "请输入当前网站域名以确认清空")
		return
	}
	job, err := s.Store.ScheduleSiteDataClear(r.Context(), u.ID, siteID)
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
		case errors.Is(err, mariadb.ErrSiteClearInProgress):
			jsonError(w, http.StatusConflict, "site_clear_in_progress", "站点数据正在清空")
		default:
			jsonError(w, http.StatusInternalServerError, "site_clear_failed", "站点数据清空失败")
		}
		return
	}
	if s.Queue != nil {
		_ = s.Queue.PurgeSite(r.Context(), site.PublicKey, site.ID)
	}
	s.ReportCache.Purge(r.Context(), siteID)
	s.Store.Audit(r.Context(), u.ID, "site.data.clear.request", "site", siteID, "")
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) siteDataClearJob(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	jobID, err := strconv.ParseInt(chi.URLParam(r, "jobID"), 10, 64)
	if err != nil || jobID <= 0 {
		jsonError(w, http.StatusBadRequest, "invalid_job", "清空任务参数无效")
		return
	}
	job, err := s.Store.SiteDataClearJobForUser(r.Context(), userFrom(r).ID, siteID, jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_clear_job_not_found", "清空任务不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_clear_job_failed", "清空任务读取失败")
		}
		return
	}
	writeJSON(w, http.StatusOK, job)
}

const (
	minNewPasswordBytes = 8
	maxNewPasswordBytes = 72
)

func validNewPassword(password string) bool {
	return len(password) >= minNewPasswordBytes && len(password) <= maxNewPasswordBytes
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil || !validNewPassword(body.NewPassword) {
		jsonError(w, http.StatusBadRequest, "invalid_password", "新密码需为 8 至 72 字节（UTF-8）")
		return
	}
	identity := s.rateIdentity(r).Addr.String()
	allowed := s.loginLimiter.Allow("password:"+identity, s.runtimeLimitSnapshot().LoginRatePerMinute)
	s.recordRuntimeUsage("login", identity, allowed)
	if !allowed {
		w.Header().Set("Retry-After", "60")
		jsonError(w, http.StatusTooManyRequests, "rate_limited", "密码修改过于频繁，请 1 分钟后再试")
		return
	}
	u := userFrom(r)
	_, hash, err := s.Store.FindUserByID(r.Context(), u.ID)
	if err != nil || bcrypt.CompareHashAndPassword(hash, []byte(body.CurrentPassword)) != nil {
		jsonError(w, http.StatusBadRequest, "invalid_password", "当前密码不正确，请重新输入")
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "password_error", "密码修改失败，请稍后重试")
		return
	}
	if err := s.Store.UpdatePassword(r.Context(), u.ID, hash, newHash); err != nil {
		jsonError(w, http.StatusInternalServerError, "password_error", "密码修改失败，请稍后重试")
		return
	}
	s.Store.Audit(r.Context(), u.ID, "user.password.change", "user", u.ID, "")
	s.expireSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.AuditLogs(r.Context(), userFrom(r).ID, 100)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "audit_error", "操作记录读取失败，请稍后重试")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rows})
}
