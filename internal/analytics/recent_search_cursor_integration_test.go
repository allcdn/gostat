//go:build integration

package analytics

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/hotstats"
)

func TestHotRecentSearchCursor(t *testing.T) {
	f := newSiteMetricsFixture(t)
	client, prefix, hot := reportReadRedis(t)
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
	for _, tc := range []struct{ name, device string }{{"all", ""}, {"filtered", "desktop"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			site := f.site(t, "UTC")
			filter := Filter{SiteID: site, Timezone: "UTC", Start: at.Format(dateLayout), End: at.Format(dateLayout), Device: tc.device, PageSize: 2}
			put := func(key, device string, stamp time.Time) {
				t.Helper()
				if err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: site, SiteTimezone: "UTC", Time: stamp, EventID: key, PageViewID: key,
					SessionKey: key, VisitorKey: key, IPHash: key, SourceType: "search", SearchKeyword: "query", Device: device}); err != nil {
					t.Fatal(err)
				}
			}
			for i, key := range []string{"a", "b", "c", "d"} {
				put(key, "desktop", at.Add(time.Duration(9-i)*100*time.Microsecond))
			}
			put("0", "desktop", at.Add(-time.Millisecond))
			if tc.device != "" {
				put("z", "mobile", at)
			}
			page := func(f Filter, more bool, keys ...string) Report {
				t.Helper()
				r, err := store.V2Report(ctx, ReportRecentSearch, f)
				var got []string
				for _, row := range r.Rows {
					got = append(got, row.Key)
				}
				if err != nil || !slices.Equal(got, keys) || (r.NextCursor != "") != more || r.Unavailable["rows"] != "" {
					t.Fatalf("keys=%v more=%t unavailable=%v err=%v; want %v more=%t", got, r.NextCursor != "", r.Unavailable, err, keys, more)
				}
				return r
			}
			first := page(filter, true, "d", "c")
			if first.TotalRows == nil || *first.TotalRows != 5 {
				t.Fatalf("first total: %v", first.TotalRows)
			}
			stamp, key, err := decodeHotCursor(ReportRecentSearch, first.NextCursor)
			if err != nil || stamp.UnixMilli() != at.UnixMilli() || key != "c" {
				t.Fatalf("first anchor=%v/%s err=%v", stamp, key, err)
			}
			for _, kind := range []string{ReportRecentSearch, ReportVisits} {
				bad := filter
				bad.Cursor = first.NextCursor
				if kind == ReportRecentSearch {
					bad.Cursor = encodeHotCursor(ReportVisits, at, "c")
				}
				if _, err := store.V2Report(ctx, kind, bad); !errors.Is(err, ErrInvalidFilter) {
					t.Fatalf("%s accepted foreign cursor: %v", kind, err)
				}
			}
			pageTwo := filter
			pageTwo.Page = 2
			jump := page(pageTwo, true, "b", "a")
			if jump.CurrentCursor == "" || jump.Rows[0].Rank != 3 {
				t.Fatal("missing page start or wrong rank after seek")
			}
			put("e", "desktop", at)
			put("new", "desktop", at.Add(time.Minute))
			reload := pageTwo
			reload.Cursor, reload.Page = jump.CurrentCursor, 501
			again := page(reload, true, "b", "a")
			if again.Rows[0].Rank != 3 || again.CurrentCursor != jump.CurrentCursor || again.NextCursor != jump.NextCursor {
				t.Fatal("reload changed the rank or boundaries after newer inserts")
			}
			pageTwo.Cursor = first.NextCursor
			second := page(pageTwo, true, "b", "a")
			index := fmt.Sprintf("%s:recent-search:%d", prefix, site)
			if err := client.ZRem(ctx, index, key).Err(); err != nil {
				t.Fatal(err)
			}
			if err := client.Del(ctx, fmt.Sprintf("%s:session:%d:%s", prefix, site, key)).Err(); err != nil {
				t.Fatal(err)
			}
			if again := page(pageTwo, true, "b", "a"); again.NextCursor != second.NextCursor {
				t.Fatal("replaying a cursor after anchor expiry moved the next boundary")
			}
			pageTwo.Cursor = second.NextCursor
			page(pageTwo, false, "0")
			if err := client.Del(ctx, fmt.Sprintf("%s:session:%d:0", prefix, site)).Err(); err != nil {
				t.Fatal(err)
			}
			r, err := store.V2Report(ctx, ReportRecentSearch, pageTwo)
			if err != nil || len(r.Rows) != 0 || r.TotalRows != nil || r.NextCursor != "" || r.Unavailable["rows"] != errDetailCoverage.Error() || r.Unavailable["total"] != errDetailCoverage.Error() {
				t.Fatalf("missing next-page hash: rows=%d next=%t unavailable=%v err=%v", len(r.Rows), r.NextCursor != "", r.Unavailable, err)
			}
		})
	}
}

type searchHashReads struct{ total, largest int }

func (h *searchHashReads) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *searchHashReads) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "hgetall" {
			h.total++
			h.largest = max(1, h.largest)
		}
		return next(ctx, cmd)
	}
}
func (h *searchHashReads) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		n := 0
		for _, cmd := range cmds {
			if cmd.Name() == "hgetall" {
				n++
			}
		}
		h.total += n
		h.largest = max(h.largest, n)
		return next(ctx, cmds)
	}
}

func TestHotRecentSearchPageReadBound(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	client, prefix, hot := reportReadRedis(t)
	store := f.Store.EnableHLLOnly().WithHotReader(hot)
	ctx := t.Context()
	at := f.day.Add(time.Minute)
	index := fmt.Sprintf("%s:recent-search:%d", prefix, site)
	const count = 400
	pipe := client.Pipeline()
	for i := range count {
		key := fmt.Sprintf("%03d", i)
		device := "mobile"
		if i%3 == 0 {
			device = "desktop"
		}
		pipe.ZAdd(ctx, index, redis.Z{Member: key, Score: float64(at.UnixMilli())})
		pipe.HSet(ctx, fmt.Sprintf("%s:session:%d:%s", prefix, site, key), "started_at", at.Format(time.RFC3339Nano), "source_type", "search", "search_keyword", "query", "device", device)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	hook := &searchHashReads{}
	client.AddHook(hook)
	filter := Filter{SiteID: site, Timezone: "UTC", Start: at.Format(dateLayout), End: at.Format(dateLayout), Page: 3, PageSize: 150}
	r, err := store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(r.Rows) != 100 || r.Rows[0].Key != "099" || r.Rows[99].Key != "000" || r.NextCursor != "" || r.TotalRows == nil || *r.TotalRows != count {
		t.Fatalf("deep page: rows=%d total=%v cursor=%t err=%v", len(r.Rows), r.TotalRows, r.NextCursor != "", err)
	}
	if hook.total != 100 || hook.largest > hotstats.VisitBatchSize {
		t.Fatalf("deep page loaded %d hashes; largest batch=%d; want only 100 page hashes", hook.total, hook.largest)
	}
	filter.Page = 1
	*hook = searchHashReads{}
	r, err = store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(r.Rows) != 150 || r.NextCursor == "" || hook.total > 151 || hook.largest > hotstats.VisitBatchSize {
		t.Fatalf("large page: rows=%d next=%t reads=%+v err=%v", len(r.Rows), r.NextCursor != "", hook, err)
	}
	filter.Device, filter.PageSize = "desktop", 50
	*hook = searchHashReads{}
	r, err = store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(r.Rows) != 50 || r.Rows[49].Key != "252" || r.NextCursor == "" || r.TotalRows == nil || *r.TotalRows != 134 ||
		hook.total != count || hook.largest > hotstats.VisitBatchSize {
		t.Fatalf("filtered first page: rows=%d total=%v reads=%+v err=%v", len(r.Rows), r.TotalRows, hook, err)
	}
	filter.Cursor, filter.Page = r.NextCursor, 2
	*hook = searchHashReads{}
	r, err = store.V2Report(ctx, ReportRecentSearch, filter)
	if err != nil || len(r.Rows) != 50 || r.Rows[0].Key != "249" || r.Rows[49].Key != "102" || r.NextCursor == "" ||
		hook.total >= count || hook.largest > hotstats.VisitBatchSize {
		t.Fatalf("filtered cursor: rows=%d reads=%+v err=%v", len(r.Rows), hook, err)
	}
}

func TestDetailPageStorageFailures(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	f.exec(t, `INSERT INTO sessions(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,source_type,entry_source_type,entry_search_keyword,ip_hash,ip_version)
		VALUES(?,'legacy','visitor',?,?,'/entry','search','search','query','ip',4)`, site, f.day, f.day)
	filter := Filter{SiteID: site, Timezone: "UTC", Start: f.day.Format(dateLayout), End: f.day.Format(dateLayout), Page: 1}
	noreader := f.Store.EnableHLLOnly()
	for _, kind := range []string{ReportVisits, ReportRecentSearch} {
		if _, err := noreader.V2Report(t.Context(), kind, filter); !errors.Is(err, ErrPageSeekUnavailable) {
			t.Errorf("%s consulted legacy rows without its hot reader: %v", kind, err)
		}
	}
	view, release, err := f.Store.readSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	p := detailPage{seek: true}
	for _, query := range []string{
		"SELECT seq FROM seq_1_to_15000 WHERE MOD(seq,5999)=0 LIMIT 2",
		"SELECT seq FROM seq_1_to_15000 ORDER BY (seq*13 MOD 127) LIMIT 4",
	} {
		var n int
		err := view.reader().QueryRowContext(t.Context(), p.boundSQL(query)).Scan(&n)
		if err = p.checkSQL(t.Context(), view, err); !errors.Is(err, ErrPageSeekUnavailable) {
			t.Fatalf("partial result (%d) or interrupted sort: %v", n, err)
		}
	}
}
