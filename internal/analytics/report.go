package analytics

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"gostat/internal/domain"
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
	ErrInvalidDateRange    = errors.New("invalid report date range")
	ErrDateRangeTooLong    = errors.New("report date range exceeds 366 days")
	ErrInvalidSort         = errors.New("invalid report sort")
	ErrPageOutOfRange      = errors.New("report page exceeds limit")
	ErrNilDatabase         = errors.New("analytics database is nil")
	ErrInvalidFilter       = errors.New("invalid report filter")
	ErrPageSeekUnavailable = errors.New("page_seek_unavailable")
)

const (
	ReportOverview     = "overview"
	ReportRealtime     = "realtime"
	ReportVisits       = "visits"
	ReportTrend        = "trend"
	ReportSource       = "source"
	ReportEngine       = "engine"
	ReportKeyword      = "keyword"
	ReportExternal     = "external"
	ReportInternal     = "internal"
	ReportRecentSearch = "recent_search"
	ReportSourceRise   = "source_rise"
	ReportPage         = "page"
	ReportLanding      = "landing"
	ReportDomain       = "domain"
	ReportJourney      = "journey"
	ReportPath         = "path"
	ReportRegion       = "region"
	ReportEnvironment  = "environment"
	ReportVisitor      = "visitor"
	ReportLoyalty      = "loyalty"
	ReportActivity     = "activity"
	ReportBrowser      = "browser"
	ReportDevice       = "device"
	ReportOS           = "os"
	ReportISP          = "isp"
	ReportLanguage     = "language"
	ReportResolution   = "resolution"
	ReportIP           = "ip"
	ReportSpider       = "spider"
)

// ParseReportType 校验并规范化报表类型。
func ParseReportType(raw string) (string, error) {
	canonical := strings.ToLower(strings.TrimSpace(raw))
	switch canonical {
	case ReportOverview, ReportRealtime, ReportVisits, ReportTrend, ReportSource, ReportEngine,
		ReportKeyword, ReportExternal, ReportInternal, ReportRecentSearch, ReportSourceRise,
		ReportPage, ReportLanding,
		ReportDomain, ReportJourney, ReportPath, ReportRegion, ReportEnvironment, ReportVisitor, ReportBrowser,
		ReportDevice, ReportOS, ReportISP, ReportLanguage, ReportResolution, ReportLoyalty, ReportActivity,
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
	RootPage    int       `json:"root_page,omitempty"`
	PageSize    int       `json:"page_size,omitempty"`
	Cursor      string    `json:"cursor,omitempty"`
	Now         time.Time `json:"-"`
	Dashboard   bool      `json:"-"`
	TableView   bool      `json:"-"`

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
	RootDomain  string `json:"root_domain,omitempty"`
	Window      int    `json:"window,omitempty"`
}

// Summary 是所有报表共同返回的指标结构。
// AvgDuration 的单位为秒，BounceRate 的取值范围为 [0,1]。
type Summary struct {
	NewVisitors          int64     `json:"new_visitors"`
	OldVisitors          int64     `json:"old_visitors"`
	Coverage             *Coverage `json:"coverage,omitempty"`
	CompareCoverage      *Coverage `json:"compare_coverage,omitempty"`
	BounceRateAvailable  bool      `json:"bounce_rate_available"`
	AvgDurationAvailable bool      `json:"-"`
	PV                   int64     `json:"pv"`
	UV                   int64     `json:"uv"`
	IP                   int64     `json:"ip"`
	Visits               int64     `json:"visits"`
	Sessions             int64     `json:"sessions"`
	BounceRate           float64   `json:"bounce_rate"`
	AvgDuration          float64   `json:"avg_duration"`
	ComparePV            int64     `json:"compare_pv,omitempty"`
	CompareUV            int64     `json:"compare_uv,omitempty"`
	CompareIP            int64     `json:"compare_ip,omitempty"`
	CompareVisits        int64     `json:"compare_visits,omitempty"`
	CompareBounceRate    float64   `json:"compare_bounce_rate,omitempty"`
	CompareAvgDuration   float64   `json:"compare_avg_duration,omitempty"`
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
	ComparePV       int64     `json:"compare_pv,omitempty"`
	CompareUV       int64     `json:"compare_uv,omitempty"`
	CompareIP       int64     `json:"compare_ip,omitempty"`
	CompareVisits   int64     `json:"compare_visits,omitempty"`
}

type ReportRow struct {
	Accuracy          string   `json:"accuracy,omitempty"`
	UVAccuracy        string   `json:"uv_accuracy,omitempty"`
	IPAccuracy        string   `json:"ip_accuracy,omitempty"`
	Rank              int      `json:"rank"`
	Key               string   `json:"key"`
	Label             string   `json:"label"`
	Dimension         string   `json:"dimension,omitempty"`
	PV                int64    `json:"pv"`
	UV                int64    `json:"uv"`
	IP                int64    `json:"ip"`
	Visits            int64    `json:"visits"`
	Share             float64  `json:"share"`
	BounceRate        float64  `json:"bounce_rate"`
	AvgDuration       float64  `json:"avg_duration"`
	ChangePct         float64  `json:"change_pct"`
	CompareVisits     int64    `json:"compare_visits,omitempty"`
	CompareUV         int64    `json:"compare_uv,omitempty"`
	CompareIP         int64    `json:"compare_ip,omitempty"`
	StartedAt         string   `json:"started_at,omitempty"`
	EndedAt           string   `json:"ended_at,omitempty"`
	Host              string   `json:"host,omitempty"`
	Country           string   `json:"country,omitempty"`
	Province          string   `json:"province,omitempty"`
	City              string   `json:"city,omitempty"`
	ISP               string   `json:"isp,omitempty"`
	VisitorType       string   `json:"visitor_type,omitempty"`
	OS                string   `json:"os,omitempty"`
	Browser           string   `json:"browser,omitempty"`
	Device            string   `json:"device,omitempty"`
	UserAgent         string   `json:"user_agent,omitempty"`
	Keyword           string   `json:"keyword,omitempty"`
	SearchEngine      string   `json:"search_engine,omitempty"`
	Referrer          string   `json:"referrer,omitempty"`
	EntryPath         string   `json:"entry_path,omitempty"`
	ExitPath          string   `json:"exit_path,omitempty"`
	PageViews         int64    `json:"page_views,omitempty"`
	Duration          *float64 `json:"duration,omitempty"`
	IPDisplay         string   `json:"ip_display,omitempty"`
	SourceType        string   `json:"source_type,omitempty"`
	SourceDomain      string   `json:"source_domain,omitempty"`
	FirstSeenAt       string   `json:"first_seen_at,omitempty"`
	PreviousSeenAt    string   `json:"previous_seen_at,omitempty"`
	FirstSourceType   string   `json:"first_source_type,omitempty"`
	FirstSourceDomain string   `json:"first_source_domain,omitempty"`
	FirstReferrer     string   `json:"first_referrer,omitempty"`
	TodayVisitNumber  int64    `json:"today_visit_number,omitempty"`
	ActiveDays        int64    `json:"active_days,omitempty"`
	CrawlCount        int64    `json:"crawl_count,omitempty"`
	CrawlPages        int64    `json:"crawl_pages,omitempty"`
	CrawlerIPs        int64    `json:"crawler_ips,omitempty"`
}

type Column struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"`
}

type OverviewBlock struct {
	*OverviewRankings
	Today          Summary                      `json:"today"`
	Yesterday      Summary                      `json:"yesterday"`
	Forecast       Summary                      `json:"forecast"`
	YesterdayAtNow Summary                      `json:"yesterday_at_now"`
	YesterdayEnd   *time.Time                   `json:"yesterday_at_now_end,omitempty"`
	NewVisitors    int64                        `json:"new_visitors"`
	OldVisitors    int64                        `json:"old_visitors"`
	Regions        []ReportRow                  `json:"regions"`
	Rankings       map[string][]OverviewRankRow `json:"rankings,omitempty"`
}

// 概况页的表格只展示 PV 或访问次数及其占比，地区图的提示仍使用完整报表行。
type OverviewRankRow struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	PV     int64   `json:"pv"`
	Visits int64   `json:"visits"`
	Share  float64 `json:"share"`
}

type OverviewRankings struct {
	TopKeywords   []ReportRow `json:"top_keywords"`
	TopSources    []ReportRow `json:"top_sources"`
	TopLanding    []ReportRow `json:"top_landing"`
	TopPages      []ReportRow `json:"top_pages"`
	TopISP        []ReportRow `json:"top_isp"`
	TopLanguage   []ReportRow `json:"top_language"`
	TopResolution []ReportRow `json:"top_resolution"`
}

type Report struct {
	Type                 string            `json:"type"`
	Unavailable          map[string]string `json:"unavailable,omitempty"`
	Granularity          string            `json:"granularity,omitempty"`
	Summary              Summary           `json:"summary"`
	Series               []SeriesPoint     `json:"series"`
	Rows                 []ReportRow       `json:"rows"`
	Columns              []Column          `json:"columns"`
	Overview             *OverviewBlock    `json:"overview,omitempty"`
	Compare              string            `json:"compare,omitempty"`
	UpdatedAt            time.Time         `json:"updated_at"`
	Coverage             Coverage          `json:"coverage"`
	Warnings             []string          `json:"warnings,omitempty"`
	Window               int               `json:"window,omitempty"`
	TotalRows            *int64            `json:"total,omitempty"`
	NextCursor           string            `json:"next_cursor,omitempty"`
	CurrentCursor        string            `json:"current_cursor,omitempty"`
	URLBase              string            `json:"url_base,omitempty"`
	Spider               *SpiderSummary    `json:"spider,omitempty"`
	SpiderRuleVersion    string            `json:"spider_rule_version,omitempty"`
	DomainRoot           string            `json:"domain_root,omitempty"`
	DomainRoots          []DomainRoot      `json:"domain_roots,omitempty"`
	DomainRootsTruncated bool              `json:"domain_roots_truncated,omitempty"`
	DomainRootPage       int               `json:"domain_root_page,omitempty"`
	DomainRootsTotal     int64             `json:"domain_roots_total,omitempty"`
	DomainRootSummary    *ReportRow        `json:"domain_root_summary,omitempty"`
	DomainRootSelf       *ReportRow        `json:"domain_root_self,omitempty"`

	VisitorDays []VisitorDayCounts `json:"visitor_days,omitempty"`
}

type DomainRoot struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Domains    int64   `json:"domains"`
	PV         int64   `json:"pv"`
	UV         int64   `json:"uv"`
	IP         int64   `json:"ip"`
	Visits     int64   `json:"visits"`
	Share      float64 `json:"share"`
	Accuracy   string  `json:"accuracy,omitempty"`
	UVAccuracy string  `json:"uv_accuracy,omitempty"`
	IPAccuracy string  `json:"ip_accuracy,omitempty"`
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
	scheme := "https"
	if parsed, err := url.Parse(value); err == nil && parsed.Scheme != "" {
		scheme = parsed.Scheme
	} else if base, err := url.Parse(s.urlBase); err == nil && base.Scheme != "" {
		scheme = base.Scheme
	}
	host := domain.CanonicalHost(value)
	if host == "" {
		return ""
	}
	return scheme + "://" + host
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
		NewVisitors:          int64(math.Round(float64(value.NewVisitors) * factor)),
		OldVisitors:          int64(math.Round(float64(value.OldVisitors) * factor)),
		PV:                   int64(math.Round(float64(value.PV) * factor)),
		UV:                   int64(math.Round(float64(value.UV) * factor)),
		IP:                   int64(math.Round(float64(value.IP) * factor)),
		Visits:               int64(math.Round(float64(value.Visits) * factor)),
		Sessions:             int64(math.Round(float64(value.Sessions) * factor)),
		BounceRate:           value.BounceRate,
		AvgDuration:          value.AvgDuration,
		BounceRateAvailable:  value.BounceRateAvailable,
		AvgDurationAvailable: value.AvgDurationAvailable,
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
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return Report{}, err
	}

	if err := s.fillSummary(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if err := s.fillSeries(ctx, &report, resolved); err != nil {
		return Report{}, err
	}
	if len(filters) == 0 && (s.hllOnly || s.hot != nil) && report.Coverage.Accuracy != "unavailable" {
		if err := s.recoverSiteTrend(ctx, resolved, &report); err != nil {
			return Report{}, err
		}
	}

	todayStart := dateAt(resolved.Now, resolved.Loc)
	nowEnd := resolved.Now
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	report.Overview = &OverviewBlock{}
	card := func(module string, start, end time.Time) (Summary, error) {
		var value Summary
		var err error
		if len(filters) == 0 && s.hllOnly && start.Equal(todayStart) && end.After(start) {
			value, err = s.currentDayCard(ctx, filter.SiteID, start, end)
		} else if len(filters) == 0 {
			value, err = s.cardSummary(ctx, filter.SiteID, start, end)
		} else {
			value, err = s.scopedSummary(ctx, resolved, start, end, filters, true)
		}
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
			report.Overview.Forecast.Coverage = report.Overview.Today.Coverage
		}
	}

	if err := s.fillOverviewRankings(ctx, &report, resolved, len(filters) > 0); err != nil {
		return Report{}, err
	}
	if reason := report.Unavailable["summary"]; reason != "" {
		report.markUnavailable(reason, "overview.new_visitors", "overview.old_visitors")
	}
	report.Overview.NewVisitors = report.Summary.NewVisitors
	report.Overview.OldVisitors = report.Summary.OldVisitors
	cohortScoped := len(filters) == 0 || len(filters) == 1 && filters[0].Dimension == "visitor_type"
	cohortMissing := report.Summary.UV > 0 && report.Summary.NewVisitors+report.Summary.OldVisitors == 0
	if cohortScoped && (s.hllOnly || cohortMissing || report.Unavailable["overview.new_visitors"] != "") {
		if err := s.applyOverviewCohorts(ctx, &report, resolved, filters); err != nil {
			return Report{}, err
		}
	}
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
	case ReportRecentSearch:
		return s.recentSearchReport(ctx, filterWithReportKind(filter, kind))
	case ReportSourceRise:
		filter = filterWithReportKind(filter, kind)
		if strings.TrimSpace(filter.Compare) == "" {
			filter.Compare = "previous"
		}
		return s.sourceRiseReport(ctx, filter)
	case ReportPage, ReportDomain:
		return s.Pages(ctx, filterWithReportKind(filter, kind))
	case ReportLanding:
		return s.landing(ctx, filter)
	case ReportJourney, ReportPath:
		return s.Journey(ctx, filterWithReportKind(filter, kind))
	case ReportRegion:
		return s.Region(ctx, filterWithReportKind(filter, kind))
	case ReportEnvironment:
		return s.Environment(ctx, filterWithReportKind(filter, kind))
	case ReportVisitor:
		return s.Visitor(ctx, filterWithReportKind(filter, kind))
	case ReportLoyalty:
		return s.loyaltyReport(ctx, filterWithReportKind(filter, kind))
	case ReportActivity:
		return s.activityReport(ctx, filterWithReportKind(filter, kind))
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
	{Key: "crawl_count", Label: "抓取次数", Type: "number"},
	{Key: "share", Label: "抓取占比", Type: "percent"},
	{Key: "crawl_pages", Label: "抓取页面数", Type: "number"},
	{Key: "crawler_ips", Label: "独立爬虫 IP", Type: "number"},
	{Key: "started_at", Label: "首次抓取", Type: "datetime"},
	{Key: "ended_at", Label: "最近抓取", Type: "datetime"},
}
