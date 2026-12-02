package mariadb

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ApplyPageView stores a page view, updates its session, and updates daily dimensions.
// Duplicate event IDs are intentionally harmless so Redis at-least-once delivery is safe.
func (s *Store) ApplyPageView(ctx context.Context, e IngestEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_views WHERE site_id=? AND event_id=?`, e.SiteID, e.EventID).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}

	firstVisit := false
	if !e.IsRobot {
		firstVisit, err = firstVisitForEvent(ctx, tx, e)
		if err != nil {
			return err
		}
	}
	sessionID, createdSession, err := findOrCreateSession(ctx, tx, e)
	if err != nil {
		return err
	}
	robot := 0
	if e.IsRobot {
		robot = 1
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO page_views
		(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,title,referrer,
		 source_type,source_domain,source_path,search_engine,search_keyword,device,os,browser,screen,language,
		 ip_hash,ip_address,ip_version,country,region,city,district,isp,geo_status,duration_ms,scroll_depth,is_robot)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.SiteID, e.EventID, e.PageViewID, sessionID, e.VisitorKey, e.Time, e.Path, e.Host, e.Title, e.Referrer,
		e.SourceType, e.SourceDomain, e.SourcePath, e.SearchEngine, e.SearchKeyword, e.Device, e.OS, e.Browser, e.Screen, e.Language,
		e.IPHash, e.IPAddress, e.IPVersion, e.Country, e.Region, e.City, e.District, e.ISP, e.GeoStatus, e.DurationMS, e.ScrollDepth, robot)
	if err != nil {
		return fmt.Errorf("insert page view: %w", err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET last_seen_at=?, page_views=page_views+1, is_bounce=(page_views=0), is_robot=? WHERE id=?`, e.Time, robot, sessionID)
	if err != nil {
		return err
	}
	if !e.IsRobot {
		if strings.TrimSpace(e.IPAddress) != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO ip_dimensions
				(site_id,ip_address,country,region,city,isp,ip_version,updated_at)
				VALUES(?,?,?,?,?,?,?,?)
				ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),ip_version=VALUES(ip_version),updated_at=VALUES(updated_at)`,
				e.SiteID, e.IPAddress, e.Country, e.Region, e.City, e.ISP, e.IPVersion, e.Time); err != nil {
				return fmt.Errorf("upsert ip dimension: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO visitor_first_seen(site_id,visitor_key,first_valid_at,first_bucket,version)
			VALUES(?,?,?,?,1) ON DUPLICATE KEY UPDATE visitor_key=VALUES(visitor_key)`, e.SiteID, e.VisitorKey, e.Time, e.Time.UTC().Format("2006-01-02")); err != nil {
			return err
		}
		if err := updateDaily(ctx, tx, e, createdSession, firstVisit); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func findOrCreateSession(ctx context.Context, tx *sql.Tx, e IngestEvent) (int64, bool, error) {
	var id int64
	var last time.Time
	err := tx.QueryRowContext(ctx, `SELECT id,last_seen_at FROM sessions WHERE site_id=? AND session_key=? FOR UPDATE`, e.SiteID, e.SessionKey).Scan(&id, &last)
	if err == nil {
		_ = last
		return id, false, nil
	}
	if err != sql.ErrNoRows {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO sessions
		(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,is_robot,ip_hash,ip_version,source_type,source_domain,device,os,browser,country,region,city,isp,host,entry_source_type,entry_source_domain,entry_search_keyword,entry_referrer)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.SiteID, e.SessionKey, e.VisitorKey, e.Time, e.Time, e.Path, e.IsRobot, e.IPHash, e.IPVersion, e.SourceType, e.SourceDomain, e.Device, e.OS, e.Browser, e.Country, e.Region, e.City, e.ISP, e.Host, e.SourceType, e.SourceDomain, e.SearchKeyword, e.Referrer)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, true, err
}

func firstVisitForEvent(ctx context.Context, tx *sql.Tx, e IngestEvent) (bool, error) {
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_views WHERE site_id=? AND visitor_key=?`, e.SiteID, e.VisitorKey).Scan(&exists)
	return exists == 0, err
}

func updateDaily(ctx context.Context, tx *sql.Tx, e IngestEvent, createdSession, firstVisit bool) error {
	day := e.Time.UTC().Format("2006-01-02")
	hour := e.Time.UTC().Truncate(time.Hour)
	visitIncrement := 0
	if createdSession {
		visitIncrement = 1
	}
	newIncrement, oldIncrement := 0, 0
	if firstVisit {
		newIncrement = 1
	} else {
		oldIncrement = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at)
		VALUES(?,?,1,1,1,?,?,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,visits=visits+VALUES(visits),new_visitors=new_visitors+VALUES(new_visitors),old_visitors=old_visitors+VALUES(old_visitors),updated_at=VALUES(updated_at)`, e.SiteID, day, visitIncrement, newIncrement, oldIncrement, e.Time); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
		VALUES(?,?,1,1,1,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,visits=visits+VALUES(visits),updated_at=VALUES(updated_at)`, e.SiteID, hour, visitIncrement, e.Time); err != nil {
		return err
	}
	dimensions := map[string]string{
		"page":           e.Path,
		"host":           e.Host,
		"source_type":    e.SourceType,
		"source_path":    e.SourcePath,
		"device":         e.Device,
		"os":             e.OS,
		"browser":        e.Browser,
		"resolution":     e.Screen,
		"language":       e.Language,
		"region":         regionLabel(e.Country, e.Region),
		"city":           e.City,
		"isp":            e.ISP,
		"search_keyword": e.SearchKeyword,
	}
	if e.SourceDomain != "" {
		dimensions["source_domain"] = e.SourceDomain
	}
	for dim, key := range dimensions {
		if strings.TrimSpace(key) == "" {
			continue
		}
		label := key
		if dim == "region" {
			label = regionLabel(e.Country, e.Region)
		}
		if dim == "page" && strings.TrimSpace(e.Title) != "" {
			label = strings.TrimSpace(e.Title)
		}
		if dim == "page" || dim == "host" || dim == "source_domain" || dim == "source_path" {
			if dim == "host" {
				key = absoluteKey(key, e.URL)
				label = key
			} else if dim == "page" {
				key = stripQueryFromURL(e.Path)
				if !strings.Contains(key, "://") {
					key = absoluteKey(key, e.URL)
				}
				label = strings.TrimSpace(e.Title)
				if label == "" {
					label = key
				}
			} else if dim == "source_domain" {
				key = absoluteKey(key, e.Referrer)
				label = key
			} else {
				key = stripQueryFromURL(key)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dimension_daily
			(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at)
				VALUES(?,?,?,?,?,1,1,1,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,visits=visits+VALUES(visits),label=IF(VALUES(label)='',label,VALUES(label)),updated_at=VALUES(updated_at)`,
			e.SiteID, day, dim, urlDimensionKey(key), label, visitIncrement, e.Time); err != nil {
			return err
		}
	}
	visitorType := "old"
	if firstVisit {
		visitorType = "new"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO dimension_daily
		(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at)
		VALUES(?,?,?,?,?,1,1,1,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,updated_at=VALUES(updated_at)`,
		e.SiteID, day, "visitor_type", visitorType, visitorType, visitIncrement, e.Time); err != nil {
		return err
	}
	return nil
}

func absoluteKey(key, rawURL string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	parsed, err := url.Parse(key)
	if err == nil && parsed.IsAbs() && parsed.Host != "" {
		return parsed.Scheme + "://" + parsed.Host
	}
	parsed, err = url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		if parsed != nil && parsed.Scheme != "" && strings.HasPrefix(key, "/") {
			return parsed.Scheme + "://" + key
		}
		return key
	}
	return parsed.Scheme + "://" + strings.Trim(key, "/")
}

func urlDimensionKey(key string) string {
	key = stripQueryFromURL(key)
	if len(key) <= 2048 {
		return key
	}
	return key[:2048]
}

func stripQueryFromURL(value string) string {
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func regionLabel(country, region string) string {
	if country == "" && region == "" {
		return "未知"
	}
	if region == "" {
		return country
	}
	if country == "" {
		return region
	}
	return country + " / " + region
}

func (s *Store) ApplyPageLeave(ctx context.Context, siteID int64, pageViewID, eventID string, durationMS int64, scroll int, received time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,scroll_depth,received_at)
		VALUES(?,?,?,?,?,?)`, siteID, pageViewID, eventID, durationMS, scroll, received)
	if err != nil {
		// Duplicate page_view_id is expected because page_leave is at-most-once per PV.
		return nil
	}
	_ = res
	_, err = tx.ExecContext(ctx, `UPDATE page_views SET left_at=?,duration_ms=?,scroll_depth=? WHERE site_id=? AND page_view_id=?`, received, durationMS, scroll, siteID, pageViewID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions s JOIN page_views p ON p.session_id=s.id SET s.exit_path=p.path,s.duration_ms=s.duration_ms+?,s.scroll_depth=GREATEST(s.scroll_depth,?),s.ended_at=?,s.is_bounce=(s.page_views<=1) WHERE p.site_id=? AND p.page_view_id=?`, durationMS, scroll, received, siteID, pageViewID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE daily_metrics d JOIN page_views p ON p.site_id=d.site_id AND p.event_time>=d.bucket_date AND p.event_time<DATE_ADD(d.bucket_date, INTERVAL 1 DAY)
		SET d.total_duration_ms=d.total_duration_ms+?,d.sessions_closed=d.sessions_closed+1,d.pv_depth_total=d.pv_depth_total+(SELECT page_views FROM sessions WHERE site_id=p.site_id AND id=p.session_id)
		WHERE p.site_id=? AND p.page_view_id=? AND p.is_robot=0`, durationMS, siteID, pageViewID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ApplyCustomEvent(ctx context.Context, e IngestEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	props := e.EventProperties
	if props == "" {
		props = "{}"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO event_facts
		(site_id,event_id,event_key,event_name,event_time,visitor_key,session_key,page_path,properties_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE event_id=VALUES(event_id)`,
		e.SiteID, e.EventID, e.EventKey, e.EventName, e.Time, e.VisitorKey, e.SessionKey, e.Path, props)
	if err != nil {
		return err
	}
	if e.ConversionKey != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO conversion_facts
			(site_id,conversion_key,visitor_key,session_key,completed_at,step_count,created_at)
			VALUES(?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
			e.SiteID, e.ConversionKey, e.VisitorKey, e.SessionKey, e.Time, e.ConversionStep); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ApplyClick(ctx context.Context, e IngestEvent) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO click_facts
		(site_id,event_id,page_path,x_percent,y_percent,viewport_width,viewport_height,target_selector,clicked_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE event_id=VALUES(event_id)`,
		e.SiteID, e.EventID, e.Path, e.ClickXPercent, e.ClickYPercent, e.ViewportWidth, e.ViewportHeight, e.TargetSelector, e.Time)
	return err
}
