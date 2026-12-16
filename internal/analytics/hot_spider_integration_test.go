//go:build integration

package analytics

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/hotstats"
	"gostat/internal/repository/mariadb"
)

func TestHotSpiderPersistedAndLiveUnion(t *testing.T) {
	ctx := t.Context()
	dsn, addr := os.Getenv("GOSTAT_TEST_DB_DSN"), os.Getenv("GOSTAT_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("Redis and MariaDB test backends required")
	}
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	rc := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	t.Cleanup(func() { rc.Close() })
	prefix := "gostat:test:" + rand.Text()
	clearHot := func(ctx context.Context) {
		keys, err := rc.Keys(ctx, prefix+":*").Result()
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) > 0 {
			if err := rc.Del(ctx, keys...).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { clearHot(context.Background()) })
	res, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at) VALUES('spiders','spiders.test','Asia/Shanghai',?,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	site, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"spider_daily", "spider_words", "spider_members", "spider_rollup_state", "spider_events"} {
			if _, err := db.Exec("DELETE FROM "+table+" WHERE site_id=?", site); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.Exec("DELETE FROM sites WHERE id=?", site); err != nil {
			t.Error(err)
		}
	})
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	today := dateAt(now, loc)
	yesterday := today.AddDate(0, 0, -1)
	h := hotstats.New(rc, hotstats.Options{Prefix: prefix})
	s := NewWithBaseURL(db, "").WithHotReader(h).EnableHLLOnly()
	fl := hotstats.NewFlusher(rc, db, prefix).SetTiming(0, time.Second)
	filter := Filter{SiteID: site, Timezone: loc.String(), Start: yesterday.Format(time.DateOnly), End: today.Format(time.DateOnly), Now: now}
	view := func(id, bot, path, ip string, at time.Time) {
		t.Helper()
		if err := h.ApplySpiderEvent(ctx, hotstats.Event{SiteID: site, SiteTimezone: loc.String(), EventID: id, Browser: bot, Path: path, IPHash: ip, Time: at}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(f Filter) Report {
		t.Helper()
		r, err := s.SpiderReport(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	flush := func() {
		t.Helper()
		if _, err := fl.FlushOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check := func(phase string) {
		t.Helper()
		r := read(filter)
		want := SpiderSummary{CrawlerTypes: 2, CrawlCount: 4, CrawlPages: 2, CrawlerIPs: 1}
		if r.Spider == nil || *r.Spider != want || r.SpiderRuleVersion != domain.RobotRuleVersion || len(r.Rows) != 2 || len(r.Unavailable) != 0 {
			t.Fatalf("%s: spider=%+v rule=%q rows=%+v unavailable=%v", phase, r.Spider, r.SpiderRuleVersion, r.Rows, r.Unavailable)
		}
		if row := r.Rows[0]; row.Label != "Alpha" || row.CrawlCount != 3 || row.CrawlPages != 2 || row.CrawlerIPs != 1 || row.Share != 0.75 || row.StartedAt != yesterday.UTC().Format(time.RFC3339Nano) || row.EndedAt != today.Add(time.Minute).UTC().Format(time.RFC3339Nano) {
			t.Fatalf("%s Alpha: %+v", phase, row)
		}
	}
	view("1", "Alpha", "/shared", "shared", yesterday)
	view("2", "Alpha", "/other", "", today.Add(time.Minute))
	view("3", "Alpha", "/shared", "shared", today)
	view("4", "Beta", "/shared", "shared", today)
	view("4", "Beta", "/shared", "shared", today)
	check("before flush")
	flush()
	check("after flush")
	// 不增加抓取，再投递一次相同的脏桶。
	keys, err := rc.Keys(ctx, fmt.Sprintf("%s:spider:%d:*", prefix, site)).Result()
	if err != nil || len(keys) != 3 {
		t.Fatalf("snapshot keys=%d: %v", len(keys), err)
	}
	dirty := prefix + ":dirty:replay"
	for _, k := range keys {
		if err := rc.SAdd(ctx, dirty, k).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := rc.ZAdd(ctx, prefix+":dirty:index", redis.Z{Member: dirty, Score: 0}).Err(); err != nil {
		t.Fatal(err)
	}
	flush()
	check("replay")
	clearHot(ctx)
	check("SQL only")
	f := filter
	f.Browser = "Alpha"
	r := read(f)
	if len(r.Rows) != 1 || r.Spider == nil || r.Spider.CrawlCount != 3 || r.Spider.CrawlerTypes != 1 {
		t.Fatalf("browser filter: %+v", r)
	}
	f.Device = "mobile"
	r = read(f)
	if r.Unavailable["spider"] != "joint_dimension_unavailable" || r.Unavailable["rows"] != "joint_dimension_unavailable" || r.Spider != nil || len(r.Rows) != 0 {
		t.Fatalf("unsupported filters: %+v", r)
	}
	// 遗留次数不能作为零个身份参与并集。
	if _, err := db.ExecContext(ctx, `INSERT INTO spider_daily(site_id,bucket_date,browser,crawls,first_at,last_at) VALUES(?,?,'Old',7,?,?)`, site, filter.Start, yesterday.UTC(), yesterday.UTC()); err != nil {
		t.Fatal(err)
	}
	r = read(filter)
	if r.Spider == nil || r.Spider.CrawlCount != 11 || r.Spider.CrawlerTypes != 3 || r.Rows[0].EndedAt == "" || r.Unavailable["spider.crawl_pages"] != "spider_identity_unavailable" || r.Unavailable["spider.crawler_ips"] != "spider_identity_unavailable" {
		t.Fatalf("count-only history: %+v", r)
	}
	// Redis 不可读时仍能使用 SQL，不能把没有落库记录解释成零抓取。
	closed := redis.NewClient(&redis.Options{Addr: addr, DB: 12})
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	offline := NewWithBaseURL(db, "").WithHotReader(hotstats.New(closed, hotstats.Options{Prefix: prefix}))
	f = filter
	f.Browser = "Alpha"
	r, err = offline.SpiderReport(ctx, f)
	if err != nil || r.Spider == nil || r.Spider.CrawlCount != 3 || r.Spider.CrawlPages != 2 || r.Coverage.State != "partial" || r.Unavailable["spider.live"] != "spider_hot_unavailable" {
		t.Fatalf("SQL fallback: %+v, %v", r, err)
	}
	f.Browser = "absent"
	r, err = offline.SpiderReport(ctx, f)
	if err != nil || r.Spider != nil || r.Unavailable["spider"] != "spider_hot_unavailable" {
		t.Fatalf("empty fallback: %+v, %v", r, err)
	}
	// 支持旧字典/位图数据库，升级后的事件即使晚到也不与旧明细混淆。
	if _, err := db.ExecContext(ctx, "UPDATE spider_daily SET hot_generation=NULL,hot_crawls=0,page_covered=NULL,ip_covered=NULL WHERE site_id=? AND browser='Alpha'", site); err != nil {
		t.Fatal(err)
	}
	f.Browser = "alpha"
	view("5", "Alpha", "/shared", "shared", today)
	r = read(f)
	if r.Spider == nil || r.Spider.CrawlCount != 4 || r.Spider.CrawlPages != 2 || r.Spider.CrawlerIPs != 1 || len(r.Unavailable) != 0 {
		t.Fatalf("legacy bitmaps + live: %+v", r)
	}
	flush()
	clearHot(ctx)
	r = read(f)
	if r.Spider == nil || r.Spider.CrawlCount != 4 || r.Spider.CrawlPages != 2 || r.Spider.CrawlerIPs != 1 {
		t.Fatalf("upgraded SQL: %+v", r)
	}

	for _, kind := range []string{"page", "ip"} {
		name := "Limit-" + kind
		f := filter
		f.Browser = name
		add := func(i int, id string) {
			path, ip := "/common", "common"
			if kind == "page" {
				path = fmt.Sprintf("/p/%d", i)
			} else {
				ip = fmt.Sprintf("i%d", i)
			}
			view(name+id, name, path, ip, today)
		}
		for i := range 512 {
			add(i, fmt.Sprint(i))
		}
		add(0, "repeat")
		r := read(f)
		if r.Spider == nil || r.Spider.CrawlCount != 513 || len(r.Unavailable) != 0 || kind == "page" && r.Spider.CrawlPages != 512 || kind == "ip" && r.Spider.CrawlerIPs != 512 {
			t.Fatalf("%s at cap: %+v", kind, r)
		}
		add(512, "overflow")
		add(513, "overflow2")
		keys, err := rc.Keys(ctx, fmt.Sprintf("%s:spider:%d:*", prefix, site)).Result()
		if err != nil || len(keys) != 1 {
			t.Fatalf("%s keys: %v, %v", kind, keys, err)
		}
		sizeField := "p_size"
		unknown, known := "spider.crawl_pages", "spider.crawler_ips"
		if kind == "ip" {
			sizeField = "i_size"
			unknown, known = known, unknown
		}
		n, err := rc.HGet(ctx, keys[0], sizeField).Int()
		if err != nil || n != 512 {
			t.Fatalf("%s retained members=%d, %v", kind, n, err)
		}
		fields, err := rc.HLen(ctx, keys[0]).Result()
		if err != nil || fields > 2*513+16 {
			t.Fatalf("%s hash size=%d, %v", kind, fields, err)
		}
		for _, phase := range []string{"hot", "persisted"} {
			if phase == "persisted" {
				flush()
				clearHot(ctx)
			}
			r = read(f)
			if r.Spider == nil || r.Spider.CrawlCount != 515 || r.Unavailable[unknown] != "spider_identity_unavailable" || r.Unavailable[known] != "" || kind == "page" && r.Spider.CrawlerIPs != 1 || kind == "ip" && r.Spider.CrawlPages != 1 {
				t.Fatalf("%s %s: %+v", phase, kind, r)
			}
		}
	}
	var raw int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM spider_events WHERE site_id=?", site).Scan(&raw); err != nil || raw != 0 {
		t.Fatalf("unexpected raw spider events: %d, %v", raw, err)
	}
	// 旧热桶与 SQL 中已经落库的三次抓取重叠。升级后只能再计一次，不能补造旧身份。
	oldBrowser := "Upgrade"
	oldHash := fmt.Sprintf("%x", sha256.Sum256([]byte(oldBrowser)))
	oldKey := fmt.Sprintf("%s:spider:%d:%s:%s", prefix, site, filter.End, oldHash)
	if _, err := db.ExecContext(ctx, `INSERT INTO spider_daily(site_id,bucket_date,browser,crawls,first_at,last_at) VALUES(?,?,?,3,?,?)`, site, filter.End, oldBrowser, today.UTC(), today.UTC()); err != nil {
		t.Fatal(err)
	}
	if err := rc.HSet(ctx, oldKey, "bucket_date", filter.End, "browser", oldBrowser, "browser_hash", oldHash, "crawls", 3, "first_at", today.UTC().Format(time.RFC3339Nano), "last_at", today.UTC().Format(time.RFC3339Nano)).Err(); err != nil {
		t.Fatal(err)
	}
	f = filter
	f.Browser = oldBrowser
	view("upgrade", oldBrowser, "/new", "new", today.Add(time.Minute))
	for _, phase := range []string{"upgrade live", "upgrade flush", "upgrade cold"} {
		if phase == "upgrade flush" {
			flush()
		}
		if phase == "upgrade cold" {
			clearHot(ctx)
		}
		r = read(f)
		if r.Spider == nil || r.Spider.CrawlCount != 4 || r.Unavailable["spider.crawl_pages"] == "" || r.Unavailable["spider.crawler_ips"] == "" {
			t.Fatalf("%s: %+v", phase, r)
		}
	}
	// 检查实际 Flusher 请求：抓取不同事件但成员相同不能重扫；只新增页面时不读 IP。
	probe := &spiderFlushProbe{}
	rc.AddHook(probe)
	probeFlush := func(want ...string) {
		t.Helper()
		probe.fields = nil
		flush()
		if !slices.Equal(probe.fields, want) {
			t.Fatalf("flush member reads %v, want %v", probe.fields, want)
		}
	}
	view("inc1", "Increment", "/first", "ip", today)
	probeFlush("p#1", "i#1")
	view("inc2", "Increment", "/first", "ip", today)
	probeFlush()
	view("inc3", "Increment", "/second", "ip", today)
	probeFlush("p#2")
	var pc, ic, c int
	if err := db.QueryRowContext(ctx, "SELECT hot_page_pos,hot_ip_pos,crawls FROM spider_daily WHERE site_id=? AND bucket_date=? AND browser='Increment'", site, filter.End).Scan(&pc, &ic, &c); err != nil || pc != 2 || ic != 1 || c != 3 {
		t.Fatalf("member cursors=%d/%d, crawls=%d, %v", pc, ic, c, err)
	}
}

type spiderFlushProbe struct{ fields []string }

func (p *spiderFlushProbe) DialHook(next redis.DialHook) redis.DialHook { return next }
func (p *spiderFlushProbe) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (p *spiderFlushProbe) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, c redis.Cmder) error {
		if len(c.Args()) >= 2 && strings.Contains(fmt.Sprint(c.Args()[1]), ":spider:") {
			if c.Name() == "hgetall" {
				p.fields = append(p.fields, "HGETALL")
			}
			if c.Name() == "hmget" {
				for _, v := range c.Args()[2:] {
					field := fmt.Sprint(v)
					if strings.HasPrefix(field, "i#") || strings.HasPrefix(field, "p#") {
						p.fields = append(p.fields, field)
					}
				}
			}
		}
		return next(ctx, c)
	}
}
