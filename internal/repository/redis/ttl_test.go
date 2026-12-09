package redisrepo

import (
	"testing"
	"time"
)

func TestTTLForKeyUsesSeparatedLifetimes(t *testing.T) {
	policy := TTLPolicy{
		DetailTTL:    24 * time.Hour,
		AggregateTTL: 6 * time.Hour,
		DedupeTTL:    time.Hour,
	}
	tests := map[string]time.Duration{
		"gostat:event:2:event-1":               time.Hour,
		"gostat:agg:day:2:2026-12-09":          6 * time.Hour,
		"gostat:hll:2:2026-12-09:v:site":       6 * time.Hour,
		"gostat:hll:2:all:v:site":              30 * 24 * time.Hour,
		"gostat:session:2:session-1":           24 * time.Hour,
		"gostat:recent-search:2":               24 * time.Hour,
		"gostat:visitor-baseline:2:2026-12-09": 7 * 24 * time.Hour,
		"gostat:rt:2:202612091200":             time.Hour,
		"gostat:site:public-key":               0,
	}
	for key, want := range tests {
		got, ok := ttlForKey(key, policy)
		if want == 0 {
			if ok {
				t.Errorf("%s unexpectedly has a TTL policy", key)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%s TTL = %s/%v, want %s", key, got, ok, want)
		}
	}
}
