package hotstats

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/spiderstats"
)

const spiderMemberLimit = 512 // 每个站点、自然日、蜘蛛，每种身份的上限。

const (
	spiderDailyIndexLimit = 128
	spiderReadBucketLimit = 256
	spiderLegacyBatch     = 64
)

// 升级旧站点集合时，每次最多移走一批。已过期的桶只删索引；存活桶沿用剩余 TTL。
var migrateSpiderIndex = redis.NewScript(indexSpiderBucket + `
local legacy=KEYS[1]
local prefix=ARGV[1]
for _,key in ipairs(redis.call('SRANDMEMBER',legacy,tonumber(ARGV[2]))) do
  if string.sub(key,1,#prefix)==prefix then
    local day=string.match(string.sub(key,#prefix+1),'^(%d%d%d%d%-%d%d%-%d%d):%x+$')
    local ttl=redis.call('PTTL',key)
    if ttl==-1 then ttl=tonumber(ARGV[4]) end
    if day and ttl>0 then index_bucket(legacy .. ':' .. day,key,ttl,tonumber(ARGV[3])) end
  end
  redis.call('SREM',legacy,key)
end
return redis.call('SCARD',legacy)
`)

func (s *Store) spiderBucketKeys(ctx context.Context, site int64, start, end time.Time) ([]string, error) {
	if !start.Before(end) {
		return nil, nil
	}
	id := strconv.FormatInt(site, 10)
	prefix := s.key("spider", id) + ":"
	index := s.key("spider-index", id)
	left, err := migrateSpiderIndex.Run(ctx, s.client, []string{index}, prefix, spiderLegacyBatch, spiderDailyIndexLimit, s.aggregateTTL.Milliseconds()).Int()
	if err != nil {
		return nil, err
	}
	if left != 0 {
		return nil, errors.New("spider index migration incomplete")
	}
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	last := end.In(start.Location()).Add(-time.Nanosecond)
	if !day.AddDate(0, 0, 366).After(last) {
		return nil, errors.New("spider date range exceeds limit")
	}
	var keys []string
	for !day.After(last) {
		pipe := s.client.Pipeline()
		var batch []*redis.StringSliceCmd
		for len(batch) < 16 && !day.After(last) {
			batch = append(batch, pipe.ZRange(ctx, index+":"+day.Format(time.DateOnly), 0, spiderDailyIndexLimit))
			day = day.AddDate(0, 0, 1)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return nil, err
		}
		for _, cmd := range batch {
			members := cmd.Val()
			if len(members) > spiderDailyIndexLimit || len(keys)+len(members) > spiderReadBucketLimit {
				return nil, errors.New("spider bucket read limit exceeded")
			}
			for _, key := range members {
				if !strings.HasPrefix(key, prefix) {
					return nil, errors.New("incomplete spider day index")
				}
				keys = append(keys, key)
			}
		}
	}
	return keys, nil
}

// 固定字段先选定累计检查点，新增序号只追加、不覆盖，无需 HGETALL 扫整个热桶。
func spiderMetadata(ctx context.Context, client redis.UniversalClient, key string) (spiderstats.Snapshot, error) {
	var s spiderstats.Snapshot
	fields := []string{"bucket_date", "browser", "generation", "crawls", "p_covered", "i_covered", "first_at", "last_at", "p_size", "i_size"}
	list, err := client.HMGet(ctx, key, fields...).Result()
	if err != nil {
		return s, err
	}
	if list[3] == nil {
		return s, errHotKeyMissing
	}
	vals := make(map[string]string, len(fields))
	for i, k := range fields {
		if list[i] != nil {
			vals[k] = list[i].(string)
		}
	}
	s.Day, s.Browser, s.Generation = vals["bucket_date"], vals["browser"], vals["generation"]
	if _, err = time.Parse(time.DateOnly, s.Day); err != nil {
		return s, err
	}
	if s.Crawls, err = strconv.ParseInt(vals["crawls"], 10, 64); err != nil {
		return s, err
	}
	for key, dest := range map[string]*int64{"p_covered": &s.PageCovered, "i_covered": &s.IPCovered} {
		if x := vals[key]; x != "" {
			if *dest, err = strconv.ParseInt(x, 10, 64); err != nil {
				return s, err
			}
		}
		if *dest < 0 || *dest > s.Crawls {
			return s, errors.New("invalid spider snapshot coverage")
		}
	}
	if s.Crawls < 1 {
		return s, errors.New("invalid spider snapshot count")
	}
	if s.First, err = time.Parse(time.RFC3339Nano, vals["first_at"]); err != nil {
		return s, err
	}
	if s.Last, err = time.Parse(time.RFC3339Nano, vals["last_at"]); err != nil {
		return s, err
	}
	for k, n := range map[string]*int{"p_size": &s.PageCount, "i_size": &s.IPCount} {
		if vals[k] != "" {
			*n, err = strconv.Atoi(vals[k])
			if err != nil || *n < 0 || *n > spiderMemberLimit {
				return s, errors.New("invalid spider member cursor")
			}
		}
	}
	return s, nil
}

func spiderMembers(ctx context.Context, client redis.UniversalClient, key string, s spiderstats.Snapshot, pagePos, ipPos int, keepIP bool) ([]string, []string, error) {
	if pagePos > s.PageCount || ipPos > s.IPCount {
		return nil, nil, errors.New("spider member cursor regressed")
	}
	fields := []string{"generation"}
	for i := pagePos + 1; i <= s.PageCount; i++ {
		fields = append(fields, "p#"+strconv.Itoa(i))
	}
	p := len(fields) - 1
	if keepIP {
		for i := ipPos + 1; i <= s.IPCount; i++ {
			fields = append(fields, "i#"+strconv.Itoa(i))
		}
	}
	if len(fields) == 1 {
		return nil, nil, nil
	}
	vals, err := client.HMGet(ctx, key, fields...).Result()
	if err != nil {
		return nil, nil, err
	}
	if vals[0] != s.Generation {
		return nil, nil, errors.New("spider generation changed during snapshot")
	}
	digests := make([]string, 0, len(fields)-1)
	for _, v := range vals[1:] {
		hexDigest, ok := v.(string)
		d, err := hex.DecodeString(hexDigest)
		if !ok || err != nil || len(d) != 32 {
			return nil, nil, errors.New("missing or invalid spider member")
		}
		digests = append(digests, string(d))
	}
	return digests[:p], digests[p:], nil
}

func readSpiderSnapshot(ctx context.Context, client redis.UniversalClient, key string) (spiderstats.Snapshot, error) {
	s, err := spiderMetadata(ctx, client, key)
	if err != nil {
		return s, err
	}
	s.PageDigests, s.IPDigests, err = spiderMembers(ctx, client, key, s, 0, 0, true)
	return s, err
}
