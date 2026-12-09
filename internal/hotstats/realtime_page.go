package hotstats

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type RealtimeSessionPage struct {
	Rows         []SessionRow
	Total        int64
	IndexMissing bool
	Incomplete   bool
}

// 在同一索引快照中数出窗口内和窗口后的成员，再按排名取页，不遍历 offset 个成员。
var realtimePageIndex = redis.NewScript(`
local total = redis.call('ZCOUNT', KEYS[1], ARGV[1], ARGV[2])
if total == 0 and redis.call('EXISTS', KEYS[1]) == 0 then return {} end
local offset = tonumber(ARGV[3])
if offset >= total then return {tostring(total)} end
local newer = redis.call('ZCOUNT', KEYS[1], '(' .. ARGV[2], '+inf')
local page = redis.call('ZREVRANGE', KEYS[1], newer + offset,
  newer + math.min(total, offset + tonumber(ARGV[4])) - 1, 'WITHSCORES')
table.insert(page, 1, tostring(total))
return page
`)

// ReadRealtimeSessionPage 读取 [start,end) 内未筛选的活动会话，同毫秒按会话键倒序。
func (s *Store) ReadRealtimeSessionPage(ctx context.Context, siteID int64, start, end time.Time, limit, offset int) (RealtimeSessionPage, error) {
	var out RealtimeSessionPage
	if s == nil || s.client == nil {
		return out, errors.New("hotstats client is nil")
	}
	if limit < 1 || limit > 500 || offset < 0 {
		return out, errors.New("实时会话分页参数无效")
	}
	if !end.After(start) {
		return out, nil
	}
	site := strconv.FormatInt(siteID, 10)
	values, err := realtimePageIndex.Run(ctx, s.client, []string{s.key("sessions", site, "active")},
		start.UnixMilli(), end.Add(-time.Nanosecond).UnixMilli(), offset, limit).StringSlice()
	if err != nil {
		return out, err
	}
	if len(values) == 0 {
		out.IndexMissing = true
		return out, nil
	}
	out.Total, err = strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return out, err
	}
	for pairs := range slices.Chunk(values[1:], 2*VisitBatchSize) {
		n := len(pairs) / 2
		pipe := s.client.Pipeline()
		hashes := make([]*redis.MapStringStringCmd, n)
		paths := make([]*redis.StringSliceCmd, n)
		for i := range n {
			key := pairs[2*i]
			hashes[i] = pipe.HGetAll(ctx, s.key("session", site, key))
			paths[i] = pipe.LRange(ctx, s.key("session-pages", site, key), -1, -1)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return RealtimeSessionPage{}, err
		}
		first := len(out.Rows)
		for i, hash := range hashes {
			row, err := parseSession(pairs[2*i], hash.Val())
			// 散列可能已淘汰或在索引读取后发生更新；不拿别页的成员补位。
			if err != nil || row.LastSeenAt.Before(start) || !row.LastSeenAt.Before(end) ||
				strconv.FormatInt(row.LastSeenAt.UnixMilli(), 10) != pairs[2*i+1] {
				out.Incomplete = true
				continue
			}
			row.Pages = paths[i].Val()
			out.Rows = append(out.Rows, row)
		}
		if err := s.fillVisitFirstSeen(ctx, site, out.Rows[first:]); err != nil {
			return RealtimeSessionPage{}, err
		}
	}
	return out, nil
}
