package mariadb

import (
	"testing"
	"time"
)

func TestParsePartitionBoundary(t *testing.T) {
	date, err := parsePartitionBoundary("'2027-04-01'", false)
	if err != nil || !date.Equal(time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("date boundary=%v err=%v", date, err)
	}
	datetime, err := parsePartitionBoundary("'2027-04-01 00:00:00'", true)
	if err != nil || !datetime.Equal(time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("datetime boundary=%v err=%v", datetime, err)
	}
	if _, err := parsePartitionBoundary("MAXVALUE", true); err == nil {
		t.Fatal("accepted MAXVALUE as a dated partition boundary")
	}
}

func TestPartitionBoundarySQL(t *testing.T) {
	boundary := time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC)
	if got := partitionBoundary(timePartitionTable{}, boundary); got != "'2027-05-01'" {
		t.Fatalf("date boundary SQL=%q", got)
	}
	if got := partitionBoundary(timePartitionTable{datetime: true}, boundary); got != "'2027-05-01 00:00:00'" {
		t.Fatalf("datetime boundary SQL=%q", got)
	}
}

func TestDailyPartitionDefinition(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	if got := dailyPartition(timePartitionTable{}, day); got != "PARTITION p20261208 VALUES LESS THAN ('2026-12-09')" {
		t.Fatalf("daily date partition=%q", got)
	}
	if got := dailyPartition(timePartitionTable{datetime: true}, day); got != "PARTITION p20261208 VALUES LESS THAN ('2026-12-09 00:00:00')" {
		t.Fatalf("daily datetime partition=%q", got)
	}
	if got := historyPartition(timePartitionTable{}, day); got != "PARTITION p_before_20261208 VALUES LESS THAN ('2026-12-08')" {
		t.Fatalf("history partition=%q", got)
	}
}

func TestDailyPartitionHorizon(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 30, 0, 0, time.FixedZone("CST", 8*60*60))
	horizon := dailyPartitionHorizon(now)
	want := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	if !horizon.Equal(want) {
		t.Fatalf("horizon=%s want=%s", horizon, want)
	}
	if got := dailyToday(horizon); !got.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("today=%s", got)
	}
}

func TestDailyPartitionName(t *testing.T) {
	for value, want := range map[string]bool{
		"p20261208":       true,
		"p202612":         false,
		"p_before_202612": false,
		"pMAXVALUE":       false,
		"p20261308":       true,
		"p20261208_extra": false,
		"20261208":        false,
	} {
		if got := isDailyPartitionName(value); got != want {
			t.Fatalf("isDailyPartitionName(%q)=%v want=%v", value, got, want)
		}
	}
}

func TestQuotePartitionIdentifier(t *testing.T) {
	if got := quoteIdentifier("metric_identity_days"); got != "`metric_identity_days`" {
		t.Fatalf("identifier=%q", got)
	}
	if got := quoteIdentifier("bad`name"); got != "`bad``name`" {
		t.Fatalf("escaped identifier=%q", got)
	}
}
