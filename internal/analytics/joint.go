package analytics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	errJointDimension = errors.New("joint_dimension_unavailable")
	errDetailCoverage = errors.New("detail_coverage_unavailable")
)

func unavailableReason(err error) string {
	for _, reason := range []error{errJointDimension, errDetailCoverage} {
		if errors.Is(err, reason) {
			return reason.Error()
		}
	}
	return ""
}

func (r *Report) markUnavailable(reason string, modules ...string) {
	if r.Unavailable == nil {
		r.Unavailable = make(map[string]string)
	}
	for _, module := range modules {
		r.Unavailable[module] = reason
	}
}

func (r *Report) rowsError(module string, err error) error {
	if reason := unavailableReason(err); reason != "" {
		r.markUnavailable(reason, module)
		if module == "rows" {
			r.Rows = []ReportRow{}
		}
		return nil
	}
	return err
}

// 将日期核对及其授权的访问记录放在同一快照中，也包括概况页中分别筛选的所有排行。
func (s *Store) resolveReport(ctx context.Context, f Filter, cards bool) (*Store, resolvedFilter, func(), error) {
	r, err := resolveFilter(f, time.Now().UTC())
	if err != nil {
		return nil, r, nil, err
	}
	filters, err := activeDimensionFilters(f)
	if err != nil {
		return nil, r, nil, err
	}
	if len(filters) == 0 || (!cards && r.StartAt.AddDate(0, 0, 1).Before(r.EndAt)) {
		return s, r, func() {}, nil
	}
	view, release, err := s.readSnapshot(ctx)
	return view, r, release, err
}

// 只有当保留日期的未筛选明细仍与聚合数据一致时，才能据此确认交集为空。每个请求内缓存此核验结果。
func (s *Store) requireDetail(ctx context.Context, r resolvedFilter, start, end time.Time) error {
	day := dateAt(start, r.Loc)
	next := day.AddDate(0, 0, 1)
	if end.After(next) {
		return errJointDimension
	}
	ok, checked := r.detailDays[day]
	if !checked {
		err := s.reader().QueryRowContext(ctx, `SELECT COALESCE(COUNT(*)=(SELECT pv FROM daily_metrics WHERE site_id=? AND bucket_date=?),0)
			AND COUNT(*)=COUNT(NULLIF(p.ip_hash,'')) AND COUNT(*)=COUNT(s.id) AND COUNT(*)=COUNT(v.first_valid_at)
			FROM page_views p LEFT JOIN sessions s ON s.id=p.session_id AND s.site_id=p.site_id AND s.is_robot=0
			LEFT JOIN visitor_first_seen v ON v.site_id=p.site_id AND v.visitor_key=p.visitor_key
			WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0`,
			r.SiteID, day.Format(dateLayout), r.SiteID, day.UTC(), next.UTC()).Scan(&ok)
		if err != nil {
			return err
		}
		if r.detailDays != nil {
			r.detailDays[day] = ok
		}
	}
	if !ok {
		return errDetailCoverage
	}
	return nil
}

const detailJoins = ` FROM page_views p JOIN sessions s ON s.site_id=p.site_id AND s.id=p.session_id
	JOIN visitor_first_seen v ON v.site_id=p.site_id AND v.visitor_key=p.visitor_key`

// 访问归因只分配给创建该会话的页面。开始时间检查也会排除入口页已过期的会话。
const detailEntry = `p.event_time=s.started_at AND (s.page_views=1 OR p.id=(SELECT MIN(fp.id) FROM page_views fp
	WHERE fp.site_id=p.site_id AND fp.session_id=p.session_id AND fp.event_time=s.started_at))`

const detailRegion = `COALESCE(NULLIF(CONCAT_WS(' / ',NULLIF(p.country,''),NULLIF(p.region,'')),''),'未知')`

func detailWhere(siteID int64, start, end time.Time, filters []dimensionFilter) (string, []any, error) {
	where := " WHERE p.site_id=? AND p.event_time>=? AND p.event_time<? AND p.is_robot=0"
	args := []any{siteID, start.UTC(), end.UTC()}
	for _, f := range filters {
		switch f.Dimension {
		case "source_type", "device", "browser", "os", "search_keyword":
			where += " AND p." + f.Dimension + "=BINARY ?"
		case "region":
			where += " AND " + detailRegion + "=BINARY ?"
		case "visitor_type":
			where += " AND CASE WHEN v.first_valid_at>=? AND v.first_valid_at<? THEN 'new' WHEN v.first_valid_at<? THEN 'old' END=?"
			args = append(args, start.UTC(), end.UTC(), start.UTC())
		default:
			return "", nil, errJointDimension
		}
		args = append(args, f.Value)
	}
	return where, args, nil
}

func (s *Store) jointSummary(ctx context.Context, r resolvedFilter, start, end time.Time, filters []dimensionFilter) (Summary, error) {
	if err := s.requireDetail(ctx, r, start, end); err != nil {
		return Summary{}, err
	}
	from, until := sqlTimeBound(start), sqlTimeBound(end)
	where, args, err := detailWhere(r.SiteID, from, until, filters)
	if err != nil {
		return Summary{}, err
	}
	query := `SELECT COUNT(*),COUNT(DISTINCT p.visitor_key),COUNT(DISTINCT NULLIF(p.ip_hash,'')),
		COUNT(IF(` + detailEntry + `,1,NULL)),
		COUNT(DISTINCT IF(v.first_valid_at>=? AND v.first_valid_at<?,p.visitor_key,NULL)),
		COUNT(DISTINCT IF(v.first_valid_at<?,p.visitor_key,NULL))` + detailJoins + where
	out := Summary{Coverage: &Coverage{Start: start, End: end, State: "complete", Accuracy: "exact"}}
	err = s.reader().QueryRowContext(ctx, query, append([]any{from, until, from}, args...)...).
		Scan(&out.PV, &out.UV, &out.IP, &out.Visits, &out.NewVisitors, &out.OldVisitors)
	out.Sessions = out.Visits
	return out, err
}

func detailDimension(name string) (string, error) {
	switch name {
	case "device", "os", "browser", "isp", "language", "city", "search_keyword", "search_engine", "source_type":
		return "p." + name, nil
	case "resolution":
		return "p.screen", nil
	case "region":
		return detailRegion, nil
	case "host", "source_domain":
		col, origin := "p.host", "p.path"
		if name == "source_domain" {
			col, origin = "p.source_domain", "p.referrer"
		}
		return fmt.Sprintf(`CASE WHEN %s='' OR LOCATE('://',%s)>0 OR LOCATE('://',%s)=0 THEN %s
			ELSE CONCAT(SUBSTRING_INDEX(%s,'://',1),'://',%s) END`, col, col, origin, col, origin, col), nil
	case "page":
		return "SUBSTRING_INDEX(SUBSTRING_INDEX(p.path,'?',1),'#',1)", nil
	case "source_path":
		return "SUBSTRING_INDEX(SUBSTRING_INDEX(p.source_path,'?',1),'#',1)", nil
	default:
		return "", errJointDimension
	}
}

func (s *Store) jointRows(ctx context.Context, r resolvedFilter, filters []dimensionFilter, dimensions []string, order string, limit, offset int) ([]ReportRow, error) {
	if err := s.requireDetail(ctx, r, r.StartAt, r.EndAt); err != nil {
		return nil, err
	}
	query, args, err := jointDimensionQuery(r, filters, dimensions)
	if err != nil {
		return nil, err
	}
	query += " ORDER BY " + order + " LIMIT ? OFFSET ?"
	rows, err := s.reader().QueryContext(ctx, query, append(args, limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("query joint dimension: %w", err)
	}
	defer rows.Close()
	out := make([]ReportRow, 0)
	for rows.Next() {
		row := ReportRow{Accuracy: "exact"}
		if err := rows.Scan(&row.Dimension, &row.Key, &row.Label, &row.PV, &row.UV, &row.IP, &row.Visits); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func jointDimensionQuery(r resolvedFilter, filters []dimensionFilter, dimensions []string) (string, []any, error) {
	where, args, err := detailWhere(r.SiteID, r.StartAt, r.EndAt, filters)
	if err != nil {
		return "", nil, err
	}
	var names, keys []string
	var dims []any
	for _, dim := range dimensions {
		key, err := detailDimension(dim)
		if err != nil {
			return "", nil, err
		}
		names = append(names, "SELECT ? AS dimension")
		keys = append(keys, "WHEN '"+dim+"' THEN "+key)
		dims = append(dims, dim)
	}
	query := `SELECT dimension,dimension_key,COALESCE(MAX(NULLIF(title,'')),dimension_key) label,
		COUNT(*) pv,COUNT(DISTINCT visitor_key) uv,COUNT(DISTINCT NULLIF(ip_hash,'')) ip,COUNT(IF(entry_hit,1,NULL)) visits
		FROM (SELECT dimension,BINARY CASE dimension ` + strings.Join(keys, " ") + ` END AS dimension_key,
		IF(dimension='page',p.title,'') title,p.visitor_key,p.ip_hash,(` + detailEntry + `) entry_hit` +
		detailJoins + " CROSS JOIN (" + strings.Join(names, " UNION ALL ") + ") dims" + where + `) hits
		WHERE dimension_key<>'' GROUP BY dimension,dimension_key`
	return query, append(dims, args...), nil
}
