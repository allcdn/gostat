//go:build integration

package analytics

import (
	"os"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/internal/repository/mariadb"
)

// 显式指定已有样本库；每个连接均强制只读，不迁移、不生成数据。选择有流量的一天与概况卡逐站对账。
func TestSiteListMetricsReadOnlyParity(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_SITE_METRICS_READONLY_DSN")
	if dsn == "" {
		t.Skip("未指定只读对账样本库")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("只读对账连接配置无效")
	}
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	cfg.Params["tx_read_only"] = "1"
	ctx := t.Context()
	repo, err := mariadb.Open(ctx, cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	db := repo.DB()
	var user int64
	var zone string
	var bucket, updated time.Time
	err = db.QueryRowContext(ctx, `SELECT m.user_id,s.timezone,d.bucket_date,d.updated_at FROM daily_metrics d
		JOIN sites s ON s.id=d.site_id JOIN site_members m ON m.site_id=s.id
		WHERE d.pv>0 AND s.clearing_at IS NULL ORDER BY d.bucket_date DESC,s.id,m.user_id LIMIT 1`).Scan(&user, &zone, &bucket, &updated)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	zones := map[int64]*time.Location{}
	var ids []int64
	rows, err := db.QueryContext(ctx, `SELECT s.id,s.timezone FROM sites s JOIN site_members m ON m.site_id=s.id
		WHERE m.user_id=? AND s.clearing_at IS NULL ORDER BY s.id LIMIT ?`, user, MaxSiteMetricsBatch)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id, &zone); err != nil {
			t.Fatal(err)
		}
		zones[id], err = time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	s := NewWithBaseURL(db, "")
	start := civilDate(bucket, loc)
	next := start.AddDate(0, 0, 1)
	noonCut := start.Add(12*time.Hour + 15*time.Minute)
	cuts := []time.Time{noonCut, noonCut.Add(123456789 * time.Nanosecond), next.Add(-time.Millisecond), next.Add(-time.Nanosecond), next}
	if !updated.Before(start) && updated.Before(next) {
		cuts = append(cuts, updated, updated.Add(time.Nanosecond), updated.Add(time.Millisecond))
	}
	for _, now := range cuts {
		snapshot, err := s.SiteListMetrics(ctx, user, ids, now, nil)
		result := snapshot.Sites
		if err != nil || len(result) != len(ids) {
			t.Fatalf("对账返回 %d/%d 个网站，错误 %v", len(result), len(ids), err)
		}
		var today, yesterday SiteCounts
		for _, entry := range result {
			local := now.In(zones[entry.SiteID])
			day := dateAt(local, local.Location())
			checkSiteCard(t, s, entry.SiteID, day, local, entry.Today)
			checkSiteCard(t, s, entry.SiteID, day.AddDate(0, 0, -1), day, entry.Yesterday)
			for _, pair := range [][2]*SiteCounts{{&today, entry.Today}, {&yesterday, entry.Yesterday}} {
				pair[0].PV += pair[1].PV
				pair[0].UV += pair[1].UV
				pair[0].IP += pair[1].IP
				pair[0].Visits += pair[1].Visits
			}
		}
		t.Logf("%s，逐站对账 %d 个网站，今日 %+v，昨日 %+v", now.In(loc).Format(time.RFC3339Nano), len(ids), today, yesterday)
	}
}

func checkSiteCard(t *testing.T, s *Store, id int64, start, end time.Time, got *SiteCounts) {
	t.Helper()
	card, err := s.cardSummary(t.Context(), id, start, end)
	if err != nil {
		t.Fatal(err)
	}
	want := SiteCounts{PV: card.PV, UV: card.UV, IP: card.IP, Visits: card.Visits}
	if got == nil || *got != want {
		t.Fatalf("站点 %d，[%s, %s) 列表 %+v，概况卡 %+v", id, start, end, got, want)
	}
}
