package reportcache

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gostat/internal/domain"
)

type observingWait struct {
	context.Context
	ready chan struct{}
	once  sync.Once
}

func (w *observingWait) Done() <-chan struct{} {
	w.once.Do(func() { close(w.ready) })
	return w.Context.Done()
}

func TestOfflineFillIsolation(t *testing.T) {
	for _, purge := range []bool{false, true} {
		t.Run(fmt.Sprintf("purge=%t", purge), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			c := New(nil, t.Name())
			k := c.Key(domain.Site{ID: 3}, 1, "today", nil)
			started, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			load := func(ctx context.Context) (Value, bool, error) {
				n := calls.Add(1)
				if n == 1 {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return Value{}, false, ctx.Err()
					}
				}
				return Value{At: time.Now(), Data: json.RawMessage(fmt.Sprintf(`{"pv":%d}`, n))}, true, nil
			}
			read := func(ctx context.Context) <-chan string {
				out := make(chan string, 1)
				go func() {
					v, status, err := c.Load(ctx, k, time.Now(), load)
					if err != nil || status != Bypass {
						out <- fmt.Sprintf("%s/%v", status, err)
						return
					}
					out <- string(v.Data)
				}()
				return out
			}
			first := read(ctx)
			<-started
			w := &observingWait{Context: ctx, ready: make(chan struct{})}
			second := read(w)
			select {
			case <-w.ready:
			case got := <-second:
				t.Fatalf("同一报表没有等待首个请求：%s", got)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if purge {
				c.Purge(ctx, 3)
				if got := <-read(ctx); got != `{"pv":2}` {
					t.Fatalf("清空后复用了旧结果：%s", got)
				}
			}
			close(release)
			if got := <-first; got != `{"pv":1}` {
				t.Fatal(got)
			}
			want := `{"pv":1}`
			if purge {
				want = `{"pv":3}`
			}
			if got := <-second; got != want {
				t.Fatalf("等待者读到 %s，预期 %s", got, want)
			}
			before := calls.Load()
			<-read(ctx)
			if calls.Load() != before+1 {
				t.Fatal("Redis 离线时保留了已完成的快照")
			}
		})
	}
}

func TestKeyScopeAndCapacity(t *testing.T) {
	c := New(nil, "private-namespace")
	s := domain.Site{ID: 7, Timezone: "Pacific/Auckland", PublicKey: "site-key", AnalyticsEpoch: 1, UpdatedAt: time.Unix(10, 0)}
	const day = "2026-12-08"
	list := c.Key(s, 1, day, nil)
	if c.Key(s, 1, day, nil) != list || !strings.HasPrefix(list.address, "gostat:{7}:") {
		t.Fatal("列表键不稳定或未按站点分槽")
	}
	for _, changed := range []Key{
		New(nil, "another").Key(s, 1, day, nil), c.Key(s, 2, day, nil), c.Key(s, 1, "2026-12-09", nil),
		c.Key(domain.Site{ID: 8}, 1, day, nil),
	} {
		if changed == list {
			t.Fatal("不同站点、部署、日期和保存策略不能共享快照")
		}
	}
	s.AnalyticsEpoch++
	if k := c.Key(s, 1, day, nil); k == list || k.address != list.address {
		t.Fatal("清空代次应更新摘要而非新增槽位")
	}
	s.AnalyticsEpoch--
	s.Timezone = "UTC"
	if c.Key(s, 1, day, nil) == list {
		t.Fatal("时区变更未失效")
	}
	slots, stamps := map[string]bool{}, map[string]bool{}
	for i := 0; i < 100; i++ {
		k := c.Key(s, 1, day, []byte(fmt.Sprintf("private-query-%d", i)))
		if k.address == list.address || strings.Contains(k.address, "private") || strings.Contains(k.address, "site-key") {
			t.Fatal("缓存地址混淆或暴露配置、筛选字段")
		}
		slots[k.address], stamps[k.stamp] = true, true
	}
	if len(slots) != overviewSlots || len(stamps) != 100 {
		t.Fatal("概况槽位或筛选摘要未隔离")
	}
}

func TestAggregateSlotsAreBoundedPerReport(t *testing.T) {
	c := New(nil, "deployment", "trend", "source")
	site := domain.Site{ID: 8, Timezone: "UTC"}
	addresses := make(map[string]string)
	for _, kind := range []string{"trend", "source"} {
		for i := 0; i < 100; i++ {
			view := []byte(fmt.Sprintf("private-filter-%d", i))
			key, ok := c.ReportKey(site, 0, "today", kind, view)
			if !ok || strings.Contains(key.address, "private") || key == c.Key(site, 0, "today", view) {
				t.Fatal("聚合键泄露筛选条件或与概况共用了槽位")
			}
			if old := addresses[key.address]; old != "" && old != kind {
				t.Fatal("两个报表不应互相驱逐")
			}
			addresses[key.address] = kind
		}
	}
	if len(addresses) != 2*reportSlots {
		t.Fatalf("两种报表使用了 %d 个槽位", len(addresses))
	}
	if _, ok := c.ReportKey(site, 0, "today", "visits", nil); ok {
		t.Fatal("未注册的访问明细不能分配报表槽位")
	}
}
