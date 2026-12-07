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

type userAgentClassification struct {
	Device  string
	OS      string
	Browser string
	Robot   string
}

type robotRule struct {
	name  string
	terms []string
}

var robotRules = []robotRule{
	{name: "百度蜘蛛", terms: []string{"baiduspider"}},
	{name: "Googlebot", terms: []string{"googlebot", "google-inspectiontool", "adsbot-google", "mediapartners-google", "googleother", "google-extended"}},
	{name: "Bingbot", terms: []string{"bingbot", "bingpreview", "adidxbot", "msnbot"}},
	{name: "搜狗蜘蛛", terms: []string{"sogou web spider", "sogou spider", "sogou news spider"}},
	{name: "360蜘蛛", terms: []string{"360spider", "haosouspider"}},
	{name: "YandexBot", terms: []string{"yandexbot", "yandeximages", "yandex.com/bots"}},
	{name: "Bytespider", terms: []string{"bytespider"}},
	{name: "PetalBot", terms: []string{"petalbot"}},
	{name: "神马蜘蛛", terms: []string{"yisouspider", "shenmaspider"}},
	{name: "Applebot", terms: []string{"applebot"}},
	{name: "DuckDuckBot", terms: []string{"duckduckbot"}},
	{name: "Yahoo Slurp", terms: []string{"slurp"}},
	{name: "OpenAI 爬虫", terms: []string{"gptbot", "chatgpt-user", "oai-searchbot"}},
	{name: "ClaudeBot", terms: []string{"claudebot", "anthropic-ai"}},
	{name: "PerplexityBot", terms: []string{"perplexitybot"}},
	{name: "Common Crawl", terms: []string{"ccbot"}},
	{name: "Amazonbot", terms: []string{"amazonbot"}},
	{name: "Meta 预览", terms: []string{"facebookexternalhit", "facebookcatalog", "meta-externalagent", "meta-externalfetcher"}},
	{name: "Twitterbot", terms: []string{"twitterbot"}},
	{name: "LinkedInBot", terms: []string{"linkedinbot"}},
	{name: "TelegramBot", terms: []string{"telegrambot"}},
	{name: "Discordbot", terms: []string{"discordbot"}},
	{name: "Slackbot", terms: []string{"slackbot"}},
	{name: "Pinterestbot", terms: []string{"pinterestbot"}},
	{name: "AhrefsBot", terms: []string{"ahrefsbot"}},
	{name: "SemrushBot", terms: []string{"semrushbot"}},
	{name: "MJ12bot", terms: []string{"mj12bot"}},
	{name: "DotBot", terms: []string{"dotbot"}},
	{name: "监控机器人", terms: []string{"uptimerobot", "pingdom", "statuscake", "site24x7", "better uptime", "betterstack"}},
	{name: "无头浏览器", terms: []string{"headlesschrome", "headless firefox", "phantomjs"}},
}

var genericRobotTerms = []string{"spider", "crawler", "scrapy"}

var (
	genericRobotProduct = regexp.MustCompile(`(^|[^a-z0-9])[a-z0-9._-]*bot/`)
	genericRobotURL     = regexp.MustCompile(`(^|[^a-z0-9])[a-z0-9._-]*bot[ ;+]+https?://`)
)

func (p Processor) Normalize(ev domain.Event, site domain.Site) (domain.Event, error) {
	ev.SiteID = site.ID
	ev.AnalyticsEpoch = site.AnalyticsEpoch
	ev.SiteTimezone = site.Timezone
	ev.ReceivedAt = time.Now().UTC()
	if ev.EventName != "page_view" && ev.EventName != "page_leave" {
		return ev, fmt.Errorf("unsupported event_name")
	}
	if !safeToken.MatchString(ev.EventID) || !safeToken.MatchString(ev.PageViewID) {
		return ev, fmt.Errorf("invalid event identifiers")
	}
	if !safeToken.MatchString(ev.VisitorID) || !safeToken.MatchString(ev.SessionID) {
		return ev, fmt.Errorf("invalid visitor identifiers")
	}
	agent := classifyUserAgent(ev.UserAgent)
	ev.IsRobot = agent.Robot != ""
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
	ev.Device, ev.OS, ev.Browser = agent.Device, agent.OS, agent.Browser
	if ev.IsRobot {
		ev.Browser = agent.Robot
	}
	if ev.Screen != "" {
		ev.Screen = truncateRunes(strings.TrimSpace(ev.Screen), 32)
	}
	ev.UserAgent = cleanUserAgent(ev.UserAgent)
	if ev.Language != "" {
		ev.Language = truncateRunes(strings.TrimSpace(ev.Language), 64)
	}
	return ev, nil
}

func cleanUserAgent(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if r >= 0x20 && r != 0x7f {
			return r
		}
		return -1
	}, value)
	return truncateRunes(value, 2048)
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

func classifyUserAgent(ua string) userAgentClassification {
	lower := strings.ToLower(strings.TrimSpace(ua))
	result := userAgentClassification{
		Device: classifyDevice(lower), OS: classifyOS(lower), Browser: classifyBrowser(lower),
	}
	if robot, ok := detectRobot(lower); ok {
		result.Robot = robot
	}
	return result
}

func classifyDevice(lower string) string {
	switch {
	case containsAny(lower, "watchos", "apple watch", "wear os", "smartwatch"):
		return "other"
	case containsAny(lower, "smart-tv", "smarttv", "hbbtv", "appletv", "googletv", "android tv", "roku", "crkey", "bravia", "viera", "web0s"):
		return "other"
	case containsAny(lower, "playstation", "xbox", "nintendo"):
		return "other"
	case containsAny(lower, "ipad", "tablet", "kindle", "silk/", "playbook", "xoom", "sm-t", "nexus 7", "nexus 9", "mediapad", "lenovo tab"):
		return "tablet"
	case strings.Contains(lower, "macintosh") && strings.Contains(lower, "mobile"):
		return "tablet"
	case containsAny(lower, "iphone", "ipod", "windows phone", "iemobile", "blackberry", "bb10", "opera mini", "opera mobi", "mobile"):
		return "mobile"
	case strings.Contains(lower, "android"):
		return "tablet"
	case containsAny(lower, "windows", "macintosh", "mac os x", "mac_powerpc", "linux", "x11", "cros", "freebsd"):
		return "desktop"
	default:
		return "other"
	}
}

func classifyOS(lower string) string {
	switch {
	case containsAny(lower, "windows phone", "windows mobile"):
		return "Windows Phone"
	case containsAny(lower, "harmonyos", "openharmony"):
		return "HarmonyOS"
	case containsAny(lower, "watchos", "apple watch"):
		return "watchOS"
	case containsAny(lower, "appletv", "tvos"):
		return "tvOS"
	case strings.Contains(lower, "ipad"):
		return "iPadOS"
	case strings.Contains(lower, "macintosh") && strings.Contains(lower, "mobile"):
		return "iPadOS"
	case containsAny(lower, "iphone", "ipod"):
		return "iOS"
	case strings.Contains(lower, "android"):
		return "Android"
	case strings.Contains(lower, "cros"):
		return "ChromeOS"
	case strings.Contains(lower, "playstation"):
		return "PlayStation"
	case strings.Contains(lower, "xbox"):
		return "Xbox"
	case strings.Contains(lower, "nintendo"):
		return "Nintendo"
	case strings.Contains(lower, "windows"):
		return "Windows"
	case containsAny(lower, "mac os x", "macintosh", "mac_powerpc"):
		return "macOS"
	case strings.Contains(lower, "ubuntu"):
		return "Ubuntu"
	case strings.Contains(lower, "fedora"):
		return "Fedora"
	case strings.Contains(lower, "debian"):
		return "Debian"
	case strings.Contains(lower, "freebsd"):
		return "FreeBSD"
	case strings.Contains(lower, "kaios"):
		return "KaiOS"
	case strings.Contains(lower, "tizen"):
		return "Tizen"
	case containsAny(lower, "web0s", "webos"):
		return "webOS"
	case containsAny(lower, "linux", "x11"):
		return "Linux"
	default:
		return "unknown"
	}
}

func classifyBrowser(lower string) string {
	switch {
	case strings.Contains(lower, "micromessenger"):
		return "微信"
	case strings.Contains(lower, "alipayclient"):
		return "支付宝"
	case containsAny(lower, "aweme", "douyin"):
		return "抖音"
	case strings.Contains(lower, "weibo"):
		return "微博"
	case strings.Contains(lower, "baiduboxapp"):
		return "百度 App"
	case containsAny(lower, "mqqbrowser", "qqbrowser"):
		return "QQ 浏览器"
	case strings.Contains(lower, "ucbrowser"):
		return "UC 浏览器"
	case containsAny(lower, "; wv", ";wv", "webview"):
		return "WebView"
	case strings.Contains(lower, "quark"):
		return "夸克"
	case containsAny(lower, "bidubrowser", "baidubrowser"):
		return "百度浏览器"
	case containsAny(lower, "sogoumobilebrowser", "metasr", "sogouexplorer"):
		return "搜狗浏览器"
	case containsAny(lower, "360se", "360ee", "qihoobrowser", "haosoubro"):
		return "360 浏览器"
	case strings.Contains(lower, "maxthon"):
		return "Maxthon"
	case strings.Contains(lower, "samsungbrowser"):
		return "Samsung Internet"
	case strings.Contains(lower, "miuibrowser"):
		return "小米浏览器"
	case strings.Contains(lower, "huaweibrowser"):
		return "华为浏览器"
	case strings.Contains(lower, "vivobrowser"):
		return "vivo 浏览器"
	case containsAny(lower, "heytapbrowser", "oppobrowser"):
		return "OPPO 浏览器"
	case strings.Contains(lower, "yabrowser"):
		return "Yandex Browser"
	case strings.Contains(lower, "duckduckgo"):
		return "DuckDuckGo"
	case containsAny(lower, "edg/", "edga/", "edgios/", "edge/"):
		return "Edge"
	case strings.Contains(lower, "opr/") || strings.Contains(lower, "opera"):
		return "Opera"
	case containsAny(lower, "fxios/", "firefox/"):
		return "Firefox"
	case containsAny(lower, "msie ", "trident/"):
		return "Internet Explorer"
	case strings.Contains(lower, "vivaldi/"):
		return "Vivaldi"
	case containsAny(lower, "crios/", "chrome/", "chromium/", "headlesschrome/"):
		return "Chrome"
	case containsAny(lower, "iphone", "ipad", "ipod") && strings.Contains(lower, "applewebkit") && !strings.Contains(lower, "version/"):
		return "WebView"
	case strings.Contains(lower, "safari/"):
		return "Safari"
	default:
		return "unknown"
	}
}

// detectRobot 接收已转为小写的 UA，避免采集热路径重复转换。
func detectRobot(lower string) (string, bool) {
	for _, rule := range robotRules {
		for _, term := range rule.terms {
			if strings.Contains(lower, term) {
				return rule.name, true
			}
		}
	}
	if containsAny(lower, genericRobotTerms...) || genericRobotProduct.MatchString(lower) || genericRobotURL.MatchString(lower) {
		return "其他蜘蛛/爬虫", true
	}
	return "", false
}

func containsAny(value string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(value, term) {
			return true
		}
	}
	return false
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
