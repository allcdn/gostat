package reportcache

import (
	"context"
	"time"
)

type fillKey struct {
	Key
	generation string
}

type fill struct {
	done     chan struct{}
	canceled bool
}

// Loader 返回统计截止时刻、响应正文，以及该响应是否适合写入快照。
type Loader func(context.Context) (Value, bool, error)

// 同一进程内只让一个请求填充同一代次和查询。等待者重新读 Redis，以遵守清空操作的写入屏障。
func (c *Cache) Load(ctx context.Context, k Key, now time.Time, load Loader) (Value, string, error) {
	started := time.Now()
	lookup := c.Read(ctx, []Key{k}, now)
	generation, online := lookup.fences[k]
	if !online {
		value, _, err := load(ctx)
		return value, Bypass, err
	}
	id := fillKey{k, generation}
	if hit, ok := lookup.Hits[k]; ok {
		if now.Sub(hit.At) >= TTL*2/3 {
			c.refreshSoon(id, lookup, load)
		}
		return hit, Hit, nil
	}
	for {
		f, leader := c.claim(id)
		if leader {
			defer func() { c.finish(id, f, ctx.Err() != nil) }()
		} else {
			select {
			case <-ctx.Done():
				return Value{}, Bypass, ctx.Err()
			case <-f.done:
			}
		}
		lookup = c.Read(ctx, []Key{k}, now.Add(time.Since(started)))
		if current, ok := lookup.fences[k]; !ok || current != generation {
			// 原请求的站点状态已经过期，不能借用清空后的写入凭据。
			lookup = Lookup{}
		} else if hit, ok := lookup.Hits[k]; ok {
			return hit, Hit, nil
		} else if !leader && f.canceled {
			// 切页可能取消首个请求，仍在线的等待者共同选出一个新的回源请求。
			continue
		}
		return c.loadAndWrite(ctx, k, lookup, load)
	}
}

func (c *Cache) claim(id fillKey) (*fill, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.fills[id]; f != nil {
		return f, false
	}
	f := &fill{done: make(chan struct{})}
	c.fills[id] = f
	return f, true
}

func (c *Cache) finish(id fillKey, f *fill, canceled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f.canceled = canceled
	close(f.done)
	delete(c.fills, id)
}

// 只有仍被访问的快照才提前刷新。两个后台名额用满时继续提供有效快照，旧值按原截止时间过期。
func (c *Cache) refreshSoon(id fillKey, lookup Lookup, load Loader) {
	select {
	case c.refresh <- struct{}{}:
	default:
		return
	}
	f, leader := c.claim(id)
	if !leader {
		<-c.refresh
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), TTL/3)
		defer cancel()
		defer func() {
			c.finish(id, f, ctx.Err() != nil)
			<-c.refresh
		}()
		c.loadAndWrite(ctx, id.Key, lookup, load)
	}()
}

func (c *Cache) loadAndWrite(ctx context.Context, k Key, lookup Lookup, load Loader) (Value, string, error) {
	value, eligible, err := load(ctx)
	if err != nil || !eligible || !lookup.Available() {
		return value, Bypass, err
	}
	c.Write(ctx, lookup, map[Key]Value{k: value})
	return value, Miss, nil
}
