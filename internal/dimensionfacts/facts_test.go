package dimensionfacts

import "testing"

func TestBuildHostDimensionUsesOriginOnly(t *testing.T) {
	facts := Build(Event{
		URL:  "https://80sys.net/www.qpg5.net/article",
		Path: "/www.qpg5.net/article",
		Host: "80sys.net/www.qpg5.net",
	})
	for _, fact := range facts {
		if fact.Name != "host" {
			continue
		}
		if fact.Key != "https://80sys.net" || fact.Label != "https://80sys.net" {
			t.Fatalf("host fact = %#v, want origin only", fact)
		}
		return
	}
	t.Fatal("host dimension was not built")
}

func TestAbsoluteHostKeyFallsBackToEventURL(t *testing.T) {
	if got := AbsoluteHostKey("", "http://example.com/path"); got != "http://example.com" {
		t.Fatalf("AbsoluteHostKey = %q, want http://example.com", got)
	}
}
