const assert = require("node:assert/strict");
const {resolve} = require("node:path");
const {test} = require("node:test");
const {chromium} = require("playwright");

test("手机浏览器跨站跳转只上报来源实际提供的安全搜索词", async t => {
  const browser = await chromium.launch({executablePath: process.env.CHROME_BIN});
  t.after(() => browser.close());
  const ctx = await browser.newContext({isMobile: true, hasTouch: true, viewport: {width: 390, height: 844}});
  const landing = "https://site.example.test/landing?q=not-the-term";
  const endpoint = "https://site.example.test/api/collect";
  for (const [source, policy, expected] of [
    ["https://m.baidu.com/s?word=%E5%A4%A9%E6%B0%94&eqid=private", "unsafe-url", "https://m.baidu.com/s?word=%E5%A4%A9%E6%B0%94"],
    ["https://m.sogou.com/web/searchList.jsp?keyword=%CD%B3%BC%C6&ie=gbk", "unsafe-url", "https://m.sogou.com/web/searchList.jsp?keyword=%E7%BB%9F%E8%AE%A1"],
    ["https://quark.sm.cn/s?q=maps", "strict-origin-when-cross-origin", "https://quark.sm.cn/"],
    ["https://m.sm.cn/s?q=maps", "no-referrer", ""],
  ]) {
    const page = await ctx.newPage();
    // 全部请求在本地拦截，不会访问真实引擎或写入开发站点。
    await page.route("**/*", route => {
      const url = route.request().url();
      if (url === source) return route.fulfill({contentType: "text/html", headers: {"Referrer-Policy": policy},
        body: '<a href="' + landing + '">result</a>'});
      if (url === landing) return route.fulfill({contentType: "text/html",
        body: '<script src="/assets/tracker.js" data-site-key="synthetic"></script>'});
      if (url === "https://site.example.test/assets/tracker.js") return route.fulfill({
        path: resolve(__dirname, "../web/tracker.js"), contentType: "application/javascript"});
      if (url === endpoint) return route.fulfill({status: 204});
      return route.abort();
    });
    await page.goto(source);
    const sent = page.waitForRequest(req => req.method() === "POST" && req.url() === endpoint);
    await page.getByRole("link", {name: "result"}).click();
    const view = (await sent).postDataJSON();
    assert.equal(view.event_name, "page_view");
    assert.equal(view.referrer, expected, source + " " + policy);
    assert.doesNotMatch(JSON.stringify(view), /not-the-term|eqid|private/);
    await page.close();
  }
});
