package analytics

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	maxSearchDetailDays = 30
	maxDetailEngines    = 64
)

type searchGap struct {
	date time.Time
	pv   int64
}

type searchCoverage struct {
	pv      int64
	clean   []string
	gaps    []searchGap
	surplus bool
}

func (s *Store) searchCoverage(ctx context.Context, r resolvedFilter) (searchCoverage, error) {
	rows, err := s.reader().QueryContext(ctx, requestedDates+`
		SELECT dates.dt,COALESCE(d.pv,0),COALESCE((SELECT SUM(e.pv) FROM dimension_daily e
			WHERE e.site_id=? AND e.bucket_date=dates.dt AND e.dimension='search_engine'),0)
		FROM dates LEFT JOIN dimension_daily d ON d.site_id=? AND d.bucket_date=dates.dt
			AND d.dimension='source_type' AND d.dimension_hash=UNHEX(SHA2('search',256))`,
		r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout), r.SiteID, r.SiteID)
	if err != nil {
		return searchCoverage{}, err
	}
	defer rows.Close()
	var c searchCoverage
	for rows.Next() {
		var date time.Time
		var pv, engines int64
		if err := rows.Scan(&date, &pv, &engines); err != nil {
			return c, err
		}
		c.pv += pv
		switch {
		case pv > engines:
			c.gaps = append(c.gaps, searchGap{date, pv})
		case engines > pv:
			c.surplus = true
		case pv > 0:
			c.clean = append(c.clean, date.Format(dateLayout))
		}
	}
	return c, rows.Err()
}

func (s *Store) searchEngineRows(ctx context.Context, filter Filter, r resolvedFilter, report *Report) ([]ReportRow, error) {
	// 核对与回退使用同一快照，避免清理和采集在两次读取之间改变覆盖范围。
	view, release, err := s.readSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	s = view
	c, err := s.searchCoverage(ctx, r)
	if err != nil {
		return nil, fmt.Errorf("load search engine aggregate coverage: %w", err)
	}
	if len(c.gaps) > 0 {
		if r.EndAt.After(r.StartAt.AddDate(0, 0, maxSearchDetailDays)) {
			report.Warnings = append(report.Warnings, "部分日期缺少搜索引擎汇总。本页仅展示已完成汇总的数据，可缩短至 30 天以内查询仍在保存期内的明细。")
		} else {
			rows, pv, err := s.recoverEngineRows(ctx, filter, r, report.Summary, c)
			if err != nil {
				return nil, err
			}
			if pv == c.pv {
				return rows, nil
			}
			report.Warnings = append(report.Warnings, "部分日期的搜索明细已缺失。本页仅展示已完成汇总的数据。")
		}
	}
	rows, _, err := s.dimensionRows(ctx, ReportEngine, filter, r, report.Summary, []string{"search_engine"}, "visits")
	for i := range rows {
		rows[i].Key = rows[i].Label
	}
	return rows, err
}

func (s *Store) recoverEngineRows(ctx context.Context, filter Filter, r resolvedFilter, total Summary, c searchCoverage) ([]ReportRow, int64, error) {
	// 缺口太多时单次区间读取更合适；某天的盈余不能用来抵消另一天的缺口。
	if !c.surplus && len(c.clean) > 0 && len(c.gaps) <= 4 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(c.clean)), ",")
		args := []any{r.SiteID}
		for _, day := range c.clean {
			args = append(args, day)
		}
		good := `SELECT d.site_id,d.bucket_date,d.label,d.dimension_hash hash,d.pv,d.uv,d.ip,d.visits
			FROM dimension_daily d WHERE d.site_id=? AND d.bucket_date IN (` + marks + `) AND d.dimension='search_engine'`
		const member = ` FROM dimension_identity_days i FORCE INDEX (PRIMARY) WHERE i.site_id=g.site_id AND i.bucket_date=g.bucket_date
			AND i.dimension='search_engine' AND i.dimension_hash=g.hash`
		var covered bool
		err := s.reader().QueryRowContext(ctx, "WITH good AS ("+good+`) SELECT NOT EXISTS(SELECT 1 FROM good g
			WHERE g.uv=0 OR g.ip=0 OR g.uv<>(SELECT COUNT(*)`+member+` AND i.kind='v')
			OR g.ip<>(SELECT COUNT(*)`+member+` AND i.kind='i'))`, args...).Scan(&covered)
		if err != nil {
			return nil, 0, fmt.Errorf("check search engine identity coverage: %w", err)
		}
		if covered {
			return s.mixedEngineRows(ctx, filter, r, total, good, args, c.gaps)
		}
	}
	return s.rawSearchEngineRows(ctx, filter, r, total)
}

// PV 和访问次数可相加，UV 和 IP 必须跨日去重。完整日读取成员，缺口日按站点时区读取真实明细。
func (s *Store) mixedEngineRows(ctx context.Context, filter Filter, r resolvedFilter, total Summary, good string, args []any, gaps []searchGap) ([]ReportRow, int64, error) {
	facts := `SELECT label,pv,visits,NULL visitor,NULL ip_key,1 complete,1 verified FROM good
		UNION ALL SELECT g.label,0,0,
			IF(i.kind='v',CONVERT(i.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci,NULL),
			IF(i.kind='i',CONVERT(i.identity_key USING utf8mb4) COLLATE utf8mb4_unicode_ci,NULL),1,1
		FROM good g STRAIGHT_JOIN dimension_identity_days i FORCE INDEX (PRIMARY) ON i.site_id=g.site_id AND i.bucket_date=g.bucket_date
			AND i.dimension='search_engine' AND i.dimension_hash=g.hash AND i.kind IN ('v','i')`
	for _, gap := range gaps {
		start, end := civilDate(gap.date, r.Loc), civilDate(gap.date.AddDate(0, 0, 1), r.Loc)
		if start.Hour() != 0 || end.Hour() != 0 || start.Format(dateLayout) != gap.date.Format(dateLayout) {
			return s.rawSearchEngineRows(ctx, filter, r, total)
		}
		facts += ` UNION ALL SELECT p.search_engine,1,IF(` + detailEntry + `,1,0),p.visitor_key,NULLIF(p.ip_hash,''),
			p.ip_hash<>'' AND s.id IS NOT NULL,COUNT(*) OVER ()=?
			FROM page_views p FORCE INDEX (idx_page_views_site_time) LEFT JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
			WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0 AND p.source_type='search' AND p.search_engine<>''`
		args = append(args, gap.pv, r.SiteID, start.UTC(), end.UTC())
	}
	query := "WITH good AS (" + good + "), facts AS (" + facts + `), engines AS (
		SELECT 'search_engine' dimension,label dimension_key,label,SUM(pv) pv,COUNT(DISTINCT visitor) uv,
			COUNT(DISTINCT ip_key) ip,SUM(visits) visits,MIN(complete) complete,MIN(verified) verified
		FROM facts GROUP BY label)`
	return s.enginePage(ctx, filter, total, query, args)
}

// 按复合索引的前两列分组，跳过重复引擎。用实际名称补齐等值前缀，
// 明细查询才能同时按引擎和时间定位，不必读取整个保留期的搜索记录。
func (s *Store) detailEngineNames(ctx context.Context, siteID int64) ([]string, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT search_engine FROM page_views FORCE INDEX (idx_page_views_site_search_engine)
		WHERE site_id=? AND search_engine<>'' GROUP BY site_id,search_engine LIMIT ?`, siteID, maxDetailEngines+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *Store) rawSearchEngineRows(ctx context.Context, filter Filter, resolved resolvedFilter, total Summary) ([]ReportRow, int64, error) {
	names, err := s.detailEngineNames(ctx, resolved.SiteID)
	if err != nil {
		return nil, 0, fmt.Errorf("load search engine index keys: %w", err)
	}
	args := []any{resolved.SiteID, resolved.StartAt.UTC(), resolved.EndAt.UTC()}
	// 历史名称过多时改走站点时间索引，不能截断结果。
	index, engines := "idx_page_views_site_time", "p.search_engine<>''"
	if len(names) == 0 {
		engines = "0=1"
	} else if len(names) <= maxDetailEngines {
		index = "idx_page_views_site_search_engine"
		engines = "p.search_engine IN (" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
		for _, name := range names {
			args = append(args, name)
		}
	}
	query := `WITH engines AS (SELECT 'search_engine' dimension,p.search_engine dimension_key,p.search_engine label,
		COUNT(*) pv,COUNT(DISTINCT p.visitor_key) uv,COUNT(DISTINCT NULLIF(p.ip_hash,'')) ip,
		COUNT(IF(` + detailEntry + `,1,NULL)) visits,
		COUNT(*)=COUNT(NULLIF(p.ip_hash,'')) AND COUNT(*)=COUNT(s.id) complete,1 verified
		FROM page_views p FORCE INDEX (` + index + `) LEFT JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
		WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0 AND p.source_type='search' AND ` + engines +
		` GROUP BY p.search_engine)`
	return s.enginePage(ctx, filter, total, query, args)
}

// 越界页仍要核对所有输入。任一非空缺口日对不上时，不能把跨日盈亏相抵后的总数当作覆盖。
func (s *Store) enginePage(ctx context.Context, filter Filter, total Summary, query string, args []any) ([]ReportRow, int64, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, 0, err
	}
	column, direction, err := normalizeSort(filter, dimensionSortColumns, "visits")
	if err != nil {
		return nil, 0, err
	}
	query += `, ranked AS (
			SELECT engines.*,IF(MIN(verified) OVER ()=1,SUM(pv) OVER (),0) detail_pv,
				ROW_NUMBER() OVER (ORDER BY ` + column + " " + direction + `,dimension_key ASC) position FROM engines)
		SELECT dimension,dimension_key,label,pv,uv,ip,visits,complete,detail_pv,position FROM ranked
		WHERE position=1 OR (position>? AND position<=?) ORDER BY position`
	rows, err := s.reader().QueryContext(ctx, query, append(args, offset, offset+limit)...)
	if err != nil {
		return nil, 0, fmt.Errorf("load raw search engine rows: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	var detailPV int64
	for rows.Next() {
		var row ReportRow
		var complete bool
		var position int
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits, &complete, &detailPV, &position); err != nil {
			return nil, 0, fmt.Errorf("scan raw search engine rows: %w", err)
		}
		if position <= offset {
			continue
		}
		row.Accuracy = "estimated"
		if complete {
			row.Accuracy = "exact"
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	s.applyRowShares(out, total, filter.Metric)
	return out, detailPV, nil
}
