package hotstats

import "testing"

func TestReadCardSnapshotRequiresExplicitCompleteMarker(t *testing.T) {
	valid := map[string]string{
		"card_complete":       "1",
		"card_sessions":       "3",
		"card_multi_sessions": "1",
		"card_closed":         "2",
		"card_duration_ms":    "4500",
	}
	if got, ok := readCardSnapshot(valid); !ok || got.sessions != 3 || got.bounces != 2 || got.closed != 2 || got.durationMS != 4500 {
		t.Fatalf("complete snapshot = %+v, ok=%v", got, ok)
	}
	for _, complete := range []string{"", "0", "legacy"} {
		values := map[string]string{}
		for key, value := range valid {
			values[key] = value
		}
		if complete == "" {
			delete(values, "card_complete")
		} else {
			values["card_complete"] = complete
		}
		if got, ok := readCardSnapshot(values); ok || got != (cardSnapshot{}) {
			t.Fatalf("card_complete=%q accepted: %+v, ok=%v", complete, got, ok)
		}
	}
}
