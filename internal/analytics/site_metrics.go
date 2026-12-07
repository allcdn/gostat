package analytics

import (
	"context"
	"database/sql"
	"strings"
	"time"

	hll "github.com/axiomhq/hyperloglog"

	"gostat/internal/domain"
)

const MaxSiteMetricsBatch = 50

type SiteCounts struct {
	PV     int64 `json:"pv"`
	UV     int64 `json:"uv"`
	IP     int64 `json:"ip"`
	Visits int64 `json:"visits"`
}

type SiteMetrics struct {
	SiteID    int64       `json:"site_id"`
	Today     *SiteCounts `json:"today"`
	Yesterday *SiteCounts `json:"yesterday"`
}

// 同一批次的成员关系、清空状态和统计事实使用同一个只读快照。
func (s *Store) SiteListMetrics(ctx context.Context, userID int64, ids []int64, now time.Time) ([]SiteMetrics, error) {
	if userID <= 0 || len(ids) == 0 || len(ids) > MaxSiteMetricsBatch || now.IsZero() {
		return nil, ErrInvalidFilter
	}
	if s == nil || s.db == nil {
		return nil, ErrNilDatabase
	}
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	marks, args := siteMetricParams(ids)
	rows, err := view.reader().QueryContext(ctx, `SELECT s.id,s.timezone,s.clearing_at IS NOT NULL
		FROM sites s JOIN site_members m ON m.site_id=s.id WHERE s.id IN (`+marks+`) AND m.user_id=? ORDER BY s.id`, append(args, userID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]SiteMetrics, 0, len(ids))
	byZone := make(map[string][]int64)
	index := make(map[int64]int, len(ids))
	for rows.Next() {
		var id int64
		var zone string
		var clearing bool
		if err := rows.Scan(&id, &zone, &clearing); err != nil {
			return nil, err
		}
		index[id] = len(result)
		result = append(result, SiteMetrics{SiteID: id})
		if !clearing {
			byZone[zone] = append(byZone[zone], id)
		}
	}
	if err := rows.Err(); err != nil || len(byZone) == 0 {
		return result, err
	}
	applied, err := view.identityCutover(ctx)
	if err != nil {
		return nil, err
	}
	for zone, group := range byZone {
		zone = strings.TrimSpace(zone)
		if zone == "" {
			zone = "Asia/Shanghai"
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			continue
		}
		start := dateAt(now, loc)
		today, err := view.siteMetricsToday(ctx, group, start, now.In(loc), applied)
		if err != nil {
			return nil, err
		}
		yesterday, err := view.siteMetricsYesterday(ctx, group, start.AddDate(0, 0, -1), start, applied)
		if err != nil {
			return nil, err
		}
		for _, id := range group {
			t, y := today[id], yesterday[id]
			result[index[id]].Today, result[index[id]].Yesterday = &t, &y
		}
	}
	return result, nil
}

func siteMetricParams(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

func (s *Store) siteMetricsToday(ctx context.Context, ids []int64, start, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	out, err := s.siteMetricsDailyToday(ctx, ids, start, end, applied)
	if err != nil || len(out) == len(ids) || !end.After(start) {
		return out, err
	}
	var missing []int64
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			missing = append(missing, id)
		}
	}
	parts, err := s.siteMetricsPartial(ctx, missing, start, end, applied.Valid)
	for id, counts := range parts {
		out[id] = counts
	}
	return out, err
}

// 采集在同一事务更新日、小时、身份及明细。完整小时只校验小计和身份索引的存在性，
// 首尾不足一小时用概况卡实际可见的明细核对。日汇总命中时无需重读、去重整天的身份。
func (s *Store) siteMetricsDailyToday(ctx context.Context, ids []int64, start, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	out := make(map[int64]SiteCounts, len(ids))
	if !applied.Valid || !end.After(start) || start.Hour() != 0 || start.Format(dateLayout) != end.Format(dateLayout) {
		return out, nil
	}
	marks, idArgs := siteMetricParams(ids)
	var parts []string
	var args []any
	window := func(column string, from, until time.Time) string {
		args = append(args, idArgs...)
		args = append(args, from.UTC(), until.UTC())
		return " WHERE site_id IN (" + marks + ") AND " + column + ">=? AND " + column + "<?"
	}
	hours, edges := fullHours(start, end)
	day := start.Format(dateLayout)
	if hours.Start.Before(hours.End) {
		args = append(args, day, day)
		parts = append(parts, `SELECT h.site_id,h.pv,h.visits,h.uv lo_uv,h.uv hi_uv,h.ip lo_ip,h.ip hi_ip,
			(h.pv>0 AND (h.uv=0 OR h.ip=0 OR
			NOT EXISTS(SELECT 1 FROM metric_identity_hours i WHERE i.site_id=h.site_id AND i.bucket_date=? AND i.bucket_hour=h.bucket_hour AND i.kind='v') OR
			NOT EXISTS(SELECT 1 FROM metric_identity_hours i WHERE i.site_id=h.site_id AND i.bucket_date=? AND i.bucket_hour=h.bucket_hour AND i.kind='i'))) gap
			FROM hourly_metrics h`+window("bucket_hour", hours.Start, hours.End))
	}
	for _, edge := range edges {
		parts = append(parts, `SELECT site_id,COUNT(*) pv,0 visits,0 lo_uv,COUNT(*) hi_uv,0 lo_ip,COUNT(*) hi_ip,MAX(ip_hash='') gap
			FROM page_views`+window("event_time", edge.Start, edge.End)+" AND is_robot=0 GROUP BY site_id",
			`SELECT site_id,0 pv,COUNT(*) visits,0 lo_uv,0 hi_uv,0 lo_ip,0 hi_ip,0 gap
			FROM sessions`+window("started_at", edge.Start, edge.End)+" AND is_robot=0 GROUP BY site_id")
	}
	// 演示数据的更新时间是生成时刻。显式检查截止点及之后的明细，也覆盖同一小时中的未来事件。
	parts = append(parts, `SELECT site_id,0 pv,0 visits,0 lo_uv,0 hi_uv,0 lo_ip,0 hi_ip,1 gap FROM page_views`+
		window("event_time", end, start.AddDate(0, 0, 1))+" AND is_robot=0 GROUP BY site_id")
	// 两天覆盖新旧时区的本地日期差；刚改过配置的站点保守回退。毫秒相同也走精确的排他边界。
	args = append(args, day, start.UTC(), end.UTC().Truncate(time.Millisecond), !start.Before(applied.Time), applied.Time, start.AddDate(0, 0, -2).UTC())
	rows, err := s.reader().QueryContext(ctx, `SELECT d.site_id,d.pv,d.uv,d.ip,d.visits FROM (
		SELECT site_id,SUM(pv) pv,SUM(visits) visits,MAX(lo_uv) lo_uv,SUM(hi_uv) hi_uv,MAX(lo_ip) lo_ip,SUM(hi_ip) hi_ip,MAX(gap) gap
		FROM (`+strings.Join(parts, " UNION ALL ")+`) pieces GROUP BY site_id
	) w JOIN daily_metrics d ON d.site_id=w.site_id AND d.bucket_date=? JOIN sites s ON s.id=d.site_id
	WHERE d.updated_at>=? AND d.updated_at<? AND (? OR s.created_at>=?) AND (s.created_at=s.updated_at OR s.updated_at<?)
		AND w.gap=0 AND w.pv=d.pv AND w.visits=d.visits AND d.uv BETWEEN w.lo_uv AND w.hi_uv AND d.ip BETWEEN w.lo_ip AND w.hi_ip
		AND d.uv=d.new_visitors+d.old_visitors AND (d.pv=0 OR (d.uv>0 AND d.ip>0))
		AND NOT EXISTS(SELECT 1 FROM ip_sketches a WHERE a.site_id=d.site_id AND a.bucket_date=d.bucket_date)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var v SiteCounts
		if err := rows.Scan(&id, &v.PV, &v.UV, &v.IP, &v.Visits); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// 与概况卡共用小时边界。完整小时读取聚合，两个边界只读实际窗口，身份跨小时和边界统一去重。
func (s *Store) siteMetricsPartial(ctx context.Context, ids []int64, start, end time.Time, identities bool) (map[int64]SiteCounts, error) {
	out := make(map[int64]SiteCounts, len(ids))
	if !end.After(start) {
		return out, nil
	}
	marks, idArgs := siteMetricParams(ids)
	var args []any
	scope := func(condition string, bounds ...any) string {
		args = append(args, idArgs...)
		args = append(args, bounds...)
		return " WHERE site_id IN (" + marks + ") AND " + condition
	}
	var counts, members []string
	hours, edges := fullHours(start, end)
	if hours.Start.Before(hours.End) {
		counts = append(counts, `SELECT site_id,SUM(pv),MAX(uv),MAX(ip),SUM(visits) FROM hourly_metrics`+
			scope("bucket_hour>=? AND bucket_hour<?", hours.Start, hours.End)+" GROUP BY site_id")
		if identities {
			from, until := localDayBounds(start, end.In(start.Location()))
			members = append(members, `SELECT site_id,IF(kind='v',identity_key,NULL) visitor,IF(kind='i',identity_key,NULL) ip_key,0 edge_pv
				FROM metric_identity_hours`+scope("bucket_date>=? AND bucket_date<? AND bucket_hour>=? AND bucket_hour<?", from, until, hours.Start, hours.End))
		}
	}
	for _, edge := range edges {
		members = append(members, `SELECT site_id,CONVERT(visitor_key USING ascii) visitor,CONVERT(NULLIF(ip_hash,'') USING ascii) ip_key,1 edge_pv
			FROM page_views`+scope("is_robot=0 AND event_time>=? AND event_time<?", edge.Start.UTC(), edge.End.UTC()))
	}
	if len(members) > 0 {
		counts = append(counts, `SELECT site_id,SUM(edge_pv),COUNT(DISTINCT visitor),COUNT(DISTINCT ip_key),0 FROM (`+
			strings.Join(members, " UNION ALL ")+") hits GROUP BY site_id")
	}
	for _, edge := range edges {
		counts = append(counts, `SELECT site_id,0,0,0,COUNT(*) FROM sessions`+
			scope("is_robot=0 AND started_at>=? AND started_at<?", edge.Start.UTC(), edge.End.UTC())+" GROUP BY site_id")
	}
	rows, err := s.reader().QueryContext(ctx, strings.Join(counts, " UNION ALL "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var part SiteCounts
		if err := rows.Scan(&id, &part.PV, &part.UV, &part.IP, &part.Visits); err != nil {
			return nil, err
		}
		// 老数据可能只剩小时计数，概况卡保留最大单小时 UV、IP 作为下界。
		v := out[id]
		v.PV += part.PV
		v.Visits += part.Visits
		v.UV, v.IP = max(v.UV, part.UV), max(v.IP, part.IP)
		out[id] = v
	}
	return out, rows.Err()
}

// 完整自然日优先读取日聚合。迁移前的计数和已归档的日期需要与保留的身份事实核对。
func (s *Store) siteMetricsYesterday(ctx context.Context, ids []int64, day, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	// 部分时区在午夜跳时，AddDate 得到的同一墙钟时刻可能落在前一天的非午夜。
	if !dateAt(day, day.Location()).Equal(day) || !dateAt(end, end.Location()).Equal(end) {
		return s.siteMetricsPartial(ctx, ids, day, end, applied.Valid)
	}
	marks, args := siteMetricParams(ids)
	rows, err := s.reader().QueryContext(ctx, `SELECT d.site_id,d.pv,d.uv,d.ip,d.visits,a.sketch,
		(d.uv<>d.new_visitors+d.old_visitors OR d.pv>0 AND (d.uv=0 OR d.ip=0)) FROM daily_metrics d
		LEFT JOIN ip_sketches a ON a.site_id=d.site_id AND a.bucket_date=d.bucket_date AND a.algorithm=? AND a.precision_bits=14 AND a.secret_version=1
		WHERE d.site_id IN (`+marks+`) AND d.bucket_date=?`, append(append([]any{domain.IPArchiveAlgorithm}, args...), day.Format(dateLayout))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]SiteCounts, len(ids))
	archives := make(map[int64][]byte)
	var check []int64
	for rows.Next() {
		var id int64
		var v SiteCounts
		var sketch []byte
		var incomplete bool
		if err := rows.Scan(&id, &v.PV, &v.UV, &v.IP, &v.Visits, &sketch, &incomplete); err != nil {
			return nil, err
		}
		out[id] = v
		if applied.Valid && (day.Before(applied.Time) || sketch != nil || incomplete) {
			check = append(check, id)
			if sketch != nil {
				archives[id] = sketch
			}
		}
	}
	if err := rows.Err(); err != nil || len(check) == 0 {
		return out, err
	}
	marks, args = siteMetricParams(check)
	known, join := "0", ""
	if len(archives) > 0 && !day.Before(applied.Time) {
		// 概况卡在每日身份数相符且所有访客可分类时标记精确，此时连损坏的草图也不应解码。
		known = "COUNT(f.visitor_key)"
		join = ` LEFT JOIN visitor_first_seen f FORCE INDEX (PRIMARY) ON d.kind='v' AND f.site_id=d.site_id
			AND f.visitor_key=CONVERT(d.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci AND f.first_valid_at<?`
		args = append([]any{end.UTC()}, args...)
	}
	facts, err := s.reader().QueryContext(ctx, `SELECT d.site_id,SUM(d.kind='v'),SUM(d.kind='i'),`+known+
		" FROM metric_identity_days d"+join+" WHERE d.site_id IN ("+marks+") AND d.bucket_date=? GROUP BY d.site_id", append(args, day.Format(dateLayout))...)
	if err != nil {
		return nil, err
	}
	defer facts.Close()
	for facts.Next() {
		var id, uv, ip, classified int64
		if err := facts.Scan(&id, &uv, &ip, &classified); err != nil {
			return nil, err
		}
		v := out[id]
		if !day.Before(applied.Time) && v.UV == uv && v.IP == ip && classified == uv {
			delete(archives, id)
		}
		v.UV, v.IP = max(v.UV, uv), max(v.IP, ip)
		out[id] = v
	}
	if err := facts.Err(); err != nil || len(archives) == 0 {
		return out, err
	}
	return out, s.mergeSiteDayArchives(ctx, day, archives, out)
}

func (s *Store) mergeSiteDayArchives(ctx context.Context, day time.Time, archives map[int64][]byte, out map[int64]SiteCounts) error {
	ids := make([]int64, 0, len(archives))
	sketches := make(map[int64]*hll.Sketch, len(archives))
	for id, blob := range archives {
		stored, merged := hll.New14(), hll.New14()
		if err := stored.UnmarshalBinary(blob); err != nil {
			return err
		}
		if err := merged.Merge(stored); err != nil {
			return err
		}
		ids = append(ids, id)
		sketches[id] = merged
	}
	marks, args := siteMetricParams(ids)
	rows, err := s.reader().QueryContext(ctx, `SELECT site_id,identity_key FROM metric_identity_days
		WHERE site_id IN (`+marks+`) AND bucket_date=? AND kind='i'`, append(args, day.Format(dateLayout))...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var key []byte
		if err := rows.Scan(&id, &key); err != nil {
			return err
		}
		sketches[id].Insert(key)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, sketch := range sketches {
		v := out[id]
		v.IP = max(v.IP, int64(sketch.Estimate()))
		out[id] = v
	}
	return nil
}
