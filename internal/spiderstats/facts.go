// Package spiderstats 管理独立的蜘蛛摘要，不参与真实流量指标。
package spiderstats

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	pageKind = 0
	ipKind   = 1
)

type dayKey struct{ day, weight string }
type member struct {
	kind   int
	digest string
}
type group struct {
	name        string
	crawls      int64
	first, last time.Time
	members     map[member]struct{}
}
type groups map[dayKey]*group

// 报表和回填使用同一站点自然日边界；缩短保留期后不必等物理删除即可生效。
func retentionBounds(ctx context.Context, tx *sql.Tx, localNow time.Time) (time.Time, time.Time, error) {
	var detail, ip, agg int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT setting_value FROM app_settings WHERE setting_key='detail_retention_days'),
		(SELECT setting_value FROM app_settings WHERE setting_key='ip_fact_retention_days'),
		(SELECT setting_value FROM app_settings WHERE setting_key='aggregate_retention_days')`).Scan(&detail, &ip, &agg); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if detail < 1 || ip < 1 || agg < 0 {
		return time.Time{}, time.Time{}, errors.New("invalid spider retention policy")
	}
	if agg > 0 {
		detail = min(detail, agg)
	}
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, localNow.Location())
	return today.AddDate(0, 0, -detail), today.AddDate(0, 0, -min(detail, ip)), nil
}

func (gs groups) get(k dayKey, name string) *group {
	if gs[k] == nil {
		gs[k] = &group{name: name, members: make(map[member]struct{})}
	}
	return gs[k]
}
func (g *group) add(n int64, first, last time.Time) {
	if g.crawls == 0 || first.Before(g.first) {
		g.first = first
	}
	if g.crawls == 0 || last.After(g.last) {
		g.last = last
	}
	g.crawls += n
}

// 只读取有界的机器人主键区间。路径沿用原 SQL 的排序规则；摘要中不存储 URL 或 IP 原文。
func events(ctx context.Context, tx *sql.Tx, site, after, until int64, salt []byte, loc *time.Location, limit int, beginDay, endDay, ipDay string) (groups, int64, int, error) {
	seed := hex.EncodeToString(salt)
	rows, err := tx.QueryContext(ctx, `SELECT id,event_time,browser,WEIGHT_STRING(RTRIM(browser)),
		UNHEX(SHA2(CONCAT(UNHEX(?),BINARY 'p',WEIGHT_STRING(RTRIM(path))),256)),
		IF(ip_address='',NULL,UNHEX(SHA2(CONCAT(UNHEX(?),BINARY 'i',BINARY ip_address),256)))
		FROM page_views FORCE INDEX(idx_spider_cursor)
		WHERE site_id=? AND is_robot=1 AND id>? AND id<=? ORDER BY id LIMIT ?`, seed, seed, site, after, until, limit)
	if err != nil {
		return nil, after, 0, err
	}
	defer rows.Close()
	gs := make(groups)
	n := 0
	for rows.Next() {
		var at time.Time
		var name, weight, p string
		var ip []byte
		if err := rows.Scan(&after, &at, &name, &weight, &p, &ip); err != nil {
			return nil, after, n, err
		}
		n++
		day := at.In(loc).Format(time.DateOnly)
		if day < beginDay || (endDay != "" && day >= endDay) {
			continue
		}
		if len(p) != 32 || (len(ip) != 0 && len(ip) != 32) {
			return nil, after, n, errors.New("invalid spider digest")
		}
		g := gs.get(dayKey{day, weight}, name)
		g.add(1, at, at)
		g.members[member{pageKind, p}] = struct{}{}
		if day >= ipDay && len(ip) != 0 {
			g.members[member{ipKind, string(ip)}] = struct{}{}
		}
	}
	return gs, after, n, rows.Err()
}

// 已有成员只在最后出现日期变化时写入；避免重复访问消耗自增编号，保持位图稠密。
func dictionary(ctx context.Context, tx *sql.Tx, site int64, gs groups, write bool) (map[member]uint64, error) {
	latest := map[member]string{}
	for k, g := range gs {
		for m := range g.members {
			latest[m] = max(latest[m], k.day)
		}
	}
	keys := make([]member, 0, len(latest))
	for m := range latest {
		keys = append(keys, m)
	}
	out := make(map[member]uint64, len(keys))
	for batch := range slices.Chunk(keys, 128) {
		params := []any{site}
		for _, m := range batch {
			params = append(params, m.kind, hex.EncodeToString([]byte(m.digest)))
		}
		q := "SELECT kind,digest,id,DATE_FORMAT(last_day,'%Y-%m-%d') FROM spider_members WHERE site_id=? AND (kind,digest) IN (" + values("(?,UNHEX(?))", len(batch)) + ")"
		if write {
			q += " FOR UPDATE"
		}
		rows, err := tx.QueryContext(ctx, q, params...)
		if err != nil {
			return nil, err
		}
		days := map[string][]uint64{}
		for rows.Next() {
			var m member
			var id uint64
			var day string
			if err = rows.Scan(&m.kind, &m.digest, &id, &day); err != nil {
				break
			}
			out[m] = id
			if write && latest[m] > day {
				days[latest[m]] = append(days[latest[m]], id)
			}
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
		if !write {
			continue
		}
		for day, ids := range days {
			args := []any{day, site}
			for _, id := range ids {
				args = append(args, id)
			}
			if _, err = tx.ExecContext(ctx, "UPDATE spider_members SET last_day=? WHERE site_id=? AND id IN ("+values("?", len(ids))+")", args...); err != nil {
				return nil, err
			}
		}
		args := []any{}
		for _, m := range batch {
			if out[m] == 0 {
				args = append(args, site, m.kind, hex.EncodeToString([]byte(m.digest)), latest[m])
			}
		}
		if len(args) == 0 {
			continue
		}
		rows, err = tx.QueryContext(ctx, "INSERT INTO spider_members(site_id,kind,digest,last_day) VALUES "+values("(?,?,UNHEX(?),?)", len(args)/4)+" RETURNING kind,digest,id", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var m member
			var id uint64
			if err = rows.Scan(&m.kind, &m.digest, &id); err != nil {
				break
			}
			out[m] = id
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
func values(tuple string, n int) string { return strings.TrimSuffix(strings.Repeat(tuple+",", n), ",") }
