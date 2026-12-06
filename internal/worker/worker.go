package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

type ingestStore interface {
	ApplyPageView(context.Context, mariadb.IngestEvent) error
	ApplySessionPageLeave(context.Context, int64, string, string, string, int64, int, time.Time) error
	ApplyCustomEvent(context.Context, mariadb.IngestEvent) error
	ApplyClick(context.Context, mariadb.IngestEvent) error
}

type Consumer struct {
	Store ingestStore
}

func (c Consumer) Handle(ctx context.Context, msg redis.XMessage) error {
	siteID, err := int64Field(msg.Values, "site_id")
	if err != nil || siteID <= 0 {
		return errors.New("invalid site_id")
	}
	received, err := time.Parse(time.RFC3339Nano, stringField(msg.Values, "time"))
	if err != nil || received.IsZero() {
		return errors.New("invalid receive time")
	}
	received = received.UTC()
	name := stringField(msg.Values, "event_name")
	if name == "page_leave" {
		sessionKey := stringField(msg.Values, "session_key")
		if sessionKey == "" {
			return errors.New("missing session_key")
		}
		pageID := stringField(msg.Values, "page_view_id")
		err := c.Store.ApplySessionPageLeave(ctx, siteID, sessionKey, pageID, stringField(msg.Values, "event_id"), int64Must(msg.Values, "duration_ms"), intMust(msg.Values, "scroll_depth"), received)
		if pageID != "" && errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %w", domain.ErrPageViewPending, sql.ErrNoRows)
		}
		return err
	}
	ev := mariadb.IngestEvent{
		SiteID:          siteID,
		Timezone:        stringField(msg.Values, "timezone"),
		EventID:         stringField(msg.Values, "event_id"),
		PageViewID:      stringField(msg.Values, "page_view_id"),
		EventName:       name,
		Time:            received,
		URL:             stringField(msg.Values, "url"),
		Path:            stringField(msg.Values, "path"),
		Host:            stringField(msg.Values, "host"),
		Title:           stringField(msg.Values, "title"),
		Referrer:        stringField(msg.Values, "referrer"),
		SourceType:      stringField(msg.Values, "source_type"),
		SourceDomain:    stringField(msg.Values, "source_domain"),
		SourcePath:      stringField(msg.Values, "source_path"),
		SearchEngine:    stringField(msg.Values, "search_engine"),
		SearchKeyword:   stringField(msg.Values, "search_keyword"),
		Device:          stringField(msg.Values, "device"),
		OS:              stringField(msg.Values, "os"),
		Browser:         stringField(msg.Values, "browser"),
		Screen:          stringField(msg.Values, "screen"),
		Language:        stringField(msg.Values, "language"),
		IPHash:          stringField(msg.Values, "ip_hash"),
		IPAddress:       stringField(msg.Values, "ip_address"),
		IPVersion:       intMust(msg.Values, "ip_version"),
		Country:         stringField(msg.Values, "country"),
		Region:          stringField(msg.Values, "region"),
		City:            stringField(msg.Values, "city"),
		District:        stringField(msg.Values, "district"),
		ISP:             stringField(msg.Values, "isp"),
		GeoStatus:       stringField(msg.Values, "geo_status"),
		IsRobot:         boolField(msg.Values, "is_robot"),
		DurationMS:      int64Must(msg.Values, "duration_ms"),
		ScrollDepth:     intMust(msg.Values, "scroll_depth"),
		VisitorKey:      stringField(msg.Values, "visitor_key"),
		SessionKey:      stringField(msg.Values, "session_key"),
		EventKey:        stringField(msg.Values, "event_key"),
		EventProperties: stringField(msg.Values, "properties"),
		ConversionKey:   stringField(msg.Values, "conversion_key"),
		ConversionStep:  intMust(msg.Values, "conversion_step"),
		ClickXPercent:   floatMust(msg.Values, "click_x_percent"),
		ClickYPercent:   floatMust(msg.Values, "click_y_percent"),
		ViewportWidth:   intMust(msg.Values, "viewport_width"),
		ViewportHeight:  intMust(msg.Values, "viewport_height"),
		TargetSelector:  stringField(msg.Values, "target_selector"),
	}
	switch ev.EventName {
	case "page_view":
		return c.Store.ApplyPageView(ctx, ev)
	case "custom_event", "conversion":
		return c.Store.ApplyCustomEvent(ctx, ev)
	case "click":
		return c.Store.ApplyClick(ctx, ev)
	default:
		return errors.New("unsupported event")
	}
}

func stringField(v map[string]any, key string) string {
	if value, ok := v[key]; ok {
		return fmt.Sprint(value)
	}
	return ""
}

func int64Field(v map[string]any, key string) (int64, error) {
	return strconv.ParseInt(stringField(v, key), 10, 64)
}

func boolField(v map[string]any, key string) bool {
	value, ok := v[key]
	if !ok {
		return false
	}
	parsed, _ := strconv.ParseBool(fmt.Sprint(value))
	return parsed
}

func int64Must(v map[string]any, key string) int64 {
	n, _ := strconv.ParseInt(stringField(v, key), 10, 64)
	return n
}

func intMust(v map[string]any, key string) int {
	n, _ := strconv.Atoi(stringField(v, key))
	return n
}

func floatMust(v map[string]any, key string) float64 {
	n, _ := strconv.ParseFloat(stringField(v, key), 64)
	return n
}
