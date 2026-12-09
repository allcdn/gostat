package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gostat/internal/analytics"
)

func siteMetricIDs(query url.Values) ([]int64, error) {
	values := query["site_ids"]
	if len(values) != 1 || len(values[0]) > 20*analytics.MaxSiteMetricsBatch {
		return nil, analytics.ErrInvalidFilter
	}
	parts := strings.SplitN(values[0], ",", analytics.MaxSiteMetricsBatch+1)
	if len(parts) > analytics.MaxSiteMetricsBatch {
		return nil, analytics.ErrInvalidFilter
	}
	ids := make([]int64, 0, len(parts))
	seen := make(map[int64]bool, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseUint(part, 10, 63)
		id := int64(value)
		if err != nil || id == 0 || seen[id] {
			return nil, analytics.ErrInvalidFilter
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

func (s *Server) v2SiteMetrics(w http.ResponseWriter, r *http.Request) {
	ids, err := siteMetricIDs(r.URL.Query())
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_site", "请提供有效且不重复的站点编号，单批最多 50 个")
		return
	}
	now := time.Now().UTC()
	store := s.Analytics
	if store == nil {
		store = analytics.NewWithBaseURL(s.Store.DB(), "")
	}
	snapshot, err := store.SiteListMetrics(r.Context(), userFrom(r).ID, ids, now, s.ReportCache)
	if err != nil {
		reportError(w, r, "site-metrics", err)
		return
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		reportError(w, r, "site-metrics", err)
		return
	}
	w.Header().Set("X-Gostat-Cache", snapshot.Cache)
	writeReportJSON(w, r, raw)
}
