//go:build integration

package hotstats

import (
	"context"
	"fmt"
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

func TestBackfillReconcilesCorruptedCardFromActiveSessions(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	siteID := f.event.SiteID
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	f.store.now = func() time.Time { return base }

	pages := func(session, visitor, ip string, count int) []Event {
		events := make([]Event, 0, count)
		for i := range count {
			event := f.event
			event.SiteTimezone, event.SessionKey, event.VisitorKey, event.IPHash = "UTC", session, visitor, ip
			event.EventID = session + "-event-" + strconv.Itoa(i)
			event.PageViewID = session + "-page-" + strconv.Itoa(i)
			event.Time = base.Add(time.Duration(i) * time.Minute)
			events = append(events, event)
		}
		return events
	}
	multi := pages("reconcile-multi", "reconcile-visitor-a", "reconcile-ip-a", 2)
	one := pages("reconcile-one", "reconcile-visitor-b", "reconcile-ip-b", 1)
	for _, event := range append(multi, one...) {
		if err := f.store.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	leaves := []Event{
		{EventID: "reconcile-leave-a", SessionKey: multi[0].SessionKey, PageViewID: multi[1].PageViewID,
			Time: multi[1].Time.Add(5 * time.Second), DurationMS: 1500},
		{EventID: "reconcile-leave-b", SessionKey: one[0].SessionKey, PageViewID: one[0].PageViewID,
			Time: one[0].Time.Add(5 * time.Second), DurationMS: 2500},
	}
	for _, leave := range leaves {
		leave.SiteID, leave.SiteTimezone = siteID, "UTC"
		if err := f.store.ApplyPageLeave(ctx, leave); err != nil {
			t.Fatal(err)
		}
	}

	site := strconv.FormatInt(siteID, 10)
	dayKey := f.store.key("agg", "day", site, base.Format(time.DateOnly))
	hourKey := f.store.key("agg", "hour", site, base.UTC().Truncate(time.Hour).Format("2006010215"))
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key,
			"card_sessions", 1, "card_multi_sessions", 0, "card_closed", 0, "card_duration_ms", 0,
			"card_complete", 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	before, err := f.store.ReadSiteAggregateRange(ctx, siteID, base, base.Add(time.Hour), "UTC", "day")
	if err != nil || before.CardAvailable {
		t.Fatalf("corrupted card unexpectedly available: %+v err=%v", before, err)
	}

	store := *f.store
	store.now = func() time.Time { return base.Add(10 * time.Minute) }
	result, err := store.BackfillCardSnapshots(ctx, []domain.Site{{ID: siteID, Timezone: "UTC"}})
	if err != nil || result.Completed != 1 || result.Incomplete != 0 {
		t.Fatalf("card reconciliation = %+v err=%v", result, err)
	}
	after, err := store.ReadSiteAggregateRange(ctx, siteID, base, base.Add(time.Hour), "UTC", "day")
	if err != nil || !after.CardAvailable || after.Visits != 2 || after.CardSessions != 2 ||
		after.CardBounces != 1 || after.CardClosed != 2 || after.CardDurationMS != 4000 {
		t.Fatalf("reconciled card = %+v err=%v", after, err)
	}
}

func TestBackfillReconciliationAbortsOnConcurrentCardChange(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	siteID := f.event.SiteID
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	f.store.now = func() time.Time { return base }

	first := f.event
	first.SiteTimezone, first.Time = "UTC", base
	first.SessionKey, first.VisitorKey, first.IPHash = "race-reconcile-a", "race-reconcile-va", "race-reconcile-ia"
	first.EventID, first.PageViewID = "race-reconcile-a-view", "race-reconcile-a-page"
	second := first
	second.SessionKey, second.VisitorKey, second.IPHash = "race-reconcile-b", "race-reconcile-vb", "race-reconcile-ib"
	second.EventID, second.PageViewID, second.Time = "race-reconcile-b-view", "race-reconcile-b-page", base.Add(time.Minute)
	for _, event := range []Event{first, second} {
		if err := f.store.ApplyPageView(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	site := strconv.FormatInt(siteID, 10)
	dayKey := f.store.key("agg", "day", site, base.Format(time.DateOnly))
	hourKey := f.store.key("agg", "hour", site, base.UTC().Truncate(time.Hour).Format("2006010215"))
	for _, key := range []string{dayKey, hourKey} {
		if err := f.store.client.HSet(ctx, key,
			"card_sessions", 1, "card_multi_sessions", 0, "card_closed", 0, "card_duration_ms", 0,
			"card_complete", 0).Err(); err != nil {
			t.Fatal(err)
		}
	}

	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12, MaxRetries: -1})
	defer reader.Close()
	reader.AddHook(&interleavedZScan{after: func() {
		live := first
		live.SessionKey, live.VisitorKey, live.IPHash = "race-reconcile-live", "race-reconcile-vlive", "race-reconcile-ilive"
		live.EventID, live.PageViewID, live.Time = "race-reconcile-live-view", "race-reconcile-live-page", base.Add(2*time.Minute)
		if err := f.store.ApplyPageView(ctx, live); err != nil {
			t.Error(err)
		}
	}})
	store := *f.store
	store.client = reader
	store.now = func() time.Time { return base.Add(10 * time.Minute) }
	result, err := store.BackfillCardSnapshots(ctx, []domain.Site{{ID: siteID, Timezone: "UTC"}})
	if err != nil || result.Incomplete != 1 || result.Completed != 0 {
		t.Fatalf("concurrent reconciliation = %+v err=%v", result, err)
	}
	for _, key := range []string{dayKey, hourKey} {
		values, err := f.store.client.HMGet(ctx, key, "visits", "card_sessions", "card_complete").Result()
		if err != nil || fmt.Sprint(values[0]) != "3" || fmt.Sprint(values[1]) != "2" || fmt.Sprint(values[2]) != "0" {
			t.Fatalf("concurrent reconciliation changed corrupted card: %v err=%v", values, err)
		}
	}
}
