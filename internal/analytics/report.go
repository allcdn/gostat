package analytics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultReportDays = 7
	MaxReportDays     = 366
	DefaultPageSize   = 20
	MaxPageSize       = 500
	MaxReportPage     = 500
	dateLayout        = "2006-01-02"
)

var (
	ErrInvalidDateRange = errors.New("invalid report date range")
	ErrDateRangeTooLong = errors.New("report date range exceeds 366 days")
	ErrInvalidSort      = errors.New("invalid report sort")
	ErrPageOutOfRange   = errors.New("report page exceeds limit")
	ErrNilDatabase      = errors.New("analytics database is nil")
	ErrInvalidFilter    = errors.New("invalid report filter")
)

const (
	ReportOverview    = "overview"
	ReportRealtime    = "realtime"
	ReportVisits      = "visits"
	ReportTrend       = "trend"
	ReportSource      = "source"
	ReportEngine      = "engine"
	ReportKeyword     = "keyword"
	ReportExternal    = "external"
	ReportInternal    = "internal"
	ReportPage        = "page"
	ReportLanding     = "landing"
	ReportDomain      = "domain"
	ReportClickmap    = "clickmap"
	ReportJourney     = "journey"
	ReportEvent       = "event"
	ReportConversion  = "conversion"
	ReportPath        = "path"
	ReportRegion      = "region"
	ReportEnvironment = "environment"
	ReportVisitor     = "visitor"
	ReportBrowser     = "browser"
	ReportDevice      = "device"
	ReportOS          = "os"
	ReportISP         = "isp"
	ReportLanguage    = "language"
	ReportResolution  = "resolution"
	ReportIP          = "ip"
	ReportSpider      = "spider"
)

// ParseReportType 校验并规范化报表类型。
func ParseReportType(raw string) (string, error) {
	canonical := strings.ToLower(strings.TrimSpace(raw))
	switch canonical {
	case ReportOverview, ReportRealtime, ReportVisits, ReportTrend, ReportSource, ReportEngine,
		ReportKeyword, ReportExternal, ReportInternal, ReportPage, ReportLanding,
		ReportDomain, ReportClickmap, ReportJourney, ReportEvent, ReportConversion,
		ReportPath, ReportRegion, ReportEnvironment, ReportVisitor, ReportBrowser,
		ReportDevice, ReportOS, ReportISP, ReportLanguage, ReportResolution,
		ReportIP, ReportSpider:
		return canonical, nil
	default:
		return "", fmt.Errorf("unknown report type %q", raw)
	}
}

// Filter 由所有 v2 报表共用。Start 和 End 是包含首尾的本地日期。
// 两者都为空时，默认查询最近七个本地自然日。
type Filter struct {
	SiteID      int64     `json:"site_id"`
	Start       string    `json:"start,omitempty"`
	End         string    `json:"end,omitempty"`
	Timezone    string    `json:"timezone,omitempty"`
	Granularity string    `json:"granularity,omitempty"`
	Metric      string    `json:"metric,omitempty"`
	Compare     string    `json:"compare,omitempty"`
	Dimension   string    `json:"dimension,omitempty"`
	ReportType  string    `json:"report_type,omitempty"`
	Sort        string    `json:"sort,omitempty"`
	Order       string    `json:"order,omitempty"`
	Page        int       `json:"page,omitempty"`
	PageSize    int       `json:"page_size,omitempty"`
	Cursor      string    `json:"cursor,omitempty"`
	Now         time.Time `json:"-"`

	// 控制台 API 接受的查询筛选条件。值为空表示全部。
	Source      string `json:"source,omitempty"`
	Device      string `json:"device,omitempty"`
	Region      string `json:"region,omitempty"`
	Visitor     string `json:"visitor,omitempty"`
	Browser     string `json:"browser,omitempty"`
	OS          string `json:"os,omitempty"`
	Host        string `json:"host,omitempty"`
	EntryPath   string `json:"entry_path,omitempty"`
	IP          string `json:"ip,omitempty"`
	VisitorType string `json:"visitor_type,omitempty"`
	Keyword     string `json:"keyword,omitempty"`
	Window      int    `json:"window,omitempty"`
}

// Summary 是所有报表共同返回的指标结构。
// AvgDuration 的单位为秒，BounceRate 的取值范围为 [0,1]。
type Summary struct {
	NewVisitors         int64     `json:"new_visitors"`
	OldVisitors         int64     `json:"old_visitors"`
	Coverage            *Coverage `json:"coverage,omitempty"`
	CompareCoverage     *Coverage `json:"compare_coverage,omitempty"`
	BounceRateAvailable bool      `json:"bounce_rate_available"`
	PV                  int64     `json:"pv"`
	UV                  int64     `json:"uv"`
	IP                  int64     `json:"ip"`
	Visits              int64     `json:"visits"`
	Sessions            int64     `json:"sessions"`
	BounceRate          float64   `json:"bounce_rate"`
	AvgDuration         float64   `json:"avg_duration"`
	Conversions         int64     `json:"conversions"`
	ComparePV           int64     `json:"compare_pv,omitempty"`
	CompareUV           int64     `json:"compare_uv,omitempty"`
	CompareIP           int64     `json:"compare_ip,omitempty"`
	CompareVisits       int64     `json:"compare_visits,omitempty"`
	CompareBounceRate   float64   `json:"compare_bounce_rate,omitempty"`
	CompareAvgDuration  float64   `json:"compare_avg_duration,omitempty"`
	CompareConversions  int64     `json:"compare_conversions,omitempty"`
}

type SeriesPoint struct {
	Coverage        *Coverage `json:"coverage,omitempty"`
	CompareCoverage *Coverage `json:"compare_coverage,omitempty"`
	NewVisitors     int64     `json:"new_visitors,omitempty"`
	OldVisitors     int64     `json:"old_visitors,omitempty"`
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	PV              int64     `json:"pv"`
	UV              int64     `json:"uv"`
	IP              int64     `json:"ip"`
	Visits          int64     `json:"visits"`
	Conversions     int64     `json:"conversions"`
	ComparePV       int64     `json:"compare_pv,omitempty"`
	CompareUV       int64     `json:"compare_uv,omitempty"`
	CompareIP       int64     `json:"compare_ip,omitempty"`
	CompareVisits   int64     `json:"compare_visits,omitempty"`
}

type ReportRow struct {
	Accuracy     string  `json:"accuracy,omitempty"`
	Rank         int     `json:"rank"`
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	Dimension    string  `json:"dimension,omitempty"`
	PV           int64   `json:"pv"`
	UV           int64   `json:"uv"`
	IP           int64   `json:"ip"`
	Visits       int64   `json:"visits"`
	Share        float64 `json:"share"`
	BounceRate   float64 `json:"bounce_rate"`
	AvgDuration  float64 `json:"avg_duration"`
	ChangePct    float64 `json:"change_pct"`
	StartedAt    string  `json:"started_at,omitempty"`
	EndedAt      string  `json:"ended_at,omitempty"`
	Host         string  `json:"host,omitempty"`
	Country      string  `json:"country,omitempty"`
	Province     string  `json:"province,omitempty"`
	City         string  `json:"city,omitempty"`
	ISP          string  `json:"isp,omitempty"`
	VisitorType  string  `json:"visitor_type,omitempty"`
	OS           string  `json:"os,omitempty"`
	Browser      string  `json:"browser,omitempty"`
	Device       string  `json:"device,omitempty"`
	Keyword      string  `json:"keyword,omitempty"`
	Referrer     string  `json:"referrer,omitempty"`
	EntryPath    string  `json:"entry_path,omitempty"`
	ExitPath     string  `json:"exit_path,omitempty"`
	PageViews    int64   `json:"page_views,omitempty"`
	Duration     float64 `json:"duration,omitempty"`
	IPDisplay    string  `json:"ip_display,omitempty"`
	SourceType   string  `json:"source_type,omitempty"`
	SourceDomain string  `json:"source_domain,omitempty"`
	CrawlCount   int64   `json:"crawl_count,omitempty"`
	CrawlPages   int64   `json:"crawl_pages,omitempty"`
	CrawlerIPs   int64   `json:"crawler_ips,omitempty"`
}

type Column struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"`
}

type OverviewBlock struct {
	Today          Summary     `json:"today"`
	Yesterday      Summary     `json:"yesterday"`
	Forecast       Summary     `json:"forecast"`
	YesterdayAtNow Summary     `json:"yesterday_at_now"`
	YesterdayEnd   *time.Time  `json:"yesterday_at_now_end,omitempty"`
	TopKeywords    []ReportRow `json:"top_keywords"`
	TopSources     []ReportRow `json:"top_sources"`
	TopLanding     []ReportRow `json:"top_landing"`
	TopPages       []ReportRow `json:"top_pages"`
	TopISP         []ReportRow `json:"top_isp"`
	TopLanguage    []ReportRow `json:"top_language"`
	TopResolution  []ReportRow `json:"top_resolution"`
	NewVisitors    int64       `json:"new_visitors"`
	OldVisitors    int64       `json:"old_visitors"`
	Regions        []ReportRow `json:"regions"`
}

type Report struct {
	Type        string            `json:"type"`
	Unavailable map[string]string `json:"unavailable,omitempty"`
	Granularity string            `json:"granularity,omitempty"`
	Summary     Summary           `json:"summary"`
	Series      []SeriesPoint     `json:"series"`
	Rows        []ReportRow       `json:"rows"`
	Columns     []Column          `json:"columns"`
	Overview    *OverviewBlock    `json:"overview,omitempty"`
	Compare     string            `json:"compare,omitempty"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Coverage    Coverage          `json:"coverage"`
	Warnings    []string          `json:"warnings,omitempty"`
	Window      int               `json:"window,omitempty"`
	TotalRows   *int64            `json:"total,omitempty"`
	NextCursor  string            `json:"next_cursor,omitempty"`
	URLBase     string            `json:"url_base,omitempty"`
	Spider      *SpiderSummary    `json:"spider,omitempty"`
}

type SpiderSummary struct {
	CrawlerTypes int64 `json:"crawler_types"`
	CrawlCount   int64 `json:"crawl_count"`
	CrawlPages   int64 `json:"crawl_pages"`
	CrawlerIPs   int64 `json:"crawler_ips"`
}

type Coverage struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	State    string    `json:"state"`
	Accuracy string    `json:"accuracy"`
	Reason   string    `json:"reason,omitempty"`
}

// ReportStore 是 v2 报表访问层。它与 Store 共用同一个数据库连接，同时提供新版方法签名而不影响旧调用方。
type ReportStore struct {
	db      *sql.DB
	baseURL string
}

func NewReportStore(db *sql.DB) *ReportStore {
	return &ReportStore{db: db}
}

func NewReportStoreWithBaseURL(db *sql.DB, baseURL string) *ReportStore {
	return &ReportStore{db: db, baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

func (s *ReportStore) store() (*Store, error) {
	if s == nil || s.db == nil {
		return nil, ErrNilDatabase
	}
	return &Store{db: s.db, urlBase: s.baseURL}, nil
}

func (s *ReportStore) Overview(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.V2Overview(ctx, filter)
}

func (s *ReportStore) Report(ctx context.Context, reportType string, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.V2Report(ctx, reportType, filter)
}

func (s *ReportStore) Realtime(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Realtime(ctx, filter)
}

func (s *ReportStore) Region(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Region(ctx, filter)
}

func (s *ReportStore) Clickmap(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Clickmap(ctx, filter)
}

func (s *ReportStore) Journey(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Journey(ctx, filter)
}

func (s *ReportStore) Event(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Event(ctx, filter)
}

func (s *ReportStore) Conversion(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Conversion(ctx, filter)
}

func (s *ReportStore) Environment(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Environment(ctx, filter)
}

func (s *ReportStore) Visitor(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Visitor(ctx, filter)
}

func (s *ReportStore) Source(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Source(ctx, filter)
}

func (s *ReportStore) Pages(ctx context.Context, filter Filter) (Report, error) {
	store, err := s.store()
	if err != nil {
		return Report{}, err
	}
	return store.Pages(ctx, filter)
}

type resolvedFilter struct {
	Filter
	StartAt    time.Time
	EndAt      time.Time
	EndDate    time.Time
	Loc        *time.Location
	Now        time.Time
	detailDays map[time.Time]bool
	summaries  map[summaryKey]Summary
}

func resolveFilter(filter Filter, now time.Time) (resolvedFilter, error) {
	if filter.SiteID <= 0 {
		return resolvedFilter{}, fmt.Errorf("%w: site_id is required", ErrInvalidFilter)
	}
	if filter.Now.IsZero() {
		filter.Now = now
	}
	if filter.Now.IsZero() {
		filter.Now = time.Now().UTC()
	}
	locName := strings.TrimSpace(filter.Timezone)
	if locName == "" {
		locName = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(locName)
	if err != nil {
		return resolvedFilter{}, fmt.Errorf("invalid timezone %q: %w", locName, err)
	}

	startText := strings.TrimSpace(filter.Start)
	endText := strings.TrimSpace(filter.End)
	var startDate, endDate time.Time
	switch {
	case startText == "" && endText == "":
		localNow := filter.Now.In(loc)
		endDate = dateAt(localNow, loc)
		startDate = endDate.AddDate(0, 0, -(DefaultReportDays - 1))
	case startText == "" || endText == "":
		return resolvedFilter{}, fmt.Errorf("%w: start and end must be provided together", ErrInvalidDateRange)
	default:
		startDate, err = time.ParseInLocation(dateLayout, startText, loc)
		if err != nil {
			return resolvedFilter{}, fmt.Errorf("%w: invalid start date", ErrInvalidDateRange)
		}
		endDate, err = time.ParseInLocation(dateLayout, endText, loc)
		if err != nil {
			return resolvedFilter{}, fmt.Errorf("%w: invalid end date", ErrInvalidDateRange)
		}
	}
	if endDate.Before(startDate) {
		return resolvedFilter{}, fmt.Errorf("%w: end date precedes start date", ErrInvalidDateRange)
	}

	days := naturalDays(startDate, endDate)
	if days > MaxReportDays {
		return resolvedFilter{}, ErrDateRangeTooLong
	}
	endAt := endDate.AddDate(0, 0, 1)
	return resolvedFilter{
		Filter:     filter,
		StartAt:    startDate,
		EndAt:      endAt,
		EndDate:    endDate,
		Loc:        loc,
		Now:        filter.Now.In(loc),
		detailDays: make(map[time.Time]bool),
		summaries:  make(map[summaryKey]Summary),
	}, nil
}

func dateAt(t time.Time, loc *time.Location) time.Time {
	local := t.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

func naturalDays(start, end time.Time) int {
	return int((civilDate(end, time.UTC).Unix()-civilDate(start, time.UTC).Unix())/86400) + 1
}

func normalizePagination(filter Filter) (limit, offset int, err error) {
	limit = filter.PageSize
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	if page > MaxReportPage {
		return 0, 0, ErrPageOutOfRange
	}
	return limit, (page - 1) * limit, nil
}

func normalizeSort(filter Filter, allowed map[string]string, fallback string) (column, direction string, err error) {
	sortKey := strings.ToLower(strings.TrimSpace(filter.Sort))
	if sortKey == "" {
		metric := strings.ToLower(strings.TrimSpace(filter.Metric))
		if _, ok := allowed[metric]; ok {
			sortKey = metric
		}
	}
	if sortKey == "" {
		sortKey = fallback
	}
	column, ok := allowed[sortKey]
	if !ok {
		return "", "", fmt.Errorf("%w: %q", ErrInvalidSort, sortKey)
	}
	direction = strings.ToLower(strings.TrimSpace(filter.Order))
	if direction == "" {
		direction = "desc"
	}
	if direction != "asc" && direction != "desc" {
		return "", "", fmt.Errorf("%w: order must be asc or desc", ErrInvalidSort)
	}
	return column, direction, nil
}

type dimensionFilter struct {
	Dimension string
	Value     string
}

func activeDimensionFilters(filter Filter) ([]dimensionFilter, error) {
	filters := make([]dimensionFilter, 0, 4)
	add := func(dimension, value string, max int) error {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil
		}
		if len(value) > max {
			return fmt.Errorf("%w: %s filter is too long", ErrInvalidFilter, dimension)
		}
		if strings.ContainsRune(value, '\x00') {
			return fmt.Errorf("%w: %s filter contains NUL", ErrInvalidFilter, dimension)
		}
		filters = append(filters, dimensionFilter{Dimension: dimension, Value: value})
		return nil
	}
	source := strings.TrimSpace(filter.Source)
	if source != "" {
		source = normalizeSourceType(source)
	}
	if err := add("source_type", source, 64); err != nil {
		return nil, err
	}
	if err := add("device", filter.Device, 64); err != nil {
		return nil, err
	}
	if err := add("region", filter.Region, 255); err != nil {
		return nil, err
	}
	visitor := strings.TrimSpace(filter.Visitor)
	if alias := strings.TrimSpace(filter.VisitorType); alias != "" {
		if visitor != "" && visitor != alias {
			return nil, fmt.Errorf("%w: conflicting visitor types", ErrInvalidFilter)
		}
		visitor = alias
	}
	if visitor != "" && visitor != "old" && visitor != "new" {
		return nil, fmt.Errorf("%w: invalid visitor type", ErrInvalidFilter)
	}
	if err := add("visitor_type", visitor, 32); err != nil {
		return nil, err
	}
	for _, f := range []dimensionFilter{{"browser", filter.Browser}, {"os", filter.OS}, {"search_keyword", filter.Keyword}} {
		if err := add(f.Dimension, f.Value, 255); err != nil {
			return nil, err
		}
	}
	if filter.Host != "" || filter.EntryPath != "" || (filter.IP != "" && filter.ReportType != ReportIP) {
		return nil, fmt.Errorf("%w: unsupported detail filter for this report", ErrInvalidFilter)
	}
	return filters, nil
}

func newReport(reportType string, filter Filter) Report {
	now := filter.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return Report{
		Type:      reportType,
		Rows:      []ReportRow{},
		Series:    []SeriesPoint{},
		Compare:   strings.TrimSpace(filter.Compare),
		UpdatedAt: now.UTC(),
	}
}

func (s *Store) newReport(reportType string, filter Filter) Report {
	report := newReport(reportType, filter)
	report.URLBase = s.urlBase
	return report
}

func share(metric, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return round3(float64(metric) / float64(total))
}

func fullPageURL(value, base string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err == nil && parsed.IsAbs() && parsed.Host != "" {
		parsed.Fragment = ""
		parsed.RawQuery = ""
		return parsed.String()
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return value
	}
	if strings.HasPrefix(value, "//") {
		baseScheme := "https:"
		if parsedBase, err := url.Parse(base); err == nil && parsedBase.Scheme != "" {
			baseScheme = parsedBase.Scheme + ":"
		}
		return stripURLQuery(baseScheme + value)
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	if parsed, err := url.Parse(value); err == nil {
		parsed.RawQuery = ""
		parsed.Fragment = ""
		value = parsed.String()
	}
	completed := stripURLQuery(base + value)
	return completed
}

func stripURLQuery(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	if parsed.Scheme == "http" || parsed.Scheme == "https" {
		if parsed.Host == "" {
			return value
		}
	}
	return parsed.String()
}

func (s *Store) absoluteHostKey(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err == nil && parsed.IsAbs() && parsed.Host != "" {
		return parsed.Scheme + "://" + parsed.Host
	}
	if strings.HasPrefix(value, "//") {
		scheme := "https"
		if base, err := url.Parse(s.urlBase); err == nil && base.Scheme != "" {
			scheme = base.Scheme
		}
		return scheme + ":" + value
	}
	if strings.Contains(value, "://") {
		return value
	}
	base, err := url.Parse(s.urlBase)
	if err != nil || base.Scheme == "" {
		return value
	}
	return base.Scheme + "://" + strings.Trim(value, "/")
}

func averageDuration(durationMS int64, sessions int64) float64 {
	if sessions <= 0 {
		return 0
	}
	return round2(float64(durationMS) / float64(sessions) / 1000)
}

func bounceRate(bounces, sessions int64) float64 {
	if sessions <= 0 {
		return 0
	}
	return round3(float64(bounces) / float64(sessions))
}

func scaleSummary(value Summary, factor float64) Summary {
	if factor <= 0 {
		return Summary{}
	}
	return Summary{
		NewVisitors: int64(math.Round(float64(value.NewVisitors) * factor)),
		OldVisitors: int64(math.Round(float64(value.OldVisitors) * factor)),
		PV:          int64(math.Round(float64(value.PV) * factor)),
		UV:          int64(math.Round(float64(value.UV) * factor)),
		IP:          int64(math.Round(float64(value.IP) * factor)),
		Visits:      int64(math.Round(float64(value.Visits) * factor)),
		Sessions:    int64(math.Round(float64(value.Sessions) * factor)),
		BounceRate:  value.BounceRate,
		AvgDuration: value.AvgDuration,
		Conversions: int64(math.Round(float64(value.Conversions) * factor)),
	}
}

// Overview 实现概况报表。它按站点时区解析日期，查询范围不会超出规范化后的日期区间。
func (s *Store) V2Overview(ctx context.Context, filter Filter) (Report, error) {
	if s == nil || s.db == nil {
		return Report{}, ErrNilDatabase
	}
	s, resolved, release, err := s.resolveReport(ctx, filter, true)
	if err != nil {
		return Report{}, err
	}
	defer release()
	report := s.newReport(ReportOverview, filter)
	report.UpdatedAt = resolved.Now.UTC()
	report.Columns = reportColumns

	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}

	todayStart := dateAt(resolved.Now, resolved.Loc)
	nowEnd := resolved.Now
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}
	report.Overview = &OverviewBlock{}
	card := func(module string, start, end time.Time) (Summary, error) {
		if len(filters) == 0 {
			return s.cardSummary(ctx, filter.SiteID, start, end)
		}
		value, err := s.scopedSummary(ctx, resolved, start, end, filters, true)
		if err == nil && value.Coverage.Accuracy == "unavailable" {
			report.markUnavailable(value.Coverage.Reason, module)
		}
		return value, err
	}
	report.Overview.Today, err = card("overview.today", todayStart, nowEnd)
	if err != nil {
		return Report{}, err
	}
	report.Overview.Yesterday, err = card("overview.yesterday", yesterdayStart, todayStart)
	if err != nil {
		return Report{}, err
	}
	elapsed := resolved.Now.Sub(todayStart)
	yesterdayEnd := yesterdayAtNow(nowEnd)
	report.Overview.YesterdayAtNow, err = card("overview.yesterday_at_now", yesterdayStart, yesterdayEnd)
	if err != nil {
		return Report{}, err
	}
	report.Overview.YesterdayEnd = &yesterdayEnd
	if elapsed > 0 {
		if reason := report.Unavailable["overview.today"]; reason != "" {
			report.markUnavailable(reason, "overview.forecast")
		} else {
			report.Overview.Forecast = scaleSummary(report.Overview.Today, float64(todayStart.AddDate(0, 0, 1).Sub(todayStart))/float64(elapsed))
		}
	}

	topFilter := filter
	topFilter.Page = 1
	topFilter.PageSize = 10
	topFilter.Metric = "pv"
	topFilter.Sort = ""
	topFilter.Order = "desc"
	topFilter.Start = resolved.StartAt.Format(dateLayout)
	topFilter.End = resolved.EndDate.Format(dateLayout)
	topFilter.Now = resolved.Now

	o := report.Overview
	for _, ranking := range []struct {
		module, dim, metric string
		rows                *[]ReportRow
	}{
		{"overview.top_sources", "source_domain", "visits", &o.TopSources},
		{"overview.top_keywords", "search_keyword", "visits", &o.TopKeywords},
		{"overview.top_pages", "page", "pv", &o.TopPages},
		{"overview.regions", "region", "pv", &o.Regions},
		{"overview.top_isp", "isp", "pv", &o.TopISP},
		{"overview.top_language", "language", "pv", &o.TopLanguage},
		{"overview.top_resolution", "resolution", "pv", &o.TopResolution},
	} {
		topFilter.Metric = ranking.metric
		*ranking.rows, _, err = s.dimensionRows(ctx, ranking.dim, topFilter, resolved, report.Summary, []string{ranking.dim}, ranking.metric)
		if err := report.rowsError(ranking.module, err); err != nil {
			return Report{}, err
		}
		if *ranking.rows == nil {
			*ranking.rows = []ReportRow{}
		}
	}
	topFilter.Metric = "visits"
	o.TopLanding, err = s.landingRows(ctx, topFilter, resolved)
	if err := report.rowsError("overview.top_landing", err); err != nil {
		return Report{}, err
	}
	if o.TopLanding == nil {
		o.TopLanding = []ReportRow{}
	}
	if reason := report.Unavailable["overview.top_pages"]; reason != "" {
		report.markUnavailable(reason, "rows")
	}
	if reason := report.Unavailable["summary"]; reason != "" {
		report.markUnavailable(reason, "overview.new_visitors", "overview.old_visitors")
	}
	report.Overview.NewVisitors = report.Summary.NewVisitors
	report.Overview.OldVisitors = report.Summary.OldVisitors
	report.Rows = report.Overview.TopPages
	return report, nil
}

// Report 通过统一入口分派规范化后的报表类型。
func (s *Store) V2Report(ctx context.Context, reportType string, filter Filter) (Report, error) {
	kind, err := ParseReportType(reportType)
	if err != nil {
		return Report{}, err
	}
	switch kind {
	case ReportOverview:
		return s.V2Overview(ctx, filter)
	case ReportRealtime:
		return s.Realtime(ctx, filter)
	case ReportVisits:
		return s.Visits(ctx, filter)
	case ReportTrend:
		return s.trend(ctx, filter)
	case ReportSource, ReportEngine, ReportKeyword, ReportExternal, ReportInternal:
		return s.Source(ctx, filterWithReportKind(filter, kind))
	case ReportPage, ReportDomain:
		return s.Pages(ctx, filterWithReportKind(filter, kind))
	case ReportLanding:
		return s.landing(ctx, filter)
	case ReportClickmap:
		return s.Clickmap(ctx, filter)
	case ReportJourney, ReportPath:
		return s.Journey(ctx, filterWithReportKind(filter, kind))
	case ReportEvent:
		return s.Event(ctx, filter)
	case ReportConversion:
		return s.Conversion(ctx, filter)
	case ReportRegion:
		return s.Region(ctx, filterWithReportKind(filter, kind))
	case ReportEnvironment:
		return s.Environment(ctx, filterWithReportKind(filter, kind))
	case ReportVisitor:
		return s.Visitor(ctx, filterWithReportKind(filter, kind))
	case ReportBrowser, ReportDevice, ReportOS, ReportISP, ReportLanguage, ReportResolution:
		return s.DimensionReport(ctx, kind, filter)
	case ReportIP:
		return s.IPReport(ctx, filter)
	case ReportSpider:
		return s.SpiderReport(ctx, filter)
	default:
		return Report{}, fmt.Errorf("unsupported report type %q", reportType)
	}
}

func filterWithReportKind(filter Filter, kind string) Filter {
	filter.ReportType = kind
	return filter
}

func newCoverage(filter resolvedFilter) Coverage {
	return Coverage{
		Start:    filter.StartAt,
		End:      filter.EndAt,
		State:    "partial",
		Accuracy: "estimated",
	}
}

var reportColumns = []Column{
	{Key: "rank", Label: "排名", Type: "number"},
	{Key: "label", Label: "名称", Type: "text"},
	{Key: "pv", Label: "浏览量(PV)", Type: "number"},
	{Key: "uv", Label: "访客数(UV)", Type: "number"},
	{Key: "ip", Label: "IP数", Type: "number"},
	{Key: "visits", Label: "访问次数", Type: "number"},
	{Key: "share", Label: "占比", Type: "percent"},
	{Key: "bounce_rate", Label: "跳出率", Type: "percent"},
	{Key: "avg_duration", Label: "平均访问时长", Type: "duration"},
}

var trendReportColumns = []Column{
	{Key: "label", Label: "时间", Type: "text"},
	{Key: "ip", Label: "独立 IP", Type: "number"},
	{Key: "uv", Label: "访客数（UV）", Type: "number"},
	{Key: "pv", Label: "浏览量（PV）", Type: "number"},
	{Key: "visits", Label: "访问次数", Type: "number"},
	{Key: "change_pct", Label: "变化率", Type: "percent"},
}

var realtimeColumns = []Column{
	{Key: "started_at", Label: "访问时间", Type: "datetime"},
	{Key: "visitor_type", Label: "访客类型", Type: "text"},
	{Key: "host", Label: "域名", Type: "text"},
	{Key: "city", Label: "城市", Type: "text"},
	{Key: "ip_display", Label: "IP 地址", Type: "text"},
	{Key: "os", Label: "访客系统", Type: "text"},
	{Key: "browser", Label: "浏览器", Type: "text"},
	{Key: "device", Label: "访客设备", Type: "text"},
	{Key: "page_views", Label: "访问页数", Type: "number"},
	{Key: "duration", Label: "访问时长", Type: "duration"},
	{Key: "keyword", Label: "关键词", Type: "text"},
	{Key: "source", Label: "来路", Type: "text"},
	{Key: "entry_path", Label: "入口页", Type: "text"},
}

var visitsColumns = []Column{
	{Key: "started_at", Label: "访问时间", Type: "datetime"},
	{Key: "visitor_type", Label: "访客类型", Type: "text"},
	{Key: "host", Label: "受访域名", Type: "text"},
	{Key: "city", Label: "地区", Type: "text"},
	{Key: "os", Label: "操作系统", Type: "text"},
	{Key: "browser", Label: "浏览器", Type: "text"},
	{Key: "device", Label: "客户端", Type: "text"},
	{Key: "page_views", Label: "访问页数", Type: "number"},
	{Key: "duration", Label: "访问时长", Type: "duration"},
	{Key: "keyword", Label: "关键词", Type: "text"},
	{Key: "source", Label: "来路", Type: "text"},
	{Key: "entry_path", Label: "入口页", Type: "text"},
}

var spiderColumns = []Column{
	{Key: "rank", Label: "排名", Type: "number"},
	{Key: "label", Label: "蜘蛛/爬虫", Type: "text"},
	{Key: "crawl_count", Label: "爬取次数", Type: "number"},
	{Key: "crawl_pages", Label: "爬取页面数", Type: "number"},
	{Key: "crawler_ips", Label: "独立爬虫 IP", Type: "number"},
}
