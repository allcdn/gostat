//go:build integration

package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"gostat/internal/analytics"
)

func TestSiteMetricsAccountScope(t *testing.T) {
	store, _ := bootstrapTestStore(t)
	handler, admin := reportTestSession(t, store)
	ctx := t.Context()
	db := store.DB()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(username,name,password_hash,created_at,updated_at)
		SELECT 'member','Member',password_hash,UTC_TIMESTAMP(3),UTC_TIMESTAMP(3) FROM users WHERE username='owner'`)
	other, hash, err := store.FindUser(ctx, "member")
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.CreateAuthSession(ctx, other.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string) int64 {
		t.Helper()
		site, err := store.CreateSite(ctx, other.ID, name, name+".test", "UTC", name)
		if err != nil {
			t.Fatal(err)
		}
		return site.ID
	}
	live, clearing, deleted := create("live"), create("clearing"), create("deleted")
	exec(`INSERT INTO site_members(site_id,user_id,role,created_at)
		SELECT ?,id,'viewer',UTC_TIMESTAMP(3) FROM users WHERE username='owner'`, live)
	// 清空和物理删除都可能暂时留下统计事实。列表必须先检查成员关系和清空状态。
	for _, id := range []int64{clearing, deleted} {
		exec(`INSERT INTO daily_metrics(site_id,bucket_date,pv,updated_at) VALUES(?,UTC_DATE()-INTERVAL 1 DAY,33,UTC_TIMESTAMP(3))`, id)
	}
	if _, err := store.ScheduleSiteDataClear(ctx, other.ID, clearing, "clearing.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.HardDeleteSite(ctx, other.ID, deleted, nil); err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/admin/v2/site-metrics?site_ids="
	read := func(session, ids string) []analytics.SiteMetrics {
		t.Helper()
		w := adminRequest(handler, "GET", endpoint+ids, session, "", false)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("批量查询返回 %d %s", w.Code, w.Body.String())
		}
		var response struct {
			Sites     []analytics.SiteMetrics `json:"sites"`
			UpdatedAt time.Time               `json:"updated_at"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.UpdatedAt.IsZero() || response.Sites == nil {
			t.Fatalf("响应结构不完整 %s", w.Body.String())
		}
		return response.Sites
	}
	batch := siteMetricsTestIDs(analytics.MaxSiteMetricsBatch)
	ownerRows := read(admin, batch)
	if len(ownerRows) != 2 || ownerRows[0].SiteID != 1 || ownerRows[1].SiteID != live {
		t.Fatalf("部署管理员的成员范围不正确 %+v", ownerRows)
	}
	memberRows := read(member, batch)
	zero := analytics.SiteCounts{}
	if len(memberRows) != 2 || memberRows[0].SiteID != live || memberRows[0].Today == nil || *memberRows[0].Today != zero ||
		memberRows[0].Yesterday == nil || *memberRows[0].Yesterday != zero || memberRows[1].SiteID != clearing ||
		memberRows[1].Today != nil || memberRows[1].Yesterday != nil {
		t.Fatalf("零值、清空中或已删除站点返回错误 %+v", memberRows)
	}
	if hidden := read(member, "1,"+strconv.FormatInt(deleted, 10)); len(hidden) != 0 {
		t.Fatalf("查询返回了无权限或已删除的网站 %+v", hidden)
	}
	if w := adminRequest(handler, "GET", endpoint+batch+",51", member, "", false); w.Code != http.StatusBadRequest {
		t.Fatalf("51 个编号返回 %d", w.Code)
	}
	handler = (&Server{Store: store, QueryRatePerMinute: 1}).Handler()
	read(member, batch)
	if w := adminRequest(handler, "GET", "/api/admin/v2/overview?site_id=1", member, "", false); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("列表与概况应共用账号查询限额，返回 %d", w.Code)
	}
}
