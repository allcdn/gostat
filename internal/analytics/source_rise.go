package analytics

import (
	"context"
	"fmt"
)

// 先比较全部来源，再在数据库中分页，避免按各周期的前若干名截断来源。
func (s *Store) sourceRiseRows(ctx context.Context, filter Filter, current, previous resolvedFilter, metric string) ([]ReportRow, int64, error) {
	limit, offset, err := normalizePagination(filter)
	if err != nil {
		return nil, 0, err
	}
	filters, err := activeDimensionFilters(filter)
	if err != nil {
		return nil, 0, err
	}
	currentQuery, args, err := s.sourceRiseRangeQuery(ctx, current, filters)
	if err != nil {
		return nil, 0, err
	}
	previousQuery, previousArgs, err := s.sourceRiseRangeQuery(ctx, previous, filters)
	if err != nil {
		return nil, 0, err
	}
	query := `WITH periods AS (
		SELECT 1 current_period,q.* FROM (` + currentQuery + `) q
		UNION ALL SELECT 0 current_period,q.* FROM (` + previousQuery + `) q
	), totals AS (
		SELECT dimension_key,MAX(label) label,MIN(accurate) accurate,
		SUM(IF(current_period=1,pv,0)) pv,SUM(IF(current_period=1,uv,0)) uv,
		SUM(IF(current_period=1,ip,0)) ip,SUM(IF(current_period=1,visits,0)) visits,
		SUM(IF(current_period=0,uv,0)) compare_uv,SUM(IF(current_period=0,ip,0)) compare_ip,
		SUM(IF(current_period=0,visits,0)) compare_visits
		FROM periods GROUP BY dimension_key
	), scored AS (
		SELECT totals.*,CASE WHEN compare_` + metric + `=0 THEN IF(` + metric + `=0,0,100)
		ELSE ROUND(100*(CAST(` + metric + ` AS DECIMAL(30,0))-CAST(compare_` + metric + ` AS DECIMAL(30,0)))/compare_` + metric + `,2) END change_pct
		FROM totals WHERE ` + metric + `+compare_` + metric + `>=5
	), ranked AS (
		SELECT scored.*,ROW_NUMBER() OVER (ORDER BY change_pct DESC,` + metric + ` DESC,dimension_key ASC) position,
		COUNT(*) OVER () total_rows FROM scored
	)
	SELECT dimension_key,label,pv,uv,ip,visits,compare_uv,compare_ip,compare_visits,change_pct,accurate,position,total_rows
	FROM ranked WHERE position=1 OR (position>? AND position<=?) ORDER BY position`
	args = append(args, previousArgs...)
	args = append(args, offset, offset+limit)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("compare source dimensions: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0, limit)
	var total int64
	for rows.Next() {
		row := ReportRow{Dimension: "source_domain", Accuracy: "estimated"}
		var accurate bool
		var position int
		if err := rows.Scan(&row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits,
			&row.CompareUV, &row.CompareIP, &row.CompareVisits, &row.ChangePct, &accurate, &position, &total); err != nil {
			return nil, 0, err
		}
		// 首页哨兵同时返回总数，越界页也能保留准确的分页信息。
		if position <= offset {
			continue
		}
		if accurate {
			row.Accuracy = "exact"
		}
		row.Rank = position
		out = append(out, row)
	}
	s.formatPathRows(out)
	return out, total, rows.Err()
}

func (s *Store) sourceRiseRangeQuery(ctx context.Context, r resolvedFilter, filters []dimensionFilter) (string, []any, error) {
	dimensions := []string{"source_domain"}
	if s.hllOnly {
		where := "site_id=? AND bucket_date>=? AND bucket_date<? AND dimension='source_domain'"
		args := []any{r.SiteID, r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout)}
		for _, filter := range filters {
			where += " AND dimension_hash=UNHEX(SHA2(?,256))"
			args = append(args, filter.Value)
		}
		return `SELECT 'source_domain' dimension,dimension_key,MAX(label) label,SUM(pv) pv,MAX(uv) uv,MAX(ip) ip,SUM(visits) visits,0 accurate
			FROM dimension_daily WHERE ` + where + ` GROUP BY dimension_key`, args, nil
	}
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, r, r.StartAt, r.EndAt); err != nil {
			return "", nil, err
		}
		query, args, err := jointDimensionQuery(r, filters, dimensions)
		return "SELECT q.*,1 accurate FROM (" + query + ") q", args, err
	}
	applied, err := s.identityCutover(ctx)
	if err != nil {
		return "", nil, err
	}
	multi := r.StartAt.AddDate(0, 0, 1).Before(r.EndAt)
	query, args, err := s.buildRankQuery(ctx, r, dimensions, nil, "", "", 0, 0, multi && applied.Valid)
	if err != nil {
		return "", nil, err
	}
	exact := applied.Valid && !r.StartAt.Before(applied.Time)
	query = `SELECT q.dimension,q.dimension_key,q.label,q.pv,q.uv,q.ip,q.visits,
		(? AND (? OR q.reconciled)) accurate FROM (` + query + `) q`
	return query, append([]any{exact, !multi}, args...), nil
}
