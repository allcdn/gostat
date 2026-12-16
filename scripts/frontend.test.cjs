const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { resolve } = require("node:path");
const { test } = require("node:test");
const { createContext, runInContext } = require("node:vm");

function frontEnd() {
  const reportNavigation = { innerHTML: "" };
  const documentEvents = {};
  const document = {
    addEventListener(name, handler) { documentEvents[name] = handler; },
    getElementById(id) { return id === "report-nav" ? reportNavigation : null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
  };
  const windowEvents = {};
  const window = {
    addEventListener(name, handler) { windowEvents[name] = handler; },
    location: new URL("https://stats.example.com/"),
    matchMedia() { return { matches: false }; },
    setInterval() { return 1; },
    clearInterval() {},
  };
  const context = createContext({ document, window, URL, URLSearchParams, TextEncoder, AbortController });
  runInContext(readFileSync(resolve(__dirname, "../web/app.js"), "utf8"), context);
  const evaluate = (source) => runInContext(source, context);
  evaluate(`Object.assign(state, {
    site: { id: 7, name: "示例", domain: "example.com", timezone: "UTC" },
    range: { start: "2026-11-01", end: "2026-11-07" }
  })`);
  evaluate.reportNavigation = reportNavigation;
  evaluate.windowEvents = windowEvents;
  evaluate.documentEvents = documentEvents;
  return evaluate;
}

function pager(html, scope, max) {
  const navs = (html.match(/<nav\b[^>]*>[\s\S]*?<\/nav>/g) || []).filter(nav => nav.includes('data-page-jump="' + scope + '"'));
  assert.equal(navs.length, 1, 'expected one pagination nav for ' + scope);
  const [nav] = navs;
  assert.match(nav, /^<nav\b[^>]*\bclass="(?:[^" ]+ )*pagination(?: [^"]*)?"/);
  const form = (nav.match(/<form\b[^>]*>[\s\S]*?<\/form>/g) || []).find(tag => tag.includes('data-page-jump="' + scope + '"'));
  assert.ok(form, 'missing jump form for ' + scope);
  assert.match(form, /^<form\b[^>]*\bclass="(?:[^" ]+ )*pagination-jump(?: [^"]*)?"/);
  const input = (form.match(/<input\b[^>]*>/g) || []).find(tag => tag.includes('name="page"'));
  assert.ok(input, 'missing target page input for ' + scope);
  if (max !== undefined) assert.ok(input.includes('max="' + max + '"'), 'wrong jump limit for ' + scope + ': ' + input);
  return nav;
}

function pageButtonEnabled(nav, scope, value) {
  const tag = (nav.match(/<button\b[^>]*>/g) || []).find(button => button.includes('data-' + scope + '-page="' + value + '"'));
  return Boolean(tag) && !/\sdisabled(?:\s|=|>)/.test(tag);
}

function noPageActions(html) {
  assert.doesNotMatch(html, /\bdata-(?:report-page|root-page|visits-page|page-jump)=/);
}

async function openReportLink(evaluate, key, query) {
  const url = new URL(evaluate('routeURL(' + JSON.stringify(key) + ')'), 'https://stats.example.com');
  url.search = new URLSearchParams({start: '2026-11-01', end: '2026-11-07', ...query});
  const calls = await evaluate(`(async () => {
    state.initialized = true;
    state.sites = [state.site];
    setSidebar = closeSiteMenu = updateChrome = () => {};
    const queries = [];
    loadReport = () => queries.push(new URLSearchParams(reportQuery()));
    history = {state: null, replaceState(value, _, path) { this.state = value; window.location = new URL(path, window.location); }};
    window.location = new URL(${JSON.stringify(url.href)});
    await route();
    return queries;
  })()`);
  assert.equal(evaluate('state.route'), key);
  assert.equal(calls.length, 1, key);
  return {
    address: new URL(evaluate('routeURL(state.route)'), url).searchParams,
    request: calls[0],
  };
}

test("分页页码只接受上限内的正整数，直达与游标显示可指定不同上限", () => {
  const evaluate = frontEnd();
  const parse = evaluate('parsePageNumber');
  const max = evaluate('MAX_REPORT_PAGE');
  for (const value of [1, '1', '12', max, String(max)]) assert.equal(parse(value), Number(value));
  for (const value of ['', ' ', '\t', ' 2', '2 ', 0, '0', -1, '2.5', '1e2', '2x', null, undefined,
    Infinity, String(max + 1), '9007199254740992']) {
    assert.equal(parse(value), null, String(value));
  }
  assert.equal(parse('3', 3), 3);
  assert.equal(parse('4', 3), null);
  assert.equal(parse(String(max + 1), Number.MAX_SAFE_INTEGER), max + 1);
  assert.equal(parse('9007199254740992', Number.MAX_SAFE_INTEGER), null);
});

test("分页链接只有在游标报表才能用超出跳页上限的显示页码", async () => {
  const evaluate = frontEnd();
  const page = String(evaluate('MAX_REPORT_PAGE') + 1);
  const deep = await openReportLink(evaluate, 'visits', {page, cursor: 'anchor'});
  assert.equal(deep.address.get('page'), page);
  assert.equal(deep.request.get('cursor'), 'anchor');
  assert.equal(deep.request.has('page'), false);
  const ordinary = await openReportLink(evaluate, 'pages', {page, cursor: 'anchor'});
  assert.equal(ordinary.request.has('cursor'), false);
  assert.equal(ordinary.request.get('page') || '1', '1');
});

test("分页跳转按当前分组的总数校验，合法提交只加载目标页", async () => {
  const domains = {root_page: 2, root_domain: "example.test"};
  const counts = {total: 61, domain_roots_total: 45};
  for (const [key, query, payload, scope, last, expected] of [
    ["domains", domains, counts, "report", 4, {page: "4", root_page: "2", root_domain: "example.test"}],
    ["domains", domains, counts, "root", 3, {root_page: "3"}],
    ["visits", {cursor: "old", host: "example.test"}, {total: 31}, "visits", 2, {page: "2", host: "example.test", cursor: null}],
  ]) {
    const evaluate = frontEnd();
    await openReportLink(evaluate, key, query);
    evaluate('state.payload = ' + JSON.stringify(payload));
    const requests = evaluate('const calls = []; loadReport = () => calls.push(new URLSearchParams(reportQuery())); calls');
    const handle = evaluate('handleWorkspaceSubmit');
    const submit = (value, max = last) => {
      let prevented = false;
      const input = {value: String(value), max: String(max), setCustomValidity() {}, reportValidity() { return false; }};
      handle({target: {dataset: {pageJump: scope}, elements: {namedItem: name => name === 'page' ? input : null}},
        preventDefault() { prevented = true; }});
      assert.ok(prevented, scope);
    };
    submit(last + 1);
    // 即使表单仍显示旧上限，也不能请求超过当前总数的页码。
    submit(last + 1, last + 1);
    assert.equal(requests.length, 0, scope);
    submit(last);
    assert.equal(requests.length, 1, scope);
    for (const [param, value] of Object.entries(expected)) assert.equal(requests[0].get(param), value, scope + ': ' + param);
  }
});

test("report navigation shows workspace links and the active report group", () => {
  const evaluate = frontEnd();
  evaluate(`state.route = "visits"; state.deploymentAdmin = true; state.expanded.add("traffic"); renderNavigation()`);
  const navigation = evaluate.reportNavigation.innerHTML;
  assert.match(navigation, /role="group" aria-label="工作台"/);
  assert.doesNotMatch(navigation, />\s*(?:工作台|统计报表)\s*</);
  assert.match(navigation, /网站列表/);
  assert.match(navigation, /设置/);
  assert.match(navigation, /nav-section expanded active/);
  assert.match(navigation, /aria-current="page">访问明细/);
  assert.match(navigation, /nav-symbol"><svg/);
  assert.match(navigation, /来源分类/);
  assert.match(navigation, /最近搜索/);
  assert.match(navigation, /来路域名/);
  assert.match(navigation, /来路页面/);
  assert.match(navigation, /来源升降榜/);
  assert.doesNotMatch(navigation, /来源汇总/);
  assert.match(navigation, /受访分析/);
  assert.match(navigation, /页面语言/);
  assert.match(navigation, /屏幕分辨率/);
  assert.match(navigation, /热点图/);
  assert.match(navigation, /忠诚度/);
  assert.match(navigation, /活跃度/);
});

test("mobile navigation hides report sections outside report routes", () => {
  const evaluate = frontEnd();
  evaluate(`state.site = {id: 1}; state.route = "sites"; renderNavigation()`);
  let navigation = evaluate.reportNavigation.innerHTML;
  assert.match(navigation, /网站列表/);
  assert.match(navigation, /账号与安全/);
  assert.doesNotMatch(navigation, /统计报表/);
  assert.doesNotMatch(navigation, /实时访客|访问明细|来源分类/);

  evaluate(`state.route = "realtime"; renderNavigation()`);
  navigation = evaluate.reportNavigation.innerHTML;
  assert.match(navigation, /role="group" aria-label="统计报表"><a[^>]*data-nav-key="overview"/);
  assert.match(navigation, /实时访客/);
  assert.match(navigation, /访问明细/);
});

test("host labels stay at the origin while page links keep their paths", () => {
  const evaluate = frontEnd();
  assert.equal(evaluate('hostURL("https://80sys.net/www.qpg5.net")'), "https://80sys.net");
  assert.equal(evaluate('hostURL("80sys.net/www.qpg5.net")'), "https://80sys.net");
  assert.equal(evaluate('hostURL("https://80sys.net:8443/www.qpg5.net")'), "https://80sys.net:8443");
  assert.equal(evaluate('fullURL("/www.qpg5.net")'), "https://example.com/www.qpg5.net");
  const domainCell = evaluate(`tableCell({
    key: "https://80sys.net/www.qpg5.net",
    label: "https://80sys.net/www.qpg5.net",
    dimension: "host"
  }, {key: "label"}, 0)`);
  assert.match(domainCell, /https:\/\/80sys\.net/);
  assert.doesNotMatch(domainCell, /www\.qpg5\.net/);
});

test("domain report lists sorted collapsed roots and expands one subdomain tree", () => {
  const evaluate = frontEnd();
  const query = new URLSearchParams(evaluate(`
    state.route = "domains";
    state.domainRoot = "example.com";
    reportQuery();
  `));
  assert.equal(query.get("root_domain"), "example.com");
  assert.match(evaluate('routeURL("domains")'), /root_domain=example\.com/);
  const pagedQuery = new URLSearchParams(evaluate(`
    state.rootPage = 2;
    reportQuery();
  `));
  assert.equal(pagedQuery.get("root_page"), "2");
  assert.match(evaluate('routeURL("domains")'), /root_page=2/);
  const roots = `[
    {key: "example.com", label: "example.com", domains: 4, pv: 18, uv: 7, ip: 5, visits: 7, share: .45, accuracy: "exact"},
    {key: "example.net", label: "example.net", domains: 1, pv: 6, uv: 3, ip: 2, visits: 2, share: .15, accuracy: "exact"}
  ]`;
  const collapsed = evaluate(`domainTreeTable([], {domain_root: "", domain_roots: ${roots}})`);
  assert.match(collapsed, /data-domain-root-toggle="example.com"[^>]*aria-expanded="false"/);
  assert.match(collapsed, /data-domain-root-toggle="example.net"[^>]*aria-expanded="false"/);
  assert.match(collapsed, /顶级域名汇总 · 4 个域名 · 精确去重/);
  assert.match(collapsed, /<td data-label="独立 IP">5<\/td><td data-label="访客数（UV）">7<\/td><td data-label="浏览量（PV）">18<\/td><td data-label="访问次数">7<\/td>/);
  assert.doesNotMatch(collapsed, /data-domain-node="www.example.com"/);
  assert.doesNotMatch(evaluate(`JSON.stringify({hasControl: typeof domainRootControl})`), /function/);

  const tree = evaluate(`domainTreeTable([
    {key: "https://example.com", label: "https://example.com", dimension: "host", pv: 4, uv: 3, ip: 2, visits: 2, share: .1},
    {key: "https://www.example.com", label: "https://www.example.com", dimension: "host", pv: 8, uv: 5, ip: 4, visits: 3, share: .2},
    {key: "https://dev.api.example.com", label: "https://dev.api.example.com", dimension: "host", pv: 6, uv: 4, ip: 3, visits: 2, share: .15}
  ], {domain_root: "example.com", domain_roots: ${roots}})`);
  assert.match(tree, /data-domain-root-toggle="example.com"[^>]*aria-expanded="true"/);
  assert.match(tree, /data-domain-root-toggle="example.net"[^>]*aria-expanded="false"/);
  assert.match(tree, /data-domain-toggle="api.example.com"/);
  assert.match(tree, /data-domain-node="www.example.com"/);
  assert.match(tree, /aria-level="2"/);
  assert.match(tree, /--domain-depth:2/);
  assert.match(tree, /https:\/\/dev\.api\.example\.com/);
  assert.match(tree, /顶级域名汇总 · 4 个域名 · 精确去重/);
  assert.match(tree, /domain-tree-metric-empty" data-label=[^>]*>—/);

  const nestedCollapsed = evaluate(`
    state.collapsedDomainNodes.add("api.example.com");
    domainTreeTable([
      {key: "https://dev.api.example.com", label: "dev", dimension: "host", pv: 6, uv: 4, ip: 3, visits: 2}
    ], {domain_root: "example.com", domain_roots: ${roots}})
  `);
  assert.match(nestedCollapsed, /data-domain-toggle="api.example.com"[^>]*aria-expanded="false"/);
  assert.doesNotMatch(nestedCollapsed, /data-domain-toggle="dev.api.example.com"/);

  const pagination = evaluate(`domainRootPagination({domain_roots: Array(20).fill({key: "x"}), domain_roots_total: 45, domain_root_page: 2})`);
  assert.match(pagination, /顶级域名第 21–40 个 · 共 45 个/);
  assert.match(pagination, /data-root-page="1"/);
  assert.match(pagination, /data-root-page="3"/);
});

test("域名树分页把子跳页放在展开根与第一条子行之间，根控件在表外", async () => {
  const evaluate = frontEnd();
  const draw = async (rootCount, childCount, childPage) => {
    const rootPage = rootCount > 20 ? 2 : 1;
    const selected = 'last.test';
    const {address, request} = await openReportLink(evaluate, 'domains', {page: childPage, root_page: rootPage, root_domain: selected});
    for (const params of [address, request]) {
      assert.equal(Number(params.get('page') || 1), childPage);
      assert.equal(Number(params.get('root_page') || 1), rootPage);
      assert.equal(params.get('root_domain'), selected);
    }
    const roots = [{key: selected, domains: childCount}];
    if (rootCount > 1) roots.unshift({key: 'first.test', domains: 1});
    const payload = {domain_roots: roots, domain_roots_total: rootCount, domain_root_page: rootPage, domain_root: selected,
      total: childCount, rows: [{key: 'https://www.last.test', ip: 2}]};
    const html = evaluate('renderReportPage(' + JSON.stringify(payload) + ', ROUTES.domains)');
    const tree = html.match(/<table\b[^>]*\bdomain-tree-table\b[^>]*>[\s\S]*?<\/table>/)?.[0];
    assert.ok(tree, 'missing domain tree');
    const groups = tree.match(/<tbody\b[^>]*>[\s\S]*?<\/tbody>/g) || [];
    const selectedGroup = groups.find(group => group.includes('data-domain-root-toggle="last.test"'));
    assert.ok(selectedGroup, 'missing expanded root group');
    assert.equal(groups.at(-1), selectedGroup);
    for (const group of groups.filter(group => group !== selectedGroup)) noPageActions(group);
    return {group: selectedGroup, outside: html.replace(tree, ''), tree};
  };

  const both = await draw(22, 61, 4);
  const rows = both.group.match(/<tr\b[^>]*>[\s\S]*?<\/tr>/g);
  assert.match(rows[0], /data-domain-root-toggle="last\.test"/);
  assert.match(rows[1], /^<tr\b[^>]*\bdomain-child-pagination-row\b/);
  const childNav = pager(rows[1], 'report', 4);
  assert.equal(pageButtonEnabled(childNav, 'report', 3), true);
  assert.equal(pageButtonEnabled(childNav, 'report', 5), false);
  assert.match(rows[2], /data-domain-node="www\.last\.test"/);
  noPageActions(both.tree.replace(rows[1], ''));
  const rootNav = pager(both.outside, 'root', 2);
  assert.equal(pageButtonEnabled(rootNav, 'root', 1), true);
  assert.doesNotMatch(both.outside, /data-page-jump="report"|data-report-page=/);

  const rootOnly = await draw(22, 1, 1);
  assert.doesNotMatch(rootOnly.tree, /domain-child-pagination-row/);
  noPageActions(rootOnly.tree);
  pager(rootOnly.outside, 'root', 2);
  const childOnly = await draw(1, 21, 2);
  pager(childOnly.group, 'report', 2);
  noPageActions(childOnly.outside);
});

test("深层域名和主域名自身在分页中都可见，零值按选中指标排序", () => {
  const evaluate = frontEnd();
  const html = evaluate(
    'domainTreeTable([{key:"https://a.b.c.example.com", pv:3, ip:2},' +
    '{key:"https://zero.example.com", pv:100, ip:0}, {key:"http://example.com", pv:7, ip:1}],' +
    '{domain_root:"example.com",domain_roots:[{key:"example.com", domains:3, pv:110, ip:3}]})');
  assert.match(html, /data-domain-node="a.b.c.example.com"/);
  assert.match(html, /主域名自身/);
  assert.ok(html.indexOf('data-domain-node="c.example.com"') < html.indexOf('data-domain-node="zero.example.com"'));
  assert.equal(evaluate('hostURL("2001:db8::1")'), "https://[2001:db8::1]");
});

test("域名分组不虚构主域名链接，并区分 UV 和 IP 的估算", () => {
  const evaluate = frontEnd();
  const root = '{key:"example.com", domains:2, pv:8, uv:4, ip:2, accuracy:"estimated", uv_accuracy:"exact", ip_accuracy:"estimated"}';
  const group = evaluate('domainTreeTable([], {domain_roots:[' + root + ']})');
  assert.doesNotMatch(group, /href="https:\/\/example\.com/);
  assert.match(group, /IP 为估算值/);
  assert.match(group, /独立 IP">约 2</);
  assert.match(group, /访客数（UV）">4</);
  const expanded = evaluate('domainTreeTable([], {domain_roots:[' + root + '],domain_root:"example.com",domain_root_self:{key:"http://example.com"}})');
  assert.match(expanded, /href="http:\/\/example\.com"/);
  const offPage = evaluate('domainTreeTable([{key:"https://api.next.test",pv:2}], {domain_roots:[' + root + '],domain_root:"next.test",domain_root_summary:{pv:2}, total:1})');
  assert.match(offPage, /已展开，不在本页排名/);
  assert.match(offPage, /data-domain-node="api.next.test"/);
  assert.ok(offPage.indexOf('data-domain-node="example.com"') < offPage.indexOf('data-domain-node="next.test"'));
});

test("实时汇总或去重数据缺失时不显示虚假零值或空趋势", () => {
  const evaluate = frontEnd();
  const html = evaluate('renderRealtimePage({summary:{pv:0, uv:0, ip:0, visits:0}, unavailable:{summary:"detail_coverage_unavailable",series:"detail_coverage_unavailable",total:"detail_coverage_unavailable"},rows:[]})');
  assert.match(html, /窗口汇总的数据不可用/);
  assert.match(html, /分钟趋势的数据不可用/);
  assert.match(html, /总数暂不可用/);
  assert.equal((html.match(/data-action="refresh-realtime"/g) || []).length, 1);
  assert.doesNotMatch(html, /<strong>0<|<b>0<|当前时间窗口暂无访问趋势|0 条访问记录/);
  const zero = evaluate('renderRealtimePage({summary:{pv:0,uv:0,ip:0,visits:0},rows:[],total:0})');
  assert.match(zero, /<strong>0</);
  assert.match(zero, /0 条访问记录/);
  assert.equal((zero.match(/data-action="refresh-realtime"/g) || []).length, 1);
});

test("site list exposes cross-site daily totals and updated navigation icons", () => {
  const evaluate = frontEnd();
  evaluate(`
    const elements = {
      content: {innerHTML: ""},
      "site-total-pv": {textContent: ""},
      "site-total-uv": {textContent: ""},
      "site-total-ip": {textContent: ""},
      "site-total-visits": {textContent: ""}
    };
    document.getElementById = id => elements[id] || null;
    filterSites = () => {};
    state.sites = [{id: 1, name: "演示", domain: "demo.example"}];
    renderSitesView();
    updateSiteTotals({pv: 12, uv: 8, ip: 7, visits: 9});
  `);
  assert.match(evaluate("elements.content.innerHTML"), /site-kpi-grid/);
  assert.match(evaluate("elements.content.innerHTML"), /site-total-pv/);
  assert.equal(evaluate('elements["site-total-pv"].textContent'), "12");
  assert.equal(evaluate('elements["site-total-visits"].textContent'), "9");
  assert.match(evaluate('navIcon("traffic")'), /<svg/);
});

test("只读成员能查看报表及统计代码，已保存的网站不会因目录同步延迟而重复提交", async () => {
  const evaluate = frontEnd();
  const html = evaluate('siteRow({...state.site, can_manage: false})');
  assert.match(html, /data-action="open-report"/);
  assert.match(html, /data-action="open-code"/);
  assert.doesNotMatch(html, /data-action="(?:open-config|delete-site)"/);
  evaluate('state.initialized = true');
  const calls = controlAPI(evaluate);
  const saved = evaluate('writeSite("/api/admin/sites", {method:"POST"})');
  calls[0].reject(Object.assign(new Error("采集目录暂未同步"), {body: {error:"site_cache_pending", site:{id:7}}}));
  const result = await saved;
  assert.equal(result.site.id, 7);
  assert.match(result.notice, /采集目录暂未同步/);
  assert.equal(calls.length, 1);
  const failed = evaluate('writeSite("/api/admin/sites", {method:"POST"})');
  calls[1].reject(new Error("读取失败"));
  await assert.rejects(failed, /读取失败/);
});

function siteListTest(count) {
  const evaluate = frontEnd();
  evaluate(`
    let status, retry, rows;
    const totals = {}, elements = {"site-search": {value: ""}, "site-search-empty": {}, "site-search-count": {}};
    function mountSiteList() {
      if (status) status.isConnected = false;
      status = elements["site-metrics-status"] = {isConnected: true};
      retry = {};
      for (const key of ["pv", "uv", "ip", "visits"]) totals["site-total-" + key] = {textContent: "—"};
      rows = Array.from({length: ${count}}, (_, index) => index + 1).map(id => ({
        dataset: {siteRow: String(id), siteSearch: "site-" + id},
        cells: ["pv", "yesterday_pv"].map(metric => ({dataset: {metric}, textContent: "—"})),
        querySelectorAll() { return this.cells; }
      }));
    }
    mountSiteList();
    document.getElementById = key => elements[key] || totals[key];
    document.querySelector = selector => selector.includes("retry-site-metrics") ? retry : null;
    document.querySelectorAll = selector => selector === "[data-site-row]" ? rows : [];
    state.sites = rows.map(row => ({id: Number(row.dataset.siteRow), name: row.dataset.siteSearch, domain: "", timezone: "UTC"}));
    const requests = [];
    const metrics = n => ({pv: n, uv: Math.max(0, n - 1), ip: Math.max(0, n - 2), visits: n + 1});
    const requestedIDs = path => {
      const url = new URL(path, window.location);
      if (url.pathname !== "/api/admin/v2/site-metrics") throw Error("unexpected endpoint");
      const ids = url.searchParams.get("site_ids");
      requests.push(ids);
      return ids.split(",").map(Number);
    };
  `);
  return evaluate;
}

function requestedSiteBatches(evaluate) {
  return Array.from(evaluate("requests"), ids => ids.split(",").map(Number));
}

function controlSiteMetricReplies(evaluate) {
  evaluate(`
    const replies = [];
    api = (path, {signal}) => {
      const sites = requestedIDs(path).map(id => ({site_id: id, today: metrics(id), yesterday: metrics(0)}));
      return new Promise((resolve, reject) => replies.push({
        signal,
        respond: (overrides = {}) => resolve({sites, ...overrides}),
        reject
      }));
    };
  `);
  return async (index, overrides) => {
    evaluate(`replies[${index}].respond`)(overrides);
    await new Promise(setImmediate);
  };
}

test("ordinary site list starts authorized metric batches before mounting rows", async () => {
  for (const count of [0, 12, 65]) {
    const evaluate = siteListTest(count);
    evaluate(`
      window.location.pathname = "/user/";
      history = {state: null};
      setSidebar = closeSiteMenu = updateChrome = updateSettingsLink = () => {};
      const events = [], cacheModes = [];
      const sites = state.sites;
      state.sites = [];
      state.site = null;
      syncSiteLabels = () => {};
      elements.content = {removeAttribute() {}, set innerHTML(_) { events.push("mount"); mountSiteList(); }};
      fetch = async (path, options) => {
        events.push(path.split("?")[0]);
        cacheModes.push(options.cache);
        const data = path === "/api/admin/bootstrap" ? {user: {username: "member"}, sites} :
          {sites: requestedIDs(path).map(site_id => ({site_id, today: metrics(site_id)}))};
        return {ok: true, status: 200, json: async () => data};
      };
    `);
    await evaluate("init()");
    await new Promise(setImmediate);
    const events = Array.from(evaluate("events"));
    assert.equal(events[0], "/api/admin/bootstrap");
    assert.ok(evaluate('cacheModes.every(mode => mode === "no-store")'));
    if (!count) {
      assert.deepEqual(events, ["/api/admin/bootstrap", "mount"]);
      continue;
    }
    assert.equal(events[1], "/api/admin/v2/site-metrics");
    assert.deepEqual(requestedSiteBatches(evaluate).map(ids => ids.length), count === 12 ? [12] : [12, 50, 3]);
    assert.equal(evaluate('totals["site-total-pv"].textContent'), (count * (count + 1) / 2).toLocaleString("en-US"));
  }
});

test("rapid bootstrap retries share one initialization and a failed read can be retried", async () => {
  const evaluate = frontEnd();
  evaluate(`
    const content = {}, action = {addEventListener(name, handler) { this.retry = handler; }};
    document.getElementById = id => id === "content" ? content : action;
    let routes = 0;
    route = () => { routes++; };
    updateSettingsLink = () => {};
  `);
  const calls = controlAPI(evaluate);
  const initial = evaluate("init()");
  calls[0].reject(Error("temporary failure"));
  await initial;
  assert.match(evaluate("content.innerHTML"), /temporary failure/);
  const retry = evaluate("action.retry()");
  assert.strictEqual(evaluate("action.retry()"), retry);
  assert.deepEqual(calls.map(call => call.path), ["/api/admin/bootstrap", "/api/admin/bootstrap"]);
  calls[1].resolve({user: {username: "member"}, sites: []});
  await retry;
  assert.equal(evaluate("routes"), 1);
  assert.equal(evaluate("state.account.username"), "member");
});

test("site totals wait for all sites and retain successful rows on retry", async () => {
  const evaluate = siteListTest(2);
  evaluate(`
    let failing = true;
    rows[0].hidden = true;
    api = async path => {
      return {sites: requestedIDs(path).reverse().map(id => ({site_id: id,
        today: id === 2 && failing ? null : metrics(id * 10), yesterday: id === 1 ? null : metrics(0)}))};
    };
  `);
  await evaluate("loadSiteMetrics()");
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  assert.equal(evaluate("rows[0].cells[0].textContent"), "10");
  assert.equal(evaluate("rows[0].cells[1].textContent"), "—");
  assert.equal(evaluate("retry.hidden"), false);
  await evaluate("failing = false; loadSiteMetrics()");
  assert.deepEqual(Array.from(evaluate("requests")), ["1,2", "2"]);
  assert.equal(evaluate("rows[1].cells[1].textContent"), "0");
  assert.deepEqual(Array.from(evaluate("Object.values(totals).map(el => el.textContent)")), ["30", "28", "26", "32"]);
  assert.equal(evaluate("status.textContent"), "");
  assert.equal(evaluate("retry.hidden"), true);
});

test("site metrics show the earliest displayed server cutoff across batches, invalidation and retry", async () => {
  const evaluate = siteListTest(13);
  const reply = controlSiteMetricReplies(evaluate);
  const loading = evaluate("loadSiteMetrics()");
  await reply(1, {updated_at: "2026-12-08T10:15:02+08:00"});
  assert.equal(evaluate("status.textContent"), "正在加载今日流量");
  await reply(0, {updated_at: "2026-12-08T02:15:22Z"});
  await loading;
  assert.equal(evaluate("status.textContent"), "统计截止时间 2026-12-08 02:15:02（UTC）");

  const clearing = evaluate("loadSiteMetrics(13)");
  assert.equal(evaluate("status.textContent"), "正在加载今日流量");
  await reply(2, {sites: [], updated_at: "2026-12-08T02:15:01Z"});
  await clearing;
  assert.equal(evaluate("status.textContent"), "1 个网站的今日数据未能读取，暂不显示全部网站汇总。");

  const retrying = evaluate("loadSiteMetrics()");
  assert.equal(evaluate("status.textContent"), "正在加载今日流量");
  assert.deepEqual(requestedSiteBatches(evaluate).slice(2), [[13], [13]]);
  await reply(3, {updated_at: "2026-12-08T02:15:28Z"});
  await retrying;
  assert.equal(evaluate("status.textContent"), "统计截止时间 2026-12-08 02:15:22（UTC）");

  const undated = evaluate("loadSiteMetrics(13)");
  await reply(4, {updated_at: "2026-12-08"});
  await undated;
  assert.equal(evaluate("status.textContent"), "");
});

test("site totals omit the cutoff when one successful batch has no timestamp", async () => {
  const evaluate = siteListTest(13);
  const reply = controlSiteMetricReplies(evaluate);
  const loading = evaluate("loadSiteMetrics()");
  await reply(0);
  assert.equal(evaluate("status.textContent"), "正在加载今日流量");
  await reply(1, {updated_at: "2026-12-08T02:15:22Z"});
  await loading;
  assert.equal(evaluate("status.textContent"), "");
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "91");
  assert.equal(evaluate("retry.hidden"), true);
});

test("an unfiltered list uses one request through 12 sites and displays those rows first on larger lists", async () => {
  for (const count of [12, 13]) {
    const evaluate = siteListTest(count);
    const reply = controlSiteMetricReplies(evaluate);
    const loading = evaluate("loadSiteMetrics()");
    const initial = requestedSiteBatches(evaluate);
    assert.deepEqual(initial[0], Array.from({length: 12}, (_, i) => i + 1));
    assert.equal(initial.length, count === 12 ? 1 : 2);
    await reply(0);
    assert.equal(evaluate("rows[11].cells[0].textContent"), "12");
    if (count === 13) {
      assert.equal(evaluate("rows[12].cells[0].textContent"), "—");
      assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
      await reply(1);
    }
    await loading;
    assert.equal(evaluate('totals["site-total-pv"].textContent'), String(count * (count + 1) / 2));
  }
});

test("site list renders the first matching rows before slower batches and prioritizes a changed search", async () => {
  const evaluate = siteListTest(150);
  const reply = controlSiteMetricReplies(evaluate);
  evaluate(`
    for (let i = 120; i < rows.length; i++) {
      state.sites[i].name += " match";
      rows[i].dataset.siteSearch = siteSearchText(state.sites[i]);
    }
    elements["site-search"].value = "match";
    filterSites();
  `);
  const loading = evaluate("loadSiteMetrics()");
  const first = Array.from({length: 12}, (_, i) => 121 + i);
  assert.equal(requestedSiteBatches(evaluate).length, 2);
  assert.deepEqual(requestedSiteBatches(evaluate)[0], first);
  await reply(0);
  assert.deepEqual(Array.from(evaluate("rows.slice(120, 132).map(row => row.cells[0].textContent)")), first.map(String));
  assert.equal(evaluate("rows[120].cells[1].textContent"), "0");
  assert.equal(evaluate("rows[132].cells[0].textContent"), "—");
  assert.deepEqual(Array.from(evaluate("Object.values(totals).map(el => el.textContent)")), ["—", "—", "—", "—"]);

  evaluate('elements["site-search"].value = "site-110"; filterSites()');
  await reply(2);
  assert.deepEqual(requestedSiteBatches(evaluate)[3], [110]);
  await reply(3);
  assert.equal(evaluate("rows[109].cells[0].textContent"), "110");
  for (let i = 4; i < evaluate("replies.length"); i++) await reply(i);
  assert.equal(evaluate("rows[132].cells[0].textContent"), "—");
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  await reply(1);
  await loading;
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "11,325");
  assert.deepEqual(requestedSiteBatches(evaluate).flat().sort((a, b) => a - b), Array.from({length: 150}, (_, i) => i + 1));
});

test("site list bounds batch size and concurrency and retries missing rows and failed batches", async () => {
  const evaluate = siteListTest(103);
  evaluate(`
    let failing = true, inFlight = 0, peak = 0;
    let failedBatch;
    rows[4].hidden = true;
    api = async path => {
      const ids = requestedIDs(path);
      peak = Math.max(peak, ++inFlight);
      await Promise.resolve();
      inFlight--;
      if (failing && ids.includes(51)) {
        failedBatch = ids;
        throw Error("offline");
      }
      return {sites: ids.filter(id => !failing || id !== 102).reverse().map(id => ({site_id: id,
        today: failing && id === 103 ? {pv: 103} : metrics(id === 1 ? 0 : id), yesterday: metrics(0)}))};
    };
  `);
  await evaluate("loadSiteMetrics()");
  assert.equal(evaluate("peak"), 2);
  const initial = requestedSiteBatches(evaluate);
  const failedIDs = [...evaluate("failedBatch"), 102, 103].sort((a, b) => a - b);
  assert.equal(Math.max(...initial.map(batch => batch.length)), 50);
  assert.deepEqual(initial.flat().sort((a, b) => a - b), Array.from({length: 103}, (_, i) => i + 1));
  assert.equal(evaluate("rows[0].cells[0].textContent"), "0");
  assert.equal(evaluate("rows[101].cells[0].textContent"), "—");
  assert.equal(evaluate("rows[102].cells[0].textContent"), "103");
  assert.match(evaluate("status.textContent"), new RegExp(`^${failedIDs.length} 个网站`));
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  await evaluate("failing = false; loadSiteMetrics()");
  const retries = requestedSiteBatches(evaluate).slice(initial.length);
  assert.ok(retries.every(batch => batch.length <= 50));
  assert.deepEqual(retries.flat().sort((a, b) => a - b), failedIDs);
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "5,355");
  assert.equal(evaluate("retry.hidden"), true);
});

test("an expired site metrics request suppresses overlapping replies and stops later batches", async () => {
  const evaluate = siteListTest(103);
  const reply = controlSiteMetricReplies(evaluate);
  const loading = evaluate("loadSiteMetrics()");
  evaluate('replies[0].reject(Object.assign(Error("expired"), {auth: true}))');
  await reply(1);
  await loading;
  assert.equal(evaluate("requests.length"), 2);
  assert.ok(evaluate('rows.every(row => row.cells[0].textContent === "—")'));
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  assert.equal(evaluate("retry.hidden"), true);
});

test("leaving the site list aborts outstanding requests and stops queued batches", async () => {
  for (const exit of ["route", "logout"]) {
    const evaluate = siteListTest(103);
    const reply = controlSiteMetricReplies(evaluate);
    const loading = evaluate("loadSiteMetrics()");
    assert.equal(evaluate("replies.length"), 2);
    if (exit === "route") {
      await evaluate(`
        state.initialized = true;
        setSidebar = closeSiteMenu = updateChrome = loadReport = () => {};
        window.location.pathname = "/analysis/overview/overview";
        route({hydrate: false});
      `);
      assert.equal(evaluate("state.route"), "overview");
    } else {
      evaluate('elements.content = {}; renderSignedOutState("已退出登录", "")');
    }
    assert.ok(evaluate("replies.every(({signal}) => signal.aborted)"), exit);
    await reply(0);
    await reply(1);
    await loading;
    assert.equal(evaluate("requests.length"), 2);
    assert.ok(evaluate('rows.every(row => row.cells[0].textContent === "—")'));
    assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  }
});

test("restoring an initialized site list reloads interrupted and completed metrics", async () => {
  const evaluate = siteListTest(2);
  const reply = controlSiteMetricReplies(evaluate);
  evaluate(`
    state.initialized = true;
    setSidebar = closeSiteMenu = updateChrome = () => {};
    elements.content = {removeAttribute() {}, set innerHTML(_) { mountSiteList(); }};
  `);
  const interrupted = evaluate("loadSiteMetrics()");
  evaluate.windowEvents.pagehide();
  assert.equal(evaluate("replies[0].signal.aborted"), true);
  evaluate('replies[0].reject(Error("aborted"))');
  await interrupted;
  await evaluate.windowEvents.pageshow({persisted: true});
  assert.deepEqual(requestedSiteBatches(evaluate), [[1, 2], [1, 2]]);
  await reply(1, {updated_at: "2026-12-08T02:15:22Z"});
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "3");
  assert.equal(evaluate("status.textContent"), "统计截止时间 2026-12-08 02:15:22（UTC）");

  evaluate.windowEvents.pagehide();
  await evaluate.windowEvents.pageshow({persisted: true});
  assert.deepEqual(requestedSiteBatches(evaluate), [[1, 2], [1, 2], [1, 2]]);
  assert.equal(evaluate("status.textContent"), "正在加载今日流量");
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  assert.equal(evaluate("rows[0].cells[0].textContent"), "—");
  const sites = evaluate("state.sites.map(({id}) => ({site_id: id, today: metrics(id * 10)}))");
  await reply(2, {sites, updated_at: "2026-12-08T02:16:00Z"});
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "30");
  assert.equal(evaluate("status.textContent"), "统计截止时间 2026-12-08 02:16:00（UTC）");
});

test("restoring a signed-out sites page does not restart any requests", async () => {
  const evaluate = siteListTest(2);
  evaluate(`
    state.initialized = true;
    elements.content = {};
    api = async path => { requests.push(path); throw Error("unexpected request"); };
    renderSignedOutState("已退出登录", "");
  `);
  evaluate.windowEvents.pagehide();
  await evaluate.windowEvents.pageshow({persisted: true});
  assert.equal(evaluate("requests.length"), 0);
  assert.match(evaluate("elements.content.innerHTML"), /已退出登录/);
});

test("clearing invalidates the saved site totals and ignores earlier batch replies", async () => {
  const evaluate = siteListTest(2);
  await evaluate(`api = async path => ({sites: requestedIDs(path).map(id => ({site_id: id, today: metrics(10)}))}); loadSiteMetrics()`);
  await evaluate(`
    let finish, earlierSignal;
    api = (path, options) => new Promise(resolve => { requestedIDs(path); earlierSignal = options?.signal; finish = resolve; });
    const previous = loadSiteMetrics(1);
  `);
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "—");
  assert.equal(evaluate("rows[0].cells[0].textContent"), "—");
  assert.equal(evaluate("rows[1].cells[0].textContent"), "10");
  await evaluate(`api = async path => ({updated_at: "invalid", sites: requestedIDs(path).map(id => ({site_id: id, today: metrics(0)}))}); loadSiteMetrics(1)`);
  assert.equal(evaluate("earlierSignal?.aborted"), true);
  await evaluate(`finish({updated_at: "2026-12-08T02:15:00Z", sites: [{site_id: 1, today: metrics(99)}]}); previous`);
  assert.deepEqual(Array.from(evaluate("requests")), ["1,2", "1", "1"]);
  assert.equal(evaluate("rows[0].cells[0].textContent"), "0");
  assert.equal(evaluate('totals["site-total-pv"].textContent'), "10");
  assert.equal(evaluate("status.textContent"), "");
});

test("site settings expose clear data and require the exact domain", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    state.sites = [{id: 7, name: "示例站点", domain: "stats.example.com", clearing_at: null}];
    state.clearDataView = {site: state.sites[0], manage: true, canSubmit: true};
    const elements = {
      "clear-site-data-dialog": {open: true, setAttribute() {}, removeAttribute() {}, querySelector: () => error},
      "clear-data-site-name": {textContent: ""},
      "clear-data-confirmation": {value: "", placeholder: ""},
      "clear-data-fields": {hidden: false},
      "clear-data-pause": {hidden: true},
      "clear-data-status": {textContent: ""},
      "clear-data-count": {textContent: ""},
      "confirm-clear-site-data": {disabled: false, textContent: "清空统计数据"}
    };
    const error = {textContent: ""};
    let request = null;
    let pollDelay = null;
    document.getElementById = id => elements[id] || null;
    api = async (path, options) => {
      request = {path, method: options.method, body: JSON.parse(options.body)};
      return {id: 19, site_id: 7, status: "scheduled", deleted_rows: 0, created_at: "2026-12-06T14:00:00Z"};
    };
    window.setTimeout = (_, ms) => { pollDelay = ms; };
  `);
  await evaluate('elements["clear-data-confirmation"].value = "wrong.example"; submitClearSiteData({preventDefault(){}})');
  assert.match(evaluate("error.textContent"), /完整网站域名/);
  assert.equal(evaluate("request"), null);

  await evaluate('elements["clear-data-confirmation"].value = "STATS.EXAMPLE.COM"; submitClearSiteData({preventDefault(){}})');
  assert.deepEqual(JSON.parse(evaluate("JSON.stringify(request)")), {
    path: "/api/admin/sites/7/clear-data",
    method: "POST",
    body: {confirmation: "STATS.EXAMPLE.COM"},
  });
  assert.equal(evaluate("state.clearDataView.job.id"), 19);
  assert.equal(evaluate("pollDelay"), 1000);
  assert.equal(evaluate('elements["clear-data-fields"].hidden'), true);
  assert.match(evaluate('elements["clear-data-status"].textContent'), /等待执行/);
  assert.equal(evaluate('elements["confirm-clear-site-data"].disabled'), true);
  assert.equal(evaluate("state.sites[0].clearing_at"), "2026-12-06T14:00:00Z");
});

test("site danger actions include Chinese clear and permanent delete buttons", () => {
  const html = readFileSync(resolve(__dirname, "../web/index.html"), "utf8");
  assert.match(html, /id="reset-site-key"[^>]*>重置密钥</);
  assert.equal(frontEnd()('auditActionLabel("site.key.rotate")'), "重置网站统计密钥");
  assert.match(html, /id="open-clear-site-data"[^>]*>清空数据</);
  assert.match(html, /id="delete-site"[^>]*>删除网站</);
  assert.match(html, /id="clear-site-data-dialog"/);
  assert.match(html, /清空期间该站点会暂停采集/);
});

test("runtime settings combine live usage with editable limits", () => {
  const evaluate = frontEnd();
  const html = evaluate(`runtimeStatusPanel({
    base_url: "https://stats.example.com",
    workers: 4
  })`);
  assert.match(html, /系统运行与限额/);
  assert.match(html, /每 10 秒刷新采集队列和限流使用情况/);
  assert.match(html, /待处理采集事件/);
  assert.match(html, /近 30 天失败事件/);
  assert.match(html, /连续处理 5 次仍失败/);
  assert.match(html, /过期记录会自动物理清理/);
  assert.doesNotMatch(html, /累计失败事件/);
  assert.match(html, /Redis 负责采集队列、实时计数、HLL、会话和短期明细/);
  assert.match(html, /Flusher 将累计快照写入 MariaDB 聚合/);
  assert.match(html, /Redis 持久化守卫/);
  assert.match(html, /数值为 0 属于正常现象/);
  assert.match(html, /runtime-limit-collect/);
  assert.match(html, /runtime-limit-query/);
  assert.match(html, /保存限流设置/);
});

test("settings copy uses clear user-facing terminology", () => {
  const evaluate = frontEnd();
  evaluate(`
    state.account = {username: "gostat", name: "管理员"};
    state.sites = [{id: 1}, {id: 2}];
    state.globalSettings = {retention: {}, runtime: {}, admin_login: {suffix: "manage-7f3k", login_path: "/manage-7f3k"}};
    state.runtimeStatus = null;
    state.ipdbUpdate = {interval_hours: 24};
  `);
  const globalCopy = evaluate(`globalSettingsPage() + retentionPanel(state.globalSettings.retention) +
    aggregationPanel(state.globalSettings.aggregation, state.runtimeStatus?.aggregation) +
    adminLoginPanel(state.globalSettings.admin_login) + runtimeStatusPanel() + connectionSettingsPanel({}, {}) +
    ipdbUpdatePanel(state.ipdbUpdate)`);
  assert.match(globalCopy, /全部网站生效/);
  assert.match(globalCopy, /旧版原始事件清理/);
  assert.match(globalCopy, /保存保留周期/);
  assert.match(globalCopy, /Redis 热聚合/);
  assert.match(globalCopy, /Redis 明细保留/);
  assert.match(globalCopy, /Flusher 间隔/);
  assert.match(globalCopy, /Redis 持久化守卫/);
  assert.match(globalCopy, /后台登录入口/);
  assert.match(globalCopy, /admin-login-form/);
  assert.match(globalCopy, /https:\/\/stats\.example\.com\/manage-7f3k/);
  assert.match(globalCopy, /检查更新/);
  assert.match(globalCopy, /保存自动更新设置/);
  assert.doesNotMatch(globalCopy, /日级 sketch|死信|Stream 键|已关闭|清除已保存密码/);
  const lfuCopy = evaluate('aggregationPanel({}, {maxmemory_policy: "allkeys-lfu", evicted_keys: 12})');
  assert.match(lfuCopy, /allkeys-lfu（可淘汰）/);
  assert.match(lfuCopy, /Redis 持久化守卫/);
  assert.match(lfuCopy, /设置 maxmemory 时必须使用 noeviction/);
  assert.match(lfuCopy, /已淘汰 Key/);
  assert.match(lfuCopy, />12</);

  const accountCopy = evaluate("accountSetting()");
  assert.match(accountCopy, /修改登录密码/);
  assert.match(accountCopy, /当前登录会失效/);
  assert.match(accountCopy, /修改密码/);
  assert.equal(evaluate("auditActionLabel('site.update')"), "修改网站设置");
  assert.equal(evaluate("auditTargetLabel({target_type:'global', target_id:0})"), "全局设置");
});

test("admin login suffix saves and updates the effective login path", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    state.baseURL = "https://stats.example.com";
    state.globalSettings = {admin_login: {suffix: "old-entry", login_path: "/old-entry"}};
    const input = {value: "manage-7f3k", focus() {}};
    const url = {textContent: ""};
    const button = {disabled: false, textContent: "保存登录后缀"};
    const form = {isConnected: true, querySelector: () => button};
    const notices = [];
    let request, confirmation = "";
    document.getElementById = id => id === "admin-login-suffix" ? input : id === "admin-login-url" ? url : null;
    window.confirm = text => { confirmation = text; return true; };
    toast = message => notices.push(message);
    api = async (path, options) => {
      request = {path, method: options.method, body: JSON.parse(options.body)};
      return {suffix: "manage-7f3k", login_path: "/manage-7f3k", login_url: "https://stats.example.com/manage-7f3k"};
    };
    updateAdminLoginPreview();
    (async () => saveAdminLoginSuffix(form))();
  `);
  assert.deepEqual(JSON.parse(evaluate("JSON.stringify(request)")), {
    path: "/api/admin/login-settings",
    method: "PUT",
    body: {suffix: "manage-7f3k"},
  });
  assert.match(evaluate("confirmation"), /https:\/\/stats\.example\.com\/manage-7f3k/);
  assert.equal(evaluate("url.textContent"), "https://stats.example.com/manage-7f3k");
  assert.equal(evaluate("url.textContent"), "https://stats.example.com/manage-7f3k");
  assert.match(evaluate("notices.at(-1)"), /已保存并立即生效/);
});

test("expired sessions show a signed-out state without revealing the login path", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    const content = {innerHTML: ""};
    document.getElementById = id => id === "content" ? content : null;
    let requests = 0;
    fetch = async () => { requests++; return {ok: false, status: 401, json: async () => ({})}; };
  `);
  await assert.rejects(evaluate('apiResponse("/api/test")'), /登录已过期/);
  assert.equal(evaluate("requests"), 1);
  assert.match(evaluate("content.innerHTML"), /不会自动跳转/);
  assert.match(evaluate("content.innerHTML"), /后台登录地址/);
});

test("runtime limit form saves all five rate limits", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    state.route = "settings";
    const values = {collect: "700", collect_peer: "260000", login: "30", query: "300", export: "20"};
    var notices = [];
    let saved;
    document.getElementById = id => {
      const key = id.replace("runtime-limit-", "");
      return Object.hasOwn(values, key) ? {value: values[key]} : null;
    };
    api = async (path, options) => {
      saved = {path, method: options.method, body: JSON.parse(options.body)};
      return {saved: true};
    };
    refreshRuntimeStatus = async () => {};
    toast = message => notices.push(message);
    const button = {disabled: false, textContent: ""};
    (async () => saveRuntimeLimits({dataset: {}, querySelector: () => button}))();
  `);
  assert.equal(evaluate("saved.path"), "/api/admin/runtime-limits");
  assert.equal(evaluate("saved.method"), "PUT");
  assert.deepEqual(JSON.parse(evaluate("JSON.stringify(saved.body)")), {
    collect_rate_per_minute: 700,
    collect_peer_rate_per_minute: 260000,
    login_rate_per_minute: 30,
    query_rate_per_minute: 300,
    export_rate_per_minute: 20,
  });
  assert.match(evaluate("notices.at(-1)"), /立即生效/);
});

test("限额轮询使用服务端用量，保留当前草稿并同步其他字段", () => {
  const evaluate = frontEnd();
  evaluate(`
    const inputs = {login: {value: "900", defaultValue: "100"}, query: {value: "10", defaultValue: "10"}};
    const values = {};
    document.getElementById = id => inputs[id.replace("runtime-limit-", "")] || null;
    document.querySelector = selector => selector.includes('"login"') ? {
      querySelector(name) { return values[name] ||= {style: {}}; }
    } : null;
    const status = {limits: {login_rate_per_minute: 80, query_rate_per_minute: 50},
      usage: {login: {peak_key_requests: 20, remaining: 60, utilization: 0.25, approved: 31, active_keys: 3, rejected: 2}}};
    updateRuntimeStatusPanel(status);
  `);
  assert.equal(evaluate("inputs.login.value"), "900");
  assert.equal(evaluate("inputs.login.defaultValue"), "80");
  assert.equal(evaluate("inputs.query.value"), "50");
  assert.equal(evaluate('values["[data-runtime-peak]"].textContent'), "20");
  assert.equal(evaluate('values["[data-runtime-effective]"].textContent'), "80");
  assert.equal(evaluate('values["[data-runtime-bar]"].style.width'), "25.0%");
  assert.match(evaluate('values["[data-runtime-caption]"].textContent'), /剩余 60 次/);
  evaluate("delete status.usage.login; updateRuntimeStatusPanel(status)");
  assert.equal(evaluate('values["[data-runtime-peak]"].textContent'), "—");
  assert.match(evaluate('values["[data-runtime-caption]"].textContent'), /暂无/);
});

test("an ordinary owner opening general settings gets their account and audit only", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    const elements = {"settings-link": {dataset: {}}, content: {removeAttribute() {}}, "account-audit": {},
      "settings-body-audit": {dataset: {}, isConnected: true}, "settings-notice-audit": {}};
    const originalGet = document.getElementById;
    document.getElementById = id => elements[id] || originalGet(id);
    const requests = [];
    api = async (path) => {
      requests.push(path);
      return path.endsWith("/bootstrap") ? {user: {username: "owner"}, deployment_admin: false} : {items: []};
    };
    window.location = new URL("https://stats.example.com/settings/general");
    const history = { replaceState(_state, _title, url) { window.location = new URL(url, window.location); } };
    const clearTimeout = () => {};
    populateSiteChrome = setSidebar = closeSiteMenu = () => {};
    updateChrome = renderNavigation;
    init();
  `);
  assert.equal(evaluate("window.location.pathname"), "/settings/account");
  assert.equal(evaluate('elements["settings-link"].dataset.route'), "account");
  assert.match(evaluate('elements["settings-link"].href'), /^\/settings\/account\?/);
  assert.match(evaluate("elements.content.innerHTML"), /account-password-form/);
  assert.doesNotMatch(evaluate("elements.content.innerHTML"), /global-retention-form|runtime-db-password/);
  assert.doesNotMatch(evaluate("elements.content.innerHTML"), /data-settings-tab="(?:retention|aggregation|runtime|connections|ipdb|login)"|admin-login-suffix/);
  assert.match(evaluate("elements.content.innerHTML"), /aria-controls="settings-pane-password"/);
  assert.doesNotMatch(evaluate("elements.content.innerHTML"), />个人账号<|>设置分区</);
  assert.match(evaluate.reportNavigation.innerHTML, /data-nav-key="account"/);
  assert.doesNotMatch(evaluate.reportNavigation.innerHTML, /data-nav-key="settings"/);
  await evaluate('activateSettingsSection("password")');
  assert.deepEqual(Array.from(evaluate("requests")), ["/api/admin/bootstrap"]);
  await evaluate('activateSettingsSection("audit")');
  assert.deepEqual(Array.from(evaluate("requests")), ["/api/admin/bootstrap", "/api/admin/audit"]);
  assert.match(evaluate('elements["account-audit"].innerHTML'), /暂时没有操作记录/);
});

function retentionSettings() {
  const evaluate = frontEnd();
  evaluate(`
    state.route = "settings";
    state.initialized = state.deploymentAdmin = true;
    const fields = {raw: "90", detail: "180", aggregate: "365", ip: "30", visitor: "365"};
    const details = {}, message = {}, title = {}, refresh = {dataset: {}, isConnected: true};
    const elements = {content: {}, "retention-job-title": title, "retention-job-details": details,
      "retention-job-message": message, "retention-job-refresh": refresh, "runtime-db-host": {}};
    for (const [key, value] of Object.entries(fields)) elements["global-retention-" + key] = {value, defaultValue: value};
    for (const key of ["retention", "login", "connections", "runtime", "ipdb", "audit"]) {
      elements["settings-body-" + key] = {dataset: {}, isConnected: true, innerHTML: ""};
      elements["settings-notice-" + key] = {};
    }
    document.getElementById = id => elements[id] || null;
    document.querySelectorAll = selector => selector === "[data-settings-ready]"
      ? Object.values(elements).filter(el => el.dataset?.settingsReady) : [];
    const submit = {}, form = {isConnected: true, querySelector: () => submit};
    const save = () => saveGlobalRetention({target: form});
    const click = () => handleWorkspaceClick({target: {closest: selector => selector === "#retention-job-refresh" ? refresh : null}});
    const requests = [], notices = [];
    const clearTimeout = () => {};
    let confirmed = false, confirmations = 0, version = 0;
    window.confirm = () => { confirmations++; return confirmed; };
    toast = text => notices.push(text);
    let policy = {raw_event_retention_days: 90, detail_retention_days: 180, aggregate_retention_days: 365,
      ip_fact_retention_days: 30, visitor_retention_days: 365};
    const scheduled = {status: "scheduled", scheduled_at: "2026-12-02T04:05:06Z", finished_at: null, deleted_rows: 0};
    let readJob = id => ({...scheduled, id});
    api = async (path, options = {}) => {
      requests.push((options.method || "GET") + " " + path);
      if (path === "/api/admin/global-settings") {
        if (options.method === "PUT") {
          policy = JSON.parse(options.body);
          version++;
          return {retention: policy, config_version: version, job_id: version};
        }
        return {retention: policy, config_version: version};
      }
      if (path === "/api/admin/runtime-settings" || path === "/api/admin/ipdb-updates") return {};
      if (path === "/api/admin/runtime-status") return {
        limits: {collect_rate_per_minute: 600, collect_peer_rate_per_minute: 240000,
          login_rate_per_minute: 20, query_rate_per_minute: 240, export_rate_per_minute: 12},
        usage: {}, queue: {}, counts: {}, process: {}, updated_at: "2026-12-06T08:00:00Z"
      };
      if (path.startsWith("/api/admin/retention-jobs/")) return readJob(Number(path.split("/").pop()));
      throw new Error("Unexpected API: " + path);
    };
  `);
  return evaluate;
}

function controlAPI(evaluate, name = "api") {
  const calls = [];
  evaluate("fn => " + name + " = fn")((path, options = {}) =>
    new Promise((resolve, reject) => calls.push({path, options, resolve, reject})));
  return calls;
}

test("shared settings config never holds up connections or overwrites the section selected meanwhile", async () => {
  const evaluate = retentionSettings();
  const calls = controlAPI(evaluate);
  const retention = evaluate("renderSettingsView()");
  const login = evaluate('activateSettingsSection("login")');
  const connections = evaluate('activateSettingsSection("connections")');
  assert.deepEqual(calls.map(c => c.path), ["/api/admin/global-settings", "/api/admin/runtime-settings"]);
  assert.equal(calls[0].options.signal.aborted, false);
  calls[1].resolve({database: {host: "configured-db"}});
  await new Promise(setImmediate);
  assert.match(evaluate('elements["settings-body-connections"].innerHTML'), /configured-db/);
  assert.equal(evaluate('elements["settings-notice-connections"].hidden'), true);
  const revisit = evaluate('elements["runtime-db-host"].value = "draft"; activateSettingsSection("login")');
  calls[0].resolve({retention: evaluate("policy"), admin_login: {suffix: "saved-login"}, config_version: 0,
    runtime: {runtime_config_path: "/example/config"}});
  await Promise.all([retention, login, connections, revisit]);
  assert.equal(evaluate('elements["settings-body-retention"].innerHTML'), "");
  assert.match(evaluate('elements["settings-body-login"].innerHTML'), /saved-login/);
  await evaluate('elements["runtime-config-path"] = {}; activateSettingsSection("connections")');
  assert.equal(evaluate('elements["runtime-config-path"].textContent'), "/example/config");
  assert.equal(evaluate('elements["runtime-db-host"].value'), "draft");
  await evaluate('activateSettingsSection("retention")');
  assert.match(evaluate('elements["settings-body-retention"].innerHTML'), /global-retention-form/);
  assert.equal(calls.length, 2);
});

test("a failed connection config note can be retried without reloading the form", async () => {
  const evaluate = retentionSettings();
  const calls = controlAPI(evaluate);
  const load = evaluate('activateSettingsSection("connections")');
  calls[0].resolve({database: {host: "db"}});
  await new Promise(setImmediate);
  calls[1].reject(new Error("读取配置路径失败"));
  await load;
  assert.match(evaluate('elements["settings-notice-connections"].innerHTML'), /读取配置路径失败.*重试/);
  const retry = evaluate('elements["runtime-config-path"] = {}; elements["runtime-db-host"].value = "draft"; refreshSettingsSection(true)');
  assert.strictEqual(evaluate("refreshSettingsSection(true)"), retry);
  calls[2].resolve({runtime: {runtime_config_path: "/custom/settings"}});
  await retry;
  assert.deepEqual(calls.map(c => c.path), ["/api/admin/runtime-settings", "/api/admin/global-settings", "/api/admin/global-settings"]);
  assert.equal(evaluate('elements["runtime-db-host"].value'), "draft");
  assert.equal(evaluate('elements["runtime-config-path"].textContent'), "/custom/settings");
  assert.equal(evaluate('elements["settings-notice-connections"].hidden'), true);
});

test("settings polling and retries belong only to the visible pane and discard late replies", async () => {
  const evaluate = retentionSettings();
  evaluate(`
    const timers = new Map();
    let timerID = 0;
    window.setInterval = window.setTimeout = (fn, ms) => { timers.set(++timerID, {fn, ms}); return timerID; };
    window.clearInterval = window.clearTimeout = id => timers.delete(id);
    const ipStatus = {}, ipButton = {};
    elements["ipdb-update-panel"] = {isConnected: true, dataset: {},
      querySelector: selector => selector === "#ipdb-update-status" ? ipStatus : selector === "#ipdb-interval" ? null : ipButton};
  `);
  const calls = controlAPI(evaluate);
  const initial = evaluate("renderSettingsView()");
  const runtime = evaluate('activateSettingsSection("runtime")');
  assert.equal(calls[0].options.signal.aborted, true);
  calls[1].reject(new Error("限额暂不可用"));
  await runtime;
  assert.match(evaluate('elements["settings-notice-runtime"].innerHTML'), /限额暂不可用.*重试/);
  const retry = evaluate("refreshSettingsSection(true)");
  calls[2].resolve({counts: {sites: 19}});
  await retry;
  assert.deepEqual(Array.from(evaluate("[...timers.values()].map(t => t.ms)")), [10000]);
  const polling = evaluate("[...timers.values()][0].fn(); settingsRead.pending");
  const ip = evaluate('activateSettingsSection("ipdb")');
  assert.equal(calls[3].options.signal.aborted, true);
  assert.equal(evaluate("timers.size"), 0);
  calls[4].resolve({version: "visible-version", running: true});
  await ip;
  assert.deepEqual(Array.from(evaluate("[...timers.values()].map(t => t.ms)")), [1500]);
  calls[3].resolve({counts: {sites: 999}});
  calls[0].resolve({retention: {}, config_version: 42});
  await Promise.all([initial, polling]);
  assert.equal(evaluate("state.runtimeStatus.counts.sites"), 19);
  assert.equal(evaluate("state.globalSettings"), null);
  const oldTick = evaluate("[...timers.values()][0].fn");
  oldTick();
  const hidden = evaluate("settingsRead.pending");
  evaluate("document.hidden = true");
  evaluate.documentEvents.visibilitychange();
  assert.equal(calls[5].options.signal.aborted, true);
  assert.equal(evaluate("timers.size"), 0);
  oldTick();
  assert.equal(calls.length, 6);
  evaluate("document.hidden = false");
  evaluate.documentEvents.visibilitychange();
  const resumed = evaluate("settingsRead.pending");
  calls[6].resolve({version: "new-version", running: false});
  calls[5].resolve({version: "obsolete", running: true});
  await Promise.all([resumed, hidden]);
  assert.match(evaluate("ipStatus.innerHTML"), /new-version/);
  assert.deepEqual(Array.from(evaluate("[...timers.values()].map(t => t.ms)")), [30000]);
  evaluate.windowEvents.pagehide();
  oldTick();
  assert.equal(evaluate("timers.size"), 0);
  assert.deepEqual(calls.map(c => c.path.split("/").pop()), [
    "global-settings", "runtime-status", "runtime-status", "runtime-status", "ipdb-updates", "ipdb-updates", "ipdb-updates",
  ]);
});

test("saving retention shows its job, respects unlimited values and confirms shortening", async () => {
  const evaluate = retentionSettings();
  await evaluate("renderSettingsView()");
  assert.match(evaluate("message.textContent"), /当前没有需要执行的清理任务/);
  assert.deepEqual(Array.from(evaluate("requests")), ["GET /api/admin/global-settings"]);
  await evaluate('elements["global-retention-aggregate"].value = "179"; save()');
  assert.match(evaluate("notices.at(-1)"), /有限.*不能短于访问会话明细/);
  assert.equal(evaluate("requests.length"), 1);
  await evaluate('elements["global-retention-aggregate"].value = elements["global-retention-visitor"].value = "0"; save()');
  assert.equal(evaluate("policy.aggregate_retention_days"), 0);
  assert.equal(evaluate("policy.visitor_retention_days"), 0);
  assert.equal(evaluate("confirmations"), 0);
  assert.equal(evaluate("requests.at(-1)"), "GET /api/admin/retention-jobs/1");
  assert.match(evaluate("details.innerHTML"), /等待执行/);
  assert.match(evaluate("details.innerHTML"), /已清理数据行数<\/dt><dd>0</);
  await evaluate('elements["global-retention-aggregate"].value = "180"; save()');
  assert.equal(evaluate("confirmations"), 1);
  assert.equal(evaluate("version"), 1);
  await evaluate("confirmed = true; save()");
  assert.equal(evaluate("policy.aggregate_retention_days"), 180);
  assert.match(evaluate("title.textContent"), /#2$/);
});

test("reopening loads the saved job and manual refresh keeps drafts and distinguishes terminal states", async () => {
  for (const [status, label] of [["complete", "清理完成"], ["failed", "清理失败，请查看错误详情"], ["superseded", "已被新的保留设置替代"]]) {
    const evaluate = retentionSettings();
    await evaluate('version = 42; readJob = id => ({...scheduled, id, status: "running", deleted_rows: 3}); renderSettingsView()');
    assert.equal(evaluate("requests.at(-1)"), "GET /api/admin/retention-jobs/42");
    assert.match(evaluate("details.innerHTML"), /正在清理/);
    await evaluate(`
      elements["global-retention-detail"].value = "200";
      elements["runtime-db-host"].value = "draft.test";
      const originalPage = elements.content.innerHTML;
      readJob = () => { throw new Error("暂不可用"); };
      click();
    `);
    assert.match(evaluate("message.textContent"), /读取失败.*当前仍显示上次结果.*暂不可用/);
    assert.match(evaluate("details.innerHTML"), /正在清理/);
    await evaluate(`readJob = id => ({...scheduled, id, status: ${JSON.stringify(status)}, deleted_rows: 17,
      finished_at: "2026-12-02T05:06:07Z", error: ${status === "failed" ? '"<batch>"' : '""'}}); click()`);
    const progress = evaluate("details.innerHTML");
    assert.ok(progress.includes(label));
    assert.match(progress, /已清理数据行数<\/dt><dd>17</);
    assert.match(progress, /完成时间<\/dt><dd>[^<]+</);
    if (status === "failed") assert.match(progress, /错误详情：&lt;batch&gt;/);
    assert.equal(evaluate("message.textContent"), "");
    assert.equal(evaluate("elements.content.innerHTML === originalPage"), true);
    assert.equal(evaluate('elements["global-retention-detail"].value'), "200");
    assert.equal(evaluate('elements["runtime-db-host"].value'), "draft.test");
    assert.deepEqual(Array.from(evaluate("requests.slice(1)")), Array(3).fill("GET /api/admin/retention-jobs/42"));
  }
});

test("late retention responses cannot overwrite a new save or a detached settings view", async () => {
  const evaluate = retentionSettings();
  await evaluate("version = 7; renderSettingsView()");
  await evaluate(`
    let release;
    readJob = () => new Promise(resolve => { release = resolve; });
    const old = click();
    click();
  `);
  assert.equal(evaluate('requests.filter(path => path.endsWith("/7")).length'), 2);
  await evaluate(`
    readJob = id => ({...scheduled, id, status: "running", deleted_rows: 8});
    elements["global-retention-raw"].value = "100";
    save();
  `);
  await evaluate('release({...scheduled, id: 7, status: "superseded"}); old');
  assert.match(evaluate("title.textContent"), /#8$/);
  assert.match(evaluate("details.innerHTML"), /正在清理/);
  await evaluate(`
    readJob = () => new Promise(resolve => { release = resolve; });
    const leaving = click();
    refresh.isConnected = false;
    release({...scheduled, id: 8, status: "failed"});
    leaving;
  `);
  assert.match(evaluate("details.innerHTML"), /正在清理/);
});

test("restoring cached settings picks up another tab's job while preserving the form", async () => {
  const evaluate = retentionSettings();
  await evaluate("renderSettingsView()");
  evaluate('elements["global-retention-detail"].value = "220"');
  evaluate.windowEvents.pagehide();
  await evaluate("version = 12; click()");
  assert.equal(evaluate("requests.length"), 1);
  assert.equal(evaluate('elements["settings-body-retention"].hidden'), true);
  await evaluate.windowEvents.pageshow({persisted: true});
  assert.deepEqual(Array.from(evaluate("requests.slice(1)")), [
    "GET /api/admin/global-settings", "GET /api/admin/retention-jobs/12",
  ]);
  assert.match(evaluate("title.textContent"), /#12$/);
  assert.equal(evaluate('elements["settings-body-retention"].hidden'), false);
  assert.equal(evaluate('elements["global-retention-detail"].value'), "220");
});

test("a save completed during page restore invalidates the earlier config read without losing new edits", async () => {
  const evaluate = retentionSettings();
  await evaluate("renderSettingsView()");
  const calls = controlAPI(evaluate);
  const saved = evaluate('elements["global-retention-raw"].value = "91"; save()');
  evaluate('elements["global-retention-detail"].value = "210"');
  evaluate.windowEvents.pagehide();
  const restored = evaluate.windowEvents.pageshow({persisted: true});
  const policy = JSON.parse(calls[0].options.body);
  calls[0].resolve({retention: policy, config_version: 5, job_id: 5});
  await saved;
  assert.equal(calls[1].options.signal.aborted, true);
  const fresh = evaluate("settingsRead.pending");
  calls[1].resolve({retention: {}, config_version: 4});
  calls[2].resolve({retention: {...policy, raw_event_retention_days: 92}, config_version: 6});
  await new Promise(setImmediate);
  assert.deepEqual(calls.map(call => call.path), ["/api/admin/global-settings", "/api/admin/global-settings",
    "/api/admin/global-settings", "/api/admin/retention-jobs/6"]);
  calls[3].resolve({status: "complete", deleted_rows: 2});
  await Promise.all([restored, fresh]);
  assert.match(evaluate("title.textContent"), /#6$/);
  assert.equal(evaluate('elements["global-retention-raw"].value'), "92");
  assert.equal(evaluate('elements["global-retention-detail"].value'), "210");
});

const trackerScript = readFileSync(resolve(__dirname, "../web/tracker.js"), "utf8");

test("embedded tracker search rules match the collector registry", () => {
  assert.equal(require("./sync-search-rules.cjs")(trackerScript), trackerScript, "go generate ./internal/searchref");
});

test("password changes validate UTF-8 bytes at both boundaries", async () => {
  const evaluate = frontEnd();
  evaluate(`
    let candidate;
    const sent = [], messages = [];
    document.getElementById = id => id === "content" ? {innerHTML: ""} :
      id.startsWith("password-") ? { value: id === "password-current" ? "current" : candidate } : null;
    api = async (_url, init) => { sent.push(JSON.parse(init.body).new_password); };
    toast = message => messages.push(message);
    window.location = { replace() {} };
    const formEvent = { target: { querySelector() { return {}; } } };
  `);
  for (const value of ["x".repeat(7), "密".repeat(3), "密".repeat(24), "密".repeat(24) + "a"]) {
    await evaluate(`candidate = ${JSON.stringify(value)}; changePassword(formEvent)`);
  }
  assert.deepEqual(Array.from(evaluate("sent")), ["密".repeat(3), "密".repeat(24)]);
  assert.equal(evaluate('messages.filter(m => m.includes("8 至 72 字节")).length'), 2);
});

test("API errors expose request ids and malformed cookies remain readable", async () => {
  const evaluate = frontEnd();
  evaluate(`
    fetch = async () => ({
      status: 500,
      ok: false,
      json: async () => ({message: "服务暂时不可用", request_id: "request-123"})
    });
    document.cookie = "gostat_csrf=%E0%A4%A";
  `);
  await assert.rejects(evaluate('apiResponse("/api/test")'), /请求编号：request-123/);
  assert.equal(evaluate('readCookie("gostat_csrf")'), "%E0%A4%A");
});

function runTracker(options = {}) {
  const requests = [], storageCalls = [], events = {};
  const stored = { ...(options.storage || {}) };
  const attributes = { "data-site-key": "test-site", ...options.attributes };
  let cookie = options.cookie || "";
  const document = {
    currentScript: { src: "https://stats.example.test/assets/tracker.js", getAttribute: key => attributes[key] ?? null },
    title: options.title || "Page", referrer: options.referrer || "", referrerPolicy: options.policy || "",
    documentElement: { scrollHeight: 600 },
    addEventListener(name, fn) { events[name] = fn; },
  };
  Object.defineProperty(document, "cookie", {
    get() { return cookie; },
    set(value) {
      const name = String(value).split("=")[0];
      const kept = cookie.split(";").map(part => part.trim()).filter(part => part && part.split("=")[0] !== name);
      cookie = [...kept, String(value)].join("; ");
    },
  });
  const window = {
    screen: { width: 640, height: 480 }, innerHeight: 480, scrollY: 0,
    addEventListener(name, fn) { events[name] = fn; }, ...options.window,
  };
  const storage = {
    getItem(key) {
      storageCalls.push(key);
      if (options.storageError) throw new Error("storage blocked");
      return Object.hasOwn(stored, key) ? stored[key] : null;
    },
    setItem(key, value) {
      storageCalls.push(key);
      if (options.storageError) throw new Error("storage blocked");
      stored[key] = String(value);
    },
  };
  const navigator = {
    language: "zh-CN",
    sendBeacon(endpoint, body) {
      requests.push({ transport: "beacon", endpoint, body });
      if (options.beacon === "throw") throw new Error("unavailable");
      return options.beacon !== false;
    }, ...options.navigator,
  };
  const location = new URL(options.url || "https://site.example.test/article");
  const fetch = (endpoint, init) => {
    requests.push({ transport: "fetch", endpoint, ...init });
    return Promise.resolve();
  };
  runInContext(trackerScript, createContext({ document, window, location, navigator, localStorage: storage, sessionStorage: storage, fetch, URL, TextDecoder, Date: options.Date || Date }));
  return { requests, storageCalls, events, window, document, storage: stored };
}

test("tracker respects privacy signals before accessing storage or sending events", () => {
  for (const options of [
    { navigator: { doNotTrack: "1" } }, { navigator: { globalPrivacyControl: true } },
    { window: { gostatOptOut: true } }, { attributes: { "data-opt-out": "true" } },
  ]) {
    const { requests, storageCalls, events } = runTracker(options);
    assert.deepEqual([requests, storageCalls, Object.keys(events)], [[], [], []]);
  }
  const tracker = runTracker();
  tracker.window.gostatOptOut = true;
  tracker.events.pagehide();
  assert.equal(tracker.requests.length, 1);
});

test("tracker falls back to fetch with the same event and sends only one leave", () => {
  for (const beacon of [false, "throw"]) {
    const { requests, document, events } = runTracker({ beacon });
    document.visibilityState = "hidden";
    events.visibilitychange();
    events.pagehide();
    assert.deepEqual(requests.map(r => r.transport), ["beacon", "fetch", "beacon", "fetch"]);
    assert.equal(requests[0].body, requests[1].body);
    assert.equal(requests[2].body, requests[3].body);
    const [view, leave] = [requests[1], requests[3]].map(r => JSON.parse(r.body));
    assert.deepEqual([view.event_name, leave.event_name], ["page_view", "page_leave"]);
    assert.equal(view.page_view_id, leave.page_view_id);
    assert.notEqual(view.event_id, leave.event_id);
    assert.equal(requests[1].keepalive, true);
    assert.equal(requests[1].credentials, "omit");
  }
  assert.deepEqual(runTracker().requests.map(r => r.transport), ["beacon"]);
});

test("tracker records a new page view when the browser restores a cached page", () => {
  let clock = Date.now();
  class TrackerDate extends Date {
    static now() { return clock; }
  }
  const { requests, events } = runTracker({ Date: TrackerDate, referrer: "https://www.google.com/" });
  events.pageshow?.({ persisted: false });
  clock += 2000;
  events.pagehide({ persisted: true });
  clock += 31 * 60 * 1000;
  events.pageshow?.({ persisted: true });
  clock += 3000;
  events.pagehide({ persisted: false });

  const payloads = requests.map(request => JSON.parse(request.body));
  assert.deepEqual(payloads.map(event => event.event_name), ["page_view", "page_leave", "page_view", "page_leave"]);
  const [view, leave, restored, restoredLeave] = payloads;
  assert.equal(view.referrer, "https://www.google.com/");
  assert.equal(restored.referrer, "");
  assert.equal(view.page_view_id, leave.page_view_id);
  assert.equal(restored.page_view_id, restoredLeave.page_view_id);
  assert.notEqual(view.page_view_id, restored.page_view_id);
  assert.equal(view.visitor_id, restored.visitor_id);
  assert.notEqual(view.session_id, restored.session_id);
  assert.equal(restoredLeave.duration_ms, 3000);
});

test("tracker strips page secrets and keeps only allowlisted search terms", () => {
  const url = "https://site.example.test/article?token=page-secret#fragment";
  for (const [referrer, want] of [
    ["https://user:pass@www.google.com/search?q=maps&token=private#ignore", "https://www.google.com/search?q=maps"],
    ["https://www.google.com.example.test/search?q=maps", "https://www.google.com.example.test/search"],
    ["https://www.bing.com/search?q=reader%40example.test", "https://www.bing.com/search"],
    ["https://www.baidu.com/s?wd=13800000000", "https://www.baidu.com/s"],
    ["https://www.sogou.com/web?query=blue+sky&tracking=x", "https://www.sogou.com/web?query=blue+sky"],
  ]) {
    const { requests } = runTracker({ url, referrer, policy: "unsafe-url" });
    assert.equal(requests.length, 1);
    assert.equal(requests[0].transport, "fetch");
    assert.equal(requests[0].referrerPolicy, "no-referrer");
    assert.equal(requests[0].endpoint, "https://stats.example.test/api/collect");
    const body = JSON.parse(requests[0].body);
    assert.equal(body.url, "https://site.example.test/article");
    assert.equal(body.referrer, want);
    assert.doesNotMatch(requests[0].body, /private|page-secret|fragment/);
  }
  assert.equal(runTracker({ url, policy: "no-referrer" }).requests[0].transport, "beacon");
});

test("tracker preserves safe campaign search parameters", () => {
  const { requests } = runTracker({
    url: "https://site.example.test/landing?utm_source=baidu&utm_term=%E7%BB%9F%E8%AE%A1&token=private",
  });
  const body = JSON.parse(requests[0].body);
  assert.equal(body.path, "/landing");
  assert.match(body.url, /utm_source=baidu/);
  assert.match(body.url, /utm_term=%E7%BB%9F%E8%AE%A1/);
  assert.doesNotMatch(body.url, /token=private/);
  const landing = new URL("https://site.example.test/landing");
  for (const [key, value] of Object.entries({utm_source: "baidu", utm_term: "reader@example.test", utm_keyword: "13800000000", utm_medium: "token=private"})) {
    landing.searchParams.set(key, value);
  }
  const tracker = runTracker({url: landing.href});
  tracker.events.pagehide();
  assert.equal(tracker.requests.length, 2);
  for (const sent of tracker.requests) assert.equal(JSON.parse(sent.body).url, "https://site.example.test/landing?utm_source=baidu");
});

test("tracker and collector use the same mobile search referrer contract", () => {
  const cases = JSON.parse(readFileSync(resolve(__dirname, "../internal/ingest/testdata/search_referrers.json"), "utf8"));
  for (const {url, key, term} of cases) {
    const { requests, events } = runTracker({referrer: url, url: "https://site.example.test/landing?q=not-the-term"});
    events.pagehide();
    assert.equal(requests.length, 2, url);
    let want = "";
    if (url) {
      const ref = new URL(url);
      ref.hash = ref.search = "";
      if (key) ref.searchParams.set(key, term);
      want = ref.href;
    }
    for (const request of requests) assert.equal(JSON.parse(request.body).referrer, want, url);
  }
  for (const length of [255, 256]) {
    const term = "𠮷".repeat(length);
    const referrer = "https://m.baidu.com/s?word=" + encodeURIComponent(term);
    const { requests } = runTracker({referrer});
    assert.equal(JSON.parse(requests[0].body).referrer, length === 255 ? referrer : "https://m.baidu.com/s");
  }
});

test("tracker replaces corrupt stored identities and bounds page titles", () => {
  const siteKey = "test-site";
  const { requests } = runTracker({
    title: "长".repeat(500),
    storage: {
      [`gostat:visitor:${siteKey}`]: "bad id with spaces",
      [`gostat:session:${siteKey}`]: "also invalid!",
      [`gostat:session:${siteKey}:at`]: "not-a-timestamp",
    },
  });
  const body = JSON.parse(requests[0].body);
  assert.match(body.visitor_id, /^[A-Za-z0-9._:-]{1,64}$/);
  assert.match(body.session_id, /^[A-Za-z0-9._:-]{1,64}$/);
  assert.equal(body.title.length, 160);
});

test("tracker sends the persistent visitor creation time", () => {
  const siteKey = "test-site";
  const created = Date.parse("2026-11-01T08:00:00Z");
  class TrackerDate extends Date {
    static now() { return Date.parse("2026-12-09T08:00:00Z"); }
  }
  const { requests, storage } = runTracker({
    Date: TrackerDate,
    storage: {
      [`gostat:visitor:${siteKey}`]: "visitor-created-test",
      [`gostat:visitor-first:${siteKey}`]: String(created),
    },
  });
  const body = JSON.parse(requests[0].body);
  assert.equal(body.visitor_created_at, new Date(created).toISOString());
  assert.equal(storage[`gostat:visitor-first:${siteKey}`], String(created));
});

test("tracker falls back to first-party cookies when browser storage is blocked", () => {
  const visitor = "a".repeat(32);
  const session = "b".repeat(32);
  const now = Date.now();
  const tracker = runTracker({
    storageError: true,
    cookie: `gostat_v_test-site=${visitor}; gostat_s_test-site=${session}; gostat_s_test-site_at=${now}`,
  });
  const body = JSON.parse(tracker.requests[0].body);
  assert.equal(body.visitor_id, visitor);
  assert.equal(body.session_id, session);
  assert.match(tracker.document.cookie, new RegExp(`gostat_v_test-site=${visitor}`));
  assert.match(tracker.document.cookie, new RegExp(`gostat_s_test-site=${session}`));
  assert.match(tracker.document.cookie, /SameSite=Lax/);
  assert.match(tracker.document.cookie, /Secure/);
});

test("tracker recovers the visitor from a valid cookie when local storage is corrupt", () => {
  const result = runTracker({
    storage: { "gostat:visitor:test-site": "invalid visitor" },
    cookie: "gostat_v_test-site=original-visitor",
  });
  assert.equal(JSON.parse(result.requests[0].body).visitor_id, "original-visitor");
  assert.equal(result.storage["gostat:visitor:test-site"], "original-visitor");
});

test("tracker resumes the freshest complete session across tabs", () => {
  const now = Date.now();
  const minute = 60 * 1000;
  for (const [localAt, sharedAt, expected] of [
    [now - 31 * minute, now - minute, "shared"],
    [now - 2 * minute, now - minute, "shared"],
    [now - minute, now - 2 * minute, "tab"],
    [null, now - minute, "shared"],
    [now + minute, now - minute, "shared"],
    [now - minute, now - minute, "shared"],
  ]) {
    const result = runTracker({
      storage: { "gostat:session:test-site": "tab", "gostat:session:test-site:at": localAt },
      cookie: `gostat_s_test-site=shared; gostat_s_test-site_at=${sharedAt}`,
    });
    assert.equal(JSON.parse(result.requests[0].body).session_id, expected);
    assert.equal(result.storage["gostat:session:test-site"], expected);
    assert.match(result.document.cookie, new RegExp(`gostat_s_test-site=${expected};`));
  }
});

test("overview uses the selected range and distinguishes missing values from zero", () => {
  const evaluate = frontEnd();
  const report = evaluate(`renderOverview({ summary: { ip: 42 }, overview: { today: { ip: 999 } } })`);
  assert.match(report, /class="summary-strip"[^]*?data-summary-metric="ip"[^]*?<strong>42<\/strong>/);
  assert.match(report, /访客数（UV）/);
  assert.match(report, /独立 IP/);
  assert.match(report, /访问次数/);
  assert.match(report, /UV<\/b>按匿名访客 ID 去重/);
  assert.match(report, /IP<\/b>按网络出口地址去重/);
  assert.equal((report.match(/id="date-range-form"/g) || []).length, 1);
  assert.doesNotMatch(report, /aria-label="分析快捷入口"/);
  assert.equal(evaluate("number(undefined)"), "—");
  assert.equal(evaluate("number(0)"), "0");
});

test("概况流量表在跳出率可用时显示百分比，缺失时显示破折号", () => {
  const evaluate = frontEnd();
  const available = evaluate(`todayTrafficTable({today: {bounce_rate_available: true, bounce_rate: 0.5}})`);
  assert.match(available, /data-traffic-row="today"[^]*?data-field="bounce_rate"[^]*?<strong>50%<\/strong>/);
  const unavailable = evaluate(`todayTrafficTable({today: {bounce_rate_available: false, bounce_rate: 0.5}})`);
  assert.match(unavailable, /data-traffic-row="today"[^]*?data-field="bounce_rate"[^]*?<strong>—<\/strong>/);
  const duration = evaluate(`todayTrafficTable({today: {bounce_rate_available: false, avg_duration: 12.5}})`);
  assert.match(duration, /data-traffic-row="today"[^]*?data-field="avg_duration"[^]*?<strong>12.5 秒<\/strong>/);
});

test("site-local date presets ignore the browser time zone", () => {
  const evaluate = frontEnd();
  evaluate(`Date = class extends Date {
    constructor(...args) { super(...(args.length ? args : ["2026-12-02T02:00:00Z"])); }
  };
  state.site.timezone = "America/Los_Angeles";
  setPreset("today", false);`);
  assert.equal(evaluate("state.range.start"), "2026-12-01");
  assert.equal(evaluate('validRange("2026-01-01", "2027-02-01")'), false);
  assert.equal(evaluate('validRange("2024-02-29", "2024-02-29")'), true);
});

test("网站概况按已分类访客展示新老分布，不把未覆盖时段当成零", () => {
  const evaluate = frontEnd();
  const card = evaluate('overviewVisitorDistribution({new_visitors: 3, old_visitors: 1}, {}, {uv: 7})');
  assert.match(card, /新访客[^]*?75.00%/);
  assert.match(card, /老访客[^]*?25.00%/);
  const missing = evaluate('overviewVisitorDistribution({new_visitors: 0, old_visitors: 0}, {}, {uv: 7})');
  assert.match(missing, /访客分类的数据不可用/);
  assert.doesNotMatch(missing, /0.00%/);
  assert.match(evaluate('renderOverview({overview: {new_visitors: 0, old_visitors: 0}, summary: {uv: 0}})'), /没有已分类访客/);
});

test("概况使用最近可核实的部分日证据，不把未识别老访客显示为零", () => {
  const evaluate = frontEnd();
  evaluate('state.range = {start: "2026-12-09", end: "2026-12-09"}');
  const days = [{
    start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z", state: "partial",
    new_visitors: 6331, old_visitors: 0, unclassified_visitors: 64316,
  }];
  const card = evaluate(`overviewVisitorDistribution({}, {"overview.new_visitors": "detail_coverage_unavailable"}, {uv: 70647}, ${JSON.stringify(days)})`);
  assert.match(card, /6,331/);
  assert.match(card, /64,316/);
  assert.match(card, /统计日期/);
  assert.match(card, /<td>—<\/td>/);
  assert.doesNotMatch(card, /访客分类的数据不可用/);
});

test("无法按周期区分访客时按日列出可核实人数，日期使用站点时区", () => {
  const evaluate = frontEnd();
  evaluate('state.site.timezone = "Asia/Shanghai"; state.route = "visitor"');
  const payload = {unavailable: {rows: "detail_coverage_unavailable"}, visitor_days: [
    {start: "2026-12-06T16:00:00Z", state: "partial", new_visitors: 2, old_visitors: 8, unclassified_visitors: 3},
    {start: "bad", new_visitors: 0, old_visitors: 0},
    {start: "2026-12-08T16:00:00Z", state: "complete", new_visitors: 0, old_visitors: 3, unclassified_visitors: 0},
    {start: "2026-12-09T16:00:00Z", new_visitors: 5},
  ]};
  const html = evaluate(`reportListPanel(${JSON.stringify(payload)}, ROUTES.visitor)`);
  assert.match(html, /首次来访记录覆盖不完整/);
  assert.match(html, /未分类通常来自旧统计代码/);
  assert.match(html, /<td>2026-12-09<\/td>[^]*<td>2026-12-07<\/td>/);
  assert.ok(html.includes("<td>0</td><td>3</td><td>0</td>"));
  assert.doesNotMatch(html, /<select/);
  const partial = evaluate(`visitorDaysTable([{start:"2026-12-06T16:00:00Z", state:"partial", new_visitors:2, old_visitors:8, unclassified_visitors:3}])`);
  assert.ok(partial.includes("<td>2</td><td>8</td><td>3</td>"));
  assert.match(partial, /未分类访客/);
  assert.doesNotMatch(html, /2026-12-10|100.00%|>bad</);
  assert.doesNotMatch(evaluate('visitorCoverageDetail({unavailable: {rows:"detail_coverage_unavailable"}})'), /visitor-day-select/);
  assert.match(evaluate('visitorCoverageDetail({unavailable: {rows:"detail_coverage_unavailable"}})'), /最新统计代码/);
  assert.doesNotMatch(evaluate('visitorCoverageDetail({unavailable: {rows:"joint_dimension_unavailable"}})'), /首次来访/);
});

test("overview renders the yesterday cutoff metrics and describes archived estimates", () => {
  const evaluate = frontEnd();
  const html = evaluate(`renderOverview({summary: {coverage: {state: "partial", accuracy: "estimated", reason: "archived_ip"}},
    overview: {yesterday_at_now_end: "2026-11-06T08:15:00Z", yesterday_at_now: {pv: 23, uv: 13, ip: 11}}})`);
  assert.match(html, /data-traffic-row="yesterday_at_now"[^]*?<strong>13<\/strong>[^]*?<strong>11<\/strong>[^]*?<strong>23<\/strong>/);
  assert.match(html, /历史归档估算/);
  assert.doesNotMatch(html, /按日累计|暂无同口径数据/);
  assert.match(evaluate('periodCountNote({state:"partial",accuracy:"estimated",reason:"daily_cohort_estimate"})'), /跨日新老访客按每日新增人数与周期 UV 估算/);
  assert.equal(evaluate('periodCountNote({state:"complete",accuracy:"exact"})'), "");
});

test("overview requests dashboard rankings and preserves regional tooltip metrics", () => {
  const evaluate = frontEnd();
  assert.equal(new URLSearchParams(evaluate('state.route = "overview"; reportQuery()')).get("view"), "dashboard");
  const html = evaluate(`renderOverview({overview: {
    rankings: {top_pages: [{key:"https://example.com/guide", label:"访问指南", pv:37, visits:4, share:0.25}]},
    regions: [{key:"杭州", label:"杭州", pv:27, uv:9, ip:3, visits:14, share:0.5}]
  }})`);
  assert.match(html, /访问指南[^]*?https:\/\/example\.com\/guide[^]*?<td>37<\/td>[^]*?25\.00%/);
  assert.match(html, /杭州[^]*?独立 IP[^]*?3[^]*?访问次数[^]*?14/);
  assert.equal(new URLSearchParams(evaluate('state.route = "pages"; reportQuery()')).get("view"), "table");
});

test("概况只提示缺数的行，昨日此时缺数不隐藏今日预测", () => {
  const evaluate = frontEnd();
  const report = evaluate(`renderOverview({overview: {forecast: {pv: 27}, yesterday_at_now_end: "2026-11-06T08:15:00Z", yesterday_at_now: {pv: 0}},
    unavailable: {"overview.yesterday_at_now": "detail_coverage_unavailable"}})`);
  assert.match(report, /昨日此时的数据不可用。该时段的明细覆盖不足/);
  assert.doesNotMatch(report, /当前筛选的数据不可用|昨日此时统计至/);
  assert.match(report, /预计今日按今天已过时段的流量推算/);
  assert.match(report, /data-traffic-row="yesterday_at_now"[^]*?<strong>—<\/strong>/);
  const forecastOnly = evaluate(`renderOverview({overview: {forecast: {pv: 27}}})`);
  assert.match(forecastOnly, /data-traffic-row="forecast"[^]*?data-field="pv"[^]*?<strong>27<\/strong>/);
  const both = evaluate(`renderOverview({unavailable: {"overview.today": "detail_coverage_unavailable", "overview.forecast": "detail_coverage_unavailable"}})`);
  assert.match(both, /今日、预计今日的数据不可用/);
  assert.doesNotMatch(both, /预计今日按今天已过时段的流量推算/);
});

test("概况标记昨日此时的去重估算上界，避免高于昨日全天值", () => {
  const evaluate = frontEnd();
  const report = evaluate(`renderOverview({overview: {
    yesterday_at_now_end: "2026-11-06T08:15:00Z",
    yesterday_at_now: {pv: 23, uv: 13, ip: 11, coverage: {state: "partial", accuracy: "estimated", reason: "daily_hll_upper_bound"}}
  }})`);
  assert.match(report, /昨日此时的 UV 和独立 IP 为估算上界，不会高于昨日全天去重值/);
  assert.match(report, /data-traffic-row="yesterday_at_now"[^]*?<strong>13<\/strong>[^]*?<strong>11<\/strong>/);
});

test("only table routes request view=table and their full render never reads series", () => {
  const evaluate = frontEnd();
  const table = ["source-overview", "engine", "external", "referrer", "referrer-path", "keywords", "source-rise",
    "pages", "hotspot", "landing", "domains", "browser", "device", "os", "visitor", "region", "isp", "language", "resolution", "ip"];
  const noSeries = ["visits", "recent-search", "spider", "loyalty", "activity"];
  const series = ["overview", "trend", "realtime"];
  assert.deepEqual(Array.from(evaluate('Object.keys(ROUTES).filter(key => ROUTES[key].type === "report")')).sort(),
    [...table, ...noSeries, ...series].sort());
  evaluate(`
    const content = {};
    document.getElementById = id => id === "content" ? content : null;
    const data = {pv: 31, uv: 17, ip: 13, visits: 19};
    let reads = 0;
    state.payload = {summary: data, rows: [{...data, key: "/sample", label: "报表样本", share: 0.5}],
      domain_roots: [{key: "example.com", label: "example.com", domains: 1, ...data, share: 0.5, accuracy: "exact"}],
      warnings: ["口径提示"], total: 1, get series() {
        if (!["overview", "trend", "realtime"].includes(state.route)) throw Error("此视图不可读取序列");
        reads++;
        return [{...data, start: "2026-11-01T00:00:00Z", end: "2026-11-01T01:00:00Z"}];
      }};
  `);
  for (const route of [...table, ...noSeries, ...series]) {
    const query = new URLSearchParams(evaluate(`state.route = ${JSON.stringify(route)}; reportQuery()`));
    assert.equal(query.get("view"), table.includes(route) ? "table" : route === "overview" ? "dashboard" : null, route);
    evaluate("reads = 0; renderReport(state.payload)");
    assert.equal(evaluate("reads > 0"), series.includes(route), route);
    const html = evaluate("content.innerHTML");
    if (table.includes(route)) {
      assert.match(html, /<table[^>]*class="data-table/, route);
      assert.match(html, /口径提示/, route);
      if (route === "domains") assert.match(html, /domain-tree-table[^]*?<td data-label="访客数（UV）">17<\/td>/, route);
      else assert.match(html, /<strong>17<\/strong>/, route);
    }
  }
});

test("report reads coalesce, replace different filters, and discard revoked or clearing snapshots", async () => {
  const evaluate = frontEnd();
  evaluate(`
    state.initialized = true;
    state.route = "pages";
    const status = {append() {}};
    const content = {innerHTML: "", contains: () => false, setAttribute() {}, removeAttribute() {},
      querySelector(selector) {
        if (selector === ".report-page") return this.innerHTML.includes('class="report-page"');
        if (selector === ".report-refresh-status") return status;
        if (selector === ".page-state") return {append() {}};
        return null;
      }};
    document.getElementById = id => id === "content" ? content : id === "state-action" ? {addEventListener() {}}
      : id === "clear-site-data-dialog" ? {removeAttribute() {}} : null;
    document.createElement = () => ({addEventListener() {}});
    syncReportURL = () => {};
  `);
  const calls = controlAPI(evaluate);
  const first = evaluate("loadReport()");
  assert.strictEqual(evaluate("loadReport()"), first);
  const filtered = evaluate('state.visitor = "old"; loadReport()');
  assert.equal(calls[0].options.signal.aborted, true);
  assert.deepEqual(calls.map(c => new URL(c.path, "https://test.invalid").searchParams.get("visitor")), [null, "old"]);
  const payload = {summary: {}, rows: [{key: "/visible", label: "当前条件的页面", pv: 27}],
    updated_at: "2026-11-02T07:08:00Z"};
  calls[1].resolve(payload);
  calls[0].resolve({rows: [{key: "/obsolete", label: "迟到响应"}]});
  await Promise.all([first, filtered]);
  assert.match(evaluate("content.innerHTML"), /当前条件的页面/);
  assert.doesNotMatch(evaluate("content.innerHTML"), /迟到响应/);
  const refresh = evaluate("loadReport()");
  calls[2].reject(new Error("暂不可用"));
  await refresh;
  assert.match(evaluate("status.textContent"), /仍显示上次结果.*07:08.*暂不可用/);
  assert.match(evaluate("content.innerHTML"), /当前条件的页面/);
  const otherSite = evaluate('state.site = {...state.site, id: 8, name:"另一个网站"}; loadReport()');
  assert.doesNotMatch(evaluate("content.innerHTML"), /当前条件的页面/);
  calls.at(-1).reject(new Error("读取超时"));
  await otherSite;
  assert.equal(evaluate("state.payload"), null);
  assert.match(evaluate("content.innerHTML"), /报表加载失败.*重新加载/);
  const recovered = evaluate("loadReport()");
  calls.at(-1).resolve(payload);
  await recovered;
  for (const [status, code, message] of [[403, "forbidden", "权限已撤销"], [409, "site_data_clearing", "站点数据正在清空"]]) {
    const invalidate = evaluate("loadReport()");
    calls.at(-1).reject(Object.assign(new Error(message), {status, body: {error: code, message}}));
    await invalidate;
    assert.equal(evaluate("state.payload"), null);
    assert.equal(evaluate("state.payloadKey"), "");
    assert.match(evaluate("content.innerHTML"), new RegExp(message + ".*重新加载"));
    assert.doesNotMatch(evaluate("content.innerHTML"), /当前条件的页面/);
    const retry = evaluate("loadReport()");
    calls.at(-1).resolve(payload);
    await retry;
    assert.match(evaluate("content.innerHTML"), /当前条件的页面/);
  }
  evaluate("completeSiteDataClear(99)");
  assert.equal(evaluate("state.reportRequest"), null);
  const beforeClear = evaluate("loadReport()");
  const old = calls.at(-1);
  const afterClear = evaluate("completeSiteDataClear(state.site.id); state.reportRequest.done");
  assert.equal(old.options.signal.aborted, true);
  assert.doesNotMatch(evaluate("content.innerHTML"), /当前条件的页面/);
  calls.at(-1).resolve({rows: []});
  old.resolve(payload);
  await Promise.all([beforeClear, afterClear]);
  assert.doesNotMatch(evaluate("content.innerHTML"), /当前条件的页面/);
});

test("export is click-only and a late CSV cannot start a download after pagehide", async () => {
  const evaluate = frontEnd();
  evaluate(`
    state.initialized = true;
    state.route = "export";
    const content = {}, error = {}, button = {isConnected: true};
    let downloads = 0;
    downloadFile = () => downloads++;
    document.getElementById = id => id === "content" ? content : error;
  `);
  const calls = controlAPI(evaluate, "apiResponse");
  evaluate("renderExportView()");
  assert.equal(calls.length, 0);
  const loading = evaluate("downloadReport(button)");
  await evaluate("downloadReport(button)");
  assert.equal(calls.length, 1);
  assert.equal(calls[0].options.headers.Accept, "text/csv");
  evaluate.windowEvents.pagehide();
  assert.equal(calls[0].options.signal.aborted, true);
  calls[0].resolve({blob: async () => "CSV"});
  await loading;
  assert.equal(evaluate("downloads"), 0);
  assert.equal(evaluate("error.textContent"), "");
});

test("unavailable filtered modules keep known values and suppress zero totals and baseline changes", () => {
  const evaluate = frontEnd();
  const overview = evaluate(`renderOverview({summary: {ip: 17}, overview: {top_pages: [], today: {ip: 999}, yesterday_at_now_end: "2026-11-06T03:00:00Z"},
    unavailable: {"overview.top_pages": "joint_dimension_unavailable", "overview.today": "detail_coverage_unavailable"}})`);
  assert.match(overview, /<strong>17<\/strong>/);
  assert.match(overview, /缺少该筛选组合/);
  assert.match(overview, /明细覆盖不足/);
  assert.doesNotMatch(overview, /<strong>999<\/strong>/);
  evaluate('state.route = "trend"; state.compare = "previous"');
  const trend = evaluate(`renderTrendPage({summary: {pv: 4, compare_pv: 0,
      compare_coverage: {accuracy: "unavailable", reason: "detail_coverage_unavailable"}},
    unavailable: {"summary.compare":"detail_coverage_unavailable", "series.compare":"detail_coverage_unavailable"},
    rows:[{label:"周一",pv:4}], series:[]}, ROUTES.trend)`);
  assert.match(trend, /对比周期的数据不可用/);
  assert.doesNotMatch(trend, /trend-comparison-summary|<td[^>]*>新增/);

  const cohortTrend = evaluate(`state.visitor = "old"; renderTrendPage({
    summary: {new_visitors: 0, old_visitors: 0, coverage: {accuracy: "unavailable", reason: "detail_coverage_unavailable"}},
    unavailable: {summary: "detail_coverage_unavailable", series: "detail_coverage_unavailable"},
    rows: [], series: []
  }, ROUTES.trend)`);
  assert.match(cohortTrend, /无法核实整个所选周期的新老访客去重人数/);
  assert.match(cohortTrend, /单日人数不能相加作为周期人数/);
  assert.match(cohortTrend, /流量趋势的数据不可用/);
  assert.doesNotMatch(cohortTrend, /<strong>0<\/strong>/);
});

test("realtime query ignores historical dates and retains its own filters", () => {
  const evaluate = frontEnd();
  const query = new URLSearchParams(evaluate(`
    state.route = "realtime";
    state.visitor = "old";
    state.realtimeWindow = 10;
    state.realtimeFilters = { visitor_type: "new", host: "https://example.com/" };
    reportQuery();
  `));
  assert.equal(query.get("start"), null);
  assert.equal(query.get("end"), null);
  assert.equal(query.get("visitor"), null);
  assert.equal(query.get("visitor_type"), "new");
  assert.equal(query.get("window"), "10");
});

test("visit details route is in traffic analysis and requests cursor-based history", () => {
  const evaluate = frontEnd();
  const query = new URLSearchParams(evaluate(`
    state.route = "visits";
    state.visitsCursor = "cursor-page-2";
    state.realtimeFilters = { host: "example.com", visitor_type: "new", ip: "2001:db8::1" };
    reportQuery();
  `));
  assert.equal(evaluate('ROUTES.visits.report'), "visits");
  assert.equal(evaluate('NAV.find((group) => group.id === "traffic").items[1][1]'), "访问明细");
  assert.equal(query.get("start"), "2026-11-01");
  assert.equal(query.get("end"), "2026-11-07");
  assert.equal(query.get("cursor"), "cursor-page-2");
  assert.equal(query.get("host"), "example.com");
  assert.equal(query.get("visitor_type"), "new");
  assert.equal(query.get("ip"), null);
  assert.equal(query.get("page"), null);
  assert.equal(new URLSearchParams(evaluate('routeURL("visits")')).get("cursor"), "cursor-page-2");
});

test("visit details device tabs filter results and persist across detail form submissions", () => {
  const evaluate = frontEnd();
  const filterBar = evaluate(`state.route = "visits"; state.realtimeFilters = { device: "tablet" }; filterBar(false, true)`);
  assert.match(filterBar, /全部客户端/);
  assert.match(filterBar, /手机/);
  assert.match(filterBar, /平板/);
  assert.match(filterBar, /计算机/);
  assert.match(filterBar, /data-visits-device="tablet" aria-pressed="true"/);
  const detailFilters = evaluate("visitsDetailFilters()");
  assert.match(detailFilters, /type="hidden" name="device" value="tablet"/);
  assert.doesNotMatch(detailFilters, /客户端类型<select/);
  const query = new URLSearchParams(evaluate("reportQuery()"));
  assert.equal(query.get("device"), "tablet");

  evaluate(`state.initialized = false;
    state.realtimeFilters = { host: "example.com" };
    state.visitsCursor = "cursor-page-2";
    state.visitsCursorHistory = ["", "cursor-page-2"];
    state.realtimeDetailKey = "72";
    handleWorkspaceClick({ target: { closest(selector) {
      return selector === "[data-visits-device]" ? { dataset: { visitsDevice: "mobile" } } : null;
    } } });`);
  assert.equal(evaluate("state.realtimeFilters.device"), "mobile");
  assert.equal(evaluate("state.realtimeFilters.host"), "example.com");
  assert.equal(evaluate("state.visitsCursor"), "");
  assert.equal(evaluate("state.realtimeDetailKey"), null);

  evaluate(`handleWorkspaceClick({ target: { closest(selector) {
    return selector === "[data-visits-device]" ? { dataset: { visitsDevice: "all" } } : null;
  } } });`);
  assert.equal(evaluate("state.realtimeFilters.device"), undefined);
  assert.equal(evaluate("state.realtimeFilters.host"), "example.com");
});

test("visit durations distinguish zero seconds from a missing leave", () => {
  const evaluate = frontEnd();
  assert.equal(evaluate("realtimeDuration({ duration: 0 })"), "0.0 秒");
  assert.equal(evaluate("realtimeDuration({ duration: 0.001 })"), "0.0 秒");
  assert.equal(evaluate("realtimeDuration({ duration: 75 })"), "1 分 15 秒");
  assert.equal(evaluate("realtimeDuration({ duration: null })"), "未回传");
  assert.equal(evaluate("realtimeDuration({})"), "未回传");
});

for (const key of ["visits", "recent-search"]) {
  test(key + " 分页：直达页交给服务端，带游标的地址可刷新且请求不叠加偏移", async () => {
    const evaluate = frontEnd();
    const render = () => evaluate('renderReportPage({rows: [], next_cursor: "continue"}, ROUTES[state.route])');
    for (const [query, page, cursor] of [[{}, 1, null], [{page: '4'}, 4, null], [{page: '4', cursor: 'anchor+4'}, 4, 'anchor+4'], [{cursor: 'legacy'}, 1, 'legacy']]) {
      const {address, request} = await openReportLink(evaluate, key, query);
      assert.equal(evaluate('state.page'), page);
      assert.equal(address.get('page'), page === 1 ? null : String(page));
      assert.equal(address.get('cursor'), cursor);
      assert.equal(request.get('page'), cursor || page === 1 ? null : String(page));
      assert.equal(request.get('cursor'), cursor);
      const nav = pager(render(), 'visits');
      const text = nav.replace(/<[^>]+>/g, ' ');
      if (page === 4) assert.match(text, /第\s*4\s*(?:页|[/／])/);
      if (cursor === 'legacy') assert.doesNotMatch(text, /第\s*1\s*(?:页|[/／])/);
      if (key === 'recent-search') assert.match(nav, /aria-label="最近搜索分页"/);
    }
    assert.doesNotMatch(evaluate('routeURL(' + JSON.stringify(key === 'visits' ? 'recent-search' : 'visits') + ')'), /cursor=/);
    evaluate('setPreset("7d", false)');
    const reset = new URLSearchParams(evaluate('reportQuery()'));
    assert.equal(reset.has('cursor') || reset.has('page'), false);
  });
}

test("visit details show an unknown visitor when first-visit facts are unavailable", () => {
  const evaluate = frontEnd();
  for (const render of ["visitsDetailTable", "realtimeDetailTable"]) {
    const html = evaluate(render + '([{key: "1", visitor_type: "unknown"}], 5)');
    assert.match(html, /class="visitor-type">未知</);
    assert.doesNotMatch(html, /老访客/);
  }
});

test("historical visit details retain session data and never render a supplied address", () => {
  const evaluate = frontEnd();
  const row = {
    key: "72",
    started_at: "2026-12-02T08:09:10+08:00",
    ended_at: "2026-12-02T08:10:10+08:00",
    visitor_type: "new",
    host: "https://example.com",
    city: "上海",
    province: "上海",
    country: "中国",
    isp: "电信",
    ip_display: "2001:db8::1234",
    page_views: 3,
    duration: 60,
    entry_path: "https://example.com/start",
    user_agent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36",
    first_seen_at: "2026-12-06T21:32:25Z",
    previous_seen_at: "2026-12-05T18:20:10+08:00",
    first_source_type: "search",
    first_source_domain: "www.baidu.com",
    first_referrer: "https://www.baidu.com/s?wd=gostat",
    today_visit_number: 1,
  };
  const table = evaluate(`state.route = "visits"; visitsDetailTable([${JSON.stringify(row)}])`);
  assert.match(table, /aria-label="访问明细"/);
  assert.doesNotMatch(table, /2001:db8::1234|IP 地址|脱敏 IP/);
  assert.match(table, /https:\/\/example.com\/start/);
  assert.match(table, /第一次来访时间/);
  assert.match(table, /上次浏览时间/);
  assert.match(table, /本次为今日第/);
  assert.match(table, /第一次来自/);
  assert.match(table, /https:\/\/www\.baidu\.com\/s\?wd=gostat/);
  assert.match(table, /完整 UA/);
  assert.match(table, /Mozilla\/5\.0 \(Windows NT 10\.0/);
  assert.match(table, /colspan="8"/);
  assert.match(evaluate('visitsDetailTable([])'), /没有可显示的会话明细/);
});

test("游标分页：单页没有操作，稀疏空页可继续，末页可返回", async () => {
  const evaluate = frontEnd();
  const max = evaluate('MAX_REPORT_PAGE');
  for (const rows of [[], [{}]]) {
    noPageActions(evaluate('visitsPagination(' + JSON.stringify(rows) + ', "", "访问明细", ' + rows.length + ')'));
  }
  const sparse = pager(evaluate('visitsPagination([], "continue")'), 'visits', max);
  assert.equal(pageButtonEnabled(sparse, 'visits', 'previous'), false);
  assert.equal(pageButtonEnabled(sparse, 'visits', 'next'), true);
  const last = pager(evaluate('state.page = 3; visitsPagination([{}], "", "访问明细", 41)'), 'visits', 3);
  assert.equal(pageButtonEnabled(last, 'visits', 'previous'), true);
  assert.equal(pageButtonEnabled(last, 'visits', 'next'), false);
  await openReportLink(evaluate, 'visits', {cursor: 'direct-link'});
  const direct = pager(evaluate('visitsPagination([], "")'), 'visits');
  assert.equal(pageButtonEnabled(direct, 'visits', 'previous'), true);
  assert.match(direct, /返回首页/);
});

test("访问明细与实时访客区分识别失败和未记录，并使用会话实际域名", () => {
  const evaluate = frontEnd();
  const row = {key: "k", browser: "unknown", device: "desktop", host: "shop.example.test",
    entry_path: "http://shop.example.test:8081/start", exit_path: "/done", country: "unknown", province: "上海", city: "上海"};
  for (const render of ["visitsDetailTable", "realtimeDetailTable"]) {
    const html = evaluate(`${render}([${JSON.stringify(row)}], 5)`);
    assert.ok(html.includes("<dt>浏览器</dt><dd>未识别</dd>"));
    assert.ok(html.includes("<dt>操作系统</dt><dd>未记录</dd>"));
    assert.ok(html.includes("<dt>客户端</dt><dd>计算机</dd>"));
    assert.ok(html.includes("<dt>受访域名</dt><dd>http://shop.example.test:8081</dd>"));
    assert.ok(html.includes("<dt>出口页</dt><dd>http://shop.example.test:8081/done</dd>"));
    assert.ok(html.includes("<dt>地区 / 运营商</dt><dd>上海</dd>"));
    assert.doesNotMatch(html, /unknown|上海 · 上海|https:\/\/shop/);
  }
  assert.equal(evaluate('sessionOrigin({host:"a.test", entry_path:"https://not-a.test/"})'), "https://a.test");
  assert.equal(evaluate('sessionOrigin({entry_path:"http://[2001:db8::1]:8082/a"})'), "http://[2001:db8::1]:8082");
  assert.equal(evaluate('sessionOrigin({entry_path:"javascript:alert(1)"})'), "");
  assert.equal(evaluate("realtimeRegion({})"), "未记录");
  assert.equal(evaluate('identificationLabel("Safari")'), "Safari");
  const controls = evaluate('state.realtimeFilters.browser = "unknown"; realtimeDetailFilters([{browser:"unknown",visitor_type:"unknown"}])');
  assert.ok(controls.includes('<option value="unknown" selected>未识别</option>'));
  assert.ok(!controls.includes('>unknown</option>'));
  assert.ok(evaluate("visitsDetailFilters()").includes('value="未识别"'));
  assert.equal(evaluate(`FormData = class extends Array {constructor() {super(["browser", "未识别"], ["os", "未知"], ["keyword", "未知"]);}}; JSON.stringify(readRealtimeFilters({}))`), JSON.stringify({browser: "unknown", os: "unknown", keyword: "未知"}));
});

test("trend controls use automatic granularity and a simple comparison selector", () => {
  const evaluate = frontEnd();
  const controls = evaluate('granularityControl() + compareControl()');
  assert.match(controls, /时间粒度/);
  assert.match(controls, /自动（当前按天）/);
  assert.match(controls, /对比周期/);
  assert.match(controls, /value="previous"/);
  assert.match(controls, /value="last_week"/);
  assert.equal((controls.match(/<select/g) || []).length, 2);
  assert.doesNotMatch(controls, /data-granularity="|data-compare="/);
  assert.doesNotMatch(controls, /按 7 天|按 30 天|value="week"|value="month"/);
  assert.match(controls, /value="hour"/);

  const visitorScoped = evaluate('state.visitor = "new"; granularityControl()');
  assert.match(visitorScoped, /<select[^>]*disabled/);
  assert.match(visitorScoped, /按天（新老访客）/);

  const automaticQuery = new URLSearchParams(evaluate(`
    state.route = "trend";
    state.visitor = "all";
    state.compare = "previous";
    state.granularity = "";
    reportQuery();
  `));
  assert.equal(automaticQuery.get("granularity"), "day");
  assert.equal(automaticQuery.get("compare"), "previous");
  const manualQuery = new URLSearchParams(evaluate('state.granularity = "day"; reportQuery()'));
  assert.equal(manualQuery.get("granularity"), "day");

  const longRange = evaluate(`
    state.range = {start: "2026-11-01", end: "2026-11-30"};
    state.granularity = "hour";
    ({control: granularityControl(), query: reportQuery()});
  `);
  assert.doesNotMatch(longRange.control, /value="hour"/);
  assert.match(longRange.control, /自动（当前按天）/);
  assert.equal(new URLSearchParams(longRange.query).get("granularity"), "day");

  const weekly = evaluate(`
    state.range = {start: "2026-01-01", end: "2026-06-30"};
    state.granularity = "month";
    granularityControl();
  `);
  assert.match(weekly, /自动（当前按周）/);
  assert.doesNotMatch(weekly, /value="month"/);
});

test("趋势详情显示响应粒度，小时序列缺失且有周期总量时才提供按日查看", () => {
  const evaluate = frontEnd();
  const request = new URLSearchParams(evaluate('state.route = "trend"; reportQuery()'));
  assert.equal(request.get('granularity'), 'day');
  const missing = 'detail_coverage_unavailable';
  const hourly = {granularity: 'hour', summary: {pv: 12}, unavailable: {series: missing},
    warnings: ['小时覆盖 <b>不完整</b> & 待核对']};
  const detail = evaluate('trendDetailPanel');
  assert.match(detail(hourly), /时间粒度：按小时/);

  const chart = evaluate('trendChartPanel');
  const dayAction = /<button\b[^>]*\bdata-action="trend-view-day"/;
  const html = chart(hourly);
  assert.match(html, dayAction);
  assert.ok(html.replace(/<[^>]+>/g, '').includes('小时覆盖 &lt;b&gt;不完整&lt;/b&gt; &amp; 待核对'));
  assert.ok(!html.includes('<b>不完整</b>'));
  for (const overrides of [{summary: undefined}, {summary: {pv: 0}}, {unavailable: {series: missing, summary: missing}},
    {unavailable: {}}]) {
    assert.doesNotMatch(chart({...hourly, ...overrides}), dayAction, JSON.stringify(overrides));
  }
  evaluate('state.granularity = "hour"');
  const daily = {...hourly, granularity: 'day'};
  assert.match(detail(daily), /时间粒度：按天/);
  assert.doesNotMatch(chart(daily), dayAction);
});

test("realtime visit details display the full IP address", () => {
  const evaluate = frontEnd();
  const html = evaluate(`realtimeDetailTable([{
    key: "session-1",
    ip_display: "2001:db8::1234",
    visitor_type: "new",
    page_views: 1,
    first_seen_at: "2026-12-06T21:32:25Z",
    today_visit_number: 1,
    first_source_type: "direct",
    user_agent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) Version/17.5 Mobile/15E148 Safari/604.1"
  }], 5)`);
  assert.match(html, /<th scope="col">IP 地址<\/th>/);
  assert.match(html, /2001:db8::1234/);
  assert.doesNotMatch(html, /脱敏 IP/);
  assert.match(html, /2026-12-06 21:32:25/);
  assert.match(html, /直接访问/);
  assert.match(html, /1 次来访/);
  assert.match(html, /完整 UA/);
  assert.match(html, /Version\/17\.5 Mobile\/15E148 Safari\/604\.1/);
});

test("spider metrics distinguish a missing filter combination from zero crawls", () => {
  const evaluate = frontEnd();
  const unavailable = evaluate('state.route = "spider"; renderReportPage({spider: {crawl_count: 0}, unavailable: {spider: "joint_dimension_unavailable", rows: "joint_dimension_unavailable"}}, ROUTES.spider)');
  assert.match(unavailable, /蜘蛛统计的数据不可用/);
  assert.doesNotMatch(unavailable, /spider-summary-strip/);
  const pending = evaluate('renderReportPage({unavailable: {spider: "spider_rollup_building", rows: "spider_rollup_building"}}, ROUTES.spider)');
  assert.equal(pending.match(/正在汇总已记录的蜘蛛访问/g)?.length, 1);
  assert.doesNotMatch(pending, /spider-summary-strip|当前周期没有蜘蛛/);
  const versioned = evaluate('renderReportPage({spider_rule_version: "2026-12-16", spider: {crawl_count: 0}, rows: []}, ROUTES.spider)');
  assert.match(versioned, /识别规则 2026-12-16/);
  assert.match(versioned, /规则调整仅影响后续采集/);
  evaluate('window.setInterval = (callback, ms) => { globalThis.tick = callback; globalThis.interval = ms; return 1; }; window.clearInterval = () => {}; globalThis.rounds = 0; loadReport = () => rounds++; startReportRefresh("spider"); tick(); state.route = "sites"; tick();');
  assert.equal(evaluate("rounds"), 1);
  assert.equal(evaluate("interval"), 5000);
  assert.match(evaluate('spiderSummaryStrip({crawl_count: 0})'), /抓取次数<\/span><strong>0<\/strong>/);
});

test("普通报表分页：已知总数优先，未知总数按满页续读且受全局上限约束", () => {
  const evaluate = frontEnd();
  assert.equal(new URLSearchParams(evaluate('state.route = "keywords"; reportQuery()')).get("metric"), "visits");
  const size = evaluate('REPORT_PAGE_SIZE');
  const max = evaluate('MAX_REPORT_PAGE');
  const view = (page, rows, total) => evaluate('state.page = ' + page + '; reportPagination(' + rows + ', ROUTES.ip, ' + total + ')');
  for (const [rows, total] of [[0, 0], [0, undefined], [1, undefined], [size, size]]) noPageActions(view(1, rows, total));
  const first = pager(view(1, size, 31), 'report', 2);
  assert.equal(pageButtonEnabled(first, 'report', 2), true);
  assert.match(first, /共\s*31\s*条/);
  const last = pager(view(2, 11, 31), 'report', 2);
  assert.match(last, /第\s*21[–-]31\s*条/);
  assert.equal(pageButtonEnabled(last, 'report', 1), true);
  assert.equal(pageButtonEnabled(last, 'report', 3), false);
  const fullLast = pager(view(2, size, size * 2), 'report', 2);
  assert.equal(pageButtonEnabled(fullLast, 'report', 3), false);
  const unknown = pager(view(1, size, undefined), 'report', max);
  assert.equal(pageButtonEnabled(unknown, 'report', 2), true);
  const empty = pager(view(2, 0, undefined), 'report');
  assert.equal(pageButtonEnabled(empty, 'report', 1), true);
  assert.equal(pageButtonEnabled(empty, 'report', 3), false);
  const capped = pager(view(max, size, undefined), 'report', max);
  assert.equal(pageButtonEnabled(capped, 'report', max - 1), true);
  assert.equal(pageButtonEnabled(capped, 'report', max + 1), false);
});

test("蜘蛛历史缺少页面去重时保留抓取次数、已知 IP 和活动时间", () => {
  const evaluate = frontEnd();
  const html = evaluate(`state.route = "spider";
    const counts = {crawl_count: 9, crawl_pages: 0, crawler_ips: 2};
    renderReportPage({spider: {...counts, crawler_types: 1}, rows: [{...counts, label:"示例爬虫", started_at:"2026-12-06T08:00:00Z"}],
      unavailable: {"spider.crawl_pages":"spider_identity_unavailable"}}, ROUTES.spider)`);
  assert.ok(html.includes("抓取次数</span><strong>9<"));
  assert.ok(html.includes("独立爬虫 IP</span><strong>2<"));
  assert.ok(html.includes("抓取页面数</span><strong>—<"));
  assert.match(html, /抓取页面数 —/);
  assert.ok(html.includes("<td>—</td><td>2</td>"));
  assert.match(html, /部分抓取记录缺少去重依据/);
  assert.doesNotMatch(html, /抓取页面数 0|当前周期没有蜘蛛/);
});

test("source analysis renders recent searches, referrer paths, source rise, and legacy routes", () => {
  const evaluate = frontEnd();
  const recent = evaluate(`recentSearchTable([
    {key: "1", keyword: "gostat", search_engine: "百度", started_at: "2026-12-06T08:00:00Z", entry_path: "https://example.com/landing", source_domain: "www.baidu.com"}
  ])`);
  assert.match(recent, /最近搜索记录/);
  assert.match(recent, /gostat/);
  assert.match(recent, /百度/);
  assert.match(recent, /https:\/\/example\.com\/landing/);

  evaluate('state.metric = "visits"');
  const rise = evaluate(`sourceRiseTable([
    {key: "https://news.example.com", label: "https://news.example.com", visits: 10, compare_visits: 4, uv: 8, ip: 6}
  ])`);
  assert.match(rise, /来源升降榜/);
  assert.match(rise, /\+150\.00%/);
  assert.match(rise, /https:\/\/news\.example\.com/);

  const chart = evaluate(`reportVisual({rows: [{key: "百度", label: "百度", visits: 8, uv: 6, ip: 5, share: 0.8}]}, ROUTES.engine)`);
  assert.match(chart, /horizontal-bars/);
  assert.match(chart, /百度/);
  const partial = evaluate(`state.route = "engine"; renderReportPage(
    {rows: [{key: "百度", label: "百度", visits: 8}], warnings: ["部分日期缺少汇总 <提示>"]}, ROUTES.engine)`);
  assert.match(partial, /部分日期缺少汇总 &lt;提示&gt;/);
  assert.match(partial, /百度/);
  assert.equal(evaluate('LEGACY_ROUTES["/external"]'), "referrer");
  assert.equal(evaluate('LEGACY_ROUTES["/internal"]'), "referrer-path");
  assert.equal(evaluate('LEGACY_ROUTES["/recent_search"]'), "recent-search");
  assert.equal(evaluate('LEGACY_ROUTES["/source_rise"]'), "source-rise");
  assert.equal(evaluate('ROUTES["referrer-path"].report'), "internal");
  const riseQuery = new URLSearchParams(evaluate('state.route = "source-rise"; state.metric = "uv"; reportQuery()'));
  assert.equal(riseQuery.get("metric"), "uv");
  assert.equal(riseQuery.get("compare"), "previous");
  const riseLink = evaluate('state.route = "trend"; state.metric = "pv"; routeURL("source-rise")');
  assert.equal(new URL(riseLink, "https://stats.example.test").searchParams.get("metric"), "visits");
  assert.equal(new URLSearchParams(evaluate('state.route = "source-rise"; reportQuery()')).get("metric"), "visits");
});

test("core analytics modules render heat, visitor buckets, and spider details", () => {
  const evaluate = frontEnd();
  const heat = evaluate(`state.route = "hotspot"; reportVisual({rows: [
    {key: "https://example.com/a", label: "首页", pv: 12, uv: 7, ip: 6, visits: 8}
  ]}, ROUTES.hotspot)`);
  assert.match(heat, /horizontal-bars/);
  assert.match(heat, /浏览量（PV）/);
  assert.match(heat, /独立 IP · 当前页前 1 项/);
  assert.match(heat, /class="bar-value">6</);

  const loyalty = evaluate(`visitorBucketTable([
    {label: "1 次", uv: 8, visits: 8, share: 0.8},
    {label: "2 次", uv: 2, visits: 4, share: 0.2}
  ], "loyalty")`);
  assert.match(loyalty, /访客忠诚度|访问次数/);
  assert.match(loyalty, /1 次/);
  const activity = evaluate(`visitorBucketTable([
    {label: "3-5 天", uv: 4, active_days: 20, share: 1}
  ], "activity")`);
  assert.match(activity, /累计活跃天数/);
  assert.match(activity, /3-5 天/);

  const spider = evaluate(`state.route = "spider"; reportTable([
    {rank: 0, label: "百度蜘蛛", crawl_count: 9, crawl_pages: 5, crawler_ips: 3, share: 0.9, started_at: "2026-12-06T08:00:00Z", ended_at: "2026-12-06T09:00:00Z"}
  ], "spider")`);
  assert.match(spider, /抓取占比/);
  assert.match(spider, /首次抓取/);
  assert.match(spider, /最近抓取/);
  const spiderTooltip = evaluate(`reportChartTooltipRows({
    crawl_count: 9, crawl_pages: 5, crawler_ips: 3, share: 0.9
  }, "crawl_count", "spider")`);
  assert.equal(JSON.stringify(spiderTooltip.map((item) => [item.label, item.value])), JSON.stringify([
    ["抓取次数", "9"],
    ["抓取页面数", "5"],
    ["独立爬虫 IP", "3"],
    ["抓取占比", "90.00%"],
  ]));
  assert.equal(evaluate('ROUTES.loyalty.report'), "loyalty");
  assert.equal(evaluate('ROUTES.hotspot.report'), "page");
});

test("period comparison and URLs use consistent display rules", () => {
  const evaluate = frontEnd();
  assert.equal(evaluate("comparisonRate(4, 0)"), "新增");
  assert.equal(evaluate("comparisonRate(0, 0)"), "—");
  assert.equal(evaluate("comparisonRate(4, 8)"), "-50.00%");
  assert.equal(evaluate('fullURL("/read")'), "https://example.com/read");
  assert.equal(evaluate('fullURL("http://other.example.com/read")'), "http://other.example.com/read");
  assert.equal(evaluate('fullURL("ftp://other.example.com/read")'), "");
});

test("hourly trend labels distinguish the repeated local hour at DST end", () => {
  const evaluate = frontEnd();
  evaluate('state.site.timezone = "America/New_York"');
  const first = evaluate('trendBucketLabel("2026-11-01T05:00:00Z", "2026-11-01T06:00:00Z")');
  const second = evaluate('trendBucketLabel("2026-11-01T06:00:00Z", "2026-11-01T07:00:00Z")');
  assert.notEqual(first, second);
  assert.match(first, /GMT-04:00/);
  assert.match(second, /GMT-05:00/);
});

test("hourly trend rendering reuses date formats and switches to the selected site's time zone", () => {
  const evaluate = frontEnd();
  evaluate(`
    let constructions = 0;
    Intl.DateTimeFormat = new Proxy(Intl.DateTimeFormat, {construct(...args) {
      constructions++;
      return Reflect.construct(...args);
    }});
    state.route = "trend";
    state.granularity = "hour";
    const series = Array.from({length: 168}, (_, i) => {
      const start = Date.parse("2026-11-01T04:00:00Z") + i * 3600000;
      return {start: new Date(start).toISOString(), end: new Date(start + 3600000).toISOString(), ip: i};
    });
    const payload = {series, rows: series};
  `);
  const rendered = evaluate('state.site.timezone = "America/New_York"; renderTrendPage(payload, ROUTES.trend)');
  assert.match(rendered, /GMT-04:00/);
  assert.match(rendered, /GMT-05:00/);
  const first = evaluate("constructions");
  assert.ok(first > 0 && first < 10, String(first));
  evaluate("renderTrendPage(payload, ROUTES.trend)");
  assert.equal(evaluate("constructions"), first);
  const switched = evaluate('state.site.timezone = "Asia/Shanghai"; renderTrendPage(payload, ROUTES.trend)');
  assert.doesNotMatch(switched, /GMT-0[45]:00/);
  assert.equal(evaluate("localClockLabel(new Date(series[0].start))"), "12:00");
});

test("trend chart tooltips align current and baseline dates in the site time zone", () => {
  const evaluate = frontEnd();
  const output = JSON.parse(evaluate(`
    state.site.timezone = "UTC";
    state.metric = "pv";
    state.compare = "previous";
    state.range = { start: "2026-11-01", end: "2026-11-07" };
    JSON.stringify({
      tooltip: trendTooltipData(["2026-11-03T08:00:00Z", "2026-11-03T09:00:00Z", 25, 16], "trend", "previous"),
      chart: renderTrend([{ start: "2026-11-03T08:00:00Z", end: "2026-11-03T09:00:00Z", pv: 25, compare_pv: 16 }], "pv", true)
    });
  `));
  assert.equal(output.tooltip.title, "08:00~08:59");
  assert.match(output.tooltip.rows[0].label, /2026-11-03 08:00 · 当前周期/);
  assert.match(output.tooltip.rows[1].label, /2026-10-27 08:00 · 上一周期/);
  assert.equal(output.tooltip.rows[0].value, "25");
  assert.equal(output.tooltip.rows[1].value, "16");
  assert.match(output.chart, /data-chart-mode="trend"/);
  assert.match(output.chart, /data-chart-compare="previous"/);
  assert.match(output.chart, /chart-hover-guide/);
  assert.match(output.chart, /id="trend-chart-tooltip"/);
});

test("趋势时间缺口断开折线并标记孤点，已知零值仍可按实际时间命中", () => {
  const evaluate = frontEnd();
  const samples = [[1, 7], [2, 0], [10, 3], [12, 5]];
  const iso = day => new Date(Date.UTC(2026, 10, day)).toISOString();
  const series = samples.map(([day, pv]) => ({start: iso(day), end: iso(day + 1), pv}));
  const chart = evaluate('state.range.end = "2026-11-12"; renderTrend')(series, "pv");
  const attr = (tag, name) => tag.match(new RegExp('\\s' + name + '="([^"]+)"'))[1];
  const svgTag = chart.match(/<svg\b[^>]*data-chart-mode="trend"[^>]*>/)[0];
  const dataset = {chartPoints: attr(svgTag, "data-chart-points").replaceAll("&quot;", '"'),
    plotLeft: attr(svgTag, "data-plot-left"), plotRight: attr(svgTag, "data-plot-right")};
  const points = JSON.parse(dataset.chartPoints);
  assert.deepEqual(points.map(([start, , value]) => [start, value]), series.map(({start, pv}) => [start, pv]));

  const line = chart.match(/<path\b[^>]*class="chart-line"[^>]*>/)[0];
  const vertices = [...attr(line, "d").matchAll(/([ML])\s*([\d.]+)[,\s]+([\d.]+)/g)];
  assert.deepEqual(vertices.map(([, command]) => command), ["M", "L", "M", "M"]);
  const firstX = points[0][4], span = points.at(-1)[4] - firstX;
  assert.ok(span > 0);
  const xAt = day => firstX + (day - 1) / 11 * span;
  // 路径坐标按十分之一像素取整，命中坐标可能保留更多小数。
  const near = (a, b) => Math.abs(a - b) <= 0.1;
  for (const [i, [day]] of samples.entries()) {
    assert.ok(near(vertices[i][2], xAt(day)) && near(points[i][4], xAt(day)), "第 " + day + " 日横坐标");
  }
  assert.ok(near(vertices[1][3], attr(svgTag, "data-plot-bottom")), "第 2 日的零值应落在基线上");
  const dots = chart.match(/<circle\b[^>]*\bcx="[^"]+"[^>]*>/g) || [];
  assert.ok(dots.some(dot => near(attr(dot, "cx"), vertices[2][2]) && near(attr(dot, "cy"), vertices[2][3])), "第 10 日的孤点缺少圆标");

  const width = Number(attr(svgTag, "viewBox").split(/\s+/)[2]);
  const bounds = {left: 75, width: width / 2};
  const svg = {dataset, viewBox: {baseVal: {width}}, getBoundingClientRect: () => bounds};
  const hit = evaluate("chartPointIndex");
  for (const [day, expected] of [[1, 0], [2, 1], [5.9, 1], [6.1, 2], [10, 2], [12, 3]]) {
    assert.equal(hit(svg, bounds.left + xAt(day) * bounds.width / width), expected, "命中位置：第 " + day + " 日");
  }
});

test("trend comparison distinguishes a missing baseline bucket from a measured zero", () => {
  const evaluate = frontEnd();
  const result = JSON.parse(evaluate(`
    state.site.timezone = "UTC"; state.metric = "pv"; state.compare = "previous";
    const buckets = [{compare_pv: 2}, {}, {compare_coverage: {accuracy: "exact"}},
      {compare_pv: 9, compare_coverage: {accuracy: "unavailable"}}].map((base, i) => ({
        start: "2026-11-03T0" + i + ":00:00Z", end: "2026-11-03T0" + (i + 1) + ":00:00Z", pv: 4, ...base,
      }));
    const chart = renderTrend(buckets, "pv", true);
    const points = JSON.parse(chart.match(/data-chart-points="([^"]+)"/)[1].replaceAll("&quot;", '"'));
    JSON.stringify({chart, values: points.map(point => point[3]), ys: points.map(point => point[6]),
      table: trendDetailTable(buckets, buckets, true), tip: trendTooltipData(points[1], "trend", "previous"),
      summary: trendComparisonSummary({pv: 4}, "pv")});
  `));
  assert.deepEqual(result.values, [2, null, 0, null]);
  assert.equal(result.ys[1], null);
  assert.notEqual(result.ys[2], null);
  assert.match(result.chart, /基准 —/);
  assert.doesNotMatch(result.chart, /class="chart-line compare" d="[^"]*L/);
  assert.equal(result.tip.rows[1].value, "无可比数据");
  assert.equal((result.table.match(/>新增</g) || []).length, 2);
  assert.match(result.table, /无可比数据/);
  assert.doesNotMatch(result.summary, /新增/);
});

test("tapping trend data does not switch metrics or reload the chart", () => {
  const evaluate = frontEnd();
  evaluate(`
    state.route = "trend";
    let reloads = 0;
    syncReportURL = () => {};
    loadReport = () => { reloads++; };
    const tap = (button) => handleWorkspaceClick({target: {closest: selector =>
      selector === "[data-chart-metric]" || (button && selector === "button[data-chart-metric]") ? {dataset: {chartMetric: "pv"}} : null
    }});
  `);
  evaluate("tap(false)");
  assert.equal(evaluate("reloads"), 0);
  evaluate("tap(true)");
  assert.equal(evaluate("reloads"), 1);
  assert.equal(evaluate("state.metric"), "pv");
});

test("switching the chart metric leaves rankings, filters and unchanged trend details mounted", () => {
  const evaluate = frontEnd();
  evaluate(`
    const panels = {}, selected = {};
    const summaries = ["ip", "uv", "pv", "visits"].map(key => ({dataset: {summaryMetric: key},
      classList: {toggle() {}}, setAttribute(name, value) { selected[key] = value; }}));
    document.querySelectorAll = selector => selector === "[data-summary-metric]" ? summaries : [];
    document.querySelector = selector => selector.startsWith("[data-chart-metric=") ? {focus() {}} : {
      set outerHTML(value) { panels[selector] = value; }
    };
    syncReportURL = () => {};
    state.payload = {overview: {get rankings() { throw Error("unrelated rankings read"); }},
      series: [{start: "2026-11-01T00:00:00Z", end: "2026-11-01T01:00:00Z", compare_pv: 10}],
      rows: [{label: "当前时段", pv: 15}]};
    const clickMetric = key => handleWorkspaceClick({target: {closest: selector =>
      selector === "button[data-chart-metric]" ? {dataset: {chartMetric: key}} : null}});
    state.route = "overview";
    clickMetric("pv");
  `);
  assert.deepEqual(Object.keys(evaluate("panels")), [".overview-grid .chart-card"]);
  assert.equal(evaluate("selected.pv"), "true");
  assert.equal(evaluate("selected.ip"), "false");
  evaluate('state.route = "trend"; clickMetric("uv")');
  assert.deepEqual(Object.keys(evaluate("panels")), [".overview-grid .chart-card", ".trend-panel"]);
  evaluate('state.compare = "previous"; clickMetric("pv")');
  assert.match(evaluate('panels[".trend-details-panel"]'), /\+50\.00%/);
});

test("realtime, ranking, and visitor charts expose focusable hover data", () => {
  const evaluate = frontEnd();
  const realtime = evaluate(`renderRealtimeChart([{ start: "2026-12-02T08:00:00Z", end: "2026-12-02T08:01:00Z", pv: 4, uv: 3 }], 5)`);
  assert.match(realtime, /data-chart-mode="realtime"/);
  assert.match(realtime, /tabindex="0"/);
  assert.match(realtime, /id="realtime-chart-tooltip"/);

  const ranking = evaluate(`rankBars([{ key: "direct", label: "直接访问", visits: 7, pv: 9, uv: 5, ip: 4, share: 0.5 }], "visits", "source")`);
  assert.match(ranking, /data-chart-item="true"/);
  assert.match(ranking, /role="img" aria-label=/);
  assert.match(ranking, /独立 IP/);
  assert.doesNotMatch(ranking, /浏览量（PV）/);

  const visitors = evaluate(`reportVisual({ rows: [
    { key: "new", label: "新访客", uv: 6, share: 0.6 },
    { key: "old", label: "老访客", uv: 4, share: 0.4 }
  ] }, { report: "visitor" })`);
  assert.match(visitors, /data-chart-item="true"/);
  assert.match(visitors, /占已分类访客/);
  assert.match(visitors, /id="visitor-chart-tooltip"/);
});

const themeScript = readFileSync(resolve(__dirname, "../web/theme.js"), "utf8");
const themeKey = "gostat.theme";

test("theme loads synchronously after theme-color in all four page heads", () => {
  for (const file of ["index.html", "login.html", "404.html", "tracker-test.html"]) {
    const html = readFileSync(resolve(__dirname, "../web", file), "utf8");
    const head = html.match(/<head\b[^>]*>([\s\S]*?)<\/head>/i)?.[1] ?? "";
    const color = head.search(/<meta\b[^>]*\bname=["']?theme-color["'\s>]/i);
    const script = head.match(/<script\b[^>]*\bsrc=["']\/assets\/theme\.js(?:\?[^"']*)?["'][^>]*>/i);
    assert.ok(color >= 0 && script && script.index > color, file);
    assert.doesNotMatch(script[0], /\s(?:async|defer|nomodule)\b|\stype\s*=\s*["']?module\b/i, file);
  }
});

function themePage({ saved = new Map(), dark = false, blockStorage = false, mediaSupported = true } = {}) {
  const meta = { content: "" };
  const select = Object.assign(new EventTarget(), { value: "system" });
  let hasSelect = false;
  const document = Object.assign(new EventTarget(), {
    documentElement: { dataset: {} },
    querySelector(selector) { return selector === 'meta[name="theme-color"]' ? meta : null; },
    getElementById(id) { return hasSelect && id === "theme-mode" ? select : null; },
  });
  const media = Object.assign(new EventTarget(), { matches: dark });
  const storage = {
    getItem(key) { return saved.get(key) ?? null; },
    setItem(key, value) { saved.set(key, value); },
  };
  const requests = [];
  const window = Object.assign(new EventTarget(), {
    document,
    fetch(url) { requests.push(url); },
    matchMedia: mediaSupported ? (query) => {
      assert.equal(query, "(prefers-color-scheme: dark)");
      return media;
    } : undefined,
  });
  Object.defineProperty(window, "localStorage", {
    get() {
      if (blockStorage) throw new Error("storage blocked");
      return storage;
    },
  });
  window.window = window;
  runInContext(themeScript, createContext(window));
  return {
    media, storage, requests,
    ready(withSelect = true) {
      hasSelect = withSelect;
      document.dispatchEvent(new Event("DOMContentLoaded"));
    },
    choose(value) { select.value = value; select.dispatchEvent(new Event("change")); },
    system(matches) { media.matches = matches; media.dispatchEvent(new Event("change")); },
    notify(type, fields) { window.dispatchEvent(Object.assign(new Event(type), fields)); },
    assertTheme(effective, mode) {
      assert.equal(document.documentElement.dataset.theme, effective);
      assert.equal(meta.content, effective === "dark" ? "#1c1c1f" : "#ffffff");
      if (mode !== undefined) assert.equal(select.value, mode);
    },
  };
}

test("theme sets the first paint before DOMContentLoaded and validates saved preferences", () => {
  for (const [value, dark, effective, mode] of [
    [null, false, "light", "system"], [null, true, "dark", "system"],
    ["system", true, "dark", "system"], ["invalid", true, "dark", "system"],
    ["light", true, "light", "light"], ["dark", false, "dark", "dark"],
  ]) {
    const saved = value === null ? new Map() : new Map([[themeKey, value]]);
    const page = themePage({ saved, dark });
    page.assertTheme(effective);
    page.ready();
    page.assertTheme(effective, mode);
    assert.equal(saved.get(themeKey) ?? null, value);
  }
});

test("theme persists the selected mode and follows system changes only in system mode", () => {
  const saved = new Map();
  const page = themePage({ saved });
  page.ready();
  for (const mode of ["dark", "light", "system"]) {
    page.choose(mode);
    for (const dark of [true, false]) {
      page.system(dark);
      const effective = mode === "system" ? (dark ? "dark" : "light") : mode;
      page.assertTheme(effective, mode);
      themePage({ saved, dark }).assertTheme(effective);
    }
    assert.equal(saved.get(themeKey), mode);
  }
  assert.deepEqual(page.requests, []);
});

test("theme synchronizes open pages on changes, removal and clear without replaying stale events", () => {
  const saved = new Map();
  const writer = themePage({ saved });
  const reader = themePage({ saved, dark: true });
  writer.ready();
  reader.ready();
  const notify = (key, newValue) => reader.notify("storage", { key, newValue, storageArea: reader.storage });

  writer.choose("light");
  notify("gostat.site", "7");
  reader.assertTheme("dark", "system");
  notify(themeKey, "light");
  reader.assertTheme("light", "light");
  writer.choose("dark");
  notify(themeKey, "light");
  reader.assertTheme("dark", "dark");

  for (const value of [null, "corrupt"]) {
    writer.choose("light");
    notify(themeKey, "light");
    if (value === null) saved.delete(themeKey);
    else saved.set(themeKey, value);
    notify(themeKey, value);
    reader.assertTheme("dark", "system");
  }
  writer.choose("light");
  notify(themeKey, "light");
  saved.clear();
  notify(null, null);
  reader.assertTheme("dark", "system");
  assert.equal(saved.size, 0);
  assert.deepEqual(reader.requests, []);
});

test("theme refreshes storage and system colors on cached pages with or without a selector", () => {
  for (const withSelect of [true, false]) {
    const saved = new Map([[themeKey, "light"]]);
    const page = themePage({ saved });
    page.ready(withSelect);
    saved.set(themeKey, "dark");
    page.notify("pageshow", { persisted: true });
    page.assertTheme("dark", withSelect ? "dark" : undefined);
    saved.delete(themeKey);
    page.media.matches = true;
    page.notify("pageshow", { persisted: true });
    page.assertTheme("dark", withSelect ? "system" : undefined);
    page.media.matches = false;
    page.notify("pageshow", { persisted: true });
    page.assertTheme("light", withSelect ? "system" : undefined);
  }
});

test("theme keeps manual choices when storage is blocked or read-only", () => {
  const blocked = themePage({ blockStorage: true, dark: true });
  blocked.assertTheme("dark");
  blocked.ready();
  blocked.choose("light");
  blocked.notify("pageshow", { persisted: true });
  blocked.assertTheme("light", "light");

  const saved = new Map([[themeKey, "light"]]);
  const page = themePage({ saved, mediaSupported: false });
  page.storage.setItem = () => { throw new Error("quota exceeded"); };
  page.ready();
  page.choose("dark");
  page.notify("pageshow", { persisted: true });
  assert.equal(saved.get(themeKey), "light");
  page.assertTheme("dark", "dark");
  saved.delete(themeKey);
  page.notify("pageshow", { persisted: true });
  page.assertTheme("light", "system");
});
