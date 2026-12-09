package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/net/publicsuffix"
	"gostat/internal/domain"
)

const maxDomainHostKeys = 5000

// 旧键可能是完整 URL、带端口的主机，或写入时遗漏方括号的 IPv6 URL。
func domainHost(raw string) (host, scheme string) {
	value := strings.TrimSpace(raw)
	authority := value
	scheme = "https"
	if prefix, rest, ok := strings.Cut(value, "://"); ok {
		switch strings.ToLower(prefix) {
		case "http", "https":
			scheme = strings.ToLower(prefix)
			authority = rest
		default:
			if !strings.ContainsAny(prefix, "/?#") {
				return "", ""
			}
		}
	}
	authority = strings.TrimPrefix(authority, "//")
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if ip, err := netip.ParseAddr(authority); err == nil && ip.Zone() == "" {
		return ip.Unmap().String(), scheme
	}
	host = domain.CanonicalHost(authority)
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return ip.Unmap().String(), scheme
	}
	if !isDomainHostname(host) {
		return "", ""
	}
	return host, scheme
}

func isDomainHostname(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, ch := range label {
			if ch != '-' && ch != '_' && !unicode.IsLetter(ch) && !unicode.IsDigit(ch) && !unicode.IsMark(ch) {
				return false
			}
		}
	}
	return true
}

func registrableDomain(host string) string {
	if _, err := netip.ParseAddr(host); err == nil || !strings.Contains(host, ".") {
		return host
	}
	root, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return root
}

func normalizeDomainRoot(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	addr := value
	if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
		addr = addr[1 : len(addr)-1]
	}
	if ip, err := netip.ParseAddr(addr); err == nil && ip.Zone() == "" {
		return ip.Unmap().String(), nil
	}
	host := strings.TrimSuffix(strings.ToLower(value), ".")
	if !isDomainHostname(host) {
		return "", fmt.Errorf("%w: root_domain must be a hostname", ErrInvalidFilter)
	}
	return registrableDomain(host), nil
}

func domainURL(scheme, host string) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u := url.URL{Scheme: scheme, Host: host}
	return u.String()
}

type domainGroup struct {
	DomainRoot
	scheme string
}

func (g *domainGroup) row(metric string, denominator int64) ReportRow {
	key := domainURL(g.scheme, g.Key)
	return ReportRow{Dimension: "host", Host: g.Key, Key: key, Label: key,
		PV: g.PV, UV: g.UV, IP: g.IP, Visits: g.Visits, Share: share(domainRootMetric(g.DomainRoot, metric), denominator),
		Accuracy: g.Accuracy, UVAccuracy: g.UVAccuracy, IPAccuracy: g.IPAccuracy}
}

type domainKeyGroup struct {
	Hash string `json:"hash"`
	Host string `json:"host"`
	Root string `json:"root"`
}

type domainTree struct {
	keys         []domainKeyGroup
	roots, hosts map[string]*domainGroup
	truncated    bool
}

func addDomainCounts(groups map[string]*domainGroup, key, scheme string, pv, uv, ip, visits int64) *domainGroup {
	g := groups[key]
	if g == nil {
		g = &domainGroup{DomainRoot: DomainRoot{Key: key, Label: key, Accuracy: "estimated", UVAccuracy: "estimated", IPAccuracy: "estimated"}, scheme: scheme}
		groups[key] = g
	}
	if scheme == "https" {
		g.scheme = scheme
	}
	g.PV += pv
	g.UV += uv
	g.IP += ip
	g.Visits += visits
	return g
}

func (s *Store) loadDomainTree(ctx context.Context, r resolvedFilter, filters []dimensionFilter) (domainTree, error) {
	tree := domainTree{roots: make(map[string]*domainGroup), hosts: make(map[string]*domainGroup)}
	query := `SELECT HEX(d.dimension_hash),MAX(d.dimension_key) raw_key,SUM(d.pv) pv,SUM(d.uv),SUM(d.ip),SUM(d.visits)
		FROM dimension_daily d WHERE d.site_id=? AND d.dimension='host' AND d.bucket_date>=? AND d.bucket_date<?
		GROUP BY d.dimension_hash`
	from, until := localDayBounds(r.StartAt, r.EndAt)
	args := []any{r.SiteID, from, until}
	if len(filters) > 0 {
		if err := s.requireDetail(ctx, r, r.StartAt, r.EndAt); err != nil {
			return tree, err
		}
		joint, jointArgs, err := jointDimensionQuery(r, filters, []string{"host"})
		if err != nil {
			return tree, err
		}
		query = `SELECT SHA2(dimension_key,256),dimension_key raw_key,pv,uv,ip,visits FROM (` + joint + `) h`
		args = jointArgs
	}
	rows, err := s.reader().QueryContext(ctx, query+" ORDER BY pv DESC,raw_key ASC LIMIT ?", append(args, maxDomainHostKeys+1)...)
	if err != nil {
		return tree, fmt.Errorf("load domain host keys: %w", err)
	}
	defer rows.Close()
	for n := 0; rows.Next(); n++ {
		if n == maxDomainHostKeys {
			tree.truncated = true
			break
		}
		var hash, raw string
		var pv, uv, ip, visits int64
		if err := rows.Scan(&hash, &raw, &pv, &uv, &ip, &visits); err != nil {
			return tree, err
		}
		host, scheme := domainHost(raw)
		if host == "" {
			continue
		}
		root := registrableDomain(host)
		g := addDomainCounts(tree.roots, root, "https", pv, uv, ip, visits)
		if tree.hosts[host] == nil {
			g.Domains++
		}
		addDomainCounts(tree.hosts, host, scheme, pv, uv, ip, visits)
		tree.keys = append(tree.keys, domainKeyGroup{Hash: hash, Host: host, Root: root})
	}
	return tree, rows.Err()
}

// 有界映射传给 MariaDB。只返回分组计数，访客/IP 身份始终留在数据库内。
const domainKeyTable = `JSON_TABLE(?, '$[*]' COLUMNS (
	hash_hex CHAR(64) PATH '$.hash', root_id VARCHAR(253) PATH '$.root', host_id VARCHAR(253) PATH '$.host')) k`

// DISTINCT 使映射物化为以二进制哈希查找的派生表。直接 JOIN JSON_TABLE 会随候选数重复比对全部键。
const domainKeyMap = `(SELECT DISTINCT UNHEX(k.hash_hex) dimension_hash,BINARY k.root_id root_id,BINARY k.host_id host_id
	FROM ` + domainKeyTable + `) m`

func domainMemberQuery(r resolvedFilter, filters []dimensionFilter, mapping []byte, kind string) (string, []any, error) {
	// 逐存储键、日期和种类核对覆盖，缺失与多余的成员不能在汇总时抵消。
	const dayFacts = `WITH host_days AS (
		SELECT m.root_id,m.host_id,d.bucket_date,d.dimension_hash,d.uv,d.ip
		FROM dimension_daily d STRAIGHT_JOIN ` + domainKeyMap + ` ON d.dimension_hash=m.dimension_hash
		WHERE d.site_id=? AND d.dimension='host' AND d.bucket_date>=? AND d.bucket_date<?), members AS (
		SELECT h.root_id,h.host_id,i.kind,i.identity_key,
			COUNT(*) OVER (PARTITION BY h.bucket_date,h.dimension_hash,i.kind) day_members,
			IF(i.kind='v',h.uv,h.ip) expected
		FROM host_days h STRAIGHT_JOIN dimension_identity_days i FORCE INDEX (PRIMARY)
		ON i.site_id=? AND i.bucket_date=h.bucket_date AND i.dimension='host' AND i.dimension_hash=h.dimension_hash`
	from, until := localDayBounds(r.StartAt, r.EndAt)
	query := dayFacts
	args := []any{mapping, r.SiteID, from, until, r.SiteID}
	kindColumn := "i.kind"
	if len(filters) > 0 {
		hostExpr, err := detailDimension("host")
		if err != nil {
			return "", nil, err
		}
		where, whereArgs, err := detailWhere(r.SiteID, r.StartAt, r.EndAt, filters)
		if err != nil {
			return "", nil, err
		}
		query = `WITH members AS (SELECT m.root_id,m.host_id,t.kind,
			IF(t.kind='v',p.visitor_key,NULLIF(p.ip_hash,'')) identity_key,1 day_members,1 expected` +
			detailJoins + " STRAIGHT_JOIN " + domainKeyMap + " ON m.dimension_hash=UNHEX(SHA2(" + hostExpr + ",256))" +
			" CROSS JOIN (SELECT 'v' kind UNION ALL SELECT 'i') t" + where
		args = append([]any{mapping}, whereArgs...)
		kindColumn = "t.kind"
	}
	if kind != "" {
		query += " AND " + kindColumn + "=?"
		args = append(args, kind)
	}
	// 同时按主域名和主机名分组，两个层级独立去重。
	query += `) SELECT level,IF(level=0,root_id,host_id) group_id,kind,COUNT(DISTINCT identity_key),COUNT(identity_key),MIN(day_members=expected)
		FROM members CROSS JOIN (SELECT 0 level UNION ALL SELECT 1) levels
		WHERE IF(level=0,root_id,host_id)<>'' GROUP BY level,group_id,kind ORDER BY NULL`
	return query, args, nil
}

func (s *Store) reconcileDomainGroups(ctx context.Context, r resolvedFilter, tree domainTree, filters []dimensionFilter, roots, hosts map[string]*domainGroup, kind string) error {
	keys := make([]domainKeyGroup, 0, len(tree.keys))
	for _, k := range tree.keys {
		if roots[k.Root] == nil {
			k.Root = ""
		}
		if hosts[k.Host] == nil {
			k.Host = ""
		}
		if k.Host != "" || k.Root != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	mapping, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	query, args, err := domainMemberQuery(r, filters, mapping, kind)
	if err != nil {
		return err
	}
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("reconcile domain members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var level int
		var key, memberKind string
		var unique, members int64
		var complete bool
		if err := rows.Scan(&level, &key, &memberKind, &unique, &members, &complete); err != nil {
			return err
		}
		g := roots[key]
		if level == 1 {
			g = hosts[key]
		}
		// 通过 requireDetail 的单日筛选直接读取完整明细；重访次数无需与去重日计数相等。
		switch memberKind {
		case "v":
			if len(filters) > 0 || (complete && members == g.UV) {
				g.UV, g.UVAccuracy = unique, "exact"
			}
		case "i":
			if len(filters) > 0 || (complete && members == g.IP) {
				g.IP, g.IPAccuracy = unique, "exact"
			}
		}
		if g.UVAccuracy == "exact" && g.IPAccuracy == "exact" {
			g.Accuracy = "exact"
		}
	}
	return rows.Err()
}

func domainRootMetric(root DomainRoot, metric string) int64 {
	switch metric {
	case "uv":
		return root.UV
	case "ip":
		return root.IP
	case "visits":
		return root.Visits
	default:
		return root.PV
	}
}

func domainPage(groups map[string]*domainGroup, column, direction string, offset, limit int) []*domainGroup {
	list := make([]*domainGroup, 0, len(groups))
	for _, group := range groups {
		list = append(list, group)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if column == "dimension_key" || column == "label" {
			if direction == "asc" {
				return a.Key < b.Key
			}
			return a.Key > b.Key
		}
		x, y := domainRootMetric(a.DomainRoot, column), domainRootMetric(b.DomainRoot, column)
		if x == y {
			return a.Key < b.Key
		}
		if direction == "asc" {
			return x < y
		}
		return x > y
	})
	return list[min(offset, len(list)):min(offset+limit, len(list))]
}

func (s *Store) fillDomainTree(ctx context.Context, report *Report, r resolvedFilter) error {
	rootPaging := r.Filter
	rootPaging.Page = r.RootPage
	limit, rootOffset, err := normalizePagination(rootPaging)
	if err != nil {
		return err
	}
	_, offset, err := normalizePagination(r.Filter)
	if err != nil {
		return err
	}
	column, direction, err := normalizeSort(r.Filter, dimensionSortColumns, "pv")
	if err != nil {
		return err
	}
	filters, err := activeDimensionFilters(r.Filter)
	if err != nil {
		return err
	}
	report.DomainRootPage = max(1, r.RootPage)
	tree, err := s.loadDomainTree(ctx, r, filters)
	if err != nil {
		return report.rowsError("rows", err)
	}
	report.DomainRootsTotal = int64(len(tree.roots))
	report.DomainRootsTruncated = tree.truncated
	if tree.truncated {
		report.Warnings = append(report.Warnings, fmt.Sprintf("当前范围超过 %d 个原始主机统计键。仅保留按 PV 降序、同值按原始键升序的前 %d 个键；域名数、排名、汇总及展开明细均限于此范围。", maxDomainHostKeys, maxDomainHostKeys))
	}
	selected := tree.roots[r.RootDomain]
	children := make(map[string]*domainGroup)
	if selected != nil {
		for _, k := range tree.keys {
			if k.Root == selected.Key {
				children[k.Host] = tree.hosts[k.Host]
			}
		}
	}
	// PV/访问次数可直接排序。按 UV/IP 排序先核对所有候选的排序指标，另一项只核对展示组。
	sortKind := map[string]string{"uv": "v", "ip": "i"}[column]
	canReconcile := !s.hllOnly || len(filters) > 0
	if canReconcile && sortKind != "" {
		if err := s.reconcileDomainGroups(ctx, r, tree, filters, tree.roots, children, sortKind); err != nil {
			return err
		}
	}
	roots := domainPage(tree.roots, column, direction, rootOffset, limit)
	rows := domainPage(children, column, direction, offset, limit)
	if canReconcile {
		rootKeys, hostKeys := make(map[string]*domainGroup), make(map[string]*domainGroup)
		for _, g := range roots {
			rootKeys[g.Key] = g
		}
		for _, g := range rows {
			hostKeys[g.Key] = g
		}
		if selected != nil {
			rootKeys[selected.Key] = selected
			hostKeys[selected.Key] = children[selected.Key]
		}
		otherKind := map[string]string{"v": "i", "i": "v"}[sortKind]
		if err := s.reconcileDomainGroups(ctx, r, tree, filters, rootKeys, hostKeys, otherKind); err != nil {
			return err
		}
	}
	metric := strings.ToLower(strings.TrimSpace(r.Metric))
	if metric == "" {
		metric = "pv"
	}
	total := report.Summary
	denominator := domainRootMetric(DomainRoot{PV: total.PV, UV: total.UV, IP: total.IP, Visits: total.Visits}, metric)
	for _, g := range roots {
		root := g.DomainRoot
		root.Share = share(domainRootMetric(root, metric), denominator)
		report.DomainRoots = append(report.DomainRoots, root)
	}
	if selected != nil {
		report.DomainRoot = selected.Key
		report.TotalRows = &selected.Domains
		summary := selected.row(metric, denominator)
		summary.Label = selected.Label
		report.DomainRootSummary = &summary
		if apex := children[selected.Key]; apex != nil {
			self := apex.row(metric, denominator)
			report.DomainRootSelf = &self
		}
		for _, g := range rows {
			report.Rows = append(report.Rows, g.row(metric, denominator))
		}
	}
	return nil
}
