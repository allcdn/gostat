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
  var siteKey = script.getAttribute("data-site-key");
  var siteHost = script.getAttribute("data-site-host");
  var endpoint = (script.getAttribute("data-endpoint") || new URL(script.src).origin) + "/api/collect";
  if (!siteKey) return;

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
    var collectedHost = siteHost || location.hostname;
    if (!siteHost && collectedHost.indexOf(".") === -1) {
      try { collectedHost = localStorage.getItem("gostat:site-domain:" + siteKey) || collectedHost; } catch (_) {}
    }
    var payload = {
      site_id: siteKey,
      event_id: randomID(),
      page_view_id: pageViewId,
      event_name: name,
      url: location.href,
      path: location.pathname,
      host: collectedHost,
      referrer: document.referrer,
      title: document.title,
      client_time: new Date().toISOString(),
      visitor_id: visitorId,
      session_id: sessionId,
      screen: window.screen.width + "x" + window.screen.height,
      language: navigator.language || "",
      event_type: name
    };
    if (extra) Object.assign(payload, extra);
    if (name === "custom_event" || name === "conversion") {
      payload.event_key = payload.event_key || (extra && extra.event_key) || "";
      payload.properties = payload.properties || (extra && extra.properties) || {};
    }
    var body = JSON.stringify(payload);
    fetch(endpoint, {
      method: "POST",
      body: body,
      keepalive: true,
      headers: { "Content-Type": "application/json" }
    }).catch(function () {});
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
  document.addEventListener("click", function (event) {
    if (!event.isTrusted) return;
    var target = event.target && event.target.closest ? event.target.closest("[data-gostat-click]") : null;
    if (!target) return;
    var rect = target.getBoundingClientRect();
    send("click", {
      event_key: target.getAttribute("data-gostat-click") || "click",
      click_x_percent: ((rect.left + rect.width / 2) / Math.max(1, document.documentElement.scrollWidth)) * 100,
      click_y_percent: ((rect.top + rect.height / 2 + window.scrollY) / Math.max(1, document.documentElement.scrollHeight)) * 100,
      viewport_width: window.innerWidth,
      viewport_height: window.innerHeight,
      target_selector: target.getAttribute("data-gostat-click") || ""
    });
  }, { passive: true });
  window.gostat = {
    event: function (key, properties) {
      send("custom_event", { event_key: key, properties: properties || {} });
    },
    conversion: function (key, step) {
      send("conversion", { conversion_key: key, conversion_step: step || 1 });
    }
  };
})();

