package reportcache

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gostat/internal/domain"
)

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
