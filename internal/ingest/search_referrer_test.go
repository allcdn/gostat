package ingest

import (
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"gostat/internal/domain"
)

func TestMobileSearchReferrerContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/search_referrers.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ URL, Engine, Key, Term, Kind string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.URL, func(t *testing.T) {
			kind := tc.Kind
			if kind == "" {
				kind = "external"
				if tc.Engine != "" {
					kind = "search"
				}
			}
			ev, err := (Processor{}).Normalize(domain.Event{
				EventID: "event", PageViewID: "view", VisitorID: "visitor", SessionID: "session",
				EventName: "page_view", URL: "https://site.example.test/landing?q=not-the-term",
				Referrer: tc.URL, Title: "not-the-term",
			}, domain.Site{ID: 1})
			if err != nil {
				t.Fatal(err)
			}
			msg := ev.IngestMessage()
			if msg["source_type"] != kind || msg["search_engine"] != tc.Engine || msg["search_keyword"] != tc.Term {
				t.Errorf("source/engine/term = %q/%q/%q, want %q/%q/%q", ev.SourceType, ev.SearchEngine, ev.SearchKeyword, kind, tc.Engine, tc.Term)
			}
			want, err := url.Parse(tc.URL)
			if err != nil {
				t.Fatal(err)
			}
			want.RawQuery, want.Fragment = "", ""
			if msg["source_path"] != want.String() || msg["referrer"] != want.String() {
				t.Errorf("stored referrer/path = %q/%q, want query-free %q", ev.Referrer, ev.SourcePath, want)
			}
		})
	}
}

func TestSearchTermLimitDoesNotDropPageView(t *testing.T) {
	for _, length := range []int{255, 256} {
		term := strings.Repeat("𠮷", length)
		ev, err := (Processor{}).Normalize(domain.Event{
			EventID: "event", PageViewID: "view", VisitorID: "visitor", SessionID: "session", EventName: "page_view",
			URL: "https://site.example.test/", Referrer: "https://m.baidu.com/s?word=" + url.QueryEscape(term),
		}, domain.Site{ID: 1})
		if err != nil || ev.SearchEngine != "百度" || (length == 255 && ev.SearchKeyword != term) || (length == 256 && ev.SearchKeyword != "") {
			t.Errorf("%d 个字符：engine=%q term length=%d err=%v", length, ev.SearchEngine, len([]rune(ev.SearchKeyword)), err)
		}
	}
}
