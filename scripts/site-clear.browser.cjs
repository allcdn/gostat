const assert = require("node:assert/strict");
const { resolve } = require("node:path");
const { test } = require("node:test");
const { chromium } = require("playwright");

async function workspace(t) {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(6000);
  const sites = [1, 2].map(id => ({id, name: "网站 " + id, domain: "site" + id + ".test", timezone: "UTC", can_manage: id === 1}));
  const fixture = {job: null, posts: [], reads: []};
  await page.route("**/*", async route => {
    const {origin, pathname} = new URL(route.request().url());
    if (origin !== "https://gostat.test") return route.abort();
    if (pathname === "/user/") return route.fulfill({path: resolve(__dirname, "../web/index.html")});
    if (["/assets/app.js", "/assets/theme.js", "/assets/app.css", "/assets/reports.css"].includes(pathname)) return route.fulfill({path: resolve(__dirname, "../web", pathname.slice(8))});
    if (pathname === "/api/admin/bootstrap") return route.fulfill({json: {sites, user: {username: "owner"}}});
    if (pathname === "/api/admin/v2/site-metrics") return route.fulfill({json: {sites: [], updated_at: "2026-12-01T00:00:00Z"}});
    if (pathname === "/api/auth/logout") return route.fulfill({status: 204});
    if (!pathname.includes("/clear-data")) return route.fulfill({status: 404});
    if (route.request().method() === "POST") {
      fixture.posts.push(route.request().postDataJSON());
      if (fixture.submitGate) await fixture.submitGate.promise;
      fixture.job = {id: 7, site_id: 1, status: "scheduled", deleted_rows: 0, created_at: "2026-12-01T00:00:00Z"};
      if (fixture.losePostResponse) {
        fixture.job.status = "preparing";
        return route.abort("connectionreset");
      }
      return route.fulfill({status: 202, json: fixture.job});
    }
    fixture.reads.push(pathname);
    if (fixture.latestUnavailable && pathname.endsWith("/latest")) return route.fulfill({status: 503, json: {message: "读取暂不可用"}});
    if (fixture.readGate && pathname.endsWith("/7")) await fixture.readGate.promise;
    const job = pathname.includes("/sites/1/") && fixture.job;
    return job ? route.fulfill({json: job}) : route.fulfill({status: 204});
  });
  await page.goto("https://gostat.test/user/");
  const rowAction = (id, action) => page.locator(`[data-site-row="${id}"] [data-action="${action}"]`);
  const settings = async () => {
    await rowAction(1, "open-config").click();
    await page.locator("#open-clear-site-data").click();
  };
  return {page, fixture, settings, rowAction, dialog: page.locator("#clear-site-data-dialog")};
}

test("提交仅一次，任务进行中可关闭，刷新后只读查看，失败需重新确认", async t => {
  const {page, fixture, settings, rowAction, dialog} = await workspace(t);
  const confirmation = page.locator("#clear-data-confirmation"), submit = page.locator("#confirm-clear-site-data");
  await settings();
  await confirmation.fill("site1.test");
  fixture.submitGate = Promise.withResolvers();
  const sent = page.waitForRequest(r => r.method() === "POST");
  await submit.click();
  await sent;
  await page.locator("#clear-site-data-form").evaluate(f => f.requestSubmit());
  await page.keyboard.press("Escape");
  assert.equal(await dialog.getAttribute("aria-busy"), "true");
  fixture.submitGate.resolve();
  await dialog.getByText("等待执行", {exact: true}).waitFor();
  assert.equal(await dialog.getAttribute("aria-busy"), null);
  await page.keyboard.press("Escape");
  await dialog.waitFor({state: "hidden"});
  Object.assign(fixture.job, {status: "running", deleted_rows: 6000});
  await page.reload();
  await rowAction(1, "clear-progress").click();
  await dialog.getByText("已处理 6,000 条").waitFor();
  assert.equal(await submit.isVisible(), false);
  assert.ok(fixture.reads.at(-1).endsWith("/latest"));
  fixture.job.status = "failed";
  await dialog.getByText("清空失败", {exact: true}).waitFor();
  assert.equal(await submit.isVisible(), false);
  await dialog.getByRole("button", {name: "关闭", exact: true}).click();
  await settings();
  await dialog.getByRole("button", {name: "确认重试清空"}).waitFor();
  assert.equal(await confirmation.inputValue(), "");
  await submit.click();
  assert.deepEqual(fixture.posts, [{confirmation: "site1.test"}]);
  await confirmation.fill("SITE1.TEST");
  await submit.click();
  await dialog.getByText("等待执行", {exact: true}).waitFor();
  fixture.job.status = "complete";
  await dialog.getByText("清空完成", {exact: true}).waitFor();
  assert.equal(await submit.isVisible(), false);
  await dialog.getByRole("button", {name: "关闭", exact: true}).click();
  await rowAction(1, "clear-progress").click();
  await dialog.getByText("清空完成", {exact: true}).waitFor();
  assert.deepEqual(fixture.posts, [{confirmation: "site1.test"}, {confirmation: "SITE1.TEST", retry_job_id: 7}]);
});

test("读取失败不开放写入，提交响应丢失只查进度，准备中的任务可以关闭", async t => {
  const {page, fixture, settings, dialog} = await workspace(t);
  const submit = page.locator("#confirm-clear-site-data");
  fixture.latestUnavailable = true;
  await settings();
  await dialog.getByText("读取暂不可用", {exact: true}).waitFor();
  assert.equal(await submit.isVisible(), false);
  assert.deepEqual(fixture.posts, []);
  fixture.latestUnavailable = false;
  await page.locator("#refresh-clear-data").click();
  await page.locator("#clear-data-confirmation").fill("site1.test");
  fixture.losePostResponse = true;
  await submit.click();
  await dialog.getByText("正在准备清空", {exact: true}).waitFor();
  assert.equal(await dialog.getAttribute("aria-busy"), null);
  assert.equal(await submit.isVisible(), false);
  fixture.job.status = "running";
  await dialog.getByText("正在清空", {exact: true}).waitFor();
  await page.keyboard.press("Escape");
  await dialog.waitFor({state: "hidden"});
  assert.deepEqual(fixture.posts, [{confirmation: "site1.test"}]);
});

test("切站后的提交响应和登出后的轮询响应不会恢复旧弹窗", async t => {
  const {page, fixture, settings, rowAction, dialog} = await workspace(t);
  fixture.submitGate = Promise.withResolvers();
  await settings();
  await page.locator("#clear-data-confirmation").fill("site1.test");
  const sent = page.waitForRequest(r => r.method() === "POST");
  await page.locator("#confirm-clear-site-data").click();
  await sent;
  await page.evaluate(() => selectSite(2));
  await rowAction(2, "clear-progress").click();
  await dialog.getByText("暂无清空任务").waitFor();
  const response = page.waitForResponse(r => r.request().method() === "POST");
  fixture.submitGate.resolve();
  await (await response).finished();
  assert.equal(await page.locator("#clear-data-site-name").textContent(), "网站 2");
  assert.equal(await page.locator("#clear-data-status").textContent(), "暂无清空任务");
  assert.equal(await page.locator("#confirm-clear-site-data").isVisible(), false);
  await page.keyboard.press("Escape");
  fixture.readGate = Promise.withResolvers();
  const poll = page.waitForRequest(r => r.url().endsWith("/clear-data/7"));
  await rowAction(1, "clear-progress").click();
  await poll;
  await dialog.getByRole("button", {name: "关闭", exact: true}).click();
  await page.locator("#logout").click();
  await page.getByRole("heading", {name: "已退出登录"}).waitFor();
  fixture.readGate.resolve();
  assert.equal(await page.evaluate(() => state.clearDataView), null);
  assert.equal(await dialog.isVisible(), false);
  assert.equal(fixture.posts.length, 1);
});
