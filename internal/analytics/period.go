package analytics

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"gostat/internal/domain"
)

const identityMigration = "015_metric_identities"

// 筛选报表的范围最多为 MaxReportDays。按日期驱动成员查询，可让 MariaDB 使用主键最前面的四列进行探测。
const requestedDates = `WITH RECURSIVE dates(dt) AS (SELECT CAST(? AS DATE) UNION ALL
	SELECT dt+INTERVAL 1 DAY FROM dates WHERE dt+INTERVAL 1 DAY<?)`

// 否则，时间索引可能会针对每个身份仅按站点前缀进行一次选择。
const firstSeenForIdentity = ` LEFT JOIN visitor_first_seen f FORCE INDEX (PRIMARY) ON a.kind='v'
	AND f.site_id=? AND f.visitor_key=CONVERT(a.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci`

func (s *Store) identityCutover(ctx context.Context) (sql.NullTime, error) {
	if s.cutover != nil {
		return *s.cutover, nil
	}
	var applied sql.NullTime
	err := s.reader().QueryRowContext(ctx, `SELECT MAX(applied_at) FROM schema_migrations WHERE version=?`, identityMigration).Scan(&applied)
	// 迁移边界在同一个只读快照中固定，概况的多张卡片共用这一次读取。
	if err == nil && s.readTx != nil {
		s.cutover = &applied
	}
	return applied, err
}

// 驱动返回的 DATE 是民用日期，不是需要转换到站点时区的时间点。
func civilDate(d time.Time, loc *time.Location) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

type periodBucket struct {
	start, end time.Time
	Summary
	first, last                  time.Time
	days                         int
	visitorDays, ipDays          int64
	maxUV, maxIP, maxNew, maxOld int64
	sumNew                       int64
	closed, duration             int64
}

// 宽度为零表示整个请求周期；否则，时间桶从周期首个本地日期开始划分，最后一个桶可能较短。
func periodIndex(start, day time.Time, width int) int {
	if width == 0 {
		return 0
	}
	days := civilDate(day, time.UTC).Sub(civilDate(start, time.UTC)) / (24 * time.Hour)
	return int(days) / width
}

// 采集聚合沿用百分号编码的文本键，演示数据使用原文。标签校验避免把字面百分号匹配给其他值。
func (f dimensionFilter) encodedTextKey() string {
	switch f.Dimension {
	case "region", "browser", "os", "search_keyword":
		if key := domain.DimensionKey(f.Value); key != f.Value {
			return key
		}
	}
	return ""
}

func (s *Store) periodBuckets(ctx context.Context, siteID int64, start, end time.Time, width int, filters []dimensionFilter, classify bool) ([]periodBucket, error) {
	if len(filters) > 1 {
		return nil, errJointDimension
	}
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	table, extra, stats := "daily_metrics", "", "new_visitors,old_visitors,sessions_closed,total_duration_ms"
	args := []any{siteID, from, until}
	var encoded string
	if len(filters) > 0 {
		f := filters[0]
		table, extra, stats = "dimension_daily", " AND dimension=? AND dimension_hash=UNHEX(SHA2(?,256))", "0,0,0,0"
		args = append(args, f.Dimension, f.Value)
		if encoded = f.encodedTextKey(); encoded != "" {
			extra = " AND dimension=? AND dimension_hash IN (UNHEX(SHA2(?,256)),UNHEX(SHA2(?,256))) AND BINARY label=?"
			args = append(args, encoded, f.Value)
		}
	}
	rows, err := s.reader().QueryContext(ctx, `SELECT bucket_date,pv,uv,ip,visits,`+stats+` FROM `+table+
		` d WHERE site_id=? AND bucket_date>=? AND bucket_date<?`+extra+` ORDER BY bucket_date`, args...)
	if err != nil {
		return nil, fmt.Errorf("read period aggregates: %w", err)
	}
	defer rows.Close()
	buckets := make([]periodBucket, 0)
	positions := make(map[int]int)
	for rows.Next() {
		var day time.Time
		var pv, uv, ip, visits, fresh, old, closed, duration int64
		if err := rows.Scan(&day, &pv, &uv, &ip, &visits, &fresh, &old, &closed, &duration); err != nil {
			return nil, err
		}
		day = civilDate(day, start.Location())
		slot := periodIndex(start, day, width)
		position, exists := positions[slot]
		if !exists {
			bucketStart := start.AddDate(0, 0, slot*width)
			bucketEnd := end
			if width > 0 && bucketStart.AddDate(0, 0, width).Before(end) {
				bucketEnd = bucketStart.AddDate(0, 0, width)
			}
			position = len(buckets)
			buckets = append(buckets, periodBucket{start: bucketStart, end: bucketEnd, first: day})
			positions[slot] = position
		}
		b := &buckets[position]
		if b.days == 0 || !day.Before(b.last) {
			b.days++
		}
		b.last = day.AddDate(0, 0, 1)
		b.PV += pv
		b.Visits += visits
		b.visitorDays += uv
		b.ipDays += ip
		b.maxUV, b.maxIP = max(b.maxUV, uv), max(b.maxIP, ip)
		b.maxNew, b.maxOld = max(b.maxNew, fresh), max(b.maxOld, old)
		b.sumNew += fresh
		b.closed += closed
		b.duration += duration
	}
	if err := rows.Err(); err != nil || len(buckets) == 0 {
		return buckets, err
	}
	for i := range buckets {
		b := &buckets[i]
		b.UV, b.IP = b.maxUV, b.maxIP
		if classify {
			b.NewVisitors = min(b.maxNew, b.UV)
			b.OldVisitors = min(b.maxOld, max(0, b.UV-b.NewVisitors))
		} else {
			b.NewVisitors = min(b.sumNew, b.UV)
			b.OldVisitors = max(0, b.UV-b.NewVisitors)
		}
		b.Sessions = b.Visits
		b.AvgDuration = averageDuration(b.duration, b.closed)
		b.Coverage = &Coverage{Start: b.first, End: b.last, State: "partial", Accuracy: "estimated", Reason: "incomplete_identity_coverage"}
	}
	if s.hllOnly {
		if err := s.mergeMetricHLLBuckets(ctx, siteID, start, end, width, filters, positions, buckets); err != nil {
			return nil, err
		}
		return buckets, nil
	}
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return nil, err
	}
	if !applied.Valid {
		return buckets, nil
	}
	// 单日数据本身就是独立聚合。多日时间桶和访客分组需要成员事实，保留的演示数据也一样。
	if width == 1 && encoded == "" && (!classify || len(filters) == 0) {
		for i := range buckets {
			b := &buckets[i]
			if !b.first.Before(applied.Time) && (!classify || b.maxNew+b.maxOld == b.UV) {
				b.Coverage.State, b.Coverage.Accuracy, b.Coverage.Reason = "complete", "exact", ""
			}
		}
		return buckets, nil
	}
	query, factArgs := periodIdentityQuery(siteID, start, end, width, filters, classify)
	identities, err := s.reader().QueryContext(ctx, query, factArgs...)
	if err != nil {
		return nil, fmt.Errorf("read period identities: %w", err)
	}
	defer identities.Close()
	for identities.Next() {
		var slot int
		var uv, ip, visitorDays, ipDays, fresh, old int64
		if err := identities.Scan(&slot, &uv, &ip, &visitorDays, &ipDays, &fresh, &old); err != nil {
			return nil, err
		}
		position, ok := positions[slot]
		if !ok {
			continue
		}
		b := &buckets[position]
		b.UV, b.IP = max(b.maxUV, uv), max(b.maxIP, ip)
		if classify && uv > 0 {
			b.NewVisitors, b.OldVisitors = fresh, old
		} else {
			b.NewVisitors = min(b.sumNew, b.UV)
			b.OldVisitors = max(0, b.UV-b.NewVisitors)
		}
		if len(filters) <= 1 && !b.start.Before(applied.Time) && b.days == naturalDays(b.start, b.end.AddDate(0, 0, -1)) &&
			visitorDays == b.visitorDays && ipDays == b.ipDays && (!classify || fresh+old == uv) {
			b.Coverage.State, b.Coverage.Accuracy, b.Coverage.Reason = "complete", "exact", ""
		}
	}
	if err := identities.Err(); err != nil {
		return nil, err
	}
	if len(filters) == 0 && width != 1 {
		for _, bucket := range buckets {
			if bucket.Coverage.Accuracy != "exact" {
				return buckets, s.mergeArchivedIPs(ctx, siteID, start, end, width, positions, buckets)
			}
		}
	}
	return buckets, nil
}

// mergeMetricHLLBuckets 合并每日估算值；Redis 仍在明细周期内时优先做跨日 PFCOUNT。
func (s *Store) mergeMetricHLLBuckets(ctx context.Context, siteID int64, start, end time.Time, width int, filters []dimensionFilter, positions map[int]int, buckets []periodBucket) error {
	scope := "site"
	if len(filters) == 1 {
		filter := filters[0]
		digest := sha256.Sum256([]byte(filter.Value))
		scope = "dim:" + filter.Dimension + ":" + hex.EncodeToString(digest[:])
	}
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	rows, err := s.reader().QueryContext(ctx, `SELECT bucket_date,kind,estimate
		FROM metric_hll_days WHERE site_id=? AND scope=? AND bucket_date>=? AND bucket_date<?
		ORDER BY bucket_date,kind`, siteID, scope, from, until)
	if err != nil {
		return fmt.Errorf("read metric HLL: %w", err)
	}
	defer rows.Close()
	merged := make(map[int]map[string]int64)
	for rows.Next() {
		var day time.Time
		var kind string
		var estimate int64
		if err := rows.Scan(&day, &kind, &estimate); err != nil {
			return err
		}
		slot := periodIndex(start, civilDate(day, start.Location()), width)
		if _, ok := positions[slot]; !ok {
			continue
		}
		if merged[slot] == nil {
			merged[slot] = make(map[string]int64)
		}
		if estimate > merged[slot][kind] {
			merged[slot][kind] = estimate
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for slot, kinds := range merged {
		idx, ok := positions[slot]
		if !ok {
			continue
		}
		b := &buckets[idx]
		if estimate := kinds["v"]; estimate > 0 {
			b.UV = max(b.UV, estimate)
		}
		if estimate := kinds["i"]; estimate > 0 {
			b.IP = max(b.IP, estimate)
		}
		b.NewVisitors = min(b.sumNew, b.UV)
		b.OldVisitors = max(0, b.UV-b.NewVisitors)
		b.Coverage.Accuracy = "estimated"
		b.Coverage.Reason = "hll_estimate"
	}
	if s.hot != nil {
		for i := range buckets {
			b := &buckets[i]
			uv, ip, err := s.hot.ReadHLLRange(ctx, siteID, b.start, b.end, scope)
			if err != nil {
				return err
			}
			if uv > 0 {
				b.UV = max(b.UV, uv)
			}
			if ip > 0 {
				b.IP = max(b.IP, ip)
			}
			b.NewVisitors = min(b.sumNew, b.UV)
			b.OldVisitors = max(0, b.UV-b.NewVisitors)
			b.Coverage.Accuracy = "estimated"
			b.Coverage.Reason = "hll_estimate"
		}
	}
	return nil
}

func periodIdentityQuery(siteID int64, start, end time.Time, width int, filters []dimensionFilter, classify bool) (string, []any) {
	slot := "0"
	var groupArgs []any
	if width > 0 {
		slot = "(DATEDIFF(d.bucket_date,?) DIV ?)"
		groupArgs = []any{start.Format(dateLayout), width}
	}
	from, until := start.Format(dateLayout), end.Format(dateLayout)
	prefix, source := "", "metric_identity_days d WHERE d.site_id=? AND d.bucket_date>=? AND d.bucket_date<?"
	groupArgs = append(groupArgs, siteID)
	if len(filters) > 0 {
		f := filters[0]
		prefix = requestedDates + " "
		if encoded := f.encodedTextKey(); encoded != "" {
			source = `dates STRAIGHT_JOIN dimension_daily k ON k.bucket_date=dates.dt
				STRAIGHT_JOIN dimension_identity_days d ON d.site_id=k.site_id AND d.bucket_date=k.bucket_date
				AND d.dimension=CONVERT(k.dimension USING ascii) AND d.dimension_hash=k.dimension_hash
				WHERE k.site_id=? AND k.dimension=? AND k.dimension_hash IN (UNHEX(SHA2(?,256)),UNHEX(SHA2(?,256))) AND BINARY k.label=?`
			groupArgs = append(groupArgs, f.Dimension, f.Value, encoded, f.Value)
		} else {
			source = "dates STRAIGHT_JOIN dimension_identity_days d ON d.bucket_date=dates.dt WHERE d.site_id=? AND d.dimension=? AND d.dimension_hash=UNHEX(SHA2(?,256))"
			groupArgs = append(groupArgs, f.Dimension, f.Value)
		}
	} else {
		groupArgs = append(groupArgs, from, until)
	}
	grouped := "SELECT " + slot + " AS slot,kind,identity_key,COUNT(*) AS membership FROM " + source + " GROUP BY slot,kind,identity_key"
	counts, join := "0,0", ""
	var args []any
	if classify {
		join = firstSeenForIdentity
		if width == 0 {
			counts = `COUNT(CASE WHEN f.first_valid_at>=? AND f.first_valid_at<? THEN 1 END),COUNT(CASE WHEN f.first_valid_at<? THEN 1 END)`
			args = []any{start.UTC(), end.UTC(), start.UTC()}
		} else {
			counts = `COUNT(CASE WHEN f.first_bucket>=DATE_ADD(?,INTERVAL a.slot*? DAY) AND
				f.first_bucket<LEAST(?,DATE_ADD(?,INTERVAL (a.slot+1)*? DAY)) THEN 1 END),
				COUNT(CASE WHEN f.first_bucket<DATE_ADD(?,INTERVAL a.slot*? DAY) THEN 1 END)`
			args = []any{start.Format(dateLayout), width, end.Format(dateLayout), start.Format(dateLayout), width, start.Format(dateLayout), width}
		}
	}
	args = append(args, groupArgs...)
	if prefix != "" {
		args = append([]any{from, until}, args...)
	}
	if classify {
		args = append(args, siteID)
	}
	return prefix + `SELECT a.slot,SUM(a.kind='v'),SUM(a.kind='i'),SUM(IF(a.kind='v',a.membership,0)),
		SUM(IF(a.kind='i',a.membership,0)),` + counts + " FROM (" + grouped + ") a" + join + " GROUP BY a.slot", args
}

func emptySummary(at time.Time) Summary {
	return Summary{Coverage: &Coverage{Start: at, End: at, State: "partial", Accuracy: "estimated", Reason: "incomplete_identity_coverage"}}
}

func (s *Store) periodSummary(ctx context.Context, siteID int64, start, end time.Time, filters []dimensionFilter, classify bool) (Summary, error) {
	if !end.After(start) {
		return emptySummary(start), nil
	}
	if !dateAt(start, start.Location()).Equal(start) || !dateAt(end, start.Location()).Equal(end) {
		return s.partialSummary(ctx, siteID, start, end, filters, classify)
	}
	buckets, err := s.periodBuckets(ctx, siteID, start, end, 0, filters, classify)
	if err != nil || len(buckets) == 0 {
		return emptySummary(start), err
	}
	return buckets[0].Summary, nil
}
