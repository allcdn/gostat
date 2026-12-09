// Package hotstats 把采集热数据写入 Redis，避免请求和消费者同步访问 MariaDB。
package hotstats

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/dimensionfacts"
	"gostat/internal/domain"
)

const hllPrecision = 14

type Event struct {
	SiteID         int64
	SiteTimezone   string
	AnalyticsEpoch *uint64
	EventID        string
	PageViewID     string
	VisitorKey     string
	VisitorCreated time.Time
	SessionKey     string
	Time           time.Time
	URL            string
	Path           string
	Host           string
	Title          string
	SourceType     string
	SourcePath     string
	SourceDomain   string
	SearchEngine   string
	SearchKeyword  string
	Device         string
	OS             string
	Browser        string
	Screen         string
	Language       string
	IPHash         string
	IPAddress      string
	UserAgent      string
	Country        string
	Region         string
	City           string
	ISP            string
	DurationMS     int64
	ScrollDepth    int
}

type Store struct {
	client       redis.UniversalClient
	detailTTL    time.Duration
	aggregateTTL time.Duration
	sessionTTL   time.Duration
	dedupeTTL    time.Duration
	prefix       string
	now          func() time.Time
}

type Options struct {
	DetailTTL    time.Duration
	AggregateTTL time.Duration
	SessionTTL   time.Duration
	DedupeTTL    time.Duration
	Prefix       string
}

func New(client redis.UniversalClient, options Options) *Store {
	if options.DetailTTL <= 0 {
		options.DetailTTL = 24 * time.Hour
	}
	if options.AggregateTTL <= 0 {
		options.AggregateTTL = 6 * time.Hour
	}
	if options.SessionTTL <= 0 {
		options.SessionTTL = 30 * time.Minute
	}
	if options.DedupeTTL <= 0 {
		options.DedupeTTL = time.Hour
	}
	if strings.TrimSpace(options.Prefix) == "" {
		options.Prefix = "gostat"
	}
	return &Store{
		client: client, detailTTL: options.DetailTTL, aggregateTTL: options.AggregateTTL, sessionTTL: options.SessionTTL,
		dedupeTTL: options.DedupeTTL, prefix: strings.TrimSuffix(options.Prefix, ":"), now: time.Now,
	}
}

var locationCache sync.Map

func ttlSeconds(ttl time.Duration) int64 {
	return max(1, int64(ttl/time.Second))
}

func epochArgument(e Event) string {
	if e.AnalyticsEpoch == nil {
		return ""
	}
	return strconv.FormatUint(*e.AnalyticsEpoch, 10)
}

// 桶内即使长期没有事件，累计快照也要保留到桶结束后的落库宽限期。
func (s *Store) bucketTTLs(at, now time.Time) (int64, int64) {
	endDay := time.Date(at.Year(), at.Month(), at.Day()+1, 0, 0, 0, 0, at.Location())
	endHour := at.UTC().Truncate(time.Hour).Add(time.Hour)
	ttl := func(end time.Time) int64 { return ttlSeconds(s.aggregateTTL + max(0, end.Sub(now).Round(time.Second))) }
	return ttl(endDay), ttl(endHour)
}

func (s *Store) ApplyPageView(ctx context.Context, e Event) error {
	if s == nil || s.client == nil {
		return errorsNew("hotstats client is nil")
	}
	if e.SiteID <= 0 || e.EventID == "" || e.PageViewID == "" || e.VisitorKey == "" || e.SessionKey == "" {
		return errorsNew("hotstats event is incomplete")
	}
	e.Host = domain.CanonicalHost(e.Host)
	if e.Host == "" {
		e.Host = domain.CanonicalHost(e.URL)
	}
	loc, err := loadLocation(e.SiteTimezone)
	if err != nil {
		return err
	}
	at := e.Time.In(loc)
	day := at.Format(time.DateOnly)
	hour := at.UTC().Truncate(time.Hour).Format("2006010215")
	minute := at.UTC().Truncate(time.Minute).Format("200601021504")
	now := s.now().UTC()
	dirtyMinute := now.Format("200601021504")
	dayTTL, hourTTL := s.bucketTTLs(at, now)
	site := strconv.FormatInt(e.SiteID, 10)
	dayStart := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, loc)
	visitorCreatedFallback := ""
	if !e.VisitorCreated.IsZero() && !e.VisitorCreated.Before(e.Time.AddDate(-2, 0, 0)) && !e.VisitorCreated.After(e.Time.Add(5*time.Minute)) {
		first := e.VisitorCreated
		if !first.Before(e.Time.Add(-5*time.Minute)) && !first.Before(dayStart) {
			first = e.Time
		}
		visitorCreatedFallback = first.UTC().Format(time.RFC3339Nano)
	}
	facts := dimensionfacts.Build(dimensionfacts.Event{
		URL: e.URL, Path: e.Path, Host: e.Host, Title: e.Title, SourceType: e.SourceType,
		SourcePath: e.SourcePath, SourceDomain: e.SourceDomain, SearchEngine: e.SearchEngine,
		SearchKeyword: e.SearchKeyword, Device: e.Device, OS: e.OS, Browser: e.Browser,
		Screen: e.Screen, Language: e.Language, Country: e.Country, Region: e.Region,
		City: e.City, ISP: e.ISP,
	})
	// 首次时间在 Lua 中原子读取；旧 visitor_type 日行可能全部是 old，不能与新版混用。
	for i := range facts {
		if facts[i].Name == "visitor_type" {
			facts[i] = dimensionfacts.Fact{Name: VisitorCohortDimension, Key: "old", Label: "old"}
			break
		}
	}
	facts = append(facts, dimensionfacts.Fact{Name: VisitorCohortDimension, Key: "new", Label: "new"})
	if strings.TrimSpace(e.Path) != "" {
		facts = append(facts, dimensionfacts.Fact{
			Name: "entry_path", Key: e.Path, Label: e.Path, OnlyNewVisit: true,
		})
	}
	dimensionKeys := make([]string, 0, len(facts)*3)
	dimensionArgs := make([]any, 0, len(facts)*5)
	for _, fact := range facts {
		digest := sha256.Sum256([]byte(fact.Key))
		hash := hex.EncodeToString(digest[:])
		dimensionKeys = append(dimensionKeys,
			s.key("agg", "dim", site, day, fact.Name, hash),
			s.key("hll", site, day, "v", "dim", fact.Name, hash),
			s.key("hll", site, day, "i", "dim", fact.Name, hash),
		)
		dimensionArgs = append(dimensionArgs, fact.Name, hash, fact.Key, fact.Label, boolInt(fact.OnlyNewVisit))
	}
	keys := []string{
		s.key("event", site, e.EventID),
		s.key("agg", "day", site, day),
		s.key("agg", "hour", site, hour),
		s.key("hll", site, day, "v", "site"),
		s.key("hll", site, day, "i", "site"),
		s.key("hll", site, hour, "v", "site"),
		s.key("hll", site, hour, "i", "site"),
		s.key("hll", site, "all", "v", "site"),
		s.key("visitor-first", site, e.VisitorKey),
		s.key("session", site, e.SessionKey),
		s.key("dirty", dirtyMinute),
		s.key("dirty", "index"),
		s.key("visitor-confirmed", site, e.VisitorKey),
		s.key("session-active", site, e.SessionKey),
		s.key("sessions", site, "active"),
		s.key("rt", site, minute),
		s.key("rt-hll", site, minute, "v"),
		s.key("rt-hll", site, minute, "i"),
	}
	ipDigest := sha256.Sum256([]byte(e.IPAddress))
	ipHash := hex.EncodeToString(ipDigest[:])
	keys = append(keys,
		s.key("agg", "ip", site, day, ipHash),
		s.key("hll", site, day, "v", "ip", ipHash),
		s.key("session-pages", site, e.SessionKey),
	)
	keys = append(keys, dimensionKeys...)
	keys = append(keys, s.key("recent-search", site))
	keys = append(keys, s.key("site-epoch", site))
	keys = append(keys, s.key("page-owner", site, e.PageViewID))
	keys = append(keys, s.key("site-block", site))
	args := []any{
		ttlSeconds(s.dedupeTTL), dayTTL, ttlSeconds(s.sessionTTL),
		e.VisitorKey, e.IPHash, e.PageViewID, e.SessionKey, at.UTC().Format(time.RFC3339Nano), day, hour,
		int64(e.SiteID), e.Path, e.Host, e.SourceType, e.SourceDomain, e.Device, e.OS, e.Browser, e.Title,
		len(facts), now.UnixMilli(), e.IPAddress, e.UserAgent, e.Country, e.Region, e.City, e.ISP,
		e.SearchKeyword, e.SearchEngine,
	}
	args = append(args, dimensionArgs...)
	args = append(args,
		e.SourcePath,
		at.UTC().UnixMilli(),
		visitorCreatedFallback,
		ttlSeconds(s.detailTTL), hourTTL, dayStart.UTC().Format(time.RFC3339), epochArgument(e),
	)
	if err := validateScriptValues(keys, args); err != nil {
		return err
	}
	return applyPageView.Run(ctx, s.client, keys, args...).Err()
}

func (s *Store) ApplyPageLeave(ctx context.Context, e Event) error {
	if s == nil || s.client == nil {
		return errorsNew("hotstats client is nil")
	}
	if e.SiteID <= 0 || e.EventID == "" || e.SessionKey == "" {
		return errorsNew("hotstats leave event is incomplete")
	}
	loc, err := loadLocation(e.SiteTimezone)
	if err != nil {
		return err
	}
	at := e.Time.In(loc)
	day := at.Format(time.DateOnly)
	hour := at.UTC().Truncate(time.Hour).Format("2006010215")
	now := s.now().UTC()
	dirtyMinute := now.Format("200601021504")
	site := strconv.FormatInt(e.SiteID, 10)
	keys := []string{
		s.key("leave", fmt.Sprint(e.SiteID), e.EventID),
		s.key("agg", "day", fmt.Sprint(e.SiteID), day),
		s.key("agg", "hour", fmt.Sprint(e.SiteID), hour),
		s.key("session", fmt.Sprint(e.SiteID), e.SessionKey),
		s.key("dirty", dirtyMinute),
		s.key("dirty", "index"),
	}
	keys = append(keys, s.key("page-owner", site, e.PageViewID), s.key("sessions", site, "active"), s.key("session-active", site, e.SessionKey), s.key("site-epoch", site), s.key("site-block", site))
	args := []any{
		ttlSeconds(s.dedupeTTL), ttlSeconds(s.aggregateTTL), e.SiteID,
		e.SessionKey, at.UTC().Format(time.RFC3339Nano), e.DurationMS, e.ScrollDepth,
		now.UnixMilli(), ttlSeconds(s.detailTTL), e.PageViewID, at.UnixMilli(), ttlSeconds(s.sessionTTL), epochArgument(e),
	}
	status, err := applyPageLeave.Run(ctx, s.client, keys, args...).Int()
	if err == nil && status == -1 {
		return domain.ErrPageViewPending
	}
	return err
}

func (s *Store) ApplySpiderEvent(ctx context.Context, e Event) error {
	if s == nil || s.client == nil {
		return errorsNew("hotstats client is nil")
	}
	if e.SiteID <= 0 || e.EventID == "" || e.Time.IsZero() {
		return errorsNew("hotstats spider event is incomplete")
	}
	loc, err := loadLocation(e.SiteTimezone)
	if err != nil {
		return err
	}
	at := e.Time.In(loc)
	now := s.now().UTC()
	day := at.Format(time.DateOnly)
	dayTTL, _ := s.bucketTTLs(at, now)
	browser := strings.TrimSpace(e.Browser)
	if browser == "" {
		browser = "其他蜘蛛/爬虫"
	}
	browserDigest := sha256.Sum256([]byte(browser))
	pathDigest := sha256.Sum256([]byte(e.Path))
	browserHash := hex.EncodeToString(browserDigest[:])
	pathHash := hex.EncodeToString(pathDigest[:])
	ipHash := strings.TrimSpace(e.IPHash)
	if ipHash != "" {
		// 与旧采集路径使用相同的字典摘要，才能跨版本去重。
		if decoded, err := hex.DecodeString(ipHash); err == nil && len(decoded) == sha256.Size {
			ipHash = strings.ToLower(ipHash)
		} else {
			digest := sha256.Sum256([]byte(ipHash))
			ipHash = hex.EncodeToString(digest[:])
		}
	}
	spiderKey := s.key("spider", fmt.Sprint(e.SiteID), day, browserHash)
	indexKey := s.key("spider-index", fmt.Sprint(e.SiteID), day)
	dirtySet := s.key("dirty", now.Format("200601021504"))
	keys := []string{
		s.key("spider-event", fmt.Sprint(e.SiteID), e.EventID), spiderKey,
		indexKey, dirtySet, s.key("dirty", "index"),
	}
	keys = append(keys, s.key("site-epoch", fmt.Sprint(e.SiteID)), s.key("site-block", fmt.Sprint(e.SiteID)))
	args := []any{
		ttlSeconds(s.dedupeTTL), dayTTL, e.SiteID, browser,
		browserHash, day, pathHash, ipHash, at.UTC().Format("2006-01-02T15:04:05.000Z"), now.UnixMilli(), e.EventID, spiderMemberLimit, spiderDailyIndexLimit, epochArgument(e),
	}
	return applySpiderEvent.Run(ctx, s.client, keys, args...).Err()
}

func (s *Store) key(parts ...string) string {
	return s.prefix + ":" + strings.Join(parts, ":")
}

func loadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Asia/Shanghai"
	}
	if loc, ok := locationCache.Load(name); ok {
		return loc.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err == nil {
		locationCache.Store(name, loc)
	}
	return loc, err
}

type stringError string

func (e stringError) Error() string { return string(e) }

func errorsNew(value string) error { return stringError(value) }

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func validateScriptValues(keys []string, args []any) error {
	for index, key := range keys {
		if key == "" {
			return fmt.Errorf("empty redis key at %d", index)
		}
	}
	for index, arg := range args {
		switch arg.(type) {
		case string, int, int64:
		default:
			return fmt.Errorf("invalid redis argument %d type %T", index, arg)
		}
	}
	return nil
}
