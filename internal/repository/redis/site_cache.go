package redisrepo

import (
	"context"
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

func (q *Queue) PutSite(ctx context.Context, site domain.Site) error {
	payload, err := json.Marshal(cachedSite{
		ID: site.ID, Name: site.Name, Domain: site.Domain, Timezone: site.Timezone,
		PublicKey: strings.ToLower(site.PublicKey), AnalyticsEpoch: site.AnalyticsEpoch,
		ClearingAt: site.ClearingAt, CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("encode site cache: %w", err)
	}
	return q.client.Set(ctx, q.siteKey(site.PublicKey), payload, 0).Err()
}

func (q *Queue) DeleteSite(ctx context.Context, publicKey string) error {
	return q.client.Del(ctx, q.siteKey(publicKey)).Err()
}

// PurgeSite 删除站点热聚合、会话和缓存，并写入短暂采集阻断键，避免清空期间已排队事件回写。
func (q *Queue) PurgeSite(ctx context.Context, publicKey string, siteID int64) error {
	if q == nil || q.client == nil {
		return nil
	}
	patterns := []string{
		q.siteKey(publicKey),
		"gostat:*:" + strconv.FormatInt(siteID, 10) + ":*",
		"gostat:{" + strconv.FormatInt(siteID, 10) + "}:*",
	}
	for _, pattern := range patterns {
		cursor := uint64(0)
		for {
			keys, next, err := q.client.Scan(ctx, cursor, pattern, 500).Result()
			if err != nil {
				return err
			}
			if len(keys) > 0 {
				if err := q.client.Del(ctx, keys...).Err(); err != nil {
					return err
				}
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
	}
	dirtyPattern := "gostat:dirty:*"
	cursor := uint64(0)
	for {
		keys, next, err := q.client.Scan(ctx, cursor, dirtyPattern, 100).Result()
		if err != nil {
			return err
		}
		for _, key := range keys {
			if strings.HasSuffix(key, ":index") {
				continue
			}
			members, err := q.client.SMembers(ctx, key).Result()
			if err != nil {
				return err
			}
			for _, member := range members {
				if strings.Contains(member, ":"+strconv.FormatInt(siteID, 10)+":") {
					_ = q.client.SRem(ctx, key, member).Err()
				}
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
	return q.client.Set(ctx, "gostat:site-block:"+strconv.FormatInt(siteID, 10), "1", time.Hour).Err()
}

// CachedSite 只读取 Redis；采集请求不得在缓存未命中时回源 MariaDB。
func (q *Queue) CachedSite(ctx context.Context, publicKey string) (domain.Site, error) {
	payload, err := q.client.Get(ctx, q.siteKey(publicKey)).Bytes()
	if err != nil {
		return domain.Site{}, err
	}
	var site cachedSite
	if err := json.Unmarshal(payload, &site); err != nil {
		return domain.Site{}, fmt.Errorf("decode site cache: %w", err)
	}
	return domain.Site{
		ID: site.ID, Name: site.Name, Domain: site.Domain, Timezone: site.Timezone,
		PublicKey: site.PublicKey, AnalyticsEpoch: site.AnalyticsEpoch, ClearingAt: site.ClearingAt,
		CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
	}, nil
}

func (q *Queue) ReplaceSiteCache(ctx context.Context, sites []domain.Site) error {
	pipe := q.client.TxPipeline()
	seen := make(map[string]struct{}, len(sites))
	for _, site := range sites {
		key := q.siteKey(site.PublicKey)
		seen[key] = struct{}{}
		payload, err := json.Marshal(cachedSite{
			ID: site.ID, Name: site.Name, Domain: site.Domain, Timezone: site.Timezone,
			PublicKey: strings.ToLower(site.PublicKey), AnalyticsEpoch: site.AnalyticsEpoch,
			ClearingAt: site.ClearingAt, CreatedAt: site.CreatedAt, UpdatedAt: site.UpdatedAt,
		})
		if err != nil {
			return fmt.Errorf("encode site cache: %w", err)
		}
		pipe.Set(ctx, key, payload, 0)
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
	return err
}

func (q *Queue) RunSiteCacheRefresh(ctx context.Context, load func(context.Context) ([]domain.Site, error)) {
	refresh := func() time.Duration {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		sites, err := load(callCtx)
		if err != nil {
			return 30 * time.Second
		}
		if err := q.ReplaceSiteCache(callCtx, sites); err != nil {
			return 30 * time.Second
		}
		return siteCacheRefreshInterval
	}
	for ctx.Err() == nil {
		delay := refresh()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (q *Queue) siteKey(publicKey string) string {
	return "gostat:site:" + strings.ToLower(strings.TrimSpace(publicKey))
}

func IsSiteCacheMiss(err error) bool {
	return err == redis.Nil
}
