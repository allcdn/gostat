package spiderstats

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Snapshot 是单个 Redis 键生命周期的累计值；成员是字典摘要，不是逐次抓取明细。
type Snapshot struct {
	Day, Browser, Generation       string
	Crawls, PageCovered, IPCovered int64
	First, Last                    time.Time
	PageDigests, IPDigests         []string
	PageCount, IPCount             int
}

type bucket struct {
	Row
	generation                         string
	checkpoint, pageCovered, ipCovered int64
}

// 无代次是升级前的累计热桶；带新代次的桶从零起算，迟到事件也不能丢。
func (b *bucket) merge(s Snapshot) {
	base := int64(0)
	switch {
	case b.generation != "" && (b.generation == s.Generation || s.Generation == ""):
		base = b.checkpoint
	case b.generation == "" && (s.Generation == "" || strings.HasPrefix(s.Generation, "legacy:")):
		base = b.Crawls
	}
	base = min(base, b.Crawls)
	extra := max(int64(0), s.Crawls-base)
	overlap := min(base, s.Crawls)
	// 只有覆盖完整的快照，才能补齐重叠基线上的未知身份。
	advance := func(old, covered int64) int64 {
		if covered == s.Crawls {
			return max(old, overlap) + extra
		}
		if extra == 0 && old == b.Crawls {
			return old
		}
		return min(b.Crawls+extra-1, max(old, covered))
	}
	b.pageCovered, b.ipCovered = advance(b.pageCovered, s.PageCovered), advance(b.ipCovered, s.IPCovered)
	b.Row.add(extra, s.First, s.Last)
	if b.generation != s.Generation {
		b.checkpoint = 0
	}
	b.generation, b.checkpoint = s.Generation, max(b.checkpoint, s.Crawls)
}

// 旧桶没有覆盖计数时分别检查两种位图；没有证据不等于零个身份。
const bucketColumns = `d.browser,d.crawls,d.first_at,d.last_at,COALESCE(d.hot_generation,''),d.hot_crawls,
 COALESCE(d.page_covered,IF(EXISTS(SELECT 1 FROM spider_words w WHERE w.site_id=d.site_id AND w.bucket_date=d.bucket_date AND w.browser=d.browser AND w.kind=0),d.crawls,0)),
 COALESCE(d.ip_covered,IF(EXISTS(SELECT 1 FROM spider_words w WHERE w.site_id=d.site_id AND w.bucket_date=d.bucket_date AND w.browser=d.browser AND w.kind=1),d.crawls,0))`

func (b *bucket) columns() []any {
	return []any{&b.Name, &b.Crawls, &b.First, &b.Last, &b.generation, &b.checkpoint, &b.pageCovered, &b.ipCovered}
}

func (s Snapshot) members(g *group, includeIP bool) {
	for _, digest := range s.PageDigests {
		g.members[member{pageKind, digest}] = struct{}{}
	}
	if includeIP {
		for _, digest := range s.IPDigests {
			g.members[member{ipKind, digest}] = struct{}{}
		}
	}
}

func SaveSnapshot(ctx context.Context, tx *sql.Tx, site int64, s Snapshot, now time.Time, members func(int, int, bool) ([]string, []string, error)) error {
	var zone string
	if err := tx.QueryRowContext(ctx, "SELECT timezone FROM sites WHERE id=?", site).Scan(&zone); err != nil {
		return err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}
	begin, ipBound, err := retentionBounds(ctx, tx, now.In(loc))
	if err != nil {
		return err
	}
	if s.Day < begin.Format(time.DateOnly) {
		return nil
	}
	var b bucket
	var pagePos, ipPos int
	err = tx.QueryRowContext(ctx, "SELECT "+bucketColumns+",d.hot_page_pos,d.hot_ip_pos FROM spider_daily d WHERE d.site_id=? AND d.bucket_date=? AND d.browser=? FOR UPDATE", site, s.Day, s.Browser).Scan(append(b.columns(), &pagePos, &ipPos)...)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && s.Generation != "" && b.generation == s.Generation && b.checkpoint >= s.Crawls {
		return nil
	}
	if b.generation != s.Generation {
		pagePos, ipPos = 0, 0
	}
	keepIP := s.Day >= ipBound.Format(time.DateOnly)
	s.PageDigests, s.IPDigests, err = members(pagePos, ipPos, keepIP)
	if err != nil {
		return err
	}
	b.merge(s)
	if s.Day < ipBound.Format(time.DateOnly) {
		b.ipCovered = 0
	}
	gs := groups{}
	s.members(gs.get(dayKey{s.Day, s.Browser}, s.Browser), keepIP)
	if err := writeMembers(ctx, tx, site, gs); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO spider_daily(site_id,bucket_date,browser,crawls,first_at,last_at,hot_generation,hot_crawls,page_covered,ip_covered,hot_page_pos,hot_ip_pos)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE crawls=VALUES(crawls),first_at=VALUES(first_at),last_at=VALUES(last_at),hot_generation=VALUES(hot_generation),hot_crawls=VALUES(hot_crawls),page_covered=VALUES(page_covered),ip_covered=VALUES(ip_covered),hot_page_pos=VALUES(hot_page_pos),hot_ip_pos=VALUES(hot_ip_pos)`, site, s.Day, s.Browser, b.Crawls, b.First, b.Last, b.generation, b.checkpoint, b.pageCovered, b.ipCovered, s.PageCount, s.IPCount)
	return err
}

type SnapshotReport struct {
	Total                    Row
	Rows                     []Row
	PagesMissing, IPsMissing bool
	HotUnavailable           bool
}

// 在一致的 SQL 快照上补入尚未落库的增量，位图与热成员一起做并集。
func ReadSnapshots(ctx context.Context, tx *sql.Tx, site int64, start, end, now time.Time, browser string, readLive func(time.Time, time.Time) ([]Snapshot, error)) (out SnapshotReport, err error) {
	retained, ipBound, err := retentionBounds(ctx, tx, now.In(start.Location()))
	if err != nil {
		return out, err
	}
	if retained.After(start) {
		start = retained
		out.Total.RetainedFrom = retained
		if !start.Before(end) {
			out.Total.RetainedFrom = end
			return out, nil
		}
	}
	begin, until, ipDay := start.Format(time.DateOnly), end.Format(time.DateOnly), ipBound.Format(time.DateOnly)
	q := "SELECT DATE_FORMAT(d.bucket_date,'%Y-%m-%d'),WEIGHT_STRING(RTRIM(d.browser))," + bucketColumns + " FROM spider_daily d WHERE d.site_id=? AND d.bucket_date>=? AND d.bucket_date<?"
	args := []any{site, begin, until}
	if browser != "" {
		q += " AND d.browser=?"
		args = append(args, browser)
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	buckets := map[dayKey]*bucket{}
	for rows.Next() {
		var k dayKey
		var b bucket
		if err = rows.Scan(append([]any{&k.day, &k.weight}, b.columns()...)...); err != nil {
			break
		}
		buckets[k] = &b
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	// 先固定 SQL 快照再读热桶，否则旧代次的热快照可能覆盖更新的 SQL 检查点。
	live, hotErr := readLive(start, end)
	if hotErr != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		out.HotUnavailable = true
		live = nil
	}
	weights, err := browserWeights(ctx, tx, live, browser)
	if err != nil {
		return out, err
	}
	tail := groups{}
	for _, s := range live {
		if s.Day < begin || s.Day >= until {
			continue
		}
		weight, ok := weights[s.Browser]
		if !ok {
			continue
		}
		k := dayKey{s.Day, weight}
		b := buckets[k]
		if b == nil {
			b = &bucket{Row: Row{Name: s.Browser}}
			buckets[k] = b
		}
		if s.Generation != "" && b.generation == s.Generation && b.checkpoint >= s.Crawls {
			continue
		}
		b.merge(s)
		s.members(tail.get(k, b.Name), s.Day >= ipDay)
	}
	sums := map[string]*Row{}
	for k, b := range buckets {
		r := sums[k.weight]
		if r == nil {
			r = &Row{Name: b.Name}
			sums[k.weight] = r
		}
		r.add(b.Crawls, b.First, b.Last)
		out.Total.add(b.Crawls, b.First, b.Last)
		out.PagesMissing = out.PagesMissing || b.pageCovered < b.Crawls
		out.IPsMissing = out.IPsMissing || b.ipCovered < b.Crawls || k.day < ipDay
	}
	ids, err := dictionary(ctx, tx, site, tail, false)
	if err != nil {
		return out, err
	}
	for kind := pageKind; kind <= ipKind; kind++ {
		if kind == pageKind && out.PagesMissing || kind == ipKind && out.IPsMissing {
			continue
		}
		if err = countMembers(ctx, tx, site, begin, until, kind, true, tail, ids, sums, &out.Total); err != nil {
			return out, err
		}
	}
	for _, r := range sums {
		out.Rows = append(out.Rows, *r)
	}
	slices.SortFunc(out.Rows, func(a, b Row) int {
		if a.Crawls > b.Crawls {
			return -1
		}
		if a.Crawls < b.Crawls {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// 热桶名称与 SQL 主键采用同一排序规则；一次转换不同名称，不逐行查库。
func browserWeights(ctx context.Context, tx *sql.Tx, live []Snapshot, browser string) (map[string]string, error) {
	if len(live) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	var names []string
	for _, s := range live {
		if !seen[s.Browser] {
			names = append(names, s.Browser)
			seen[s.Browser] = true
		}
	}
	encoded, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.browser,WEIGHT_STRING(RTRIM(n.browser)) FROM JSON_TABLE(?, '$[*]' COLUMNS(browser VARCHAR(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci PATH '$')) n WHERE ?='' OR n.browser=?`, encoded, browser, browser)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string, len(names))
	for rows.Next() {
		var name, weight string
		if err := rows.Scan(&name, &weight); err != nil {
			return nil, err
		}
		out[name] = weight
	}
	return out, rows.Err()
}
