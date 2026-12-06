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

  var storageKey = "gostat:visitor:" + siteKey;
  var visitorId = null;
  try { visitorId = localStorage.getItem(storageKey); } catch (_) {}
  if (!visitorId) {
    visitorId = randomID();
    try { localStorage.setItem(storageKey, visitorId); } catch (_) {}
  }
  var sessionKey = "gostat:session:" + siteKey;
  var sessionId = null;
  var sessionAt = 0;
  try {
    sessionId = sessionStorage.getItem(sessionKey);
    sessionAt = Number(sessionStorage.getItem(sessionKey + ":at") || 0);
  } catch (_) {}
  if (!sessionId || Date.now() - sessionAt > 30 * 60 * 1000) {
    sessionId = randomID();
    try { sessionStorage.setItem(sessionKey, sessionId); } catch (_) {}
  }
  try { sessionStorage.setItem(sessionKey + ":at", String(Date.now())); } catch (_) {}

  var pageViewId = randomID();
  var startedAt = Date.now();
  var sentLeave = false;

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
      url: location.origin + location.pathname,
      path: location.pathname,
      host: collectedHost,
      referrer: cleanReferrer(document.referrer),
      title: document.title,
      client_time: new Date().toISOString(),
      visitor_id: visitorId,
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

  function cleanReferrer(raw) {
    if (!raw) return "";
    try {
      var url = new URL(raw);
      if (!/^https?:$/.test(url.protocol)) return "";
      var clean = new URL(url.origin + url.pathname);
      var host = url.hostname.toLowerCase();
      var keys = /(^|\.)baidu\.com$/.test(host) ? ["wd"] :
        /(^|\.)sogou\.com$/.test(host) ? ["query", "q"] :
        /(^|\.)(google\.com|bing\.com|so\.com)$/.test(host) ? ["q"] : [];
      for (var i = 0; i < keys.length; i++) {
        var term = url.searchParams.get(keys[i]);
        if (term && term.length <= 255 && !/[@\r\n]|\d{7,}/.test(term)) {
          clean.searchParams.set(keys[i], term);
          break;
        }
      }
      return clean.href;
    } catch (_) { return ""; }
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

  send("page_view", { scroll_depth: 0, duration_ms: 0 });
  window.addEventListener("pagehide", leave, { once: true });
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "hidden") leave();
  });
})();

