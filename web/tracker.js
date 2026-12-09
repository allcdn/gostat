(function () {
  "use strict";

  var script = document.currentScript;
  if (!script) {
    var scripts = document.getElementsByTagName("script");
    for (var i = scripts.length - 1; i >= 0; i--) {
      if (scripts[i].src && scripts[i].src.indexOf("/assets/tracker.js") !== -1) {
        script = scripts[i];
        break;
      }
    }
  }
  if (!script) return;
  function optedOut() {
    return window.gostatOptOut === true || script.getAttribute("data-opt-out") === "true" ||
      navigator.globalPrivacyControl === true || navigator.doNotTrack === "1" ||
      navigator.doNotTrack === "yes" || window.doNotTrack === "1" || navigator.msDoNotTrack === "1";
  }
  if (optedOut()) return;
  var siteKey = script.getAttribute("data-site-key");
  var siteHost = script.getAttribute("data-site-host");
  if (!siteKey) return;
  var endpoint;
  try {
    var base = new URL(script.getAttribute("data-endpoint") || new URL(script.src).origin, location.href);
    if (!/^https?:$/.test(base.protocol) || base.username || base.password) return;
    endpoint = base.origin + base.pathname.replace(/\/$/, "") + "/api/collect";
  } catch (_) { return; }

  var cookieSuffix = siteKey.slice(0, 12);
  var visitorCookie = "gostat_v_" + cookieSuffix;
  var visitorFirstCookie = "gostat_vf_" + cookieSuffix;
  var storageKey = "gostat:visitor:" + siteKey;
  var visitorFirstKey = "gostat:visitor-first:" + siteKey;
  var visitorId = storageGet("local", storageKey);
  var visitorReplaced = false;
  if (!validClientID(visitorId)) {
    visitorId = readCookie(visitorCookie);
  }
  if (!validClientID(visitorId)) {
    visitorReplaced = true;
    visitorId = randomID();
  }
  storageSet("local", storageKey, visitorId);
  writeCookie(visitorCookie, visitorId, 2 * 365 * 24 * 60 * 60);
  var visitorCreated = Number(storageGet("local", visitorFirstKey));
  if (!validVisitorCreated(visitorCreated)) visitorCreated = Number(readCookie(visitorFirstCookie));
  if (visitorReplaced || !validVisitorCreated(visitorCreated)) visitorCreated = Date.now();
  storageSet("local", visitorFirstKey, String(visitorCreated));
  writeCookie(visitorFirstCookie, String(visitorCreated), 2 * 365 * 24 * 60 * 60);
  var sessionKey = "gostat:session:" + siteKey;
  var sessionCookie = "gostat_s_" + cookieSuffix;
  var sessionAtCookie = sessionCookie + "_at";
  var sessionId, pageViewId, startedAt, pageReferrer;
  var sentLeave = true;

  function sessionTime(id, timestamp, now) {
    var at = Number(timestamp);
    return validClientID(id) && at > 0 && at <= now && now - at <= 30 * 60 * 1000 ? at : 0;
  }

  function startPageView(referrer) {
    if (optedOut()) return;
    var now = Date.now();
    var tabId = storageGet("session", sessionKey);
    var sharedId = readCookie(sessionCookie);
    var tabAt = sessionTime(tabId, storageGet("session", sessionKey + ":at"), now);
    var sharedAt = sessionTime(sharedId, readCookie(sessionAtCookie), now);
    // 多个标签页共用 Cookie，但各自保留会话存储，以最近一次有效活动为准。
    if (sharedAt && sharedAt >= tabAt) sessionId = sharedId;
    else if (tabAt) sessionId = tabId;
    else sessionId = randomID();
    storageSet("session", sessionKey, sessionId);
    storageSet("session", sessionKey + ":at", String(now));
    writeCookie(sessionCookie, sessionId, 30 * 60);
    writeCookie(sessionAtCookie, String(now), 30 * 60);

    pageViewId = randomID();
    startedAt = now;
    pageReferrer = cleanReferrer(referrer);
    sentLeave = false;
    send("page_view", { scroll_depth: 0, duration_ms: 0 });
  }

  function send(name, extra) {
    if (optedOut()) return;
    var collectedHost = siteHost || location.hostname;
    if (!siteHost && collectedHost.indexOf(".") === -1) {
      try { collectedHost = localStorage.getItem("gostat:site-domain:" + siteKey) || collectedHost; } catch (_) {}
    }
    var payload = {
      site_id: siteKey,
      event_id: randomID(),
      page_view_id: pageViewId,
      event_name: name,
      url: campaignURL(),
      path: location.pathname,
      host: collectedHost,
      referrer: pageReferrer,
      title: truncate(document.title, 160),
      client_time: new Date().toISOString(),
      visitor_id: visitorId,
      visitor_created_at: new Date(visitorCreated).toISOString(),
      session_id: sessionId,
      screen: window.screen.width + "x" + window.screen.height,
      language: navigator.language || "",
      event_type: name
    };
    if (extra) Object.assign(payload, extra);
    var body = JSON.stringify(payload);
    // Beacon 会遵循宿主页面的 Referer 策略，无法覆盖该策略。
    var safeReferer = !location.search || ["no-referrer", "origin", "strict-origin"].indexOf(document.referrerPolicy) !== -1;
    try {
      if (safeReferer && navigator.sendBeacon && navigator.sendBeacon(endpoint, body)) return;
    } catch (_) {}
    try {
      if (typeof fetch === "function") fetch(endpoint, {
        method: "POST", body: body, keepalive: true, credentials: "omit", referrerPolicy: "no-referrer"
      }).catch(function () {});
    } catch (_) {}
  }

  // 搜索规则（自动生成）
  var searchRules = [
    {"hosts":["baidu.com","www.baidu.com","www1.baidu.com"],"paths":["/","/baidu","/s","*/s","/sf/vsearch"],"keys":["wd","word","keyword"]},
    {"hosts":["m.baidu.com","wap.baidu.com"],"paths":["/","*/s","/baidu","/sf/vsearch"],"keys":["word","wd","keyword"]},
    {"hosts":["image.baidu.com"],"paths":["/search/index","/search/flip"],"keys":["word","keyword"]},
    {"hosts":["sogou.com","www.sogou.com"],"paths":["/","/web","/sogou","*/s"],"keys":["query","q","keyword"]},
    {"hosts":["m.sogou.com","wap.sogou.com"],"paths":["/","/web","/web/searchlist.jsp","/web/sl"],"keys":["keyword","query","q"]},
    {"hosts":["sm.cn","m.sm.cn","so.m.sm.cn","m.sp.sm.cn","yz.m.sm.cn"],"paths":["/","/s"],"keys":["q","keyword"]},
    {"hosts":["quark.sm.cn","quark.cn","www.quark.cn","m.quark.cn"],"paths":["/","/s"],"keys":["q","keyword"]},
    {"hosts":["so.com","www.so.com","m.so.com","so.360.cn"],"paths":["/","/s","/index.php"],"keys":["q","keyword"]},
    {"hosts":["bing.com","www.bing.com","m.bing.com","cn.bing.com","global.bing.com"],"paths":["/","/search","/images/search","/videos/search","/news/search"],"keys":["q","Q","keyword"]},
    {"hosts":["google.com","www.google.com","google.com.hk","www.google.com.hk","google.com.tw","www.google.com.tw"],"paths":["/","/search","/webhp"],"keys":["q","keyword"]},
    {"hosts":["toutiao.com","www.toutiao.com","m.toutiao.com","so.toutiao.com","search.toutiao.com"],"paths":["/","/search","*/search"],"keys":["keyword","q","query"]},
    {"hosts":["xiaohongshu.com","www.xiaohongshu.com","m.xiaohongshu.com"],"paths":["/","/search_result","*/search_result"],"keys":["keyword","q"]},
    {"hosts":["zhihu.com","www.zhihu.com","m.zhihu.com"],"paths":["/search"],"keys":["q","keyword"]},
    {"hosts":["s.weibo.com","weibo.com"],"paths":["/","/s"],"keys":["q","keyword"]},
    {"hosts":["search.yahoo.com","search.yahoo.co.jp","yahoo.com"],"paths":["/search","/"],"keys":["p","q","keyword"]}
  ];
  // 搜索规则结束

  function legacySearchTerm(url, key, index) {
    var declarations = url.searchParams.getAll("ie");
    if (declarations.length !== 1 || typeof TextDecoder !== "function") return "";
    var label = declarations[0].trim().toLowerCase();
    if (["gbk", "gb2312", "gb18030"].indexOf(label) < 0) return "";
    // URLSearchParams 已将非法 UTF-8 替换为 U+FFFD，只取命中参数对应的原始字节。
    var parts = url.search.slice(1).split("&");
    for (var i = 0; i < parts.length; i++) {
      var sep = parts[i].indexOf("=");
      var name = sep < 0 ? parts[i] : parts[i].slice(0, sep);
      try { if (decodeURIComponent(name.replace(/\+/g, " ")) !== key) continue; } catch (_) { continue; }
      if (index-- !== 0) continue;
      var raw = parts[i].slice(sep + 1).replace(/\+/g, " ");
      if (/%(?![0-9a-f]{2})/i.test(raw)) return "";
      try { return decodeURIComponent(raw); } catch (_) {}
      var bytes = raw.replace(/%([0-9a-f]{2})/gi, function (_, hex) { return String.fromCharCode(parseInt(hex, 16)); });
      try {
        return new TextDecoder(label, {fatal: true}).decode(Uint8Array.from(bytes, function (c) { return c.charCodeAt(0); }));
      } catch (_) { return ""; }
    }
    return "";
  }

  function cleanSearchValue(term) {
    if (!term) return "";
    // 移动搜索入口可能额外编码一次中文，解码后再统一检查内容和长度。
    if (/%[c-f][0-9a-f]/i.test(term)) {
      try { term = decodeURIComponent(term); } catch (_) { return ""; }
    }
    if (/[\x00-\x1f\x7f-\x9f@\ufffd]|[0-9]{7,}|\b[0-9]{3}(?:[- .]|\) ?)[0-9]{3,4}[- .][0-9]{4}\b|%[0-9a-f]{2}|https?:\/\/|(?:^|[^a-z0-9_])(?:password|passwd|token|access_token|refresh_token|api[_-]?key|secret|session|email|phone)=/i.test(term)) return "";
    term = term.trim();
    return Array.from(term).length <= 255 ? term : "";
  }

  function searchParam(url) {
    var host = url.hostname.toLowerCase().replace(/\.$/, "");
    var path = url.pathname.toLowerCase().replace(/\/+$/, "") || "/";
    for (var i = 0; i < searchRules.length; i++) {
      var rule = searchRules[i];
      if (rule.hosts.indexOf(host) === -1) continue;
      if (!rule.paths.some(function (p) { return path === p || (p[0] === "*" && path.endsWith(p.slice(1))); })) return;
      for (var k = 0; k < rule.keys.length; k++) {
        var values = url.searchParams.getAll(rule.keys[k]);
        for (var v = 0; v < values.length; v++) {
          var term = values[v];
          if (!term.trim()) continue;
          if (term.indexOf("\ufffd") !== -1) term = legacySearchTerm(url, rule.keys[k], v);
          term = cleanSearchValue(term);
          if (term) return [rule.keys[k], term];
          return;
        }
      }
      return;
    }
  }

  function cleanReferrer(raw) {
    if (!raw) return "";
    try {
      var url = new URL(raw);
      if (!/^https?:$/.test(url.protocol)) return "";
      var clean = new URL(url.origin + url.pathname);
      if (url.search && url.hostname.toLowerCase().replace(/\.$/, "") !== location.hostname.toLowerCase().replace(/\.$/, "")) {
        var param = searchParam(url);
        if (param) clean.searchParams.set(param[0], param[1]);
      }
      return clean.href;
    } catch (_) { return ""; }
  }

  function campaignURL() {
    var clean = new URL(location.origin + location.pathname);
    var params = new URL(location.href).searchParams;
    ["utm_source", "utm_medium", "utm_term", "utm_keyword"].forEach(function (key) {
      var value = cleanSearchValue(params.get(key));
      if (value) clean.searchParams.set(key, value);
    });
    return clean.href;
  }

  function leave() {
    if (sentLeave) return;
    sentLeave = true;
    send("page_leave", { duration_ms: Math.max(0, Date.now() - startedAt), scroll_depth: scrollDepth() });
  }

  function scrollDepth() {
    var doc = document.documentElement;
    var scrollable = Math.max(1, doc.scrollHeight - window.innerHeight);
    return Math.min(100, Math.round((window.scrollY / scrollable) * 100));
  }

  function randomID() {
    var bytes = new Uint8Array(16);
    if (window.crypto && window.crypto.getRandomValues) window.crypto.getRandomValues(bytes);
    else for (var i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    return Array.prototype.map.call(bytes, function (b) { return b.toString(16).padStart(2, "0"); }).join("");
  }

  function validVisitorCreated(value) {
    var at = Number(value);
    var now = Date.now();
    return Number.isFinite(at) && at > 0 && at <= now + 5 * 60 * 1000 && now - at <= 2 * 365 * 24 * 60 * 60 * 1000;
  }

  function storageGet(kind, key) {
    try {
      var storage = kind === "local" ? localStorage : sessionStorage;
      return storage.getItem(key);
    } catch (_) { return null; }
  }

  function storageSet(kind, key, value) {
    try {
      var storage = kind === "local" ? localStorage : sessionStorage;
      storage.setItem(key, value);
    } catch (_) {}
  }

  function readCookie(name) {
    try {
      var items = document.cookie ? document.cookie.split(";") : [];
      for (var i = 0; i < items.length; i++) {
        var item = items[i].trim();
        var separator = item.indexOf("=");
        if (separator < 0) continue;
        if (decodeURIComponent(item.slice(0, separator)) === name) {
          return decodeURIComponent(item.slice(separator + 1));
        }
      }
    } catch (_) {}
    return null;
  }

  function writeCookie(name, value, maxAge) {
    try {
      var secure = location.protocol === "https:" ? "; Secure" : "";
      document.cookie = encodeURIComponent(name) + "=" + encodeURIComponent(value) +
        "; Path=/; Max-Age=" + maxAge + "; SameSite=Lax" + secure;
    } catch (_) {}
  }

  function validClientID(value) {
    return typeof value === "string" && /^[A-Za-z0-9._:-]{1,64}$/.test(value);
  }

  function truncate(value, limit) {
    var text = String(value || "");
    return text.length > limit ? text.slice(0, limit) : text;
  }

  startPageView(document.referrer);
  window.addEventListener("pagehide", leave);
  window.addEventListener("pageshow", function (event) {
    // 浏览器恢复页面时仍保留首次导航的来源，不能将它归给新浏览。
    if (event.persisted && sentLeave) startPageView("");
  });
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "hidden") leave();
  });
})();

