package redisrepo

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultRealtimeTTL        = time.Hour
	defaultVisitorBaselineTTL = 7 * 24 * time.Hour
	defaultVisitorAllTTL      = 30 * 24 * time.Hour
	defaultDirtyTTL           = 24 * time.Hour
	defaultSessionActiveTTL   = 30 * time.Minute
	defaultSiteBlockTTL       = time.Hour
	ttlScanBatch              = 500
)

// TTLPolicy 是启动时归一化旧 Redis Key 使用的生命周期策略。
type TTLPolicy struct {
	DetailTTL    time.Duration
	AggregateTTL time.Duration
	DedupeTTL    time.Duration
	SessionTTL   time.Duration
}

// NormalizeTTLs 将升级前已经写入、不会触发新 TTL 的 Key 收敛到当前策略。
// 使用 SCAN 和 pipeline，不阻塞 Redis 单线程，也不会遍历 report cache 等短期快照。
func (q *Queue) NormalizeTTLs(ctx context.Context, policy TTLPolicy) error {
	if q == nil || q.client == nil {
		return nil
	}
	policy = normalizeTTLPolicy(policy)
	q.siteMu.RLock()
	zones := make(map[string]*time.Location, len(q.sites))
	for _, site := range q.sites {
		name := site.Timezone
		if name == "" {
			name = "Asia/Shanghai"
		}
		if loc, err := time.LoadLocation(name); err == nil {
			zones[strconv.FormatInt(site.ID, 10)] = loc
		}
	}
	q.siteMu.RUnlock()
	var cursor uint64
	var updated, migrated int
	processing := "gostat:dirty:processing:"
	for {
		keys, next, err := q.client.Scan(ctx, cursor, "gostat:*", ttlScanBatch).Result()
		if err != nil {
			return err
		}
		pipe := q.client.Pipeline()
		var expirations []*redis.BoolCmd
		now := time.Now()
		for _, key := range keys {
			if strings.HasPrefix(key, processing) {
				// 旧版领取后没有索引，升级扫描时重新登记仍存活的批次。
				pipe.ZAddNX(ctx, "gostat:dirty:index", redis.Z{Score: 0, Member: key})
			}
			if isLegacyVisitorKey(key) {
				changed, err := q.migrateLegacyVisitor(ctx, key, policy.DetailTTL)
				if err != nil {
					return err
				}
				migrated += changed
				continue
			}
			if ttl, ok := ttlForKey(key, policy); ok {
				// LT 将无期限视为正无穷，不延长已经开始倒计时的短期明细。
				expirations = append(expirations, pipe.ExpireLT(ctx, key, ttl+remainingBucket(key, zones, now)))
			}
		}
		if pipe.Len() > 0 {
			_, err := pipe.Exec(ctx)
			if err != nil {
				return err
			}
			for _, expiration := range expirations {
				if expiration.Val() {
					updated++
				}
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	if updated > 0 || migrated > 0 {
		slog.InfoContext(ctx, "normalized Redis TTLs", "updated", updated, "legacy_visitors_migrated", migrated)
	}
	return nil
}

func remainingBucket(key string, zones map[string]*time.Location, now time.Time) time.Duration {
	parts := strings.SplitN(strings.TrimPrefix(key, "gostat:"), ":", 5)
	var site, bucket string
	switch parts[0] {
	case "agg":
		if len(parts) < 4 {
			return 0
		}
		site, bucket = parts[2], parts[3]
	case "hll", "spider", "spider-hll":
		if len(parts) < 3 || parts[2] == "all" {
			return 0
		}
		site, bucket = parts[1], parts[2]
	default:
		return 0
	}
	var end time.Time
	if strings.Contains(bucket, "-") {
		loc := zones[site]
		if loc == nil {
			// 站点目录缺失时用最晚结束自然日的时区，避免提前截断活跃桶。
			loc = time.FixedZone("UTC-12", -12*3600)
		}
		day, err := time.ParseInLocation(time.DateOnly, bucket, loc)
		if err != nil {
			return 0
		}
		end = time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, loc)
	} else {
		hour, err := time.Parse("2006010215", bucket)
		if err != nil {
			return 0
		}
		end = hour.Add(time.Hour)
	}
	return max(0, end.Sub(now).Round(time.Second))
}

func normalizeTTLPolicy(policy TTLPolicy) TTLPolicy {
	if policy.DetailTTL <= 0 {
		policy.DetailTTL = 24 * time.Hour
	}
	if policy.AggregateTTL <= 0 {
		policy.AggregateTTL = 6 * time.Hour
	}
	if policy.DedupeTTL <= 0 {
		policy.DedupeTTL = time.Hour
	}
	if policy.SessionTTL <= 0 {
		policy.SessionTTL = defaultSessionActiveTTL
	}
	return policy
}

func ttlForKey(key string, policy TTLPolicy) (time.Duration, bool) {
	parts := strings.Split(strings.TrimPrefix(key, "gostat:"), ":")
	if len(parts) == 0 || parts[0] == "" {
		return 0, false
	}
	switch parts[0] {
	case "event", "leave", "spider-event":
		return policy.DedupeTTL, true
	case "agg":
		if len(parts) >= 2 {
			switch parts[1] {
			case "day", "hour", "dim", "ip", "spider":
				return policy.AggregateTTL, true
			}
		}
	case "hll":
		if len(parts) >= 3 && parts[2] == "all" {
			return defaultVisitorAllTTL, true
		}
		return policy.AggregateTTL, true
	case "spider", "spider-hll":
		return policy.AggregateTTL, true
	case "spider-index":
		return 7 * 24 * time.Hour, true
	case "session", "session-pages", "sessions", "recent-search", "visitor-first", "visitor-confirmed", "page-owner":
		return policy.DetailTTL, true
	case "session-active":
		return policy.SessionTTL, true
	case "visitor-baseline":
		return defaultVisitorBaselineTTL, true
	case "dirty":
		return defaultDirtyTTL, true
	case "rt", "rt-hll":
		return defaultRealtimeTTL, true
	case "site-block":
		return defaultSiteBlockTTL, true
	}
	return 0, false
}

func isLegacyVisitorKey(key string) bool {
	parts := strings.SplitN(strings.TrimPrefix(key, "gostat:"), ":", 3)
	return len(parts) == 3 && parts[0] == "visitor" && parts[1] != "" && parts[2] != ""
}

func (q *Queue) migrateLegacyVisitor(ctx context.Context, key string, ttl time.Duration) (int, error) {
	newKey := "gostat:visitor-first:" + strings.TrimPrefix(key, "gostat:visitor:")
	return migrateVisitor.Run(ctx, q.client, []string{key, newKey}, ttl.Milliseconds()).Int()
}

var migrateVisitor = redis.NewScript(`
local ttl = redis.call('PTTL', KEYS[1])
if ttl == -2 then return 0 end
local first = redis.call('HGET', KEYS[1], 'first_seen')
if first and first ~= '' and ttl ~= 0 then
  local limit = tonumber(ARGV[1])
  if ttl > 0 then limit = math.min(ttl, limit) end
  redis.call('SET', KEYS[2], first, 'PX', limit, 'NX')
end
return redis.call('DEL', KEYS[1])
`)
