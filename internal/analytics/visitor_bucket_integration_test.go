//go:build integration

package analytics

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gostat/internal/repository/mariadb"
)

func TestVisitorLoyaltyAndActivityBuckets(t *testing.T) {
	dsn := os.Getenv("GOSTAT_TEST_DB_DSN")
	if dsn == "" {
		t.Skip("GOSTAT_TEST_DB_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo, err := mariadb.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	db := repo.DB()
	if err := mariadb.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, loc)
	result, err := db.ExecContext(ctx, `INSERT INTO sites(name,domain,timezone,public_key,created_at,updated_at)
		VALUES('visitor-bucket-test','bucket.invalid',?,REPLACE(UUID(),'-',''),UTC_TIMESTAMP(3),UTC_TIMESTAMP(3))`, loc.String())
	if err != nil {
		t.Fatal(err)
	}
	siteID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"metric_identity_days", "visitor_first_seen", "sessions"} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM "+table+" WHERE site_id=?", siteID)
		}
		_, _ = db.ExecContext(context.Background(), "DELETE FROM sites WHERE id=?", siteID)
	})
	visitors := []struct {
		key, ip string
		days    int
	}{
		{"one", "192.0.2.1", 1},
		{"two", "192.0.2.2", 2},
		{"five", "192.0.2.3", 5},
		{"eleven", "192.0.2.4", 11},
	}
	for _, visitor := range visitors {
		for day := 0; day < visitor.days; day++ {
			started := now.AddDate(0, 0, -day).Add(time.Duration(day) * time.Minute)
			spelling := visitor.key
			if visitor.key == "two" && day == 1 {
				spelling = "TWO"
			}
			_, err := db.ExecContext(ctx, `INSERT INTO sessions
				(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,ip_hash,ip_version,source_type,is_robot)
				VALUES(?,?,?,?,?,'/',?,4,'direct',0)`,
				siteID, fmt.Sprintf("%s-session-%d", visitor.key, day), spelling,
				started.UTC(), started.UTC(), visitor.ip)
			if err != nil {
				t.Fatal(err)
			}
			identityKey := fmt.Sprintf("%064s", visitor.key)
			if _, err := db.ExecContext(ctx, `INSERT INTO metric_identity_days
				(site_id,bucket_date,kind,identity_key) VALUES(?,?,'v',?)`,
				siteID, started.In(loc).Format(dateLayout), identityKey); err != nil {
				t.Fatal(err)
			}
		}
		_, _ = db.ExecContext(ctx, `INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket)
			VALUES(?,?,?,?)`, siteID, visitor.key, now.AddDate(0, 0, -10).UTC(), "2026-11-26")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sessions
		(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,ip_hash,ip_version,source_type,is_robot,entry_source_type,entry_search_keyword)
		VALUES(?,'legacy-robot','two',?,?,'/','',4,'search',1,'search','example')`, siteID, now.UTC(), now.UTC()); err != nil {
		t.Fatal(err)
	}
	store := NewWithBaseURL(db, "https://bucket.invalid")
	filter := Filter{
		SiteID: siteID, Timezone: loc.String(), Start: "2026-12-06", End: "2026-12-06",
		Now: now.Add(time.Hour), PageSize: 20,
	}
	loyaltyFilter := filter
	loyaltyFilter.Start = "2026-11-26"
	loyalty, err := store.V2Report(ctx, ReportLoyalty, loyaltyFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(loyalty.Rows) != 4 || loyalty.Rows[0].Label != "1 次" ||
		loyalty.Rows[1].Label != "2 次" || loyalty.Rows[1].Visits != 2 || loyalty.Rows[3].Label != "11 次及以上" {
		t.Fatalf("loyalty buckets = %+v", loyalty.Rows)
	}
	activityFilter := filter
	activityFilter.Start = "2026-11-26"
	activity, err := store.V2Report(ctx, ReportActivity, activityFilter)
	if err != nil {
		t.Fatal(err)
	}
	if len(activity.Rows) != 4 || activity.Rows[0].Label != "1 天" ||
		activity.Rows[2].ActiveDays != 5 || activity.Rows[3].Label != "11 天及以上" {
		t.Fatalf("activity buckets = %+v", activity.Rows)
	}
}
