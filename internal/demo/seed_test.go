package demo

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestDemoIPAddressIsValid(t *testing.T) {
	if _, err := netip.ParseAddr(demoIPAddress(1, 0)); err != nil {
		t.Fatalf("demo IPv4 invalid: %v", err)
	}
}

func TestNormalizeOptionsUsesSafeBounds(t *testing.T) {
	options, err := normalizeOptions(Options{SiteID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if options.Days != DefaultDays || options.Sessions != DefaultSessions || options.Now.IsZero() {
		t.Fatalf("defaults = %+v", options)
	}
	if _, err := normalizeOptions(Options{}); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("missing site error = %v", err)
	}
	if _, err := normalizeOptions(Options{SiteID: 1, Days: MaxDays + 1}); err == nil {
		t.Fatal("expected oversized day range to fail")
	}
	if _, err := normalizeOptions(Options{SiteID: 1, Sessions: MaxSessions + 1}); err == nil {
		t.Fatal("expected oversized session count to fail")
	}
}

func TestSeedCanExcludeCurrentDay(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	include := false
	options, err := normalizeOptions(Options{SiteID: 1, Days: 3, Now: now, IncludeToday: &include})
	if err != nil {
		t.Fatal(err)
	}
	today := dayStart(options.Now, "Asia/Shanghai")
	start := today.UTC().AddDate(0, 0, -options.Days)
	if got, want := siteDay(start, "Asia/Shanghai"), "2026-11-28"; got != want {
		t.Fatalf("exclude-today start = %s, want %s", got, want)
	}
}

func TestDemoDataIsDeterministicAndBounded(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	makeSeeder := func() *seeder {
		return &seeder{
			siteID: 42, host: "demo.gostat.local", timezone: "Asia/Shanghai",
			random: seedRandom(42),
		}
	}
	first := makeSeeder()
	second := makeSeeder()
	if err := first.visitorsForRange(2); err != nil {
		t.Fatal(err)
	}
	if err := second.visitorsForRange(2); err != nil {
		t.Fatal(err)
	}
	day := dayStart(now, "Asia/Shanghai")
	firstPlan := first.sessionPlan(day.Add(9*time.Hour), 0, 3)
	secondPlan := second.sessionPlan(day.Add(9*time.Hour), 0, 3)
	if len(firstPlan) != len(secondPlan) {
		t.Fatalf("deterministic page count differs: %d != %d", len(firstPlan), len(secondPlan))
	}
	if firstPlan[0].path != secondPlan[0].path || firstPlan[0].browser != secondPlan[0].browser {
		t.Fatalf("deterministic first visit differs: %+v != %+v", firstPlan[0], secondPlan[0])
	}
	for _, item := range firstPlan {
		if item.at.Before(day) || !item.at.Before(day.AddDate(0, 0, 1)) {
			t.Fatalf("event out of day bounds: %s", item.at)
		}
		if item.path == "" || item.title == "" || item.device == "" {
			t.Fatalf("incomplete visit: %+v", item)
		}
	}
}

func TestRobotSessionPlanIsIsolatedFromRealProfiles(t *testing.T) {
	seeder := &seeder{
		siteID: 7, host: "demo.gostat.local", timezone: "Asia/Shanghai",
		random: seedRandom(7), dimension: make(map[dimensionKey]int),
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	plan := seeder.robotSessionPlan(at, 0, 0)
	if len(plan) != 1 {
		t.Fatalf("robot plan pages = %d, want 1", len(plan))
	}
	if plan[0].browser != "百度蜘蛛" || plan[0].isp != "搜索引擎" {
		t.Fatalf("robot plan not isolated: %+v", plan[0])
	}
}

func TestGenerateAllModesProduceBoundedLocalDays(t *testing.T) {
	now := time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC)
	for _, include := range []bool{true, false} {
		seeder := &seeder{
			siteID: 7, host: "demo.gostat.local", timezone: "Asia/Shanghai",
			now: now, random: seedRandom(7), dimension: make(map[dimensionKey]int),
		}
		if err := seeder.visitorsForRange(3); err != nil {
			t.Fatal(err)
		}
		today := dayStart(now, "Asia/Shanghai")
		for day := 0; day < 3; day++ {
			dayAt := today.UTC().AddDate(0, 0, -3+day+2)
			for i := 0; i < 3; i++ {
				plan := seeder.sessionPlan(dayAt, day, i)
				if len(plan) == 0 {
					continue
				}
				if siteDay(plan[0].at, seeder.timezone) != siteDay(dayAt, seeder.timezone) {
					t.Fatalf("include=%v day=%d plan escaped local day: %s", include, day, plan[0].at)
				}
			}
		}
	}
}

func TestSeedDateRangeRespectsIncludeToday(t *testing.T) {
	now := time.Date(2026, 12, 1, 2, 30, 0, 0, time.UTC)
	localToday := dayStart(now, "Asia/Shanghai")
	tests := []struct {
		name         string
		includeToday bool
		wantStart    time.Time
		wantEnd      time.Time
	}{
		{
			name:         "include today",
			includeToday: true,
			wantStart:    localToday.AddDate(0, 0, -34),
			wantEnd:      localToday.AddDate(0, 0, 1),
		},
		{
			name:         "exclude today",
			includeToday: false,
			wantStart:    localToday.AddDate(0, 0, -35),
			wantEnd:      localToday,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gotStart, gotEnd := seedDateBounds(localToday, 35, test.includeToday)
			if !gotStart.Equal(test.wantStart) || !gotEnd.Equal(test.wantEnd) {
				t.Fatalf("range = %s..%s, want %s..%s", gotStart, gotEnd, test.wantStart, test.wantEnd)
			}
		})
	}
}

func TestSeedDateRangeIncludesCurrentLocalDay(t *testing.T) {
	localToday := dayStart(time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC), "Asia/Shanghai")
	start, end := seedDateBounds(localToday, 35, true)
	if got := end.AddDate(0, 0, -1); !got.Equal(localToday) {
		t.Fatalf("last seed day = %s, want current local day %s", got, localToday)
	}
	if got := end.Sub(start); got != 35*24*time.Hour {
		t.Fatalf("seed span = %s, want 35 days", got)
	}
}

func TestDemoHostAndTokenizer(t *testing.T) {
	if got := demoHost("localhost"); got != "demo.gostat.local" {
		t.Fatalf("demoHost(localhost) = %q", got)
	}
	if got := demoHost(" Example.COM "); got != "example.com" {
		t.Fatalf("demoHost(domain) = %q", got)
	}
	if got := token("a", 1); len(got) != 64 || got != token("a", 1) {
		t.Fatalf("token is not stable sha256: %q", got)
	}
}

func TestDayStartPreservesSiteLocalMidnight(t *testing.T) {
	got := dayStart(time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC), "Asia/Shanghai")
	want := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("dayStart = %s, want %s", got, want)
	}
}

func TestSiteHourKeepsLocalMidnightForDatabaseBuckets(t *testing.T) {
	got := siteHour(time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC), "Asia/Shanghai")
	want := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("siteHour = %s, want %s", got, want)
	}
	if day := siteDay(got, "Asia/Shanghai"); day != "2026-12-01" {
		t.Fatalf("siteDay = %s, want 2026-12-01", day)
	}
}
