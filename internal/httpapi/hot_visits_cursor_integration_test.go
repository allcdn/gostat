//go:build integration

package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/analytics"
	"gostat/internal/hotstats"
)

func TestHotVisitsCursorAPI(t *testing.T) {
	addr := os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GOSTAT_TEST_REDIS_ADDR is not set")
	}
	db, _ := bootstrapTestStore(t)
	_, session := reportTestSession(t, db)
	ctx := t.Context()
	if _, err := db.DB().ExecContext(ctx, "UPDATE sites SET timezone='UTC' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	t.Cleanup(func() { client.Close() })
	prefix := fmt.Sprintf("visits-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var cursor uint64
		for {
			keys, next, err := client.Scan(cleanup, cursor, prefix+":*", 256).Result()
			if err != nil {
				t.Error(err)
				return
			}
			if len(keys) != 0 {
				if err := client.Unlink(cleanup, keys...).Err(); err != nil {
					t.Error(err)
					return
				}
			}
			if next == 0 {
				return
			}
			cursor = next
		}
	})
	// 日期边界用例同时写入前一日、当日和次日的会话。
	hot := hotstats.New(client, hotstats.Options{Prefix: prefix, DetailTTL: 48 * time.Hour})
	server := httptest.NewServer((&Server{Store: db, Analytics: analytics.NewWithBaseURL(db.DB(), "").EnableHLLOnly().WithHotReader(hot)}).Handler())
	t.Cleanup(server.Close)
	day := time.Now().UTC().Truncate(24 * time.Hour)
	at := day.Add(10 * time.Hour)
	view := func(id int, stamp time.Time, device string) {
		t.Helper()
		key := fmt.Sprintf("%064x", id)
		visitor := key
		if id == 7 {
			visitor = fmt.Sprintf("%064x", 1)
		}
		if err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: 1, SiteTimezone: "UTC", Time: stamp, EventID: key, PageViewID: key,
			VisitorKey: visitor, SessionKey: key, Device: device, IPAddress: "192.0.2.1", IPHash: "test-ip", Path: "/entry", SourceType: "search", SearchKeyword: "query"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int{1, 2, 3, 4, 5, 6} {
		device := "mobile"
		if id%2 == 0 {
			device = "desktop"
		}
		stamp := at
		if id == 1 {
			stamp = stamp.Add(900 * time.Microsecond)
		}
		view(id, stamp, device)
	}
	view(7, day, "mobile")
	view(8, day.AddDate(0, 0, 1), "mobile")
	view(9, day.Add(-time.Millisecond), "mobile")
	key := fmt.Sprintf("%064x", 1)
	if err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: 1, SiteTimezone: "UTC", Time: at.Add(950 * time.Microsecond), EventID: "another-pv", PageViewID: "another-pv", VisitorKey: key, SessionKey: key, Device: "mobile", IPAddress: "192.0.2.1", IPHash: "test-ip", Path: "/second", SourceType: "internal"}); err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateSite(ctx, 1, "other", "other.test", "UTC", strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	private, err := db.DB().ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('private','private.test','UTC',REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`)
	if err != nil {
		t.Fatal(err)
	}
	privateID, err := private.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if err := hot.ApplyPageView(ctx, hotstats.Event{SiteID: other.ID, SiteTimezone: "UTC", Time: at.Add(time.Minute),
		EventID: "other", PageViewID: "other", VisitorKey: "other", SessionKey: "other", Device: "mobile", IPHash: "other",
		SourceType: "search", SearchKeyword: "query"}); err != nil {
		t.Fatal(err)
	}
	get := func(t *testing.T, kind string, site int64, cursor, device string, wantStatus int, page ...int) analytics.Report {
		t.Helper()
		q := url.Values{"site_id": {strconv.FormatInt(site, 10)}, "start": {day.Format(time.DateOnly)}, "end": {day.Format(time.DateOnly)}, "page_size": {"2"}, "device": {device}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		if len(page) != 0 {
			q.Set("page", strconv.Itoa(page[0]))
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/admin/v2/report/"+kind+"?"+q.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: "gostat_session", Value: session})
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != wantStatus {
			t.Fatalf("cursor set=%t device=%q: HTTP %d, want %d", cursor != "", device, resp.StatusCode, wantStatus)
		}
		var out analytics.Report
		if wantStatus == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
		} else if wantStatus == http.StatusUnprocessableEntity {
			var body struct {
				Error string `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Error != "page_seek_unavailable" {
				t.Fatalf("seek failure: code=%q err=%v", body.Error, err)
			}
		}
		return out
	}
	request := func(t *testing.T, cursor, device string, status int, page ...int) analytics.Report {
		t.Helper()
		return get(t, analytics.ReportVisits, 1, cursor, device, status, page...)
	}
	sameKeys := func(a, b analytics.ReportRow) bool { return a.Key == b.Key }
	for _, tc := range []struct {
		name, device string
		pages        [][]int
		total        int64
	}{
		{"unfiltered", "", [][]int{{6, 5}, {4, 3}, {2, 1}, {7}}, 7},
		{"filtered", "mobile", [][]int{{5, 3}, {1, 7}}, 4},
		{"no matches", "tablet", [][]int{nil}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cursor := ""
			for i, ids := range tc.pages {
				out := request(t, cursor, tc.device, http.StatusOK)
				var got, want []string
				for _, row := range out.Rows {
					got = append(got, row.Key)
				}
				for _, id := range ids {
					want = append(want, fmt.Sprintf("%064x", id))
				}
				if !slices.Equal(got, want) || (out.NextCursor == "") != (i+1 == len(tc.pages)) || out.TotalRows == nil || *out.TotalRows != tc.total {
					t.Fatalf("page %d: keys=%v next=%t total=%v; want keys=%v total=%d", i+1, got, out.NextCursor != "", out.TotalRows, want, tc.total)
				}
				for _, kind := range []string{analytics.ReportVisits, analytics.ReportRecentSearch} {
					jump := get(t, kind, 1, "", tc.device, http.StatusOK, i+1)
					if !slices.EqualFunc(jump.Rows, out.Rows, sameKeys) || (jump.NextCursor == "") != (out.NextCursor == "") || (jump.CurrentCursor == "") != (len(want) == 0) {
						t.Fatalf("%s numbered page %d: wrong keys or boundaries", kind, i+1)
					}
					if jump.CurrentCursor != "" {
						again := get(t, kind, 1, jump.CurrentCursor, tc.device, http.StatusOK, 501)
						if !slices.EqualFunc(again.Rows, jump.Rows, sameKeys) || again.CurrentCursor != jump.CurrentCursor || again.NextCursor != jump.NextCursor {
							t.Fatalf("%s page %d failed to reload", kind, i+1)
						}
					}
				}
				if tc.device != "" {
					var pv, uv, ip int64
					if tc.device == "mobile" {
						pv, uv, ip = 5, 3, 1
					}
					if out.Summary.PV != pv || out.Summary.UV != uv || out.Summary.IP != ip || out.Summary.Visits != tc.total || out.Unavailable["summary"] != "" {
						t.Fatalf("page %d: got PV/UV/IP/visits %d/%d/%d/%d, want %d/%d/%d/%d", i+1, out.Summary.PV, out.Summary.UV, out.Summary.IP, out.Summary.Visits, pv, uv, ip, tc.total)
					}
				}
				if cursor != "" {
					again := request(t, cursor, tc.device, http.StatusOK)
					if again.NextCursor != out.NextCursor || !slices.EqualFunc(again.Rows, out.Rows, func(a, b analytics.ReportRow) bool { return a.Key == b.Key }) {
						t.Fatal("replaying a cursor changed its page")
					}
				}
				cursor = out.NextCursor
			}
			for _, kind := range []string{analytics.ReportVisits, analytics.ReportRecentSearch} {
				past := get(t, kind, 1, "", tc.device, http.StatusOK, len(tc.pages)+1)
				if past.Rows == nil || len(past.Rows) != 0 || past.CurrentCursor != "" || past.NextCursor != "" {
					t.Fatalf("%s returned a page past the end", kind)
				}
			}
		})
	}
	for _, kind := range []string{analytics.ReportVisits, analytics.ReportRecentSearch} {
		first := get(t, kind, other.ID, "", "mobile", http.StatusOK, 1)
		if len(first.Rows) != 1 || first.Rows[0].Key != "other" {
			t.Fatalf("%s wrong site", kind)
		}
		get(t, kind, privateID, first.CurrentCursor, "mobile", http.StatusForbidden, 2)
		get(t, kind, 1, "", "mobile", http.StatusBadRequest, 501)
	}
	for _, invalid := range []string{"not-a-cursor", strings.Repeat("a", 513), base64.RawURLEncoding.EncodeToString([]byte(at.Format(time.RFC3339Nano) + "|0"))} {
		request(t, invalid, "", http.StatusBadRequest)
	}
	t.Run("legacy visitor fields", func(t *testing.T) {
		old := at.Add(-24 * time.Hour).Format(time.RFC3339Nano)
		pipe := client.Pipeline()
		for _, id := range []int{5, 6} {
			key := fmt.Sprintf("%064x", id)
			pipe.HDel(ctx, prefix+":session:1:"+key, "visitor_first_seen_at")
			if id == 5 {
				pipe.Set(ctx, prefix+":visitor-first:1:"+key, old, time.Minute)
			} else {
				pipe.Del(ctx, prefix+":visitor-first:1:"+key)
				pipe.HSet(ctx, prefix+":visitor:1:"+key, "first_seen", old)
			}
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
		page := request(t, "", "", http.StatusOK)
		if len(page.Rows) != 2 {
			t.Fatal("missing legacy rows")
		}
		for _, row := range page.Rows {
			if row.VisitorType != "old" || row.FirstSeenAt != old || row.ExitPath != "/entry" || row.IPDisplay != "" {
				t.Fatal("visit pagination changed session fields or IP privacy")
			}
		}
	})
	index := prefix + ":sessions:1:active"
	t.Run("removed or moved anchor", func(t *testing.T) {
		first := request(t, "", "", http.StatusOK)
		jump := request(t, "", "", http.StatusOK, 2)
		if len(first.Rows) != 2 || first.NextCursor == "" {
			t.Fatal("missing anchor")
		}
		key := first.Rows[1].Key
		if err := client.PExpire(ctx, prefix+":session:1:"+key, time.Millisecond).Err(); err != nil {
			t.Fatal(err)
		}
		gone, err := client.PExpire(ctx, prefix+":session:1:"+fmt.Sprintf("%064x", 4), time.Millisecond).Result()
		if err != nil || !gone {
			t.Fatal("could not expire next detail", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			n, err := client.Exists(ctx, prefix+":session:1:"+key, prefix+":session:1:"+fmt.Sprintf("%064x", 4)).Result()
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("detail TTL did not elapse")
			}
			time.Sleep(time.Millisecond)
		}
		expired := request(t, first.NextCursor, "", http.StatusOK)
		if len(expired.Rows) != 2 || expired.Rows[0].Key != fmt.Sprintf("%064x", 3) || expired.Rows[1].Key != fmt.Sprintf("%064x", 2) || expired.TotalRows != nil || expired.Unavailable["total"] == "" {
			t.Fatal("expired detail masked later rows or returned a false total")
		}
		for _, kind := range []string{analytics.ReportVisits, analytics.ReportRecentSearch} {
			get(t, kind, 1, "", "", http.StatusUnprocessableEntity, 2)
		}
		if err := client.ZRem(ctx, index, key).Err(); err != nil {
			t.Fatal(err)
		}
		view(10, at, "desktop")
		for _, moved := range []bool{false, true} {
			if moved {
				if err := client.ZAdd(ctx, index, redis.Z{Member: key, Score: float64(at.Add(time.Minute).UnixMilli())}).Err(); err != nil {
					t.Fatal(err)
				}
			}
			page := request(t, first.NextCursor, "", http.StatusOK)
			if len(page.Rows) != 2 || page.Rows[0].Key != fmt.Sprintf("%064x", 3) || page.Rows[1].Key != fmt.Sprintf("%064x", 2) {
				t.Fatalf("moved=%t: lost position after anchor changed", moved)
			}
			reload := request(t, jump.CurrentCursor, "", http.StatusOK, 17)
			if !slices.EqualFunc(reload.Rows, expired.Rows, sameKeys) {
				t.Fatal("current cursor lost its boundary after first row expired")
			}
		}
	})
	t.Run("sparse filter past scan budget", func(t *testing.T) {
		// 首批一万个同分会话都不匹配，唯一命中在更早的位置。
		stamp := at.Add(time.Hour)
		for start := 0; start < 10000; start += 250 {
			pipe := client.Pipeline()
			members := make([]redis.Z, 0, 250)
			for i := start; i < start+250; i++ {
				key := fmt.Sprintf("%064x", 1000+i)
				members = append(members, redis.Z{Member: key, Score: float64(stamp.UnixMilli())})
				pipe.HSet(ctx, prefix+":session:1:"+key, "started_at", stamp.Format(time.RFC3339Nano), "last_seen_at", stamp.Format(time.RFC3339Nano), "device", "desktop", "source_type", "search", "search_keyword", "query")
			}
			pipe.ZAdd(ctx, index, members...)
			pipe.ZAdd(ctx, prefix+":recent-search:1", members...)
			if _, err := pipe.Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
		view(11, at, "tablet")
		for _, kind := range []string{analytics.ReportVisits, analytics.ReportRecentSearch} {
			get(t, kind, 1, "", "tablet", http.StatusUnprocessableEntity, 2)
			deep := get(t, kind, 1, "", "", http.StatusOK, 500)
			if len(deep.Rows) != 2 || deep.Rows[0].Key != fmt.Sprintf("%064x", 10001) || deep.Rows[1].Key != fmt.Sprintf("%064x", 10000) {
				t.Fatalf("%s deep page returned the wrong rows", kind)
			}
		}
		first := request(t, "", "tablet", http.StatusOK)
		if len(first.Rows) != 0 || first.NextCursor == "" || first.TotalRows != nil || first.Unavailable["total"] == "" {
			t.Fatal("scan limit incorrectly reported exhaustion or an exact total")
		}
		second := request(t, first.NextCursor, "tablet", http.StatusOK)
		if len(second.Rows) != 1 || second.Rows[0].Key != fmt.Sprintf("%064x", 11) || second.NextCursor != "" {
			t.Fatal("match beyond scan limit was lost or repeated")
		}
		t.Run("browser", func(t *testing.T) {
			if os.Getenv("GOSTAT_TEST_VISITS_BROWSER") != "1" {
				t.Skip("set GOSTAT_TEST_VISITS_BROWSER=1 with Playwright installed")
			}
			cmd := exec.CommandContext(t.Context(), "node", "-e", visitsBrowserCheck)
			cmd.Env = append(os.Environ(), "VISITS_ORIGIN="+server.URL, "VISITS_DATE="+day.Format(time.DateOnly), "VISITS_SESSION="+session)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("sparse browser pagination: %v: %s", err, out)
			}
		})
	})
}

// 浏览器使用同一个隔离服务和登录态，不模拟报表接口或下一页数据。
const visitsBrowserCheck = `
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CHROME_BIN});
  try {
    const origin = process.env.VISITS_ORIGIN, day = process.env.VISITS_DATE;
    const context = await browser.newContext();
    await context.addCookies([{name:'gostat_session', value:process.env.VISITS_SESSION, url:origin}]);
    const page = await context.newPage();
    page.setDefaultTimeout(10000);
    const report = () => page.waitForResponse(r => new URL(r.url()).pathname === '/api/admin/v2/report/visits');
    const check = async (action, expected) => {
      const [response] = await Promise.all([report(), action()]);
      assert.equal(response.status(), 200);
      assert.equal(new URL(response.url()).searchParams.get('device'),'tablet');
      const data = await response.json();
      assert.equal(data.rows.length, expected);
      await page.locator('.visits-pagination').filter({hasText:'当前页 '+expected+' 条记录'}).waitFor();
      assert.equal(await page.locator('[data-visits-page=next]').isEnabled(), Boolean(data.next_cursor));
      return data;
    };
    const path = '/analysis/traffic/visits?site=1&device=tablet&start='+day+'&end='+day;
    const first = await check(() => page.goto(origin+path), 0);
    assert.ok(first.next_cursor);
    const next = () => page.locator('[data-visits-page=next]').click();
    const second = await check(next,1);
    assert.equal(second.rows[0].key, 'b'.padStart(64,'0'));
    assert.equal(new URL(page.url()).searchParams.get('cursor'),first.next_cursor);
    const previous = await check(() => page.locator('[data-visits-page=previous]').click(),0);
    assert.equal(previous.next_cursor,first.next_cursor);
    assert.equal((await check(next,1)).rows[0].key,second.rows[0].key);

    for (const [route, kind] of [['traffic/visits','visits'], ['source/recent-search','recent_search']]) {
      const endpoint = '/api/admin/v2/report/'+kind;
      let requests = 0;
      const count = req => { if (new URL(req.url()).pathname === endpoint) requests++; };
      page.on('request', count);
      const numbered = async (action, n, cursor = null) => {
        const previousCount = requests;
        const [resp] = await Promise.all([page.waitForResponse(r => new URL(r.url()).pathname === endpoint), action()]);
        assert.equal(resp.status(), 200);
        const params = new URL(resp.url()).searchParams;
        assert.equal(params.get('cursor'), cursor);
        if (!cursor) assert.equal(params.get('page'), String(n));
        const result = await resp.json(), size = Number(params.get('page_size'));
        assert.equal(result.rows[0].key, (10999-(n-1)*size).toString(16).padStart(64,'0'));
        assert.ok(result.current_cursor);
        await page.locator('.visits-pagination .pagination-position').filter({hasText:'第 '+n+' '}).waitFor();
        assert.equal(new URL(page.url()).searchParams.get('cursor'), result.current_cursor);
        assert.equal(requests-previousCount, 1);
        return result.current_cursor;
      };
      const fifth = await numbered(() => page.goto(origin+'/analysis/'+route+'?site=1&start='+day+'&end='+day+'&page=5'), 5);
      await numbered(() => page.reload(), 5, fifth);
      for (const n of [4,3,2]) await numbered(() => page.locator('[data-visits-page=previous]').click(), n);
      page.off('request', count);
    }
  } finally { await browser.close(); }
})().catch(e => { console.error(e.message); process.exitCode=1; });
`
