// Package hotstats 把采集热数据写入 Redis，避免请求和消费者同步访问 MariaDB。
package hotstats

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/dimensionfacts"
)

const hllPrecision = 14

type Event struct {
	SiteID        int64
	SiteTimezone  string
	EventID       string
	PageViewID    string
	VisitorKey    string
	SessionKey    string
	Time          time.Time
	URL           string
	Path          string
	Host          string
	Title         string
	SourceType    string
	SourcePath    string
	SourceDomain  string
	SearchEngine  string
	SearchKeyword string
	Device        string
	OS            string
	Browser       string
	Screen        string
	Language      string
	IPHash        string
	IPAddress     string
	UserAgent     string
	Country       string
	Region        string
	City          string
	ISP           string
	DurationMS    int64
	ScrollDepth   int
}

type Store struct {
	client     redis.UniversalClient
	detailTTL  time.Duration
	sessionTTL time.Duration
	dedupeTTL  time.Duration
	prefix     string
	now        func() time.Time
}

type Options struct {
	DetailTTL  time.Duration
	SessionTTL time.Duration
	DedupeTTL  time.Duration
	Prefix     string
}

func New(client redis.UniversalClient, options Options) *Store {
	if options.DetailTTL <= 0 {
		options.DetailTTL = 72 * time.Hour
	}
	if options.SessionTTL <= 0 {
		options.SessionTTL = 30 * time.Minute
	}
	if options.DedupeTTL <= 0 {
		options.DedupeTTL = 6 * time.Hour
	}
	if strings.TrimSpace(options.Prefix) == "" {
		options.Prefix = "gostat"
	}
	return &Store{
		client: client, detailTTL: options.DetailTTL, sessionTTL: options.SessionTTL,
		dedupeTTL: options.DedupeTTL, prefix: strings.TrimSuffix(options.Prefix, ":"), now: time.Now,
	}
}

var locationCache sync.Map

func (s *Store) ApplyPageView(ctx context.Context, e Event) error {
	if s == nil || s.client == nil {
		return errorsNew("hotstats client is nil")
	}
	if e.SiteID <= 0 || e.EventID == "" || e.PageViewID == "" || e.VisitorKey == "" || e.SessionKey == "" {
		return errorsNew("hotstats event is incomplete")
	}
	loc, err := loadLocation(e.SiteTimezone)
	if err != nil {
		return err
	}
	at := e.Time.In(loc)
	day := at.Format(time.DateOnly)
	hour := at.UTC().Truncate(time.Hour).Format("2006010215")
	minute := at.UTC().Truncate(time.Minute).Format("200601021504")
	dirtyMinute := s.now().UTC().Format("200601021504")
	facts := dimensionfacts.Build(dimensionfacts.Event{
		URL: e.URL, Path: e.Path, Host: e.Host, Title: e.Title, SourceType: e.SourceType,
		SourcePath: e.SourcePath, SourceDomain: e.SourceDomain, SearchEngine: e.SearchEngine,
		SearchKeyword: e.SearchKeyword, Device: e.Device, OS: e.OS, Browser: e.Browser,
		Screen: e.Screen, Language: e.Language, Country: e.Country, Region: e.Region,
		City: e.City, ISP: e.ISP, FirstVisitToday: false,
	})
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
			s.key("agg", "dim", fmt.Sprint(e.SiteID), day, fact.Name, hash),
			s.key("hll", fmt.Sprint(e.SiteID), day, "v", "dim", fact.Name, hash),
			s.key("hll", fmt.Sprint(e.SiteID), day, "i", "dim", fact.Name, hash),
		)
		dimensionArgs = append(dimensionArgs, fact.Name, hash, fact.Key, fact.Label, boolInt(fact.OnlyNewVisit))
	}
	keys := []string{
		s.key("event", fmt.Sprint(e.SiteID), e.EventID),
		s.key("agg", "day", fmt.Sprint(e.SiteID), day),
		s.key("agg", "hour", fmt.Sprint(e.SiteID), hour),
		s.key("hll", fmt.Sprint(e.SiteID), day, "v", "site"),
		s.key("hll", fmt.Sprint(e.SiteID), day, "i", "site"),
		s.key("hll", fmt.Sprint(e.SiteID), hour, "v", "site"),
		s.key("hll", fmt.Sprint(e.SiteID), hour, "i", "site"),
		s.key("hll", fmt.Sprint(e.SiteID), "all", "v", "site"),
		s.key("visitor", fmt.Sprint(e.SiteID), e.VisitorKey),
		s.key("session", fmt.Sprint(e.SiteID), e.SessionKey),
		s.key("dirty", dirtyMinute),
		s.key("dirty", "index"),
		s.key("visitor-baseline", fmt.Sprint(e.SiteID), day),
		s.key("session-active", fmt.Sprint(e.SiteID), e.SessionKey),
		s.key("sessions", fmt.Sprint(e.SiteID), "active"),
		s.key("rt", fmt.Sprint(e.SiteID), minute),
		s.key("rt-hll", fmt.Sprint(e.SiteID), minute, "v"),
		s.key("rt-hll", fmt.Sprint(e.SiteID), minute, "i"),
	}
	ipDigest := sha256.Sum256([]byte(e.IPAddress))
	ipHash := hex.EncodeToString(ipDigest[:])
	keys = append(keys,
		s.key("agg", "ip", fmt.Sprint(e.SiteID), day, ipHash),
		s.key("hll", fmt.Sprint(e.SiteID), day, "v", "ip", ipHash),
		s.key("session-pages", fmt.Sprint(e.SiteID), e.SessionKey),
	)
	keys = append(keys, dimensionKeys...)
	keys = append(keys, s.key("site-block", fmt.Sprint(e.SiteID)))
	args := []any{
		int64(s.dedupeTTL / time.Second), int64(s.detailTTL / time.Second), int64(s.sessionTTL / time.Second),
		e.VisitorKey, e.IPHash, e.PageViewID, e.SessionKey, at.UTC().Format(time.RFC3339Nano), day, hour,
		int64(e.SiteID), e.Path, e.Host, e.SourceType, e.SourceDomain, e.Device, e.OS, e.Browser, e.Title,
		len(facts), at.UTC().UnixMilli(), e.IPAddress, e.UserAgent, e.Country, e.Region, e.City, e.ISP,
		e.SearchKeyword, e.SearchEngine,
	}
	args = append(args, dimensionArgs...)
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
	dirtyMinute := s.now().UTC().Format("200601021504")
	keys := []string{
		s.key("leave", fmt.Sprint(e.SiteID), e.EventID),
		s.key("agg", "day", fmt.Sprint(e.SiteID), day),
		s.key("agg", "hour", fmt.Sprint(e.SiteID), hour),
		s.key("session", fmt.Sprint(e.SiteID), e.SessionKey),
		s.key("dirty", dirtyMinute),
		s.key("dirty", "index"),
	}
	keys = append(keys, s.key("site-block", fmt.Sprint(e.SiteID)))
	args := []any{
		int64(s.dedupeTTL / time.Second), int64(s.detailTTL / time.Second), int64(e.SiteID),
		e.SessionKey, at.UTC().Format(time.RFC3339Nano), e.DurationMS, e.ScrollDepth,
		at.UTC().UnixMilli(),
	}
	return applyPageLeave.Run(ctx, s.client, keys, args...).Err()
}

func (s *Store) ApplySpiderEvent(ctx context.Context, e Event) error {
	if s == nil || s.client == nil {
		return errorsNew("hotstats client is nil")
	}
	if e.SiteID <= 0 || e.EventID == "" || e.Time.IsZero() {
		return errorsNew("hotstats spider event is incomplete")
	}
	at := e.Time.UTC()
	day := at.In(time.UTC).Format(time.DateOnly)
	browser := strings.TrimSpace(e.Browser)
	if browser == "" {
		browser = "其他蜘蛛/爬虫"
	}
	browserDigest := sha256.Sum256([]byte(browser))
	pathDigest := sha256.Sum256([]byte(e.Path))
	ipDigest := sha256.Sum256([]byte(e.IPHash))
	browserHash := hex.EncodeToString(browserDigest[:])
	pathHash := hex.EncodeToString(pathDigest[:])
	ipHash := hex.EncodeToString(ipDigest[:])
	spiderKey := s.key("spider", fmt.Sprint(e.SiteID), day, browserHash)
	indexKey := s.key("spider-index", fmt.Sprint(e.SiteID))
	dirtySet := s.key("dirty", s.now().UTC().Format("200601021504"))
	keys := []string{
		s.key("spider-event", fmt.Sprint(e.SiteID), e.EventID), spiderKey,
		s.key("spider-hll", fmt.Sprint(e.SiteID), day, browserHash, "page"),
		s.key("spider-hll", fmt.Sprint(e.SiteID), day, browserHash, "ip"),
		indexKey, dirtySet, s.key("dirty", "index"),
	}
	keys = append(keys, s.key("site-block", fmt.Sprint(e.SiteID)))
	args := []any{
		int64(s.dedupeTTL / time.Second), int64(s.detailTTL / time.Second), e.SiteID, browser,
		browserHash, day, pathHash, ipHash, at.UTC().Format(time.RFC3339Nano), s.now().UTC().UnixMilli(),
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
