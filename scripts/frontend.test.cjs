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
  const windowEvents = {};
  const window = {
    addEventListener(name, handler) { windowEvents[name] = handler; },
    location: new URL("https://stats.example.com/"),
    matchMedia() { return { matches: false }; },
  };
  const context = createContext({ document, window, URL, URLSearchParams, TextEncoder });
  runInContext(readFileSync(resolve(__dirname, "../web/app.js"), "utf8"), context);
  const evaluate = (source) => runInContext(source, context);
  evaluate(`Object.assign(state, {
    site: { id: 7, name: "示例", domain: "example.com", timezone: "UTC" },
    range: { start: "2026-11-01", end: "2026-11-07" }
  })`);
  evaluate.reportNavigation = reportNavigation;
  evaluate.windowEvents = windowEvents;
  return evaluate;
}

test("report navigation shows workspace links and the active report group", () => {
  const evaluate = frontEnd();
  evaluate(`state.route = "visits"; state.deploymentAdmin = true; state.expanded.add("traffic"); renderNavigation()`);
  const navigation = evaluate.reportNavigation.innerHTML;
  assert.match(navigation, /工作台/);
  assert.match(navigation, /网站列表/);
  assert.match(navigation, /设置/);
  assert.match(navigation, /nav-section expanded active/);
  assert.match(navigation, /aria-current="page">访问明细/);
});

test("an ordinary owner opening general settings gets their account and audit only", async () => {
  const evaluate = frontEnd();
  await evaluate(`
    const elements = {"settings-link": {dataset: {}}, content: {removeAttribute() {}}, "account-audit": {}};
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
  assert.match(evaluate.reportNavigation.innerHTML, /data-nav-key="account"/);
  assert.doesNotMatch(evaluate.reportNavigation.innerHTML, /data-nav-key="settings"/);
  assert.deepEqual(Array.from(evaluate("requests")), ["/api/admin/bootstrap", "/api/admin/audit"]);
});

function retentionSettings() {
  const evaluate = frontEnd();
  evaluate(`
    state.route = "settings";
    const fields = {raw: "90", detail: "180", aggregate: "365", ip: "30", visitor: "365"};
    const details = {}, message = {}, title = {}, refresh = {dataset: {}, isConnected: true};
    const elements = {content: {}, "retention-job-title": title, "retention-job-details": details,
      "retention-job-message": message, "retention-job-refresh": refresh, "runtime-db-host": {}};
    for (const [key, value] of Object.entries(fields)) elements["global-retention-" + key] = {value};
    document.getElementById = id => elements[id] || null;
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
      if (path.startsWith("/api/admin/retention-jobs/")) return readJob(Number(path.split("/").pop()));
      throw new Error("Unexpected API: " + path);
    };
  `);
  return evaluate;
}

test("saving retention shows its job, respects unlimited values and confirms shortening", async () => {
  const evaluate = retentionSettings();
  await evaluate("loadGlobalSettings()");
  assert.match(evaluate("message.textContent"), /暂无配置清理任务/);
  assert.equal(evaluate("requests.length"), 3);
  await evaluate('elements["global-retention-aggregate"].value = "179"; save()');
  assert.match(evaluate("notices.at(-1)"), /有限.*不能短于会话明细/);
  assert.equal(evaluate("requests.length"), 3);
  await evaluate('elements["global-retention-aggregate"].value = elements["global-retention-visitor"].value = "0"; save()');
  assert.equal(evaluate("policy.aggregate_retention_days"), 0);
  assert.equal(evaluate("policy.visitor_retention_days"), 0);
  assert.equal(evaluate("confirmations"), 0);
  assert.equal(evaluate("requests.at(-1)"), "GET /api/admin/retention-jobs/1");
  assert.match(evaluate("details.innerHTML"), /等待执行/);
  assert.match(evaluate("details.innerHTML"), /已删除行数<\/dt><dd>0</);
  await evaluate('elements["global-retention-aggregate"].value = "180"; save()');
  assert.equal(evaluate("confirmations"), 1);
  assert.equal(evaluate("version"), 1);
  await evaluate("confirmed = true; save()");
  assert.equal(evaluate("policy.aggregate_retention_days"), 180);
  assert.match(evaluate("title.textContent"), /#2$/);
});

test("reopening loads the saved job and manual refresh keeps drafts and distinguishes terminal states", async () => {
  for (const [status, label] of [["complete", "已完成"], ["failed", "清理失败"], ["superseded", "已被新配置替换"]]) {
    const evaluate = retentionSettings();
    await evaluate('version = 42; readJob = id => ({...scheduled, id, status: "running", deleted_rows: 3}); loadGlobalSettings()');
    assert.equal(evaluate("requests.at(-1)"), "GET /api/admin/retention-jobs/42");
    assert.match(evaluate("details.innerHTML"), /正在清理/);
    await evaluate(`
      elements["global-retention-detail"].value = "200";
      elements["runtime-db-host"].value = "draft.test";
      const originalPage = elements.content.innerHTML;
      readJob = () => { throw new Error("暂不可用"); };
      click();
    `);
    assert.match(evaluate("message.textContent"), /读取失败.*仍显示上次结果.*暂不可用/);
    assert.match(evaluate("details.innerHTML"), /正在清理/);
    await evaluate(`readJob = id => ({...scheduled, id, status: ${JSON.stringify(status)}, deleted_rows: 17,
      finished_at: "2026-12-02T05:06:07Z", error: ${status === "failed" ? '"<batch>"' : '""'}}); click()`);
    const progress = evaluate("details.innerHTML");
    assert.ok(progress.includes(label));
    assert.match(progress, /已删除行数<\/dt><dd>17</);
    assert.match(progress, /结束时间<\/dt><dd>[^—<]+</);
    if (status === "failed") assert.match(progress, /错误摘要：&lt;batch&gt;/);
    assert.equal(evaluate("message.textContent"), "");
    assert.equal(evaluate("elements.content.innerHTML === originalPage"), true);
    assert.equal(evaluate('elements["global-retention-detail"].value'), "200");
    assert.equal(evaluate('elements["runtime-db-host"].value'), "draft.test");
    assert.deepEqual(Array.from(evaluate("requests.slice(4)")), Array(2).fill("GET /api/admin/retention-jobs/42"));
  }
});

test("late retention responses cannot overwrite a new save or a detached settings view", async () => {
  const evaluate = retentionSettings();
  await evaluate("version = 7; loadGlobalSettings()");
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
  await evaluate("loadGlobalSettings()");
  evaluate('elements["global-retention-detail"].value = "220"');
  evaluate.windowEvents.pagehide();
  await evaluate("version = 12; click()");
  assert.equal(evaluate("requests.length"), 3);
  await evaluate.windowEvents.pageshow({persisted: true});
  assert.deepEqual(Array.from(evaluate("requests.slice(3)")), [
    "GET /api/admin/global-settings", "GET /api/admin/retention-jobs/12",
  ]);
  assert.match(evaluate("title.textContent"), /#12$/);
  assert.equal(evaluate('elements["global-retention-detail"].value'), "220");
});

const trackerScript = readFileSync(resolve(__dirname, "../web/tracker.js"), "utf8");

test("password changes validate UTF-8 bytes at both boundaries", async () => {
  const evaluate = frontEnd();
  evaluate(`
    let candidate;
    const sent = [], messages = [];
    document.getElementById = id => ({ value: id === "password-current" ? "current" : candidate });
    api = async (_url, init) => { sent.push(JSON.parse(init.body).new_password); };
    toast = message => messages.push(message);
    window.location = { replace() {} };
    const formEvent = { target: { querySelector() { return {}; } } };
  `);
  for (const value of ["x".repeat(11), "密".repeat(4), "密".repeat(24), "密".repeat(24) + "a"]) {
    await evaluate(`candidate = ${JSON.stringify(value)}; changePassword(formEvent)`);
  }
  assert.deepEqual(Array.from(evaluate("sent")), ["密".repeat(4), "密".repeat(24)]);
  assert.equal(evaluate('messages.filter(m => m.includes("12 至 72 字节")).length'), 2);
});

function runTracker(options = {}) {
  const requests = [], storageCalls = [], events = {};
  const attributes = { "data-site-key": "test-site", ...options.attributes };
  const document = {
    currentScript: { src: "https://stats.example.test/assets/tracker.js", getAttribute: key => attributes[key] ?? null },
    title: "Page", referrer: options.referrer || "", referrerPolicy: options.policy || "",
    documentElement: { scrollHeight: 600 },
    addEventListener(name, fn) { events[name] = fn; },
  };
  const window = {
    screen: { width: 640, height: 480 }, innerHeight: 480, scrollY: 0,
    addEventListener(name, fn) { events[name] = fn; }, ...options.window,
  };
  const storage = {
    getItem(key) { storageCalls.push(key); return null; },
    setItem(key) { storageCalls.push(key); },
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
  runInContext(trackerScript, createContext({ document, window, location, navigator, localStorage: storage, sessionStorage: storage, fetch, URL }));
  return { requests, storageCalls, events, window, document };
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

test("overview renders the yesterday cutoff metrics and describes archived estimates", () => {
  const evaluate = frontEnd();
  const html = evaluate(`renderOverview({summary: {coverage: {state: "partial", accuracy: "estimated", reason: "archived_ip"}},
    overview: {yesterday_at_now_end: "2026-11-06T08:15:00Z", yesterday_at_now: {pv: 23, uv: 13, ip: 11}}})`);
  assert.match(html, /data-traffic-row="yesterday_at_now"[^]*?<strong>13<\/strong>[^]*?<strong>11<\/strong>[^]*?<strong>23<\/strong>/);
  assert.match(html, /历史归档估算/);
  assert.doesNotMatch(html, /按日累计|暂无同口径数据/);
  assert.equal(evaluate('periodCountNote({state:"complete",accuracy:"exact"})'), "");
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
  };
  const table = evaluate(`state.route = "visits"; visitsDetailTable([${JSON.stringify(row)}])`);
  assert.match(table, /aria-label="访问明细"/);
  assert.doesNotMatch(table, /2001:db8::1234|IP 地址|脱敏 IP/);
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

test("spider metrics distinguish a missing filter combination from zero crawls", () => {
  const evaluate = frontEnd();
  const unavailable = evaluate('state.route = "spider"; renderReportPage({spider: {crawl_count: 0}, unavailable: {spider: "joint_dimension_unavailable", rows: "joint_dimension_unavailable"}}, ROUTES.spider)');
  assert.match(unavailable, /蜘蛛统计的数据不可用/);
  assert.doesNotMatch(unavailable, /spider-summary-strip/);
  assert.match(evaluate('spiderSummaryStrip({crawl_count: 0})'), /爬取次数<\/span><strong>0<\/strong>/);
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
