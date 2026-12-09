package demo

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"net/url"
	"strings"
	"time"

	"gostat/internal/searchref"
)

const (
	DefaultDays     = 35
	DefaultSessions = 720
	MaxDays         = 366
	MaxSessions     = 20_000
	demoSuffix      = "[demo]"
)

var ErrInvalidOptions = errors.New("invalid demo data options")

type Options struct {
	SiteID       int64
	Days         int
	Sessions     int
	Now          time.Time
	IncludeToday *bool
}

func (o Options) IncludeTodayValue() bool {
	return o.IncludeToday == nil || *o.IncludeToday
}

func seedRandom(siteID int64) uint64 {
	return uint64(siteID)*0x9E3779B185EBCA87 ^ 0xD1B54A32D192ED03
}

type Result struct {
	SiteID    int64
	SiteName  string
	StartedAt time.Time
	EndedAt   time.Time
	Sessions  int
	PageViews int
	Cleaned   bool
}

type seeder struct {
	ctx       context.Context
	tx        *sql.Tx
	siteID    int64
	host      string
	now       time.Time
	random    uint64
	visitors  []string
	sessionNo int
	pageViews int
}

type visit struct {
	at          time.Time
	path        string
	title       string
	referrer    string
	sourceType  string
	sourceHost  string
	searchWords string
	device      string
	os          string
	browser     string
	userAgent   string
	screen      string
	language    string
	country     string
	region      string
	city        string
	isp         string
}

// Seed 替换指定演示站点的数据。报表基于页面浏览和会话生成；每日、每小时及维度聚合
// 均来自同一份取整后的事件计划，确保所有控制台使用一致的数据集。
func Seed(ctx context.Context, db *sql.DB, options Options) (Result, error) {
	options, err := normalizeOptions(options)
	if err != nil {
		return Result{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, fmt.Errorf("begin demo seed: %w", err)
	}
	defer tx.Rollback()

	var name, host, timezone string
	if err := tx.QueryRowContext(ctx, `SELECT name,domain,timezone FROM sites WHERE id=? FOR UPDATE`, options.SiteID).Scan(&name, &host, &timezone); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Result{}, fmt.Errorf("demo site %d not found", options.SiteID)
		}
		return Result{}, fmt.Errorf("load demo site: %w", err)
	}
	baseName := name
	for strings.HasSuffix(baseName, demoSuffix) {
		baseName = strings.TrimSuffix(baseName, demoSuffix)
	}
	demoName := truncate(baseName+demoSuffix, 120)
	if name != demoName {
		if _, err := tx.ExecContext(ctx, `UPDATE sites SET name=?,updated_at=UTC_TIMESTAMP(3) WHERE id=?`, demoName, options.SiteID); err != nil {
			return Result{}, fmt.Errorf("mark demo site: %w", err)
		}
	}
	if err := clearSiteData(ctx, tx, options.SiteID); err != nil {
		return Result{}, err
	}

	localToday := dayStart(options.Now, timezone)
	start, end := seedDateBounds(localToday, options.Days, options.IncludeTodayValue())
	result := Result{SiteID: options.SiteID, SiteName: demoName}
	seed := seeder{
		ctx: ctx, tx: tx, siteID: options.SiteID, host: demoHost(host),
		now: options.Now.UTC(), random: seedRandom(options.SiteID),
	}
	if err := seed.visitorsForRange(options.Days); err != nil {
		return Result{}, err
	}
	// 按顺序完成每个本地日期，使访客分组能看到此前所有日期的数据。
	for day := 0; day < options.Days; day++ {
		dayAt := start.AddDate(0, 0, day)
		if err := seed.day(day, dayAt, options.Sessions); err != nil {
			return Result{}, fmt.Errorf("seed %s: %w", dayAt.Format(time.DateOnly), err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Result{}, fmt.Errorf("commit demo seed: %w", err)
	}
	result.Sessions = seed.sessionNo
	result.PageViews = seed.pageViews
	if seed.sessionNo > 0 {
		result.StartedAt = start
		result.EndedAt = end
	}
	return result, nil
}

func seedDateBounds(localToday time.Time, days int, includeToday bool) (time.Time, time.Time) {
	lastDay := localToday.AddDate(0, 0, -1)
	if includeToday {
		lastDay = localToday
	}
	return lastDay.AddDate(0, 0, -(days - 1)), lastDay.AddDate(0, 0, 1)
}

func normalizeOptions(options Options) (Options, error) {
	if options.SiteID <= 0 {
		return Options{}, fmt.Errorf("%w: site id is required", ErrInvalidOptions)
	}
	if options.Days == 0 {
		options.Days = DefaultDays
	}
	if options.Sessions == 0 {
		options.Sessions = DefaultSessions
	}
	if options.Days < 1 || options.Days > MaxDays {
		return Options{}, fmt.Errorf("days must be between 1 and %d", MaxDays)
	}
	if options.Sessions < 1 || options.Sessions > MaxSessions {
		return Options{}, fmt.Errorf("sessions per day must be between 1 and %d", MaxSessions)
	}
	if options.Now.IsZero() {
		options.Now = time.Now().UTC()
	}
	return options, nil
}

func (s *seeder) visitorsForRange(days int) error {
	count := days*9 + 81
	s.visitors = make([]string, 0, count)
	for i := 0; i < count; i++ {
		s.visitors = append(s.visitors, token("demo-visitor", s.siteID, i))
	}
	return nil
}

// 每个批次都远低于驱动的参数数量和数据包大小限制。
type insertBatch struct {
	query string
	rows  int
	args  []any
}

func (b *insertBatch) add(s *seeder, values ...any) error {
	b.args = append(b.args, values...)
	b.rows++
	if b.rows == 128 {
		return b.flush(s)
	}
	return nil
}

func (b *insertBatch) flush(s *seeder) error {
	if b.rows == 0 {
		return nil
	}
	width := len(b.args) / b.rows
	row := "(" + strings.TrimSuffix(strings.Repeat("?,", width), ",") + ")"
	values := strings.TrimSuffix(strings.Repeat(row+",", b.rows), ",")
	if _, err := s.tx.ExecContext(s.ctx, b.query+" VALUES "+values, b.args...); err != nil {
		return err
	}
	b.rows, b.args = 0, b.args[:0]
	return nil
}

func (s *seeder) day(dayIndex int, day time.Time, sessionCount int) error {
	cutoff := day.AddDate(0, 0, 1).UTC()
	if s.now.Before(cutoff) {
		cutoff = s.now.Truncate(time.Millisecond)
	}
	views := insertBatch{query: `INSERT INTO page_views
		(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,title,referrer,
		 source_type,source_domain,source_path,search_engine,search_keyword,device,os,browser,screen,language,
		 ip_hash,ip_address,ip_version,country,region,city,district,isp,geo_status,duration_ms,scroll_depth,is_robot,left_at)`}
	leaves := insertBatch{query: `INSERT INTO page_leave_events
		(site_id,page_view_id,event_id,duration_ms,scroll_depth,received_at)`}
	sessionLimit := maxTime(day.UTC(), cutoff.Add(-2*time.Minute))
	for sessionIndex := 0; sessionIndex < sessionCount && day.Before(cutoff); sessionIndex++ {
		sessionStart := roundToMinute(s.profileTime(day, sessionIndex, sessionCount))
		if sessionStart.After(sessionLimit) {
			sessionStart = sessionLimit
		}
		visitorIndex := s.intn(len(s.visitors))
		if sessionIndex%4 == 0 {
			visitorIndex = (dayIndex*11 + sessionIndex/4) % len(s.visitors)
		}
		visitor := s.visitors[visitorIndex]
		items := s.sessionPlan(sessionStart, dayIndex, sessionIndex)
		sessionKey := token("demo-session", s.siteID, dayIndex, sessionIndex)
		ipHash := hashToken("demo-ip", s.siteID, visitorIndex%97)
		address := demoIPAddress(s.siteID, visitorIndex%97)
		isRobot := sessionIndex%37 == 0
		if isRobot {
			items = s.robotSessionPlan(sessionStart, dayIndex, sessionIndex)
			sessionKey = token("demo-robot-session", s.siteID, dayIndex, sessionIndex)
			visitor = token("demo-robot-visitor", s.siteID, dayIndex, sessionIndex)
			ipHash = hashToken("demo-robot-ip", s.siteID, sessionIndex%11)
			address = demoIPAddress(s.siteID, 200+(sessionIndex%11))
		}

		// 为每次 PV 分配不同的 DATETIME(3) 时间点，包括午夜刚过的时段。
		items = items[:min(int64(len(items)), cutoff.Sub(sessionStart).Milliseconds())]
		for i := range items {
			limit := cutoff.Add(-time.Duration(len(items)-i) * time.Millisecond)
			if items[i].at.After(limit) {
				items[i].at = limit
			}
			pageURL := url.URL{Scheme: "https", Host: s.host, Path: items[i].path}
			items[i].path = pageURL.String()
		}
		entry, exit := items[0], items[len(items)-1]
		ended := exit.at.Add(time.Duration(20+s.intn(150)) * time.Second)
		if !ended.Before(cutoff) {
			ended = cutoff.Add(-time.Millisecond)
		}
		sourceURL, err := url.Parse(entry.referrer)
		if err != nil {
			return err
		}
		sourceURL.RawQuery, sourceURL.Fragment = "", ""
		sourcePath, engine := sourceURL.String(), searchEngine(entry.sourceHost)
		res, err := s.tx.ExecContext(s.ctx, `INSERT INTO sessions
			(site_id,session_key,visitor_key,started_at,last_seen_at,ended_at,entry_path,exit_path,page_views,duration_ms,
			 scroll_depth,is_bounce,is_robot,ip_hash,ip_version,source_type,source_domain,device,os,browser,user_agent,
			 country,region,city,isp,host,entry_source_type,entry_source_domain,entry_search_keyword,entry_referrer)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			s.siteID, sessionKey, visitor, entry.at, ended, ended, entry.path, exit.path, len(items), ended.Sub(entry.at).Milliseconds(),
			100, len(items) == 1, isRobot, ipHash, 4, entry.sourceType, entry.sourceHost, entry.device, entry.os, entry.browser,
			entry.userAgent,
			entry.country, entry.region, entry.city, entry.isp, s.host, entry.sourceType, entry.sourceHost, entry.searchWords, entry.referrer)
		if err != nil {
			return fmt.Errorf("insert demo session: %w", err)
		}
		sessionID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for i, item := range items {
			eventID := token("demo-event", s.siteID, dayIndex, sessionIndex, i)
			pageID := token("demo-page-view", s.siteID, dayIndex, sessionIndex, i)
			leftAt, scroll := ended, 100
			if i+1 < len(items) {
				leftAt, scroll = items[i+1].at, 48+s.intn(51)
			}
			duration := leftAt.Sub(item.at).Milliseconds()
			if err := views.add(s, s.siteID, eventID, pageID, sessionID, visitor, item.at, item.path, s.host, item.title, entry.referrer,
				entry.sourceType, entry.sourceHost, sourcePath, engine, entry.searchWords, item.device, item.os, item.browser, item.screen, item.language,
				ipHash, address, 4, item.country, item.region, item.city, "", item.isp, "ok", duration, scroll, isRobot, leftAt); err != nil {
				return fmt.Errorf("insert demo page views: %w", err)
			}
			if err := leaves.add(s, s.siteID, pageID, token("demo-leave", s.siteID, dayIndex, sessionIndex, i), duration, scroll, leftAt); err != nil {
				return fmt.Errorf("insert demo page leaves: %w", err)
			}
		}
		if !isRobot {
			s.sessionNo++
			s.pageViews += len(items)
		}
	}
	if err := views.flush(s); err != nil {
		return err
	}
	if err := leaves.flush(s); err != nil {
		return err
	}
	return s.aggregateDay(day)
}

func (s *seeder) sessionPlan(start time.Time, dayIndex, sessionIndex int) []visit {
	section := s.intn(100)
	pageCount := 1 + s.intn(4)
	if section < 8 {
		pageCount = 1
	}
	if section > 92 {
		pageCount = 4 + s.intn(4)
	}
	pages := []string{"/", "/products", "/pricing", "/docs", "/blog", "/about", "/contact"}
	if dayIndex%3 == 0 {
		pages = []string{"/", "/products", "/pricing", "/docs", "/blog"}
	}
	entry := pages[s.intn(len(pages))]
	items := make([]visit, 0, pageCount)
	at := start
	for i := 0; i < pageCount; i++ {
		page := entry
		if i > 0 {
			page = pages[s.intn(len(pages))]
		}
		item := s.baseVisit(page, at)
		if i == 0 {
			item.referrer, item.sourceType, item.sourceHost, item.searchWords = s.referrer()
		}
		items = append(items, item)
		at = at.Add(time.Duration(20+s.intn(150)) * time.Second)
		if !at.Before(start.AddDate(0, 0, 1)) {
			at = start.AddDate(0, 0, 1).Add(-time.Minute)
		}
	}
	return items
}

func (s *seeder) robotSessionPlan(start time.Time, dayIndex, sessionIndex int) []visit {
	names := []string{"百度蜘蛛", "Googlebot", "Bingbot", "Bytespider", "其他蜘蛛/爬虫"}
	paths := []string{"/", "/products", "/pricing", "/docs", "/blog"}
	name := names[(dayIndex*7+sessionIndex)%len(names)]
	path := paths[(dayIndex*11+sessionIndex)%len(paths)]
	item := s.baseVisit(path, start)
	item.path = path
	item.title = pageTitle(path)
	item.device = "desktop"
	item.os = "Linux"
	item.browser = name
	item.userAgent = robotUserAgent(name)
	item.screen = ""
	item.language = ""
	item.referrer = ""
	item.sourceType = "direct"
	item.sourceHost = ""
	item.searchWords = ""
	item.country = "中国"
	item.region = "北京"
	item.city = "北京"
	item.isp = "搜索引擎"
	return []visit{item}
}

func (s *seeder) baseVisit(path string, at time.Time) visit {
	profiles := []struct {
		device, os, browser, screen, language, country, region, city, isp string
	}{
		{"desktop", "Windows", "Chrome", "1920x1080", "zh-CN", "中国", "广东", "深圳", "中国电信"},
		{"mobile", "iOS", "Safari", "390x844", "zh-CN", "中国", "上海", "上海", "中国移动"},
		{"mobile", "Android", "Chrome", "412x915", "zh-CN", "中国", "北京", "北京", "中国联通"},
		{"desktop", "macOS", "Safari", "1440x900", "zh-CN", "中国", "浙江", "杭州", "阿里云"},
		{"desktop", "Windows", "Edge", "1366x768", "en-US", "美国", "California", "San Francisco", "Cloudflare"},
	}
	profile := profiles[s.intn(len(profiles))]
	return visit{
		at: at, path: path, title: pageTitle(path), device: profile.device, os: profile.os,
		browser: profile.browser, userAgent: demoUserAgent(profile.device, profile.os, profile.browser),
		screen: profile.screen, language: profile.language,
		country: profile.country, region: profile.region, city: profile.city, isp: profile.isp,
	}
}

func demoUserAgent(device, os, browser string) string {
	switch {
	case os == "iOS" && browser == "Safari":
		return "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1"
	case os == "Android" && browser == "Chrome":
		return "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36"
	case os == "macOS" && browser == "Safari":
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15"
	case browser == "Edge":
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Edg/126.0.0.0"
	case browser == "Chrome" && device == "desktop":
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	default:
		return "Mozilla/5.0 (compatible; gostat-demo/1.0)"
	}
}

func robotUserAgent(name string) string {
	switch name {
	case "百度蜘蛛":
		return "Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)"
	case "Googlebot":
		return "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	case "Bingbot":
		return "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)"
	case "Bytespider":
		return "Mozilla/5.0 (compatible; Bytespider; spider-feedback@bytedance.com)"
	default:
		return "Mozilla/5.0 (compatible; gostat-bot/1.0)"
	}
}

func (s *seeder) referrer() (string, string, string, string) {
	switch n := s.intn(100); {
	case n < 39:
		return "", "direct", "", ""
	case n < 66:
		return "https://www.baidu.com/s?wd=gostat", "search", "www.baidu.com", "gostat"
	case n < 78:
		return "https://www.google.com/search?q=website+analytics", "search", "www.google.com", "website analytics"
	case n < 88:
		return "https://github.com/example/gostat", "external", "github.com", ""
	default:
		return "https://news.example.com/article", "external", "news.example.com", ""
	}
}

const humanViews = " WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0"
const identityKinds = " CROSS JOIN (SELECT 'v' kind UNION ALL SELECT 'i') kinds"
const utcHour = "DATE_FORMAT(p.event_time,'%Y-%m-%d %H:00:00')"

func (s *seeder) aggregateDay(day time.Time) error {
	date := day.Format(time.DateOnly)
	start, end := day.UTC(), day.AddDate(0, 0, 1).UTC()
	for _, step := range []struct {
		name  string
		query string
		args  []any
	}{
		{"visitor_first_seen", `INSERT INTO visitor_first_seen
				(site_id,visitor_key,first_valid_at,first_bucket,first_source_type,first_source_domain,first_referrer,version)
			SELECT ?,first_page.visitor_key,first_page.event_time,?,first_page.source_type,first_page.source_domain,first_page.referrer,1
			FROM (
				SELECT p.visitor_key,p.event_time,p.source_type,p.source_domain,p.referrer,
					ROW_NUMBER() OVER (PARTITION BY p.visitor_key ORDER BY p.event_time,p.id) AS session_row_number
				FROM page_views p` + humanViews + `
			) first_page
			WHERE first_page.session_row_number=1
			ON DUPLICATE KEY UPDATE
				first_bucket=IF(VALUES(first_valid_at)<first_valid_at,VALUES(first_bucket),first_bucket),
				first_source_type=IF(VALUES(first_valid_at)<first_valid_at,VALUES(first_source_type),first_source_type),
				first_source_domain=IF(VALUES(first_valid_at)<first_valid_at,VALUES(first_source_domain),first_source_domain),
				first_referrer=IF(VALUES(first_valid_at)<first_valid_at,VALUES(first_referrer),first_referrer),
				first_valid_at=LEAST(first_valid_at,VALUES(first_valid_at))`,
			[]any{s.siteID, date, s.siteID, start, end}},
		{"metric_identity_hours", `INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key,first_page_id)
			SELECT ?,?,` + utcHour + ` hour,kind,IF(kind='v',p.visitor_key,p.ip_hash) member_key,MIN(p.id)
			FROM page_views p` + identityKinds + humanViews + " GROUP BY hour,kind,member_key", []any{s.siteID, date, s.siteID, start, end}},
		{"metric_identity_days", `INSERT INTO metric_identity_days(site_id,bucket_date,kind,identity_key,first_page_id)
			SELECT site_id,bucket_date,kind,identity_key,MIN(first_page_id) FROM metric_identity_hours
			WHERE site_id=? AND bucket_date=? GROUP BY site_id,bucket_date,kind,identity_key`, []any{s.siteID, date}},
		{"daily_metrics", `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,total_duration_ms,sessions_closed,pv_depth_total,updated_at)
			SELECT ?,?,p.pv,p.uv,p.ip,s.visits,p.fresh,p.uv-p.fresh,s.duration,s.closed,s.depth,UTC_TIMESTAMP(3)
			FROM (SELECT COUNT(*) pv,COUNT(DISTINCT p.visitor_key) uv,COUNT(DISTINCT p.ip_hash) ip,
				COUNT(DISTINCT IF(f.first_bucket=?,p.visitor_key,NULL)) fresh FROM page_views p
				JOIN visitor_first_seen f ON f.site_id=p.site_id AND f.visitor_key=p.visitor_key` + humanViews + `) p
			CROSS JOIN (SELECT COUNT(*) visits,COUNT(ended_at) closed,COALESCE(SUM(duration_ms),0) duration,COALESCE(SUM(page_views),0) depth
				FROM sessions WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0) s`,
			[]any{s.siteID, date, date, s.siteID, start, end, s.siteID, start, end}},
		// 非整小时的 UTC 偏移可能使相邻的本地日期落在同一个 UTC 小时内。
		// 替换去重计数前，先完整重读该首个小时的数据。
		{"hourly_metrics", `INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
			SELECT ?,` + utcHour + ` hour,COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT p.ip_hash),
				SUM(p.event_time=s.started_at),UTC_TIMESTAMP(3) FROM page_views p
			JOIN sessions s ON s.id=p.session_id AND s.site_id=p.site_id` + humanViews + ` GROUP BY hour
			ON DUPLICATE KEY UPDATE pv=VALUES(pv),uv=VALUES(uv),ip=VALUES(ip),visits=VALUES(visits),updated_at=VALUES(updated_at)`,
			[]any{s.siteID, s.siteID, utcHourStart(start), end}},
		{"ip_dimensions", `INSERT INTO ip_dimensions(site_id,ip_address,country,region,city,isp,ip_version,updated_at)
			SELECT ?,ip_address,country,region,city,isp,ip_version,event_time FROM (
				SELECT p.ip_address,p.country,p.region,p.city,p.isp,p.ip_version,p.event_time,
					ROW_NUMBER() OVER (PARTITION BY p.ip_address ORDER BY p.event_time DESC,p.id DESC) n
				FROM page_views p` + humanViews + `) latest WHERE n=1
			ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),updated_at=VALUES(updated_at)`,
			[]any{s.siteID, s.siteID, start, end}},
	} {
		if _, err := s.tx.ExecContext(s.ctx, step.query, step.args...); err != nil {
			return fmt.Errorf("derive %s: %w", step.name, err)
		}
	}
	return s.writeDimensions(date, start, end)
}

func (s *seeder) writeDimensions(date string, start, end time.Time) error {
	// 相同的键投影同时用于展示聚合和 SHA-256 成员查询。
	// 可选维度为空时不生成对应记录。
	for _, dim := range []struct{ name, key, label string }{
		{"page", "p.path", "p.title"}, {"host", "CONCAT('https://',p.host)", ""},
		{"source_type", "p.source_type", "CASE p.source_type WHEN 'direct' THEN '直接访问' WHEN 'search' THEN '搜索引擎' WHEN 'external' THEN '外部链接' END"},
		{"source_domain", "CONCAT('https://',NULLIF(p.source_domain,''))", ""}, {"source_path", "p.source_path", ""},
		{"search_engine", "p.search_engine", ""}, {"search_keyword", "p.search_keyword", ""},
		{"device", "p.device", "CASE p.device WHEN 'desktop' THEN '计算机' WHEN 'mobile' THEN '移动设备' END"},
		{"os", "p.os", ""}, {"browser", "p.browser", ""}, {"resolution", "p.screen", ""}, {"language", "p.language", ""},
		{"region", "CONCAT_WS(' / ',p.country,p.region)", ""}, {"city", "p.city", ""}, {"isp", "p.isp", ""},
		{"visitor_type", "IF(f.first_bucket=?,'new','old')", ""},
	} {
		label := dim.label
		if label == "" {
			label = "NULL"
		}
		args := []any{s.siteID, date, dim.name}
		from := " FROM page_views p"
		if dim.name == "visitor_type" {
			from += " JOIN visitor_first_seen f ON f.site_id=p.site_id AND f.visitor_key=p.visitor_key"
			args = append(args, date, date)
		}
		args = append(args, s.siteID, start, end)
		key := "BINARY " + dim.key + " AS dim_key"
		hash := "UNHEX(SHA2(" + dim.key + ",256)) AS dim_hash"
		_, err := s.tx.ExecContext(s.ctx, `INSERT INTO dimension_identity_days
			(site_id,bucket_date,dimension,dimension_hash,kind,identity_key,first_page_id)
			SELECT ?,?,?,dim_hash,kind,IF(kind='v',visitor_key,ip_hash) member_key,MIN(id)
			FROM (SELECT p.id,p.visitor_key,p.ip_hash,`+key+`,`+hash+from+humanViews+") hits"+identityKinds+`
			WHERE dim_key<>'' GROUP BY dim_key,kind,member_key`, args...)
		if err != nil {
			return fmt.Errorf("derive %s identities: %w", dim.name, err)
		}
		_, err = s.tx.ExecContext(s.ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_hash,dimension_key,label,pv,uv,ip,visits,updated_at)
			SELECT ?,?,?,dim_hash,dim_key,COALESCE(MAX(label),dim_key),COUNT(*),COUNT(DISTINCT visitor_key),COUNT(DISTINCT ip_hash),
				SUM(entry_hit),UTC_TIMESTAMP(3)
			FROM (SELECT p.visitor_key,p.ip_hash,p.event_time=s.started_at AS entry_hit,`+label+" AS label,"+key+`,`+hash+from+
			" JOIN sessions s ON s.id=p.session_id AND s.site_id=p.site_id"+humanViews+`) hits
			WHERE dim_key<>'' GROUP BY dim_hash,dim_key`, args...)
		if err != nil {
			return fmt.Errorf("derive %s aggregates: %w", dim.name, err)
		}
	}
	return nil
}

func demoIPAddress(siteID int64, index int) string {
	value := int(siteID)*31 + index
	return fmt.Sprintf("%d.%d.%d.%d", 58+value%80, 16+value%100, 32+value%180, 1+value%220)
}

func clearSiteData(ctx context.Context, tx *sql.Tx, siteID int64) error {
	tables := []string{
		"metric_identity_days", "metric_identity_hours", "site_metric_identity_coverage", "dimension_identity_days",
		"page_leave_events", "visitor_first_seen", "ip_sketches", "metric_hll_days", "ip_daily",
		"daily_metrics", "hourly_metrics", "dimension_daily", "ip_dimensions", "spider_daily", "spider_words",
		"spider_members", "spider_rollup_state", "page_views", "sessions",
	}
	for _, table := range tables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE site_id=?", siteID); err != nil {
			return fmt.Errorf("clear %s: %w", table, err)
		}
	}
	return nil
}

func Clean(ctx context.Context, db *sql.DB, siteID int64) error {
	if siteID <= 0 {
		return fmt.Errorf("site id is required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := clearSiteData(ctx, tx, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

func Status(ctx context.Context, db *sql.DB, siteID int64) (Result, error) {
	var result Result
	var timezone string
	result.SiteID = siteID
	if err := db.QueryRowContext(ctx, `SELECT name,timezone FROM sites WHERE id=?`, siteID).Scan(&result.SiteName, &timezone); err != nil {
		return Result{}, err
	}
	var first, last sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT MIN(started_at),MAX(last_seen_at),COUNT(*),COALESCE(SUM(page_views),0)
		FROM sessions WHERE site_id=? AND is_robot=0`, siteID).Scan(&first, &last, &result.Sessions, &result.PageViews); err != nil {
		return Result{}, err
	}
	if first.Valid && last.Valid {
		loc := locFor(timezone)
		result.StartedAt, result.EndedAt = first.Time.In(loc), last.Time.In(loc)
	}
	return result, nil
}

func (s *seeder) profileTime(day time.Time, index, total int) time.Time {
	progress := (float64(index) + 0.5) / float64(maxInt(1, total))
	// 设置两个流量高峰和一个较安静的夜间时段，让小时图表更有参考价值。
	hour := 6*float64(time.Hour)/float64(time.Hour) + 14*progress + 2.5*math.Sin(progress*math.Pi*4)
	hour = math.Max(0, math.Min(23.95, hour))
	minute := float64((s.intn(60) + index*7) % 60)
	local := day.Add(time.Duration(hour*float64(time.Hour)) + time.Duration(minute*float64(time.Minute)))
	return local.UTC()
}

func (s *seeder) intn(n int) int {
	if n <= 1 {
		return 0
	}
	s.random ^= s.random << 13
	s.random ^= s.random >> 7
	s.random ^= s.random << 17
	return int(s.random % uint64(n))
}

func dayStart(at time.Time, timezone string) time.Time {
	loc := locFor(timezone)
	local := at.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
}

func utcHourStart(at time.Time) time.Time {
	return at.UTC().Truncate(time.Hour)
}

func locFor(timezone string) *time.Location {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func roundToMinute(at time.Time) time.Time {
	return at.Truncate(time.Minute)
}

func demoHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" || host == "localhost" {
		return "demo.gostat.local"
	}
	return host
}

func pageTitle(path string) string {
	return map[string]string{
		"/": "首页", "/products": "产品中心", "/pricing": "价格", "/docs": "文档",
		"/blog": "博客", "/about": "关于我们", "/contact": "联系我们",
	}[path]
}

func searchEngine(host string) string {
	if rule := searchref.Lookup(host); rule != nil {
		return rule.Name
	}
	return ""
}

func token(parts ...any) string {
	hash := sha256.Sum256([]byte(fmt.Sprint(parts...)))
	return hex.EncodeToString(hash[:])
}

func hashToken(parts ...any) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(fmt.Sprint(parts...)))
	return token(hash.Sum64())
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
