//go:build integration

package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type realtimeBodyReads struct {
	prefix        string
	hashes, paths int
}

func (h *realtimeBodyReads) inspect(cmd redis.Cmder) {
	if len(cmd.Args()) < 2 {
		return
	}
	key, _ := cmd.Args()[1].(string)
	switch {
	case strings.HasPrefix(key, h.prefix+":session:") && cmd.Name() == "hgetall":
		h.hashes++
	case strings.HasPrefix(key, h.prefix+":session-pages:") && (cmd.Name() == "lrange" || cmd.Name() == "lindex"):
		h.paths++
	}
}

func (h *realtimeBodyReads) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *realtimeBodyReads) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		h.inspect(cmd)
		return next(ctx, cmd)
	}
}
func (h *realtimeBodyReads) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			h.inspect(cmd)
		}
		return next(ctx, cmds)
	}
}

func TestHotRealtimeIndexedPages(t *testing.T) {
	f := newSiteMetricsFixture(t)
	site := f.site(t, "UTC")
	client, prefix, hot := reportReadRedis(t)
	s := f.Store.WithHotReader(hot)
	ctx := t.Context()
	end := time.Now().UTC().Truncate(time.Minute)
	start, tied := end.Add(-5*time.Minute), end.Add(-time.Minute)
	const n = 10003
	const expiredIP = "192.0.2.123"
	index := fmt.Sprintf("%s:sessions:%d:active", prefix, site)
	key := func(i int) string { return fmt.Sprintf("s%05d", i) }
	hash := func(i int) string { return fmt.Sprintf("%s:session:%d:%s", prefix, site, key(i)) }
	cutoff, err := s.ipAddressCutoff(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	// 所有站内会话除首尾外同毫秒活动，且索引两端各有一条窗口外记录。
	for lo := 1; lo <= n; lo += 128 {
		pipe := client.Pipeline()
		for i := lo; i < min(lo+128, n+1); i++ {
			at := tied
			if i == 1 {
				at = start
			} else if i == n {
				at = end.Add(-time.Millisecond)
			}
			pipe.ZAdd(ctx, index, redis.Z{Score: float64(at.UnixMilli()), Member: key(i)})
			pipe.HSet(ctx, hash(i), "site_id", site, "visitor_key", "v", "started_at", at, "last_seen_at", at, "visitor_first_seen_at", at,
				"page_views", 1, "device", "desktop", "user_agent", "page-test", "ip_address", expiredIP, "ip_seen_ms", cutoff.Add(-time.Minute).UnixMilli())
			pipe.RPush(ctx, fmt.Sprintf("%s:session-pages:%d:%s", prefix, site, key(i)), "/entry", "/exit")
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pipe := client.Pipeline()
	pipe.ZAdd(ctx, index, redis.Z{Score: float64(start.Add(-time.Millisecond).UnixMilli()), Member: "before"}, redis.Z{Score: float64(end.UnixMilli()), Member: "after"})
	for at, hits := range map[time.Time]int{start: 1, tied: n - 1} {
		bucket := fmt.Sprintf("%d:%s", site, at.Format("200601021504"))
		pipe.HSet(ctx, prefix+":rt:"+bucket, "pv", hits, "visits", hits)
		for _, kind := range []string{"v", "i"} {
			pipe.PFAdd(ctx, prefix+":rt-hll:"+bucket+":"+kind, kind)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	reads := &realtimeBodyReads{prefix: prefix}
	client.AddHook(reads)
	base := Filter{SiteID: site, Timezone: "UTC", Now: end, Window: 5, PageSize: 25}
	run := func(t *testing.T, g Filter) Report {
		t.Helper()
		reads.hashes, reads.paths = 0, 0
		r, err := s.V2Report(ctx, ReportRealtime, g)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := json.Marshal(r)
		if err != nil || strings.Contains(string(wire), expiredIP) {
			t.Fatal("实时页不应返回已过期的地址")
		}
		return r
	}
	for _, page := range []int{1, 2, 400, 401, 402} {
		t.Run(fmt.Sprintf("page-%d", page), func(t *testing.T) {
			g := base
			g.Page = page
			r := run(t, g)
			first := n - (page-1)*g.PageSize
			want := max(0, min(g.PageSize, first))
			if reads.hashes != want || reads.paths != want || len(r.Rows) != want || r.TotalRows == nil || *r.TotalRows != n || r.Unavailable["total"] != "" {
				t.Fatalf("page %d: hash reads=%d path reads=%d rows=%d total=%v unavailable=%v; want %d rows/reads, total %d", page, reads.hashes, reads.paths, len(r.Rows), r.TotalRows, r.Unavailable, want, n)
			}
			for i, row := range r.Rows {
				if row.Key != key(first-i) || row.UserAgent != "page-test" || row.ExitPath != "/exit" {
					t.Fatalf("row %d: key=%s, want %s with its own details", i, row.Key, key(first-i))
				}
			}
		})
	}
	t.Run("filtered budget", func(t *testing.T) {
		g := base
		g.Device = "desktop"
		r := run(t, g)
		if reads.hashes != hotDetailScanLimit || r.TotalRows != nil || r.Unavailable["total"] != errDetailCoverage.Error() || len(r.Rows) != g.PageSize {
			t.Fatalf("filtered hash reads=%d rows=%d unavailable=%v", reads.hashes, len(r.Rows), r.Unavailable)
		}
	})
	t.Run("missing or moved page members", func(t *testing.T) {
		if err := client.Del(ctx, hash(3)).Err(); err != nil {
			t.Fatal(err)
		}
		if err := client.HSet(ctx, hash(2), "last_seen_at", tied.Add(time.Second)).Err(); err != nil {
			t.Fatal(err)
		}
		g := base
		g.Page = 401
		r := run(t, g)
		if len(r.Rows) != 1 || r.Rows[0].Key != key(1) || r.TotalRows != nil || r.Unavailable["total"] != errDetailCoverage.Error() || r.Coverage.State != "partial" || r.Summary.PV != n {
			t.Fatalf("missing page members: rows=%d unavailable=%v coverage=%v", len(r.Rows), r.Unavailable, r.Coverage)
		}
	})
	t.Run("missing index differs from empty window", func(t *testing.T) {
		if err := client.Del(ctx, index).Err(); err != nil {
			t.Fatal(err)
		}
		r := run(t, base)
		if len(r.Rows) != 0 || reads.hashes != 0 || r.TotalRows != nil || r.Unavailable["total"] != errDetailCoverage.Error() || r.Coverage.State != "partial" || r.Summary.PV != n {
			t.Fatalf("lost index: rows=%d unavailable=%v coverage=%v", len(r.Rows), r.Unavailable, r.Coverage)
		}
		g := base
		g.SiteID = f.site(t, "UTC")
		r = run(t, g)
		if len(r.Rows) != 0 || reads.hashes != 0 || r.TotalRows == nil || *r.TotalRows != 0 || r.Unavailable["total"] != "" || r.Summary.PV != 0 {
			t.Fatalf("empty site: rows=%d total=%v unavailable=%v", len(r.Rows), r.TotalRows, r.Unavailable)
		}
	})
}
