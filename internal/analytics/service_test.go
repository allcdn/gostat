package analytics

import (
	"testing"
	"time"
)

func TestParseRangeUsesInclusiveEndDate(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	r, err := ParseRange("2026-11-01", "2026-11-27", loc, now)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := r.End.In(loc).Format("2006-01-02 15:04"), "2026-11-28 00:00"; got != want {
		t.Fatalf("end = %s, want %s", got, want)
	}
}

func TestParseRangeRejectsTooLargeRange(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	if _, err := ParseRange("2025-01-01", "2026-11-27", loc, now); err == nil {
		t.Fatal("expected oversized range error")
	}
}

func TestBucketRangeHandlesPartialEnd(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	r := Range{Start: time.Date(2026, 11, 27, 0, 0, 0, 0, loc), End: time.Date(2026, 11, 27, 12, 0, 0, 0, loc)}
	start, end := bucketRange(r)
	if start != "2026-11-27" || end != "2026-11-28" {
		t.Fatalf("unexpected bucket range: %s - %s", start, end)
	}
}

func TestChangePercent(t *testing.T) {
	if got := ChangePercent(15, 10); got != 50 {
		t.Fatalf("change = %v, want 50", got)
	}
	if got := ChangePercent(2, 0); got != 100 {
		t.Fatalf("zero-base change = %v, want 100", got)
	}
}
