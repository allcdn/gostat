package hotstats

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

const cardBackfillSessionLimit = 1_000_000

type CardBackfillResult struct {
	Sites      int
	Completed  int
	Incomplete int
}

type cardBackfillTarget struct {
	date       string
	dayKey     string
	start, end time.Time
	incomplete bool
}

type cardRecount struct {
	sessions, multi, closed, duration int64
	invalid                           bool
}

func (r *cardRecount) add(multi, closed, duration int64) {
	r.sessions++
	r.multi += multi
	r.closed += closed
	r.duration += duration
}

type cardContribution struct {
	multi, closed, duration int64
}

func sessionCardContribution(values []any) (cardContribution, bool) {
	var contribution cardContribution
	if len(values) < 12 {
		return contribution, false
	}
	var pages int64
	if values[6] != nil && stringValue(values[6]) != "" {
		n, err := strconv.ParseInt(stringValue(values[6]), 10, 64)
		if err != nil || n <= 0 {
			return contribution, false
		}
		pages = n
	} else if values[7] != nil {
		n, err := strconv.ParseInt(stringValue(values[7]), 10, 64)
		if err != nil || n <= 0 {
			return contribution, false
		}
		pages = n
	}
	if pages <= 0 {
		return contribution, false
	}
	closed, duration, ok := sessionCloseState(values)
	if !ok {
		return contribution, false
	}
	if pages > 1 {
		contribution.multi = 1
	}
	if closed {
		contribution.closed = 1
		contribution.duration = duration
	}
	return contribution, true
}

func sessionCloseState(values []any) (bool, int64, bool) {
	if values[8] != nil {
		closed := stringValue(values[8]) != ""
		duration, ok := parseSessionDuration(values[10])
		if !ok || (!closed && duration > 0) {
			return false, 0, false
		}
		return closed, duration, true
	}
	closed := stringValue(values[9]) != ""
	duration, ok := parseSessionDuration(values[11])
	if !ok || (!closed && duration > 0) {
		return false, 0, false
	}
	return closed, duration, true
}

func parseSessionDuration(value any) (int64, bool) {
	if value == nil || stringValue(value) == "" {
		return 0, true
	}
	duration, err := strconv.ParseInt(stringValue(value), 10, 64)
	return duration, err == nil && duration >= 0
}

// BackfillCardSnapshots 把升级前或中途失效的会话逐条、幂等地并入站点热卡片。
// 它不依赖一次扫描期间访问次数保持不变，因此可在持续采集时运行并逐步收敛。
func (s *Store) BackfillCardSnapshots(ctx context.Context, sites []domain.Site) (CardBackfillResult, error) {
	var result CardBackfillResult
	if s == nil || s.client == nil {
		return result, errors.New("hotstats client is nil")
	}
	var errs []error
	for _, site := range sites {
		if site.ID <= 0 || site.ClearingAt != nil {
			continue
		}
		result.Sites++
		completed, incomplete, err := s.backfillSiteCards(ctx, site)
		result.Completed += completed
		result.Incomplete += incomplete
		if err != nil {
			errs = append(errs, fmt.Errorf("site %d: %w", site.ID, err))
		}
	}
	return result, errors.Join(errs...)
}

func (s *Store) backfillSiteCards(ctx context.Context, site domain.Site) (int, int, error) {
	loc, err := loadLocation(site.Timezone)
	if err != nil {
		return 0, 0, err
	}
	now := s.now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	targets := make(map[string]*cardBackfillTarget, 2)
	for _, start := range []time.Time{today.AddDate(0, 0, -1), today} {
		end := start.AddDate(0, 0, 1)
		if today.Equal(start) {
			end = now
		}
		date := start.Format(time.DateOnly)
		key := s.key("agg", "day", strconv.FormatInt(site.ID, 10), date)
		values, err := s.client.HGetAll(ctx, key).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return 0, 0, err
		}
		if len(values) == 0 || parseInt(values["visits"]) <= 0 {
			continue
		}
		target := &cardBackfillTarget{date: date, dayKey: key, start: start, end: end}
		needsBackfill := !cardBucketComplete(values)
		if !needsBackfill {
			pipe := s.client.Pipeline()
			hourKeys := s.cardHourKeys(site.ID, start, end)
			cmds := make([]*redis.MapStringStringCmd, len(hourKeys))
			for i, hourKey := range hourKeys {
				cmds[i] = pipe.HGetAll(ctx, hourKey)
			}
			if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
				return 0, 0, err
			}
			for _, cmd := range cmds {
				hourValues := cmd.Val()
				if len(hourValues) > 0 && parseInt(hourValues["visits"]) > 0 && !cardBucketComplete(hourValues) {
					needsBackfill = true
					break
				}
			}
		}
		if !needsBackfill {
			continue
		}
		targets[date] = target
	}
	if len(targets) == 0 {
		return 0, 0, nil
	}
	backfillRun := s.now()
	dirtySet := s.key("dirty", "backfill-card", strconv.FormatInt(site.ID, 10), strconv.FormatInt(backfillRun.UnixNano(), 10))
	dirtyIndex := s.key("dirty", "index")
	dirtyScore := strconv.FormatInt(backfillRun.UnixMilli(), 10)
	completed := 0
	// 先尝试局部收敛。计数已一致时无需扫描活跃会话，避免大站因 100 万条扫描上限长期无法恢复。
	for date, target := range targets {
		ok, err := s.finalizeCardTarget(ctx, site.ID, target, dirtySet, dirtyIndex, dirtyScore)
		if err != nil {
			return completed, 0, err
		}
		if ok {
			completed++
			delete(targets, date)
		}
	}
	if len(targets) == 0 {
		return completed, 0, nil
	}
	for _, target := range targets {
		target.incomplete = false
	}
	expectedRevisions, err := s.captureCardRevisions(ctx, site.ID, targets)
	if err != nil {
		return completed, 0, err
	}
	recounts := make(map[string]*cardRecount)
	recount := func(key string) *cardRecount {
		if recounts[key] == nil {
			recounts[key] = &cardRecount{}
		}
		return recounts[key]
	}
	if err := backfillSessionCard.Load(ctx, s.client).Err(); err != nil {
		return completed, 0, err
	}

	active := s.key("sessions", strconv.FormatInt(site.ID, 10), "active")
	seen := make(map[string]struct{})
	cursor := uint64(0)
	scanned := 0
	tooLarge := false
	for {
		members, next, err := s.client.ZScan(ctx, active, cursor, "", 512).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return 0, 0, err
		}
		if len(members) > 0 {
			pipe := s.client.Pipeline()
			type sessionRead struct {
				key string
				cmd *redis.SliceCmd
			}
			reads := make([]sessionRead, 0, len(members)/2)
			for i := 0; i+1 < len(members); i += 2 {
				member := members[i]
				if _, ok := seen[member]; ok {
					continue
				}
				seen[member] = struct{}{}
				scanned++
				if scanned > cardBackfillSessionLimit {
					tooLarge = true
					break
				}
				key := s.key("session", strconv.FormatInt(site.ID, 10), member)
				reads = append(reads, sessionRead{
					key: key,
					cmd: pipe.HMGet(ctx, key, "started_at", "start_day", "start_hour", "visit_day", "visit_hour", "card_counted",
						"visit_pages", "page_views", "visit_closed_ms", "ended_at", "visit_duration_ms", "duration_ms"),
				})
			}
			if len(reads) > 0 {
				if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
					return 0, 0, err
				}
				write := s.client.Pipeline()
				type sessionWrite struct {
					target          *cardBackfillTarget
					dayKey, hourKey string
					cmd             *redis.Cmd
				}
				writes := make([]sessionWrite, 0, len(reads))
				for _, read := range reads {
					values := read.cmd.Val()
					if len(values) < 12 {
						continue
					}
					startDay := stringValue(values[1])
					startHour := stringValue(values[2])
					visitDay := stringValue(values[3])
					visitHour := stringValue(values[4])
					var startedAt time.Time
					if visitDay == "" || visitHour == "" {
						startedAt, err = parseTime(stringValue(values[0]))
						if err != nil || startedAt.IsZero() {
							continue
						}
					}
					if visitDay == "" {
						visitDay = startDay
					}
					if visitDay == "" {
						visitDay = startedAt.In(loc).Format(time.DateOnly)
					}
					if visitHour == "" {
						visitHour = startHour
					}
					if visitHour == "" {
						visitHour = startedAt.UTC().Truncate(time.Hour).Format("2006010215")
					}
					target := targets[visitDay]
					if target == nil {
						continue
					}
					hourKey := s.key("agg", "hour", strconv.FormatInt(site.ID, 10), visitHour)
					dayStats, hourStats := recount(target.dayKey), recount(hourKey)
					contribution, ok := sessionCardContribution(values)
					if ok {
						dayStats.add(contribution.multi, contribution.closed, contribution.duration)
						hourStats.add(contribution.multi, contribution.closed, contribution.duration)
					} else {
						dayStats.invalid = true
						hourStats.invalid = true
					}
					counted := stringValue(values[5]) == "1"
					if counted {
						continue
					}
					// 未计入的旧会话交给增量补录；若它仍在实时变化，不能把本次扫描结果当作权威快照。
					dayStats.invalid = true
					hourStats.invalid = true
					cmd := backfillSessionCard.Run(ctx, write, []string{read.key, target.dayKey, hourKey}, site.ID)
					writes = append(writes, sessionWrite{target: target, dayKey: target.dayKey, hourKey: hourKey, cmd: cmd})
				}
				if len(writes) > 0 {
					if _, err := write.Exec(ctx); err != nil {
						return 0, 0, err
					}
					for _, item := range writes {
						status, err := item.cmd.Int()
						if err != nil {
							return 0, 0, err
						}
						if status < 0 {
							item.target.incomplete = true
							if stats := recounts[item.dayKey]; stats != nil {
								stats.invalid = true
							}
							if stats := recounts[item.hourKey]; stats != nil {
								stats.invalid = true
							}
						}
					}
				}
			}
		}
		if tooLarge || next == 0 {
			break
		}
		cursor = next
	}

	// 旧版本可能在内存中留下 card_sessions != visits 但 card_counted 已全部为 1 的卡片。
	// 只有活跃会话统计完整、与桶 visits 一致，且扫描期间修订号未变化时才用权威结果覆盖。
	if !tooLarge {
		for key, stats := range recounts {
			if stats.invalid {
				continue
			}
			expected, ok := expectedRevisions[key]
			if !ok {
				continue
			}
			if _, err := reconcileCardBucket.Run(ctx, s.client, []string{key, dirtySet, dirtyIndex},
				expected, stats.sessions, stats.multi, stats.closed, stats.duration, dirtyScore).Int(); err != nil {
				return completed, 0, err
			}
		}
	}

	incomplete := 0
	for _, target := range targets {
		if tooLarge {
			target.incomplete = true
		}
		ok, err := s.finalizeCardTarget(ctx, site.ID, target, dirtySet, dirtyIndex, dirtyScore)
		if err != nil {
			return completed, incomplete, err
		}
		if !ok {
			incomplete++
			continue
		}
		completed++
	}
	return completed, incomplete, nil
}

func (s *Store) finalizeCardTarget(ctx context.Context, siteID int64, target *cardBackfillTarget, dirtySet, dirtyIndex, dirtyScore string) (bool, error) {
	for _, hourKey := range s.cardHourKeys(siteID, target.start, target.end) {
		status, err := finalizeCardBucket.Run(ctx, s.client, []string{hourKey, dirtySet, dirtyIndex}, dirtyScore).Int()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return false, err
		}
		if status < 0 {
			continue // 没有流量的 UTC 小时不会留下 Hash。
		}
		if status == 0 {
			target.incomplete = true
		}
	}
	if target.incomplete {
		return false, nil
	}
	status, err := finalizeCardBucket.Run(ctx, s.client, []string{target.dayKey, dirtySet, dirtyIndex}, dirtyScore).Int()
	if err != nil {
		return false, err
	}
	return status == 1, nil
}

func (s *Store) captureCardRevisions(ctx context.Context, siteID int64, targets map[string]*cardBackfillTarget) (map[string]string, error) {
	seen := make(map[string]struct{})
	keys := make([]string, 0, len(targets)*24)
	add := func(key string) {
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	for _, target := range targets {
		add(target.dayKey)
		for _, hourKey := range s.cardHourKeys(siteID, target.start, target.end) {
			add(hourKey)
		}
	}
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	pipe := s.client.Pipeline()
	cmds := make([]*redis.SliceCmd, len(keys))
	for i, key := range keys {
		cmds[i] = pipe.HMGet(ctx, key, "card_revision")
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	for i, cmd := range cmds {
		revision := "0"
		if values := cmd.Val(); len(values) > 0 && stringValue(values[0]) != "" {
			revision = stringValue(values[0])
		}
		out[keys[i]] = revision
	}
	return out, nil
}

func cardBucketComplete(values map[string]string) bool {
	return values["card_complete"] == "1" && parseInt(values["visits"]) > 0 &&
		parseInt(values["card_sessions"]) == parseInt(values["visits"])
}

func (s *Store) cardHourKeys(siteID int64, start, end time.Time) []string {
	first := start.UTC().Truncate(time.Hour)
	limit := end.UTC().Truncate(time.Hour)
	if limit.Before(end.UTC()) {
		limit = limit.Add(time.Hour)
	}
	keys := make([]string, 0, int(limit.Sub(first)/time.Hour)+1)
	for cursor := first; cursor.Before(limit); cursor = cursor.Add(time.Hour) {
		keys = append(keys, s.key("agg", "hour", strconv.FormatInt(siteID, 10), cursor.Format("2006010215")))
	}
	return keys
}

var backfillSessionCard = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
if redis.call('HGET', KEYS[1], 'card_counted') == '1' then return 0 end
if redis.call('EXISTS', KEYS[2]) == 0 or redis.call('EXISTS', KEYS[3]) == 0 then return -1 end
local pages = tonumber(redis.call('HGET', KEYS[1], 'visit_pages') or '')
if not pages then pages = tonumber(redis.call('HGET', KEYS[1], 'page_views') or '0') end
if not pages or pages <= 0 then return -1 end
local has_visit_closed = redis.call('HEXISTS', KEYS[1], 'visit_closed_ms') == 1
local closed, duration
if has_visit_closed then
  local closed_ms = redis.call('HGET', KEYS[1], 'visit_closed_ms')
  closed = closed_ms and closed_ms ~= ''
  duration = tonumber(redis.call('HGET', KEYS[1], 'visit_duration_ms') or '0')
else
  local ended = redis.call('HGET', KEYS[1], 'ended_at')
  closed = ended and ended ~= ''
  duration = tonumber(redis.call('HGET', KEYS[1], 'duration_ms') or '0')
end
if not duration or duration < 0 or (not closed and duration > 0) then return -1 end
for _, key in ipairs({KEYS[2], KEYS[3]}) do
  if redis.call('HEXISTS', key, 'card_complete') == 0 then redis.call('HSET', key, 'card_complete', '0') end
  redis.call('HINCRBY', key, 'card_sessions', 1)
  if pages > 1 then redis.call('HINCRBY', key, 'card_multi_sessions', 1) end
  if closed then
    redis.call('HINCRBY', key, 'card_closed', 1)
    redis.call('HINCRBY', key, 'card_duration_ms', duration)
  end
end
redis.call('HSET', KEYS[1], 'card_counted', '1')
return 1
`)

var finalizeCardBucket = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
local visits = tonumber(redis.call('HGET', KEYS[1], 'visits') or '-1')
local sessionsRaw = redis.call('HGET', KEYS[1], 'card_sessions')
local sessions = tonumber(sessionsRaw or '')
if not sessions then sessions = visits == 0 and 0 or -1 end
local multi = tonumber(redis.call('HGET', KEYS[1], 'card_multi_sessions') or '0')
local closed = tonumber(redis.call('HGET', KEYS[1], 'card_closed') or '0')
local duration = tonumber(redis.call('HGET', KEYS[1], 'card_duration_ms') or '0')
local complete = visits >= 0 and sessions == visits and multi >= 0 and multi <= sessions and
  closed >= 0 and closed <= sessions and duration >= 0 and not (closed == 0 and duration > 0)
redis.call('HSET', KEYS[1], 'card_complete', complete and '1' or '0')
if complete then
  if #KEYS >= 3 then
    redis.call('SADD', KEYS[2], KEYS[1])
    redis.call('ZADD', KEYS[3], 'NX', ARGV[1], KEYS[2])
    redis.call('EXPIRE', KEYS[2], 86400)
    redis.call('EXPIRE', KEYS[3], 86400)
  end
  return 1
end
return 0
`)

var reconcileCardBucket = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return -1 end
local expected = ARGV[1]
local current = redis.call('HGET', KEYS[1], 'card_revision') or '0'
if current ~= expected then return 0 end
local visits = tonumber(redis.call('HGET', KEYS[1], 'visits') or '-1')
local sessions = tonumber(ARGV[2])
local multi = tonumber(ARGV[3])
local closed = tonumber(ARGV[4])
local duration = tonumber(ARGV[5])
if not visits or not sessions or not multi or not closed or not duration or
   visits ~= sessions or sessions < 0 or multi < 0 or multi > sessions or
   closed < 0 or closed > sessions or duration < 0 or (closed == 0 and duration > 0) then
  return -1
end
redis.call('HSET', KEYS[1], 'card_sessions', sessions, 'card_multi_sessions', multi,
  'card_closed', closed, 'card_duration_ms', duration, 'card_complete', '1')
redis.call('HINCRBY', KEYS[1], 'card_revision', 1)
redis.call('SADD', KEYS[2], KEYS[1])
redis.call('ZADD', KEYS[3], 'NX', ARGV[6], KEYS[2])
redis.call('EXPIRE', KEYS[2], 86400)
redis.call('EXPIRE', KEYS[3], 86400)
return 1
`)

func stringValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
