package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	hll "github.com/axiomhq/hyperloglog"

	"gostat/internal/domain"
	"gostat/internal/reportcache"
	"gostat/internal/repository/mariadb"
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

type SiteMetricsSnapshot struct {
	Sites     []SiteMetrics `json:"sites"`
	UpdatedAt time.Time     `json:"updated_at"`
	Cache     string        `json:"-"`
}

// 先在数据库核验成员与清空状态。命中时只拼接来自同一次读取的行，否则在同一快照中重新计算整批。
func (s *Store) SiteListMetrics(ctx context.Context, userID int64, ids []int64, now time.Time, cache *reportcache.Cache) (SiteMetricsSnapshot, error) {
	if userID <= 0 || len(ids) == 0 || len(ids) > MaxSiteMetricsBatch || now.IsZero() {
		return SiteMetricsSnapshot{}, ErrInvalidFilter
	}
	if s == nil || s.db == nil {
		return SiteMetricsSnapshot{}, ErrNilDatabase
	}
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return SiteMetricsSnapshot{}, err
	}
	defer release()
	marks, args := siteMetricParams(ids)
	rows, err := view.reader().QueryContext(ctx, `SELECT s.id,s.timezone,s.clearing_at IS NOT NULL,s.public_key,s.analytics_epoch,s.updated_at,COALESCE(p.setting_value,'0')
		FROM sites s JOIN site_members m ON m.site_id=s.id LEFT JOIN app_settings p ON p.setting_key=?
		WHERE s.id IN (`+marks+`) AND m.user_id=? ORDER BY s.id`, append(append([]any{mariadb.RetentionVersionKey}, args...), userID)...)
	if err != nil {
		return SiteMetricsSnapshot{}, err
	}
	defer rows.Close()
	result := make([]SiteMetrics, 0, len(ids))
	byZone := make(map[string][]int64)
	index := make(map[int64]int, len(ids))
	keys := make([]reportcache.Key, 0, len(ids))
	keyRows := make([]int, 0, len(ids))
	locations := make(map[string]*time.Location)
	for rows.Next() {
		var site domain.Site
		var policy int64
		var clearing bool
		if err := rows.Scan(&site.ID, &site.Timezone, &clearing, &site.PublicKey, &site.AnalyticsEpoch, &site.UpdatedAt, &policy); err != nil {
			return SiteMetricsSnapshot{}, err
		}
		index[site.ID] = len(result)
		result = append(result, SiteMetrics{SiteID: site.ID})
		if clearing {
			continue
		}
		zone := strings.TrimSpace(site.Timezone)
		if zone == "" {
			zone = "Asia/Shanghai"
		}
		loc, ok := locations[zone]
		if !ok {
			loc, _ = time.LoadLocation(zone)
			locations[zone] = loc
		}
		if loc != nil {
			byZone[zone] = append(byZone[zone], site.ID)
			if cache != nil {
				keys = append(keys, cache.Key(site, policy, now.In(loc).Format(dateLayout), nil))
				keyRows = append(keyRows, index[site.ID])
			}
		}
	}
	snapshot := SiteMetricsSnapshot{Sites: result, UpdatedAt: now, Cache: reportcache.Bypass}
	if err := rows.Err(); err != nil || len(byZone) == 0 {
		return snapshot, err
	}
	found := cache.Read(ctx, keys, now)
	if len(keys) > 0 && len(found.Hits) == len(keys) {
		at := found.Hits[keys[0]].At
		matched := true
		for i, key := range keys {
			hit, row := found.Hits[key], &result[keyRows[i]]
			var entry SiteMetrics
			if !hit.At.Equal(at) || json.Unmarshal(hit.Data, &entry) != nil || entry.SiteID != row.SiteID || entry.Today == nil || entry.Yesterday == nil {
				matched = false
				break
			}
			*row = entry
		}
		if matched {
			snapshot.UpdatedAt = at
			snapshot.Cache = reportcache.Hit
			return snapshot, nil
		}
	}
	applied, err := view.identityCutover(ctx)
	if err != nil {
		return SiteMetricsSnapshot{}, err
	}
	for zone, group := range byZone {
		loc := locations[zone]
		start := dateAt(now, loc)
		if s.hllOnly {
			today, yesterday, err := view.siteMetricsAggregated(ctx, group, start, start.AddDate(0, 0, 1), start.AddDate(0, 0, -1))
			if err != nil {
				return SiteMetricsSnapshot{}, err
			}
			for _, id := range group {
				t, y := today[id], yesterday[id]
				result[index[id]].Today, result[index[id]].Yesterday = &t, &y
			}
			continue
		}
		today, err := view.siteMetricsToday(ctx, group, start, now.In(loc), applied)
		if err != nil {
			return SiteMetricsSnapshot{}, err
		}
		yesterday, err := view.siteMetricsYesterday(ctx, group, start.AddDate(0, 0, -1), start, applied)
		if err != nil {
			return SiteMetricsSnapshot{}, err
		}
		for _, id := range group {
			t, y := today[id], yesterday[id]
			result[index[id]].Today, result[index[id]].Yesterday = &t, &y
		}
	}
	if found.Available() {
		release() // 写入可选缓存之前归还数据库连接。
		snapshot.Cache = reportcache.Miss
		values := make(map[reportcache.Key]reportcache.Value, len(keys))
		for i, key := range keys {
			raw, err := json.Marshal(result[keyRows[i]])
			if err == nil {
				values[key] = reportcache.Value{At: now, Data: raw}
			}
		}
		cache.Write(ctx, found, values)
	}
	return snapshot, nil
}

func (s *Store) siteMetricsAggregated(ctx context.Context, ids []int64, today, tomorrow, yesterday time.Time) (map[int64]SiteCounts, map[int64]SiteCounts, error) {
	marks, args := siteMetricParams(ids)
	rows, err := s.reader().QueryContext(ctx, `SELECT site_id,bucket_date,pv,uv,ip,visits
		FROM daily_metrics WHERE site_id IN (`+marks+`) AND bucket_date IN (?,?)`, append(args, yesterday.Format(dateLayout), today.Format(dateLayout))...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	todayOut, yesterdayOut := make(map[int64]SiteCounts, len(ids)), make(map[int64]SiteCounts, len(ids))
	for rows.Next() {
		var id int64
		var day time.Time
		var v SiteCounts
		if err := rows.Scan(&id, &day, &v.PV, &v.UV, &v.IP, &v.Visits); err != nil {
			return nil, nil, err
		}
		switch day.Format(dateLayout) {
		case today.Format(dateLayout):
			todayOut[id] = v
		case yesterday.Format(dateLayout):
			yesterdayOut[id] = v
		}
	}
	return todayOut, yesterdayOut, rows.Err()
}

func siteMetricParams(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(ids)), ","), args
}

func (s *Store) siteMetricsToday(ctx context.Context, ids []int64, start, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	if !end.After(start) {
		return nil, nil
	}
	active, err := s.sitesWithWindowData(ctx, ids, start, end, applied.Valid)
	if err != nil || len(active) == 0 {
		return nil, err
	}
	out, err := s.siteMetricsDailyToday(ctx, active, start, end, applied)
	if err != nil || len(out) == len(active) {
		return out, err
	}
	var missing []int64
	for _, id := range active {
		if _, ok := out[id]; !ok {
			missing = append(missing, id)
		}
	}
	parts, err := s.siteMetricsPartial(ctx, missing, start, end, applied.Valid)
	for id, part := range parts {
		out[id] = part
	}
	return out, err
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
			condition, bounds := siteMetricHourScope(start, end, hours)
			members = append(members, `SELECT site_id,IF(kind='v',identity_key,NULL) visitor,IF(kind='i',identity_key,NULL) ip_key,0 edge_pv
				FROM metric_identity_hours`+scope(condition, bounds...))
		}
	}
	for _, edge := range edges {
		members = append(members, `SELECT site_id,CONVERT(visitor_key USING ascii) visitor,CONVERT(NULLIF(ip_hash,'') USING ascii) ip_key,1 edge_pv
			FROM page_views`+scope("is_robot=0 AND event_time>=? AND event_time<?", sqlTimeBound(edge.Start), sqlTimeBound(edge.End)))
	}
	if len(members) > 0 {
		counts = append(counts, `SELECT site_id,SUM(edge_pv),COUNT(DISTINCT visitor),COUNT(DISTINCT ip_key),0 FROM (`+
			strings.Join(members, " UNION ALL ")+") hits GROUP BY site_id")
	}
	for _, edge := range edges {
		counts = append(counts, `SELECT site_id,0,0,0,COUNT(*) FROM sessions`+
			scope("is_robot=0 AND started_at>=? AND started_at<?", sqlTimeBound(edge.Start), sqlTimeBound(edge.End))+" GROUP BY site_id")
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

// 日汇总可能在保留清理后重建，概况卡仍取日计数与现存日身份数中的较大值。
func (s *Store) siteMetricsYesterday(ctx context.Context, ids []int64, day, end time.Time, applied sql.NullTime) (map[int64]SiteCounts, error) {
	if !end.After(day) {
		return nil, nil
	}
	// 部分时区在午夜跳时，AddDate 得到的同一墙钟时刻可能落在前一天的非午夜。
	if !dateAt(day, day.Location()).Equal(day) || !dateAt(end, end.Location()).Equal(end) {
		return s.siteMetricsPartial(ctx, ids, day, end, applied.Valid)
	}
	civil := civilDate(day, time.UTC)
	if !civil.AddDate(0, 0, 1).Equal(civilDate(end, time.UTC)) {
		// 跳过整个日期时，沿用概况卡的跨日去重与草图合并。
		out := make(map[int64]SiteCounts, len(ids))
		for _, id := range ids {
			v, err := s.periodSummary(ctx, id, day, end, nil, true)
			if err != nil {
				return nil, err
			}
			out[id] = SiteCounts{PV: v.PV, UV: v.UV, IP: v.IP, Visits: v.Visits}
		}
		return out, nil
	}
	marks, args := siteMetricParams(ids)
	members := "0,0"
	if applied.Valid {
		members = `IF(d.verify,(SELECT COUNT(*) FROM metric_identity_days v WHERE v.site_id=d.site_id AND v.bucket_date=d.bucket_date AND v.kind='v'),0),
			IF(d.verify,(SELECT COUNT(*) FROM metric_identity_days i WHERE i.site_id=d.site_id AND i.bucket_date=d.bucket_date AND i.kind='i'),0)`
	}
	// 正常写入同时新增日身份和计数。日汇总删除后重建才可能少计仍保留的身份；
	// 清理批次与审计同事务提交，小时总量还可识别只剩部分日汇总的旧数据。
	aligned := day.Equal(day.UTC().Truncate(time.Hour)) && end.Equal(end.UTC().Truncate(time.Hour))
	params := []any{!aligned || day.Before(applied.Time), civil, civil, day.UTC(), end.UTC(), domain.IPArchiveAlgorithm}
	rows, err := s.reader().QueryContext(ctx, `SELECT d.site_id,d.pv,d.uv,d.ip,d.visits,d.archived,`+members+` FROM (
		SELECT d.site_id,d.bucket_date,d.pv,d.uv,d.ip,d.visits,a.site_id IS NOT NULL archived,
			(? OR a.site_id IS NOT NULL OR d.uv<>d.new_visitors+d.old_visitors OR d.pv=0 OR d.uv=0 OR d.ip=0
			 OR EXISTS(SELECT 1 FROM retention_runs r WHERE r.site_id=d.site_id AND r.category='daily_metrics'
				AND r.started_at>=? AND r.cutoff>? AND r.deleted_rows>0)
			 OR d.pv<>(SELECT COALESCE(SUM(h.pv),0) FROM hourly_metrics h WHERE h.site_id=d.site_id AND h.bucket_hour>=? AND h.bucket_hour<?)) verify
		FROM daily_metrics d
		LEFT JOIN ip_sketches a ON a.site_id=d.site_id AND a.bucket_date=d.bucket_date AND a.algorithm=? AND a.precision_bits=14 AND a.secret_version=1
		WHERE d.site_id IN (`+marks+`) AND d.bucket_date=?) d`, append(append(params, args...), day.Format(dateLayout))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]SiteCounts, len(ids))
	archives := make(map[int64]bool)
	var classify []int64
	for rows.Next() {
		var id, uv, ip int64
		var v SiteCounts
		var archived bool
		if err := rows.Scan(&id, &v.PV, &v.UV, &v.IP, &v.Visits, &archived, &uv, &ip); err != nil {
			return nil, err
		}
		if archived && applied.Valid {
			archives[id] = true
			if !day.Before(applied.Time) && uv+ip > 0 && v.UV == uv && v.IP == ip {
				classify = append(classify, id)
			}
		}
		v.UV, v.IP = max(v.UV, uv), max(v.IP, ip)
		out[id] = v
	}
	if err := rows.Err(); err != nil || len(archives) == 0 {
		return out, err
	}
	// 只有归档日的身份数与日汇总相符时，访客分类才决定是否使用草图。
	// 从站点主键出发，遇到第一个无法分类的访客即停止。
	if len(classify) > 0 {
		marks, args = siteMetricParams(classify)
		exact, err := s.reader().QueryContext(ctx, `SELECT s.id FROM sites s WHERE s.id IN (`+marks+`) AND NOT EXISTS(
			SELECT 1 FROM metric_identity_days d LEFT JOIN visitor_first_seen f FORCE INDEX (PRIMARY)
				ON f.site_id=d.site_id AND f.visitor_key=CONVERT(d.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci AND f.first_valid_at<?
			WHERE d.site_id=s.id AND d.bucket_date=? AND d.kind='v' AND f.visitor_key IS NULL)`, append(args, end.UTC(), day.Format(dateLayout))...)
		if err != nil {
			return nil, err
		}
		defer exact.Close()
		for exact.Next() {
			var id int64
			if err := exact.Scan(&id); err != nil {
				return nil, err
			}
			delete(archives, id)
		}
		if err := exact.Err(); err != nil || len(archives) == 0 {
			return out, err
		}
	}
	return out, s.mergeSiteDayArchives(ctx, day, archives, out)
}

func (s *Store) mergeSiteDayArchives(ctx context.Context, day time.Time, archives map[int64]bool, out map[int64]SiteCounts) error {
	ids := make([]int64, 0, len(archives))
	for id := range archives {
		ids = append(ids, id)
	}
	marks, args := siteMetricParams(ids)
	storedRows, err := s.reader().QueryContext(ctx, `SELECT site_id,sketch FROM ip_sketches WHERE site_id IN (`+marks+`)
		AND bucket_date=? AND algorithm=? AND precision_bits=14 AND secret_version=1`, append(args, day.Format(dateLayout), domain.IPArchiveAlgorithm)...)
	if err != nil {
		return err
	}
	defer storedRows.Close()
	sketches := make(map[int64]*hll.Sketch, len(archives))
	for storedRows.Next() {
		var id int64
		var blob []byte
		if err := storedRows.Scan(&id, &blob); err != nil {
			return err
		}
		stored, merged := hll.New14(), hll.New14()
		if err := stored.UnmarshalBinary(blob); err != nil {
			return err
		}
		if err := merged.Merge(stored); err != nil {
			return err
		}
		sketches[id] = merged
	}
	if err := storedRows.Err(); err != nil {
		return err
	}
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
