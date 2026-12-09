package hotstats

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type MinutePoint struct {
	Start, End         time.Time
	PV, UV, IP, Visits int64
}

type RealtimeSummary struct {
	PV, UV, IP, Visits int64
	Points             []MinutePoint
}

type SessionRow struct {
	SessionKey       string
	VisitorKey       string
	SiteID           int64
	StartedAt        time.Time
	LastSeenAt       time.Time
	EndedAt          time.Time
	VisitorFirstSeen time.Time
	VisitorType      string
	EntryPath        string
	Host             string
	SourceType       string
	SourceDomain     string
	SearchKeyword    string
	SearchEngine     string
	Device           string
	OS               string
	Browser          string
	IPAddress        string
	UserAgent        string
	Country          string
	Region           string
	City             string
	ISP              string
	PageViews        int64
	DurationMS       int64
	ScrollDepth      int
	Pages            []string
}

type SpiderRow struct {
	Browser string
	Crawls  int64
	Pages   int64
	IPs     int64
	First   time.Time
	Last    time.Time
}

func (s *Store) ReadRealtime(ctx context.Context, siteID int64, start, end time.Time) (RealtimeSummary, error) {
	if s == nil || s.client == nil {
		return RealtimeSummary{}, errors.New("hotstats client is nil")
	}
	if !end.After(start) {
		return RealtimeSummary{}, nil
	}
	var out RealtimeSummary
	cursor := start.UTC().Truncate(time.Minute)
	for cursor.Before(end) {
		next := cursor.Add(time.Minute)
		key := s.key("rt", strconv.FormatInt(siteID, 10), cursor.Format("200601021504"))
		values, err := s.client.HGetAll(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			values = nil
		} else if err != nil {
			return out, err
		}
		uvKey := s.key("rt-hll", strconv.FormatInt(siteID, 10), cursor.Format("200601021504"), "v")
		ipKey := s.key("rt-hll", strconv.FormatInt(siteID, 10), cursor.Format("200601021504"), "i")
		uv, ip, err := s.countHLL(ctx, uvKey, ipKey)
		if err != nil {
			return out, err
		}
		point := MinutePoint{
			Start: cursor, End: next, PV: parseInt(values["pv"]), Visits: parseInt(values["visits"]),
			UV: uv, IP: ip,
		}
		out.PV += point.PV
		out.Visits += point.Visits
		out.UV = max(out.UV, point.UV)
		out.IP = max(out.IP, point.IP)
		out.Points = append(out.Points, point)
		cursor = next
	}
	// 分钟 HLL 不能用于跨分钟唯一数，单独合并整个窗口的草图。
	uvKeys, ipKeys := make([]string, 0, len(out.Points)), make([]string, 0, len(out.Points))
	for _, point := range out.Points {
		uvKeys = append(uvKeys, s.key("rt-hll", strconv.FormatInt(siteID, 10), point.Start.Format("200601021504"), "v"))
		ipKeys = append(ipKeys, s.key("rt-hll", strconv.FormatInt(siteID, 10), point.Start.Format("200601021504"), "i"))
	}
	out.UV, _ = s.pfCount(ctx, uvKeys)
	out.IP, _ = s.pfCount(ctx, ipKeys)
	return out, nil
}

func (s *Store) ReadSessions(ctx context.Context, siteID int64, start, end time.Time, limit int) ([]SessionRow, error) {
	return s.ReadSessionsPage(ctx, siteID, start, end, limit, time.Time{})
}

func (s *Store) ReadSessionsPage(ctx context.Context, siteID int64, start, end time.Time, limit int, before time.Time) ([]SessionRow, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("hotstats client is nil")
	}
	if limit <= 0 {
		limit = 20
	}
	activeKey := s.key("sessions", strconv.FormatInt(siteID, 10), "active")
	max := end.UTC()
	if !before.IsZero() && before.Before(max) {
		max = before.Add(-time.Nanosecond)
	}
	keys, err := s.client.ZRevRangeByScore(ctx, activeKey, &redis.ZRangeBy{
		Min:    strconv.FormatInt(start.UTC().UnixMilli(), 10),
		Max:    strconv.FormatInt(max.UnixMilli(), 10),
		Offset: 0, Count: int64(limit),
	}).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	rows := make([]SessionRow, 0, len(keys))
	for _, key := range keys {
		values, err := s.client.HGetAll(ctx, s.key("session", strconv.FormatInt(siteID, 10), key)).Result()
		if errors.Is(err, redis.Nil) || len(values) == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		row, err := parseSession(key, values)
		if err != nil {
			return nil, err
		}
		if row.VisitorFirstSeen.IsZero() && row.VisitorKey != "" {
			visitorValues, visitorErr := s.client.HGetAll(ctx, s.key("visitor", strconv.FormatInt(siteID, 10), row.VisitorKey)).Result()
			if visitorErr != nil && !errors.Is(visitorErr, redis.Nil) {
				return nil, visitorErr
			}
			if first, parseErr := parseTime(visitorValues["first_seen"]); parseErr == nil {
				row.VisitorFirstSeen = first
			}
		}
		row.VisitorType = sessionVisitorType(row.VisitorFirstSeen, row.StartedAt)
		pages, err := s.client.LRange(ctx, s.key("session-pages", strconv.FormatInt(siteID, 10), key), 0, -1).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, err
		}
		row.Pages = pages
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].LastSeenAt.Equal(rows[j].LastSeenAt) {
			return rows[i].SessionKey > rows[j].SessionKey
		}
		return rows[i].LastSeenAt.After(rows[j].LastSeenAt)
	})
	return rows, nil
}

func (s *Store) CountSessions(ctx context.Context, siteID int64, start, end time.Time) (int64, error) {
	if s == nil || s.client == nil {
		return 0, errors.New("hotstats client is nil")
	}
	return s.client.ZCount(ctx, s.key("sessions", strconv.FormatInt(siteID, 10), "active"),
		strconv.FormatInt(start.UTC().UnixMilli(), 10), strconv.FormatInt(end.UTC().UnixMilli(), 10)).Result()
}

func (s *Store) ReadHLLRange(ctx context.Context, siteID int64, start, end time.Time, scope string) (int64, int64, error) {
	if s == nil || s.client == nil {
		return 0, 0, errors.New("hotstats client is nil")
	}
	if !end.After(start) {
		return 0, 0, nil
	}
	site := strconv.FormatInt(siteID, 10)
	scopeParts := strings.Split(scope, ":")
	uvKeys, ipKeys := []string{}, []string{}
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		if scope == "site" {
			uvKeys = append(uvKeys, s.key("hll", site, date, "v", "site"))
			ipKeys = append(ipKeys, s.key("hll", site, date, "i", "site"))
			continue
		}
		if len(scopeParts) == 3 && scopeParts[0] == "dim" {
			uvKeys = append(uvKeys, s.key("hll", site, date, "v", "dim", scopeParts[1], scopeParts[2]))
			ipKeys = append(ipKeys, s.key("hll", site, date, "i", "dim", scopeParts[1], scopeParts[2]))
		}
	}
	uv, err := s.pfCount(ctx, uvKeys)
	if err != nil {
		return 0, 0, err
	}
	ip, err := s.pfCount(ctx, ipKeys)
	if err != nil {
		return 0, 0, err
	}
	return uv, ip, nil
}

func (s *Store) ReadSpider(ctx context.Context, siteID int64, start, end time.Time) ([]SpiderRow, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("hotstats client is nil")
	}
	keys, err := s.client.SMembers(ctx, s.key("spider-index", strconv.FormatInt(siteID, 10))).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	rows := make([]SpiderRow, 0)
	startDay := start.Format(time.DateOnly)
	endDay := end.Add(-time.Nanosecond).Format(time.DateOnly)
	for _, key := range keys {
		parts := strings.Split(key, ":")
		if len(parts) < 5 {
			continue
		}
		day := parts[len(parts)-2]
		if day < startDay || day > endDay {
			continue
		}
		values, err := s.client.HGetAll(ctx, key).Result()
		if errors.Is(err, redis.Nil) || len(values) == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		browserHash := values["browser_hash"]
		pages, _ := s.client.PFCount(ctx, s.key("spider-hll", strconv.FormatInt(siteID, 10), day, browserHash, "page")).Result()
		ips, _ := s.client.PFCount(ctx, s.key("spider-hll", strconv.FormatInt(siteID, 10), day, browserHash, "ip")).Result()
		first, _ := parseTime(values["first_at"])
		last, _ := parseTime(values["last_at"])
		rows = append(rows, SpiderRow{Browser: values["browser"], Crawls: parseInt(values["crawls"]), Pages: pages, IPs: ips, First: first, Last: last})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Browser < rows[j].Browser })
	return rows, nil
}

func (s *Store) countHLL(ctx context.Context, keys ...string) (int64, int64, error) {
	if len(keys) < 2 {
		return 0, 0, errors.New("invalid HLL key count")
	}
	uv, err := s.pfCount(ctx, []string{keys[0]})
	if err != nil {
		return 0, 0, err
	}
	ip, err := s.pfCount(ctx, []string{keys[1]})
	if err != nil {
		return 0, 0, err
	}
	return uv, ip, nil
}

func (s *Store) pfCount(ctx context.Context, keys []string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	count, err := s.client.PFCount(ctx, keys...).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return count, err
}

func parseSession(key string, values map[string]string) (SessionRow, error) {
	row := SessionRow{
		SessionKey: key, VisitorKey: values["visitor_key"], Host: values["host"],
		SourceType: values["source_type"], SourceDomain: values["source_domain"],
		SearchKeyword: values["search_keyword"], Device: values["device"], OS: values["os"],
		SearchEngine: values["search_engine"],
		Browser:      values["browser"], IPAddress: values["ip_address"], UserAgent: values["user_agent"],
		Country: values["country"], Region: values["region"], City: values["city"], ISP: values["isp"],
		PageViews: parseInt(values["page_views"]), DurationMS: parseInt(values["duration_ms"]),
		ScrollDepth: int(parseInt(values["scroll_depth"])),
	}
	row.SiteID = parseInt(values["site_id"])
	var err error
	if row.StartedAt, err = parseTime(values["started_at"]); err != nil {
		return SessionRow{}, err
	}
	if row.VisitorFirstSeen, err = parseTime(values["visitor_first_seen_at"]); err != nil {
		return SessionRow{}, err
	}
	if row.LastSeenAt, err = parseTime(values["last_seen_at"]); err != nil {
		return SessionRow{}, err
	}
	if values["ended_at"] != "" {
		if row.EndedAt, err = parseTime(values["ended_at"]); err != nil {
			return SessionRow{}, err
		}
	}
	row.EntryPath = strings.TrimSpace(values["entry_path"])
	return row, nil
}

func sessionVisitorType(firstSeen, startedAt time.Time) string {
	if firstSeen.IsZero() || startedAt.IsZero() {
		return "unknown"
	}
	if !firstSeen.Before(startedAt) {
		return "new"
	}
	return "old"
}

func parseTime(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, value)
}

func parseInt(value string) int64 {
	n, _ := strconv.ParseInt(value, 10, 64)
	return n
}
