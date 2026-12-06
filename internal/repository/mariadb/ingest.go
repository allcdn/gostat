package mariadb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

// ApplyPageView 保存页面浏览、更新所属会话并更新每日维度。
// 重复事件 ID 会被安全忽略，因此 Redis 的至少一次投递不会造成重复统计。
func (s *Store) ApplyPageView(ctx context.Context, e IngestEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	sessionID, createdSession, err := findOrCreateSession(ctx, tx, e)
	if err != nil {
		return err
	}
	robot := 0
	if e.IsRobot {
		robot = 1
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO page_views
		(site_id,event_id,page_view_id,session_id,visitor_key,event_time,path,host,title,referrer,
		 source_type,source_domain,source_path,search_engine,search_keyword,device,os,browser,screen,language,
		 ip_hash,ip_address,ip_version,country,region,city,district,isp,geo_status,duration_ms,scroll_depth,is_robot)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.SiteID, e.EventID, e.PageViewID, sessionID, e.VisitorKey, e.Time, e.Path, e.Host, e.Title, e.Referrer,
		e.SourceType, e.SourceDomain, e.SourcePath, e.SearchEngine, e.SearchKeyword, e.Device, e.OS, e.Browser, e.Screen, e.Language,
		e.IPHash, e.IPAddress, e.IPVersion, e.Country, e.Region, e.City, e.District, e.ISP, e.GeoStatus, e.DurationMS, e.ScrollDepth, robot)
	if err != nil {
		if duplicateKey(err) {
			return nil // 回滚刚为此重复事件创建的会话。
		}
		return fmt.Errorf("insert page view: %w", err)
	}
	pageID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET last_seen_at=GREATEST(last_seen_at,?),is_bounce=(page_views=0),page_views=page_views+1 WHERE id=?`, e.Time, sessionID)
	if err != nil {
		return err
	}
	if !e.IsRobot {
		loc, err := eventLocation(ctx, tx, e.SiteID, e.Timezone)
		if err != nil {
			return err
		}
		day := e.Time.In(loc).Format(time.DateOnly)
		firstDay, err := recordFirstVisit(ctx, tx, e, day)
		if err != nil {
			return err
		}
		if strings.TrimSpace(e.IPAddress) != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO ip_dimensions
				(site_id,ip_address,country,region,city,isp,ip_version,updated_at)
				VALUES(?,?,?,?,?,?,?,?)
				ON DUPLICATE KEY UPDATE country=VALUES(country),region=VALUES(region),city=VALUES(city),isp=VALUES(isp),ip_version=VALUES(ip_version),updated_at=GREATEST(updated_at,VALUES(updated_at))`,
				e.SiteID, e.IPAddress, e.Country, e.Region, e.City, e.ISP, e.IPVersion, e.Time); err != nil {
				return fmt.Errorf("upsert ip dimension: %w", err)
			}
		}
		if err := updateDaily(ctx, tx, e, day, pageID, createdSession, firstDay); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func findOrCreateSession(ctx context.Context, tx *sql.Tx, e IngestEvent) (int64, bool, error) {
	var id int64
	var created bool
	err := tx.QueryRowContext(ctx, `INSERT INTO sessions
		(site_id,session_key,visitor_key,started_at,last_seen_at,entry_path,is_robot,ip_hash,ip_version,source_type,source_domain,device,os,browser,country,region,city,isp,host,entry_source_type,entry_source_domain,entry_search_keyword,entry_referrer)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE id=id RETURNING id,page_views=0`,
		e.SiteID, e.SessionKey, e.VisitorKey, e.Time, e.Time, e.Path, e.IsRobot, e.IPHash, e.IPVersion, e.SourceType, e.SourceDomain, e.Device, e.OS, e.Browser, e.Country, e.Region, e.City, e.ISP, e.Host, e.SourceType, e.SourceDomain, e.SearchKeyword, e.Referrer).Scan(&id, &created)
	return id, created, err
}

func duplicateKey(err error) bool {
	var driverErr *mysql.MySQLError
	return errors.As(err, &driverErr) && driverErr.Number == 1062
}

// 只有从站点配置加载的规范时区名称才会进入此缓存。
var siteLocations sync.Map

func eventLocation(ctx context.Context, tx *sql.Tx, siteID int64, timezone string) (*time.Location, error) {
	if timezone == "" {
		if err := tx.QueryRowContext(ctx, `SELECT timezone FROM sites WHERE id=?`, siteID).Scan(&timezone); err != nil {
			return nil, err
		}
	}
	if loc, ok := siteLocations.Load(timezone); ok {
		return loc.(*time.Location), nil
	}
	loc, err := time.LoadLocation(timezone)
	if err == nil {
		siteLocations.Store(timezone, loc)
	}
	return loc, err
}

func recordFirstVisit(ctx context.Context, tx *sql.Tx, e IngestEvent, day string) (bool, error) {
	var firstBucket time.Time
	err := tx.QueryRowContext(ctx, `INSERT INTO visitor_first_seen
		(site_id,visitor_key,first_valid_at,first_bucket,version) VALUES(?,?,?,?,1)
		ON DUPLICATE KEY UPDATE first_bucket=IF(VALUES(first_valid_at)<first_valid_at,VALUES(first_bucket),first_bucket),
		first_valid_at=LEAST(first_valid_at,VALUES(first_valid_at)) RETURNING first_bucket`,
		e.SiteID, e.VisitorKey, e.Time, day).Scan(&firstBucket)
	return day == firstBucket.Format(time.DateOnly), err
}

func updateDaily(ctx context.Context, tx *sql.Tx, e IngestEvent, day string, pageID int64, createdSession, firstDay bool) error {
	hour := e.Time.UTC().Truncate(time.Hour)
	visitIncrement := 0
	if createdSession {
		visitIncrement = 1
	}
	daily, hourly, err := recordMetricIdentities(ctx, tx, e, day, hour, pageID)
	if err != nil {
		return err
	}
	newIncrement, oldIncrement := 0, 0
	if firstDay {
		newIncrement = daily.uv
	} else {
		oldIncrement = daily.uv
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO daily_metrics(site_id,bucket_date,pv,uv,ip,visits,new_visitors,old_visitors,updated_at)
		VALUES(?,?,1,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,uv=uv+VALUES(uv),ip=ip+VALUES(ip),visits=visits+VALUES(visits),new_visitors=new_visitors+VALUES(new_visitors),old_visitors=old_visitors+VALUES(old_visitors),updated_at=GREATEST(updated_at,VALUES(updated_at))`, e.SiteID, day, daily.uv, daily.ip, visitIncrement, newIncrement, oldIncrement, e.Time); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO hourly_metrics(site_id,bucket_hour,pv,uv,ip,visits,updated_at)
		VALUES(?,?,1,?,?,?,?) ON DUPLICATE KEY UPDATE pv=pv+1,uv=uv+VALUES(uv),ip=ip+VALUES(ip),visits=visits+VALUES(visits),updated_at=GREATEST(updated_at,VALUES(updated_at))`, e.SiteID, hour, hourly.uv, hourly.ip, visitIncrement, e.Time); err != nil {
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
	dimensions["visitor_type"] = "old"
	if firstDay {
		dimensions["visitor_type"] = "new"
	}
	facts := make([]dimensionFact, 0, len(dimensions))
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
		facts = append(facts, dimensionFact{name: dim, key: urlDimensionKey(key), label: label})
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].name < facts[j].name })
	return writeDimensions(ctx, tx, e, day, pageID, visitIncrement, facts)
}

type identityDelta struct{ uv, ip int }

func (d *identityDelta) add(kind string) {
	if kind == "v" {
		d.uv++
	} else {
		d.ip++
	}
}

func recordMetricIdentities(ctx context.Context, tx *sql.Tx, e IngestEvent, day string, hour time.Time, pageID int64) (identityDelta, identityDelta, error) {
	// RETURNING 也会返回已存在的记录。不可变的页面 ID 可准确标识本事务新建的键，
	// 不受 DSN 行数统计设置影响。
	const suffix = " ON DUPLICATE KEY UPDATE first_page_id=first_page_id RETURNING kind, first_page_id"
	var daily, hourly identityDelta
	for _, bucket := range []struct {
		query string
		args  []any
		delta *identityDelta
	}{
		{`INSERT INTO metric_identity_days(site_id,bucket_date,kind,identity_key,first_page_id)
			VALUES(?,?,'i',?,?),(?,?,'v',?,?)`, []any{e.SiteID, day, e.IPHash, pageID, e.SiteID, day, e.VisitorKey, pageID}, &daily},
		{`INSERT INTO metric_identity_hours(site_id,bucket_date,bucket_hour,kind,identity_key,first_page_id)
			VALUES(?,?,?,'i',?,?),(?,?,?,'v',?,?)`, []any{e.SiteID, day, hour, e.IPHash, pageID, e.SiteID, day, hour, e.VisitorKey, pageID}, &hourly},
	} {
		rows, err := tx.QueryContext(ctx, bucket.query+suffix, bucket.args...)
		if err != nil {
			return daily, hourly, err
		}
		for rows.Next() {
			var kind string
			var first int64
			if err := rows.Scan(&kind, &first); err != nil {
				rows.Close()
				return daily, hourly, err
			}
			if first == pageID {
				bucket.delta.add(kind)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return daily, hourly, err
		}
	}
	return daily, hourly, nil
}

type dimensionFact struct{ name, key, label string }

func writeDimensions(ctx context.Context, tx *sql.Tx, e IngestEvent, day string, pageID int64, visits int, facts []dimensionFact) error {
	var values []string
	var args []any
	for _, fact := range facts {
		hash := sha256.Sum256([]byte(fact.key))
		values = append(values, "(?,?,?,?,'i',?,?),(?,?,?,?,'v',?,?)")
		args = append(args, e.SiteID, day, fact.name, hash[:], e.IPHash, pageID, e.SiteID, day, fact.name, hash[:], e.VisitorKey, pageID)
	}
	rows, err := tx.QueryContext(ctx, `INSERT INTO dimension_identity_days
		(site_id,bucket_date,dimension,dimension_hash,kind,identity_key,first_page_id) VALUES `+strings.Join(values, ",")+
		` ON DUPLICATE KEY UPDATE first_page_id=first_page_id RETURNING dimension,kind,first_page_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	deltas := make(map[string]identityDelta, len(facts))
	for rows.Next() {
		var dimension, kind string
		var first int64
		if err := rows.Scan(&dimension, &kind, &first); err != nil {
			return err
		}
		if first == pageID {
			delta := deltas[dimension]
			delta.add(kind)
			deltas[dimension] = delta
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	values, args = values[:0], args[:0]
	for _, fact := range facts {
		d := deltas[fact.name]
		label := fact.label
		if len(label) > 512 {
			runes := []rune(label)
			if len(runes) > 512 {
				label = string(runes[:512])
			}
		}
		values = append(values, "(?,?,?,?,?,1,?,?,?,?)")
		args = append(args, e.SiteID, day, fact.name, fact.key, label, d.uv, d.ip, visits, e.Time)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO dimension_daily
		(site_id,bucket_date,dimension,dimension_key,label,pv,uv,ip,visits,updated_at) VALUES `+strings.Join(values, ",")+
		` ON DUPLICATE KEY UPDATE pv=pv+1,uv=uv+VALUES(uv),ip=ip+VALUES(ip),visits=visits+VALUES(visits),
		label=IF(VALUES(label)='',label,VALUES(label)),updated_at=GREATEST(updated_at,VALUES(updated_at))`, args...)
	return err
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

func (s *Store) ApplySessionPageLeave(ctx context.Context, siteID int64, sessionKey, pageViewID, eventID string, durationMS int64, scroll int, received time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sessionID, depth int64
	var owner, timezone string
	var started time.Time
	var left, ended sql.NullTime
	var robot bool
	// PV 写入方会先获取此锁。建立读取快照前，等待正在处理的 PV 完成。
	lockErr := tx.QueryRowContext(ctx, `SELECT id,started_at,ended_at,page_views FROM sessions
		WHERE site_id=? AND session_key=? FOR UPDATE`, siteID, sessionKey).Scan(&sessionID, &started, &ended, &depth)
	if lockErr != nil && !errors.Is(lockErr, sql.ErrNoRows) {
		return lockErr
	}
	err = tx.QueryRowContext(ctx, `SELECT p.left_at,p.is_robot,s.session_key,st.timezone
		FROM page_views p JOIN sessions s ON s.id=p.session_id JOIN sites st ON st.id=p.site_id
		WHERE p.site_id=? AND p.page_view_id=?`, siteID, pageViewID).Scan(&left, &robot, &owner, &timezone)
	if err != nil {
		return fmt.Errorf("locate page for leave: %w", err)
	}
	if owner != sessionKey || left.Valid {
		return nil
	}
	if lockErr != nil {
		return lockErr // 匹配的会话在加锁读取之后才出现。
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO page_leave_events(site_id,page_view_id,event_id,duration_ms,scroll_depth,received_at)
		VALUES(?,?,?,?,?,?)`, siteID, pageViewID, eventID, durationMS, scroll, received)
	if err != nil {
		if duplicateKey(err) {
			return nil
		}
		return fmt.Errorf("record page leave: %w", err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE page_views SET left_at=?,duration_ms=?,scroll_depth=? WHERE site_id=? AND page_view_id=?`, received, durationMS, scroll, siteID, pageViewID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions s JOIN page_views p ON p.session_id=s.id SET s.exit_path=IF(s.ended_at IS NULL OR s.ended_at<=?,p.path,s.exit_path),s.duration_ms=s.duration_ms+?,s.scroll_depth=GREATEST(s.scroll_depth,?),s.last_seen_at=GREATEST(s.last_seen_at,?),s.ended_at=GREATEST(COALESCE(s.ended_at,?),?),s.is_bounce=(s.page_views<=1) WHERE p.site_id=? AND p.page_view_id=?`, received, durationMS, scroll, received, received, received, siteID, pageViewID)
	if err != nil {
		return err
	}
	if !robot {
		loc, err := eventLocation(ctx, tx, siteID, timezone)
		if err != nil {
			return err
		}
		closed := 0
		if !ended.Valid {
			closed = 1
		} else {
			depth = 0
		}
		if _, err := tx.ExecContext(ctx, `UPDATE daily_metrics SET total_duration_ms=total_duration_ms+?,sessions_closed=sessions_closed+?,pv_depth_total=pv_depth_total+? WHERE site_id=? AND bucket_date=?`, durationMS, closed, depth, siteID, started.In(loc).Format(time.DateOnly)); err != nil {
			return err
		}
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
		VALUES(?,?,?,?,?,?,?,?,?,UTC_TIMESTAMP(3))`,
		e.SiteID, e.EventID, e.EventKey, e.EventName, e.Time, e.VisitorKey, e.SessionKey, e.Path, props)
	if err != nil {
		if duplicateKey(err) {
			return nil // 原始事件及其转换结果已在同一事务中提交。
		}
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
