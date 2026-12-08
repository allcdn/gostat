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
        renderRealtimePage({ window: 5 }) + reportPagination(1, { report: "page" }, 1);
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
  assert.equal(await tabs.count(), 5);
  assert.equal(await pane.count(), 1);
  assert.equal(await page.getByText(/^(系统管理|设置分区)$/).count(), 0);
  await readable(page.getByRole("tab", { selected: true }), "浅色选中的设置分区");
  await page.locator("#global-retention-detail").fill("205");
  assert.deepEqual(requests, ["bootstrap", "global-settings"]);
  await tabs.first().press("ArrowDown");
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
  for (const key of ["retention", "runtime", "ipdb", "login", "connections"]) {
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
        return route.fulfill({ json: { ...sites[1], public_key: "new-key" } });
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
