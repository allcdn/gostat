package ingest

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
)

func TestNormalizeRedactsSensitiveQueryAndExtractsSearch(t *testing.T) {
	p := Processor{HMACSecret: []byte("01234567890123456789012345678901")}
	site := domain.Site{ID: 7, Timezone: "Asia/Shanghai"}
	ev, err := p.Normalize(domain.Event{
		EventID: "event-1", PageViewID: "view-1", VisitorID: "visitor-1", SessionID: "session-1",
		EventName: "page_view", URL: "https://example.com/a?token=secret&ok=1",
		Path: "/a", Host: "example.com", Referrer: "https://www.baidu.com/s?wd=gostat",
		IP: "114.114.114.114", ClientTime: time.Now().UTC(),
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/126.0.0.0 Safari/537.36",
	}, site)
	if err != nil {
		t.Fatal(err)
	}
	if ev.SourceType != "search" || ev.SourceDomain != "www.baidu.com" || ev.SearchEngine != "百度" || ev.SearchKeyword != "gostat" {
		t.Fatalf("unexpected source: %+v", ev)
	}
	if ev.Path != "https://example.com/a" || ev.IPHash == "" || ev.IPVersion != 4 {
		t.Fatalf("missing normalized fields: %+v", ev)
	}
	if ev.IP != "114.114.114.114" {
		t.Fatalf("normalized IP = %q", ev.IP)
	}
	if got := ev.IngestMessage()["ip_address"]; got != "114.114.114.114" {
		t.Fatalf("stream ip_address = %#v", got)
	}
	if got := ev.IngestMessage()["user_agent"]; got != ev.UserAgent || got == "" {
		t.Fatalf("stream user_agent = %#v", got)
	}
}

func TestCleanUserAgentRemovesControlsAndBoundsLength(t *testing.T) {
	if got, want := cleanUserAgent("  Mozilla/5.0\tChrome/126\x00  "), "Mozilla/5.0Chrome/126"; got != want {
		t.Fatalf("cleanUserAgent control characters = %q, want %q", got, want)
	}
	value := strings.Repeat("界", 2050)
	if got := cleanUserAgent(value); len([]rune(got)) != 2048 {
		t.Fatalf("cleanUserAgent length = %d, want 2048", len([]rune(got)))
	}
}

func TestNormalizeUnmapsIPv4MappedAddress(t *testing.T) {
	p := Processor{HMACSecret: []byte("01234567890123456789012345678901")}
	ev, err := p.Normalize(domain.Event{
		EventID: "event-4", PageViewID: "view-4", VisitorID: "visitor-4", SessionID: "session-4",
		EventName: "page_view", URL: "https://example.com/a", Path: "/a", Host: "example.com",
		IP: "::ffff:203.0.113.10", ClientTime: time.Now().UTC(),
	}, domain.Site{ID: 7, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := netip.ParseAddr(ev.IP); err != nil || ev.IP != "203.0.113.10" {
		t.Fatalf("normalized mapped IP = %q", ev.IP)
	}
}

func TestClassifySource(t *testing.T) {
	tests := []struct {
		referrer string
		host     string
		want     string
	}{
		{"", "example.com", "direct"},
		{"https://example.com/a", "example.com", "internal"},
		{"https://news.example.org/a", "example.com", "external"},
		{"https://www.google.com/search?q=gostat", "example.com", "search"},
	}
	for _, test := range tests {
		got := classifySource(test.referrer, test.host).kind
		if got != test.want {
			t.Errorf("classifySource(%q) = %q, want %q", test.referrer, got, test.want)
		}
	}
}

func TestNormalizeAboutBlankWithTrackerHost(t *testing.T) {
	p := Processor{HMACSecret: []byte("01234567890123456789012345678901")}
	ev, err := p.Normalize(domain.Event{
		EventID: "event-2", PageViewID: "view-2", VisitorID: "visitor-2", SessionID: "session-2",
		EventName: "page_view", URL: "about:blank", Path: "/integration-test", Host: "example.test",
		ClientTime: time.Now().UTC(),
	}, domain.Site{ID: 7, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.Host != "example.test" || !strings.HasPrefix(ev.URL, "https://example.test") {
		t.Fatalf("unexpected normalized URL: host=%q url=%q", ev.Host, ev.URL)
	}
	if ev.Path != "https://example.test/integration-test" {
		t.Fatalf("path = %q, want absolute URL", ev.Path)
	}
}

func TestClassifySourceReturnsAbsoluteURL(t *testing.T) {
	source := classifySource("https://www.baidu.com/s?wd=gostat", "example.com")
	if source.page != "https://www.baidu.com/s" || source.term != "gostat" {
		t.Fatalf("source = %+v, want absolute URL and separate keyword", source)
	}
}

func TestNormalizeCampaignSearchFallback(t *testing.T) {
	ev, err := (Processor{}).Normalize(domain.Event{
		EventID: "campaign-event", PageViewID: "campaign-view", VisitorID: "visitor-campaign", SessionID: "session-campaign",
		EventName: "page_view", URL: "https://site.example.test/landing?utm_source=baidu&utm_term=%E6%90%9C%E7%B4%A2",
	}, domain.Site{ID: 1, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.SourceType != "search" || ev.SourceDomain != "baidu.com" || ev.SearchEngine != "百度" || ev.SearchKeyword != "搜索" {
		t.Fatalf("campaign source = %#v", ev)
	}
}

func TestNormalizeVisitorCreatedClampsFutureValue(t *testing.T) {
	future := time.Now().UTC().Add(time.Hour)
	ev, err := (Processor{}).Normalize(domain.Event{
		EventID: "visitor-time-event", PageViewID: "visitor-time-view", VisitorID: "visitor-time", SessionID: "session-time",
		EventName: "page_view", URL: "https://example.com/", VisitorCreated: future,
	}, domain.Site{ID: 1, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if !ev.VisitorCreated.IsZero() {
		t.Fatalf("future visitor_created_at was accepted: %s", ev.VisitorCreated)
	}
}

func TestNormalizeSourcePathDropsQueryButKeepsAbsoluteURL(t *testing.T) {
	p := Processor{HMACSecret: []byte("01234567890123456789012345678901")}
	ev, err := p.Normalize(domain.Event{
		EventID: "event-3", PageViewID: "view-3", VisitorID: "visitor-3", SessionID: "session-3",
		EventName: "page_view", URL: "https://example.com/a", Path: "/a", Host: "example.com",
		Referrer: "https://www.baidu.com/s?wd=gostat&ok=1", ClientTime: time.Now().UTC(),
	}, domain.Site{ID: 7, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.SourcePath != "https://www.baidu.com/s" {
		t.Fatalf("source path = %q, want absolute URL without query", ev.SourcePath)
	}
}

func TestClassifyRegularChromeIsNotRobot(t *testing.T) {
	if classifyUserAgent("Mozilla/5.0 Chrome/120.0 Safari/537.36").Robot != "" {
		t.Fatal("regular Chrome must not be classified as robot")
	}
}

func TestNormalizeKeepsCubotAsHumanTraffic(t *testing.T) {
	processor := Processor{HMACSecret: []byte("01234567890123456789012345678901")}
	event, err := processor.Normalize(domain.Event{
		EventID: "cubot-event", PageViewID: "cubot-view", VisitorID: "cubot-visitor", SessionID: "cubot-session",
		EventName: "page_view", URL: "https://example.com/article", Path: "/article", Host: "example.com",
		UserAgent: "Mozilla/5.0 (Linux; Android 9; CUBOT X19) AppleWebKit/537.36 Chrome/120.0.0.0 Mobile Safari/537.36",
		IP:        "114.114.114.114",
	}, domain.Site{ID: 7, Timezone: "Asia/Shanghai"})
	if err != nil {
		t.Fatal(err)
	}
	if event.IsRobot || event.Device != "mobile" || event.OS != "Android" || event.Browser != "Chrome" {
		t.Fatalf("CUBOT classification = %+v", event)
	}
}

func TestRobotIdentityIsNamespaced(t *testing.T) {
	if got := robotIdentityKey(7, "visitor", "same-id"); got != robotIdentityKey(7, "visitor", "same-id") {
		t.Fatal("robot visitor identity must be deterministic")
	}
	if robotIdentityKey(7, "visitor", "same-id") == robotIdentityKey(7, "visitor", "another-id") {
		t.Fatal("different robot visitor IDs must not collide")
	}
	if robotIdentityKey(7, "visitor", "same-id") == robotIdentityKey(8, "visitor", "same-id") {
		t.Fatal("robot identities must be site isolated")
	}
}

func TestRobotClassificationUsesSearchCrawlerName(t *testing.T) {
	tests := map[string]string{
		"Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)": "百度蜘蛛",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)":            "Googlebot",
		"Mozilla/5.0 (compatible; GPTBot/1.0; +https://openai.com/gptbot)":                    "OpenAI 爬虫",
		"Mozilla/5.0 (compatible; AcmeBot/1.0; +https://example.com/bot)":                     "其他蜘蛛/爬虫",
	}
	for ua, want := range tests {
		if got := classifyUserAgent(ua).Robot; got != want {
			t.Fatalf("classifyUserAgent(%q).Robot = %q, want %q", ua, got, want)
		}
	}
}

func TestRobotClassificationCoversCommonCrawlers(t *testing.T) {
	tests := map[string]string{
		"Mozilla/5.0 (compatible; Googlebot-Image/1.0; +http://www.google.com/bot.html)":                  "Googlebot",
		"Mozilla/5.0 (compatible; Bingbot/2.0; +http://www.bing.com/bingbot.htm)":                         "Bingbot",
		"Sogou Pic Spider/3.0(+http://www.sogou.com/docs/help/webmasters.htm#07)":                         "搜狗蜘蛛",
		"Mozilla/5.0 (compatible; YandexImages/3.0; +http://yandex.com/bots)":                             "YandexBot",
		"Mozilla/5.0 (compatible; Yeti/1.1; +http://naver.me/bot)":                                        "Naver Yeti",
		"Mozilla/5.0 (compatible; GPTBot/1.2; +https://openai.com/bot)":                                   "OpenAI 爬虫",
		"Mozilla/5.0 (compatible; Claude-User/1.0; +https://www.anthropic.com/bot)":                       "ClaudeBot",
		"Mozilla/5.0 (compatible; Perplexity-User/1.0; +https://perplexity.ai/perplexity-user)":           "PerplexityBot",
		"Mozilla/5.0 (compatible; cohere-training-data-crawler/1.0; +https://cohere.com)":                 "Cohere AI",
		"Mozilla/5.0 (compatible; DataForSeoBot/1.0; +https://dataforseo.com)":                            "DataForSeoBot",
		"Mozilla/5.0 (compatible; BLEXBot/1.0; +http://webmeup.com/crawler.html)":                         "BLEXBot",
		"Mozilla/5.0 (compatible; Screaming Frog SEO Spider/21.0)":                                        "Screaming Frog",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120.0 Safari/537.36 Chrome-Lighthouse": "Lighthouse",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 HeadlessChrome/120.0 Safari/537.36":           "无头浏览器",
		"Mozilla/5.0 (compatible; RedditBot/1.0; +https://www.reddit.com/robot)":                          "RedditBot",
		"Mozilla/5.0 (compatible; ImagesiftBot; +https://imagesift.com)":                                  "ImagesiftBot",
		"Mozilla/5.0 (compatible; FooSpider/1.0)":                                                         "其他蜘蛛/爬虫",
		"Mozilla/5.0 (compatible; AcmeCrawler/1.0)":                                                       "其他蜘蛛/爬虫",
		"Scrapy/2.11.0 (+https://scrapy.org)":                                                             "其他蜘蛛/爬虫",
	}
	for ua, want := range tests {
		if got := classifyUserAgent(ua).Robot; got != want {
			t.Fatalf("classifyUserAgent(%q).Robot = %q, want %q", ua, got, want)
		}
	}
}

func TestRobotClassificationKeepsHumanProducts(t *testing.T) {
	tests := []string{
		"Mozilla/5.0 (Linux; Android 9; CUBOT X19) AppleWebKit/537.36 Chrome/120.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 YaBrowser/24.4 Safari/537.36",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 SpiderMonkey/115.0",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36 DuckDuckGo/5.0",
	}
	for _, ua := range tests {
		if got := classifyUserAgent(ua).Robot; got != "" {
			t.Fatalf("classifyUserAgent(%q).Robot = %q, want human", ua, got)
		}
	}
}

func TestRobotRuleVersionIsSet(t *testing.T) {
	if strings.TrimSpace(domain.RobotRuleVersion) == "" {
		t.Fatal("robot rule version is empty")
	}
}

func TestClassifyUserAgent(t *testing.T) {
	tests := []struct {
		name, ua, device, os, browser, robot string
	}{
		{
			name:    "Windows Chrome",
			ua:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36",
			device:  "desktop",
			os:      "Windows",
			browser: "Chrome",
		},
		{
			name:    "CUBOT Android is not a bot",
			ua:      "Mozilla/5.0 (Linux; Android 9; CUBOT X19) AppleWebKit/537.36 Chrome/120.0.0.0 Mobile Safari/537.36",
			device:  "mobile",
			os:      "Android",
			browser: "Chrome",
		},
		{
			name:    "Android tablet without mobile token",
			ua:      "Mozilla/5.0 (Linux; Android 13; SM-X700) AppleWebKit/537.36 Chrome/125.0.0.0 Safari/537.36",
			device:  "tablet",
			os:      "Android",
			browser: "Chrome",
		},
		{
			name:    "iPad",
			ua:      "Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Version/17.5 Mobile/15E148 Safari/604.1",
			device:  "tablet",
			os:      "iPadOS",
			browser: "Safari",
		},
		{
			name:    "iPad desktop mode",
			ua:      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15) AppleWebKit/605.1.15 Version/17.5 Mobile/15E148 Safari/604.1",
			device:  "tablet",
			os:      "iPadOS",
			browser: "Safari",
		},
		{
			name:    "iPhone WeChat",
			ua:      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 MicroMessenger/8.0.49",
			device:  "mobile",
			os:      "iOS",
			browser: "微信",
		},
		{
			name:    "Samsung Internet",
			ua:      "Mozilla/5.0 (Linux; Android 14; SM-S9210) AppleWebKit/537.36 Chrome/125.0.0.0 Mobile Safari/537.36 SamsungBrowser/25.0",
			device:  "mobile",
			os:      "Android",
			browser: "Samsung Internet",
		},
		{
			name:    "Edge iOS",
			ua:      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 EdgiOS/126.0",
			device:  "mobile",
			os:      "iOS",
			browser: "Edge",
		},
		{
			name:    "Firefox iOS",
			ua:      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 FxiOS/127.0",
			device:  "mobile",
			os:      "iOS",
			browser: "Firefox",
		},
		{
			name:    "QQ browser",
			ua:      "Mozilla/5.0 (Linux; Android 13; V2244A) AppleWebKit/537.36 Chrome/114.0.0.0 Mobile Safari/537.36 MQQBrowser/14.6",
			device:  "mobile",
			os:      "Android",
			browser: "QQ 浏览器",
		},
		{
			name:    "UC browser",
			ua:      "Mozilla/5.0 (Linux; U; Android 12; zh-CN; V2134A) AppleWebKit/537.36 Version/4.0 Chrome/100.0.0.0 Mobile Safari/537.36 UCBrowser/15.5",
			device:  "mobile",
			os:      "Android",
			browser: "UC 浏览器",
		},
		{
			name:    "Android WebView",
			ua:      "Mozilla/5.0 (Linux; Android 13; Pixel 7; wv) AppleWebKit/537.36 Version/4.0 Chrome/125.0.0.0 Mobile Safari/537.36",
			device:  "mobile",
			os:      "Android",
			browser: "WebView",
		},
		{
			name:    "iOS WebView",
			ua:      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1",
			device:  "mobile",
			os:      "iOS",
			browser: "WebView",
		},
		{
			name:    "360 browser",
			ua:      "Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 Chrome/86.0.4240.198 Safari/537.36 QIHU 360SE",
			device:  "desktop",
			os:      "Windows",
			browser: "360 浏览器",
		},
		{
			name:    "ChromeOS",
			ua:      "Mozilla/5.0 (X11; CrOS x86_64 15917.71.0) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36",
			device:  "desktop",
			os:      "ChromeOS",
			browser: "Chrome",
		},
		{
			name:    "HarmonyOS",
			ua:      "Mozilla/5.0 (Phone; HarmonyOS 4.0) AppleWebKit/537.36 Chrome/114.0.0.0 Mobile Safari/537.36",
			device:  "mobile",
			os:      "HarmonyOS",
			browser: "Chrome",
		},
		{
			name:    "Windows Phone",
			ua:      "Mozilla/5.0 (Mobile; Windows Phone 10.0; Android 4.2.1; ARM; Touch; rv:11.0) like Android 4.1.1",
			device:  "mobile",
			os:      "Windows Phone",
			browser: "unknown",
		},
		{
			name:    "Smart TV",
			ua:      "Mozilla/5.0 (Web0S; Linux/SmartTV) AppleWebKit/537.36 Chrome/79.0.3945.79 Safari/537.36",
			device:  "other",
			os:      "webOS",
			browser: "Chrome",
		},
		{
			name:    "Xbox console",
			ua:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64; Xbox; Xbox One) AppleWebKit/537.36 Chrome/70.0 Safari/537.36 Edge/18.19041",
			device:  "other",
			os:      "Xbox",
			browser: "Edge",
		},
		{
			name:    "Apple Watch",
			ua:      "Mozilla/5.0 (Apple Watch; CPU WatchOS 10_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1",
			device:  "other",
			os:      "watchOS",
			browser: "Safari",
		},
		{
			name:    "Yandex Browser is not a bot",
			ua:      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 YaBrowser/24.4 Safari/537.36",
			device:  "desktop",
			os:      "Windows",
			browser: "Yandex Browser",
		},
		{
			name:    "Baidu spider",
			ua:      "Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)",
			device:  "other",
			os:      "unknown",
			browser: "unknown",
			robot:   "百度蜘蛛",
		},
		{
			name:    "unknown bot product",
			ua:      "AcmeBot/1.0 (+https://example.com/bot)",
			device:  "other",
			os:      "unknown",
			browser: "unknown",
			robot:   "其他蜘蛛/爬虫",
		},
		{
			name:    "empty user agent",
			ua:      "",
			device:  "other",
			os:      "unknown",
			browser: "unknown",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := classifyUserAgent(test.ua)
			if got.Device != test.device || got.OS != test.os || got.Browser != test.browser || got.Robot != test.robot {
				t.Fatalf("classifyUserAgent(%q) = %+v", test.ua, got)
			}
			if (got.Robot != "") != (test.robot != "") {
				t.Fatalf("classifyUserAgent(%q) returned inconsistent robot state %+v", test.ua, got)
			}
		})
	}
}

func TestSearchDetails(t *testing.T) {
	source := classifySource("https://www.baidu.com/s?wd=%E7%BB%9F%E8%AE%A1", "example.com")
	if source.engine != "百度" || source.term != "统计" {
		t.Fatalf("unexpected search details: %q %q", source.engine, source.term)
	}
}

func BenchmarkClassifyUserAgent(b *testing.B) {
	cases := []struct {
		name string
		ua   string
	}{
		{"chrome-windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36"},
		{"wechat-ios", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 MicroMessenger/8.0.49"},
		{"googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"},
	}
	for _, test := range cases {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				classifyUserAgent(test.ua)
			}
		})
	}
}
