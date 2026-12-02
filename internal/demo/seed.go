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
	timezone  string
	now       time.Time
	random    uint64
	visitors  []string
	sessionNo int
	pageViews int
	dimension map[dimensionKey]int
	inserted  map[string]struct{}
}

type dimensionKey struct {
	name  string
	key   string
	label string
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
	screen      string
	language    string
	country     string
	region      string
	city        string
	isp         string
	ipHash      string
	robot       bool
}

// Seed replaces the data of one explicit demo site. Reports are driven from
// page views and sessions; daily, hourly and dimension aggregates are derived
// from the same rounded event plan so every dashboard uses one coherent dataset.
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
	if err := tx.QueryRowContext(ctx, `SELECT name,domain,timezone FROM sites WHERE id=? AND deleted_at IS NULL FOR UPDATE`, options.SiteID).Scan(&name, &host, &timezone); err != nil {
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
		ctx: ctx, tx: tx, siteID: options.SiteID, host: demoHost(host), timezone: timezone,
		now: options.Now.UTC(), random: seedRandom(options.SiteID),
		dimension: make(map[dimensionKey]int), inserted: make(map[string]struct{}),
	}
	if err := seed.visitorsForRange(options.Days); err != nil {
		return Result{}, err
	}
	// Recent events are inserted last by time so latest-activity pages remain easy
	// to inspect while full-day and full-range reports still receive all facts.
	for day := 0; day < options.Days; day++ {
		dayAt := start.AddDate(0, 0, day)
		if err := seed.day(day, dayAt, options.Sessions); err != nil {
			return Result{}, err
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

func (s *seeder) day(dayIndex int, day time.Time, sessionCount int) error {
	dayEnd := day.AddDate(0, 0, 1)
	latestEvent := dayEnd
	if s.now.Before(latestEvent) {
		latestEvent = s.now.In(locFor(s.timezone)).UTC()
	}
	daySessions := 0
	writeDay := false
	dayStartAt := day
	dayPV := 0
	dayUV := 0
	visits := 0
	firstSeen := make(map[string]time.Time)
	visitorSet := make(map[string]struct{})
	ipSet := make(map[string]struct{})
	durationTotal := int64(0)
	closed := int64(0)
	depthTotal := int64(0)
	s.dimension = make(map[dimensionKey]int)

	for sessionIndex := 0; sessionIndex < sessionCount; sessionIndex++ {
		sessionStart := roundToMinute(s.profileTime(dayStartAt, sessionIndex, sessionCount))
		sessionLimit := latestEvent.Add(-2 * time.Minute)
		if !sessionStart.Before(sessionLimit) {
			sessionStart = sessionLimit
		}
		visitorIndex := s.intn(len(s.visitors))
		if sessionIndex%4 == 0 {
			visitorIndex = (dayIndex*11 + sessionIndex/4) % len(s.visitors)
		}
		visitor := s.visitors[visitorIndex]
		visitItems := s.sessionPlan(sessionStart, dayIndex, sessionIndex)
		if len(visitItems) == 0 {
			continue
		}
		isRobot := sessionIndex%37 == 0
		if isRobot {
			visitItems = s.robotSessionPlan(sessionStart, dayIndex, sessionIndex)
			sessionStart = visitItems[0].at
		}
		writeDay = true
		sessionKey := token("demo-session", s.siteID, dayIndex, sessionIndex)
		ipHash := hashToken("demo-ip", s.siteID, visitorIndex%97)
		createdAt := visitItems[0].at
		lastSeen := visitItems[len(visitItems)-1].at
		duration := int64(len(visitItems)*25 + s.intn(170))
		exitPath := visitItems[len(visitItems)-1].path
		host := visitItems[0].sourceHost
		if host == "" {
			host = s.host
		}
		referrer := visitItems[0].referrer
		sourceType := visitItems[0].sourceType
		sourceHost := visitItems[0].sourceHost
		searchWords := visitItems[0].searchWords
		var sessionID int64
		if isRobot {
			sessionKey = token("demo-robot-session", s.siteID, dayIndex, sessionIndex)
			visitor = token("demo-robot-visitor", s.siteID, dayIndex, sessionIndex)
			ipHash = hashToken("demo-robot-ip", s.siteID, sessionIndex%11)
		}
		res, err := s.tx.ExecContext(s.ctx, `INSERT INTO sessions
			(site_id,session_key,visitor_key,started_at,last_seen_at,ended_at,entry_path,exit_path,page_views,duration_ms,
			 scroll_depth,is_bounce,is_robot,ip_hash,ip_version,source_type,source_domain,device,os,browser,
			 country,region,city,isp,host,entry_source_type,entry_source_domain,entry_search_keyword,entry_referrer)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			s.siteID, sessionKey, visitor, createdAt, lastSeen, lastSeen.Add(time.Duration(duration)*time.Millisecond),
			absoluteDemoURL(visitItems[0].path, s.host, "page"), absoluteDemoURL(exitPath, s.host, "page"), len(visitItems), duration,
			s.intn(78)+20, boolInt(len(visitItems) == 1), boolInt(isRobot), ipHash, 4,
			sourceType, sourceHost, visitItems[0].device, visitItems[0].os, visitItems[0].browser,
			visitItems[0].country, visitItems[0].region, visitItems[0].city, visitItems[0].isp, host,
			sourceType, sourceHost, searchWords, referrer)
		if err != nil {
			return fmt.Errorf("insert demo session: %w", err)
		}
		sessionID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		for pageIndex, item := range visitItems {
			eventTime := item.at
			maxEventTime := latestEvent.Add(-time.Duration(len(visitItems)-pageIndex) * time.Second)
			// Keep every event in the same local day and preserve ordering so
			// daily, latest-activity and detail reports cannot disagree.
			if eventTime.After(maxEventTime) {
				eventTime = maxEventTime
			}
			item.at = eventTime
			eventID := token("demo-event", s.siteID, dayIndex, sessionIndex, pageIndex)
			pageViewID := token("demo-page-view", s.siteID, dayIndex, sessionIndex, pageIndex)
			leftAt := item.at.Add(time.Duration(duration/int64(len(visitItems))) * time.Millisecond)
			scroll := 100
			if pageIndex < len(visitItems)-1 {
				scroll = 48 + s.intn(51)
			}
			pageIPAddress := demoIPAddress(s.siteID, visitorIndex%97)
			if isRobot {
				pageIPAddress = demoIPAddress(s.siteID, 200+(sessionIndex%11))
			}
			if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO page_views
				(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,title,referrer,
				 source_type,source_domain,source_path,search_engine,search_keyword,device,os,browser,screen,language,
				 ip_hash,ip_address,ip_version,country,region,city,district,isp,geo_status,duration_ms,scroll_depth,is_robot,left_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				s.siteID, eventID, pageViewID, sessionID, visitor, item.at, absoluteDemoURL(item.path, s.host, "page"), s.host, item.title, referrer,
				sourceType, sourceHost, "", searchEngine(sourceHost), searchWords,
				item.device, item.os, item.browser, item.screen, item.language,
				ipHash, pageIPAddress, 4, item.country, item.region, item.city, "", item.isp, "ok",
				duration/int64(len(visitItems)), scroll, boolInt(isRobot), leftAt); err != nil {
				return fmt.Errorf("insert demo page view: %w", err)
			}
			if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO page_leave_events
				(site_id,page_view_id,event_id,duration_ms,scroll_depth,received_at) VALUES(?,?,?,?,?,?)`,
				s.siteID, pageViewID, token("demo-leave", s.siteID, dayIndex, sessionIndex, pageIndex),
				duration/int64(len(visitItems)), scroll, leftAt); err != nil {
				return fmt.Errorf("insert demo page leave: %w", err)
			}
			if !isRobot {
				s.addDimension(day, "page", item.path, item.title)
				s.addDimension(day, "host", host, host)
				s.addDimension(day, "source_type", item.sourceType, sourceTypeLabel(item.sourceType))
				if item.sourceHost != "" {
					s.addDimension(day, "source_domain", item.sourceHost, item.sourceHost)
				}
				if item.searchWords != "" {
					s.addDimension(day, "search_keyword", item.searchWords, item.searchWords)
					s.addDimension(day, "search_engine", searchEngine(item.sourceHost), searchEngine(item.sourceHost))
				}
				s.addDimension(day, "device", item.device, deviceLabel(item.device))
				s.addDimension(day, "os", item.os, item.os)
				s.addDimension(day, "browser", item.browser, item.browser)
				s.addDimension(day, "resolution", item.screen, item.screen)
				s.addDimension(day, "language", item.language, item.language)
				s.addDimension(day, "region", regionLabel(item.country, item.region), regionLabel(item.country, item.region))
				s.addDimension(day, "city", item.city, item.city)
				s.addDimension(day, "isp", item.isp, item.isp)
				if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO ip_dimensions
					(site_id,ip_address,country,region,city,isp,ip_version,updated_at)
					VALUES(?,?,?,?,?,?,?,UTC_TIMESTAMP(3))
					ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),updated_at=VALUES(updated_at)`,
					s.siteID, pageIPAddress, item.country, item.region, item.city, item.isp, 4); err != nil {
					return fmt.Errorf("upsert demo IP dimension: %w", err)
				}
			}
			if !isRobot {
				s.pageViews++
			}
		}
		if !isRobot {
			if previous, ok := firstSeen[visitor]; !ok || createdAt.Before(previous) {
				firstSeen[visitor] = createdAt
			}
			visitorSet[visitor] = struct{}{}
			ipSet[ipHash] = struct{}{}
			daySessions++
			dayPV += len(visitItems)
			durationTotal += duration
			depthTotal += int64(len(visitItems))
			closed++
			visits++
		}
		s.inserted[day.Format("2006-01-02")] = struct{}{}
	}
	s.sessionNo += daySessions
	if !writeDay {
		return nil
	}
	dayUV = len(visitorSet)
	if err := s.writeDaily(day, visits, dayPV, dayUV, len(ipSet), durationTotal, closed, depthTotal); err != nil {
		return err
	}
	if err := s.writeHourly(day, visits, dayPV, dayUV); err != nil {
		return err
	}
	if err := s.writeDimensions(day); err != nil {
		return err
	}
	if err := s.writeFirstSeen(firstSeen); err != nil {
		return err
	}
	return nil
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
		browser: profile.browser, screen: profile.screen, language: profile.language,
		country: profile.country, region: profile.region, city: profile.city, isp: profile.isp,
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

func (s *seeder) writeDaily(day time.Time, visits, pv, uv, ip int, duration, closed, depth int64) error {
	_, err := s.tx.ExecContext(s.ctx, `INSERT INTO daily_metrics
		(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,total_duration_ms,sessions_closed,pv_depth_total,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
		s.siteID, day.Format("2006-01-02"), pv, uv, ip, visits, uv*3/5, uv*2/5,
		duration, closed, depth)
	return err
}

func (s *seeder) writeHourly(day time.Time, visits, pv, uv int) error {
	weights := make([]float64, 24)
	totalWeight := 0.0
	for hour := 0; hour < 24; hour++ {
		weights[hour] = 0.18 + 0.82*math.Max(0, math.Sin((float64(hour)-5)/16*math.Pi))
		totalWeight += weights[hour]
	}
	remainingPV, remainingVisits := pv, visits
	remainingUV := uv
	for hour := 0; hour < 24; hour++ {
		hourPV := 0
		if hour == 23 {
			hourPV = remainingPV
		} else {
			hourPV = int(math.Round(float64(pv) * weights[hour] / totalWeight))
		}
		if hourPV > remainingPV {
			hourPV = remainingPV
		}
		remainingPV -= hourPV
		hourVisits := 0
		if visits > 0 {
			hourVisits = int(math.Round(float64(visits) * weights[hour] / totalWeight))
		}
		if hour == 23 {
			hourVisits = remainingVisits
		}
		if hourVisits > remainingVisits {
			hourVisits = remainingVisits
		}
		remainingVisits -= hourVisits
		hourUV := 0
		if uv > 0 {
			hourUV = int(math.Round(float64(uv) * weights[hour] / totalWeight))
		}
		if hour == 23 {
			hourUV = remainingUV
		}
		if hourUV > remainingUV {
			hourUV = remainingUV
		}
		remainingUV -= hourUV
		if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO hourly_metrics
			(site_id,bucket_hour,pv,uv,ip,visits,updated_at) VALUES(?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			s.siteID, siteHour(day, s.timezone).Add(time.Duration(hour)*time.Hour), hourPV, hourUV, hourUV/3, hourVisits); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) addDimension(day time.Time, name, key, label string) {
	if strings.TrimSpace(key) == "" || strings.TrimSpace(label) == "" {
		return
	}
	s.dimension[dimensionKey{name: name, key: key, label: label}]++
}

func (s *seeder) dimensionValue(day time.Time, name, key string) int {
	total := 0
	for item, value := range s.dimension {
		if item.name == "page" {
			total += value
		}
	}
	if name == "visitor_type" {
		if key == "old" {
			return maxInt(1, total*2/5)
		}
		return maxInt(1, total*3/5)
	}
	for item, value := range s.dimension {
		if item.name == name && item.key == key {
			return value
		}
	}
	return 1
}

func (s *seeder) writeDimensions(day time.Time) error {
	for item, pv := range s.dimension {
		key := item.key
		label := item.label
		if item.name == "page" || item.name == "host" || item.name == "source_domain" || item.name == "source_path" {
			key = absoluteDemoURL(item.key, s.host, item.name)
			if item.name == "host" || item.name == "source_domain" {
				label = key
			} else if item.name == "page" {
				label = item.label
				if label == "" || label == item.key {
					label = key
				}
			}
		}
		if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			s.siteID, day.Format("2006-01-02"), item.name, key, label,
			pv, maxInt(1, pv*3/5), maxInt(1, pv/3), maxInt(1, pv/2)); err != nil {
			return err
		}
	}
	for _, visitorType := range []string{"new", "old"} {
		pv := s.dimensionValue(day, "visitor_type", visitorType)
		if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			s.siteID, day.Format("2006-01-02"), "visitor_type", visitorType, visitorType,
			pv, maxInt(1, pv*3/5), maxInt(1, pv/3), maxInt(1, pv/2)); err != nil {
			return err
		}
	}
	return nil
}

func absoluteDemoURL(value, host, dimension string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := url.Parse(value); err == nil && parsed.IsAbs() && parsed.Host != "" {
		if dimension == "host" {
			return parsed.Scheme + "://" + parsed.Host
		}
		if dimension == "source_domain" {
			return parsed.Scheme + "://" + parsed.Host
		}
		return parsed.String()
	}
	host = strings.TrimSpace(host)
	if host == "" {
		host = "demo.gostat.local"
	}
	scheme := "https://"
	if dimension == "host" || dimension == "source_domain" {
		return scheme + strings.Trim(value, "/")
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	return scheme + strings.Trim(host, "/") + value
}

func demoIPAddress(siteID int64, index int) string {
	value := int(siteID)*31 + index
	return fmt.Sprintf("%d.%d.%d.%d", 58+value%80, 16+value%100, 32+value%180, 1+value%220)
}

func (s *seeder) writeFirstSeen(firstSeen map[string]time.Time) error {
	for visitor, at := range firstSeen {
		if _, err := s.tx.ExecContext(s.ctx, `INSERT INTO visitor_first_seen
			(site_id,visitor_key,first_valid_at,first_bucket,version) VALUES(?,?,?,?,1)
			ON DUPLICATE KEY UPDATE visitor_key=VALUES(visitor_key)`,
			s.siteID, visitor, at, at.UTC().Format("2006-01-02")); err != nil {
			return err
		}
	}
	return nil
}

func clearSiteData(ctx context.Context, tx *sql.Tx, siteID int64) error {
	tables := []string{
		"page_leave_events", "visitor_first_seen", "ip_sketches", "daily_metrics", "hourly_metrics",
		"dimension_daily", "event_facts", "conversion_facts", "click_facts", "ip_dimensions", "page_views", "sessions",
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
	result.SiteID = siteID
	if err := db.QueryRowContext(ctx, `SELECT name FROM sites WHERE id=? AND deleted_at IS NULL`, siteID).Scan(&result.SiteName); err != nil {
		return Result{}, err
	}
	err := db.QueryRowContext(ctx, `SELECT MIN(started_at),MAX(last_seen_at),COUNT(*),COALESCE(SUM(page_views),0)
		FROM sessions WHERE site_id=? AND is_robot=0`, siteID).Scan(&result.StartedAt, &result.EndedAt, &result.Sessions, &result.PageViews)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	return result, err
}

func (s *seeder) profileTime(day time.Time, index, total int) time.Time {
	progress := (float64(index) + 0.5) / float64(maxInt(1, total))
	// Two traffic peaks and a quieter overnight period make hourly charts useful.
	hour := 6*float64(time.Hour)/float64(time.Hour) + 14*progress + 2.5*math.Sin(progress*math.Pi*4)
	hour = math.Max(0, math.Min(23.95, hour))
	minute := float64((s.intn(60) + index*7) % 60)
	local := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, locFor(s.timezone))
	local = local.Add(time.Duration(hour*float64(time.Hour)) + time.Duration(minute*float64(time.Minute)))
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

func siteDay(at time.Time, timezone string) string {
	return at.In(locFor(timezone)).Format("2006-01-02")
}

func siteHour(at time.Time, timezone string) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), 0, 0, 0, time.UTC)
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
	if strings.Contains(host, "baidu.com") {
		return "百度"
	}
	if strings.Contains(host, "google.com") {
		return "Google"
	}
	return ""
}

func sourceTypeLabel(value string) string {
	switch value {
	case "search":
		return "搜索引擎"
	case "external":
		return "外部链接"
	case "internal":
		return "站内跳转"
	case "direct":
		return "直接访问"
	default:
		return "未知"
	}
}

func deviceLabel(value string) string {
	switch value {
	case "desktop":
		return "计算机"
	case "mobile":
		return "移动设备"
	case "tablet":
		return "平板设备"
	default:
		return value
	}
}

func regionLabel(country, region string) string {
	if country == "" {
		return region
	}
	if region == "" {
		return country
	}
	return country + " / " + region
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

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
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
