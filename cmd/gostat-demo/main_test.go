package main

import "testing"

func TestDemoTargetCheckedBeforeConnecting(t *testing.T) {
	for _, tt := range []struct {
		command, database, confirm string
		site                       int64
		dedicated, allowed         bool
	}{
		{"seed", "gostat_demo", "", 1, true, true},
		{"clean", "gostat", "", 1, false, false},
		{"reset", "gostat", "gostat:2", 1, false, false},
		{"seed", "gostat", "another:1", 1, false, false},
		{"seed", "dev", "dev:1", 1, false, true},
		{"status", "gostat", "", 1, false, true},
		{"status", "", "", 1, false, false},
		{"typo", "gostat_demo", "", 1, false, false},
		{"clean", "gostat_demo", "", 0, false, false},
	} {
		t.Run(tt.command+"_"+tt.database+"_"+tt.confirm, func(t *testing.T) {
			got, err := validateTarget(tt.command, "test@tcp(localhost)/"+tt.database, tt.site, tt.confirm)
			if got != tt.dedicated || (err == nil) != tt.allowed {
				t.Fatalf("dedicated=%v err=%v", got, err)
			}
		})
	}
}
