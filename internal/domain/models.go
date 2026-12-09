package domain

import (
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

type SiteDataClearJob struct {
	ID          int64      `json:"id"`
	SiteID      int64      `json:"site_id"`
	Status      string     `json:"status"`
	DeletedRows int64      `json:"deleted_rows"`
	Attempts    int        `json:"attempts"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	RequestedBy int64      `json:"-"`
	ErrorText   string     `json:"-"`
}

type Site struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Domain         string     `json:"domain"`
	Timezone       string     `json:"timezone"`
	PublicKey      string     `json:"public_key"`
	AnalyticsEpoch uint64     `json:"-"`
	ClearingAt     *time.Time `json:"clearing_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type GlobalSettings struct {
	RawEventRetentionDays  int       `json:"raw_event_retention_days"`
	DetailRetentionDays    int       `json:"detail_retention_days"`
	AggregateRetentionDays int       `json:"aggregate_retention_days"`
	IPFactRetentionDays    int       `json:"ip_fact_retention_days"`
	VisitorRetentionDays   int       `json:"visitor_retention_days"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type RuntimeLimits struct {
	CollectRatePerMinute     int `json:"collect_rate_per_minute"`
	CollectPeerRatePerMinute int `json:"collect_peer_rate_per_minute"`
	LoginRatePerMinute       int `json:"login_rate_per_minute"`
	QueryRatePerMinute       int `json:"query_rate_per_minute"`
	ExportRatePerMinute      int `json:"export_rate_per_minute"`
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
	SiteTimezone   string    `json:"-"`
	SiteKey        string    `json:"site_id"`
	SiteID         int64     `json:"-"`
	AnalyticsEpoch uint64    `json:"-"`
	EventID        string    `json:"event_id"`
	PageViewID     string    `json:"page_view_id"`
	EventName      string    `json:"event_name"`
	URL            string    `json:"url"`
	Path           string    `json:"path"`
	Host           string    `json:"host"`
	Referrer       string    `json:"referrer"`
	Title          string    `json:"title"`
	ClientTime     time.Time `json:"client_time"`
	VisitorID      string    `json:"visitor_id"`
	VisitorCreated time.Time `json:"visitor_created_at"`
	SessionID      string    `json:"session_id"`
	Screen         string    `json:"screen"`
	Language       string    `json:"language"`
	EventType      string    `json:"event_type"`
	DurationMS     int64     `json:"duration_ms"`
	ScrollDepth    int       `json:"scroll_depth"`
	ReceivedAt     time.Time `json:"-"`
	UserAgent      string    `json:"-"`
	IP             string    `json:"-"`
	IPVersion      int       `json:"-"`
	IPSource       string    `json:"-"`
	IPHash         string    `json:"-"`
	GeoCountry     string    `json:"-"`
	GeoRegion      string    `json:"-"`
	GeoCity        string    `json:"-"`
	GeoDistrict    string    `json:"-"`
	GeoISP         string    `json:"-"`
	GeoStatus      string    `json:"-"`
	Device         string    `json:"-"`
	OS             string    `json:"-"`
	Browser        string    `json:"-"`
	SourceType     string    `json:"-"`
	SourceDomain   string    `json:"-"`
	SourcePath     string    `json:"-"`
	SearchEngine   string    `json:"-"`
	SearchKeyword  string    `json:"-"`
	IsRobot        bool      `json:"-"`
}

func (e Event) IngestMessage() map[string]any {
	visitorCreated := ""
	if !e.VisitorCreated.IsZero() {
		visitorCreated = e.VisitorCreated.UTC().Format(time.RFC3339Nano)
	}
	return map[string]any{
		"site_id":            strconv.FormatInt(e.SiteID, 10),
		"analytics_epoch":    strconv.FormatUint(e.AnalyticsEpoch, 10),
		"timezone":           e.SiteTimezone,
		"event_id":           e.EventID,
		"page_view_id":       e.PageViewID,
		"event_name":         e.EventName,
		"time":               e.ReceivedAt.UTC().Format(time.RFC3339Nano),
		"url":                e.URL,
		"path":               e.Path,
		"host":               e.Host,
		"title":              e.Title,
		"referrer":           e.Referrer,
		"source_type":        e.SourceType,
		"source_domain":      e.SourceDomain,
		"source_path":        e.SourcePath,
		"search_engine":      e.SearchEngine,
		"search_keyword":     e.SearchKeyword,
		"device":             e.Device,
		"os":                 e.OS,
		"browser":            e.Browser,
		"user_agent":         e.UserAgent,
		"screen":             e.Screen,
		"language":           e.Language,
		"ip_hash":            e.IPHash,
		"ip_address":         e.IP,
		"ip_version":         strconv.Itoa(e.IPVersion),
		"country":            e.GeoCountry,
		"region":             e.GeoRegion,
		"city":               e.GeoCity,
		"district":           e.GeoDistrict,
		"isp":                e.GeoISP,
		"geo_status":         e.GeoStatus,
		"is_robot":           strconv.FormatBool(e.IsRobot),
		"duration_ms":        strconv.FormatInt(e.DurationMS, 10),
		"scroll_depth":       strconv.Itoa(e.ScrollDepth),
		"visitor_key":        e.VisitorID,
		"visitor_created_at": visitorCreated,
		"session_key":        e.SessionID,
	}
}
