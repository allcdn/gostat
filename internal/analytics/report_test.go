package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseReportTypeMapping(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{" overview ", ReportOverview},
		{"TREND", ReportTrend},
		{"source", ReportSource},
		{"engine", ReportEngine},
		{"keyword", ReportKeyword},
		{"external", ReportExternal},
		{"internal", ReportInternal},
		{"recent_search", ReportRecentSearch},
		{"source_rise", ReportSourceRise},
		{"page", ReportPage},
		{"landing", ReportLanding},
		{"domain", ReportDomain},
		{"journey", ReportJourney},
		{"path", ReportPath},
		{"region", ReportRegion},
		{"environment", ReportEnvironment},
		{"visitor", ReportVisitor},
		{"loyalty", ReportLoyalty},
		{"activity", ReportActivity},
		{"realtime", ReportRealtime},
		{"visits", ReportVisits},
		{"browser", ReportBrowser},
		{"device", ReportDevice},
		{"os", ReportOS},
		{"isp", ReportISP},
		{"language", ReportLanguage},
		{"resolution", ReportResolution},
		{"ip", ReportIP},
		{"spider", ReportSpider},
	}
	for _, test := range tests {
		got, err := ParseReportType(test.input)
		if err != nil {
			t.Fatalf("ParseReportType(%q): %v", test.input, err)
		}
		if got != test.want {
			t.Fatalf("ParseReportType(%q) = %q, want %q", test.input, got, test.want)
		}
	}
	if _, err := ParseReportType("not-a-report"); err == nil {
		t.Fatal("expected unknown report type to fail")
	}
}

func TestNormalizeIPDisplay(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"203.0.113.17", "203.0.113.17"},
		{"2001:db8::1234", "2001:db8::1234"},
		{"::ffff:192.0.2.8", "192.0.2.8"},
		{"invalid", ""},
	}
	for _, test := range tests {
		if got := normalizeIPDisplay(test.input); got != test.want {
			t.Errorf("normalizeIPDisplay(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestResolveFilterDefaultsToSevenLocalDays(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 1, 30, 0, 0, time.UTC)
	resolved, err := resolveFilter(Filter{SiteID: 1, Timezone: loc.String()}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := naturalDays(resolved.StartAt, resolved.EndDate), DefaultReportDays; got != want {
		t.Fatalf("default days = %d, want %d", got, want)
	}
	if got, want := resolved.StartAt.Format(dateLayout), "2026-11-22"; got != want {
		t.Fatalf("default start = %s, want %s", got, want)
	}
	if got, want := resolved.EndAt.Format(dateLayout), "2026-11-29"; got != want {
		t.Fatalf("default exclusive end = %s, want %s", got, want)
	}
	if got, want := resolved.StartAt.Format("2006-01-02 15:04 -0700"), "2026-11-22 00:00 +0800"; got != want {
		t.Fatalf("start local time = %s, want %s", got, want)
	}
	if got, want := resolved.EndAt.Format("2006-01-02 15:04 -0700"), "2026-11-29 00:00 +0800"; got != want {
		t.Fatalf("end local time = %s, want %s", got, want)
	}
}

func TestResolveFilterDateBoundariesAndLeapDay(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveFilter(Filter{
		SiteID:   1,
		Start:    "2024-02-01",
		End:      "2024-02-29",
		Timezone: loc.String(),
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := naturalDays(resolved.StartAt, resolved.EndDate), 29; got != want {
		t.Fatalf("leap-day range = %d days, want %d", got, want)
	}
	if got, want := resolved.EndAt.Format(dateLayout), "2024-03-01"; got != want {
		t.Fatalf("exclusive end = %s, want %s", got, want)
	}
}

func TestResolveFilterRejects366PlusOneDay(t *testing.T) {
	_, err := resolveFilter(Filter{
		SiteID:   1,
		Start:    "2025-01-01",
		End:      "2026-01-02",
		Timezone: time.UTC.String(),
	}, time.Now())
	if !errors.Is(err, ErrDateRangeTooLong) {
		t.Fatalf("error = %v, want ErrDateRangeTooLong", err)
	}
	resolved, err := resolveFilter(Filter{
		SiteID:   1,
		Start:    "2025-01-01",
		End:      "2026-01-01",
		Timezone: time.UTC.String(),
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := naturalDays(resolved.StartAt, resolved.EndDate), MaxReportDays; got != want {
		t.Fatalf("maximum range = %d days, want %d", got, want)
	}
}

func TestResolveFilterDSTBoundary(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveFilter(Filter{
		SiteID:   1,
		Start:    "2026-03-08",
		End:      "2026-03-08",
		Timezone: loc.String(),
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := resolved.EndAt.Sub(resolved.StartAt); got != 23*time.Hour {
		t.Fatalf("spring-forward day = %s, want 23h", got)
	}
}

func TestNormalizePaginationBounds(t *testing.T) {
	limit, offset, err := normalizePagination(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if limit != DefaultPageSize || offset != 0 {
		t.Fatalf("default pagination = %d/%d", limit, offset)
	}

	limit, offset, err = normalizePagination(Filter{Page: 3, PageSize: MaxPageSize + 50})
	if err != nil {
		t.Fatal(err)
	}
	if limit != MaxPageSize || offset != 2*MaxPageSize {
		t.Fatalf("bounded pagination = %d/%d", limit, offset)
	}

	if _, _, err := normalizePagination(Filter{Page: MaxReportPage + 1}); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("error = %v, want ErrPageOutOfRange", err)
	}
}

func TestNormalizeRealtimeWindow(t *testing.T) {
	for _, value := range []int{1, 5, 10, 30} {
		if got := normalizeRealtimeWindow(value); got != value {
			t.Fatalf("normalizeRealtimeWindow(%d) = %d", value, got)
		}
	}
	if got := normalizeRealtimeWindow(7); got != 5 {
		t.Fatalf("invalid realtime window = %d, want 5", got)
	}
}

func TestLocalVisitDayBoundsUseSiteTimezoneAndDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC)
	start, end := localVisitDayBounds(started, loc)
	if got, want := start.UTC(), time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("day start = %s, want %s", got, want)
	}
	if got := end.Sub(start); got != 23*time.Hour {
		t.Fatalf("spring-forward local day = %s, want 23h", got)
	}
}

func TestVisitCursorRoundTripAndValidation(t *testing.T) {
	wantTime := time.Date(2026, 12, 2, 8, 9, 10, 123000000, time.FixedZone("UTC+8", 8*60*60))
	cursor := encodeVisitCursor(wantTime, 987)
	gotTime, gotID, err := decodeVisitCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !gotTime.Equal(wantTime) || gotID != 987 {
		t.Fatalf("decoded cursor = %s/%d, want %s/987", gotTime, gotID, wantTime)
	}
	for _, value := range []string{"invalid", strings.Repeat("a", 513), "fA=="} {
		if _, _, err := decodeVisitCursor(value); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("decodeVisitCursor(%q) error = %v, want ErrInvalidFilter", value, err)
		}
	}
}

func TestVisitsRejectsIPLookup(t *testing.T) {
	store := &Store{db: &sql.DB{}}
	_, err := store.Visits(context.Background(), Filter{
		SiteID: 1, Start: "2026-12-01", End: "2026-12-01", Timezone: "UTC", IP: "203.0.113.7",
	})
	if !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("Visits with IP lookup error = %v, want ErrInvalidFilter", err)
	}
}

func TestIPReportFilterValidation(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		ok   bool
	}{
		{name: "empty", ip: "", ok: true},
		{name: "IPv4 fragment", ip: "90.48", ok: true},
		{name: "IPv6", ip: "2001:db8::1", ok: true},
		{name: "max length", ip: strings.Repeat("a", 45), ok: true},
		{name: "too long", ip: strings.Repeat("a", 46), ok: false},
		{name: "NUL", ip: "127.0.0.1\x00", ok: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := validateIPReportFilter(test.ip)
			if test.ok {
				if err != nil {
					t.Fatalf("validateIPReportFilter(%q): %v", test.ip, err)
				}
				if got != strings.TrimSpace(test.ip) {
					t.Fatalf("validateIPReportFilter(%q) = %q", test.ip, got)
				}
				return
			}
			if !errors.Is(err, ErrInvalidFilter) {
				t.Fatalf("validateIPReportFilter(%q) error = %v, want ErrInvalidFilter", test.ip, err)
			}
		})
	}
}

func TestReportTotalIsPresentForEmptyIPResult(t *testing.T) {
	zero := int64(0)
	body, err := json.Marshal(Report{Type: ReportIP, TotalRows: &zero})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"total":0`) {
		t.Fatalf("empty report total missing from JSON: %s", body)
	}
}

func TestSpiderColumnsAreSeparateFromRealTraffic(t *testing.T) {
	got := make([]string, 0, len(spiderColumns))
	for _, column := range spiderColumns {
		got = append(got, column.Label)
	}
	want := []string{"排名", "蜘蛛/爬虫", "抓取次数", "抓取占比", "抓取页面数", "独立爬虫 IP", "首次抓取", "最近抓取"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("spider columns = %v, want %v", got, want)
	}
}

func TestSourceTypeLabelUsesChineseNames(t *testing.T) {
	for raw, want := range map[string]string{
		"direct": "直接访问", "search": "搜索引擎", "external": "外部链接", "internal": "站内跳转", "unknown": "未知",
	} {
		if got := sourceTypeLabel(raw); got != want {
			t.Errorf("sourceTypeLabel(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestRealtimeFiltersAreBoundedAndEscaped(t *testing.T) {
	filters, err := realtimeFilters(Filter{
		Host:        "example.com",
		VisitorType: "new",
		Browser:     "Chrome_100%",
		Device:      "mobile",
		Keyword:     "统计",
		Source:      "google.com",
		EntryPath:   "/pricing",
	}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(filters), 7; got != want {
		t.Fatalf("filter count = %d, want %d", got, want)
	}
	for _, item := range filters {
		if strings.ContainsRune(item.SQL, '\x00') {
			t.Fatal("filter SQL contains NUL")
		}
	}
	if got, want := filters[2].Args[0], "%Chrome\\_100\\%%"; got != want {
		t.Fatalf("browser filter = %q, want %q", got, want)
	}
	if got, want := filters[3].Args[0], "mobile"; got != want {
		t.Fatalf("device filter = %q, want %q", got, want)
	}
	window := Range{Start: time.Unix(1000, 0).UTC(), End: time.Unix(2000, 0).UTC()}
	address, sessions, hits := realtimeAddressConditions(window, window.Start.Add(-time.Hour), "2001:db8::1", filters)
	if got, want := sessions[7].Args[2], "%2001:db8::1%"; got != want {
		t.Fatalf("IP filter = %q, want %q", got, want)
	}
	for _, condition := range []realtimeFilter{address, sessions[7], hits[7]} {
		if !strings.Contains(condition.SQL, "ip_address") || !strings.Contains(condition.SQL, "event_time>=CAST(? AS DATETIME(6))") ||
			strings.Contains(condition.SQL, "ip_hash") || condition.Args[0] != window.Start {
			t.Fatalf("unbounded address expression: %q", condition.SQL)
		}
	}
	for _, condition := range []realtimeFilter{address, sessions[7]} {
		if !strings.Contains(condition.SQL, "event_time<CAST(? AS DATETIME(6))") || condition.Args[1] != window.End {
			t.Fatal("address lookup did not respect the window end")
		}
	}

	if _, err := realtimeFilters(Filter{VisitorType: "returning"}, time.Time{}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("invalid visitor type error = %v, want ErrInvalidFilter", err)
	}
	if _, err := realtimeFilters(Filter{Host: strings.Repeat("a", 256)}, time.Time{}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("oversized host error = %v, want ErrInvalidFilter", err)
	}
	if _, err := validateIPReportFilter(strings.Repeat("1", 46)); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("oversized IP filter error = %v, want ErrInvalidFilter", err)
	}
}

func TestTableViewResolvesGranularityWithoutReadingSeries(t *testing.T) {
	f := Filter{SiteID: 1, Start: "2026-11-07", End: "2026-12-06", Granularity: "weekly", TableView: true}
	r, err := resolveFilter(f, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	report := Report{Type: ReportIP}
	store := &Store{}
	if err := store.fillSeries(t.Context(), &report, r); err != nil || report.Granularity != "week" || report.Series == nil || len(report.Series) != 0 {
		t.Fatalf("table granularity=%q series=%v err=%v", report.Granularity, report.Series, err)
	}
	r.Granularity = "unsupported"
	if err := store.fillSeries(t.Context(), &report, r); !errors.Is(err, ErrInvalidSort) {
		t.Fatalf("invalid table granularity: %v", err)
	}
}

func TestNormalizeSortUsesMetricAndWhitelist(t *testing.T) {
	allowed := map[string]string{
		"pv": "pv", "uv": "uv", "ip": "ip", "visits": "visits",
	}
	column, direction, err := normalizeSort(Filter{Metric: "UV"}, allowed, "visits")
	if err != nil {
		t.Fatal(err)
	}
	if column != "uv" || direction != "desc" {
		t.Fatalf("sort = %q %q, want uv desc", column, direction)
	}
	column, direction, err = normalizeSort(Filter{Sort: "pv", Order: "ASC"}, allowed, "visits")
	if err != nil {
		t.Fatal(err)
	}
	if column != "pv" || direction != "asc" {
		t.Fatalf("sort = %q %q, want pv asc", column, direction)
	}
	if _, _, err := normalizeSort(Filter{Sort: "pv desc; drop table"}, allowed, "visits"); !errors.Is(err, ErrInvalidSort) {
		t.Fatalf("error = %v, want ErrInvalidSort", err)
	}
}

func TestLocalDayBoundsUsedForAggregateQueries(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	startDay, endDay := localDayBounds(start, end)
	if startDay != "2026-11-27" || endDay != "2026-11-28" {
		t.Fatalf("bounds = %s - %s", startDay, endDay)
	}
}

func TestActiveDimensionFiltersNormalizeAndRejectInvalidValues(t *testing.T) {
	filters, err := activeDimensionFilters(Filter{
		Source:  " Search ",
		Device:  "mobile",
		Region:  "中国 / 上海",
		Visitor: "new",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []dimensionFilter{
		{Dimension: "source_type", Value: "search"},
		{Dimension: "device", Value: "mobile"},
		{Dimension: "region", Value: "中国 / 上海"},
		{Dimension: "visitor_type", Value: "new"},
	}
	if len(filters) != len(want) {
		t.Fatalf("filters = %#v, want %#v", filters, want)
	}
	for i := range want {
		if filters[i] != want[i] {
			t.Fatalf("filter[%d] = %#v, want %#v", i, filters[i], want[i])
		}
	}
	if _, err := activeDimensionFilters(Filter{Device: "mobile\x00desktop"}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("error = %v, want ErrInvalidFilter", err)
	}
	if _, err := activeDimensionFilters(Filter{Region: string(make([]byte, 256))}); !errors.Is(err, ErrInvalidFilter) {
		t.Fatalf("error = %v, want ErrInvalidFilter", err)
	}
}

func TestNilStoreReturnsDatabaseErrorWithoutQuery(t *testing.T) {
	store := &Store{}
	if _, err := store.V2Report(context.Background(), ReportTrend, Filter{SiteID: 1}); !errors.Is(err, ErrNilDatabase) {
		t.Fatalf("error = %v, want ErrNilDatabase", err)
	}
}

func TestMetricChangePercent(t *testing.T) {
	point := SeriesPoint{
		PV: 150, UV: 80, IP: 60, Visits: 30,
		ComparePV: 100, CompareUV: 100, CompareIP: 50, CompareVisits: 25,
	}
	tests := map[string]float64{
		"pv": 50, "uv": -20, "ip": 20, "visits": 20,
	}
	for metric, want := range tests {
		if got := metricChangePercent(point, metric); got != want {
			t.Errorf("metricChangePercent(%q) = %v, want %v", metric, got, want)
		}
	}
}

func TestComparisonRange(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	resolved := resolvedFilter{
		Filter:  Filter{Compare: "previous"},
		StartAt: time.Date(2026, 11, 1, 0, 0, 0, 0, loc),
		EndAt:   time.Date(2026, 11, 8, 0, 0, 0, 0, loc),
		Loc:     loc,
	}
	previous, ok, err := comparisonRange(resolved)
	if err != nil || !ok {
		t.Fatalf("comparisonRange returned ok=%v err=%v", ok, err)
	}
	if got, want := previous.StartAt.Format(time.RFC3339), "2026-10-25T00:00:00+08:00"; got != want {
		t.Fatalf("previous start = %s, want %s", got, want)
	}
	resolved.StartAt = time.Date(2026, 11, 9, 0, 0, 0, 0, loc)
	resolved.EndAt = time.Date(2026, 11, 12, 0, 0, 0, 0, loc)
	resolved.Filter.Compare = "previous"
	previous, ok, err = comparisonRange(resolved)
	if err != nil || !ok {
		t.Fatalf("previous multi-day comparison returned ok=%v err=%v", ok, err)
	}
	if got, want := previous.StartAt.Format(time.RFC3339), "2026-11-06T00:00:00+08:00"; got != want {
		t.Fatalf("previous multi-day start = %s, want %s", got, want)
	}
	resolved.Filter.Compare = "last_week"
	previous, ok, err = comparisonRange(resolved)
	if err != nil || !ok {
		t.Fatalf("last week comparison returned ok=%v err=%v", ok, err)
	}
	if got, want := previous.StartAt.Format(time.RFC3339), "2026-11-02T00:00:00+08:00"; got != want {
		t.Fatalf("last-week start = %s, want %s", got, want)
	}
	resolved.Filter.Compare = ""
	if _, ok, err := comparisonRange(resolved); err != nil || ok {
		t.Fatalf("disabled comparison returned ok=%v err=%v", ok, err)
	}
}

func TestTrendReportCompareModeIsPreserved(t *testing.T) {
	report := newReport(ReportTrend, Filter{Compare: " last_week "})
	if report.Compare != "last_week" {
		t.Fatalf("compare mode = %q, want last_week", report.Compare)
	}
	if report.Type != ReportTrend {
		t.Fatalf("report type = %q", report.Type)
	}
}

func TestComparisonSeriesAlignsBucketsWithMissingDates(t *testing.T) {
	loc := time.UTC
	current := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	filter := resolvedFilter{
		Filter: Filter{Compare: "previous"}, Loc: loc,
		StartAt: current, EndAt: current.AddDate(0, 0, 3),
	}
	point := func(start time.Time, pv int64) SeriesPoint {
		return SeriesPoint{Start: start, End: start.AddDate(0, 0, 1), PV: pv}
	}
	points := []SeriesPoint{point(current, 10), point(current.AddDate(0, 0, 2), 12)}
	result, err := (&Store{}).attachComparisonSeries(context.Background(), filter, points, func(previous resolvedFilter) ([]SeriesPoint, error) {
		return []SeriesPoint{point(previous.StartAt.AddDate(0, 0, 1), 20), point(previous.StartAt.AddDate(0, 0, 2), 22)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result[0].ComparePV != 0 || result[1].ComparePV != 22 {
		t.Fatalf("comparison buckets = %+v", result)
	}
}

func TestHourlyComparisonAlignsSpringDSTByLocalHour(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.March, 8, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	testHourlyComparisonByLocalHour(t, loc, start, end, func(local time.Time, occurrence int) bool {
		return local.Hour() == 3 && occurrence == 0
	}, 13)
}

func TestHourlyComparisonAlignsFallDSTRepeatedHour(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.November, 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	testHourlyComparisonByLocalHour(t, loc, start, end, func(local time.Time, occurrence int) bool {
		return local.Hour() == 1 && occurrence == 1
	}, 0)
}

func TestHourlyComparisonAlignsSparseFallDSTBucket(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, time.November, 1, 0, 0, 0, 0, loc)
	filter := resolvedFilter{
		Filter: Filter{Compare: "last_week"}, Loc: loc,
		StartAt: start, EndAt: start.AddDate(0, 0, 1),
	}
	secondOneAM := time.Date(2026, time.November, 1, 6, 0, 0, 0, time.UTC)
	current := []SeriesPoint{{Start: secondOneAM, End: secondOneAM.Add(time.Hour), PV: 5}}
	result, err := (&Store{}).attachComparisonSeries(context.Background(), filter, current, func(previous resolvedFilter) ([]SeriesPoint, error) {
		oneAM := time.Date(2026, time.October, 25, 5, 0, 0, 0, time.UTC)
		return []SeriesPoint{{Start: oneAM, End: oneAM.Add(time.Hour), PV: 11}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result[0].ComparePV != 0 {
		t.Fatalf("second repeated 01:00 matched first occurrence, got comparison PV %d", result[0].ComparePV)
	}
}

func testHourlyComparisonByLocalHour(t *testing.T, loc *time.Location, start, end time.Time, selectPoint func(time.Time, int) bool, want int64) {
	t.Helper()
	filter := resolvedFilter{
		Filter: Filter{Compare: "last_week"}, Loc: loc,
		StartAt: start, EndAt: end,
	}
	point := func(at time.Time, pv int64) SeriesPoint {
		return SeriesPoint{Start: at, End: at.Add(time.Hour), PV: pv}
	}
	current := make([]SeriesPoint, 0, int(end.Sub(start)/time.Hour)+1)
	for at := start.UTC(); at.Before(end.UTC()); at = at.Add(time.Hour) {
		current = append(current, point(at, 100))
	}
	var previousStart time.Time
	result, err := (&Store{}).attachComparisonSeries(context.Background(), filter, current, func(previous resolvedFilter) ([]SeriesPoint, error) {
		previousStart = previous.StartAt
		points := make([]SeriesPoint, 0, int(previous.EndAt.Sub(previous.StartAt)/time.Hour))
		for at := previous.StartAt.UTC(); at.Before(previous.EndAt.UTC()); at = at.Add(time.Hour) {
			local := at.In(loc)
			points = append(points, point(at, int64(local.Hour()+10)))
		}
		return points, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	occurrences := make(map[[4]int]int)
	for i := range result {
		local := result[i].Start.In(loc)
		year, month, day := local.Date()
		wallHour := [4]int{year, int(month), day, local.Hour()}
		occurrence := occurrences[wallHour]
		occurrences[wallHour]++
		if selectPoint(local, occurrence) {
			if result[i].ComparePV != want {
				t.Fatalf("comparison for %s (occurrence %d) = %d, want %d, previous starts %s", local, occurrence, result[i].ComparePV, want, previousStart)
			}
			return
		}
	}
	t.Fatal("selected hourly bucket was not present")
}

func TestScaleSummaryIncludesSessions(t *testing.T) {
	scaled := scaleSummary(Summary{Sessions: 120, Visits: 100, PV: 300}, 0.5)
	if scaled.Sessions != 60 {
		t.Fatalf("scaled sessions = %d, want 60", scaled.Sessions)
	}
	if scaled.Visits != 50 || scaled.PV != 150 {
		t.Fatalf("scaled summary = %+v", scaled)
	}
}

func TestForecastElapsedHours(t *testing.T) {
	localToday := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	now := time.Date(2026, 12, 1, 13, 24, 0, 0, localToday.Location())
	elapsed := now.Sub(localToday).Truncate(time.Hour)
	if elapsed != 13*time.Hour {
		t.Fatalf("elapsed = %s, want 13h", elapsed)
	}
}

func TestFullPageURLAlwaysHasProtocolAndHost(t *testing.T) {
	tests := map[string]string{
		"/blog":                              "https://stats.example.com/blog",
		"blog":                               "https://stats.example.com/blog",
		"https://www.example.com/blog?q=go":  "https://www.example.com/blog",
		"http://www.example.com/pricing?a=1": "http://www.example.com/pricing",
		"//cdn.example.com/app":              "https://cdn.example.com/app",
	}
	for input, want := range tests {
		if got := fullPageURL(input, "https://stats.example.com"); got != want {
			t.Errorf("fullPageURL(%q) = %q, want %q", input, got, want)
		}
	}
	if got := stripURLQuery("https://stats.example.com/blog?q=go"); got != "https://stats.example.com/blog" {
		t.Fatalf("stripURLQuery = %q", got)
	}
}

func TestRecordedSearchEngineLabel(t *testing.T) {
	for host, want := range map[string]string{
		"images.google.com": "Google", "QUARK.SM.CN": "夸克", "m.sm.cn": "神马",
		"www.baidu.com.example.test": "www.baidu.com.example.test",
	} {
		if got := analyticsSearchEngine(host); got != want {
			t.Errorf("analyticsSearchEngine(%q) = %q, want %q", host, got, want)
		}
	}
}
