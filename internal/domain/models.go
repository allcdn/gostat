package domain

import (
	"encoding/json"
	"strconv"
	"time"
)

// IPArchiveAlgorithm 标识仅包含真实访客流量的站点本地日期。
const IPArchiveAlgorithm = "hll-site-day-v2"

type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Site struct {
	ID                     int64     `json:"id"`
	Name                   string    `json:"name"`
	Domain                 string    `json:"domain"`
	Timezone               string    `json:"timezone"`
	PublicKey              string    `json:"public_key"`
	RawEventRetentionDays  int       `json:"raw_event_retention_days"`
	DetailRetentionDays    int       `json:"detail_retention_days"`
	AggregateRetentionDays int       `json:"aggregate_retention_days"`
	IPFactRetentionDays    int       `json:"ip_fact_retention_days"`
	VisitorRetentionDays   int       `json:"visitor_retention_days"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type GlobalSettings struct {
	RawEventRetentionDays  int       `json:"raw_event_retention_days"`
	DetailRetentionDays    int       `json:"detail_retention_days"`
	AggregateRetentionDays int       `json:"aggregate_retention_days"`
	IPFactRetentionDays    int       `json:"ip_fact_retention_days"`
	VisitorRetentionDays   int       `json:"visitor_retention_days"`
	UpdatedAt              time.Time `json:"updated_at"`
}

func DefaultGlobalSettings() GlobalSettings {
	return GlobalSettings{
		RawEventRetentionDays:  90,
		DetailRetentionDays:    180,
		AggregateRetentionDays: 0,
		IPFactRetentionDays:    30,
		VisitorRetentionDays:   0,
	}
}

type Event struct {
	SiteTimezone    string          `json:"-"`
	SiteKey         string          `json:"site_id"`
	SiteID          int64           `json:"-"`
	EventID         string          `json:"event_id"`
	PageViewID      string          `json:"page_view_id"`
	EventName       string          `json:"event_name"`
	URL             string          `json:"url"`
	Path            string          `json:"path"`
	Host            string          `json:"host"`
	Referrer        string          `json:"referrer"`
	Title           string          `json:"title"`
	ClientTime      time.Time       `json:"client_time"`
	VisitorID       string          `json:"visitor_id"`
	SessionID       string          `json:"session_id"`
	Screen          string          `json:"screen"`
	Language        string          `json:"language"`
	EventType       string          `json:"event_type"`
	DurationMS      int64           `json:"duration_ms"`
	ScrollDepth     int             `json:"scroll_depth"`
	ReceivedAt      time.Time       `json:"-"`
	UserAgent       string          `json:"-"`
	IP              string          `json:"-"`
	IPVersion       int             `json:"-"`
	IPSource        string          `json:"-"`
	IPHash          string          `json:"-"`
	GeoCountry      string          `json:"-"`
	GeoRegion       string          `json:"-"`
	GeoCity         string          `json:"-"`
	GeoDistrict     string          `json:"-"`
	GeoISP          string          `json:"-"`
	GeoStatus       string          `json:"-"`
	Device          string          `json:"-"`
	OS              string          `json:"-"`
	Browser         string          `json:"-"`
	SourceType      string          `json:"-"`
	SourceDomain    string          `json:"-"`
	SourcePath      string          `json:"-"`
	SearchEngine    string          `json:"-"`
	SearchKeyword   string          `json:"-"`
	IsRobot         bool            `json:"-"`
	Payload         json.RawMessage `json:"-"`
	EventKey        string          `json:"event_key,omitempty"`
	EventProperties json.RawMessage `json:"properties,omitempty"`
	ConversionKey   string          `json:"conversion_key,omitempty"`
	ConversionStep  int             `json:"conversion_step,omitempty"`
	ClickXPercent   float64         `json:"click_x_percent,omitempty"`
	ClickYPercent   float64         `json:"click_y_percent,omitempty"`
	ViewportWidth   int             `json:"viewport_width,omitempty"`
	ViewportHeight  int             `json:"viewport_height,omitempty"`
	TargetSelector  string          `json:"target_selector,omitempty"`
}

func (e Event) IngestMessage() map[string]any {
	return map[string]any{
		"site_id":         strconv.FormatInt(e.SiteID, 10),
		"timezone":        e.SiteTimezone,
		"event_id":        e.EventID,
		"page_view_id":    e.PageViewID,
		"event_name":      e.EventName,
		"time":            e.ReceivedAt.UTC().Format(time.RFC3339Nano),
		"url":             e.URL,
		"path":            e.Path,
		"host":            e.Host,
		"title":           e.Title,
		"referrer":        e.Referrer,
		"source_type":     e.SourceType,
		"source_domain":   e.SourceDomain,
		"source_path":     e.SourcePath,
		"search_engine":   e.SearchEngine,
		"search_keyword":  e.SearchKeyword,
		"device":          e.Device,
		"os":              e.OS,
		"browser":         e.Browser,
		"screen":          e.Screen,
		"language":        e.Language,
		"ip_hash":         e.IPHash,
		"ip_address":      e.IP,
		"ip_version":      strconv.Itoa(e.IPVersion),
		"country":         e.GeoCountry,
		"region":          e.GeoRegion,
		"city":            e.GeoCity,
		"district":        e.GeoDistrict,
		"isp":             e.GeoISP,
		"geo_status":      e.GeoStatus,
		"is_robot":        strconv.FormatBool(e.IsRobot),
		"duration_ms":     strconv.FormatInt(e.DurationMS, 10),
		"scroll_depth":    strconv.Itoa(e.ScrollDepth),
		"visitor_key":     e.VisitorID,
		"session_key":     e.SessionID,
		"event_key":       e.EventKey,
		"properties":      string(e.EventProperties),
		"conversion_key":  e.ConversionKey,
		"conversion_step": strconv.Itoa(e.ConversionStep),
		"click_x_percent": strconv.FormatFloat(e.ClickXPercent, 'f', 3, 64),
		"click_y_percent": strconv.FormatFloat(e.ClickYPercent, 'f', 3, 64),
		"viewport_width":  strconv.Itoa(e.ViewportWidth),
		"viewport_height": strconv.Itoa(e.ViewportHeight),
		"target_selector": e.TargetSelector,
	}
}

type MetricSet struct {
	PV     int64 `json:"pv"`
	UV     int64 `json:"uv"`
	IP     int64 `json:"ip"`
	Visits int64 `json:"visits"`
}

type DimensionRow struct {
	Key       string  `json:"key"`
	Label     string  `json:"label"`
	PV        int64   `json:"pv,omitempty"`
	UV        int64   `json:"uv"`
	IP        int64   `json:"ip"`
	Visits    int64   `json:"visits"`
	Share     float64 `json:"share"`
	Prev      int64   `json:"prev,omitempty"`
	Delta     int64   `json:"delta,omitempty"`
	ChangePct float64 `json:"change_pct,omitempty"`
}

type TrendPoint struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	MetricSet
}

type OverviewRow struct {
	Label string `json:"label"`
	MetricSet
	NewVisitors int64 `json:"new_visitors"`
	OldVisitors int64 `json:"old_visitors"`
}

type OverviewSummary struct {
	ReturningRate   float64 `json:"returning_rate"`
	VisitFrequency  float64 `json:"visit_frequency"`
	AverageDuration float64 `json:"average_duration"`
	AverageDepth    float64 `json:"average_depth"`
	ViewsPerVisitor float64 `json:"views_per_visitor"`
}

type Overview struct {
	Rows         []OverviewRow   `json:"rows"`
	Summary      OverviewSummary `json:"summary"`
	Trend        []TrendPoint    `json:"trend"`
	NewVisitors  int64           `json:"new_visitors"`
	OldVisitors  int64           `json:"old_visitors"`
	TopReferrers []DimensionRow  `json:"top_referrers"`
	TopKeywords  []DimensionRow  `json:"top_keywords"`
	Coverage     Coverage        `json:"coverage"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type Coverage struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	State    string    `json:"state"`
	Accuracy string    `json:"accuracy"`
}

type DashboardPayload struct {
	Site      Site           `json:"site"`
	Sites     []Site         `json:"sites,omitempty"`
	Metrics   MetricSet      `json:"metrics"`
	Overview  Overview       `json:"overview"`
	Series    []TrendPoint   `json:"series"`
	Rows      []DimensionRow `json:"rows"`
	TotalIP   int64          `json:"total_ip"`
	Title     string         `json:"title"`
	UpdatedAt time.Time      `json:"updated_at"`
	Coverage  Coverage       `json:"coverage"`
}
