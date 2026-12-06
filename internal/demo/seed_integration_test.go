//go:build integration

package demo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"gostat/internal/analytics"
	"gostat/internal/repository/mariadb"
)

func demoTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("GOSTAT_TEST_BOOTSTRAP_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_BOOTSTRAP_DSN is not set")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid bootstrap test DSN")
	}
	cfg.DBName = ""
	control, err := mariadb.Open(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close() })
	cfg.DBName = "gostat_seed_test_" + strings.ToLower(rand.Text())
	if _, err := control.DB().ExecContext(t.Context(), "CREATE DATABASE "+cfg.DBName+" CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := control.DB().ExecContext(ctx, "DROP DATABASE "+cfg.DBName); err != nil {
			t.Error(err)
		}
	})
	store, err := mariadb.Open(t.Context(), cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := mariadb.Migrate(t.Context(), store.DB()); err != nil {
		t.Fatal(err)
	}
	return store.DB()
}

func demoTestSite(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	result, err := db.ExecContext(t.Context(), `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('example','demo.example','Asia/Shanghai',REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSeedReportFacts(t *testing.T) {
	db := demoTestDB(t)
	ctx := t.Context()
	id := demoTestSite(t, db)
	var applied time.Time
	if err := db.QueryRowContext(ctx, "SELECT applied_at FROM schema_migrations WHERE version='015_metric_identities'").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	start := dayStart(applied, "Asia/Shanghai").AddDate(0, 0, 2)
	now := start.AddDate(0, 0, 2).Add(time.Minute)
	options := Options{SiteID: id, Days: 3, Sessions: 160, Now: now}
	result, err := Seed(ctx, db, options)
	if err != nil {
		t.Fatal(err)
	}
	// 双向比较，确保多余的时间桶、身份记录和机器人事实也能导致测试失败。
	const raw = `WITH hits AS (
		SELECT p.*, DATE(p.event_time+INTERVAL 8 HOUR) day, CAST(DATE_FORMAT(p.event_time,'%Y-%m-%d %H:00:00') AS DATETIME) hour,
			MIN(p.id) OVER (PARTITION BY p.session_id)=p.id entry_hit,
			MIN(p.event_time) OVER (PARTITION BY p.visitor_key) first_at
		FROM page_views p WHERE p.site_id=? AND p.is_robot=0),
		kinds AS (SELECT 'v' kind UNION ALL SELECT 'i')`
	check := func(t *testing.T, expected, actual string) {
		t.Helper()
		var missing, extra int
		query := raw + ", expected AS (" + expected + "), actual AS (" + actual + `)
			SELECT (SELECT COUNT(*) FROM (SELECT * FROM expected EXCEPT SELECT * FROM actual) m),
				(SELECT COUNT(*) FROM (SELECT * FROM actual EXCEPT SELECT * FROM expected) e)`
		if err := db.QueryRowContext(ctx, query, id, id).Scan(&missing, &extra); err != nil {
			t.Fatal(err)
		}
		if missing != 0 || extra != 0 {
			t.Errorf("%d missing and %d extra rows", missing, extra)
		}
	}
	const distinctMetrics = "COUNT(*),COUNT(DISTINCT visitor_key),COUNT(DISTINCT ip_hash),SUM(entry_hit)"
	const kindKey = "IF(kind='v',visitor_key,ip_hash)"
	t.Run("first visit", func(t *testing.T) {
		check(t, "SELECT visitor_key,MIN(first_at),DATE(MIN(first_at)+INTERVAL 8 HOUR) FROM hits GROUP BY visitor_key",
			"SELECT visitor_key,first_valid_at,first_bucket FROM visitor_first_seen WHERE site_id=?")
	})
	t.Run("daily", func(t *testing.T) {
		check(t, "SELECT day,"+distinctMetrics+",COUNT(DISTINCT IF(DATE(first_at+INTERVAL 8 HOUR)=day,visitor_key,NULL)),COUNT(DISTINCT IF(DATE(first_at+INTERVAL 8 HOUR)<day,visitor_key,NULL)) FROM hits GROUP BY day",
			"SELECT bucket_date,pv,uv,ip,visits,new_visitors,old_visitors FROM daily_metrics WHERE site_id=?")
		check(t, "SELECT day,kind,"+kindKey+" k,MIN(id) FROM hits CROSS JOIN kinds GROUP BY day,kind,k",
			"SELECT bucket_date,kind,identity_key,first_page_id FROM metric_identity_days WHERE site_id=?")
		check(t, "SELECT day,SUM(duration_ms),SUM(entry_hit),COUNT(*) FROM hits GROUP BY day",
			"SELECT bucket_date,total_duration_ms,sessions_closed,pv_depth_total FROM daily_metrics WHERE site_id=?")
	})
	t.Run("hourly", func(t *testing.T) {
		check(t, "SELECT hour,"+distinctMetrics+" FROM hits GROUP BY hour",
			"SELECT bucket_hour,pv,uv,ip,visits FROM hourly_metrics WHERE site_id=? AND pv>0")
		check(t, "SELECT day,hour,kind,"+kindKey+" k,MIN(id) FROM hits CROSS JOIN kinds GROUP BY day,hour,kind,k",
			"SELECT bucket_date,bucket_hour,kind,identity_key,first_page_id FROM metric_identity_hours WHERE site_id=?")
	})
	for dim, key := range map[string]string{
		"page": "path", "host": "CONCAT('https://',host)", "source_type": "source_type",
		"source_domain": "CONCAT('https://',NULLIF(source_domain,''))", "source_path": "SUBSTRING_INDEX(referrer,'?',1)",
		"search_engine": "search_engine", "search_keyword": "search_keyword", "device": "device", "os": "os",
		"browser": "browser", "resolution": "screen", "language": "language", "region": "CONCAT(country,' / ',region)",
		"city": "city", "isp": "isp", "visitor_type": "IF(day=DATE(first_at+INTERVAL 8 HOUR),'new','old')",
	} {
		t.Run(dim, func(t *testing.T) {
			check(t, "SELECT day,BINARY "+key+" dim_key,"+distinctMetrics+" FROM hits WHERE "+key+"<>'' GROUP BY day,dim_key",
				"SELECT bucket_date,dimension_key,pv,uv,ip,visits FROM dimension_daily WHERE site_id=? AND dimension='"+dim+"'")
			check(t, "SELECT day,UNHEX(SHA2("+key+",256)) h,kind,"+kindKey+" k,MIN(id) FROM hits CROSS JOIN kinds WHERE "+key+"<>'' GROUP BY day,h,kind,k",
				"SELECT bucket_date,dimension_hash,kind,identity_key,first_page_id FROM dimension_identity_days WHERE site_id=? AND dimension='"+dim+"'")
		})
	}
	t.Run("session bounds", func(t *testing.T) {
		var invalid int
		err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions s JOIN (
			SELECT session_id,MIN(event_time) first_pv, MAX(event_time) last_pv FROM page_views WHERE site_id=? GROUP BY session_id
			) p ON p.session_id=s.id WHERE s.started_at<>p.first_pv OR s.last_seen_at<p.last_pv
			OR s.started_at<? OR s.ended_at>? OR s.last_seen_at>?`, id, start.UTC(), now.UTC(), now.UTC()).Scan(&invalid)
		if err != nil || invalid != 0 {
			t.Errorf("inconsistent session times: %d, err %v", invalid, err)
		}
	})
	t.Run("cross-day reports", func(t *testing.T) {
		filter := analytics.Filter{SiteID: id, Start: start.Format(time.DateOnly), End: now.Format(time.DateOnly), Timezone: "Asia/Shanghai", Now: now}
		store := analytics.NewWithBaseURL(db, "https://demo.example")
		for _, device := range []string{"", "mobile", "desktop"} {
			var pv, uv, ip, visits int64
			err := db.QueryRowContext(ctx, raw+" SELECT "+distinctMetrics+" FROM hits WHERE ?='' OR device=?", id, device, device).Scan(&pv, &uv, &ip, &visits)
			if err != nil {
				t.Fatal(err)
			}
			filter.Device = device
			got, err := store.ReportSummary(ctx, filter)
			if err != nil {
				t.Fatal(err)
			}
			if got.PV != pv || got.UV != uv || got.IP != ip || got.Visits != visits || got.NewVisitors != uv || got.OldVisitors != 0 ||
				got.Coverage == nil || got.Coverage.State != "complete" || got.Coverage.Accuracy != "exact" {
				t.Errorf("device=%q: summary %+v, coverage %+v, expected %d/%d/%d/%d", device, got, got.Coverage, pv, uv, ip, visits)
			}
			if device == "" && (int(pv) != result.PageViews || int(visits) != result.Sessions) {
				t.Errorf("seed result %+v, raw PV/visits %d/%d", result, pv, visits)
			}
			if device != "" {
				rank, err := store.V2Report(ctx, analytics.ReportDevice, filter)
				if err != nil {
					t.Fatal(err)
				}
				if len(rank.Rows) != 1 {
					t.Fatalf("device=%q: rank rows %+v", device, rank.Rows)
				}
				row := rank.Rows[0]
				if row.Key != device || row.Accuracy != "exact" || row.PV != pv || row.UV != uv || row.IP != ip || row.Visits != visits {
					t.Errorf("device=%q: rank %+v, expected %d/%d/%d/%d", device, row, pv, uv, ip, visits)
				}
			}
		}
	})
	t.Run("partial day report", func(t *testing.T) {
		midday := start.AddDate(0, 0, 1)
		until := midday.Add(12*time.Hour + 37*time.Minute)
		var pv, uv, ip, visits, fresh, old int64
		err := db.QueryRowContext(ctx, raw+" SELECT "+distinctMetrics+`,
			COUNT(DISTINCT IF(first_at>=?,visitor_key,NULL)),COUNT(DISTINCT IF(first_at<?,visitor_key,NULL))
			FROM hits WHERE event_time>=? AND event_time<?`, id, midday.UTC(), midday.UTC(), midday.UTC(), until.UTC()).
			Scan(&pv, &uv, &ip, &visits, &fresh, &old)
		if err != nil {
			t.Fatal(err)
		}
		got, err := analytics.NewWithBaseURL(db, "https://demo.example").VisitorMetrics(ctx, id, analytics.Range{Start: midday, End: until})
		if err != nil {
			t.Fatal(err)
		}
		if fresh == 0 || old == 0 || got.PV != pv || got.UV != uv || got.IP != ip || got.Visits != visits ||
			got.NewVisitors != fresh || got.OldVisitors != old || got.Coverage == nil || got.Coverage.Accuracy != "exact" {
			t.Errorf("partial day %+v, expected %d/%d/%d/%d, new/old %d/%d", got, pv, uv, ip, visits, fresh, old)
		}
	})
}

func TestSeedResetCleanAndEmptyStatus(t *testing.T) {
	db := demoTestDB(t)
	ctx := t.Context()
	id, other := demoTestSite(t, db), demoTestSite(t, db)
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	seed := func(site int64, days int) Result {
		t.Helper()
		result, err := Seed(ctx, db, Options{SiteID: site, Days: days, Sessions: 8, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	counts := func(site int64) []int {
		t.Helper()
		var counts []int
		for _, table := range []string{"sessions", "page_views", "visitor_first_seen", "daily_metrics", "hourly_metrics", "dimension_daily", "metric_identity_days", "metric_identity_hours", "dimension_identity_days"} {
			var count int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE site_id=?", site).Scan(&count); err != nil {
				t.Fatal(err)
			}
			counts = append(counts, count)
		}
		return counts
	}
	empty := func() {
		t.Helper()
		got, err := Status(ctx, db, id)
		if err != nil || got.SiteID != id || got.SiteName == "" || got.Sessions != 0 || got.PageViews != 0 || !got.StartedAt.IsZero() || !got.EndedAt.IsZero() {
			t.Errorf("empty status %+v, err %v", got, err)
		}
	}
	empty()
	seed(other, 1)
	before := counts(other)
	first := seed(id, 2)
	rows := counts(id)
	if again := seed(id, 2); again.PageViews != first.PageViews || again.Sessions != first.Sessions ||
		!again.StartedAt.Equal(first.StartedAt) || !again.EndedAt.Equal(first.EndedAt) || !slices.Equal(counts(id), rows) {
		t.Fatal("repeat seed changed counts")
	}
	got, err := Status(ctx, db, id)
	if err != nil || got.PageViews != first.PageViews || got.Sessions != first.Sessions || got.StartedAt.IsZero() || got.EndedAt.Before(got.StartedAt) ||
		got.StartedAt.Format(time.DateOnly) != first.StartedAt.Format(time.DateOnly) || got.EndedAt.Location().String() != "Asia/Shanghai" {
		t.Fatalf("seeded status %+v, err %v", got, err)
	}
	if err := Clean(ctx, db, id); err != nil {
		t.Fatal(err)
	}
	empty()
	for _, count := range counts(id) {
		if count != 0 {
			t.Fatalf("clean left %d rows", count)
		}
	}
	if after := counts(other); !slices.Equal(after, before) {
		t.Fatalf("other site changed from %v to %v", before, after)
	}
}
