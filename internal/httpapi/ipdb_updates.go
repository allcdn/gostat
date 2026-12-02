package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"gostat/internal/geo"
)

func (s *Server) ipdbUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.GeoUpdater == nil {
		jsonError(w, http.StatusServiceUnavailable, "ipdb_unavailable", "IP 库更新服务不可用")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.GeoUpdater.Status())
}

func (s *Server) saveIPDBSchedule(w http.ResponseWriter, r *http.Request) {
	if s.GeoUpdater == nil {
		jsonError(w, http.StatusServiceUnavailable, "ipdb_unavailable", "IP 库更新服务不可用")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var body struct {
		IntervalHours *int `json:"interval_hours"`
	}
	if err := decodeJSON(r, &body); err != nil || body.IntervalHours == nil || !geo.ValidUpdateInterval(*body.IntervalHours) {
		jsonError(w, http.StatusBadRequest, "invalid_ipdb_interval", "请选择有效的 IP 库更新周期")
		return
	}
	if err := s.GeoUpdater.SetInterval(*body.IntervalHours); err != nil {
		jsonError(w, http.StatusInternalServerError, "ipdb_schedule_error", "保存 IP 库更新周期失败")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "ipdb.schedule.update", "global", 0, `{"interval_hours":`+strconv.Itoa(*body.IntervalHours)+`}`)
	writeJSON(w, http.StatusOK, s.GeoUpdater.Status())
}

func (s *Server) startIPDBUpdate(w http.ResponseWriter, r *http.Request) {
	if s.GeoUpdater == nil {
		jsonError(w, http.StatusServiceUnavailable, "ipdb_unavailable", "IP 库更新服务不可用")
		return
	}
	if err := s.GeoUpdater.Start(); errors.Is(err, geo.ErrUpdateRunning) {
		jsonError(w, http.StatusConflict, "ipdb_update_running", "IP 库正在更新")
		return
	}
	s.Store.Audit(r.Context(), userFrom(r).ID, "ipdb.update.start", "global", 0, "")
	writeJSON(w, http.StatusAccepted, s.GeoUpdater.Status())
}
