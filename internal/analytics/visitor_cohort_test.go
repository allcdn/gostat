package analytics

import (
	"testing"
	"time"

	"gostat/internal/hotstats"
)

func TestCohortDistributionFallsBackToClassifiedDays(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 2)
	days := cohortRange{
		start.Format(dateLayout): {
			VisitorDay: hotstats.VisitorDay{
				PV: 4, UV: 3, Visits: 4,
				Groups: [2]hotstats.VisitorGroup{
					{PV: 3, UV: 2, Visits: 3},
					{PV: 1, UV: 1, Visits: 1},
				},
			},
		},
		end.AddDate(0, 0, -1).Format(dateLayout): {
			VisitorDay: hotstats.VisitorDay{
				PV: 6, UV: 4, Visits: 6,
				Groups: [2]hotstats.VisitorGroup{
					{PV: 2, UV: 1, Visits: 2},
					{PV: 4, UV: 3, Visits: 4},
				},
			},
		},
	}
	fresh, old, available, exact := days.distribution(start, end, 7)
	if !available || exact || fresh != 3 || old != 4 {
		t.Fatalf("distribution: fresh=%d old=%d available=%v exact=%v", fresh, old, available, exact)
	}
}

func TestCohortDistributionRejectsIncompleteDay(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	days := cohortRange{
		start.Format(dateLayout): {
			VisitorDay: hotstats.VisitorDay{
				PV: 4, UV: 3, Visits: 4,
				Groups: [2]hotstats.VisitorGroup{
					{PV: 1, UV: 1, Visits: 1},
					{PV: 1, UV: 1, Visits: 1},
				},
			},
		},
	}
	if fresh, old, available, exact := days.distribution(start, end, 4); available || exact || fresh != 0 || old != 0 {
		t.Fatalf("incomplete distribution: fresh=%d old=%d available=%v exact=%v", fresh, old, available, exact)
	}
}
