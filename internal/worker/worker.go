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
	"gostat/internal/hotstats"
	"gostat/internal/repository/mariadb"
)

type ingestStore interface {
	ApplyPageView(context.Context, mariadb.IngestEvent) error
	ApplySessionPageLeave(context.Context, int64, uint64, string, string, string, int64, int, time.Time) error
}

type Consumer struct {
	Store ingestStore
	Hot   *hotstats.Store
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
	epoch := uint64Must(msg.Values, "analytics_epoch")
	name := stringField(msg.Values, "event_name")
	if name == "page_leave" {
		// 已入队的机器人离开事件同样无需处理，直接确认可清空升级前的 pending。
		if boolField(msg.Values, "is_robot") {
			return nil
		}
		sessionKey := stringField(msg.Values, "session_key")
		if sessionKey == "" {
			return errors.New("missing session_key")
		}
		pageID := stringField(msg.Values, "page_view_id")
		if c.Hot != nil {
			return c.Hot.ApplyPageLeave(ctx, hotstats.Event{
				SiteID: siteID, SiteTimezone: stringField(msg.Values, "timezone"), AnalyticsEpoch: &epoch,
				EventID: stringField(msg.Values, "event_id"), SessionKey: sessionKey, PageViewID: pageID,
				Time: received, DurationMS: int64Must(msg.Values, "duration_ms"), ScrollDepth: intMust(msg.Values, "scroll_depth"),
			})
		}
		err := c.Store.ApplySessionPageLeave(ctx, siteID, epoch, sessionKey, pageID, stringField(msg.Values, "event_id"), int64Must(msg.Values, "duration_ms"), intMust(msg.Values, "scroll_depth"), received)
		if errors.Is(err, mariadb.ErrStaleSiteEpoch) {
			return nil
		}
		if pageID != "" && errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %w", domain.ErrPageViewPending, sql.ErrNoRows)
		}
		return err
	}
	ev := mariadb.IngestEvent{
		SiteID:         siteID,
		AnalyticsEpoch: epoch,
		Timezone:       stringField(msg.Values, "timezone"),
		EventID:        stringField(msg.Values, "event_id"),
		PageViewID:     stringField(msg.Values, "page_view_id"),
		EventName:      name,
		Time:           received,
		URL:            stringField(msg.Values, "url"),
		Path:           stringField(msg.Values, "path"),
		Host:           stringField(msg.Values, "host"),
		Title:          stringField(msg.Values, "title"),
		Referrer:       stringField(msg.Values, "referrer"),
		SourceType:     stringField(msg.Values, "source_type"),
		SourceDomain:   stringField(msg.Values, "source_domain"),
		SourcePath:     stringField(msg.Values, "source_path"),
		SearchEngine:   stringField(msg.Values, "search_engine"),
		SearchKeyword:  stringField(msg.Values, "search_keyword"),
		Device:         stringField(msg.Values, "device"),
		OS:             stringField(msg.Values, "os"),
		Browser:        stringField(msg.Values, "browser"),
		UserAgent:      stringField(msg.Values, "user_agent"),
		Screen:         stringField(msg.Values, "screen"),
		Language:       stringField(msg.Values, "language"),
		IPHash:         stringField(msg.Values, "ip_hash"),
		IPAddress:      stringField(msg.Values, "ip_address"),
		IPVersion:      intMust(msg.Values, "ip_version"),
		Country:        stringField(msg.Values, "country"),
		Region:         stringField(msg.Values, "region"),
		City:           stringField(msg.Values, "city"),
		District:       stringField(msg.Values, "district"),
		ISP:            stringField(msg.Values, "isp"),
		GeoStatus:      stringField(msg.Values, "geo_status"),
		IsRobot:        boolField(msg.Values, "is_robot"),
		DurationMS:     int64Must(msg.Values, "duration_ms"),
		ScrollDepth:    intMust(msg.Values, "scroll_depth"),
		VisitorKey:     stringField(msg.Values, "visitor_key"),
		SessionKey:     stringField(msg.Values, "session_key"),
	}
	visitorCreated, _ := time.Parse(time.RFC3339Nano, stringField(msg.Values, "visitor_created_at"))
	switch ev.EventName {
	case "page_view":
		if c.Hot != nil {
			if ev.IsRobot {
				return c.Hot.ApplySpiderEvent(ctx, hotstats.Event{
					SiteID: siteID, SiteTimezone: ev.Timezone, AnalyticsEpoch: &epoch, EventID: ev.EventID, Time: ev.Time,
					Path: ev.Path, Browser: ev.Browser, IPHash: ev.IPHash,
				})
			}
			return c.Hot.ApplyPageView(ctx, hotstats.Event{
				SiteID: siteID, SiteTimezone: ev.Timezone, AnalyticsEpoch: &epoch, EventID: ev.EventID, PageViewID: ev.PageViewID,
				VisitorKey: ev.VisitorKey, VisitorCreated: visitorCreated, SessionKey: ev.SessionKey,
				Time: ev.Time, URL: ev.URL, Path: ev.Path,
				Host: ev.Host, Title: ev.Title, SourceType: ev.SourceType, SourcePath: ev.SourcePath,
				SourceDomain: ev.SourceDomain, SearchEngine: ev.SearchEngine, SearchKeyword: ev.SearchKeyword,
				Device: ev.Device, OS: ev.OS, Browser: ev.Browser, Screen: ev.Screen, Language: ev.Language,
				IPHash: ev.IPHash, IPAddress: ev.IPAddress, UserAgent: ev.UserAgent,
				Country: ev.Country, Region: ev.Region, City: ev.City, ISP: ev.ISP,
			})
		}
		err := c.Store.ApplyPageView(ctx, ev)
		if errors.Is(err, mariadb.ErrStaleSiteEpoch) {
			return nil
		}
		return err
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

func uint64Must(v map[string]any, key string) uint64 {
	n, _ := strconv.ParseUint(stringField(v, key), 10, 64)
	return n
}

func intMust(v map[string]any, key string) int {
	n, _ := strconv.Atoi(stringField(v, key))
	return n
}
