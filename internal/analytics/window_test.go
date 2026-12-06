package analytics

import (
	"testing"
	"time"
)

func TestYesterdayAtNowUsesWallClock(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ now, want string }{
		{"2026-03-09T02:30:00-04:00", "2026-03-08T03:00:00-04:00"},
		{"2026-11-02T01:30:00-05:00", "2026-11-01T01:30:00-05:00"},
		{"2026-11-01T01:30:00-05:00", "2026-10-31T01:30:00-04:00"},
	} {
		now, err := time.Parse(time.RFC3339, test.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := yesterdayAtNow(now.In(loc)).Format(time.RFC3339); got != test.want {
			t.Fatalf("yesterdayAtNow(%s)=%s, want %s", test.now, got, test.want)
		}
	}
}
