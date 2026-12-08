package spiderstats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"math/bits"
	"slices"
	"strings"
	"time"
)

const tailLimit = 256

var ErrBuilding = errors.New("spider rollup in progress")

type Row struct {
	Name               string
	Crawls, Pages, IPs int64
	First, Last        time.Time
	LastComplete       time.Time
	RetainedFrom       time.Time
}

func (r *Row) add(n int64, first, last time.Time) {
	if r.Crawls == 0 || first.Before(r.First) {
		r.First = first
	}
	if r.Crawls == 0 || last.After(r.Last) {
		r.Last = last
	}
	r.Crawls += n
}
func (r *Row) distinct(kind int, n int) {
	if kind == ipKind {
		r.IPs += int64(n)
	} else {
		r.Pages += int64(n)
	}
}

// Read 在同一快照读取进度、摘要和少量尚未汇总的尾部；大积压只做有界索引探测。
func Read(ctx context.Context, tx *sql.Tx, site int64, start, end, now time.Time) (Row, []Row, error) {
	loc := start.Location()
	retained, ipBound, err := retentionBounds(ctx, tx, now.In(loc))
	if err != nil {
		return Row{}, nil, err
	}
	if !retained.Before(end) {
		return Row{RetainedFrom: end}, nil, nil
	}
	var total Row
	if retained.After(start) {
		total.RetainedFrom, start = retained, retained
	}
	begin, until, ipDay := start.Format(time.DateOnly), end.Format(time.DateOnly), ipBound.Format(time.DateOnly)
	var after int64
	var zone string
	var salt []byte
	var completed sql.NullTime
	err = tx.QueryRowContext(ctx, "SELECT through_id,zone,salt,completed_at FROM spider_rollup_state WHERE site_id=?", site).Scan(&after, &zone, &salt, &completed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Row{}, nil, err
	}
	valid := err == nil && zone == loc.String()
	if !valid {
		after = 0
		salt = make([]byte, 32)
		rand.Read(salt)
	}
	var more bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page_views FORCE INDEX(idx_spider_cursor)
		WHERE site_id=? AND is_robot=1 AND id>? ORDER BY id LIMIT 1 OFFSET ?)`, site, after, tailLimit).Scan(&more); err != nil {
		return Row{}, nil, err
	}
	if more && (!valid || !completed.Valid) {
		return Row{}, nil, ErrBuilding
	}
	var tail groups
	if !more {
		tail, _, _, err = events(ctx, tx, site, after, math.MaxInt64, salt, loc, tailLimit, begin, until, ipDay)
		if err != nil {
			return Row{}, nil, err
		}
	}
	sums := map[string]*Row{}
	add := func(k, name string, count int64, first, last time.Time) {
		if sums[k] == nil {
			sums[k] = &Row{Name: name}
		}
		sums[k].add(count, first, last)
	}
	for k, g := range tail {
		add(k.weight, g.name, g.crawls, g.first, g.last)
	}
	if valid {
		rows, err := tx.QueryContext(ctx, `SELECT browser,WEIGHT_STRING(RTRIM(browser)),SUM(crawls),MIN(first_at),MAX(last_at)
			FROM spider_daily WHERE site_id=? AND bucket_date>=? AND bucket_date<? GROUP BY browser`, site, begin, until)
		if err != nil {
			return Row{}, nil, err
		}
		for rows.Next() {
			var k, name string
			var n int64
			var a, b time.Time
			if err = rows.Scan(&name, &k, &n, &a, &b); err != nil {
				break
			}
			add(k, name, n, a, b)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return Row{}, nil, err
		}
	}
	ids := map[member]uint64{}
	if valid {
		if ids, err = dictionary(ctx, tx, site, tail, false); err != nil {
			return Row{}, nil, err
		}
	}
	for kind := pageKind; kind <= ipKind; kind++ {
		left := begin
		if kind == ipKind {
			left = max(left, ipDay)
		}
		if err := countMembers(ctx, tx, site, left, until, kind, valid, tail, ids, sums, &total); err != nil {
			return Row{}, nil, err
		}
	}
	keys := make([]string, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y string) int {
		a, b := sums[x], sums[y]
		if a.Crawls > b.Crawls {
			return -1
		}
		if a.Crawls < b.Crawls {
			return 1
		}
		return strings.Compare(x, y)
	})
	out := make([]Row, 0, len(keys))
	for _, k := range keys {
		r := sums[k]
		total.add(r.Crawls, r.First, r.Last)
		out = append(out, *r)
	}
	if more {
		if total.Crawls == 0 {
			return Row{}, nil, ErrBuilding
		}
		total.LastComplete = completed.Time
	}
	return total, out, nil
}

// 相同编号在多日或多种蜘蛛间出现仍只占一个位。按字流式合并，全站去重无需在内存保存全部成员。
func countMembers(ctx context.Context, tx *sql.Tx, site int64, start, end string, kind int, valid bool, tail groups, ids map[member]uint64, sums map[string]*Row, total *Row) error {
	type slot struct {
		weight string
		word   uint64
	}
	type unseen struct{ weight, digest string }
	extra := map[slot]uint64{}
	allExtra := map[uint64]uint64{}
	unknown := map[unseen]bool{}
	globalUnknown := map[string]bool{}
	for k, g := range tail {
		for m := range g.members {
			if m.kind != kind {
				continue
			}
			id := ids[m]
			if id == 0 {
				u := unseen{k.weight, m.digest}
				if !unknown[u] {
					sums[k.weight].distinct(kind, 1)
					unknown[u] = true
				}
				globalUnknown[m.digest] = true
				continue
			}
			word, mask := id>>6, uint64(1)<<(id&63)
			extra[slot{k.weight, word}] |= mask
			allExtra[word] |= mask
		}
	}
	total.distinct(kind, len(globalUnknown))
	if valid && start < end {
		rows, err := tx.QueryContext(ctx, `SELECT WEIGHT_STRING(RTRIM(browser)),word_no,BIT_OR(mask)
			FROM spider_words WHERE site_id=? AND kind=? AND bucket_date>=? AND bucket_date<?
			GROUP BY word_no,browser ORDER BY word_no`, site, kind, start, end)
		if err != nil {
			return err
		}
		defer rows.Close()
		var prev, combined uint64
		flush := func() {
			if combined != 0 {
				total.distinct(kind, bits.OnesCount64(combined|allExtra[prev]))
				delete(allExtra, prev)
				combined = 0
			}
		}
		for rows.Next() {
			var k slot
			var mask uint64
			if err = rows.Scan(&k.weight, &k.word, &mask); err != nil {
				return err
			}
			r := sums[k.weight]
			if r == nil {
				continue
			}
			if k.word != prev {
				flush()
				prev = k.word
			}
			combined |= mask
			r.distinct(kind, bits.OnesCount64(mask|extra[k]))
			delete(extra, k)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		flush()
	}
	for k, mask := range extra {
		sums[k.weight].distinct(kind, bits.OnesCount64(mask))
	}
	for _, mask := range allExtra {
		total.distinct(kind, bits.OnesCount64(mask))
	}
	return nil
}
