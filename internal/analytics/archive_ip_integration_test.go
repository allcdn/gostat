//go:build integration

package analytics

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	hll "github.com/axiomhq/hyperloglog"

	"gostat/internal/domain"
	"gostat/internal/repository/mariadb"
)

func TestArchiveAndLiveIPOverlap(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('archive-test','archive.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String())
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, table := range []string{"metric_identity_days", "metric_identity_hours", "dimension_identity_days", "dimension_daily", "daily_metrics", "hourly_metrics", "ip_sketches", "visitor_first_seen", "page_views", "sessions"} {
			if _, err := db.Exec("DELETE FROM "+table+" WHERE site_id=?", id); err != nil {
				t.Error(err)
			}
		}
		if _, err := db.Exec("DELETE FROM sites WHERE id=?", id); err != nil {
			t.Error(err)
		}
	}()
	old := dateAt(time.Now().In(loc), loc).AddDate(0, 0, 2)
	recent := old.AddDate(0, 0, 1)
	for i, fixture := range []struct {
		at         time.Time
		ip, device string
		bot        bool
	}{{old, "a", "mobile", false}, {old, "b", "desktop", false}, {old, "robot", "mobile", true},
		{recent, "b", "desktop", false}, {recent, "c", "desktop", false}} {
		key := fmt.Sprintf("archive-%d", i)
		err := repo.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: id, Timezone: loc.String(), Time: fixture.at.Add(time.Minute).UTC(),
			EventID: key, PageViewID: key, SessionKey: key, VisitorKey: key, IPHash: fixture.ip, IPVersion: 4, IsRobot: fixture.bot,
			Host: "archive.invalid", Path: "https://archive.invalid/", Device: fixture.device, SourceType: "direct"})
		if err != nil {
			t.Fatal(err)
		}
	}
	legacy := hll.New14()
	for i := range 10 {
		legacy.Insert([]byte(fmt.Sprintf("unverified-%d", i)))
	}
	blob, err := legacy.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	day := old.Format(dateLayout)
	_, err = db.ExecContext(ctx, `INSERT INTO ip_sketches(site_id,bucket_date,algorithm,precision_bits,secret_version,sketch,coverage_start,coverage_end,acked_through,created_at)
		VALUES(?,?,'hll',14,1,?,?,?,?,UTC_TIMESTAMP(3))`, id, day, blob, day, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := repo.ExpireIPBatch(ctx, id, loc, recent, recent); err != nil || n != 5 {
		t.Fatalf("archive processed %d facts: %v", n, err)
	}
	if n, err := repo.ExpireIPBatch(ctx, id, loc, recent, recent); err != nil || n != 0 {
		t.Fatalf("archive replay processed %d facts: %v", n, err)
	}
	var versions int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ip_sketches WHERE site_id=? AND bucket_date=?", id, day).Scan(&versions); err != nil || versions != 2 {
		t.Fatalf("archive versions %d: %v", versions, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT sketch FROM ip_sketches WHERE site_id=? AND bucket_date=? AND algorithm=?", id, day, domain.IPArchiveAlgorithm).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	sketch := hll.New14()
	if err := sketch.UnmarshalBinary(blob); err != nil || sketch.Estimate() != 2 {
		t.Fatalf("human IP sketch estimate %d: %v", sketch.Estimate(), err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM dimension_identity_days WHERE site_id=? AND bucket_date=? AND kind='i'", id, day); err != nil {
		t.Fatal(err)
	}
	store := NewWithBaseURL(db, "https://archive.invalid")
	f := Filter{SiteID: id, Timezone: loc.String(), Start: day, End: recent.Format(dateLayout), Now: recent.Add(time.Hour), Granularity: "week"}
	report, err := store.V2Report(ctx, ReportTrend, f)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.IP != 3 || report.Summary.PV != 4 || report.Coverage.Accuracy != "estimated" || report.Coverage.Reason != "archived_ip" || len(report.Series) != 1 || report.Series[0].IP != 3 {
		t.Fatalf("unfiltered summary %+v series %+v coverage %+v", report.Summary, report.Series, report.Coverage)
	}
	// 在数据库连接池用尽时，概况的归档和卡片仍应在同一连接上完成。
	db.SetMaxOpenConns(1)
	oneConn, stop := context.WithTimeout(ctx, 5*time.Second)
	overview, err := store.V2Overview(oneConn, f)
	stop()
	if err != nil || overview.Summary.IP != 3 || overview.Coverage.Reason != "archived_ip" {
		t.Fatalf("单连接概况未正确合并归档：IP=%d，错误=%v", overview.Summary.IP, err)
	}
	f.Device = "mobile"
	report, err = store.V2Report(ctx, ReportTrend, f)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.IP != 1 || report.Summary.PV != 1 || report.Coverage.Reason == "archived_ip" {
		t.Fatalf("filtered summary %+v coverage %+v", report.Summary, report.Coverage)
	}
	// 草图使用原始字节，旧数据中的大小写必须分别计数。另一个周桶的指纹不进入首周。
	for _, sample := range []struct {
		day int
		key string
	}{{2, "B"}, {3, "b"}, {8, "next"}} {
		event := fmt.Sprintf("extra-%d", sample.day)
		err := repo.ApplyPageView(ctx, mariadb.IngestEvent{SiteID: id, Timezone: loc.String(), Time: old.AddDate(0, 0, sample.day).UTC(),
			EventID: event, PageViewID: event, SessionKey: event, VisitorKey: event, IPHash: sample.key, IPVersion: 4,
			Host: "archive.invalid", Path: "https://archive.invalid/", SourceType: "direct"})
		if err != nil {
			t.Fatal(err)
		}
	}
	f.Device, f.End = "", old.AddDate(0, 0, 8).Format(dateLayout)
	report, err = store.V2Report(ctx, ReportTrend, f)
	if err != nil || report.Summary.IP != 5 || len(report.Series) != 2 || report.Series[0].IP != 4 || report.Series[1].IP != 1 {
		t.Fatalf("archive union across weeks: summary=%+v series=%+v err=%v", report.Summary, report.Series, err)
	}
}
