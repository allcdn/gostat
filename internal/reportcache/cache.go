// Package reportcache 保存管理端的短期统计快照，不参与采集或长期统计。
package reportcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"gostat/internal/domain"
)

const (
	TTL           = 30 * time.Second
	ioBudget      = 60 * time.Millisecond
	maxPayload    = 128 << 10
	overviewSlots = 4
	reportSlots   = 2

	Hit    = "hit"
	Miss   = "miss"
	Bypass = "bypass"
)

type Cache struct {
	client  *redis.Client
	prefix  string
	reports map[string]bool
	mu      sync.Mutex
	fills   map[fillKey]*fill
	refresh chan struct{}
}

func New(client *redis.Client, namespace string, reports ...string) *Cache {
	sum := sha256.Sum256([]byte(namespace))
	allowed := make(map[string]bool, len(reports))
	for _, name := range reports {
		allowed[name] = true
	}
	return &Cache{client: client, prefix: fmt.Sprintf("reports:v1:%x:", sum[:8]), reports: allowed,
		fills: make(map[fillKey]*fill), refresh: make(chan struct{}, 2)}
}

type Key struct {
	address, fence, stamp string
}

func (c *Cache) prefixFor(siteID int64) string {
	return fmt.Sprintf("gostat:{%d}:%s", siteID, c.prefix)
}

// 槽位数量固定。日期、时区、清空代次、保存策略与查询参数只参与摘要，不产生无界 Key。
func (c *Cache) Key(site domain.Site, policy int64, day string, view []byte) Key {
	if view == nil {
		return c.slotKey(site, policy, day, view, "list", 0)
	}
	return c.slotKey(site, policy, day, view, "overview:", overviewSlots)
}

func (c *Cache) SupportsReport(kind string) bool { return c != nil && c.reports[kind] }

// 每种聚合报表保留独立槽位。翻页或更换日期不会挤掉其他报表，也不会无限新增键。
func (c *Cache) ReportKey(site domain.Site, policy int64, day, kind string, view []byte) (Key, bool) {
	if !c.SupportsReport(kind) {
		return Key{}, false
	}
	return c.slotKey(site, policy, day, view, "aggregate:"+kind+":", reportSlots), true
}

func (c *Cache) slotKey(site domain.Site, policy int64, day string, view []byte, slot string, count int) Key {
	// 响应结构或覆盖语义变化时更新版本；沿用原有槽位和清空屏障，无需清 Redis。
	const snapshotVersion = 2
	input, _ := json.Marshal([]any{snapshotVersion, site.PublicKey, site.AnalyticsEpoch, site.UpdatedAt.UnixMicro(), site.Timezone, site.Domain, policy, day, string(view)})
	sum := sha256.Sum256(input)
	if count > 0 {
		slot += strconv.Itoa(int(sum[0]) % count)
	}
	prefix := c.prefixFor(site.ID)
	return Key{address: prefix + slot, fence: prefix + "fence", stamp: hex.EncodeToString(sum[:])}
}

type Value struct {
	At   time.Time       `json:"at"`
	Data json.RawMessage `json:"data"`
}

type record struct {
	Stamp string `json:"stamp"`
	Value
}

type Lookup struct {
	Hits   map[Key]Value
	fences map[Key]string
}

func (l Lookup) Available() bool { return len(l.fences) != 0 }

// 每个 MGET 只访问同一站点的两个键，多个站点用一趟流水线读取。
func (c *Cache) Read(ctx context.Context, keys []Key, now time.Time) Lookup {
	if c == nil || c.client == nil || len(keys) == 0 {
		return Lookup{}
	}
	ctx, cancel := context.WithTimeout(ctx, ioBudget)
	defer cancel()
	p := c.client.Pipeline()
	cmds := make([]*redis.SliceCmd, len(keys))
	for i, k := range keys {
		cmds[i] = p.MGet(ctx, k.address, k.fence)
	}
	if _, err := p.Exec(ctx); err != nil {
		return Lookup{}
	}
	found := Lookup{Hits: make(map[Key]Value, len(keys)), fences: make(map[Key]string, len(keys))}
	for i, cmd := range cmds {
		values := cmd.Val()
		if len(values) != 2 {
			continue
		}
		k := keys[i]
		found.fences[k], _ = values[1].(string)
		raw, _ := values[0].(string)
		var r record
		if raw == "" || len(raw) > maxPayload+256 || json.Unmarshal([]byte(raw), &r) != nil || r.Stamp != k.stamp ||
			len(r.Data) == 0 || r.Data[0] != '{' || now.Before(r.At) || now.Sub(r.At) >= TTL {
			continue
		}
		found.Hits[k] = r.Value
	}
	return found
}

const save = `if (redis.call('GET', KEYS[2]) or '') ~= ARGV[1] then return 0 end
return redis.call('SET', KEYS[1], ARGV[2], 'PX', ARGV[3])`

func (c *Cache) Write(ctx context.Context, found Lookup, values map[Key]Value) {
	if c == nil || c.client == nil || len(found.fences) == 0 || len(values) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ioBudget)
	defer cancel()
	p := c.client.Pipeline()
	for k, v := range values {
		fence, ok := found.fences[k]
		ms := time.Until(v.At.Add(TTL)).Milliseconds()
		if !ok || ms <= 0 || ms > TTL.Milliseconds() || len(v.Data) == 0 || len(v.Data) > maxPayload {
			continue
		}
		if raw, err := json.Marshal(record{Stamp: k.stamp, Value: v}); err == nil {
			p.Eval(ctx, save, []string{k.address, k.fence}, fence, raw, ms)
		}
	}
	if p.Len() > 0 {
		_, _ = p.Exec(ctx)
	}
}

// 先改变写入凭据再删除快照，使清空前已开始的慢查询无法在清空后写回旧快照。
func (c *Cache) Purge(ctx context.Context, siteID int64) {
	if c == nil || c.client == nil {
		return
	}
	prefix := c.prefixFor(siteID)
	keys := []string{prefix + "fence", prefix + "list"}
	for i := 0; i < overviewSlots; i++ {
		keys = append(keys, prefix+"overview:"+strconv.Itoa(i))
	}
	for kind := range c.reports {
		for i := 0; i < reportSlots; i++ {
			keys = append(keys, prefix+"aggregate:"+kind+":"+strconv.Itoa(i))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, ioBudget)
	defer cancel()
	_ = c.client.Eval(ctx, `redis.call('INCR', KEYS[1]); redis.call('PEXPIRE', KEYS[1], ARGV[1]); return redis.call('DEL', unpack(KEYS, 2))`,
		keys, (2 * TTL).Milliseconds()).Err()
}
