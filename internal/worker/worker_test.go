package worker

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

type leaveCall struct {
	siteID                      int64
	analyticsEpoch              uint64
	sessionKey, pageID, eventID string
	duration                    int64
	scroll                      int
	received                    time.Time
}

type recordingStore struct {
	ingestStore
	views  []mariadb.IngestEvent
	leaves []leaveCall
	err    error
}

func (s *recordingStore) ApplyPageView(_ context.Context, ev mariadb.IngestEvent) error {
	s.views = append(s.views, ev)
	return s.err
}

func (s *recordingStore) ApplySessionPageLeave(_ context.Context, site int64, epoch uint64, session, page, event string, duration int64, scroll int, received time.Time) error {
	s.leaves = append(s.leaves, leaveCall{site, epoch, session, page, event, duration, scroll, received})
	return s.err
}

func TestLeaveReplaysWithSessionAndReceivedTime(t *testing.T) {
	s := &recordingStore{err: driver.ErrBadConn}
	c := Consumer{Store: s}
	msg := redis.XMessage{Values: map[string]any{
		"site_id": "17", "analytics_epoch": "3", "event_name": "page_leave", "event_id": "leave-1",
		"session_key": "session-1", "page_view_id": "page-1", "duration_ms": "3100", "scroll_depth": "43",
		"time": "2025-12-02T00:05:00.123456+08:00", "client_time": "2020-01-01T00:00:00Z",
	}}
	if err := c.Handle(t.Context(), msg); !errors.Is(err, driver.ErrBadConn) {
		t.Fatalf("first delivery error = %v", err)
	}
	s.err = nil
	if err := c.Handle(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	want := leaveCall{17, 3, "session-1", "page-1", "leave-1", 3100, 43, time.Date(2025, 12, 1, 16, 5, 0, 123456000, time.UTC)}
	if len(s.leaves) != 2 || s.leaves[0] != want || s.leaves[1] != want {
		t.Fatalf("leave calls = %+v, want twice %+v", s.leaves, want)
	}
}

func TestRobotLeaveIsAcknowledgedWithoutStorage(t *testing.T) {
	s := &recordingStore{err: driver.ErrBadConn}
	msg := redis.XMessage{Values: map[string]any{
		"site_id": "17", "analytics_epoch": "3", "event_name": "page_leave", "event_id": "leave-1",
		"session_key": "session-1", "page_view_id": "page-1", "is_robot": "true",
		"time": "2025-12-02T00:05:00Z",
	}}
	if err := (Consumer{Store: s}).Handle(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if len(s.leaves) != 0 || len(s.views) != 0 {
		t.Fatalf("robot leave reached storage: leaves=%d views=%d", len(s.leaves), len(s.views))
	}
}

func TestStaleSiteEpochIsAcknowledged(t *testing.T) {
	for _, eventName := range []string{"page_view", "page_leave"} {
		t.Run(eventName, func(t *testing.T) {
			s := &recordingStore{err: mariadb.ErrStaleSiteEpoch}
			err := (Consumer{Store: s}).Handle(t.Context(), redis.XMessage{Values: map[string]any{
				"site_id": "17", "analytics_epoch": "2", "event_name": eventName,
				"time": "2025-12-02T00:05:00Z", "session_key": "session-1", "page_view_id": "page-1",
			}})
			if err != nil {
				t.Fatalf("stale %s returned %v, want acknowledged", eventName, err)
			}
		})
	}
}

func TestViewPassesStreamTimezone(t *testing.T) {
	s := &recordingStore{}
	c := Consumer{Store: s}
	msg := redis.XMessage{Values: map[string]any{
		"site_id": "17", "event_name": "page_view", "time": "2025-12-01T16:05:00Z",
	}}
	for _, want := range []string{"", "Asia/Shanghai"} {
		if want != "" {
			msg.Values["timezone"] = want
		}
		if err := c.Handle(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
		if got := s.views[len(s.views)-1].Timezone; got != want {
			t.Fatalf("timezone = %q, want %q", got, want)
		}
	}
}

func TestViewPassesUserAgentFromStream(t *testing.T) {
	s := &recordingStore{}
	const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36"
	msg := redis.XMessage{Values: map[string]any{
		"site_id": "17", "event_name": "page_view", "time": "2025-12-01T16:05:00Z", "user_agent": userAgent,
	}}
	if err := (Consumer{Store: s}).Handle(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if len(s.views) != 1 || s.views[0].UserAgent != userAgent {
		t.Fatalf("user agent = %q, want %q", s.views[0].UserAgent, userAgent)
	}
}

func TestOnlyLeaveWithMissingPageSignalsShortRetry(t *testing.T) {
	missing := fmt.Errorf("private-test-marker: %w", sql.ErrNoRows)
	for _, tc := range []struct {
		name, event, page string
		storeErr          error
		wantPending       bool
	}{
		{"leave before view", "page_leave", "page-1", missing, true},
		{"missing page ID", "page_leave", "", missing, false},
		{"other query missing a row", "page_view", "page-1", missing, false},
		{"connection failure", "page_leave", "page-1", driver.ErrBadConn, false},
		{"merged or ignored leave", "page_leave", "page-1", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Consumer{Store: &recordingStore{err: tc.storeErr}}
			err := c.Handle(t.Context(), redis.XMessage{Values: map[string]any{
				"site_id": "1", "time": "2025-12-01T16:05:00Z", "session_key": "s",
				"event_name": tc.event, "page_view_id": tc.page,
			}})
			if errors.Is(err, domain.ErrPageViewPending) != tc.wantPending {
				t.Fatalf("pending classification = %v, want %v", err, tc.wantPending)
			}
			if tc.wantPending {
				if !errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "private-test-marker") {
					t.Fatalf("expected a redacted missing-row error, got %v", err)
				}
			} else if err != tc.storeErr {
				t.Fatalf("other store result changed: %v", err)
			}
		})
	}
}

func TestLeaveRejectsInvalidEnvelope(t *testing.T) {
	for _, field := range []string{"time", "session_key", "site_id", "event_name"} {
		t.Run(field, func(t *testing.T) {
			s := &recordingStore{}
			msg := redis.XMessage{Values: map[string]any{
				"site_id": "1", "time": "2025-12-01T16:05:00Z", "session_key": "session-1", "event_name": "page_leave",
			}}
			if field == "session_key" {
				delete(msg.Values, field)
			} else {
				msg.Values[field] = "private-test-marker"
			}
			if err := (Consumer{Store: s}).Handle(t.Context(), msg); err == nil || strings.Contains(err.Error(), "private-test-marker") {
				t.Fatalf("invalid %s did not produce a redacted error", field)
			}
			if len(s.leaves) != 0 {
				t.Fatalf("invalid %s reached storage", field)
			}
		})
	}
}
