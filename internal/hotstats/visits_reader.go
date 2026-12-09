package hotstats

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const VisitBatchSize = 128

type VisitPosition struct {
	At         time.Time
	SessionKey string
	Inclusive  bool
}

type VisitBatch struct {
	Rows    []SessionRow
	Scanned int
	Next    VisitPosition
}

// 续页排除边界，本页重载包含边界。两者都不依赖成员还在原排名。
// 原成员过期或移动时，仅在同分区间二分查找；不会枚举整个同分区间。
var visitIndexPage = redis.NewScript(`
local low, high, at, member = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
local inclusive = ARGV[6] == '1'
local first = redis.call('ZCOUNT', KEYS[1], '(' .. high, '+inf')
local stop = redis.call('ZCOUNT', KEYS[1], low, '+inf')
if member ~= '' and tonumber(at) <= tonumber(high) then
  if tonumber(at) < tonumber(low) then return {} end
  local rank = redis.call('ZREVRANK', KEYS[1], member, 'WITHSCORE')
  if rank and tonumber(rank[2]) == tonumber(at) then
    first = rank[1] + (inclusive and 0 or 1)
  else
    first = redis.call('ZCOUNT', KEYS[1], '(' .. at, '+inf')
    local right = first + redis.call('ZCOUNT', KEYS[1], at, at)
    while first < right do
      local mid = math.floor((first + right) / 2)
      local key = redis.call('ZREVRANGE', KEYS[1], mid, mid)[1]
      if key > member or (not inclusive and key == member) then first = mid + 1 else right = mid end
    end
  end
end
if first >= stop then return {} end
return redis.call('ZREVRANGE', KEYS[1], first, math.min(stop - 1, first + tonumber(ARGV[5])), 'WITHSCORES')
`)

// ReadVisitsBatch 分批读取访问明细。即使哈希已过期，续读位置仍按已扫描的索引成员推进。
func (s *Store) ReadVisitsBatch(ctx context.Context, siteID int64, start, end time.Time, before VisitPosition, limit int, positionsOnly bool) (VisitBatch, error) {
	return s.readVisitsBatch(ctx, siteID, start, end, before, limit, -1, positionsOnly)
}

func (s *Store) readVisitsBatch(ctx context.Context, siteID int64, start, end time.Time, before VisitPosition, limit int, pageTail int64, positionsOnly bool) (VisitBatch, error) {
	var out VisitBatch
	if s == nil || s.client == nil {
		return out, errors.New("hotstats client is nil")
	}
	if !end.After(start) || limit <= 0 {
		return out, nil
	}
	limit = min(limit, VisitBatchSize)
	site := strconv.FormatInt(siteID, 10)
	pairs, err := visitIndexPage.Run(ctx, s.client, []string{s.key("sessions", site, "active")},
		start.UnixMilli(), end.Add(-time.Nanosecond).UnixMilli(), before.At.UnixMilli(), before.SessionKey, limit, before.Inclusive).StringSlice()
	if err != nil || len(pairs) == 0 {
		return out, err
	}
	if positionsOnly {
		return s.verifySkippedPositions(ctx, site, start, end, pairs, limit, false)
	}
	out.Scanned = min(limit, len(pairs)/2)
	positions := make([]VisitPosition, out.Scanned)
	for i := range positions {
		key := pairs[2*i]
		ms, err := strconv.ParseInt(pairs[2*i+1], 10, 64)
		if err != nil {
			return VisitBatch{}, err
		}
		positions[i] = VisitPosition{At: time.UnixMilli(ms).UTC(), SessionKey: key}
	}
	if len(pairs)/2 > out.Scanned {
		out.Next = positions[out.Scanned-1]
	}
	pipe := s.client.Pipeline()
	hashes := make([]*redis.MapStringStringCmd, out.Scanned)
	pages := make([]*redis.StringSliceCmd, out.Scanned)
	for i, pos := range positions {
		hashes[i] = pipe.HGetAll(ctx, s.key("session", site, pos.SessionKey))
		pages[i] = pipe.LRange(ctx, s.key("session-pages", site, pos.SessionKey), pageTail, -1)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return VisitBatch{}, err
	}
	for i, pos := range positions {
		if len(hashes[i].Val()) == 0 {
			continue
		}
		row, err := parseSession(pos.SessionKey, hashes[i].Val())
		if err != nil {
			return VisitBatch{}, err
		}
		// 读取索引后会话可能再次活动，不能拿新活动时间作为旧位置的游标。
		if row.LastSeenAt.UnixMilli() != pos.At.UnixMilli() || row.LastSeenAt.Before(start) || !row.LastSeenAt.Before(end) {
			continue
		}
		row.Pages = pages[i].Val()
		out.Rows = append(out.Rows, row)
	}
	return out, s.fillVisitFirstSeen(ctx, site, out.Rows)
}

// 索引可能比会话散列存活更久。跳过的记录只核对排序时间和必要的搜索归因。
func (s *Store) verifySkippedPositions(ctx context.Context, site string, start, end time.Time, pairs []string, limit int, search bool) (VisitBatch, error) {
	out := VisitBatch{Scanned: min(limit, len(pairs)/2)}
	fields := []string{"last_seen_at"}
	if search {
		fields = []string{"started_at", "source_type", "search_keyword"}
	}
	pipe := s.client.Pipeline()
	reads := make([]*redis.SliceCmd, out.Scanned)
	for i := range reads {
		reads[i] = pipe.HMGet(ctx, s.key("session", site, pairs[2*i]), fields...)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return VisitBatch{}, err
	}
	for i, read := range reads {
		values := read.Val()
		stamp, _ := values[0].(string)
		at, err := parseTime(stamp)
		if err != nil || at.Before(start) || !at.Before(end) || strconv.FormatInt(at.UnixMilli(), 10) != pairs[2*i+1] {
			return VisitBatch{}, ErrSessionDetailCoverage
		}
		if search && (values[1] != "search" || values[2] == nil || values[2] == "") {
			return VisitBatch{}, ErrSessionDetailCoverage
		}
		if i == out.Scanned-1 && len(pairs)/2 > out.Scanned {
			out.Next = VisitPosition{At: at, SessionKey: pairs[2*i]}
		}
	}
	return out, nil
}

// 老会话的首次访问时间在独立键中，按批次兼容两种格式，不为每条明细单独往返。
func (s *Store) fillVisitFirstSeen(ctx context.Context, site string, rows []SessionRow) error {
	for _, legacy := range []bool{false, true} {
		pipe := s.client.Pipeline()
		var reads map[int]*redis.StringCmd
		for i, row := range rows {
			if !row.VisitorFirstSeen.IsZero() || row.VisitorKey == "" {
				continue
			}
			if reads == nil {
				reads = make(map[int]*redis.StringCmd)
			}
			if legacy {
				reads[i] = pipe.HGet(ctx, s.key("visitor", site, row.VisitorKey), "first_seen")
			} else {
				reads[i] = pipe.Get(ctx, s.key("visitor-first", site, row.VisitorKey))
			}
		}
		if len(reads) == 0 {
			break
		}
		if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		for i, cmd := range reads {
			value, err := cmd.Result()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			rows[i].VisitorFirstSeen, _ = parseTime(value)
		}
	}
	for i := range rows {
		row := &rows[i]
		if !row.VisitorFirstSeen.IsZero() {
			row.VisitorType = sessionVisitorType(row.VisitorFirstSeen, row.StartedAt)
		} else if row.VisitorType != "new" && row.VisitorType != "old" {
			row.VisitorType = "unknown"
		}
	}
	return nil
}
