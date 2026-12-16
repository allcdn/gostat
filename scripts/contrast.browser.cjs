// 开发环境需可加载 playwright，运行 node --test scripts/contrast.browser.cjs，可用 CHROME_BIN 指定浏览器。
const assert = require("node:assert/strict");
const { resolve } = require("node:path");
const { test } = require("node:test");
const { chromium } = require("playwright");

// 两个像素分别模拟背景和文字；由内向外合成透明背景和整组透明度。
function textContrast(element) {
  const ctx = document.createElement("canvas").getContext("2d");
  ctx.fillStyle = getComputedStyle(element).color;
  ctx.fillRect(1, 0, 1, 1);
  for (let layer = element; layer; layer = layer.parentElement) {
    const style = getComputedStyle(layer);
    ctx.globalCompositeOperation = "destination-over";
    ctx.fillStyle = style.backgroundColor;
    ctx.fillRect(0, 0, 2, 1);
    ctx.globalCompositeOperation = "destination-in";
    ctx.fillStyle = `rgba(0, 0, 0, ${style.opacity})`;
    ctx.fillRect(0, 0, 2, 1);
  }
  const pixels = ctx.getImageData(0, 0, 2, 1).data;
  if (pixels[3] !== 255 || pixels[7] !== 255) throw new Error("测试页面缺少不透明底色");
  function luminance(offset) {
    return [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
      const channel = pixels[offset + i] / 255;
      return sum + weight * (channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4);
    }, 0);
  }
  const [low, high] = [luminance(0), luminance(4)].sort((a, b) => a - b);
  return (high + 0.05) / (low + 0.05);
}

async function readable(locator, label) {
  assert.ok(await locator.isVisible(), label);
  const ratio = await locator.evaluate(textContrast);
  assert.ok(ratio >= 4.5, `${label}: ${ratio.toFixed(2)}:1`);
}

async function jumpByKeyboard(nav, scope, target) {
  const form = nav.locator(`form.pagination-jump[data-page-jump="${scope}"]`);
  const input = form.locator('input[type="number"][name="page"]');
  await form.getByRole("button", {name: "跳转", exact: true}).press("Shift+Tab");
  assert.ok(await input.evaluate(el => el === document.activeElement && el.matches(":focus-visible") &&
    getComputedStyle(el).outlineStyle !== "none"), "Tab 可聚焦页码输入框并显示焦点");
  await input.fill(String(target));
  await input.press("Enter");
}

async function checkPaginationLayout(nav) {
  const controls = nav.locator(":scope > span.pagination-summary + div.pagination-controls");
  assert.equal(await controls.locator("button.outline-button.pagination-arrow[title][aria-label] svg").count(), 2);
  await readable(nav.locator(".pagination-summary"), "分页摘要");
  await readable(controls.locator(".pagination-position"), "当前页码");
  await readable(controls.locator('input[name="page"]'), "跳转页码");
  const layout = await nav.evaluate(el => {
    const bounds = el.getBoundingClientRect();
    const items = [...el.querySelectorAll(".pagination-summary, .pagination-position, button, input")];
    const boxes = items.map(item => item.getBoundingClientRect());
    const arrow = el.querySelector(".pagination-arrow").getBoundingClientRect();
    const submit = el.querySelector('button[type="submit"]').getBoundingClientRect();
    return {
      fitsViewport: document.documentElement.scrollWidth <= innerWidth + 1 && bounds.left >= -1 && bounds.right <= innerWidth + 1,
      fitsNav: boxes.every((box, i) => box.width > 0 && box.height > 0 && box.left >= bounds.left - 1 && box.right <= bounds.right + 1 &&
        box.top >= bounds.top - 1 && box.bottom <= bounds.bottom + 1 && items[i].scrollWidth <= items[i].clientWidth + 1),
      controlsInline: submit.top < arrow.bottom && arrow.top < submit.bottom,
      separated: boxes.every((box, i) => boxes.slice(0, i).every(other =>
        box.left >= other.right || box.right <= other.left || box.top >= other.bottom || box.bottom <= other.top)),
    };
  });
  assert.deepEqual(layout, {fitsViewport: true, fitsNav: true, controlsInline: true, separated: true}, await nav.getAttribute("aria-label"));
}

async function openDashboard(page, entry, handleAPI) {
  const origin = "https://gostat.test";
  await page.route(origin + "/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === entry) return route.fulfill({ path: resolve(__dirname, "../web/index.html") });
    const file = path.split("/").pop();
    if (path.startsWith("/assets/") && ["app.css", "reports.css", "app.js", "theme.js"].includes(file)) {
      return route.fulfill({ path: resolve(__dirname, "../web", file) });
    }
    return handleAPI(route, path);
  });
  await page.goto(origin + entry);
}

test("大网站列表先显示首批数字，所有批次完成后才显示汇总和截止时间", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(5000);
  const sites = Array.from({ length: 65 }, (_, i) => ({
    id: i + 1, name: `网站 ${i + 1}`, domain: `site-${i + 1}.test`, timezone: "UTC",
  }));
  let resume;
  const otherBatches = new Promise(resolve => { resume = resolve; });
  const requests = [];
  try {
    await openDashboard(page, "/user/", async (route, path) => {
      if (path === "/api/admin/bootstrap") return route.fulfill({ json: { sites, user: { username: "admin" } } });
      if (path !== "/api/admin/v2/site-metrics") return route.fulfill({ status: 404 });
      const ids = new URL(route.request().url()).searchParams.get("site_ids").split(",").map(Number);
      requests.push(ids);
      if (!ids.includes(1)) await otherBatches;
      const metrics = { pv: 4, uv: 3, ip: 2, visits: 1 };
      return route.fulfill({ json: {
        updated_at: ids.includes(1) ? "2026-12-08T10:00:15Z" : "2026-12-08T10:00:00Z",
        sites: ids.map(site_id => ({ site_id, today: metrics, yesterday: metrics })),
      } });
    });
    const pv = id => page.locator(`[data-site-row="${id}"] [data-metric="pv"]`);
    await pv(12).getByText("4", { exact: true }).waitFor();
    assert.equal(await pv(13).textContent(), "—");
    assert.equal(await page.locator("#site-total-pv").textContent(), "—");
    resume();
    await page.getByText("统计截止时间 2026-12-08 10:00:00（UTC）", { exact: true }).waitFor();
    assert.equal(await pv(65).textContent(), "4");
    assert.deepEqual(await page.locator(".site-kpi-grid strong").allTextContents(), ["260", "195", "130", "65"]);
    assert.deepEqual(requests.map(ids => ids.length).sort((a, b) => a - b), [3, 12, 50]);
    assert.equal(new Set(requests.flat()).size, sites.length);
  } finally {
    resume();
  }
});

test("蜘蛛首次汇总和积压自动刷新，追平后停止轮询", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage();
  const report = { spider: { crawler_types: 1, crawl_count: 42, crawl_pages: 7, crawler_ips: 2 }, rows: [] };
  let requests = 0;
  await openDashboard(page, "/analysis/spider/spider", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({ json: { sites: [{ id: 1, timezone: "UTC", name: "示例", domain: "site.test" }], user: {username: "admin"} } });
    if (path !== "/api/admin/v2/report/spider") return route.fulfill({ status: 404 });
    requests++;
    if (requests === 1) return route.fulfill({ json: { unavailable: { rows: "spider_rollup_building", spider: "spider_rollup_building" } } });
    if (requests === 2) return route.fulfill({ json: { ...report, coverage: { reason: "spider_rollup_lag" }, warnings: ["新抓取记录正在汇总。"] } });
    return route.fulfill({ json: { ...report, spider: { ...report.spider, crawl_count: 57 } } });
  });
  await page.getByText("正在汇总已记录的蜘蛛访问，完成后自动显示。", {exact: true}).waitFor();
  assert.equal(await page.locator(".spider-summary-strip").count(), 0);
  const summary = page.locator(".spider-summary-strip");
  await summary.getByText("42", {exact: true}).waitFor({timeout: 12000});
  await page.getByText("新抓取记录正在汇总。", {exact: true}).waitFor();
  await summary.getByText("57", {exact: true}).waitFor({timeout: 12000});
  assert.equal(await page.evaluate(() => state.realtimeTimer), null);
  assert.equal(requests, 3);
});

test("新老访客部分覆盖显示已识别人数和未分类差额", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(5000);
  const coverage = {
    start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z",
    state: "partial", accuracy: "estimated", reason: "detail_coverage_unavailable",
  };
  await openDashboard(page, "/analysis/audience/visitor", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({ json: {
      sites: [{id: 1, name: "影视", domain: "video.test", timezone: "UTC"}],
      user: {username: "admin"},
    } });
    if (path !== "/api/admin/v2/report/visitor") return route.fulfill({ status: 404 });
    return route.fulfill({ json: {
      type: "visitor",
      summary: {
        ip: 12336, uv: 64679, pv: 78194, visits: 66355, new_visitors: 0, old_visitors: 0,
        coverage,
      },
      series: [], rows: [], columns: [], coverage,
      unavailable: {
        rows: "detail_coverage_unavailable",
        "summary.new_visitors": "detail_coverage_unavailable",
        "summary.old_visitors": "detail_coverage_unavailable",
      },
      visitor_days: [{
        start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z",
        state: "partial", new_visitors: 12000, old_visitors: 40000, unclassified_visitors: 12679,
      }],
      updated_at: "2026-12-09T14:26:00Z",
    } });
  });
  await page.getByText("首次来访记录覆盖不完整", {exact: false}).waitFor();
  assert.equal(await page.locator("#visitor-day-select").count(), 0);
  assert.deepEqual(await page.locator(".visitor-report-table tbody td").allTextContents(),
    ["2026-12-09", "12,000", "40,000", "12,679"]);
  await page.setViewportSize({width: 390, height: 844});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1), true);
});

test("网站概况展示部分日新老访客证据并用短横区分未识别零值", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(5000);
  const coverage = {
    start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z",
    state: "partial", accuracy: "estimated", reason: "detail_coverage_unavailable",
  };
  await openDashboard(page, "/analysis/overview/overview", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({ json: {
      sites: [{id: 1, name: "影视", domain: "video.test", timezone: "UTC"}],
      user: {username: "admin"},
    } });
    if (path !== "/api/admin/v2/overview") return route.fulfill({ status: 404 });
    return route.fulfill({ json: {
      summary: {pv: 85639, uv: 70647, ip: 13111, visits: 72571, new_visitors: 0, old_visitors: 0, coverage},
      overview: {new_visitors: 0, old_visitors: 0},
      visitor_days: [{
        start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z", state: "partial",
        new_visitors: 6331, old_visitors: 0, unclassified_visitors: 64316,
      }],
      unavailable: {
        "overview.new_visitors": "detail_coverage_unavailable",
        "overview.old_visitors": "detail_coverage_unavailable",
      },
      coverage,
      updated_at: "2026-12-09T15:20:00Z",
    } });
  });
  const card = page.locator(".overview-grid .ranking-card").filter({hasText: "新老访客分布"});
  await card.getByText("6,331", {exact: true}).waitFor();
  assert.deepEqual(await card.locator("tbody td").allTextContents(), ["2026-12-09", "6,331", "—", "64,316"]);
  assert.match(await card.innerText(), /1 个可核实日期/);
  assert.match(await card.innerText(), /不会推断为新访客或老访客/);
  assert.doesNotMatch(await card.innerText(), /访客分类的数据不可用/);
  await page.setViewportSize({width: 390, height: 844});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1), true);
});

test("新老访客跨日估算显示人数、覆盖原因和估算说明", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(5000);
  const coverage = {
    start: "2026-12-07T00:00:00Z", end: "2026-12-09T00:00:00Z",
    state: "partial", accuracy: "estimated", reason: "daily_cohort_estimate",
  };
  await openDashboard(page, "/analysis/audience/visitor", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({ json: {
      sites: [{id: 1, name: "影视", domain: "video.test", timezone: "UTC"}],
      user: {username: "admin"},
    } });
    if (path !== "/api/admin/v2/report/visitor") return route.fulfill({ status: 404 });
    return route.fulfill({ json: {
      type: "visitor",
      summary: {pv: 10, uv: 7, ip: 4, visits: 10, new_visitors: 3, old_visitors: 4, coverage},
      series: [
        {start: "2026-12-07T00:00:00Z", end: "2026-12-08T00:00:00Z", pv: 4, uv: 3, ip: 2, visits: 4, new_visitors: 2, old_visitors: 1},
        {start: "2026-12-08T00:00:00Z", end: "2026-12-09T00:00:00Z", pv: 6, uv: 4, ip: 2, visits: 6, new_visitors: 1, old_visitors: 3},
      ],
      rows: [
        {rank: 1, key: "new", label: "新访客", dimension: "visitor_type", uv: 3, share: 3 / 7},
        {rank: 2, key: "old", label: "老访客", dimension: "visitor_type", uv: 4, share: 4 / 7},
      ],
      warnings: ["跨日新老访客按每日新增人数与周期 UV 估算；保留完整成员事实时会返回精确结果。"],
      coverage,
      updated_at: "2026-12-09T14:26:00Z",
    } });
  });
  await page.getByText("跨日新老访客按每日新增人数与周期 UV 估算", {exact: false}).first().waitFor();
  const rows = page.locator(".visitor-report-table tbody tr");
  assert.equal(await rows.count(), 3);
  assert.deepEqual(await rows.nth(0).locator("td").allTextContents(), ["已分类访客", "7", "100.00%"]);
  assert.deepEqual(await rows.nth(1).locator("td").allTextContents(), ["新访客", "3", "42.86%"]);
  assert.deepEqual(await rows.nth(2).locator("td").allTextContents(), ["老访客", "4", "57.14%"]);
  assert.equal(await page.locator(".metric-data-note").filter({hasText: "daily_cohort_estimate"}).count(), 0);
  await page.setViewportSize({width: 390, height: 844});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1), true);
});

test("实时访客按窗口和筛选分页，自动刷新保留跳页草稿与焦点", async t => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  await page.clock.install();
  const host = "shop.example.test";
  // 最近 5 分钟恰好一页，10 分钟有三页；每两条会话属于同一访客。
  const sessions = Array.from({length: 60}, (_, i) => ({
    key: "session-" + (i + 1), host: i % 10 === 9 ? "blog.example.test" : host,
    browser: i % 10 === 8 ? "Chrome" : "Firefox", page_views: 2,
    minuteAgo: i < 20 ? Math.floor(i / 4) : 5 + Math.floor((i - 20) / 8), visitor: Math.floor(i / 2), network: i % 4,
  }));
  const traffic = rows => ({pv: rows.length * 2, visits: rows.length,
    uv: new Set(rows.map(row => row.visitor)).size, ip: new Set(rows.map(row => row.network)).size});
  const calls = [];
  let updatedAt = Date.parse("2026-12-09T08:10:45Z");
  let refreshResponse;
  await openDashboard(page, "/analysis/traffic/realtime", async (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites: [{id: 1, name: "实时访客", domain: host, timezone: "UTC"}], user: {username: "admin"}}});
    if (path !== "/api/admin/v2/report/realtime") return route.fulfill({status: 404});
    const query = new URL(route.request().url()).searchParams;
    calls.push(query);
    if (refreshResponse) await refreshResponse;
    const minutes = Number(query.get("window")), size = Number(query.get("page_size"));
    if (![1, 5, 10, 30].includes(minutes)) return route.fulfill({status: 400});
    const offset = (Number(query.get("page") || 1) - 1) * size;
    const matching = sessions.filter(row => row.minuteAgo < minutes &&
      ["host", "browser"].every(key => !query.has(key) || row[key] === query.get(key)));
    const end = Math.floor(updatedAt / 60_000) * 60_000;
    const minuteStart = age => new Date(end - (age + 1) * 60_000).toISOString();
    const series = Array.from({length: minutes}, (_, i) => {
      const age = minutes - 1 - i;
      return {start: minuteStart(age), end: minuteStart(age - 1), ...traffic(matching.filter(row => row.minuteAgo === age))};
    });
    return route.fulfill({json: {window: minutes, summary: traffic(matching), series, total: matching.length,
      rows: matching.slice(offset, offset + size).map(({key, host, browser, page_views, minuteAgo}) =>
        ({key, host, browser, page_views, ended_at: minuteStart(minuteAgo)})), updated_at: new Date(updatedAt).toISOString()}});
  });

  const details = page.locator(".realtime-details-panel");
  const nav = details.locator("nav.pagination");
  const input = nav.locator('form.pagination-jump[data-page-jump="report"] input[name="page"]');
  const filters = details.locator("#realtime-filter-form");
  const hostFilter = filters.locator('select[name="host"]');
  const browserFilter = filters.locator('select[name="browser"]');
  const activeWindow = page.locator('[data-realtime-window][aria-pressed="true"]');
  async function checkPage({number, minutes, filtered = false, total, first, last}) {
    await details.locator(".realtime-total").getByText(total + " 条访问记录", {exact: true}).waitFor();
    await details.locator(`.realtime-table tbody > tr:first-child [data-row-key="session-${first}"]`).waitFor();
    const rows = details.locator("[data-realtime-row]");
    assert.equal(await rows.count(), Math.min(20, total - (number - 1) * 20));
    assert.equal(await rows.last().locator("[data-row-key]").getAttribute("data-row-key"), "session-" + last);
    const request = calls.at(-1), url = new URL(page.url()).searchParams;
    const scope = [String(minutes), filtered ? host : null, filtered ? "Firefox" : null];
    assert.deepEqual([request.get("page"), request.get("page_size"), request.get("window"), request.get("host"), request.get("browser")],
      [String(number), "20", ...scope]);
    assert.deepEqual([url.get("page") || "1", url.get("realtime_window"), url.get("host"), url.get("browser")], [String(number), ...scope]);
    assert.deepEqual([await activeWindow.getAttribute("data-realtime-window"), await hostFilter.inputValue() || null,
      await browserFilter.inputValue() || null], scope);
    assert.deepEqual(await page.locator(".active-visitor-hero strong, .active-metric-row b").allTextContents(),
      [total / 2, total * 2, total, 4].map(String));
    const points = JSON.parse(await page.locator('svg[data-chart-mode="realtime"]').getAttribute("data-chart-points"));
    assert.equal(points.length, minutes);
    assert.equal(points.reduce((sum, point) => sum + point[2], 0), total * 2);
    if (total <= 20) assert.equal(await details.locator(".pagination-controls, .pagination :is(button, input)").count(), 0);
    else assert.equal(await nav.locator(".pagination-position").textContent(), `第 ${number} / ${Math.ceil(total / 20)} 页`);
    return points.map(point => point.slice(2, 4));
  }

  await checkPage({number: 1, minutes: 5, total: 20, first: 1, last: 20});
  await page.getByRole("button", {name: "最近 10 分钟", exact: true}).click();
  const all = {minutes: 10, total: 60};
  const trend = await checkPage({...all, number: 1, first: 1, last: 20});
  await nav.getByRole("button", {name: "下一页"}).click();
  assert.deepEqual(await checkPage({...all, number: 2, first: 21, last: 40}), trend);

  await hostFilter.selectOption(host);
  await browserFilter.selectOption("Firefox");
  await filters.getByRole("button", {name: "查询"}).click();
  const filtered = {minutes: 10, filtered: true, total: 48};
  const filteredTrend = await checkPage({...filtered, number: 1, first: 1, last: 24});
  await jumpByKeyboard(nav, "report", 3);
  const lastPage = {...filtered, number: 3, first: 51, last: 58};
  assert.deepEqual(await checkPage(lastPage), filteredTrend);
  assert.ok(await nav.getByRole("button", {name: "下一页"}).isDisabled());

  await input.fill("1");
  const beforeRefresh = calls.length;
  updatedAt += 30_000;
  let release;
  refreshResponse = new Promise(resolve => { release = resolve; });
  try {
    await page.clock.fastForward(30_000);
    await page.locator('#content[aria-busy="true"]').waitFor({state: "attached"});
    await input.fill("2");
  } finally {
    release();
    refreshResponse = null;
  }
  await page.locator(".realtime-head-time").getByText(/08:11/).waitFor();
  assert.equal(calls.length, beforeRefresh + 1);
  assert.deepEqual(await checkPage(lastPage), filteredTrend);
  assert.equal(await input.inputValue(), "2");
  assert.ok(await input.evaluate(el => el === document.activeElement));
  await page.keyboard.press("Enter");
  assert.deepEqual(await checkPage({...filtered, number: 2, first: 25, last: 48}), filteredTrend);
  await page.getByRole("button", {name: "最近 5 分钟", exact: true}).click();
  await checkPage({number: 1, minutes: 5, filtered: true, total: 16, first: 1, last: 18});
});

test("访问明细完整显示长域名，单页无翻页按钮，展开再收起保持按钮与焦点", async (t) => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const host = "visits." + "a".repeat(44) + ".shop.example.test";
  const origin = `http://${host}:8081`;
  for (const width of [1280, 390]) {
    const page = await browser.newPage({viewport: {width, height: 820}, colorScheme: width > 390 ? "light" : "dark"});
    page.setDefaultTimeout(5000);
    await openDashboard(page, "/analysis/traffic/visits", (route, path) => {
      if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites: [{id: 1, name: "示例", domain: "example.test", timezone: "UTC"}], user: {username: "admin"}}});
      if (path !== "/api/admin/v2/report/visits") return route.fulfill({status: 404});
      return route.fulfill({json: {type: "visits", rows: [{key: "one", host, entry_path: origin + "/article", exit_path: "/end", browser: "unknown", page_views: 1}], updated_at: "2026-12-09T06:00:00Z"}});
    });
    const hostCell = page.locator(".visits-table .session-host span");
    await hostCell.waitFor();
    assert.equal(await hostCell.textContent(), origin);
    assert.equal(await hostCell.evaluate(el => el.scrollWidth <= el.clientWidth + 1 && el.scrollHeight <= el.clientHeight + 1), true);
    assert.equal(await page.locator("[data-visits-page], .pagination :is(button, input)").count(), 0);
    await page.getByText("显示 1 条记录", {exact: true}).waitFor();
    const button = page.locator(".visits-table .realtime-detail-toggle");
    await button.focus();
    await button.press("Enter");
    const detail = page.locator(".visits-table .realtime-detail-row");
    await detail.getByText(origin + "/end", {exact: true}).waitFor();
    assert.ok((await detail.textContent()).includes("浏览器未识别"));
    await button.press("Space");
    assert.equal(await button.getAttribute("aria-expanded"), "false");
    assert.equal(await button.textContent(), "详情");
    assert.equal(await detail.isVisible(), false);
    assert.equal(await button.evaluate(el => el === document.activeElement), true);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), true);
    await page.close();
  }
});

test("移动端访问明细保留组合筛选，游标翻页和页码表单可交替使用", async t => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport: {width: 390, height: 844}, colorScheme: "dark", isMobile: true, hasTouch: true});
  page.setDefaultTimeout(5000);
  const host = "shop.example.test";
  const sessions = Array.from({length: 45}, (_, i) => ({key: "visit-" + (i + 1),
    host: i === 0 ? "blog.example.test" : host, browser: i === 1 ? "Chrome" : "Firefox", page_views: 1}));
  const calls = [];
  await openDashboard(page, "/analysis/traffic/visits", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites: [{id: 1, name: "访问明细", domain: host, timezone: "UTC"}], user: {username: "admin"}}});
    if (path !== "/api/admin/v2/report/visits") return route.fulfill({status: 404});
    const params = new URL(route.request().url()).searchParams;
    calls.push(params);
    const filtered = sessions.filter(row => ["host", "browser"].every(key => !params.has(key) || params.get(key) === row[key]));
    const cursor = params.get("cursor");
    const start = cursor ? {"after-20": 20, "after-40": 40}[cursor] : (Number(params.get("page") || 1) - 1) * 20;
    if (!Number.isInteger(start)) return route.fulfill({status: 400});
    return route.fulfill({json: {rows: filtered.slice(start, start + 20), total: filtered.length,
      current_cursor: start ? "after-" + start : "", next_cursor: start + 20 < filtered.length ? "after-" + (start + 20) : ""}});
  });
  const filters = page.locator("#visits-filter-form");
  const nav = page.locator("nav.pagination.visits-pagination");
  const form = nav.locator('form.pagination-jump[data-page-jump="visits"]');
  const input = form.locator('input[name="page"]');
  const submit = form.getByRole("button", {name: "跳转", exact: true});
  const firstKey = () => page.locator(".visits-table [data-row-key]").first().getAttribute("data-row-key");
  await filters.getByLabel("受访域名").fill(host);
  await filters.getByLabel("浏览器").fill("Firefox");
  await filters.getByRole("button", {name: "查询"}).tap();
  await nav.locator(".pagination-summary").getByText(/共 43 条/).waitFor();
  assert.equal(await firstKey(), "visit-3");
  await nav.getByRole("button", {name: "下一页"}).tap();
  await page.locator('.visits-table [data-row-key="visit-23"]').waitFor();
  assert.equal(await firstKey(), "visit-23");
  await checkPaginationLayout(nav);
  await input.fill("4");
  await submit.click();
  assert.ok(await input.evaluate(el => el.validity.rangeOverflow));
  await jumpByKeyboard(nav, "visits", 1);
  await page.locator('.visits-table [data-row-key="visit-3"]').waitFor();
  await input.fill("3");
  await submit.tap();
  await page.locator('.visits-table [data-row-key="visit-43"]').waitFor();
  assert.equal(await firstKey(), "visit-43");
  assert.ok(await nav.getByRole("button", {name: "下一页"}).isDisabled());
  assert.equal(await filters.getByLabel("受访域名").inputValue(), host);
  assert.equal(await filters.getByLabel("浏览器").inputValue(), "Firefox");
  assert.ok(calls.slice(1).every(p => p.get("host") === host && p.get("browser") === "Firefox"));
  assert.deepEqual(calls.map(p => [p.get("cursor"), p.get("page") || "1"]),
    [[null, "1"], [null, "1"], ["after-20", "1"], [null, "1"], [null, "3"]]);
});

test("受访域名树默认收起，展开只刷新内容面板并保留焦点与滚动位置", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: "light" });
  const roots = [
    {key: "example.com", label: "example.com", domains: 3, pv: 18, uv: 7, ip: 5, visits: 7, share: .75, accuracy: "exact"},
    {key: "example.net", label: "example.net", domains: 1, pv: 6, uv: 3, ip: 2, visits: 2, share: .25, accuracy: "exact"},
  ];
  const rows = [
    {key: "https://api.example.com", label: "api", dimension: "host", pv: 8, uv: 4, ip: 3, visits: 3, share: .4},
    {key: "https://dev.api.example.com", label: "dev", dimension: "host", pv: 4, uv: 2, ip: 1, visits: 1, share: .2},
    {key: "https://v2.edge.dev.api.example.com", label: "v2", dimension: "host", pv: 2, uv: 1, ip: 1, visits: 1, share: .1},
    {key: "https://www.example.com", label: "www", dimension: "host", pv: 6, uv: 3, ip: 2, visits: 2, share: .3},
  ];
  let expanded = false;
  await openDashboard(page, "/analysis/content/domains", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({ json: {
      sites: [{id: 1, name: "域名示例", domain: "example.com", timezone: "UTC"}], user: {username: "admin"},
    } });
    if (path !== "/api/admin/v2/report/domain") return route.fulfill({ status: 404 });
    const root = new URL(route.request().url()).searchParams.get("root_domain") || "";
    expanded = root === "example.com";
    return route.fulfill({ json: {
      type: "domain", summary: {pv: 24, uv: 10, ip: 7, visits: 9}, series: [], warnings: [],
      domain_roots: roots, domain_roots_total: 2, domain_root_page: 1, domain_root: expanded ? "example.com" : "",
      rows: expanded ? rows : [], total: expanded ? rows.length : null,
      coverage: {start: "2026-12-09T00:00:00Z", end: "2026-12-10T00:00:00Z", state: "complete", accuracy: "exact"},
      updated_at: "2026-12-09T08:00:00Z",
    } });
  });
  await page.locator('[data-domain-root-toggle="example.com"]').waitFor();
  assert.equal(await page.locator('[data-domain-node="api.example.com"]').count(), 0);
  await page.evaluate(() => {
    window.__domainFilter = document.querySelector(".filter-bar");
    window.__domainHeader = document.querySelector(".report-heading");
    window.__domainScroll = scrollY;
  });
  await page.locator('[data-domain-root-toggle="example.com"]').click();
  await page.locator('[data-domain-node="api.example.com"]').waitFor();
  const expandedState = await page.evaluate(() => ({
    sameFilter: window.__domainFilter === document.querySelector(".filter-bar"),
    sameHeader: window.__domainHeader === document.querySelector(".report-heading"),
    scrollDelta: scrollY - window.__domainScroll,
    focus: document.activeElement?.dataset?.domainRootToggle || "",
  }));
  assert.deepEqual(expandedState, {sameFilter: true, sameHeader: true, scrollDelta: 0, focus: "example.com"});
  assert.equal(await page.locator(".domain-child-pagination-row, .pagination :is(button, input)").count(), 0);
  assert.match(await page.locator(".report-list-panel .pagination-summary").textContent(), /2 个/);

  await page.setViewportSize({ width: 390, height: 844 });
  await page.locator(".domain-tree-group-row").waitFor();
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  assert.equal(await page.evaluate(() => [...document.querySelectorAll(".domain-tree-group-row td[data-label]")]
    .every(td => getComputedStyle(td).display === "none")), true);
});

test("根域名和子域名独立跳页，最后一组的分页紧跟根行，单页组省略分页", async t => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport: {width: 1280, height: 840}});
  page.setDefaultTimeout(5000);
  const lastRoot = "reports-" + "a".repeat(45) + ".test";
  const roots = Array.from({length: 42}, (_, i) => ({
    key: i === 41 ? lastRoot : `site-${i + 1}.test`, domains: i === 0 || i === 41 ? 22 : 1,
  }));
  const calls = [];
  await openDashboard(page, "/analysis/content/domains", (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites: [{id: 1, name: "域名", domain: "site-1.test", timezone: "UTC"}], user: {username: "admin"}}});
    if (path !== "/api/admin/v2/report/domain") return route.fulfill({status: 404});
    const params = new URL(route.request().url()).searchParams;
    const rootPage = Number(params.get("root_page") || 1), childPage = Number(params.get("page") || 1);
    const root = params.get("root_domain") || "";
    const total = roots.find(item => item.key === root)?.domains || 0;
    calls.push([rootPage, root, childPage]);
    const children = Array.from({length: total}, (_, i) => ({key: `https://host-${String(i + 1).padStart(2, "0")}.${root}`, ip: total - i}));
    return route.fulfill({json: {domain_roots: roots.slice((rootPage - 1) * 20, rootPage * 20), domain_roots_total: roots.length,
      domain_root_page: rootPage, domain_root: root, total, rows: children.slice((childPage - 1) * 20, childPage * 20)}});
  });
  const table = page.locator(".domain-tree-table");
  const rootNav = page.locator("nav.pagination.domain-root-pagination");
  const toggle = root => table.locator(`[data-domain-root-toggle="${root}"]`);
  const childNav = root => table.locator(`tr[data-domain-node="${root}"] + tr.domain-child-pagination-row nav.pagination.domain-child-pagination`);
  const firstChild = host => table.locator(`tr.domain-child-pagination-row + tr[data-domain-node="${host}"]`);
  await toggle("site-1.test").click();
  await childNav("site-1.test").waitFor();
  await firstChild("host-01.site-1.test").waitFor();
  await jumpByKeyboard(rootNav, "root", 3);
  await toggle("site-41.test").click();
  await table.locator('[data-domain-node="host-01.site-41.test"]').waitFor();
  assert.equal(await table.locator(".domain-child-pagination-row").count(), 0);
  assert.match(await table.locator('[data-domain-node="site-41.test"] small').textContent(), /1 个域名/);

  await page.setViewportSize({width: 320, height: 840});
  await toggle(lastRoot).click();
  const nav = childNav(lastRoot);
  await firstChild("host-01." + lastRoot).waitFor();
  await jumpByKeyboard(nav, "report", 2);
  await firstChild("host-21." + lastRoot).waitFor();
  assert.equal(await table.locator(".domain-child-pagination-row").count(), 1);
  assert.ok(await nav.getByRole("button", {name: "下一页"}).isDisabled());
  const url = new URL(page.url()).searchParams;
  assert.deepEqual([url.get("root_page"), url.get("root_domain"), url.get("page")], ["3", lastRoot, "2"]);
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({width, height: 840});
    for (const colorScheme of ["light", "dark"]) {
      await page.emulateMedia({colorScheme});
      await page.locator(`html[data-theme="${colorScheme}"]`).waitFor({state: "attached"});
      await checkPaginationLayout(nav);
      await checkPaginationLayout(rootNav);
    }
    assert.ok(await nav.evaluate(el => {
      const row = el.closest("tr"), box = el.getBoundingClientRect();
      const root = row.previousElementSibling.getBoundingClientRect(), child = row.nextElementSibling.getBoundingClientRect();
      return box.left > root.left && box.top >= root.bottom - 1 && box.bottom <= child.top + 1;
    }), `${width}px 子分页在对应根行与首条子记录之间缩进显示`);
    assert.ok(await rootNav.evaluate(el => !el.closest(".table-scroll, table") && el.getBoundingClientRect().top >=
      document.querySelector(".domain-tree-table").getBoundingClientRect().bottom - 1), "根分页在表格下方");
  }
  await jumpByKeyboard(rootNav, "root", 2);
  await toggle("site-21.test").waitFor();
  assert.equal(await table.locator(".domain-child-pagination-row").count(), 0);
  assert.deepEqual(calls, [[1, "", 1], [1, "site-1.test", 1], [3, "", 1], [3, "site-41.test", 1],
    [3, lastRoot, 1], [3, lastRoot, 2], [2, "", 1]]);
});

test("切换网站、周期和访客类型时隔离旧域名，超时后可以恢复", async (t) => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport: {width: 390, height: 844}, colorScheme: "dark"});
  page.setDefaultTimeout(5000);
  const sites = [
    {id: 1, name: "甲站", domain: "alpha.test", timezone: "UTC"},
    {id: 2, name: "乙站", domain: "beta.test", timezone: "Asia/Shanghai"},
  ];
  let releaseTimeout;
  const responseGate = new Promise(resolve => { releaseTimeout = resolve; });
  t.after(releaseTimeout);
  const calls = [];
  await openDashboard(page, "/analysis/content/domains", async (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites, user: {username: "admin"}}});
    if (path !== "/api/admin/v2/report/domain") return route.fulfill({status: 404});
    const query = new URL(route.request().url()).searchParams;
    calls.push(query);
    const site = sites.find(item => String(item.id) === query.get("site_id"));
    if (site.id === 2 && calls.length === 2) {
      await responseGate;
      return route.fulfill({status: 504, json: {message: "查询超时"}});
    }
    const root = {key: site.domain, pv: 21, uv: 7, ip: 5, visits: 6, domains: 1, accuracy: "exact"};
    return route.fulfill({json: {domain_roots: [root], domain_roots_total: 1, rows: []}});
  });
  await page.locator('[data-domain-node="alpha.test"]').waitFor();
  await page.locator("#site-switcher").click();
  await page.locator('#site-menu [data-site-id="2"]').click();
  await page.getByText("正在加载报表", {exact: true}).waitFor();
  assert.equal(await page.locator('[data-domain-node="alpha.test"]').count(), 0);
  releaseTimeout();
  await page.getByRole("heading", {name: "报表加载失败"}).waitFor();
  await page.getByRole("button", {name: "重新加载"}).click();
  await page.locator('[data-domain-node="beta.test"]').waitFor();
  assert.match(await page.locator(".report-meta").textContent(), /乙站.*Asia\/Shanghai/);
  await page.getByRole("button", {name: "近 30 天"}).click();
  await page.locator('[data-preset="30d"][aria-pressed="true"]').waitFor();
  await page.getByRole("button", {name: "老访客"}).click();
  await page.locator('[data-visitor="old"][aria-pressed="true"]').waitFor();
  await page.getByRole("combobox", {name: "域名排序指标"}).selectOption("visits");
  await page.locator('[data-domain-sort] option[value="visits"][selected]').waitFor({state: "attached"});
  assert.equal(calls.at(-1).get("metric"), "visits");
  assert.equal(calls.at(-1).get("visitor"), "old");
  assert.equal(calls.at(-1).get("site_id"), "2");
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

for (const theme of ["light", "dark"]) {
  test(`${theme}: 筛选、分页和图表提示的文字清晰可读`, async (t) => {
    const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
    t.after(() => browser.close());
    const page = await browser.newPage();
    await page.setContent('<!doctype html><main id="content" class="report-page"></main>');
    const asset = (file) => resolve(__dirname, "../web", file);
    for (const file of ["app.css", "reports.css"]) await page.addStyleTag({ path: asset(file) });
    await page.addScriptTag({ path: asset("app.js") });
    await page.evaluate((theme) => {
      document.documentElement.dataset.theme = theme;
      state.site = { name: "示例", timezone: "UTC" };
      state.compare = "previous";
      state.range = { start: "2026-01-02", end: "2026-01-02" };
      const point = { start: "2026-01-02T00:00:00Z", end: "2026-01-02T01:00:00Z", ip: 8, compare_ip: 5 };
      const content = document.querySelector("#content");
      content.innerHTML = filterBar(true, true) + renderTrend([point], "ip", true) +
        renderRealtimePage({ window: 5 }) + reportPagination(20, ROUTES.pages, 21);
      content.addEventListener("keydown", handleChartKeydown);
    }, theme);
    for (const group of ["date-tabs", "visitor-tabs", "visits-device-tabs", "chart-tabs", "realtime-window-tabs"]) {
      const selected = page.locator(`.${group} button[aria-pressed=true]`);
      const other = page.locator(`.${group} button[aria-pressed=false]`).first();
      await selected.focus();
      await readable(selected, group + " 聚焦");
      await selected.hover();
      await readable(selected, group + " 已选悬停");
      await other.hover();
      await readable(other, group + " 未选悬停");
    }
    await readable(page.locator("button[data-report-page]:disabled").first(), "禁用分页");
    await page.locator('svg[data-chart-mode="trend"]').press("End");
    const fields = page.locator("#trend-chart-tooltip .chart-hover-tooltip-row > *");
    assert.equal(await fields.count(), 4);
    for (const field of await fields.all()) await readable(field, "图表提示 " + await field.textContent());
  });
}

test("设置分区在桌面和手机之间同步，切换后保留表单草稿", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 }, colorScheme: "light" });
  const responses = {
    bootstrap: { user: { username: "admin" }, deployment_admin: true },
    "global-settings": { retention: {}, config_version: 0 },
    "runtime-settings": { database: { host: "db" } },
    "ipdb-updates": {},
    "runtime-status": { limits: { login_rate_per_minute: 100 } },
  };
  const requests = [];
  await openDashboard(page, "/settings/general", (route, path) => {
    const file = path.split("/").pop();
    if (!Object.hasOwn(responses, file)) return route.fulfill({ status: 404 });
    requests.push(file);
    return route.fulfill({ json: responses[file] });
  });
  const tabs = page.getByRole("tablist", { name: "设置分区" }).getByRole("tab");
  const pane = page.getByRole("tabpanel");
  const select = page.locator("#settings-section-select");
  await pane.waitFor();
  assert.equal(await tabs.count(), 6);
  assert.equal(await pane.count(), 1);
  assert.equal(await page.getByText(/^(系统管理|设置分区)$/).count(), 0);
  await readable(page.getByRole("tab", { selected: true }), "浅色选中的设置分区");
  await page.locator("#global-retention-detail").fill("205");
  assert.deepEqual(requests, ["bootstrap", "global-settings"]);
  await tabs.first().press("ArrowDown");
  assert.equal(await pane.getAttribute("id"), "settings-pane-aggregation");
  await page.getByRole("tab", { selected: true }).press("ArrowDown");
  assert.equal(await pane.getAttribute("id"), "settings-pane-runtime");
  await page.locator("#runtime-limit-login").fill("900");
  await page.getByRole("tab", { name: "服务连接" }).click();
  await page.locator("#runtime-db-host").fill("draft.example");
  await page.setViewportSize({ width: 320, height: 720 });
  assert.equal(await tabs.count(), 0);
  assert.ok(await page.getByRole("combobox", { name: "设置分区" }).isVisible());
  assert.equal(await select.inputValue(), "connections");
  await page.emulateMedia({ colorScheme: "dark" });
  await readable(select, "深色手机分区菜单");
  for (const key of ["retention", "aggregation", "runtime", "ipdb", "login", "connections"]) {
    await select.selectOption(key);
    assert.equal(await pane.count(), 1);
    assert.equal(await pane.getAttribute("id"), "settings-pane-" + key);
    const heading = pane.getByRole("heading", { level: 2 });
    assert.equal(await heading.textContent(), await select.locator("option:checked").textContent());
    assert.equal(await heading.evaluate(node => getComputedStyle(node).clipPath), "inset(50%)");
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), key + " 横向溢出");
  }
  assert.equal(await page.locator("#runtime-db-host").inputValue(), "draft.example");
  await select.selectOption("runtime");
  await readable(page.locator('[data-runtime-limit="login"] [data-runtime-effective]'), "生效的限额");
  assert.equal(await page.locator("#runtime-limit-login").inputValue(), "900");
  await page.setViewportSize({ width: 1280, height: 800 });
  const active = page.getByRole("tab", { selected: true });
  assert.equal(await active.getAttribute("data-settings-tab"), "runtime");
  assert.equal(await pane.getByRole("heading", { level: 2 }).evaluate(node => getComputedStyle(node).clipPath), "none");
  await active.press("Home");
  assert.equal(await page.locator("#global-retention-detail").inputValue(), "205");
  assert.equal(requests.filter(key => key === "global-settings").length, 1);
});

test("慢配置不阻塞连接表单，实时分区只在可见时轮询，撤权后移除全局设置", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const requests = [];
  const count = name => requests.filter(key => key === name).length;
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  t.after(release);
  let revoked = false;
  await openDashboard(page, "/settings/general", async (route, path) => {
    const key = path.split("/").pop();
    requests.push(key);
    if (key === "bootstrap") return route.fulfill({json: {user: {username: "owner"}, deployment_admin: true}});
    if (key === "global-settings") {
      await gate;
      return route.fulfill({json: {retention: {}, config_version: 0, runtime: {runtime_config_path: "/private/config"}}});
    }
    if (key === "runtime-settings") return route.fulfill({json: {database: {host: "db"}}});
    if (key === "runtime-status") {
      if (revoked) return route.fulfill({status: 403, json: {error: "deployment_admin_required"}});
      if (count(key) === 1) return route.fulfill({status: 503, json: {message: "运行信息暂不可用"}});
      return route.fulfill({json: {limits: {login_rate_per_minute: 100}, counts: {sites: count(key)}}});
    }
    if (key === "ipdb-updates") return route.fulfill({json: {interval_hours: 24, version: "版本 " + count(key)}});
    if (key === "audit") {
      if (count(key) === 1) return route.fulfill({status: 503, json: {message: "审计暂不可用"}});
      if (count(key) === 3) return route.fulfill({status: 401});
      return route.fulfill({json: {items: [{action: "site.update", target_type: "site", target_id: 9}]}});
    }
    return route.fulfill({status: 404});
  });
  const tab = key => page.locator('[data-settings-tab="' + key + '"]');
  await page.locator("#settings-notice-retention").getByText("正在加载设置").waitFor();
  await tab("connections").click();
  const host = page.locator("#runtime-db-host");
  await host.fill("draft.example");
  assert.deepEqual(requests, ["bootstrap", "global-settings", "runtime-settings"]);
  assert.equal(await page.locator("#global-retention-form").count(), 0);
  release();
  await page.locator("#runtime-config-path").getByText("/private/config").waitFor();
  assert.equal(await host.inputValue(), "draft.example");
  await page.clock.install();
  await tab("runtime").click();
  const pane = page.getByRole("tabpanel");
  await pane.getByText(/运行信息暂不可用/).waitFor();
  await pane.getByRole("button", {name: "重试"}).click();
  await page.locator("#runtime-site-count").getByText("2", {exact: true}).waitFor();
  await page.locator("#runtime-limit-login").fill("500");
  await page.clock.fastForward(10000);
  await page.locator("#runtime-site-count").getByText("3", {exact: true}).waitFor();
  assert.equal(await page.locator("#runtime-limit-login").inputValue(), "500");
  await tab("ipdb").click();
  await pane.getByText("版本 1", {exact: true}).waitFor();
  await page.locator("#ipdb-interval").selectOption("72");
  await page.clock.fastForward(30000);
  await pane.getByText("版本 2", {exact: true}).waitFor();
  assert.equal(await page.locator("#ipdb-interval").inputValue(), "72");
  assert.equal(count("runtime-status"), 3);
  await tab("connections").click();
  await page.clock.fastForward(30000);
  assert.equal(count("ipdb-updates"), 2);
  assert.equal(await host.inputValue(), "draft.example");
  revoked = true;
  await tab("runtime").click();
  await page.getByRole("heading", {name: "账号信息"}).waitFor();
  assert.equal(new URL(page.url()).pathname, "/settings/account");
  assert.equal(await host.count(), 0);
  assert.equal(await page.locator("#settings-link").getAttribute("data-route"), "account");
  await tab("password").click();
  await page.locator("#password-current").fill("draft-password");
  assert.equal(count("audit"), 0);
  await tab("audit").click();
  await pane.getByText(/审计暂不可用/).waitFor();
  await pane.getByRole("button", {name: "重试"}).click();
  await pane.getByText("修改网站设置").waitFor();
  await tab("password").click();
  assert.equal(await page.locator("#password-current").inputValue(), "draft-password");
  await tab("audit").click();
  await page.getByRole("heading", {name: "登录已过期"}).waitFor();
  await page.clock.fastForward(30000);
  assert.equal(await tab("audit").count(), 0);
  assert.equal(count("audit"), 3);
  assert.equal(count("runtime-status"), 4);
  assert.equal(count("ipdb-updates"), 2);
  assert.equal(count("bootstrap"), 1);
});

test("趋势切指标复用序列，筛选与分页请求真实条件，导出只在点击后读取", async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const calls = [], sites = [{id: 7, name: "主站", domain: "main.example", timezone: "UTC"},
    {id: 8, name: "分站", domain: "other.example", timezone: "UTC"}];
  const list = key => calls.filter(call => call.key === key);
  await openDashboard(page, "/analysis/traffic/trend", async (route, path) => {
    const key = path.split("/").pop();
    const params = new URL(route.request().url()).searchParams;
    calls.push({key, params});
    if (key === "bootstrap") return route.fulfill({json: {sites, user: {username: "viewer"}}});
    const values = {ip: 7, pv: 18, uv: 12, visits: 14, compare_ip: 7, compare_pv: 9, compare_uv: 4, compare_visits: 7};
    if (key === "trend") return route.fulfill({json: {summary: values, rows: [{...values, label: "时间桶"}],
      series: [{...values, start: "2026-11-01T00:00:00Z", end: "2026-11-01T01:00:00Z"}]}});
    if (key === "page") {
      const offset = (Number(params.get("page")) - 1) * 20;
      return route.fulfill({json: {summary: values, total: 22,
        rows: Array.from({length: Math.min(20, 22 - offset)}, (_, i) => ({...values,
          key: "/guide/" + (offset + i + 1), label: "受访样本 " + (offset + i + 1)}))}});
    }
    if (key === "overview") {
      if (list(key).length === 2) return route.fulfill({status: 409, json: {error: "site_data_clearing", message: "站点数据正在清空"}});
      return route.fulfill({json: {summary: values, overview: {top_pages: [{key: "/guide", label: "旧快照页面", pv: 18}]}}});
    }
    if (key === "export") {
      if (list(key).length === 1) return route.fulfill({status: 503, json: {message: "生成暂不可用"}});
      return route.fulfill({contentType: "text/csv", body: "date,pv,uv,ip,visits\n2026-11-01,18,12,7,14\n"});
    }
    return route.fulfill({status: 404});
  });
  await page.locator('[data-chart-metric="pv"]').click();
  assert.equal(new URL(page.url()).searchParams.get("metric"), "pv");
  assert.equal(list("trend").length, 1);
  await page.locator("[data-compare-control]").selectOption("previous");
  const detail = page.locator(".trend-detail-table");
  await detail.getByText("+100.00%").waitFor();
  await page.locator('[data-summary-metric="uv"]').click();
  await detail.getByText("+200.00%").waitFor();
  assert.equal(list("trend").length, 2);
  await page.locator('[data-visitor="new"]').click();
  await detail.waitFor();
  assert.equal(list("trend").length, 3);
  assert.equal(list("trend")[2].params.get("visitor"), "new");
  assert.ok(list("trend").every(call => !call.params.has("view")));
  await page.locator("#site-switcher").click();
  await page.locator('#site-menu [data-site-id="8"]').click();
  await detail.waitFor();
  assert.equal(list("trend").at(-1).params.get("site_id"), "8");
  await page.locator('[data-nav-section="content"]').click();
  await page.locator('[data-nav-key="pages"]').click();
  await page.getByText("受访样本 1", {exact: true}).waitFor();
  await page.locator('[data-report-page="2"]').click();
  await page.getByText("受访样本 21", {exact: true}).waitFor();
  assert.deepEqual(list("page").map(c => c.params.get("view")), ["table", "table"]);
  assert.equal(list("page")[1].params.get("site_id"), "8");
  await jumpByKeyboard(page.locator("nav.pagination"), "report", 1);
  await page.getByText("受访样本 1", {exact: true}).waitFor();
  assert.deepEqual(list("page").map(call => call.params.get("page")), ["1", "2", "1"]);
  await page.locator('[data-nav-key="overview"]').click();
  const oldRow = page.locator(".rank-table td").filter({hasText: "旧快照页面"});
  await oldRow.waitFor();
  await page.getByRole("button", {name: "刷新概况"}).click();
  await page.getByText("站点数据正在清空", {exact: true}).waitFor();
  assert.equal(await oldRow.count(), 0);
  assert.ok(await page.getByRole("button", {name: "重新加载"}).isVisible());
  assert.ok(list("overview").every(call => call.params.get("view") === "dashboard"));
  await page.locator('[data-nav-key="export"]').click();
  const download = page.getByRole("button", {name: "下载 CSV"});
  await download.waitFor();
  assert.equal(list("export").length, 0);
  await download.click();
  await page.getByRole("alert").getByText("生成暂不可用").waitFor();
  const complete = page.waitForEvent("download");
  await download.click();
  assert.equal((await complete).suggestedFilename(), "gostat-report.csv");
  assert.equal(list("export").length, 2);
  assert.equal(list("export")[1].params.get("site_id"), "8");
  assert.equal(list("bootstrap").length, 1);
});

test("会话过期后迟到的创建响应不恢复网站或表单", async t => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const site = {id: 1, name: "只读网站", domain: "readonly.test", timezone: "UTC", can_manage: false};
  let submit, finish, expire;
  const submitted = new Promise(resolve => { submit = resolve; });
  const pending = new Promise(resolve => { finish = resolve; });
  const metrics = new Promise(resolve => { expire = resolve; });
  t.after(finish);
  t.after(expire);
  await openDashboard(page, "/user/", async (route, path) => {
    if (path === "/api/admin/bootstrap") return route.fulfill({json: {sites: [site], user: {username: "admin"}}});
    if (path === "/api/admin/v2/site-metrics") {
      await metrics;
      return route.fulfill({status: 401, json: {error: "unauthorized"}});
    }
    if (route.request().method() === "POST" && path === "/api/admin/sites") {
      submit();
      await pending;
      return route.fulfill({status: 201, json: {...site, id: 2, name: "迟到的数据", can_manage: true}});
    }
    return route.fulfill({status: 404});
  });
  const row = page.locator('[data-site-row="1"]');
  await row.waitFor();
  assert.equal(await row.getByRole("button", {name: "网站设置"}).count(), 0);
  await page.getByRole("button", {name: "添加网站", exact: true}).click();
  const dialog = page.getByRole("dialog", {name: "添加统计网站"});
  await dialog.getByLabel("网站名称").fill("迟到的数据");
  await dialog.getByLabel("网站域名").fill("new.example");
  await dialog.getByRole("button", {name: "创建网站"}).click();
  await submitted;
  expire();
  await page.getByRole("heading", {name: "登录已过期"}).waitFor();
  finish();
  await page.locator('#add-site-dialog:not([aria-busy])').waitFor({state: "attached"});
  assert.equal(await page.evaluate(() => state.sites.length), 0);
  assert.equal(await page.locator("#new-site-domain").inputValue(), "");
  assert.equal(await page.locator("dialog[open]").count(), 0);
  assert.equal(await page.locator("#toast.show").count(), 0);
});

for (const [colorScheme, width] of [["light", 1280], ["dark", 320]]) {
  test(`${colorScheme}: 重置密钥和永久删除只作用于已确认的网站`, async (t) => {
    const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
    t.after(() => browser.close());
    const page = await browser.newPage({ colorScheme, viewport: { width, height: 800 } });
    page.setDefaultTimeout(5000);
    const sites = [
      { id: 1, name: "主站", domain: "main.example", timezone: "UTC", public_key: "first-key" },
      { id: 2, name: "访问统计 <移动版>", domain: "statistics-mobile-development-environment.example.test", timezone: "UTC", public_key: "old-key" },
    ];
    const writes = [];
    let finishReset;
    const waitForReset = new Promise(resolve => { finishReset = resolve; });
    let failDelete = true;
    await openDashboard(page, "/user/", async (route, path) => {
      if (path === "/api/admin/bootstrap") return route.fulfill({ json: { sites, user: { username: "admin" } } });
      if (path === "/api/admin/v2/site-metrics") {
        const ids = new URL(route.request().url()).searchParams.get("site_ids").split(",").map(Number);
        const zero = { pv: 0, uv: 0, ip: 0, visits: 0 };
        return route.fulfill({ json: { sites: sites.filter(site => ids.includes(site.id)).map(site => ({ site_id: site.id, today: zero, yesterday: zero })) } });
      }
      const method = route.request().method();
      writes.push(method + " " + path);
      if (method === "POST" && path === "/api/admin/sites/2/rotate-key") {
        if (writes.length === 1) return route.fulfill({ status: 503, json: { message: "重置暂时失败" } });
        await waitForReset;
        const site = {...sites[1], public_key: "new-key"};
        if (colorScheme === "dark") return route.fulfill({status: 503, json: {error: "site_cache_pending", message: "配置已保存，采集目录暂未同步", site}});
        return route.fulfill({json: site});
      }
      if (method === "DELETE" && ["/api/admin/sites/1", "/api/admin/sites/2"].includes(path)) {
        if (!failDelete) return route.fulfill({ status: 204 });
        failDelete = false;
        return route.fulfill({ status: 503, json: { message: "删除暂时失败" } });
      }
      return route.fulfill({ status: 404 });
    });

    const row = page.locator('[data-site-row="2"]');
    const edit = page.getByRole("dialog", { name: "编辑网站" });
    const reset = page.getByRole("dialog", { name: "重置密钥" });
    const remove = page.getByRole("dialog", { name: "删除网站" });
    const focused = locator => locator.evaluate(el => el === document.activeElement);
    await row.getByRole("button", { name: "网站设置" }).click();
    await edit.getByLabel("网站名称").fill("未保存的名称");
    await edit.getByRole("button", { name: "重置密钥" }).click();
    assert.ok(await focused(reset.getByRole("button", { name: "取消" })));
    assert.equal(await reset.locator("#site-action-name").textContent(), sites[1].name);
    await readable(reset.getByText(sites[1].domain), "目标域名");
    await readable(reset.getByRole("button", { name: "确认重置" }), "确认重置");
    assert.ok(await reset.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth));
    await page.keyboard.press("Enter");
    await edit.waitFor();
    assert.ok(await focused(edit.getByRole("button", { name: "重置密钥" })));
    assert.equal(await edit.getByLabel("网站名称").inputValue(), "未保存的名称");
    assert.deepEqual(writes, []);

    await edit.getByRole("button", { name: "重置密钥" }).click();
    await reset.getByRole("button", { name: "确认重置" }).click();
    await reset.getByText("重置暂时失败").waitFor();
    await reset.getByRole("button", { name: "确认重置" }).click();
    assert.ok(await reset.getByRole("button", { name: "正在重置…" }).isDisabled());
    await page.keyboard.press("Escape");
    await reset.locator("form").evaluate(form => form.requestSubmit());
    finishReset();
    const code = page.getByRole("dialog", { name: "安装统计代码" });
    await code.waitFor();
    assert.match(await code.locator("#tracking-code").textContent(), /data-site-key="new-key"/);
    if (colorScheme === "dark") assert.match(await code.locator("#code-copy-status").textContent(), /暂未同步/);
    assert.equal(await code.locator("#code-dialog-site").textContent(), sites[1].name);
    await code.getByRole("button", { name: "关闭统计代码" }).click();
    assert.equal(await edit.getByLabel("网站名称").inputValue(), "未保存的名称");

    await edit.getByRole("button", { name: "删除网站" }).click();
    await readable(remove.getByRole("button", { name: "永久删除" }), "永久删除");
    assert.match(await remove.locator("#site-action-description").textContent(), /全部统计数据.*永久清除/);
    await remove.getByRole("button", { name: "永久删除" }).click();
    await remove.getByText("删除暂时失败").waitFor();
    await page.keyboard.press("Escape");
    assert.ok(await focused(edit.getByRole("button", { name: "删除网站" })));
    await edit.getByRole("button", { name: "关闭网站设置" }).click();
    await row.getByRole("button", { name: "删除", exact: true }).click();
    await page.mouse.click(2, 2);
    assert.ok(await focused(row.getByRole("button", { name: "删除", exact: true })));
    await row.getByRole("button", { name: "删除", exact: true }).click();
    assert.ok(await focused(remove.getByRole("button", { name: "取消" })));
    assert.equal(await remove.locator("#site-action-domain").textContent(), sites[1].domain);
    assert.equal(await remove.getByRole("alert", { includeHidden: true }).textContent(), "");
    assert.equal(await remove.getByRole("alert").count(), 0);
    await remove.getByRole("button", { name: "永久删除" }).click();
    await row.waitFor({ state: "detached" });
    assert.ok(await focused(page.getByRole("searchbox", { name: "搜索网站" })));
    await page.locator('[data-site-row="1"]').getByRole("button", { name: "网站设置" }).click();
    await edit.getByRole("button", { name: "删除网站" }).click();
    assert.equal(await remove.locator("#site-action-domain").textContent(), sites[0].domain);
    await remove.getByRole("button", { name: "永久删除" }).click();
    await page.getByRole("heading", { name: "还没有统计网站" }).waitFor();
    assert.ok(await focused(page.getByRole("button", { name: "添加网站", exact: true })));
    assert.deepEqual(writes, ["POST /api/admin/sites/2/rotate-key", "POST /api/admin/sites/2/rotate-key",
      "DELETE /api/admin/sites/2", "DELETE /api/admin/sites/2", "DELETE /api/admin/sites/1"]);
  });
}
