package analytics

import (
	"context"
	"fmt"
	"strings"
)

type overviewRanking struct {
	name, dimension, metric string
	rows                    *[]ReportRow
}

func (s *Store) fillOverviewRankings(ctx context.Context, report *Report, r resolvedFilter, filtered bool) error {
	filter := r.Filter
	filter.Page, filter.PageSize = 1, 10
	filter.Sort, filter.Order = "", "desc"
	o := report.Overview
	full := &OverviewRankings{}
	tables := []overviewRanking{
		{"top_sources", "source_domain", "visits", &full.TopSources},
		{"top_keywords", "search_keyword", "visits", &full.TopKeywords},
		{"top_pages", "page", "pv", &full.TopPages},
		{"top_isp", "isp", "pv", &full.TopISP},
		{"top_language", "language", "pv", &full.TopLanguage},
		{"top_resolution", "resolution", "pv", &full.TopResolution},
	}
	load := func(name, dimension, metric string) ([]ReportRow, error) {
		filter.Metric = metric
		rows, _, err := s.dimensionRows(ctx, dimension, filter, r, report.Summary, []string{dimension}, metric)
		if rows == nil {
			rows = []ReportRow{}
		}
		return rows, report.rowsError("overview."+name, err)
	}
	var err error
	o.Regions, err = load("regions", "region", "pv")
	if err != nil {
		return err
	}
	var daily map[string][]ReportRow
	if filter.Dashboard {
		o.Rankings = make(map[string][]OverviewRankRow, len(tables))
		if !filtered {
			daily, err = s.overviewDailyRanks(ctx, r, tables, filter.PageSize)
			if err != nil {
				return err
			}
		}
	}
	for _, table := range tables {
		rows := daily[table.dimension]
		if daily != nil {
			s.formatPathRows(rows)
			s.applyRowShares(rows, report.Summary, table.metric)
		} else {
			rows, err = load(table.name, table.dimension, table.metric)
			if err != nil {
				return err
			}
		}
		if filter.Dashboard {
			projected := make([]OverviewRankRow, len(rows))
			for i, row := range rows {
				projected[i] = OverviewRankRow{Key: row.Key, Label: row.Label, PV: row.PV, Visits: row.Visits, Share: row.Share}
			}
			o.Rankings[table.name] = projected
		} else {
			*table.rows = rows
		}
	}
	if filter.Dashboard {
		return nil
	}
	o.OverviewRankings = full
	filter.Metric = "visits"
	full.TopLanding, err = s.landingRows(ctx, filter, r)
	if err := report.rowsError("overview.top_landing", err); err != nil {
		return err
	}
	if full.TopLanding == nil {
		full.TopLanding = []ReportRow{}
	}
	if reason := report.Unavailable["overview.top_pages"]; reason != "" {
		report.markUnavailable(reason, "rows")
	}
	report.Rows = full.TopPages
	return nil
}

// 每个维度先在日聚合中独立取前十，最终排序只处理入榜记录。指标列来自固定的概况表定义。
func (s *Store) overviewDailyRanks(ctx context.Context, r resolvedFilter, tables []overviewRanking, limit int) (map[string][]ReportRow, error) {
	from, until := r.StartAt.Format(dateLayout), r.EndAt.Format(dateLayout)
	parts := make([]string, 0, len(tables))
	args := make([]any, 0, len(tables)*5)
	for _, t := range tables {
		parts = append(parts, `(SELECT dimension,dimension_key,MAX(label) label,SUM(pv) pv,SUM(visits) visits,
			SUM(`+t.metric+`) score FROM dimension_daily WHERE site_id=? AND dimension=? AND bucket_date>=? AND bucket_date<?
			GROUP BY dimension,dimension_hash,dimension_key ORDER BY score DESC,dimension_key ASC LIMIT ?)`)
		args = append(args, r.SiteID, t.dimension, from, until, limit)
	}
	query := "SELECT dimension,dimension_key,label,pv,visits FROM (" + strings.Join(parts, " UNION ALL ") + ") ranks ORDER BY dimension,score DESC,dimension_key ASC"
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load overview rankings: %w", err)
	}
	defer rows.Close()
	out := make(map[string][]ReportRow, len(tables))
	for rows.Next() {
		var row ReportRow
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.Visits); err != nil {
			return nil, err
		}
		out[row.Dimension] = append(out[row.Dimension], row)
	}
	return out, rows.Err()
}
