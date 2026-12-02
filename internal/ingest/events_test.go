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
		got, _, _ := classifySource(test.referrer, test.host)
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
	_, _, sourcePath := classifySource("https://www.baidu.com/s?wd=gostat", "example.com")
	if sourcePath != "https://www.baidu.com/s?wd=gostat" {
		t.Fatalf("source path = %q, want absolute URL", sourcePath)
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
	if isRobot("Mozilla/5.0 Chrome/120.0 Safari/537.36") {
		t.Fatal("regular Chrome must not be classified as robot")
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
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120 Safari/537.36":         "其他蜘蛛/爬虫",
	}
	for ua, want := range tests {
		if got := classifyRobot(ua); got != want {
			t.Fatalf("classifyRobot(%q) = %q, want %q", ua, got, want)
		}
	}
}

func TestSearchDetails(t *testing.T) {
	engine, keyword := searchDetails("https://www.baidu.com/s?wd=%E7%BB%9F%E8%AE%A1")
	if engine != "百度" || keyword != "统计" {
		t.Fatalf("unexpected search details: %q %q", engine, keyword)
	}
}
