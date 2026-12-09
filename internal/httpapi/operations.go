package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

func siteWriteError(w http.ResponseWriter, err error, code, message string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		jsonError(w, http.StatusNotFound, "site_not_found", "站点不存在")
	case errors.Is(err, mariadb.ErrSiteOwnerRequired):
		jsonError(w, http.StatusForbidden, "site_owner_required", "只有网站所有者可以执行此操作")
	case errors.Is(err, mariadb.ErrSiteCacheCleanup):
		jsonError(w, http.StatusServiceUnavailable, "site_cache_cleanup_failed", "站点缓存清理失败，请稍后重试本次操作")
	case errors.Is(err, mariadb.ErrSiteClearInProgress):
		jsonError(w, http.StatusConflict, "site_clear_in_progress", "站点清空状态已变化，请刷新后重试")
	case errors.Is(err, mariadb.ErrSiteConfirmation):
		jsonError(w, http.StatusBadRequest, "invalid_confirmation", "请输入当前网站域名以确认清空")
	default:
		jsonError(w, http.StatusInternalServerError, code, message)
	}
}

func (s *Server) siteCacheCleanup() mariadb.SiteCacheCleanup {
	if s.Queue == nil {
		return nil
	}
	return func(ctx context.Context, site domain.Site) error {
		return s.Queue.PurgeSite(ctx, site.PublicKey, site.ID)
	}
}

func (s *Server) siteSaved(w http.ResponseWriter, r *http.Request, status int, site domain.Site) {
	member := mariadb.MemberSite{Site: site, CanManage: true}
	if s.Queue != nil {
		if err := s.Store.PublishSiteConfig(r.Context(), site.ID, s.Queue.PutSite); err != nil {
			slog.WarnContext(r.Context(), "site directory update pending", "site_id", site.ID)
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "site_cache_pending", "message": "网站配置已保存，采集目录暂未同步，请刷新网站列表",
				"request_id": requestIDFrom(r), "site": member,
			})
			return
		}
	}
	writeJSON(w, status, member)
}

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
		siteWriteError(w, err, "site_update_failed", "站点更新失败")
		return
	}
	s.ReportCache.Purge(r.Context(), site.ID)
	s.siteSaved(w, r, http.StatusOK, site)
}

func (s *Server) rotateSiteKey(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	key, err := randomSiteKey()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "key_error", "无法生成站点密钥")
		return
	}
	var retire func(context.Context, string) error
	if s.Queue != nil {
		retire = s.Queue.DeleteSite
	}
	site, err := s.Store.RotateSiteKey(r.Context(), userFrom(r).ID, siteID, key, retire)
	if err != nil {
		siteWriteError(w, err, "key_error", "站点密钥更新失败")
		return
	}
	s.ReportCache.Purge(r.Context(), siteID)
	s.siteSaved(w, r, http.StatusOK, site)
}

func (s *Server) deleteSite(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	if err := s.Store.HardDeleteSite(r.Context(), userFrom(r).ID, siteID, s.siteCacheCleanup()); err != nil {
		siteWriteError(w, err, "site_delete_failed", "站点删除失败")
		return
	}
	s.ReportCache.Purge(r.Context(), siteID)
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
		RetryJobID   *int64 `json:"retry_job_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_confirmation", "清空确认格式无效")
		return
	}
	var job domain.SiteDataClearJob
	if body.RetryJobID == nil {
		job, err = s.Store.ScheduleSiteDataClear(r.Context(), userFrom(r).ID, siteID, body.Confirmation, s.siteCacheCleanup())
	} else if *body.RetryJobID > 0 {
		job, err = s.Store.RetrySiteDataClear(r.Context(), userFrom(r).ID, siteID, *body.RetryJobID, body.Confirmation, s.siteCacheCleanup())
	} else {
		jsonError(w, http.StatusBadRequest, "invalid_job", "清空任务参数无效")
		return
	}
	if err != nil {
		siteWriteError(w, err, "site_clear_failed", "站点数据清空失败")
		return
	}
	s.ReportCache.Purge(r.Context(), siteID)
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) siteDataClearJob(w http.ResponseWriter, r *http.Request) {
	siteID, err := parseSiteID(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "站点参数无效")
		return
	}
	var job *domain.SiteDataClearJob
	if rawID := chi.URLParam(r, "jobID"); rawID == "" {
		job, err = s.Store.LatestSiteDataClearJobForUser(r.Context(), userFrom(r).ID, siteID)
	} else {
		jobID, parseErr := strconv.ParseInt(rawID, 10, 64)
		if parseErr != nil || jobID <= 0 {
			jsonError(w, http.StatusBadRequest, "invalid_job", "清空任务参数无效")
			return
		}
		var found domain.SiteDataClearJob
		found, err = s.Store.SiteDataClearJobForUser(r.Context(), userFrom(r).ID, siteID, jobID)
		job = &found
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "site_clear_job_not_found", "清空任务不存在")
		} else {
			jsonError(w, http.StatusInternalServerError, "site_clear_job_failed", "清空任务读取失败")
		}
		return
	}
	if job == nil {
		w.WriteHeader(http.StatusNoContent)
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
