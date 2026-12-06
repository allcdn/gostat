//go:build integration

package mariadb

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestApplyCustomEventReplay(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := Migrate(ctx, store.db); err != nil {
		t.Fatal(err)
	}
	key, err := randomHex(16)
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('custom event replay','replay.example','UTC',?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, key)
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, query := range []string{
			"DELETE FROM conversion_facts WHERE site_id=?",
			"DELETE FROM event_facts WHERE site_id=?",
			"DELETE FROM sites WHERE id=?",
		} {
			if _, err := store.db.ExecContext(ctx, query, siteID); err != nil {
				t.Error(err)
			}
		}
	}()

	event := IngestEvent{SiteID: siteID, EventKey: "checkout", EventName: "custom_event",
		ConversionKey: "purchase", ConversionStep: 1, Time: time.Now().UTC(), VisitorKey: "visitor", SessionKey: "session"}
	for i, delivery := range []struct {
		id   string
		want int
	}{{"first", 1}, {"first", 1}, {"second", 2}} {
		event.EventID = delivery.id
		if err := store.ApplyCustomEvent(ctx, event); err != nil {
			t.Fatal(err)
		}
		var events, conversions int
		err := store.db.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM event_facts WHERE site_id=?),
			(SELECT COUNT(*) FROM conversion_facts WHERE site_id=? AND conversion_key=?)`,
			siteID, siteID, event.ConversionKey).Scan(&events, &conversions)
		if err != nil {
			t.Fatal(err)
		}
		if events != delivery.want || conversions != delivery.want {
			t.Fatalf("delivery %d: events=%d conversions=%d, want %d each", i+1, events, conversions, delivery.want)
		}
	}
}
