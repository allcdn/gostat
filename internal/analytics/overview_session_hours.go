package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

const incompleteCardSessions = "incomplete_session_coverage"

type cardSessionTotals struct {
	sessions, bounces, closed, duration int64
	incomplete                          bool
}

// MarshalJSON 让未覆盖的跳出率和平均时长返回 null，不隐藏同一张卡片已知的核心指标。
func (b OverviewBlock) MarshalJSON() ([]byte, error) {
	type fields OverviewBlock
	card := func(s Summary, coverage *Coverage) any {
		hideVisitors := coverage != nil && (coverage.Reason == "hourly_aggregate" || coverage.Reason == "redis_hot_fallback" || coverage.Reason == "daily_hll_upper_bound" ||
			coverage.Reason == incompleteCardSessions)
		hideBounce := !s.BounceRateAvailable || coverage != nil && coverage.Reason == incompleteCardSessions
		if !hideVisitors && !hideBounce && s.AvgDurationAvailable {
			return s
		}
		wire := struct {
			Summary
			NewVisitors *int64   `json:"new_visitors"`
			OldVisitors *int64   `json:"old_visitors"`
			BounceRate  *float64 `json:"bounce_rate"`
			AvgDuration *float64 `json:"avg_duration"`
		}{Summary: s}
		if !hideVisitors {
			wire.NewVisitors, wire.OldVisitors = &s.NewVisitors, &s.OldVisitors
		}
		if !hideBounce {
			wire.BounceRate = &s.BounceRate
		}
		// 零时长只有在至少一个会话结束回传后才能视为已知；不能仅凭数值 0 判断。
		if s.AvgDurationAvailable {
			wire.AvgDuration = &s.AvgDuration
		}
		return wire
	}
	return json.Marshal(struct {
		fields
		Today          any `json:"today"`
		Yesterday      any `json:"yesterday"`
		YesterdayAtNow any `json:"yesterday_at_now"`
		Forecast       any `json:"forecast"`
	}{fields(b), card(b.Today, b.Today.Coverage), card(b.Yesterday, b.Yesterday.Coverage),
		card(b.YesterdayAtNow, b.YesterdayAtNow.Coverage), card(b.Forecast, b.Today.Coverage)})
}

// windowEdge 扫一次 UTC 小时索引，同时计算边界指标并核对整小时明细；复用部分日窗口已有的覆盖检查。
func (s *Store) windowEdge(ctx context.Context, siteID int64, edge Range, checkPages bool, card *cardSessionTotals) (int64, bool, error) {
	from, until := sqlTimeBound(edge.Start), sqlTimeBound(edge.End)
	hour := edge.Start.UTC().Truncate(time.Hour)
	next := hour.Add(time.Hour)
	query := `SELECT COALESCE(SUM(in_window),0),COUNT(*),
		(SELECT visits FROM hourly_metrics WHERE site_id=? AND bucket_hour=?)`
	args := []any{siteID, hour}
	var visits, rawVisits, bounces, closed, duration int64
	var hourVisits sql.NullInt64
	var rawPV, hourPV, erasedIP int64
	dest := []any{&visits, &rawVisits, &hourVisits}
	if checkPages {
		query += `,(SELECT COUNT(*) FROM page_views WHERE site_id=? AND event_time>=? AND event_time<? AND is_robot=0),
			COALESCE((SELECT pv FROM hourly_metrics WHERE site_id=? AND bucket_hour=?),0),
			EXISTS(SELECT 1 FROM page_views WHERE site_id=? AND ip_hash='' AND event_time>=? AND event_time<? AND is_robot=0)`
		args = append(args, siteID, hour, next, siteID, hour, siteID, from, until)
		dest = append(dest, &rawPV, &hourPV, &erasedIP)
	}
	if card != nil {
		query += `,COALESCE(SUM(in_window AND page_views=1),0),COUNT(IF(in_window,ended_at,NULL)),
			COALESCE(SUM(IF(in_window AND ended_at IS NOT NULL,duration_ms,0)),0)`
		dest = append(dest, &bounces, &closed, &duration)
	}
	query += ` FROM (SELECT started_at>=? AND started_at<? AS in_window,page_views,ended_at,duration_ms
		FROM sessions FORCE INDEX (idx_sessions_site_time) WHERE site_id=? AND started_at>=? AND started_at<? AND is_robot=0) e`
	args = append(args, from, until, siteID, hour, next)
	if err := s.reader().QueryRowContext(ctx, query, args...).Scan(dest...); err != nil {
		return 0, false, err
	}
	if card != nil {
		card.sessions += visits
		card.bounces += bounces
		card.closed += closed
		card.duration += duration
		card.incomplete = card.incomplete || rawVisits != hourVisits.Int64
	}
	return visits, rawVisits == hourVisits.Int64 && rawPV == hourPV && erasedIP == 0, nil
}

func (s *Store) addCardHours(ctx context.Context, siteID int64, hours Range, start, end time.Time, card *cardSessionTotals) error {
	// 迟到事件可能重建已经过期的小时，计数表面上仍可对齐。清理记录和删除在同一事务提交。
	from := start.UTC().Truncate(time.Hour)
	probes := []string{`EXISTS(SELECT 1 FROM retention_runs WHERE site_id=? AND started_at>=? AND cutoff>?
		AND category='hourly_metrics' AND deleted_rows>0)`}
	args := []any{siteID, from, from}
	if hours.Start.Before(hours.End) {
		rows, err := s.reader().QueryContext(ctx, `SELECT bucket_hour,visits,card_sessions,card_bounces,card_closed,card_duration_ms
			FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<? ORDER BY bucket_hour`,
			siteID, hours.Start, hours.End)
		if err != nil {
			return err
		}
		defer rows.Close()
		// 连续空档按两种真人入口类型探测索引，命中一条会话即停止，不在请求内重算缺失小时。
		gap := func(left, right time.Time) {
			if left.Before(right) {
				probes = append(probes, `EXISTS(SELECT 1 FROM sessions FORCE INDEX (idx_session_entry_window)
					WHERE site_id=? AND report_entry_kind IN (0,1) AND started_at>=? AND started_at<?)`)
				args = append(args, siteID, left, right)
			}
		}
		next := hours.Start
		for rows.Next() {
			var hour time.Time
			var visits, bounces, closed, duration int64
			var covered sql.NullInt64
			if err := rows.Scan(&hour, &visits, &covered, &bounces, &closed, &duration); err != nil {
				return err
			}
			if visits == 0 && !covered.Valid {
				continue // 将这个未核验的旧小时并入下一个空档探测。
			}
			gap(next, hour)
			next = hour.Add(time.Hour)
			if !covered.Valid || covered.Int64 != visits || bounces > visits || closed > visits || (closed == 0 && duration != 0) {
				card.incomplete = true
				continue
			}
			card.sessions += visits
			card.bounces += bounces
			card.closed += closed
			card.duration += duration
		}
		if err := rows.Err(); err != nil {
			return err
		}
		gap(next, hours.End)
	}
	if card.incomplete {
		return nil
	}
	day := dateAt(start, start.Location())
	nextDay := day.AddDate(0, 0, 1)
	if !start.Equal(day) || !end.Equal(nextDay) {
		// 部分日的访问次数也来自小时表。小时行和对应明细一起消失时，仍需用独立的本地日总数核对。
		full, edges := fullHours(day, nextDay)
		parts := []string{`(SELECT COALESCE(SUM(visits),0) FROM hourly_metrics WHERE site_id=? AND bucket_hour>=? AND bucket_hour<?)`}
		args = append(args, siteID, day.Format(dateLayout), siteID, full.Start, full.End)
		for _, edge := range edges {
			parts = append(parts, `(SELECT COUNT(*) FROM sessions FORCE INDEX (idx_session_entry_window)
				WHERE site_id=? AND report_entry_kind IN (0,1) AND started_at>=? AND started_at<?)`)
			args = append(args, siteID, edge.Start.UTC(), edge.End.UTC())
		}
		probes = append(probes, "NOT EXISTS(SELECT 1 FROM daily_metrics WHERE site_id=? AND bucket_date=? AND visits="+strings.Join(parts, "+")+")")
	}
	return s.reader().QueryRowContext(ctx, "SELECT "+strings.Join(probes, " OR "), args...).Scan(&card.incomplete)
}
