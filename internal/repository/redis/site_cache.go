package redisrepo

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

const siteCacheRefreshInterval = 5 * time.Minute

type cachedSite struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Domain         string     `json:"domain"`
	Timezone       string     `json:"timezone"`
	PublicKey      string     `json:"public_key"`
	AnalyticsEpoch uint64     `json:"analytics_epoch"`
	ClearingAt     *time.Time `json:"clearing_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func encodeSite(site domain.Site) ([]byte, error) {
	return json.Marshal(cachedSite{
		ID: site.ID, Name: site.Name, Domain: site.Domain, Timezone: site.Timezone,
		PublicKey: strings.ToLower(site.PublicKey), AnalyticsEpoch: site.AnalyticsEpoch,
		ClearingAt: site.ClearingAt, CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
	})
}

func (q *Queue) PutSite(ctx context.Context, site domain.Site) error {
	payload, err := encodeSite(site)
	if err != nil {
		return fmt.Errorf("encode site cache: %w", err)
	}
	pipe := q.client.TxPipeline()
	q.cacheSite(ctx, pipe, site, payload)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	q.rememberSite(site)
	return nil
}

func (q *Queue) cacheSite(ctx context.Context, pipe redis.Pipeliner, site domain.Site, payload []byte) {
	id := strconv.FormatInt(site.ID, 10)
	epoch := strconv.FormatUint(site.AnalyticsEpoch, 10)
	state := epoch
	if site.ClearingAt != nil {
		state = "clearing:" + epoch
	}
	// 目录预热与定时刷新都能恢复工作器的代次检查，旧的刷新不能解除清空屏障。
	key := q.siteKey(site.PublicKey)
	stamp := sha256.Sum256(payload)
	pipe.Eval(ctx, cacheSiteScript, []string{key, "gostat:site-epoch:" + id, "gostat:site-block:" + id, key + ":stamp"}, payload, epoch, state, stamp[:])
}

const cacheSiteScript = `
local old = redis.call('GET', KEYS[2])
local block = redis.call('GET', KEYS[3])
local epoch = ARGV[2]
local function newer(a,b) return #a > #b or (#a == #b and a > b) end
if old then
  local previous = string.match(old, '(%d+)$')
  if previous and newer(previous, epoch) then return 0 end
end
redis.call('SET', KEYS[1], ARGV[1])
redis.call('SET', KEYS[2], ARGV[3])
redis.call('SET', KEYS[4], ARGV[4])
local floor = block and string.match(block, '^purged:(%d+)$')
if floor and newer(epoch, floor) and ARGV[3] == epoch then redis.call('DEL', KEYS[3]) end
return 1
`

func (q *Queue) DeleteSite(ctx context.Context, publicKey string) error {
	key := q.siteKey(publicKey)
	if err := q.client.Del(ctx, key, key+":stamp").Err(); err != nil {
		return err
	}
	q.forgetSite(publicKey)
	return nil
}

// PurgeSite 删除站点热聚合、会话和缓存，并写入短暂采集阻断键，避免清空期间已排队事件回写。
func (q *Queue) PurgeSite(ctx context.Context, publicKey string, siteID int64) error {
	if q == nil || q.client == nil {
		return nil
	}
	site := strconv.FormatInt(siteID, 10)
	blockKey := "gostat:site-block:" + site
	// 扫描期间即使目录刷新也不能解除阻断。结束后只允许更新的代次恢复。
	token := "scanning:" + strconv.FormatInt(time.Now().UnixNano(), 10)
	key := q.siteKey(publicKey)
	floor, err := q.client.Eval(ctx, `
local state = redis.call('GET', KEYS[2]) or ''
local epoch = string.match(state, '(%d+)$') or '0'
if string.sub(state, 1, 9) == 'clearing:' then epoch = '-' .. epoch end
redis.call('SET', KEYS[3], ARGV[1], 'EX', 3600)
redis.call('DEL', KEYS[1], KEYS[2], KEYS[4])
return epoch
`, []string{key, "gostat:site-epoch:" + site, blockKey, key + ":stamp"}, token).Text()
	if err != nil {
		return err
	}
	q.forgetSite(publicKey)
	var cursor uint64
	for {
		keys, next, err := q.client.Scan(ctx, cursor, "gostat:*", 500).Result()
		if err != nil {
			return err
		}
		owned := keys[:0]
		for _, key := range keys {
			if siteOwnsKey(key, site) {
				owned = append(owned, key)
			} else if strings.HasPrefix(key, "gostat:dirty:") && key != "gostat:dirty:index" {
				if err := q.removeSiteMembers(ctx, key, site); err != nil {
					return err
				}
			}
		}
		if len(owned) > 0 {
			if err := q.client.Unlink(ctx, owned...).Err(); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			if strings.HasPrefix(floor, "-") {
				clearing, err := strconv.ParseUint(floor[1:], 10, 64)
				if err != nil {
					return err
				}
				if clearing > 0 {
					clearing--
				}
				floor = strconv.FormatUint(clearing, 10)
			}
			return q.client.Eval(ctx, `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local epoch = redis.call('GET', KEYS[2])
if epoch and string.match(epoch, '^%d+$') and (#epoch > #ARGV[2] or (#epoch == #ARGV[2] and epoch > ARGV[2])) then
  redis.call('DEL', KEYS[1])
else
  redis.call('SET', KEYS[1], 'purged:' .. ARGV[2], 'EX', 3600)
end
return 1
`, []string{blockKey, "gostat:site-epoch:" + site}, token, floor).Err()
		}
	}
}

func siteOwnsKey(key, site string) bool {
	rest, ok := strings.CutPrefix(key, "gostat:")
	if !ok {
		return false
	}
	kind, rest, _ := strings.Cut(rest, ":")
	switch kind {
	case "agg":
		_, rest, _ = strings.Cut(rest, ":")
	case "event", "leave", "spider-event", "spider", "spider-hll", "spider-index", "hll", "rt", "rt-hll",
		"visitor", "visitor-first", "visitor-confirmed", "visitor-baseline", "session", "session-active", "session-pages", "sessions", "recent-search", "page-owner":
	default:
		return kind == "{"+site+"}"
	}
	owner, _, _ := strings.Cut(rest, ":")
	return owner == site
}

func (q *Queue) removeSiteMembers(ctx context.Context, key, site string) error {
	var cursor uint64
	for {
		members, next, err := q.client.SScan(ctx, key, cursor, "", 500).Result()
		if err != nil {
			return err
		}
		owned := members[:0]
		for _, member := range members {
			if siteOwnsKey(member, site) {
				owned = append(owned, member)
			}
		}
		if len(owned) > 0 {
			if err := q.client.SRem(ctx, key, owned).Err(); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}

// CachedSite 只读取 Redis；采集请求不得在缓存未命中时回源 MariaDB。
func (q *Queue) CachedSite(ctx context.Context, publicKey string) (domain.Site, error) {
	key := q.siteKey(publicKey)
	payload, err := q.client.Get(ctx, key).Bytes()
	if err != nil {
		if err == redis.Nil {
			if site, ok := q.localSite(publicKey); ok {
				// 仅当 Redis 仍认可相同配置时才兜底；其他采集进程可能刚撤销或更改它。
				stamp, err := q.client.Get(ctx, key+":stamp").Result()
				if err != nil {
					return domain.Site{}, err
				}
				body, err := encodeSite(site)
				if err != nil {
					return domain.Site{}, err
				}
				want := sha256.Sum256(body)
				if stamp == string(want[:]) {
					return site, nil
				}
			}
		}
		return domain.Site{}, err
	}
	var site cachedSite
	if err := json.Unmarshal(payload, &site); err != nil {
		return domain.Site{}, fmt.Errorf("decode site cache: %w", err)
	}
	resolved := domain.Site{
		ID: site.ID, Name: site.Name, Domain: site.Domain, Timezone: site.Timezone,
		PublicKey: site.PublicKey, AnalyticsEpoch: site.AnalyticsEpoch, ClearingAt: site.ClearingAt,
		CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
	}
	q.rememberSite(resolved)
	return resolved, nil
}

func (q *Queue) ReplaceSiteCache(ctx context.Context, sites []domain.Site) error {
	pipe := q.client.TxPipeline()
	seen := make(map[string]struct{}, 2*len(sites))
	for _, site := range sites {
		key := q.siteKey(site.PublicKey)
		seen[key] = struct{}{}
		seen[key+":stamp"] = struct{}{}
		payload, err := encodeSite(site)
		if err != nil {
			return fmt.Errorf("encode site cache: %w", err)
		}
		q.cacheSite(ctx, pipe, site, payload)
	}
	iter := q.client.Scan(ctx, 0, q.siteKey("*"), 500).Iterator()
	for iter.Next(ctx) {
		if _, ok := seen[iter.Val()]; !ok {
			pipe.Del(ctx, iter.Val())
		}
	}
	if err := iter.Err(); err != nil {
		return err
	}
	_, err := pipe.Exec(ctx)
	if err == nil {
		q.replaceLocalSites(sites)
	}
	return err
}

func (q *Queue) RunSiteCacheRefresh(ctx context.Context, refresh func(context.Context) error) {
	delay := siteCacheRefreshInterval
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := refresh(callCtx)
		cancel()
		delay = siteCacheRefreshInterval
		if err != nil {
			delay = 30 * time.Second
		}
	}
}

func (q *Queue) siteKey(publicKey string) string {
	return "gostat:site:" + strings.ToLower(strings.TrimSpace(publicKey))
}

func (q *Queue) rememberSite(site domain.Site) {
	key := strings.ToLower(strings.TrimSpace(site.PublicKey))
	if key == "" {
		return
	}
	q.siteMu.Lock()
	defer q.siteMu.Unlock()
	if q.sites == nil {
		q.sites = make(map[string]domain.Site)
	}
	q.sites[key] = site
}

func (q *Queue) forgetSite(publicKey string) {
	key := strings.ToLower(strings.TrimSpace(publicKey))
	q.siteMu.Lock()
	defer q.siteMu.Unlock()
	delete(q.sites, key)
}

func (q *Queue) localSite(publicKey string) (domain.Site, bool) {
	key := strings.ToLower(strings.TrimSpace(publicKey))
	q.siteMu.RLock()
	defer q.siteMu.RUnlock()
	site, ok := q.sites[key]
	return site, ok
}

func (q *Queue) replaceLocalSites(sites []domain.Site) {
	next := make(map[string]domain.Site, len(sites))
	for _, site := range sites {
		key := strings.ToLower(strings.TrimSpace(site.PublicKey))
		if key != "" {
			next[key] = site
		}
	}
	q.siteMu.Lock()
	q.sites = next
	q.siteMu.Unlock()
}

func IsSiteCacheMiss(err error) bool {
	return err == redis.Nil
}
