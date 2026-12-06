package ingest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gostat/internal/domain"
)

type Processor struct {
	HMACSecret []byte
}

var safeToken = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

func (p Processor) Normalize(ev domain.Event, site domain.Site) (domain.Event, error) {
	ev.SiteID = site.ID
	ev.SiteTimezone = site.Timezone
	ev.ReceivedAt = time.Now().UTC()
	ev.IsRobot = isRobot(ev.UserAgent)
	if ev.EventName != "page_view" && ev.EventName != "page_leave" && ev.EventName != "custom_event" && ev.EventName != "conversion" && ev.EventName != "click" {
		return ev, fmt.Errorf("unsupported event_name")
	}
	if len(ev.EventKey) > 120 || len(ev.TargetSelector) > 512 || len(ev.EventProperties) > 4096 {
		return ev, fmt.Errorf("event metadata exceeds limits")
	}
	if ev.EventName == "custom_event" && ev.EventKey == "" {
		return ev, fmt.Errorf("event_key is required")
	}
	if ev.EventName == "click" {
		if ev.ClickXPercent < 0 || ev.ClickXPercent > 100 || ev.ClickYPercent < 0 || ev.ClickYPercent > 100 {
			return ev, fmt.Errorf("invalid click coordinates")
		}
		if ev.ViewportWidth < 1 || ev.ViewportHeight < 1 {
			return ev, fmt.Errorf("invalid viewport")
		}
	}
	if !safeToken.MatchString(ev.EventID) || !safeToken.MatchString(ev.PageViewID) {
		return ev, fmt.Errorf("invalid event identifiers")
	}
	if !safeToken.MatchString(ev.VisitorID) || !safeToken.MatchString(ev.SessionID) {
		return ev, fmt.Errorf("invalid visitor identifiers")
	}
	if ev.IsRobot {
		ev.VisitorID = robotIdentityKey(site.ID, "visitor", ev.VisitorID)
		ev.SessionID = robotIdentityKey(site.ID, "session", ev.SessionID)
	}
	if ev.ClientTime.IsZero() || ev.ClientTime.After(ev.ReceivedAt.Add(5*time.Minute)) {
		ev.ClientTime = ev.ReceivedAt
	}
	if len(ev.URL) > 4096 || len(ev.Path) > 2048 || len(ev.Title) > 512 || ev.DurationMS < 0 || ev.ScrollDepth < 0 || ev.ScrollDepth > 100 {
		return ev, fmt.Errorf("event fields exceed limits")
	}
	normalized, pathURL, host, err := cleanURL(ev.URL, ev.Path, ev.Host)
	if err != nil {
		return ev, err
	}
	ev.URL, ev.Path, ev.Host = normalized, pathURL, host
	ev.Referrer = cleanReferrer(ev.Referrer)
	if len(ev.Path) > 2048 || len(ev.Host) > 255 || len(ev.Referrer) > 2048 {
		return ev, fmt.Errorf("normalized URL exceeds limits")
	}
	if addr, err := netip.ParseAddr(strings.TrimSpace(ev.IP)); err == nil {
		if addr.Is4In6() {
			addr = addr.Unmap()
		}
		ev.IP = addr.String()
	}
	ev.IPVersion = ipVersion(ev.IP)
	if ev.IsRobot {
		ev.IPHash = fingerprint(p.HMACSecret, site.ID, "robot|"+ev.IP)
	} else {
		ev.IPHash = fingerprint(p.HMACSecret, site.ID, ev.IP)
	}
	sourceType, sourceDomain, sourcePath := classifySource(ev.Referrer, ev.Host)
	if sourcePath != "" {
		sourcePath = stripURLQuery(sourcePath)
	}
	ev.SourceType, ev.SourceDomain, ev.SourcePath = sourceType, sourceDomain, sourcePath
	ev.SearchEngine, ev.SearchKeyword = searchDetails(ev.Referrer)
	ev.SearchKeyword = truncateRunes(ev.SearchKeyword, 255)
	ev.Device, ev.OS, ev.Browser = classifyUA(ev.UserAgent)
	if ev.IsRobot {
		ev.Browser = classifyRobot(ev.UserAgent)
	}
	if ev.Screen != "" {
		ev.Screen = truncateRunes(strings.TrimSpace(ev.Screen), 32)
	}
	if ev.Language != "" {
		ev.Language = truncateRunes(strings.TrimSpace(ev.Language), 64)
	}
	return ev, nil
}

func (p Processor) AttachGeo(ev domain.Event, info GeoInfo) domain.Event {
	ev.GeoCountry = info.Country
	ev.GeoRegion = info.Region
	ev.GeoCity = info.City
	ev.GeoDistrict = info.District
	ev.GeoISP = info.ISP
	ev.GeoStatus = info.Status
	return ev
}

type GeoInfo struct {
	Country  string
	Region   string
	City     string
	District string
	ISP      string
	Status   string
}

func fingerprint(secret []byte, siteID int64, rawIP string) string {
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "%d|%s", siteID, rawIP)
	return hex.EncodeToString(mac.Sum(nil))
}

func robotIdentityKey(siteID int64, kind, value string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("robot|%d|%s|%s", siteID, kind, value)))
	return "robot-" + hex.EncodeToString(sum[:])[:58]
}

func ipVersion(raw string) int {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	if addr.Is4In6() {
		return 4
	}
	if addr.Is4() {
		return 4
	}
	return 6
}

func cleanURL(rawURL, path, host string) (string, string, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Host == "" && strings.TrimSpace(host) == "") {
		return "", "", "", fmt.Errorf("invalid event URL")
	}
	if u.Host == "" {
		scheme := u.Scheme
		if scheme == "" || scheme == "about" {
			scheme = "https"
		}
		fallback, err := url.Parse(scheme + "://" + strings.TrimSpace(host))
		if err != nil || fallback.Path != "" || fallback.User != nil || fallback.RawQuery != "" || fallback.Fragment != "" {
			return "", "", "", fmt.Errorf("invalid event host")
		}
		u = fallback
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", "", "", fmt.Errorf("invalid event URL")
	}
	u.User = nil
	u.Fragment = ""
	u.RawQuery = redactQuery(u.RawQuery)
	if path == "" {
		path = u.EscapedPath()
	}
	if path == "" {
		path = "/"
	}
	host = strings.ToLower(u.Hostname())
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	pathURL, err := absolutePathURL(path, u.Scheme, u.Host)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid event URL: %w", err)
	}
	return u.String(), pathURL, strings.ToLower(host), nil
}

func absolutePathURL(path, scheme, host string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = "/"
	}
	if parsed, err := url.Parse(path); err == nil && parsed.IsAbs() && parsed.Host != "" {
		parsed.Fragment = ""
		parsed.RawQuery = redactQuery(parsed.RawQuery)
		return parsed.String(), nil
	}
	if scheme == "" {
		scheme = "https"
	}
	if host == "" {
		return "", fmt.Errorf("host is required")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	parsed, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	return (&url.URL{
		Scheme:  scheme,
		Host:    strings.ToLower(host),
		Path:    parsed.Path,
		RawPath: parsed.RawPath,
	}).String(), nil
}

func cleanReferrer(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || len(u.Hostname()) > 255 {
		return ""
	}
	u.User = nil
	u.Fragment = ""
	u.RawQuery = redactQuery(u.RawQuery)
	return u.String()
}

func stripURLQuery(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func redactQuery(raw string) string {
	if raw == "" {
		return ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	safe := url.Values{}
	for key, vals := range values {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "session") || strings.Contains(lower, "email") || strings.Contains(lower, "phone") {
			continue
		}
		safe[key] = vals
	}
	return safe.Encode()
}

func classifySource(referrer, host string) (string, string, string) {
	if referrer == "" {
		return "direct", "", ""
	}
	u, err := url.Parse(referrer)
	if err != nil || u.Hostname() == "" {
		return "unknown", "", ""
	}
	domain := strings.ToLower(u.Hostname())
	if domain == strings.ToLower(host) {
		return "internal", domain, u.String()
	}
	search := map[string]string{
		"baidu.com":  "百度",
		"google.com": "Google",
		"bing.com":   "Bing",
		"sogou.com":  "搜狗",
		"so.com":     "360搜索",
	}
	for suffix := range search {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			return "search", domain, u.String()
		}
	}
	return "external", domain, u.String()
}

func classifyUA(ua string) (string, string, string) {
	lower := strings.ToLower(ua)
	device := "desktop"
	if strings.Contains(lower, "mobile") || strings.Contains(lower, "iphone") || strings.Contains(lower, "android") {
		device = "mobile"
	} else if strings.Contains(lower, "tablet") || strings.Contains(lower, "ipad") {
		device = "tablet"
	}
	os, browser := "unknown", "unknown"
	switch {
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"):
		os = "iOS"
	case strings.Contains(lower, "android"):
		os = "Android"
	case strings.Contains(lower, "windows"):
		os = "Windows"
	case strings.Contains(lower, "mac os"):
		os = "macOS"
	case strings.Contains(lower, "linux"), strings.Contains(lower, "x11"):
		os = "Linux"
	}
	switch {
	case strings.Contains(lower, "edg/"):
		browser = "Edge"
	case strings.Contains(lower, "chrome/"):
		browser = "Chrome"
	case strings.Contains(lower, "safari/") && !strings.Contains(lower, "chrome/"):
		browser = "Safari"
	case strings.Contains(lower, "firefox/"):
		browser = "Firefox"
	}
	return device, os, browser
}

func isRobot(ua string) bool {
	lower := strings.ToLower(ua)
	for _, token := range []string{
		"bot", "spider", "crawler", "slurp", "bingpreview",
		"google-inspectiontool", "baiduspider", "sogou web spider",
		"yandex", "bytespider", "petalbot",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func classifyRobot(ua string) string {
	lower := strings.ToLower(ua)
	robots := []struct {
		name  string
		terms []string
	}{
		{name: "百度蜘蛛", terms: []string{"baiduspider"}},
		{name: "Googlebot", terms: []string{"googlebot", "google-inspectiontool"}},
		{name: "Bingbot", terms: []string{"bingbot", "bingpreview"}},
		{name: "搜狗蜘蛛", terms: []string{"sogou web spider", "sogou spider"}},
		{name: "360蜘蛛", terms: []string{"360spider", "haosouspider"}},
		{name: "YandexBot", terms: []string{"yandex"}},
		{name: "Bytespider", terms: []string{"bytespider"}},
		{name: "PetalBot", terms: []string{"petalbot"}},
		{name: "Yahoo Slurp", terms: []string{"slurp"}},
	}
	for _, robot := range robots {
		for _, term := range robot.terms {
			if strings.Contains(lower, term) {
				return robot.name
			}
		}
	}
	return "其他蜘蛛/爬虫"
}

func searchDetails(referrer string) (string, string) {
	if referrer == "" {
		return "", ""
	}
	u, err := url.Parse(referrer)
	if err != nil {
		return "", ""
	}
	host := strings.ToLower(u.Hostname())
	engine := ""
	queryKeys := []string{"q", "wd", "word", "query"}
	switch {
	case host == "baidu.com" || strings.HasSuffix(host, ".baidu.com"):
		engine = "百度"
		queryKeys = []string{"wd"}
	case host == "google.com" || strings.HasSuffix(host, ".google.com"):
		engine = "Google"
		queryKeys = []string{"q"}
	case host == "bing.com" || strings.HasSuffix(host, ".bing.com"):
		engine = "Bing"
		queryKeys = []string{"q"}
	case host == "sogou.com" || strings.HasSuffix(host, ".sogou.com"):
		engine = "搜狗"
		queryKeys = []string{"query", "q"}
	case host == "so.com" || strings.HasSuffix(host, ".so.com"):
		engine = "360搜索"
		queryKeys = []string{"q"}
	default:
		return "", ""
	}
	values := u.Query()
	for _, key := range queryKeys {
		if keyword := strings.TrimSpace(values.Get(key)); keyword != "" {
			return engine, truncateRunes(keyword, 255)
		}
	}
	return engine, ""
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
