package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"

	"gostat/internal/analytics"
	"gostat/internal/domain"
	"gostat/internal/reportcache"
)

// NewReportCache 只注册返回聚合行的报表。新增报表默认回源，实时与可识别的访问记录不入缓存。
func NewReportCache(client *redis.Client, namespace string) *reportcache.Cache {
	return reportcache.New(client, namespace,
		analytics.ReportTrend, analytics.ReportSource, analytics.ReportEngine, analytics.ReportKeyword,
		analytics.ReportExternal, analytics.ReportInternal, analytics.ReportSourceRise, analytics.ReportPage,
		analytics.ReportLanding, analytics.ReportDomain, analytics.ReportRegion, analytics.ReportEnvironment,
		analytics.ReportVisitor, analytics.ReportLoyalty, analytics.ReportActivity, analytics.ReportBrowser,
		analytics.ReportDevice, analytics.ReportOS, analytics.ReportISP, analytics.ReportLanguage,
		analytics.ReportResolution, analytics.ReportSpider)
}

func (s *Server) reportSnapshotKey(site domain.Site, version int64, kind string, f analytics.Filter, base string) (reportcache.Key, bool) {
	overview := kind == analytics.ReportOverview && f.Dashboard
	if s.ReportCache == nil || version < 0 || f.IP != "" || f.EntryPath != "" || f.Keyword != "" || f.Cursor != "" ||
		(!overview && !s.ReportCache.SupportsReport(kind)) {
		return reportcache.Key{}, false
	}
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		return reportcache.Key{}, false
	}
	// Filter 的 JSON 不含每次请求变化的 Now，也不含视图标记；精简表格不能复用完整序列。
	variant, err := json.Marshal(struct {
		Base   string
		Filter analytics.Filter
		Table  bool
	}{base, f, f.TableView})
	if err != nil {
		return reportcache.Key{}, false
	}
	day := f.Now.In(loc).Format(time.DateOnly)
	if overview {
		return s.ReportCache.Key(site, version, day, variant), true
	}
	return s.ReportCache.ReportKey(site, version, day, kind, variant)
}

func (s *Server) v2Overview(w http.ResponseWriter, r *http.Request) {
	s.serveV2Report(w, r, analytics.ReportOverview)
}

func (s *Server) v2Report(w http.ResponseWriter, r *http.Request) {
	reportType := chi.URLParam(r, "reportType")
	if reportType == "" {
		reportType = strings.TrimPrefix(r.URL.Path, "/api/admin/v2/report/")
	}
	s.serveV2Report(w, r, reportType)
}

func (s *Server) serveV2Report(w http.ResponseWriter, r *http.Request, kind string) {
	site, version, err := s.siteFromQuery(w, r)
	if err != nil {
		return
	}
	reportType, err := analytics.ParseReportType(kind)
	if err != nil {
		jsonError(w, http.StatusNotFound, "unknown_report", "报表不存在")
		return
	}
	filter, _, err := s.v2Filter(r, site)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "invalid_filter", err.Error())
		return
	}
	view := r.URL.Query().Get("view")
	filter.Dashboard = view == "dashboard" && reportType == analytics.ReportOverview
	filter.TableView = view == "table" && reportType != analytics.ReportOverview && reportType != analytics.ReportTrend && reportType != analytics.ReportRealtime
	if view != "" && view != "full" && !filter.Dashboard && !filter.TableView {
		jsonError(w, http.StatusBadRequest, "invalid_filter", "报表视图无效")
		return
	}
	if site.ClearingAt != nil {
		jsonError(w, http.StatusConflict, "site_data_clearing", "站点数据正在清空，请稍后重试")
		return
	}
	if reportType == analytics.ReportRealtime {
		// 实时窗口始终以服务器时钟为准，即使跨越本地午夜也不例外。
		filter.Start, filter.End = "", ""
	}
	base := s.publicBaseURL(r)
	key, cacheable := s.reportSnapshotKey(site, version, reportType, filter, base)
	store := s.Analytics
	if store != nil {
		store = store.WithBaseURL(base)
	}
	if store == nil {
		store = analytics.NewWithBaseURL(s.Store.DB(), base)
	}
	load := func(ctx context.Context) (reportcache.Value, bool, error) {
		report, err := store.V2Report(ctx, reportType, filter)
		if err != nil {
			return reportcache.Value{}, false, err
		}
		prepareReportResponse(&report, base)
		raw, err := json.Marshal(report)
		return reportcache.Value{At: report.UpdatedAt, Data: raw}, reportSnapshotEligible(&report), err
	}
	var value reportcache.Value
	status := reportcache.Bypass
	if cacheable {
		value, status, err = s.ReportCache.Load(r.Context(), key, filter.Now, load)
	} else {
		value, _, err = load(r.Context())
	}
	if err != nil {
		reportError(w, r, reportType, err)
		return
	}
	w.Header().Set("X-Gostat-Cache", status)
	writeReportJSON(w, r, value.Data)
}

func reportSnapshotEligible(report *analytics.Report) bool {
	if report.Type == analytics.ReportTrend && len(report.Warnings) > 0 {
		return false
	}
	if report.Coverage.Reason == "spider_rollup_lag" {
		return false
	}
	if len(report.Unavailable) == 0 {
		return true
	}
	// 昨日同刻没有明细时，已查证的概况和该缺口可以共用同一截止时间；其他缺失仍需回源。
	return report.Type == analytics.ReportOverview && report.Overview != nil && len(report.Unavailable) == 1 &&
		report.Unavailable["overview.yesterday_at_now"] == "detail_coverage_unavailable"
}

func prepareReportResponse(report *analytics.Report, base string) {
	if report.Type == analytics.ReportVisits {
		for i := range report.Rows {
			report.Rows[i].IPDisplay = ""
		}
		// 报表列切片可能被并发请求共享。
		columns := make([]analytics.Column, 0, len(report.Columns))
		for _, c := range report.Columns {
			if c.Key != "ip_display" {
				columns = append(columns, c)
			}
		}
		report.Columns = columns
	}
	report.URLBase = base
}

func reportError(w http.ResponseWriter, r *http.Request, report string, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, context.DeadlineExceeded):
		slog.WarnContext(r.Context(), "analytics report timed out",
			"request_id", requestIDFrom(r), "report", report)
		jsonError(w, http.StatusGatewayTimeout, "report_timeout", "报表查询超时")
	case errors.Is(err, analytics.ErrDateRangeTooLong):
		jsonError(w, http.StatusBadRequest, "date_range_too_large", "日期范围过大")
	case errors.Is(err, analytics.ErrPageSeekUnavailable):
		jsonError(w, http.StatusUnprocessableEntity, "page_seek_unavailable", "在可读取的明细和扫描上限内无法定位指定页")
	case errors.Is(err, analytics.ErrInvalidDateRange), errors.Is(err, analytics.ErrInvalidSort),
		errors.Is(err, analytics.ErrPageOutOfRange), errors.Is(err, analytics.ErrInvalidFilter):
		jsonError(w, http.StatusBadRequest, "invalid_filter", "报表筛选条件无效")
	default:
		slog.ErrorContext(r.Context(), "analytics report failed",
			"request_id", requestIDFrom(r), "report", report, "error", err)
		jsonError(w, http.StatusInternalServerError, "report_error", "读取报表失败")
	}
}

func (s *Server) v2Filter(r *http.Request, site domain.Site) (analytics.Filter, string, error) {
	loc, err := time.LoadLocation(site.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().UTC()
	start := r.URL.Query().Get("start")
	end := r.URL.Query().Get("end")
	if (start == "") != (end == "") {
		return analytics.Filter{}, "", analytics.ErrInvalidDateRange
	}
	if start == "" {
		localNow := now.In(loc)
		today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		start = today.AddDate(0, 0, -6).Format("2006-01-02")
		end = today.Format("2006-01-02")
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	page, err := parsePageParam(r.URL.Query().Get("page"))
	if err != nil {
		return analytics.Filter{}, "", err
	}
	rootPage, err := parsePageParam(r.URL.Query().Get("root_page"))
	if err != nil {
		return analytics.Filter{}, "", err
	}
	windowText := r.URL.Query().Get("window")
	if windowText == "" {
		windowText = r.URL.Query().Get("realtime_window")
	}
	window, _ := strconv.Atoi(windowText)
	granularity := r.URL.Query().Get("granularity")
	switch granularity {
	case "", "hour", "day", "week", "month":
	default:
		granularity = "day"
	}
	return analytics.Filter{
		SiteID: site.ID, Start: start, End: end, Timezone: site.Timezone,
		Granularity: granularity,
		Compare:     r.URL.Query().Get("compare"),
		Metric:      r.URL.Query().Get("metric"),
		Dimension:   r.URL.Query().Get("dimension"),
		Sort:        r.URL.Query().Get("sort"),
		Order:       r.URL.Query().Get("order"),
		Source:      r.URL.Query().Get("source"),
		Device:      r.URL.Query().Get("device"),
		Region:      r.URL.Query().Get("region"),
		Visitor:     r.URL.Query().Get("visitor"),
		Browser:     r.URL.Query().Get("browser"),
		OS:          r.URL.Query().Get("os"),
		Host:        r.URL.Query().Get("host"),
		EntryPath:   r.URL.Query().Get("entry_path"),
		IP:          r.URL.Query().Get("ip"),
		VisitorType: r.URL.Query().Get("visitor_type"),
		Keyword:     r.URL.Query().Get("keyword"),
		RootDomain:  r.URL.Query().Get("root_domain"),
		Cursor:      r.URL.Query().Get("cursor"),
		Page:        page, RootPage: rootPage, PageSize: pageSize, Now: now,
		Window: window,
	}, r.URL.Query().Get("compare"), nil
}

func parsePageParam(value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	page, err := strconv.ParseUint(value, 10, strconv.IntSize-1)
	if err != nil || page == 0 {
		return 0, analytics.ErrInvalidFilter
	}
	return int(page), nil
}
