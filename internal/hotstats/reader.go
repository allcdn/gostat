package hotstats

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
	"gostat/internal/spiderstats"
)

const recentSearchScanLimit = 10000

type MinutePoint struct {
	Start, End         time.Time
	PV, UV, IP, Visits int64
}

type RealtimeSummary struct {
	PV, UV, IP, Visits int64
	Points             []MinutePoint
}

type AggregatePoint struct {
	Start, End                            time.Time
	PV, UV, IP, Visits                    int64
	CardSessions, CardBounces, CardClosed int64
	CardDurationMS                        int64
	CardAvailable                         bool
}

type AggregateRange struct {
	PV, UV, IP, Visits                    int64
	CardSessions, CardBounces, CardClosed int64
	CardDurationMS                        int64
	CardAvailable                         bool
	Points                                []AggregatePoint
}

type SessionRow struct {
	SessionKey       string
	VisitorKey       string
	SiteID           int64
	StartedAt        time.Time
	LastSeenAt       time.Time
	EndedAt          time.Time
	VisitorFirstSeen time.Time
	CohortFirstBound bool
	VisitorType      string
	EntryPath        string
	Host             string
	SourceType       string
	SourceDomain     string
	SearchKeyword    string
	SearchEngine     string
	Device           string
	OS               string
	Browser          string
	IPAddress        string
	IPSeenAt         time.Time
	UserAgent        string
	Country          string
	Region           string
	City             string
	ISP              string
	PageViews        int64
	DurationMS       int64
	ScrollDepth      int
	Pages            []string
}

type SpiderRow struct {
	spiderstats.Snapshot
}

func (s *Store) ReadRealtime(ctx context.Context, siteID int64, start, end time.Time) (RealtimeSummary, error) {
	if s == nil || s.client == nil {
		return RealtimeSummary{}, errors.New("hotstats client is nil")
	}
	if !end.After(start) {
		return RealtimeSummary{}, nil
	}
	cursor := start.UTC().Truncate(time.Minute)
	if end.Sub(start) > 30*time.Minute {
		return RealtimeSummary{}, errors.New("实时窗口不能超过 30 分钟")
	}
	// 一次事务管道读取同一时点的分钟桶和全窗口去重，不把多个分钟的 UV/IP 相加。
	type bucket struct {
		start  time.Time
		counts *redis.MapStringStringCmd
		uv, ip *redis.IntCmd
	}
	var buckets []bucket
	var uvKeys, ipKeys []string
	site := strconv.FormatInt(siteID, 10)
	pipe := s.client.TxPipeline()
	for ; cursor.Before(end); cursor = cursor.Add(time.Minute) {
		minute := cursor.Format("200601021504")
		uvKey, ipKey := s.key("rt-hll", site, minute, "v"), s.key("rt-hll", site, minute, "i")
		uvKeys, ipKeys = append(uvKeys, uvKey), append(ipKeys, ipKey)
		buckets = append(buckets, bucket{cursor, pipe.HGetAll(ctx, s.key("rt", site, minute)), pipe.PFCount(ctx, uvKey), pipe.PFCount(ctx, ipKey)})
	}
	uv, ip := pipe.PFCount(ctx, uvKeys...), pipe.PFCount(ctx, ipKeys...)
	if _, err := pipe.Exec(ctx); err != nil {
		return RealtimeSummary{}, err
	}
	out := RealtimeSummary{UV: uv.Val(), IP: ip.Val(), Points: make([]MinutePoint, 0, len(buckets))}
	for _, b := range buckets {
		values := b.counts.Val()
		point := MinutePoint{Start: b.start, End: b.start.Add(time.Minute), PV: parseInt(values["pv"]), Visits: parseInt(values["visits"]), UV: b.uv.Val(), IP: b.ip.Val()}
		out.PV += point.PV
		out.Visits += point.Visits
		out.Points = append(out.Points, point)
	}
	return out, nil
}

func (s *Store) ReadSessions(ctx context.Context, siteID int64, start, end time.Time, limit int) ([]SessionRow, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("hotstats client is nil")
	}
	if limit <= 0 {
		limit = 20
	}
	// 活动索引的调用方传入闭区间上界；与分页共用毫秒游标和有界管道。
	until := end.Add(time.Nanosecond)
	var pos VisitPosition
	var rows []SessionRow
	for remaining := limit; remaining > 0; {
		batch, err := s.readVisitsBatch(ctx, siteID, start, until, pos, remaining, -20, false)
		if err != nil {
			return nil, err
		}
		rows = append(rows, batch.Rows...)
		if batch.Next.SessionKey == "" {
			break
		}
		pos = batch.Next
		remaining -= batch.Scanned
	}
	return rows, nil
}

// 先恢复缺失的搜索索引，再按入口时间计数。索引不存在不代表没有搜索。
func (s *Store) countRecentSearchSessions(ctx context.Context, siteID int64, start, end time.Time) (int64, error) {
	if s == nil || s.client == nil {
		return 0, errors.New("hotstats client is nil")
	}
	if !end.After(start) {
		return 0, nil
	}
	site := strconv.FormatInt(siteID, 10)
	index := s.key("recent-search", site)
	exists, err := s.client.Exists(ctx, index).Result()
	if err != nil {
		return 0, err
	}
	if exists == 0 {
		if err := s.backfillRecentSearchIndex(ctx, site, index); err != nil {
			return 0, err
		}
	}
	return s.client.ZCount(ctx, index, strconv.FormatInt(start.UnixMilli(), 10), strconv.FormatInt(end.Add(-time.Nanosecond).UnixMilli(), 10)).Result()
}

// ErrSessionDetailCoverage 表示明细缺失或超出读取预算，无法核实会话列表。
var ErrSessionDetailCoverage = errors.New("session detail coverage unavailable")

// 索引和游标均按入口毫秒排序，后续活动时间不参与分页。
func (s *Store) readRecentSearchBatch(ctx context.Context, siteID int64, start, end time.Time, before VisitPosition, limit int, positionsOnly bool) (VisitBatch, error) {
	var batch VisitBatch
	site := strconv.FormatInt(siteID, 10)
	pairs, err := visitIndexPage.Run(ctx, s.client, []string{s.key("recent-search", site)},
		start.UnixMilli(), end.Add(-time.Nanosecond).UnixMilli(), before.At.UnixMilli(), before.SessionKey, limit, before.Inclusive).StringSlice()
	if err != nil || len(pairs) == 0 {
		return batch, err
	}
	if positionsOnly {
		return s.verifySkippedPositions(ctx, site, start, end, pairs, limit, true)
	}
	batch.Scanned = min(limit, len(pairs)/2)
	pipe := s.client.Pipeline()
	reads := make([]*redis.MapStringStringCmd, batch.Scanned)
	for i := range reads {
		reads[i] = pipe.HGetAll(ctx, s.key("session", site, pairs[2*i]))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return VisitBatch{}, err
	}
	for i, read := range reads {
		key := pairs[2*i]
		row, err := parseSession(key, read.Val())
		if err != nil {
			return VisitBatch{}, err
		}
		if row.SourceType != "search" || row.SearchKeyword == "" || row.StartedAt.Before(start) || !row.StartedAt.Before(end) ||
			strconv.FormatInt(row.StartedAt.UnixMilli(), 10) != pairs[2*i+1] {
			return VisitBatch{}, ErrSessionDetailCoverage
		}
		batch.Rows = append(batch.Rows, row)
	}
	if len(pairs)/2 > batch.Scanned {
		last := batch.Rows[batch.Scanned-1]
		batch.Next = VisitPosition{At: last.StartedAt, SessionKey: last.SessionKey}
	}
	return batch, s.fillVisitFirstSeen(ctx, site, batch.Rows)
}

type RecentSearchPage struct {
	Rows       []SessionRow
	Next       VisitPosition
	Candidates int64
	TotalRows  *int64
}

// ReadRecentSearchPage 以最后返回的 (入口毫秒, 会话键) 为排他边界。
// 有筛选的页码请求核验总数；游标续页只向后扫描，不把剩余命中数当作全周期总数。
func (s *Store) ReadRecentSearchPage(ctx context.Context, siteID int64, start, end time.Time, before VisitPosition, limit, offset int, selectRows func([]SessionRow) []SessionRow) (RecentSearchPage, error) {
	total, err := s.countRecentSearchSessions(ctx, siteID, start, end)
	if err != nil {
		return RecentSearchPage{}, err
	}
	out := RecentSearchPage{Candidates: total}
	if selectRows == nil {
		out.TotalRows = &total
	}
	fullCount := selectRows != nil && before.SessionKey == "" && total <= recentSearchScanLimit
	if limit <= 0 {
		limit = 20
	}
	skip := max(0, offset)
	if before.SessionKey != "" {
		skip = 0
	} else if skip > 0 && int64(skip) >= total && !fullCount {
		return out, nil
	} else if skip >= recentSearchScanLimit && int64(skip) < total {
		return RecentSearchPage{}, ErrSessionDetailCoverage
	}
	var matched int64
	scanned := 0
	pos := before
	for total > 0 {
		n := min(VisitBatchSize, recentSearchScanLimit-scanned)
		if n <= 0 {
			if len(out.Rows) == limit && !fullCount {
				out.Next = pos
				break
			}
			return RecentSearchPage{}, ErrSessionDetailCoverage
		}
		positionsOnly := selectRows == nil && skip > 0
		if positionsOnly {
			n = min(n, skip)
		} else if selectRows == nil {
			n = min(n, limit-len(out.Rows))
		}
		batch, err := s.readRecentSearchBatch(ctx, siteID, start, end, pos, n, positionsOnly)
		if err != nil {
			return RecentSearchPage{}, err
		}
		scanned += batch.Scanned
		if positionsOnly {
			skip -= batch.Scanned
			pos = batch.Next
			if pos.SessionKey == "" {
				break
			}
			continue
		}
		rows := batch.Rows
		if selectRows != nil {
			rows = selectRows(rows)
		}
		matched += int64(len(rows))
		drop := min(skip, len(rows))
		skip -= drop
		rows = rows[drop:]
		take := min(limit-len(out.Rows), len(rows))
		out.Rows = append(out.Rows, rows[:take]...)
		if take < len(rows) || (selectRows == nil && len(out.Rows) == limit && batch.Next.SessionKey != "") {
			last := out.Rows[len(out.Rows)-1]
			out.Next = VisitPosition{At: last.StartedAt, SessionKey: last.SessionKey}
			if !fullCount {
				break
			}
		}
		pos = batch.Next
		if pos.SessionKey == "" {
			break
		}
	}
	if fullCount {
		if int64(scanned) != total {
			return RecentSearchPage{}, ErrSessionDetailCoverage
		}
		out.TotalRows = &matched
	} else if selectRows == nil && before.SessionKey == "" && int64(len(out.Rows)) != min(int64(limit), max(0, total-int64(offset))) {
		return RecentSearchPage{}, ErrSessionDetailCoverage
	}
	return out, nil
}

// ReadRecentSearchSessions 保留无游标的关键词和页码读法，共用同一批读与覆盖校验。
func (s *Store) ReadRecentSearchSessions(ctx context.Context, siteID int64, start, end time.Time, keyword string, limit, offset int) ([]SessionRow, int64, error) {
	var selectRows func([]SessionRow) []SessionRow
	if keyword != "" {
		selectRows = func(rows []SessionRow) []SessionRow {
			matched := rows[:0]
			for _, row := range rows {
				if strings.Contains(row.SearchKeyword, keyword) {
					matched = append(matched, row)
				}
			}
			return matched
		}
	}
	page, err := s.ReadRecentSearchPage(ctx, siteID, start, end, VisitPosition{}, limit, offset, selectRows)
	if err != nil {
		return nil, 0, err
	}
	if page.TotalRows == nil {
		return nil, 0, ErrSessionDetailCoverage
	}
	return page.Rows, *page.TotalRows, nil
}

func (s *Store) backfillRecentSearchIndex(ctx context.Context, site, indexKey string) error {
	// 活动索引只用于发现会话；窗口内进入的会话也可能在窗口结束后继续活动。
	keys, err := s.client.ZRevRangeByScore(ctx, s.key("sessions", site, "active"), &redis.ZRangeBy{
		Min: strconv.FormatInt(s.now().Add(-s.detailTTL).UnixMilli(), 10), Max: "+inf", Count: recentSearchScanLimit + 1,
	}).Result()
	if err != nil {
		return err
	}
	if len(keys) > recentSearchScanLimit {
		return ErrSessionDetailCoverage
	}
	var members []redis.Z
	for len(keys) > 0 {
		batch := keys[:min(len(keys), VisitBatchSize)]
		pipe := s.client.Pipeline()
		reads := make([]*redis.MapStringStringCmd, len(batch))
		for i, key := range batch {
			reads[i] = pipe.HGetAll(ctx, s.key("session", site, key))
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return err
		}
		for i, read := range reads {
			values := read.Val()
			if len(values) == 0 {
				return ErrSessionDetailCoverage
			}
			if values["source_type"] != "search" || values["search_keyword"] == "" {
				continue
			}
			row, err := parseSession(batch[i], values)
			if err != nil {
				return err
			}
			if row.StartedAt.IsZero() {
				return ErrSessionDetailCoverage
			}
			members = append(members, redis.Z{Score: float64(row.StartedAt.UnixMilli()), Member: row.SessionKey})
		}
		keys = keys[len(batch):]
	}
	if len(members) != 0 {
		write := s.client.TxPipeline()
		for len(members) > 0 {
			batch := members[:min(VisitBatchSize, len(members))]
			write.ZAdd(ctx, indexKey, batch...)
			members = members[len(batch):]
		}
		write.Expire(ctx, indexKey, s.detailTTL)
		if _, err := write.Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CountSessions(ctx context.Context, siteID int64, start, end time.Time) (int64, error) {
	if s == nil || s.client == nil {
		return 0, errors.New("hotstats client is nil")
	}
	return s.client.ZCount(ctx, s.key("sessions", strconv.FormatInt(siteID, 10), "active"),
		strconv.FormatInt(start.UTC().UnixMilli(), 10), strconv.FormatInt(end.UTC().UnixMilli(), 10)).Result()
}

// ReadSiteAggregateRange 读取尚未落库或日报小时明细缺失时的 Redis 站点聚合，
// 只覆盖热聚合 TTL 内的时间范围，不能替代 MariaDB 历史查询。
func (s *Store) ReadSiteAggregateRange(ctx context.Context, siteID int64, start, end time.Time, locName, granularity string) (AggregateRange, error) {
	if s == nil || s.client == nil {
		return AggregateRange{}, errors.New("hotstats client is nil")
	}
	loc, err := loadLocation(locName)
	if err != nil {
		return AggregateRange{}, err
	}
	if !end.After(start) {
		return AggregateRange{}, nil
	}
	var out AggregateRange
	site := strconv.FormatInt(siteID, 10)
	type bucket struct {
		start, end time.Time
		key        string
	}
	var buckets []bucket
	if granularity == "hour" {
		cursor := start.UTC().Truncate(time.Hour)
		for cursor.Before(end) {
			next := cursor.Add(time.Hour)
			buckets = append(buckets, bucket{start: cursor, end: next, key: cursor.Format("2006010215")})
			cursor = next
		}
	} else {
		localStart := start.In(loc)
		cursor := time.Date(localStart.Year(), localStart.Month(), localStart.Day(), 0, 0, 0, 0, loc)
		for cursor.Before(end.In(loc)) {
			next := cursor.AddDate(0, 0, 1)
			buckets = append(buckets, bucket{start: cursor.UTC(), end: next.UTC(), key: cursor.Format(time.DateOnly)})
			cursor = next
		}
	}
	uvKeys, ipKeys := make([]string, 0, len(buckets)), make([]string, 0, len(buckets))
	aggregateKind := "day"
	if granularity == "hour" {
		aggregateKind = "hour"
	}
	allCards, hasCards := true, false
	for _, item := range buckets {
		values, err := s.client.HGetAll(ctx, s.key("agg", aggregateKind, site, item.key)).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return AggregateRange{}, err
		}
		if len(values) == 0 {
			continue
		}
		uvKey := s.key("hll", site, item.key, "v", "site")
		ipKey := s.key("hll", site, item.key, "i", "site")
		uv, ip, err := s.countHLL(ctx, []string{uvKey}, []string{ipKey})
		if err != nil {
			return AggregateRange{}, err
		}
		point := AggregatePoint{
			Start: item.start, End: item.end, PV: parseInt(values["pv"]), UV: uv, IP: ip,
			Visits: parseInt(values["visits"]),
		}
		if point.PV == 0 && point.Visits == 0 {
			continue
		}
		if card, ok := readCardSnapshot(values); ok && card.sessions == point.Visits {
			point.CardSessions, point.CardBounces = card.sessions, card.bounces
			point.CardClosed, point.CardDurationMS = card.closed, card.durationMS
			point.CardAvailable = true
			hasCards = true
			out.CardSessions += card.sessions
			out.CardBounces += card.bounces
			out.CardClosed += card.closed
			out.CardDurationMS += card.durationMS
		} else {
			allCards = false
		}
		out.PV += point.PV
		out.Visits += point.Visits
		out.Points = append(out.Points, point)
		uvKeys = append(uvKeys, uvKey)
		ipKeys = append(ipKeys, ipKey)
	}
	out.UV, out.IP, err = s.countHLL(ctx, uvKeys, ipKeys)
	if err != nil {
		return AggregateRange{}, err
	}
	out.CardAvailable = len(out.Points) > 0 && hasCards && allCards
	return out, nil
}

func (s *Store) ReadHLLRange(ctx context.Context, siteID int64, start, end time.Time, scope string) (int64, int64, error) {
	if s == nil || s.client == nil {
		return 0, 0, errors.New("hotstats client is nil")
	}
	if !end.After(start) {
		return 0, 0, nil
	}
	site := strconv.FormatInt(siteID, 10)
	scopeParts := strings.Split(scope, ":")
	uvKeys, ipKeys := []string{}, []string{}
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		if scope == "site" {
			uvKeys = append(uvKeys, s.key("hll", site, date, "v", "site"))
			ipKeys = append(ipKeys, s.key("hll", site, date, "i", "site"))
			continue
		}
		if len(scopeParts) == 3 && scopeParts[0] == "dim" {
			uvKeys = append(uvKeys, s.key("hll", site, date, "v", "dim", scopeParts[1], scopeParts[2]))
			ipKeys = append(ipKeys, s.key("hll", site, date, "i", "dim", scopeParts[1], scopeParts[2]))
		}
	}
	return s.countHLL(ctx, uvKeys, ipKeys)
}

func (s *Store) ReadSpider(ctx context.Context, siteID int64, start, end time.Time) ([]SpiderRow, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("hotstats client is nil")
	}
	keys, err := s.spiderBucketKeys(ctx, siteID, start, end)
	if err != nil {
		return nil, err
	}
	rows := make([]SpiderRow, 0)
	for _, key := range keys {
		snapshot, err := readSpiderSnapshot(ctx, s.client, key)
		if errors.Is(err, errHotKeyMissing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, SpiderRow{Snapshot: snapshot})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Browser < rows[j].Browser })
	return rows, nil
}

func (s *Store) countHLL(ctx context.Context, uvKeys, ipKeys []string) (int64, int64, error) {
	uv, err := s.pfCount(ctx, uvKeys)
	if err != nil {
		return 0, 0, err
	}
	ip, err := s.pfCount(ctx, ipKeys)
	if err != nil {
		return 0, 0, err
	}
	return uv, ip, nil
}

func (s *Store) pfCount(ctx context.Context, keys []string) (int64, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	count, err := s.client.PFCount(ctx, keys...).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return count, err
}

// EvictedKeys 返回 Redis 启动以来的淘汰 Key 数量，用于提示热数据可能不完整。
func (s *Store) EvictedKeys(ctx context.Context) (uint64, error) {
	if s == nil || s.client == nil {
		return 0, errors.New("hotstats client is nil")
	}
	info, err := s.client.Info(ctx, "stats").Result()
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(info, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && key == "evicted_keys" {
			count, parseErr := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if parseErr != nil {
				return 0, parseErr
			}
			return count, nil
		}
	}
	return 0, nil
}

func parseSession(key string, values map[string]string) (SessionRow, error) {
	row := SessionRow{
		SessionKey: key, VisitorKey: values["visitor_key"], Host: domain.CanonicalHost(values["host"]),
		SourceType: values["source_type"], SourceDomain: values["source_domain"],
		SearchKeyword: values["search_keyword"], Device: values["device"], OS: values["os"],
		SearchEngine: values["search_engine"], VisitorType: values["visitor_type"], CohortFirstBound: values["cohort_first_bound"] != "0",
		Browser: values["browser"], IPAddress: values["ip_address"], UserAgent: values["user_agent"],
		Country: values["country"], Region: values["region"], City: values["city"], ISP: values["isp"],
		PageViews: parseInt(values["page_views"]), DurationMS: parseInt(values["duration_ms"]),
		ScrollDepth: int(parseInt(values["scroll_depth"])),
	}
	row.SiteID = parseInt(values["site_id"])
	if ms := parseInt(values["ip_seen_ms"]); ms > 0 {
		row.IPSeenAt = time.UnixMilli(ms).UTC()
	}
	var err error
	if row.StartedAt, err = parseTime(values["started_at"]); err != nil {
		return SessionRow{}, err
	}
	if row.VisitorFirstSeen, err = parseTime(values["visitor_first_seen_at"]); err != nil {
		return SessionRow{}, err
	}
	if row.LastSeenAt, err = parseTime(values["last_seen_at"]); err != nil {
		return SessionRow{}, err
	}
	if values["ended_at"] != "" {
		if row.EndedAt, err = parseTime(values["ended_at"]); err != nil {
			return SessionRow{}, err
		}
	}
	row.EntryPath = strings.TrimSpace(values["entry_path"])
	return row, nil
}

func sessionVisitorType(firstSeen, startedAt time.Time) string {
	if firstSeen.IsZero() || startedAt.IsZero() {
		return "unknown"
	}
	if !firstSeen.Before(startedAt) {
		return "new"
	}
	return "old"
}

func parseTime(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, value)
}

func parseInt(value string) int64 {
	n, _ := strconv.ParseInt(value, 10, 64)
	return n
}
