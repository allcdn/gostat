const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { resolve } = require("node:path");
const { test } = require("node:test");
const { createContext, runInContext } = require("node:vm");

function frontEnd() {
  const document = { addEventListener() {} };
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
  return evaluate;
}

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
