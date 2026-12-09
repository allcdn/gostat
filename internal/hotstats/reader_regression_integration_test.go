//go:build integration

package hotstats

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type corruptMerge struct{ client redis.UniversalClient }

type sessionReadBatches struct {
	sizes      []int
	standalone int
}

func (h *sessionReadBatches) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *sessionReadBatches) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "hgetall" || cmd.Name() == "lrange" {
			h.standalone++
		}
		return next(ctx, cmd)
	}
}
func (h *sessionReadBatches) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		n := 0
		for _, c := range cmds {
			if c.Name() == "hgetall" {
				n++
			}
		}
		if n > 0 {
			h.sizes = append(h.sizes, n)
		}
		return next(ctx, cmds)
	}
}

func TestSessionBatchReadsAreBounded(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	site := strconv.FormatInt(f.event.SiteID, 10)
	at := f.event.Time
	stamp := at.Format(time.RFC3339Nano)
	pipe := f.store.client.Pipeline()
	const count = 2*VisitBatchSize + 1
	for i := range count {
		key := fmt.Sprintf("%04d", i)
		pipe.ZAdd(ctx, f.store.key("sessions", site, "active"), redis.Z{Member: key, Score: float64(at.UnixMilli())})
		pipe.HSet(ctx, f.store.key("session", site, key), "started_at", stamp, "last_seen_at", stamp, "visitor_first_seen_at", stamp, "visitor_key", key)
		pipe.RPush(ctx, f.store.key("session-pages", site, key), "/one", "/two")
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12})
	defer reader.Close()
	h := &sessionReadBatches{}
	reader.AddHook(h)
	s := New(reader, Options{Prefix: f.store.prefix})
	rows, err := s.ReadSessions(ctx, f.event.SiteID, at, at, count)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != count || h.standalone != 0 || len(h.sizes) != 3 || h.sizes[0] != 128 || h.sizes[1] != 128 || h.sizes[2] != 1 {
		t.Fatalf("rows=%d, standalone=%d, batch sizes=%v", len(rows), h.standalone, h.sizes)
	}
	for i, r := range rows {
		if r.SessionKey != fmt.Sprintf("%04d", count-1-i) || len(r.Pages) != 2 {
			t.Fatal("批读改变了同毫秒排序或丢失访问路径")
		}
	}
}

func (h corruptMerge) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h corruptMerge) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			if err := h.corrupt(ctx, cmd); err != nil {
				return err
			}
		}
		return next(ctx, cmds)
	}
}
func (h corruptMerge) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if err := h.corrupt(ctx, cmd); err != nil {
			return err
		}
		return next(ctx, cmd)
	}
}

func (h corruptMerge) corrupt(ctx context.Context, cmd redis.Cmder) error {
	if cmd.Name() == "pfcount" && len(cmd.Args()) > 2 {
		return h.client.Set(ctx, cmd.Args()[1].(string), "invalid HLL", time.Minute).Err()
	}
	return nil
}

func TestRealtimeSnapshotDoesNotMixNewWritesIntoWindow(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	e := f.event
	start := e.Time.Truncate(time.Minute).Add(-29 * time.Minute)
	end := start.Add(30 * time.Minute)
	write := func(at time.Time, id string) {
		t.Helper()
		e.Time, e.EventID, e.PageViewID = at, id, id
		if err := f.store.ApplyPageView(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	write(start, "first")
	write(end.Add(-time.Minute), "last")
	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12})
	defer reader.Close()
	key := f.store.key("rt", strconv.FormatInt(e.SiteID, 10), start.Format("200601021504"))
	writes := 0
	reader.AddHook(interleavedRead{key: key, after: func() {
		writes++
		e.SessionKey, e.VisitorKey, e.IPHash = "other", "other", "other"
		write(start, "late")
	}})
	got, err := New(reader, Options{Prefix: f.store.prefix}).ReadRealtime(ctx, e.SiteID, start, end)
	if err != nil || writes != 1 || got.PV != 2 || got.UV != 1 || got.IP != 1 || got.Visits != 1 || len(got.Points) != 30 {
		t.Fatalf("首个窗口 PV/UV/IP/访问次数=%d/%d/%d/%d, 分钟=%d, 写入=%d, err=%v", got.PV, got.UV, got.IP, got.Visits, len(got.Points), writes, err)
	}
	if got.Points[0].PV != 1 || got.Points[0].UV != 1 || got.Points[1].PV != 0 || got.Points[29].UV != 1 {
		t.Fatal("分钟数据未按同一快照补齐")
	}
	got, err = f.store.ReadRealtime(ctx, e.SiteID, start, end)
	if err != nil || got.PV != 3 || got.UV != 2 || got.IP != 2 || got.Visits != 2 {
		t.Fatalf("下次读取未反映新增流量: %+v, %v", got, err)
	}
}

func TestReaderPropagatesPFCountFailures(t *testing.T) {
	f := newPipelineFixture(t)
	e := f.event
	ctx := t.Context()
	site := strconv.FormatInt(e.SiteID, 10)
	if err := f.store.ApplyPageView(ctx, e); err != nil {
		t.Fatal(err)
	}
	start := e.Time.Truncate(time.Minute)
	reader := redis.NewClient(&redis.Options{Addr: os.Getenv("GOSTAT_TEST_REDIS_ADDR"), DB: 12})
	defer reader.Close()
	reader.AddHook(corruptMerge{f.store.client})
	s := New(reader, Options{Prefix: f.store.prefix})
	if _, err := s.ReadRealtime(ctx, e.SiteID, start, start.Add(2*time.Minute)); err == nil {
		t.Error("realtime merge failure returned success")
	}
	if err := f.store.client.Set(ctx, f.store.key("hll", site, e.Time.Format(time.DateOnly), "i", "site"), "invalid HLL", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadSiteAggregateRange(ctx, e.SiteID, e.Time, e.Time.Add(time.Minute), "UTC", "day"); err == nil {
		t.Error("aggregate bucket failure returned success")
	}
	e.EventID, e.SiteTimezone, e.Browser = "spider", "UTC", "test spider"
	if err := f.store.ApplySpiderEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	keys, err := f.store.client.Keys(ctx, f.store.key("spider", site, "*", "*")).Result()
	if err != nil || len(keys) != 1 {
		t.Fatalf("spider fixtures=%d, %v", len(keys), err)
	}
	if err := f.store.client.HSet(ctx, keys[0], "i#1", "invalid digest").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadSpider(ctx, e.SiteID, start, start.Add(time.Minute)); err == nil {
		t.Error("spider IP failure returned success")
	}
}

func TestRecentSearchBackfillUsesEntryTime(t *testing.T) {
	f := newPipelineFixture(t)
	ctx := t.Context()
	start := f.event.Time.Add(-20 * time.Minute)
	end := start.Add(5 * time.Minute)
	view := func(session, keyword string, delta time.Duration) {
		t.Helper()
		e := f.event
		e.Time, e.SessionKey, e.VisitorKey = start.Add(delta), session, session
		e.EventID = fmt.Sprintf("%s-%d", session, delta)
		e.PageViewID = e.EventID
		e.SourceType, e.SearchKeyword = "search", keyword
		if keyword == "" {
			e.SourceType = "internal"
		}
		if err := f.store.ApplyPageView(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	view("before", "older", -time.Minute)
	view("at-start", "alpha", 0)
	view("later", "beta", time.Minute)
	view("at-end", "outside", 5*time.Minute)
	view("before", "", 2*time.Minute)
	view("at-start", "", 10*time.Minute)
	index := f.store.key("recent-search", strconv.FormatInt(f.event.SiteID, 10))
	if err := f.store.client.Del(ctx, index).Err(); err != nil {
		t.Fatal(err)
	}
	first, total, err := f.store.ReadRecentSearchSessions(ctx, f.event.SiteID, start, end, "", 1, 0)
	if err != nil || total != 2 || len(first) != 1 || first[0].SessionKey != "later" {
		t.Fatalf("cold index did not sort by entry, total=%d, %v", total, err)
	}
	if err := f.store.client.Del(ctx, index).Err(); err != nil {
		t.Fatal(err)
	}
	for _, query := range []struct {
		keyword string
		offset  int
		want    string
		total   int64
	}{
		{"alpha", 0, "at-start", 1}, {"", 0, "later", 2}, {"", 1, "at-start", 2}, {"outside", 0, "", 0}, {"older", 0, "", 0},
	} {
		rows, total, err := f.store.ReadRecentSearchSessions(ctx, f.event.SiteID, start, end, query.keyword, 1, query.offset)
		if err != nil || total != query.total || (query.want == "" && len(rows) != 0) || (query.want != "" && (len(rows) != 1 || rows[0].SessionKey != query.want)) {
			t.Errorf("keyword=%q offset=%d rows=%d total=%d want=%s/%d, %v", query.keyword, query.offset, len(rows), total, query.want, query.total, err)
		}
	}
	before, total, err := f.store.ReadRecentSearchSessions(ctx, f.event.SiteID, start.Add(-2*time.Minute), start, "", 1, 0)
	if err != nil || total != 1 || len(before) != 1 || before[0].SessionKey != "before" {
		t.Fatalf("earlier entry lost after backfill, total=%d, %v", total, err)
	}
}
