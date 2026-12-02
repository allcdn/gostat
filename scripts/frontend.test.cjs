const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { resolve } = require("node:path");
const { test } = require("node:test");
const { createContext, runInContext } = require("node:vm");

function frontEnd() {
  const reportNavigation = { innerHTML: "" };
  const document = {
    addEventListener() {},
    getElementById(id) { return id === "report-nav" ? reportNavigation : null; },
  };
  const window = {
    addEventListener() {},
    location: new URL("https://stats.example.com/"),
    matchMedia() { return { matches: false }; },
  };
  const context = createContext({ document, window, URL, URLSearchParams });
  runInContext(readFileSync(resolve(__dirname, "../web/app.js"), "utf8"), context);
  const evaluate = (source) => runInContext(source, context);
  evaluate(`Object.assign(state, {
    site: { id: 7, name: "示例", domain: "example.com", timezone: "UTC" },
    range: { start: "2026-11-01", end: "2026-11-07" }
  })`);
  evaluate.reportNavigation = reportNavigation;
  return evaluate;
}

test("report navigation shows workspace links and the active report group", () => {
  const evaluate = frontEnd();
  evaluate(`state.route = "visits"; state.expanded.add("traffic"); renderNavigation()`);
  const navigation = evaluate.reportNavigation.innerHTML;
  assert.match(navigation, /工作台/);
  assert.match(navigation, /网站列表/);
  assert.match(navigation, /设置/);
  assert.match(navigation, /nav-section expanded active/);
  assert.match(navigation, /aria-current="page">访问明细/);
});

test("overview uses the selected range and distinguishes missing values from zero", () => {
  const evaluate = frontEnd();
  const report = evaluate(`renderOverview({ summary: { ip: 42 }, overview: { today: { ip: 999 } } })`);
  assert.match(report, /class="metric-highlight"[^]*?<strong>42<\/strong>/);
  assert.equal((report.match(/id="date-range-form"/g) || []).length, 1);
  assert.equal(evaluate("number(undefined)"), "—");
  assert.equal(evaluate("number(0)"), "0");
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
  assert.match(filterBar, /全部设备/);
  assert.match(filterBar, /手机/);
  assert.match(filterBar, /平板/);
  assert.match(filterBar, /PC/);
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

test("historical visit details show session data and the full IP address", () => {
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
  };
  const table = evaluate(`state.route = "visits"; visitsDetailTable([${JSON.stringify(row)}])`);
  assert.match(table, /aria-label="访问明细"/);
  assert.match(table, /2001:db8::1234/);
  assert.doesNotMatch(table, /脱敏 IP/);
  assert.match(table, /https:\/\/example.com\/start/);
  assert.match(table, /colspan="8"/);
  assert.match(evaluate('visitsPagination([{}], "next-token")'), /data-visits-page="next"/);
  assert.match(evaluate('visitsPagination([{}], "")'), /data-visits-page="previous" disabled/);
  assert.match(evaluate('visitsDetailTable([])'), /所选日期范围内没有访问记录/);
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
  const manualQuery = new URLSearchParams(evaluate('state.granularity = "month"; reportQuery()'));
  assert.equal(manualQuery.get("granularity"), "month");
});

test("realtime visit details display the full IP address", () => {
  const evaluate = frontEnd();
  const html = evaluate(`realtimeDetailTable([{
    key: "session-1",
    ip_display: "2001:db8::1234",
    visitor_type: "new",
    page_views: 1
  }], 5)`);
  assert.match(html, /<th scope="col">IP 地址<\/th>/);
  assert.match(html, /2001:db8::1234/);
  assert.doesNotMatch(html, /脱敏 IP/);
});

test("source shares use visits, report paging uses the API total when available", () => {
  const evaluate = frontEnd();
  assert.equal(new URLSearchParams(evaluate('state.route = "keywords"; reportQuery()')).get("metric"), "visits");
  const first = evaluate('reportPagination(20, ROUTES.ip, 31)');
  assert.match(first, /data-report-page="2">下一页/);
  assert.match(first, /共 31 条/);
  const second = evaluate('state.page = 2; reportPagination(11, ROUTES.ip, 31)');
  assert.match(second, /第 21–31 条/);
  assert.match(second, /data-report-page="3" disabled/);
  assert.match(evaluate('state.page = 1; reportPagination(20, ROUTES.pages)'), /data-report-page="2">下一页/);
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
