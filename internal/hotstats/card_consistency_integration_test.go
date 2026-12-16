//go:build integration

package hotstats

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

func TestNewHourContinuationKeepsHotCardComplete(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	site := strconv.FormatInt(f.event.SiteID, 10)
	base := time.Date(2026, 12, 16, 10, 50, 0, 0, time.UTC)
	f.store.now = func() time.Time { return base }

	first := f.event
	first.SiteTimezone, first.Time = "UTC", base
	first.EventID, first.PageViewID = "continuation-hour-view-1", "continuation-hour-page-1"
	first.SessionKey, first.VisitorKey, first.IPHash = "continuation-hour-session", "continuation-hour-visitor", "continuation-hour-ip"
	if err := f.store.ApplyPageView(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := first
	second.EventID, second.PageViewID, second.Time = "continuation-hour-view-2", "continuation-hour-page-2", base.Add(15*time.Minute)
	if err := f.store.ApplyPageView(ctx, second); err != nil {
		t.Fatal(err)
	}
	hourStart := second.Time.UTC().Truncate(time.Hour)
	zeroVisit, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, hourStart, hourStart.Add(time.Hour), "UTC", "hour")
	if err != nil || !zeroVisit.CardAvailable || zeroVisit.Visits != 0 || zeroVisit.CardSessions != 0 {
		t.Fatalf("continuation-only hour should be complete with zero sessions: hot=%+v err=%v", zeroVisit, err)
	}

	next := f.event
	next.SiteTimezone, next.Time = "UTC", base.Add(20*time.Minute)
	next.EventID, next.PageViewID = "continuation-hour-view-3", "continuation-hour-page-3"
	next.SessionKey, next.VisitorKey, next.IPHash = "continuation-hour-new-session", "continuation-hour-new-visitor", "continuation-hour-new-ip"
	if err := f.store.ApplyPageView(ctx, next); err != nil {
		t.Fatal(err)
	}

	got, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, hourStart, hourStart.Add(time.Hour), "UTC", "hour")
	if err != nil {
		t.Fatal(err)
	}
	if !got.CardAvailable || got.Visits != 1 || got.CardSessions != 1 || got.CardBounces != 1 {
		values, _ := f.store.client.HGetAll(ctx, f.store.key("agg", "hour", site, hourStart.Format("2006010215"))).Result()
		t.Fatalf("hour bucket created by continuation lost card completeness: hot=%+v values=%v", got, values)
	}
	f.flush.now = func() time.Time { return base.Add(time.Hour) }
	if _, err := f.flush.FlushOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var sessions, bounces int64
	err = f.db.QueryRowContext(ctx, `SELECT card_sessions,card_bounces FROM hourly_metrics
		WHERE site_id=? AND bucket_hour=?`, f.event.SiteID, hourStart).Scan(&sessions, &bounces)
	if err != nil || sessions != 1 || bounces != 1 {
		t.Fatalf("flushed hour card = %d/%d err=%v", sessions, bounces, err)
	}
}

func TestExpiredSessionMarkerStartsNewVisitWithoutBreakingCard(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	site := strconv.FormatInt(f.event.SiteID, 10)
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	f.store.now = func() time.Time { return base }

	first := f.event
	first.SiteTimezone, first.Time = "UTC", base
	first.EventID, first.PageViewID = "reused-marker-view-1", "reused-marker-page-1"
	first.SessionKey, first.VisitorKey, first.IPHash = "reused-marker-session", "reused-marker-visitor", "reused-marker-ip"
	if err := f.store.ApplyPageView(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := f.store.client.Del(ctx, f.store.key("session-active", site, first.SessionKey)).Err(); err != nil {
		t.Fatal(err)
	}

	second := first
	second.EventID, second.PageViewID, second.Time = "reused-marker-view-2", "reused-marker-page-2", base.Add(31*time.Minute)
	if err := f.store.ApplyPageView(ctx, second); err != nil {
		t.Fatal(err)
	}
	third := first
	third.EventID, third.PageViewID, third.Time = "reused-marker-view-3", "reused-marker-page-3", base.Add(32*time.Minute)
	if err := f.store.ApplyPageView(ctx, third); err != nil {
		t.Fatal(err)
	}

	day := base.Format(time.DateOnly)
	got, err := f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, base, base.Add(time.Hour), "UTC", "day")
	if err != nil {
		t.Fatal(err)
	}
	if !got.CardAvailable || got.PV != 3 || got.Visits != 2 || got.CardSessions != 2 || got.CardBounces != 1 {
		values, _ := f.store.client.HGetAll(ctx, f.store.key("agg", "day", site, day)).Result()
		t.Fatalf("expired marker created visit/card mismatch: hot=%+v values=%v", got, values)
	}

	leave := Event{
		SiteID: f.event.SiteID, SiteTimezone: "UTC", EventID: "reused-marker-leave",
		SessionKey: second.SessionKey, PageViewID: third.PageViewID,
		Time: third.Time.Add(5 * time.Second), DurationMS: 1500,
	}
	if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
		t.Fatal(err)
	}
	got, err = f.store.ReadSiteAggregateRange(ctx, f.event.SiteID, base, base.Add(time.Hour), "UTC", "day")
	if err != nil || !got.CardAvailable || got.CardClosed != 1 || got.CardDurationMS != 1500 {
		t.Fatalf("close after reused session = %+v err=%v", got, err)
	}
}

type countZScanHook struct {
	calls int
}

func (h *countZScanHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *countZScanHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if strings.EqualFold(cmd.Name(), "zscan") {
			h.calls++
		}
		return next(ctx, cmd)
	}
}

func (h *countZScanHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if strings.EqualFold(cmd.Name(), "zscan") {
				h.calls++
			}
		}
		return next(ctx, cmds)
	}
}

func TestBackfillFinalizesConsistentCardWithoutScan(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	f.store.now = func() time.Time { return base }
	if err := f.store.ApplyPageView(ctx, f.event); err != nil {
		t.Fatal(err)
	}
	site := strconv.FormatInt(f.event.SiteID, 10)
	dayKey := f.store.key("agg", "day", site, f.event.Time.Format(time.DateOnly))
	hourKey := f.store.key("agg", "hour", site, f.event.Time.UTC().Truncate(time.Hour).Format("2006010215"))
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key, "card_complete", "0").Err(); err != nil {
			t.Fatal(err)
		}
	}

	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12, MaxRetries: -1})
	defer reader.Close()
	hook := &countZScanHook{}
	reader.AddHook(hook)
	store := *f.store
	store.client = reader
	store.now = func() time.Time { return base.Add(5 * time.Minute) }
	result, err := store.BackfillCardSnapshots(ctx, []domain.Site{{ID: f.event.SiteID, Timezone: "UTC"}})
	if err != nil || result.Completed != 1 || result.Incomplete != 0 {
		t.Fatalf("consistent card backfill = %+v err=%v", result, err)
	}
	if hook.calls != 0 {
		t.Fatalf("consistent card still scanned active sessions: zscan=%d", hook.calls)
	}
}
