"use strict";

const ROUTES = {
  sites: { label: "网站列表", type: "sites" },
  overview: { label: "网站概况", type: "report", report: "overview", group: "overview" },
  realtime: { label: "实时访客", type: "report", report: "realtime", group: "traffic" },
  visits: { label: "访问明细", type: "report", report: "visits", group: "traffic" },
  trend: { label: "趋势分析", type: "report", report: "trend", group: "traffic" },
  "source-overview": { label: "来源分类", type: "report", report: "source", group: "source" },
  engine: { label: "搜索引擎", type: "report", report: "engine", group: "source" },
  external: { label: "外部链接", type: "report", report: "external", group: "source" },
  referrer: { label: "来路域名", type: "report", report: "external", group: "source" },
  "referrer-path": { label: "来路页面", type: "report", report: "internal", group: "source" },
  keywords: { label: "搜索词", type: "report", report: "keyword", group: "source" },
  "recent-search": { label: "最近搜索", type: "report", report: "recent_search", group: "source" },
  "source-rise": { label: "来源升降榜", type: "report", report: "source_rise", group: "source" },
  pages: { label: "受访页面", type: "report", report: "page", group: "content" },
  hotspot: { label: "热点图", type: "report", report: "page", group: "content" },
  landing: { label: "入口页面", type: "report", report: "landing", group: "content" },
  domains: { label: "受访域名", type: "report", report: "domain", group: "content" },
  browser: { label: "浏览器", type: "report", report: "browser", group: "visitor" },
  device: { label: "客户端", type: "report", report: "device", group: "visitor" },
  os: { label: "操作系统", type: "report", report: "os", group: "visitor" },
  visitor: { label: "新老访客", type: "report", report: "visitor", group: "visitor" },
  loyalty: { label: "忠诚度", type: "report", report: "loyalty", group: "visitor" },
  activity: { label: "活跃度", type: "report", report: "activity", group: "visitor" },
  region: { label: "地区分布", type: "report", report: "region", group: "visitor" },
  isp: { label: "运营商", type: "report", report: "isp", group: "visitor" },
  language: { label: "页面语言", type: "report", report: "language", group: "visitor" },
  resolution: { label: "屏幕分辨率", type: "report", report: "resolution", group: "visitor" },
  ip: { label: "IP 明细", type: "report", report: "ip", group: "visitor" },
  spider: { label: "蜘蛛统计", type: "report", report: "spider", group: "spider" },
  export: { label: "导出数据", type: "export" },
  settings: { label: "全局设置", type: "settings" },
  account: { label: "账号与安全", type: "settings" },
};

const NAV = [
  { id: "overview", label: "网站概况", items: [["overview", "网站概况"]] },
  { id: "traffic", label: "流量分析", items: [["realtime", "实时访客"], ["visits", "访问明细"], ["trend", "趋势分析"]] },
  { id: "source", label: "来源分析", items: [["source-overview", "来源分类"], ["engine", "搜索引擎"], ["keywords", "搜索词"], ["recent-search", "最近搜索"], ["referrer", "来路域名"], ["referrer-path", "来路页面"], ["source-rise", "来源升降榜"]] },
  { id: "content", label: "受访分析", items: [["pages", "受访页面"], ["landing", "入口页面"], ["domains", "受访域名"], ["hotspot", "热点图"]] },
  { id: "visitor", label: "访客分析", items: [["browser", "浏览器"], ["device", "客户端"], ["os", "操作系统"], ["visitor", "新老访客"], ["loyalty", "忠诚度"], ["activity", "活跃度"], ["region", "地区分布"], ["isp", "运营商"], ["language", "页面语言"], ["resolution", "屏幕分辨率"], ["ip", "IP 明细"]] },
  { id: "spider", label: "蜘蛛统计", items: [["spider", "蜘蛛统计"]] },
  { id: "export", label: "导出数据", items: [["export", "导出数据"]] },
];

const LEGACY_ROUTES = {
  "/visits": "visits", "/overview": "overview", "/realtime": "realtime", "/online": "realtime",
  "/trend": "trend", "/compare": "trend", "/source": "source-overview",
  "/engine": "engine", "/keyword": "keywords", "/search": "keywords",
  "/external": "referrer", "/internal": "referrer-path", "/recent_search": "recent-search",
  "/source_rise": "source-rise", "/page": "pages", "/pages": "pages",
  "/heat": "hotspot", "/hotspot": "hotspot", "/loyalty": "loyalty", "/activity": "activity",
  "/landing": "landing", "/domain": "domains", "/domains": "domains",
  "/region": "region", "/regions": "region", "/visitor": "visitor",
  "/new_visitors": "visitor", "/new-visitors": "visitor", "/settings": "settings",
};

const REPORT_PRESENTATION = {
  "source-overview": { panel: "来源分类", dimension: "来源分类", description: "按直接访问、搜索引擎、外部链接和站内跳转归类。", empty: "当前周期没有来源分类数据" },
  engine: { panel: "搜索引擎来源", dimension: "搜索引擎", description: "按可识别的搜索引擎来源查看访问次数、访客和独立 IP。", empty: "当前周期没有搜索引擎来源" },
  external: { panel: "外部来路域名", dimension: "外部来路域名", description: "按外部网站域名查看访问次数、访客、独立 IP 和占比。", empty: "当前周期没有外部链接来源" },
  referrer: { panel: "来路域名", dimension: "来路域名", description: "按已识别的来源域名查看访问次数、访客、独立 IP 和占比。", empty: "当前周期没有来路域名数据" },
  "referrer-path": { panel: "来路页面", dimension: "来路页面", description: "按已识别的来源页面 URL 查看访问次数、访客和独立 IP。", empty: "当前周期没有来路页面数据" },
  keywords: { panel: "搜索词", dimension: "搜索词", description: "展示来源 URL 中能够可靠识别的搜索词及访问表现。", empty: "当前周期没有可识别的搜索词" },
  "recent-search": { panel: "最近搜索", dimension: "搜索时间", description: "按最近一次搜索访问时间倒序展示可识别的搜索词。", empty: "当前周期没有最近搜索记录" },
  "source-rise": { panel: "来源升降榜", dimension: "来路域名", description: "比较当前周期与基准周期的来路域名访问变化。", empty: "当前周期没有可比较的来源升降数据" },
  pages: { panel: "页面访问明细", dimension: "页面", description: "页面标题用于识别内容，完整 URL 用于定位页面。", empty: "当前周期没有被访问的页面" },
  hotspot: { panel: "页面访问热度", dimension: "页面", empty: "当前周期没有页面热度数据" },
  landing: { panel: "入口页面明细", dimension: "入口页面 URL", description: "按每次访问的入口页面汇总访问次数、访客与浏览量。", empty: "当前周期没有入口页面数据" },
  domains: { panel: "域名排行", dimension: "按可注册主域名汇总", empty: "当前周期没有受访域名数据" },
  browser: { panel: "浏览器分布", dimension: "浏览器", description: "按浏览器类型查看访问次数、访客、独立 IP 和浏览量。", empty: "当前周期没有浏览器数据" },
  device: { panel: "客户端类型分布", dimension: "客户端类型", description: "按计算机、手机、平板及其他客户端类型查看访问表现。", empty: "当前周期没有客户端数据" },
  os: { panel: "操作系统分布", dimension: "操作系统", description: "按客户端操作系统查看访问次数、访客和独立 IP。", empty: "当前周期没有操作系统数据" },
  visitor: { panel: "新老访客构成", dimension: "访客类型", description: "新访客按首次有效访问归属，老访客按历史首次访问判断。", empty: "当前周期没有新老访客数据" },
  loyalty: { panel: "访客忠诚度", dimension: "访问次数分桶", description: "按所选周期内的访问会话数划分访客。", empty: "当前周期没有忠诚度数据" },
  activity: { panel: "访客活跃度", dimension: "活跃天数分桶", description: "按所选周期内产生访问的本地自然日数划分访客。", empty: "当前周期没有活跃度数据" },
  region: { panel: "地区分布", dimension: "省份 / 地区", description: "地区来自 IP 库解析，独立 IP 在各自地区内去重。", empty: "当前周期没有地区数据" },
  isp: { panel: "运营商分布", dimension: "运营商", description: "运营商来自 IP 库解析结果。", empty: "当前周期没有运营商数据" },
  language: { panel: "页面语言分布", dimension: "页面语言", description: "语言来自浏览器上报的页面语言。", empty: "当前周期没有语言数据" },
  resolution: { panel: "屏幕分辨率分布", dimension: "屏幕分辨率", description: "按客户端上报的屏幕尺寸查看访问表现。", empty: "当前周期没有分辨率数据" },
  ip: { panel: "IP 访问明细", dimension: "IP 地址", description: "展示访问 IP、国家/地区、省/州/邦、运营商及对应 PV、UV。", empty: "当前周期没有 IP 访问数据" },
  spider: { panel: "蜘蛛/爬虫统计", dimension: "蜘蛛/爬虫", description: "按已识别蜘蛛或爬虫查看抓取次数、页面、独立 IP 与活跃时间。", empty: "当前周期没有蜘蛛或爬虫访问数据" },
};

const state = {
  initialized: false,
  sessionGeneration: 0,
  sites: [],
  site: null,
  siteSearch: "",
  account: null,
  deploymentAdmin: false,
  route: "sites",
  preset: "today",
  range: { start: "", end: "" },
  compare: "",
  granularity: "",
  metric: "ip",
  visitor: "all",
  domainRoot: "",
  domainFocusRoot: "",
  collapsedDomainNodes: new Set(),
  realtimeWindow: 5,
  realtimeFilters: {},
  realtimeDetailKey: null,
  visitsCursor: "",
  visitsCursorHistory: [""],
  payload: null,
  payloadKey: "",
  domainScope: "",
  reportPending: false,
  reportRequest: null,
  page: 1,
  rootPage: 1,
  expanded: new Set(["traffic"]),
  realtimeTimer: null,
  trackingSite: null,
  configSiteID: null,
  baseURL: window.location.origin,
  globalSettings: null,
  retentionJob: null,
  runtimeStatus: null,
  ipdbUpdate: null,
  ipdbTimer: null,
  runtimeTimer: null,
  clearDataView: null,
  settingsSuspended: false,
  settingsSection: null,
};

const TIMEZONE_GROUPS = [
  ["中国", [["Asia/Shanghai", "中国标准时间（北京）"], ["Asia/Hong_Kong", "香港"], ["Asia/Macau", "澳门"], ["Asia/Taipei", "台北"]]],
  ["亚太", [["Asia/Tokyo", "东京"], ["Asia/Seoul", "首尔"], ["Asia/Singapore", "新加坡"], ["Asia/Bangkok", "曼谷"], ["Asia/Jakarta", "雅加达"], ["Asia/Kolkata", "印度标准时间"], ["Australia/Sydney", "悉尼"], ["Pacific/Auckland", "奥克兰"]]],
  ["欧洲", [["Europe/London", "伦敦"], ["Europe/Paris", "巴黎"], ["Europe/Berlin", "柏林"], ["Europe/Madrid", "马德里"], ["Europe/Moscow", "莫斯科"]]],
  ["美洲", [["America/New_York", "纽约"], ["America/Chicago", "芝加哥"], ["America/Denver", "丹佛"], ["America/Los_Angeles", "洛杉矶"], ["America/Sao_Paulo", "圣保罗"]]],
  ["其他", [["UTC", "UTC"]]],
];

const mobileNavigation = window.matchMedia("(max-width: 900px)");

document.addEventListener("DOMContentLoaded", () => {
  bindChrome();
  init();
});
window.addEventListener("popstate", route);
window.addEventListener("pagehide", () => {
  state.settingsSuspended = true;
  stopSettingsReads();
  state.globalSettings = null;
  for (const body of document.querySelectorAll("[data-settings-ready]")) {
    body.dataset.revalidate = "true";
    body.hidden = true;
  }
  stopReportRequest();
  exportRequest?.abort();
  siteMetricsController?.abort();
  stopRealtime();
  stopClearDataPolling();
});
window.addEventListener("pageshow", (event) => {
  state.settingsSuspended = false;
  if (!event.persisted || !state.initialized) return;
  if (state.clearDataView && !state.clearDataView.submitting) readClearDataJob(state.clearDataView);
  if (state.route === "sites") return route({ hydrate: false });
  if (ROUTES[state.route].type === "report") return loadReport();
  if (state.settingsSection) return activateSettingsSection(state.settingsSection, true);
});
document.addEventListener("visibilitychange", () => {
  if (!state.initialized || state.settingsSuspended || !["runtime", "ipdb"].includes(state.settingsSection)) return;
  if (document.hidden) stopSettingsReads();
  else activateSettingsSection(state.settingsSection, true);
});

const REPORT_PAGE_SIZE = 20;
const CURSOR_HISTORY_LIMIT = 64;
// 这些报表的图和明细都来自 rows；未列出的报表沿用各自的完整响应。
const TABLE_REPORTS = new Set([
  "source", "engine", "external", "internal", "keyword", "source_rise", "page", "domain", "landing",
  "region", "isp", "browser", "device", "os", "language", "resolution", "ip", "visitor",
]);
const RETENTION_FIELDS = {raw: "raw_event_retention_days", detail: "detail_retention_days",
  aggregate: "aggregate_retention_days", ip: "ip_fact_retention_days", visitor: "visitor_retention_days"};
const MAX_REPORT_PAGE = 500;
const SITE_METRICS_FIRST_BATCH_SIZE = 12;
const SITE_METRICS_BATCH_SIZE = 50;
const SITE_METRICS_CONCURRENCY = 2;
const SITE_TOTAL_METRICS = ["pv", "uv", "ip", "visits"];
const siteDailyMetrics = new WeakMap();
let initializing, siteMetricsController;
let settingsRead, settingsConfigRead, exportRequest;
const metricNumber = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 0 });
const dateFields = { year: "numeric", month: "2-digit", day: "2-digit" };
const clockFields = { hour: "2-digit", minute: "2-digit", hourCycle: "h23" };
const siteDayFormat = siteDateFormatter("en-CA", dateFields);
const siteClockFormat = siteDateFormatter("zh-CN", clockFields);
const siteShortDateFormat = siteDateFormatter("zh-CN", { month: "2-digit", day: "2-digit" });
const siteHourFormat = siteDateFormatter("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", hourCycle: "h23" });
const siteDateTimeFormat = siteDateFormatter("zh-CN", { month: "2-digit", day: "2-digit", ...clockFields });
const siteFullDateTimeFormat = siteDateFormatter("en-CA", { ...dateFields, ...clockFields, second: "2-digit" });
const siteOffsetFormat = siteDateFormatter("en", { timeZoneName: "longOffset" });

function siteDateFormatter(locale, options) {
  let zone, formatter;
  return (timeZone = state.site?.timezone || "Asia/Shanghai") => {
    if (zone !== timeZone) {
      formatter = new Intl.DateTimeFormat(locale, { ...options, timeZone });
      zone = timeZone;
    }
    return formatter;
  };
}

function init() {
  if (!initializing) initializing = initializeWorkspace().finally(() => { initializing = null; });
  return initializing;
}

async function initializeWorkspace() {
  try {
    const bootstrap = await api("/api/admin/bootstrap");
    state.sites = Array.isArray(bootstrap.sites) ? bootstrap.sites : [];
    state.account = bootstrap.user || null;
    state.deploymentAdmin = bootstrap.deployment_admin === true;
    updateSettingsLink();
    state.baseURL = bootstrap.base_url || window.location.origin;
    let saved;
    try { saved = Number(localStorage.getItem("gostat.site")); } catch (_) {}
    state.site = state.sites.find((site) => Number(site.id) === saved) || state.sites[0] || null;
    state.initialized = true;
    await route();
  } catch (error) {
    if (!error.auth) renderPageState("error", "无法读取网站", error.message, "重新加载", init);
  }
}

function updateSettingsLink() {
  const link = document.getElementById("settings-link");
  const key = state.deploymentAdmin ? "settings" : "account";
  link.href = routeURL(key);
  link.dataset.route = key;
  link.title = state.deploymentAdmin ? "打开全局设置" : "打开账号设置";
}

function populateTimezoneSelects() {
  const preset = new Set(TIMEZONE_GROUPS.flatMap(([, values]) => values.map(([value]) => value)));
  const supported = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];
  const additional = supported.filter((value) => !preset.has(value)).sort();
  for (const id of ["new-site-timezone", "config-site-timezone"]) {
    const select = document.getElementById(id);
    if (!select) continue;
    select.innerHTML = TIMEZONE_GROUPS.map(([label, values]) => `<optgroup label="${escapeAttr(label)}">${values.map(([value, text]) => `<option value="${escapeAttr(value)}">${escapeHtml(text)} · ${escapeHtml(value)}</option>`).join("")}</optgroup>`).join("");
    if (additional.length) select.insertAdjacentHTML("beforeend", `<optgroup label="其他可用时区">${additional.map((value) => `<option value="${escapeAttr(value)}">${escapeHtml(value)}</option>`).join("")}</optgroup>`);
  }
}

function setTimezoneValue(id, value) {
  const select = document.getElementById(id);
  if (!select) return;
  if (!select.options.length) populateTimezoneSelects();
  const timezone = value || "Asia/Shanghai";
  if (![...select.options].some((option) => option.value === timezone)) {
    select.insertAdjacentHTML("beforeend", `<optgroup label="已保存时区"><option value="${escapeAttr(timezone)}">${escapeHtml(timezone)}</option></optgroup>`);
  }
  select.value = timezone;
}

function bindChrome() {
  document.getElementById("logout").addEventListener("click", logout);
  const menuButton = document.getElementById("mobile-menu-button");
  menuButton.addEventListener("click", () => setSidebar(menuButton.getAttribute("aria-expanded") !== "true", true));
  document.getElementById("nav-scrim").addEventListener("click", () => setSidebar(false, true));
  mobileNavigation.addEventListener("change", () => setSidebar(false));
  document.getElementById("site-switcher").addEventListener("click", toggleSiteMenu);
  document.getElementById("account-name").addEventListener("click", () => navigate("account"));
  document.addEventListener("click", (event) => {
    if (!event.target.closest(".site-switch")) closeSiteMenu();
    const link = event.target.closest("a[data-route]");
    if (link && state.initialized && !event.defaultPrevented && event.button === 0 && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey) {
      event.preventDefault();
      navigate(link.dataset.route);
    }
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (document.querySelector("dialog[open]")) return;
    const siteButton = document.getElementById("site-switcher");
    if (siteButton.getAttribute("aria-expanded") === "true") {
      closeSiteMenu();
      siteButton.focus();
    }
    setSidebar(false, true);
  });
  for (const button of document.querySelectorAll("[data-close-dialog]")) {
    button.addEventListener("click", () => {
      const dialog = document.getElementById(button.dataset.closeDialog);
      if (dialog.getAttribute("aria-busy") !== "true") dialog.close();
    });
  }
  for (const dialog of document.querySelectorAll("dialog")) {
    dialog.addEventListener("cancel", (event) => {
      if (dialog.getAttribute("aria-busy") === "true") event.preventDefault();
    });
    dialog.addEventListener("click", (event) => {
      if (event.target === dialog && dialog.getAttribute("aria-busy") !== "true") dialog.close();
    });
  }
  document.getElementById("copy-tracking-code").addEventListener("click", copyTrackingCode);
  document.getElementById("download-tracking-code").addEventListener("click", downloadTracker);
  document.getElementById("add-site-form").addEventListener("submit", addSite);
  document.getElementById("site-config-form").addEventListener("submit", saveSite);
  document.getElementById("reset-site-key").addEventListener("click", () => openSiteAction("reset", state.configSiteID));
  document.getElementById("open-clear-site-data").addEventListener("click", () => openClearSiteData(state.configSiteID, true));
  document.getElementById("clear-site-data-form").addEventListener("submit", submitClearSiteData);
  document.getElementById("refresh-clear-data").addEventListener("click", () => readClearDataJob(state.clearDataView));
  const clearDialog = document.getElementById("clear-site-data-dialog");
  clearDialog.addEventListener("close", () => { if (!clearDialog.open) closeClearDataView(); });
  document.getElementById("delete-site").addEventListener("click", () => openSiteAction("delete", state.configSiteID));
  document.getElementById("site-action-form").addEventListener("submit", submitSiteAction);
  document.getElementById("account-name").title = "打开账号设置";
  document.getElementById("content").addEventListener("click", handleWorkspaceClick);
  document.getElementById("content").addEventListener("submit", handleWorkspaceSubmit);
  document.getElementById("content").addEventListener("change", (event) => {
    if (event.target.id === "settings-section-select") selectSettingsSection(event.target.value);
    else handleTrendControlChange(event);
  });
  document.getElementById("content").addEventListener("pointermove", handleChartPointer);
  document.getElementById("content").addEventListener("pointerdown", handleChartPointer);
  document.getElementById("content").addEventListener("pointerout", handleChartPointerOut);
  document.getElementById("content").addEventListener("focusin", handleChartFocusIn);
  document.getElementById("content").addEventListener("focusout", handleChartFocusOut);
  document.getElementById("content").addEventListener("keydown", handleChartKeydown);
  document.getElementById("content").addEventListener("keydown", handleSettingsTabKey);
  document.getElementById("content").addEventListener("input", (event) => {
    if (event.target.id === "site-search") filterSites();
    if (event.target.id === "admin-login-suffix") updateAdminLoginPreview();
    if (event.target.closest("#runtime-settings-form")) {
      renderRuntimeChecks([]);
      if (event.target.matches(".runtime-clear input")) {
        const password = event.target.closest(".runtime-password").querySelector('input[type="password"]');
        password.disabled = event.target.checked;
        if (password.disabled) password.value = "";
      }
    }
  });
  document.getElementById("report-nav").addEventListener("click", handleNavClick);
  document.getElementById("site-menu").addEventListener("click", handleSiteMenuClick);
}

function handleSiteMenuClick(event) {
  const site = event.target.closest("[data-site-id]");
  if (site) {
    selectSite(Number(site.dataset.siteId));
    document.getElementById("site-switcher").focus();
    route({ hydrate: false });
    return;
  }
  if (!event.target.closest('[data-action="open-add-site"]')) return;
  closeSiteMenu();
  openAddSite();
}

async function route(options = {}) {
  if (!state.initialized) return;
  stopRealtime();
  resetSettingsWorkspace();
  exportRequest?.abort();
  setSidebar(false);
  closeSiteMenu();
  const path = window.location.pathname.replace(/\/+$/, "") || "/";
  let key = LEGACY_ROUTES[path] || "sites";
  if (path.startsWith("/analysis/")) {
    key = path.split("/").pop();
  } else if (path.startsWith("/settings/")) {
    const subpath = path.slice("/settings/".length).split("/").filter(Boolean).pop() || "account";
    key = subpath === "general" ? "settings" : subpath;
  }
  if (options.hydrate !== false) hydrateFromURL(key);
  if (["retention", "filterip", "filterkw"].includes(key)) {
    history.replaceState(null, "", `/settings/general${window.location.search}${window.location.hash}`);
    key = "settings";
  }
  if (key === "source-summary") {
    key = "source-overview";
    history.replaceState(null, "", routeURL(key));
  }
  if (key === "settings" && !state.deploymentAdmin) {
    key = "account";
    history.replaceState(null, "", routeURL(key));
  }
  const available = Object.hasOwn(ROUTES, key);
  const previousRoute = state.route;
  if (key !== "sites" || !state.sites.length) {
    siteMetricsController?.abort();
    siteMetricsController = null;
  }
  state.route = available ? key : "sites";
  state.metric = routeMetric(state.route, state.metric);
  if (state.route === "visits") {
    delete state.realtimeFilters.ip;
    if (!["mobile", "tablet", "desktop"].includes(state.realtimeFilters.device)) delete state.realtimeFilters.device;
  }
  if (state.route !== previousRoute) window.scrollTo?.({ top: 0, left: 0, behavior: "auto" });
  if (state.route !== previousRoute && ROUTES[state.route].group) state.expanded.add(ROUTES[state.route].group);
  if (ROUTES[state.route].type !== "report") {
    stopReportRequest();
    state.payload = null;
    state.payloadKey = "";
    state.realtimeDetailKey = null;
    document.getElementById("content").removeAttribute("aria-busy");
  }
  updateChrome();
  if (!available) {
    renderPageState("error", "报表不可用", "此报表链接已失效。", "返回网站列表", () => navigate("sites"));
    return;
  }
  if (ROUTES[state.route].type === "settings") {
    await renderSettingsView();
    return;
  }
  if (!state.sites.length) {
    stopReportRequest();
    renderEmptySites();
    return;
  }
  if (state.route === "sites") {
    readSiteMetrics(state.sites);
    return;
  }
  if (ROUTES[state.route].type === "export") {
    renderExportView();
    return;
  }
  await loadReport();
}

function hydrateFromURL(key = state.route) {
  const params = new URLSearchParams(window.location.search);
  const savedSite = params.get("site");
  if (savedSite) {
    const site = state.sites.find((item) => String(item.id) === savedSite);
    if (site && site !== state.site) {
      closeClearDataView();
      state.site = site;
    }
  }
  const start = params.get("start") || "";
  const end = params.get("end") || "";
  if (validRange(start, end)) {
    state.range = { start, end };
    const preset = params.get("preset");
    state.preset = ["today", "yesterday", "7d", "30d"].includes(preset) ? preset : "custom";
  } else setPreset("today", false);
  const visitor = params.get("visitor") || "all";
  state.visitor = ["all", "new", "old"].includes(visitor) ? visitor : "all";
  const compare = params.has("compare") ? params.get("compare") : "";
  state.compare = ["previous", "last_week"].includes(compare) ? compare : "";
  const granularity = params.get("granularity");
  state.granularity = ["hour", "day"].includes(granularity) ? granularity : "";
  const cursor = usesReportCursor(key) ? params.get("cursor") || "" : "";
  state.page = parsePageNumber(params.get("page"), cursor ? Number.MAX_SAFE_INTEGER : MAX_REPORT_PAGE) || 1;
  state.rootPage = parsePageNumber(params.get("root_page")) || 1;
  const metric = params.get("metric") || "ip";
  state.metric = ["ip", "uv", "pv", "visits"].includes(metric) ? metric : "ip";
  state.domainRoot = (params.get("root_domain") || "").trim();
  state.collapsedDomainNodes.clear();
  const realtimeWindow = Number(params.get("realtime_window"));
  state.realtimeWindow = [1, 5, 10, 30].includes(realtimeWindow) ? realtimeWindow : 5;
  state.realtimeFilters = {};
  for (const key of ["host", "visitor_type", "ip", "browser", "os", "device", "keyword", "source", "entry_path"]) {
    const value = params.get(key);
    if (value) state.realtimeFilters[key] = value;
  }
  state.visitsCursor = cursor;
  const historyCursors = history.state?.visitsCursors;
  state.visitsCursorHistory = Array.isArray(historyCursors) && historyCursors.at(-1) === state.visitsCursor
    ? historyCursors.slice(-CURSOR_HISTORY_LIMIT) : [state.visitsCursor];
}

function routeURL(key, extra = {}) {
  const params = new URLSearchParams();
  params.set("site", state.site?.id || "");
  params.set("start", state.range.start);
  params.set("end", state.range.end);
  params.set("preset", state.preset);
  params.set("visitor", state.visitor);
  if (key === "trend" && state.compare) params.set("compare", state.compare);
  if (key === "trend") {
    const granularity = selectedTrendGranularity();
    if (granularity) params.set("granularity", granularity);
  }
  if (key === "domains" && state.domainRoot) params.set("root_domain", state.domainRoot);
  if (key === "domains" && state.rootPage > 1) params.set("root_page", String(state.rootPage));
  params.set("metric", routeMetric(key, state.metric));
  if (key === state.route && state.page > 1 && isPaginatedReport(ROUTES[key].report)) params.set("page", String(state.page));
  if (key === state.route && usesReportCursor(key) && state.visitsCursor) params.set("cursor", state.visitsCursor);
  if (key === "realtime") {
    params.set("realtime_window", String(state.realtimeWindow));
    if (state.route === "realtime") {
      for (const [name, value] of Object.entries(state.realtimeFilters)) params.set(name, value);
    }
  }
  if (key === "visits" && state.route === "visits") {
    for (const [name, value] of Object.entries(state.realtimeFilters)) {
      if (name !== "ip") params.set(name, value);
    }
  }
  if (key === "ip" && state.route === "ip" && state.realtimeFilters.ip) params.set("ip", state.realtimeFilters.ip);
  for (const [name, value] of Object.entries(extra)) params.set(name, value);
  if (key === "sites") return `/user/?${params.toString()}`;
  if (key === "account") return `/settings/account?${params.toString()}`;
  if (key === "settings") return `/settings/general?${params.toString()}`;
  return `/analysis/${reportSection(key)}/${key}?${params.toString()}`;
}

function reportSection(key) {
  return ROUTES[key]?.group || "overview";
}

function routeMetric(key, metric) {
  return key === "source-rise" && metric === "pv" ? "visits" : metric;
}

function navigate(key, options = {}) {
  const url = routeURL(key, options.extra);
  if (options.replace) history.replaceState(null, "", url);
  else history.pushState(null, "", url);
  route();
}

function setPreset(preset, refresh = true) {
  const today = localDateKey(new Date());
  const end = today;
  let start = today;
  if (preset === "yesterday") start = shiftDate(today, -1);
  if (preset === "7d") start = shiftDate(today, -6);
  if (preset === "30d") start = shiftDate(today, -29);
  if (preset === "yesterday") state.range = { start, end: start };
  else state.range = { start, end };
  state.preset = preset;
  resetReportPagination();
  if (refresh) route({ hydrate: false });
}

function populateSiteChrome() {
  syncSiteLabels();
  if (!state.site) return;
  document.getElementById("current-site-label").textContent = state.site.name;
  document.getElementById("site-switcher").title = `${state.site.name} · ${state.site.domain}`;
  document.getElementById("sidebar-footnote").textContent = state.site.timezone;
}

function renderSiteMenu() {
  const menu = document.getElementById("site-menu");
  menu.innerHTML = state.sites.map((site) => `<button type="button" data-site-id="${escapeAttr(site.id)}" class="${Number(site.id) === Number(state.site.id) ? "active" : ""}"><b>${escapeHtml(site.name)}</b><span>${escapeHtml(site.domain)}</span></button>`).join("") + `<button class="new-site" type="button" data-action="open-add-site">＋ 添加网站</button>`;
}

function syncSiteLabels() {
  const loggedIn = state.account || {};
  const displayName = loggedIn.name || loggedIn.username || "管理员";
  document.getElementById("account-name-label").textContent = displayName;
  if (!state.site) {
    document.getElementById("current-site-label").textContent = "选择网站";
    document.getElementById("site-switcher").title = "切换统计网站";
    document.getElementById("sidebar-footnote").textContent = "尚未选择网站";
  }
}

function selectSite(id) {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site) return;
  if (Number(state.site?.id) !== id) {
    closeClearDataView();
    state.site = site;
    state.realtimeFilters = {};
    resetReportPagination();
    if (state.preset !== "custom") setPreset(state.preset, false);
    rememberSiteSelection();
  }
}

function resetVisitsPagination() {
  state.page = 1;
  state.visitsCursor = "";
  state.visitsCursorHistory = [""];
}

function resetReportPagination() {
  state.rootPage = 1;
  state.domainRoot = "";
  state.domainFocusRoot = "";
  state.collapsedDomainNodes.clear();
  state.realtimeDetailKey = null;
  resetVisitsPagination();
}

function usesReportCursor(key) {
  return key === "visits" || key === "recent-search";
}

function parsePageNumber(value, max = MAX_REPORT_PAGE) {
  if (!/^[0-9]+$/.test(String(value))) return null;
  const page = Number(value);
  return Number.isSafeInteger(page) && page >= 1 && page <= max ? page : null;
}

function rememberSiteSelection() {
  try {
    if (state.site) localStorage.setItem("gostat.site", String(state.site.id));
    else localStorage.removeItem("gostat.site");
  } catch (_) {}
}

function toggleSiteMenu() {
  const menu = document.getElementById("site-menu");
  const open = menu.hidden;
  if (open) {
    renderSiteMenu();
    setSidebar(false);
  }
  menu.hidden = !open;
  document.getElementById("site-switcher").setAttribute("aria-expanded", String(open));
}

function closeSiteMenu() {
  document.getElementById("site-menu").hidden = true;
  document.getElementById("site-switcher").setAttribute("aria-expanded", "false");
}

function updateChrome() {
  const { type } = ROUTES[state.route];
  const reportView = Boolean(state.site) && type === "report";
  const siteSwitch = document.querySelector(".site-switch");
  siteSwitch.hidden = !reportView;
  if (siteSwitch.hidden) closeSiteMenu();
  document.querySelector(".analysis-shell").classList.toggle("sidebar-hidden", !state.site || type === "sites" || type === "settings");
  document.body.classList.toggle("sites-view", type === "sites");
  document.body.classList.toggle("settings-view", type === "settings");
  document.querySelectorAll("[data-route]").forEach((link) => {
    const target = link.dataset.route;
    const active = target === "sites"
      ? state.route === "sites"
      : target === "account"
        ? state.route === "account"
        : target === "settings" && state.route === "settings";
    link.classList.toggle("active", active);
    if (active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  });
  renderNavigation();
  document.title = `${ROUTES[state.route]?.label || "网站统计"} · gostat`;
  populateSiteChrome();
}

function renderNavigation() {
  const root = document.getElementById("report-nav");
  if (!root) return;
  const productLinks = ["sites", state.deploymentAdmin ? "settings" : "account"].map((key) => {
    const current = state.route === key;
    return `<a class="nav-section direct${current ? " active" : ""}" href="${escapeAttr(routeURL(key))}" data-nav-key="${key}"${current ? ' aria-current="page"' : ""}>${ROUTES[key].label}</a>`;
  }).join("");
  const showReportSections = Boolean(state.site) && ROUTES[state.route]?.type === "report";
  const sections = showReportSections ? NAV : [];
  const reportLinks = sections.map((section) => {
    const expanded = state.expanded.has(section.id);
    const single = section.items.length === 1 && section.items[0][0] === section.id;
    if (single) {
      const [key, label] = section.items[0];
      const current = state.route === key;
      return `<a class="nav-section direct ${current ? "active" : ""}" href="${escapeAttr(routeURL(key))}" data-nav-key="${key}"${current ? ' aria-current="page"' : ""}><span class="nav-symbol">${navIcon(section.id)}</span><span>${escapeHtml(label)}</span></a>`;
    }
    const active = section.items.some(([key]) => state.route === key);
    return `<section class="nav-section ${expanded ? "expanded" : ""} ${active ? "active" : ""}">
      <button type="button" class="nav-section-toggle" data-nav-section="${escapeAttr(section.id)}" aria-expanded="${expanded}"><span class="nav-symbol">${navIcon(section.id)}</span><span>${escapeHtml(section.label)}</span><svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="m7 10 5 5 5-5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg></button>
      <div class="nav-children" ${expanded ? "" : "hidden"}>${section.items.map(([key, label]) => {
        const current = state.route === key;
        return `<a href="${escapeAttr(routeURL(key))}" data-nav-key="${key}" class="${current ? "active" : ""}"${current ? ' aria-current="page"' : ""}>${escapeHtml(label)}</a>`;
      }).join("")}</div>
    </section>`;
  }).join("");
  root.innerHTML = `<div class="mobile-product-nav" role="group" aria-label="工作台">${productLinks}</div>${reportLinks ? `<div role="group" aria-label="统计报表">${reportLinks}</div>` : ""}`;
}

function handleNavClick(event) {
  const toggle = event.target.closest("[data-nav-section]");
  if (toggle) {
    event.preventDefault();
    const id = toggle.dataset.navSection;
    if (state.expanded.has(id)) state.expanded.delete(id);
    else state.expanded.add(id);
    renderNavigation();
    document.querySelector(`[data-nav-section="${CSS.escape(id)}"]`)?.focus();
    return;
  }
  const link = event.target.closest("[data-nav-key]");
  if (!link) return;
  event.preventDefault();
  if (mobileNavigation.matches) document.getElementById("content").focus({ preventScroll: true });
  navigate(link.dataset.navKey);
}

function navIcon(id) {
  const paths = {
    overview: '<path d="M4 19V9M10 19V5M16 19v-7M22 19H2"/>',
    traffic: '<path d="M3 17l5-6 4 3 7-10"/><path d="M15 4h4v4"/>',
    source: '<path d="M10 13a5 5 0 0 0 7.5.5l2-2a5 5 0 0 0-7-7l-1.2 1.2"/><path d="M14 11a5 5 0 0 0-7.5-.5l-2 2a5 5 0 0 0 7 7l1.2-1.2"/>',
    content: '<path d="M6 3h9l4 4v14H6z"/><path d="M15 3v5h5M9 13h7M9 17h7"/>',
    visitor: '<circle cx="12" cy="8" r="3"/><path d="M5 21c.6-4.2 2.9-6.3 7-6.3s6.4 2.1 7 6.3"/>',
    spider: '<circle cx="12" cy="12" r="3"/><path d="M9 10 5 7M15 10l4-3M9 14l-4 3M15 14l4 3M9 12H3M21 12h-6"/>',
    export: '<path d="M12 3v12M7 10l5 5 5-5"/><path d="M4 20h16"/>',
    previous: '<path d="m14 6-6 6 6 6"/>', next: '<path d="m10 6 6 6-6 6"/>',
    first: '<path d="M6 6v12m11-12-6 6 6 6"/>',
  };
  return `<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><g stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">${paths[id] || paths.overview}</g></svg>`;
}

function stopReportRequest() {
  state.reportRequest?.controller.abort();
  state.reportRequest = null;
  state.reportPending = false;
}

function loadReport({ previousPageState } = {}) {
  const report = ROUTES[state.route].report;
  if (!state.initialized || !state.site || !report) return;
  const endpoint = report === "overview" ? "/api/admin/v2/overview" : `/api/admin/v2/report/${report}`;
  const query = reportQuery();
  const url = `${endpoint}?${query}`;
  const key = `${state.route}:${url}`;
  if (!previousPageState) syncReportURL();
  if (state.reportRequest?.key === key) return state.reportRequest.done;
  stopReportRequest();
  let domainScope = "";
  if (report === "domain") {
    // 只有同一统计范围内的树形展开和翻页能复用页头及筛选栏。
    const scope = new URLSearchParams(query);
    for (const field of ["root_domain", "root_page", "page"]) scope.delete(field);
    domainScope = state.preset + ":" + scope.toString();
  }
  const request = {key, domainScope, previousPageState, controller: new AbortController()};
  state.reportRequest = request;
  request.done = readReport(request, report, endpoint, url);
  return request.done;
}

async function readReport(request, report, endpoint, url) {
  const { key, controller } = request;
  const content = document.getElementById("content");
  const sameResult = state.payloadKey === key && state.domainScope === request.domainScope;
  const sameDomainScope = request.domainScope && state.domainScope === request.domainScope;
  const refreshing = state.payloadKey && (sameResult || sameDomainScope || request.previousPageState) && Boolean(content.querySelector(".report-page"));
  const active = document.activeElement;
  const selector = content.contains(active) ? reportControlSelector(active) : "";
  state.reportPending = true;
  content.setAttribute("aria-busy", "true");
  if (!refreshing) {
    state.payload = null;
    state.payloadKey = "";
    state.realtimeDetailKey = null;
    renderLoading("正在加载报表");
  }
  try {
    const payload = await api(url, { signal: controller.signal });
    if (state.reportRequest !== request) return;
    state.payload = payload || {};
    state.payloadKey = key;
    state.domainScope = request.domainScope;
    if (report === "domain") {
      state.domainRoot = payload?.domain_root || "";
      state.rootPage = payload?.domain_root_page || state.rootPage;
      if (!state.domainRoot) state.page = 1;
      if (!sameResult) state.collapsedDomainNodes.clear();
    } else if (usesReportCursor(state.route) && state.page > 1 && !state.visitsCursor && payload?.current_cursor) {
      state.visitsCursor = payload.current_cursor;
      state.visitsCursorHistory = [...state.visitsCursorHistory.slice(0, -1), state.visitsCursor];
    }
    if (request.previousPageState || report === "domain" || usesReportCursor(state.route)) {
      state.payloadKey = `${state.route}:${endpoint}?${reportQuery()}`;
      syncReportURL(Boolean(request.previousPageState));
    }
    const jumpDraft = report === "realtime" && sameResult ? content.querySelector('.pagination-jump input[name="page"]') : null;
    const jumpFocused = jumpDraft && document.activeElement === jumpDraft;
    renderReport(state.payload, refreshing);
    if (jumpDraft && (jumpDraft.value || jumpFocused)) {
      const input = content.querySelector('.pagination-jump input[name="page"]');
      if (input) {
        input.value = jumpDraft.value;
        if (jumpFocused) input.focus({preventScroll: true});
      }
    }
    if (selector && [document.body, content].includes(document.activeElement)) {
      const next = content.querySelector(selector);
      if (next && !next.disabled) next.focus({ preventScroll: true });
      else content.focus({ preventScroll: true });
    }
  } catch (error) {
    if (state.reportRequest !== request || error.auth) return;
    const temporary = !error.status || error.status >= 500 || [408, 429].includes(error.status);
    if (refreshing && request.previousPageState && (error.status === 422 || temporary)) {
      Object.assign(state, request.previousPageState);
      toast(`未能跳页，仍显示原页。${error.message}`, true);
    } else if (refreshing && sameResult && temporary) {
      const status = content.querySelector(".report-refresh-status");
      status.hidden = false;
      status.textContent = `刷新失败，仍显示上次结果（${payloadTime()}）。${error.message}`;
      const retry = document.createElement("button");
      retry.type = "button";
      retry.className = "text-button";
      retry.textContent = "重试";
      retry.addEventListener("click", loadReport);
      status.append(retry);
      const badge = content.querySelector(".live-badge");
      if (badge) badge.textContent = "等待下次刷新";
    } else {
      if (report === "realtime") stopRealtime();
      state.payload = null;
      state.payloadKey = "";
      renderPageState("error", "报表加载失败", error.message, "重新加载", loadReport);
      if ((state.page > 1 || state.visitsCursor) && usesReportCursor(state.route)) {
        const first = document.createElement("button");
        first.type = "button";
        first.className = "outline-button";
        first.textContent = "返回第一页";
        first.addEventListener("click", () => { resetVisitsPagination(); loadReport(); });
        content.querySelector(".page-state").append(first);
      }
      const reset = document.createElement("button");
      reset.type = "button";
      reset.className = "outline-button";
      reset.textContent = "重置筛选";
      reset.addEventListener("click", () => {
        state.realtimeFilters = {};
        state.visitor = "all";
        state.compare = "";
        state.granularity = "";
        state.realtimeWindow = 5;
        setPreset("today");
      });
      content.querySelector(".page-state").append(reset);
    }
  } finally {
    if (state.reportRequest === request) {
      state.reportRequest = null;
      state.reportPending = false;
      if (report === "domain") state.domainFocusRoot = "";
      content.removeAttribute("aria-busy");
      if (report === "realtime" && state.payload) startReportRefresh("realtime");
      if (report === "spider") {
        if (state.payload?.unavailable?.spider === "spider_rollup_building" || state.payload?.coverage?.reason === "spider_rollup_lag") startReportRefresh("spider");
        else stopRealtime();
      }
    }
  }
}

function reportControlSelector(control) {
  const pager = control.closest?.("nav.pagination");
  if (pager) {
    const scope = pager.dataset.pager;
    return `[data-page-jump="${scope}"] input[name="page"]`;
  }
  const attribute = ["data-action", "data-chart-metric", "data-summary-metric", "data-preset", "data-granularity-control", "data-compare-control", "data-domain-sort", "data-visitor", "data-realtime-window"].find((name) => control.hasAttribute(name));
  return attribute ? `[${attribute}="${CSS.escape(control.getAttribute(attribute))}"]` : "";
}

function syncReportURL(push = false) {
  const next = routeURL(state.route);
  const current = `${window.location.pathname}${window.location.search}`;
  if (next !== current) {
    const historyState = usesReportCursor(state.route) ? {visitsCursors: [...state.visitsCursorHistory]} : null;
    if (push) history.pushState(historyState, "", next);
    else history.replaceState(historyState, "", next);
  }
}

function reportQuery() {
  const filters = state.realtimeFilters || {};
  const currentRoute = ROUTES[state.route];
  const { report } = currentRoute;
  const compare = report === "trend" ? state.compare || "none" : report === "source_rise" ? state.compare || "previous" : "none";
  const metric = ["source", "engine", "external", "internal", "keyword", "recent_search"].includes(report) ? "visits" : ["overview", "trend"].includes(report) ? "" : routeMetric(state.route, state.metric);
  const params = new URLSearchParams({
    site_id: String(state.site.id),
    compare,
    metric,
    page_size: String(REPORT_PAGE_SIZE),
  });
  if (report === "overview") params.set("view", "dashboard");
  if (TABLE_REPORTS.has(report)) params.set("view", "table");
  if (report === "domain" && state.domainRoot) params.set("root_domain", state.domainRoot);
  if (report === "domain" && state.rootPage > 1) params.set("root_page", String(state.rootPage));
  if (report !== "realtime") {
    params.set("start", state.range.start);
    params.set("end", state.range.end);
    if (supportsVisitorDates(report) && state.visitor !== "all") params.set("visitor", state.visitor);
    params.set("granularity", report === "trend" ? trendGranularity() : "");
  }
  if (usesReportCursor(state.route) && state.visitsCursor) params.set("cursor", state.visitsCursor);
  if (isPaginatedReport(report) && (!usesReportCursor(state.route) || (!state.visitsCursor && state.page > 1))) {
    params.set("page", String(state.page));
  }
  if (report === "realtime") {
    params.set("window", String(state.realtimeWindow));
    for (const [key, value] of Object.entries(filters)) params.set(key, value);
  }
  if (report === "visits") {
    for (const [key, value] of Object.entries(filters)) {
      if (key !== "ip") params.set(key, value);
    }
  }
  if (report === "ip" && filters.ip) params.set("ip", filters.ip);
  params.sort();
  return params.toString();
}

function isPaginatedReport(report) {
  return Boolean(report) && !["overview", "trend", "source", "spider", "visitor", "loyalty", "activity"].includes(report);
}

function supportsVisitorDates(report) {
  return !["ip", "spider", "visitor", "landing", "visits"].includes(report);
}

function renderSitesView() {
  const rows = state.sites.map((site) => siteRow(site)).join("");
  const demoHint = state.sites.some((site) => String(site.name || "").includes("[demo]"))
    ? '<p class="demo-data-hint">汇总包含演示网站。</p>'
    : "";
  const siteCount = number(state.sites.length);
  document.getElementById("content").innerHTML = `
    <div class="sites-page">
      <header class="page-heading">
        <h1>网站列表</h1>
        <button class="solid-button" type="button" data-action="open-add-site">添加网站</button>
      </header>
      <section aria-labelledby="site-totals-heading" aria-describedby="site-metrics-status">
        <div class="section-heading"><h2 id="site-totals-heading">今日流量</h2><small>全部网站 · 按各网站时区统计</small></div>
        <div class="site-kpi-grid">
          <article><span>浏览量（PV）</span><strong id="site-total-pv">—</strong></article>
          <article><span>访客数（UV）</span><strong id="site-total-uv">—</strong></article>
          <article><span>独立 IP</span><strong id="site-total-ip">—</strong></article>
          <article><span>访问次数</span><strong id="site-total-visits">—</strong></article>
        </div>${demoHint}
      </section>
      <section class="site-list-panel">
        <div class="site-list-tools">
          <h2>站点明细 <small id="site-search-count" role="status">${siteCount} 个网站</small></h2>
          <form id="site-search-form"><label><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true"><circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4.5 4.5"/></svg><input id="site-search" type="search" aria-label="搜索网站" value="${escapeAttr(state.siteSearch)}" placeholder="搜索名称或域名"></label></form>
        </div>
        <div class="table-scroll" tabindex="0" role="region" aria-label="网站列表">
          <table class="site-table">
            <thead><tr><th>网站</th><th>今日 PV</th><th>今日 IP</th><th>今日 UV</th><th>昨日 PV</th><th>昨日 IP</th><th>昨日 UV</th><th>操作</th></tr></thead>
            <tbody>${rows}<tr id="site-search-empty" hidden><td colspan="8" class="site-search-empty">没有匹配的网站</td></tr></tbody>
          </table>
        </div>
        <div class="site-list-foot"><span id="site-metrics-status" role="status"></span><button class="text-button" type="button" data-action="retry-site-metrics" hidden>重试</button></div>
      </section>
    </div>`;
  if (state.siteSearch.trim()) filterSites();
}

function filterSites() {
  state.siteSearch = document.getElementById("site-search").value;
  const query = state.siteSearch.trim().toLowerCase();
  const rows = [...document.querySelectorAll("[data-site-row]")];
  for (const row of rows) row.hidden = !row.dataset.siteSearch.includes(query);
  const visible = rows.filter((row) => !row.hidden).length;
  document.getElementById("site-search-empty").hidden = visible > 0;
  document.getElementById("site-search-count").textContent = query ? `匹配 ${number(visible)} / ${number(rows.length)} 个网站` : `${number(rows.length)} 个网站`;
}

function siteSearchText(site) {
  return `${site.name} ${site.domain}`.toLowerCase();
}

function siteRow(site) {
  const siteID = escapeAttr(site.id);
  const management = site.can_manage === false ? "" : `<button data-action="open-config" data-site-id="${siteID}">网站设置</button><button data-action="delete-site" data-site-id="${siteID}">删除</button>`;
  return `<tr data-site-row="${escapeAttr(site.id)}" data-site-search="${escapeAttr(siteSearchText(site))}">
    <td><button class="site-name-button" data-action="open-report" data-site-id="${escapeAttr(site.id)}" title="${escapeAttr(`${site.name} · ${site.domain}`)}"><b>${escapeHtml(site.name)}</b><span>${escapeHtml(site.domain)}</span></button></td>
    <td class="site-metric" data-metric="pv" data-label="今日 PV">—</td><td class="site-metric" data-metric="ip" data-label="今日 IP">—</td><td class="site-metric" data-metric="uv" data-label="今日 UV">—</td>
    <td class="site-metric muted" data-metric="yesterday_pv" data-label="昨日 PV">—</td><td class="site-metric muted" data-metric="yesterday_ip" data-label="昨日 IP">—</td><td class="site-metric muted" data-metric="yesterday_uv" data-label="昨日 UV">—</td>
    <td><div class="row-actions"><button data-action="open-report" data-site-id="${siteID}">查看报表</button><button data-action="open-code" data-site-id="${siteID}">获取代码</button><button data-action="clear-progress" data-site-id="${siteID}">清空进度</button>${management}</div></td>
  </tr>`;
}

function renderSelectedMetric(payload) {
  for (const button of document.querySelectorAll("[data-summary-metric]")) {
    const selected = button.dataset.summaryMetric === state.metric;
    button.classList.toggle("active", selected);
    button.setAttribute("aria-pressed", String(selected));
  }
  if (state.route === "overview") {
    document.querySelector(".overview-grid .chart-card").outerHTML = overviewTrendCard(payload);
  } else {
    document.querySelector(".trend-panel").outerHTML = trendChartPanel(payload);
    if (hasTrendComparison(payload) && !payload.unavailable?.rows && payload.rows?.length) {
      document.querySelector(".trend-details-panel").outerHTML = trendDetailPanel(payload);
    }
  }
}

function renderReport(payload, refreshing = false) {
  const route = ROUTES[state.route];
  const form = refreshing && document.getElementById("realtime-filter-form");
  const active = document.activeElement;
  const focusedRoot = refreshing && (state.domainFocusRoot || active?.dataset.domainRootToggle);
  const focusedChild = refreshing && active?.dataset.domainToggle;
  if (refreshing && route.report === "domain") {
    const current = document.querySelector(".report-list-panel");
    if (current) {
      const wrapper = document.createElement("div");
      wrapper.innerHTML = reportListPanel(payload, route);
      current.replaceWith(wrapper.firstElementChild);
      const updated = document.querySelector("[data-report-updated]");
      if (updated) updated.textContent = payloadTime();
      const status = document.querySelector(".report-refresh-status");
      if (status) status.hidden = true;
      if (focusedRoot) document.querySelector(`[data-domain-root-toggle="${CSS.escape(focusedRoot)}"]`)?.focus({preventScroll: true});
      else if (focusedChild) document.querySelector(`[data-domain-toggle="${CSS.escape(focusedChild)}"]`)?.focus({preventScroll: true});
      state.domainFocusRoot = "";
      return;
    }
  }
  const preserveForm = form && (form.contains(active) || [...form.elements].some((field) => field.name && field.value !== (state.realtimeFilters[field.name] || "")));
  const previousTable = refreshing ? document.querySelector(".realtime-table-scroll") : null;
  const scrollLeft = previousTable?.scrollLeft ?? 0;
  const focusedDetail = previousTable?.contains(document.activeElement) ? document.activeElement.dataset.rowKey : null;
  const page = route.report === "overview" ? renderOverview(payload) : route.report === "trend" ? renderTrendPage(payload, route) : renderReportPage(payload, route);
  document.getElementById("content").innerHTML = `<p class="report-refresh-status" role="status" hidden></p>${page}`;
  if (preserveForm) {
    document.getElementById("realtime-filter-form").replaceWith(form);
    if (form.contains(active)) active.focus({ preventScroll: true });
  }
  if (previousTable) {
    const table = document.querySelector(".realtime-table-scroll");
    if (table) {
      table.scrollLeft = scrollLeft;
      if (focusedDetail) [...table.querySelectorAll(".realtime-detail-toggle")].find((button) => button.dataset.rowKey === focusedDetail)?.focus({ preventScroll: true });
    }
  }
}

function renderOverview(payload) {
  const missing = payload.unavailable || {};
  const summary = missing.summary ? {} : payload.summary || {};
  const overview = payload.overview || {};
  const card = (key) => missing[`overview.${key}`] ? {} : overview[key] || {};
  const today = card("today");
  const yesterday = card("yesterday");
  const forecast = { ...card("forecast"), bounce_rate: null, avg_duration: null };
  const yesterdayAtNow = overview.yesterday_at_now_end ? card("yesterday_at_now") : {};
  const comparisonTime = formatDateTime(overview.yesterday_at_now_end);
  const trafficNotes = [];
  if (comparisonTime && !missing["overview.yesterday_at_now"]) trafficNotes.push(`昨日此时统计至 ${escapeHtml(comparisonTime)}。`);
  else if (!missing["overview.yesterday_at_now"]) trafficNotes.push("暂无昨日同期数据。");
  const yesterdayAtNowCoverage = yesterdayAtNow.coverage || {};
  if (!missing["overview.yesterday_at_now"] && yesterdayAtNowCoverage.accuracy === "estimated") {
    if (yesterdayAtNowCoverage.reason === "daily_hll_upper_bound") {
      trafficNotes.push("昨日此时的 UV 和独立 IP 为估算上界，不会高于昨日全天去重值。");
    } else if (yesterdayAtNowCoverage.reason === "hourly_aggregate") {
      trafficNotes.push("昨日此时的 UV 和独立 IP 为基于小时数据的估算值。");
    }
  }
  if (forecast.pv != null) trafficNotes.push("预计今日按今天已过时段的流量推算。");
  const rank = (key, title, dimension, metric, chart) => rankingCard(title, overview.rankings?.[key] || overview[key] || [], dimension, metric, chart, missing[`overview.${key}`]);
  return `<div class="report-page">
    ${reportHeader("网站概况", "查看今日流量、趋势变化与主要来源")}
    ${filterBar()}
    ${summaryStrip(summary, { sortable: true })}
    <p class="report-scope-note">PV、UV、独立 IP 和访问次数口径不同：UV 按匿名访客去重，独立 IP 按网络地址去重，访问次数按 30 分钟会话计算。</p>
    ${periodCountNote(summary.coverage || payload.coverage)}
    <section class="panel traffic-panel today-traffic-panel">
      <div class="panel-title"><div><h2>今日与昨日概况</h2><span>${escapeHtml(visitorLabel())} · 按网站时区统计 · 截至当前时刻</span></div><div class="traffic-panel-meta"><span>更新时间 ${payloadTime()}</span><button class="text-button" type="button" data-action="refresh-overview">刷新概况</button></div></div>
      ${todayTrafficTable({today, yesterday, forecast, yesterdayAtNow}, missing)}
      ${trafficNotes.length ? `<p class="traffic-note">${trafficNotes.join("")}</p>` : ""}
    </section>
    <div class="report-grid overview-grid">
      ${overviewTrendCard(payload)}
      ${overviewVisitorDistribution(overview, missing, summary, payload.visitor_days)}
      ${rank("top_keywords", "搜索词 Top 10", "search_keyword", "visits")}
      ${rank("top_sources", "来路域名 Top 10", "source_domain", "visits")}
      ${rank("top_pages", "热门页面 Top 10", "page")}
      ${rank("top_isp", "运营商分布 Top 10", "isp")}
      ${rank("regions", "地区分布 Top 10", "region", "pv", true)}
      ${rank("top_language", "页面语言 Top 10", "language")}
      ${rank("top_resolution", "屏幕分辨率 Top 10", "resolution")}
    </div>
  </div>`;
}

function overviewVisitorDistribution(overview, missing, summary, visitorDays = []) {
  const days = (Array.isArray(visitorDays) ? visitorDays : [])
    .filter(day => day && Number.isFinite(Date.parse(day.start)) && [day.new_visitors, day.old_visitors].every(n => Number.isSafeInteger(n) && n >= 0))
    .sort((a, b) => Date.parse(b.start) - Date.parse(a.start));
  const counts = [overview.new_visitors, overview.old_visitors];
  const reason = missing["overview.new_visitors"] || missing["overview.old_visitors"] || missing.summary;
  const total = counts[0] + counts[1];
  let body;
  let subtitle = "所选周期 · 占已分类访客";
  if (reason && days.length) {
    const partial = days.some(day => day.state === "partial" || Number(day.unclassified_visitors || 0) > 0);
    subtitle = `${days.length} 个可核实日期 · ${partial ? "部分已识别" : "已分类"}`;
    body = `${visitorDaysTable(days)}<p class="metric-data-note" role="status">仅展示各统计日可核实的人数；未分类访客不会推断为新访客或老访客。</p>`;
  } else if (reason || !counts.every(Number.isFinite) || (!total && summary.uv > 0)) {
    body = unavailableNote(reason || "detail_coverage_unavailable", "访客分类");
  } else if (!total) {
    body = '<div class="table-empty-state"><strong>所选周期没有已分类访客</strong></div>';
  } else {
    const rows = counts.map((uv, i) => ({key: i ? "old" : "new", label: i ? "老访客" : "新访客", uv, share: uv / total}));
    body = reportVisual({rows}, ROUTES.visitor);
  }
  return `<section class="panel ranking-card">${panelHeading("新老访客分布", subtitle)}${body}</section>`;
}

function renderReportPage(payload, route) {
  if (route.report === "realtime") return renderRealtimePage(payload);
  if (route.report === "visits") return renderVisitsPage(payload);
  const missing = payload.unavailable || {};
  if (route.report === "spider") {
    const unknown = {};
    if (missing["spider.crawl_pages"]) unknown.crawl_pages = null;
    if (missing["spider.crawler_ips"]) unknown.crawler_ips = null;
    if (Object.keys(unknown).length) {
      // 摘要、表格和图表提示共用同一份展示值，不改写接口快照。
      payload = {...payload, spider: {...payload.spider, ...unknown}, rows: (payload.rows || []).map(row => ({...row, ...unknown}))};
    }
  }
  const summary = missing.summary ? {} : payload.summary || {};
  const source = ["source", "engine", "external", "internal", "keyword", "recent_search", "source_rise"].includes(route.report);
  const visitorFilter = supportsVisitorDates(route.report);
  const sortable = route.report === "source_rise" || (!source && visitorFilter);
  const spiderStatusInTable = missing.rows === missing.spider && ["spider_rollup_building", "spider_retention"].includes(missing.rows);
  return `<div class="report-page">
    ${reportHeader(route.label, reportDescription(route) || `${rangeLabel()} · ${visitorLabel()}`)}
    ${filterBar(visitorFilter)}
      ${route.report === "ip" ? ipReportFilter() : ""}
      ${route.report === "domain" ? "" : route.report === "spider" ? (spiderStatusInTable ? "" : spiderSummaryStrip(payload.spider || {}, missing.spider)) : summaryStrip(summary, { source, sortable: sortable || route.report === "landing" })}
      ${route.report === "domain" || route.report === "spider" ? "" : periodCountNote(summary.coverage || payload.coverage, payload.rows)}
      ${route.report === "spider" && (missing["spider.crawl_pages"] || missing["spider.crawler_ips"]) ? '<p class="metric-data-note" role="status">部分抓取记录缺少去重依据，对应指标显示为“—”；抓取次数不受影响。</p>' : ""}
      ${reportScopeNote(route, source, payload)}
    ${reportListPanel(payload, route)}
  </div>`;
}

function reportListPanel(payload, route) {
  const missing = payload.unavailable || {};
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  const presentation = REPORT_PRESENTATION[state.route] || {};
  const dimension = presentation.dimension || dimensionLabel(route.report);
  const table = route.report === "visitor"
    ? (missing.rows ? visitorCoverageDetail(payload) : visitorTable(payload))
    : (missing.rows ? unavailableNote(missing.rows) : reportTable(rows, route.report, payload));
  return `<section class="panel report-list-panel">
    ${route.report === "domain" ? `<div class="panel-title"><h2>${escapeHtml(presentation.panel)}</h2><label class="trend-control"><span>排序指标</span><select data-domain-sort="true" aria-label="域名排序指标">${["pv", "uv", "ip", "visits"].map(metric => `<option value="${metric}"${metric === state.metric ? " selected" : ""}>${metricLabel(metric)}</option>`).join("")}</select></label></div>` : panelHeading(presentation.panel || route.label, presentation.description || dimension)}
    ${missing.rows ? "" : reportVisual(payload, route)}
      ${(payload.warnings || []).map((warning) => `<p class="metric-data-note" role="status">${escapeHtml(warning)}</p>`).join("")}
      ${table}
    ${route.report === "recent_search" ? visitsPagination(rows, payload.next_cursor, route.label, missing.total ? null : payload.total)
      : missing.rows ? "" : route.report === "domain" ? domainRootPagination(payload) : reportPagination(rows.length, route, missing.total ? null : payload.total)}
  </section>`;
}

function reportScopeNote(route, source = false, payload = {}) {
  if (source) return '<p class="report-scope-note">来源指标按访问次数展示；每项来源的 UV 和独立 IP 单独去重，不能横向相加得到全站数据。</p>';
  if (route.report === "spider") {
    const version = String(payload.spider_rule_version || "").trim();
    return `<p class="report-scope-note">蜘蛛与爬虫只在本页展示，不纳入真实流量、访客和会话统计；独立爬虫 IP 仅统计仍在 IP 地址保存周期内的记录。${version ? `识别规则 ${escapeHtml(version)}，规则调整仅影响后续采集。` : ""}</p>`;
  }
  if (["page", "landing", "domain"].includes(route.report)) return '<p class="report-scope-note">浏览量（PV）按页面访问事件统计；访客数（UV）和独立 IP 在每项页面或域名内单独去重。</p>';
  if (["loyalty", "activity"].includes(route.report)) return '<p class="report-scope-note">分布按访客归并。热聚合模式仅使用仍可读取的近期会话；占比以本表已分类访客为分母，不代表长期访客占比。</p>';
  if (route.report === "visitor") return '<p class="report-scope-note">首次到访在所选周期内的是新访客；此前已到访、在本期再次访问的是老访客。同一访客在周期内只归入一类，占比以已分类访客为分母。</p>';
  if (route.report === "ip") return '<p class="report-scope-note">上方为所选周期的流量汇总。下方仅列出保存期内的 IP 地址；按地址查询只筛选明细，不改变上方汇总。</p>';
  if (["browser", "device", "os", "language", "resolution", "region", "isp"].includes(route.report)) return '<p class="report-scope-note">各维度中的 UV 和独立 IP 在该维度内单独去重，不能横向相加得到全站 UV 或 IP。</p>';
  return "";
}

function renderVisitsPage(payload) {
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  return `<div class="report-page visits-page">
    ${reportHeader("访问明细", `${rangeLabel()} · 按会话查看每次访问`)}
    ${filterBar(false, true)}
    <p class="report-scope-note">仅列出所选日期内仍保留的会话明细。未收到页面离开事件时，访问时长显示“未回传”。</p>
    <section class="panel realtime-details-panel visits-details-panel">
      <div class="panel-title realtime-details-title">
        <div><h2>会话访问明细</h2><span>按最近活动时间倒序排列</span></div>
      </div>
      <form class="realtime-detail-filters visits-detail-filters" id="visits-filter-form">
        ${visitsDetailFilters()}
      </form>
      ${visitsDetailTable(rows, payload.next_cursor)}
      ${visitsPagination(rows, payload.next_cursor, "访问明细", payload.unavailable?.total ? null : payload.total)}
    </section>
  </div>`;
}

function visitsDetailFilters() {
  const value = (key) => {
    const raw = state.realtimeFilters[key] || "";
    return escapeAttr(raw && ["browser", "os"].includes(key) ? identificationLabel(raw) : raw);
  };
  const input = (key, label, placeholder, maxlength) => `<label>${label}<input type="search" name="${key}" maxlength="${maxlength}" value="${value(key)}" placeholder="${placeholder}"></label>`;
  const hasFilters = Object.keys(state.realtimeFilters).some((key) => key !== "ip");
  return `<input type="hidden" name="device" value="${value("device")}">
    ${input("host", "受访域名", "输入域名", 255)}
    <label>访客类型<select name="visitor_type"><option value="">全部访客</option><option value="new"${state.realtimeFilters.visitor_type === "new" ? " selected" : ""}>新访客</option><option value="old"${state.realtimeFilters.visitor_type === "old" ? " selected" : ""}>老访客</option></select></label>
    ${input("browser", "浏览器", "输入浏览器名称", 64)}
    ${input("os", "操作系统", "输入系统名称", 64)}
    ${input("keyword", "搜索词", "输入搜索词", 255)}
    ${input("source", "来路", "输入来源名称或域名", 2048)}
    ${input("entry_path", "入口页", "输入页面地址或路径", 2048)}
    <div class="realtime-filter-actions"><button class="solid-button realtime-query-button" type="submit">查询</button>${hasFilters ? '<button class="outline-button" type="button" data-action="clear-visits-filters">清除</button>' : ""}</div>`;
}

function visitsDetailTable(rows, nextCursor) {
  if (!rows.some((row) => String(row.key) === state.realtimeDetailKey)) state.realtimeDetailKey = null;
  if (!rows.length && nextCursor) return emptyPageNotice(true);
  if (!rows.length) return `<div class="table-empty-state"><strong>本页没有可显示的会话明细</strong><span>超出明细保存周期的流量可在趋势分析中查看。</span></div>`;
  return `<div class="table-scroll visits-table-scroll" tabindex="0" role="region" aria-label="访问明细">
    <table class="data-table visits-table">
      <thead><tr><th scope="col">详情</th><th scope="col">最近活动</th><th scope="col">访客类型</th><th scope="col">受访域名</th><th scope="col">地区 / 运营商</th><th scope="col">浏览器</th><th scope="col">访问页数</th><th scope="col">访问时长</th></tr></thead>
      <tbody>${rows.map((row, index) => {
        const detailID = `visit-detail-${index}`;
        const expanded = String(row.key) === state.realtimeDetailKey;
        const origin = sessionOrigin(row);
        return `<tr data-realtime-row>
          <td><button class="realtime-detail-toggle" type="button" aria-expanded="${expanded}" aria-controls="${detailID}" data-row-key="${escapeAttr(row.key)}"><span>${expanded ? "收起" : "详情"}</span></button></td>
          <td>${realtimeCellText(formatDateTime(row.ended_at))}</td>
          <td>${visitorTypeBadge(row.visitor_type)}</td>
          <td class="session-host">${realtimeCellText(origin)}</td>
          <td>${realtimeCellText(realtimeRegion(row))}</td>
          <td>${realtimeCellText(identificationLabel(row.browser))}</td>
          <td>${number(row.page_views)}</td>
          <td>${realtimeCellText(realtimeDuration(row))}</td>
        </tr>${realtimeDetailRow(row, detailID, expanded, 8, origin)}`;
      }).join("")}</tbody>
    </table>
  </div>`;
}

function visitsPagination(rows, nextCursor, label = "访问明细", total) {
  const page = state.visitsCursor && state.page === 1 ? null : state.page;
  const hasPrevious = page !== 1;
  if (!hasPrevious && !nextCursor) return rows.length ? paginationCount(`显示 ${number(rows.length)} 条记录`) : "";
  const pages = reportPageCount(total);
  return paginationBar({scope: "visits", label, page, pages, className: "visits-pagination",
    summary: `当前页 ${number(rows.length)} 条记录${pages == null ? "" : ` · 共 ${number(total)} 条`}`,
    hasPrevious, hasNext: Boolean(nextCursor), firstLink: state.visitsCursorHistory.length < 2 && (page == null || page - 1 > MAX_REPORT_PAGE)});
}

function renderTrendPage(payload, route) {
  const summary = payload.summary || {};
  return `<div class="report-page">
    ${reportHeader(route.label, `${rangeLabel()} · ${visitorLabel()}`)}
    ${filterBar()}
    <section class="trend-controls" aria-label="趋势设置">${granularityControl()}${compareControl()}</section>
    ${summaryStrip(payload.unavailable?.summary ? {} : summary)}
    ${trendCoverageNote(payload)}
    ${summary.compare_coverage && summary.compare_coverage.accuracy !== "exact" ? periodCountNote(summary.compare_coverage, null, "对比周期") : ""}
    <p class="report-scope-note">趋势中的 PV、UV、IP 和访问次数使用各自独立去重口径；切换指标不会改变原始统计范围。</p>
    ${trendChartPanel(payload)}
    ${trendDetailPanel(payload)}
  </div>`;
}

function reportDescription(route) {
  if (state.route === "hotspot") return `按${metricLabel(state.metric)}查看各页面访问热度`;
  return {
    page: "查看页面标题、完整 URL、访客与浏览表现",
    landing: "查看每次访问最先到达的入口页面",
    domain: "按指标排序查看顶级域名汇总与子域名",
    source: "查看直接访问、搜索引擎、外部链接与站内跳转",
    engine: "查看搜索引擎带来的访问与访客",
    external: "查看已识别的来路域名",
    internal: "查看已识别的来路页面 URL",
    keyword: "查看能够可靠识别的搜索词",
    recent_search: "按时间倒序查看最近可识别的搜索访问",
    source_rise: "比较当前与基准周期的来路域名变化",
    browser: "查看访客使用的浏览器构成",
    device: "查看计算机、手机、平板及其他客户端构成",
    os: "查看访客使用的操作系统构成",
    visitor: "查看新访客与老访客的构成和占比",
    loyalty: "按访问次数查看访客回访与忠诚度分布",
    activity: "按活跃天数查看访客持续访问情况",
    region: "查看访客所在地区的分布情况",
    isp: "查看访客所属运营商的分布情况",
    language: "查看访问页面的语言分布",
    resolution: "查看访客屏幕分辨率的分布",
    ip: "查看 IP 地址、地区、运营商与访问表现",
    spider: "仅展示蜘蛛与爬虫抓取，不纳入真实流量与访客统计",
  }[route.report] || `${rangeLabel()} · ${visitorLabel()}`;
}

function trendGranularity() {
  if (state.visitor !== "all") return "day";
  const selected = selectedTrendGranularity();
  if (selected) return selected;
  const days = trendRangeDays();
  return days === 1 ? "hour" : days <= 60 ? "day" : "week";
}

function trendRangeDays() {
  const days = Math.round((Date.parse(state.range.end) - Date.parse(state.range.start)) / 86400000) + 1;
  return Number.isFinite(days) && days > 0 ? days : 1;
}

function selectedTrendGranularity() {
  if (state.visitor !== "all") return "";
  if (state.granularity === "hour" && trendRangeDays() <= 7) return "hour";
  if (state.granularity === "day") return "day";
  return "";
}

function granularityControl() {
  const visitorScoped = state.visitor !== "all";
  const selected = visitorScoped ? "day" : selectedTrendGranularity() || "auto";
  const options = visitorScoped
    ? [["day", "按天（新老访客）"]]
    : [
        ["auto", `自动（当前${granularityLabel(trendGranularity())}）`],
        ...(trendRangeDays() <= 7 ? [["hour", "按小时"]] : []),
        ["day", "按天"],
      ];
  return `<label class="trend-control"><span>时间粒度</span><select data-granularity-control="true" aria-label="时间粒度"${visitorScoped ? " disabled" : ""}>${options.map(([value, label]) => `<option value="${value}"${selected === value ? " selected" : ""}>${label}</option>`).join("")}</select></label>`;
}

function hasTrendComparison(payload) {
  return Boolean(state.compare) && !payload.unavailable?.["series.compare"];
}

function trendCoverageNote(payload) {
  const reason = payload.unavailable?.summary;
  if (reason === "detail_coverage_unavailable" && state.visitor !== "all") {
    return '<p class="metric-data-note" role="status">无法核实整个所选周期的新老访客去重人数。下方只展示能按日核实的日期；单日人数不能相加作为周期人数。</p>';
  }
  return periodCountNote(payload.summary?.coverage || payload.coverage);
}

function trendChartPanel(payload) {
  const summary = payload.summary || {};
  const missing = payload.unavailable || {};
  const dailyAlternative = (payload.granularity || trendGranularity()) === "hour" && state.visitor === "all" &&
    missing.series && !missing.summary && summary.pv > 0;
  return `<section class="panel trend-panel">${panelHeading("流量趋势", state.compare ? compareLabel(state.compare) : rangeLabel())}
    <div class="panel-body">
      ${dailyAlternative ? '<p class="metric-data-note" role="status">已有周期汇总，但没有完整的小时分布。 <button type="button" class="text-button" data-action="trend-view-day">查看按天趋势</button></p>' : missing.series ? unavailableNote(missing.series, "流量趋势") : renderTrend(payload.series || [], state.metric, hasTrendComparison(payload))}
      ${(payload.warnings || []).map(warning => `<p class="metric-data-note" role="status">${escapeHtml(warning)}</p>`).join("")}
      ${missing.summary || missing["summary.compare"] ? "" : trendComparisonSummary(summary, state.metric)}
    </div>
  </section>`;
}

function trendDetailPanel(payload) {
  return `<section class="panel trend-details-panel">
    ${panelHeading("趋势明细", `${rangeLabel()} · 时间粒度：${granularityLabel(payload.granularity || trendGranularity())}`)}
    ${payload.unavailable?.rows ? unavailableNote(payload.unavailable.rows, "趋势明细") : trendDetailTable(payload.rows || [], payload.series || [], hasTrendComparison(payload), payload.granularity)}
  </section>`;
}

function renderRealtimePage(payload) {
  const summary = payload.summary || {};
  const missing = payload.unavailable || {};
  const metric = key => number(missing.summary ? null : summary[key]);
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  const realtimeWindow = [1, 5, 10, 30].includes(Number(payload.window)) ? Number(payload.window) : state.realtimeWindow;
  const coverage = payload.coverage;
  const windowLabel = coverage?.start && coverage?.end ? `${formatDateTime(coverage.start)} 至 ${formatDateTime(coverage.end)}` : `最近 ${realtimeWindow} 分钟`;
  return `<div class="report-page realtime-page">
    <header class="report-heading realtime-heading">
      <div><h1>实时访客</h1><p>每 30 秒刷新 · ${escapeHtml(state.site.timezone)}</p></div>
      <div class="realtime-head-actions"><span class="realtime-head-time">查询时间 ${payloadTime()}</span>
        <span class="live-badge"><i></i>自动更新中</span>
        <button class="outline-button" type="button" data-action="refresh-realtime">${refreshIcon()}刷新</button>
      </div>
    </header>
    <section class="realtime-window-bar">
      <span>统计范围</span>
      <div class="realtime-window-tabs" role="group" aria-label="实时统计窗口">
        ${[1, 5, 10, 30].map((value) => `<button type="button" data-realtime-window="${value}" aria-pressed="${realtimeWindow === value}" class="${realtimeWindow === value ? "active" : ""}">最近 ${value} 分钟</button>`).join("")}
      </div>
      <span class="realtime-updated">${escapeHtml(windowLabel)}</span>
    </section>
    <div class="realtime-overview-grid">
      <section class="panel realtime-active-card">
        <div class="panel-title"><div><h2>最近 ${realtimeWindow} 分钟</h2><span>实时概览</span></div></div>
        <div class="active-visitor-hero"><strong>${metric("uv")}</strong><span>活跃访客（UV）</span><small>统计窗口内访问过页面的独立访客</small></div>
        <div class="active-metric-row"><span>浏览量（PV）<b>${metric("pv")}</b></span><span>访问次数<b>${metric("visits")}</b></span><span>独立 IP<b>${metric("ip")}</b></span></div>
        ${unavailableNote(missing.summary, "窗口汇总")}
      </section>
      <section class="panel realtime-chart-card">
        <div class="panel-title"><div><h2>最近 ${realtimeWindow} 分钟</h2><span>实时趋势</span></div></div>
        <div class="panel-body realtime-chart-body">
          ${missing.series ? unavailableNote(missing.series, "分钟趋势") : renderRealtimeChart(payload.series || [], realtimeWindow)}
          ${missing.series ? "" : '<div class="realtime-chart-legend"><span class="pv"><i></i>浏览量（PV）</span><span class="uv"><i></i>访客数（UV）</span></div>'}
        </div>
      </section>
    </div>
    <section class="panel realtime-details-panel">
      <div class="panel-title realtime-details-title">
        <div><h2>访问明细</h2><span>按访问会话展示，每次访问一条记录；筛选条件仅作用于当前窗口。</span></div>
        <span class="realtime-total">${missing.total || payload.total == null ? "总数暂不可用" : number(payload.total) + " 条访问记录"}</span>
      </div>
      <form class="realtime-detail-filters" id="realtime-filter-form">
        ${realtimeDetailFilters(rows)}
      </form>
      ${(payload.warnings || []).map(warning => `<p class="metric-data-note" role="status">${escapeHtml(warning)}</p>`).join("")}
      ${missing.rows || (missing.total && !rows.length) ? unavailableNote(missing.rows || missing.total, "访问明细") : realtimeDetailTable(rows, realtimeWindow)}
      ${missing.rows ? "" : reportPagination(rows.length, ROUTES.realtime, missing.total ? null : payload.total)}
    </section>
  </div>`;
}

function refreshIcon() {
  return '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2.4 6.4M20 5v6h-6" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>';
}

function renderRealtimeChart(series, realtimeWindow) {
  const points = Array.isArray(series) ? series.filter(Boolean) : [];
  if (!points.length) return '<div class="empty-chart"><strong>当前时间窗口暂无访问趋势</strong><span>有新的页面浏览后会按分钟更新。</span></div>';
  const width = 900, height = 260, pad = { left: 46, right: 18, top: 18, bottom: 35 };
  const max = Math.max(1, ...points.flatMap((point) => [Number(point.pv || 0), Number(point.uv || 0)]));
  const scale = chartScale(max);
  const x = (index) => pad.left + (points.length === 1 ? .5 : index / (points.length - 1)) * (width - pad.left - pad.right);
  const y = (value) => height - pad.bottom - Number(value || 0) / scale.max * (height - pad.top - pad.bottom);
  const hoverPoints = points.map((point, index) => [point.start, point.end, Number(point.pv || 0), Number(point.uv || 0), x(index), y(point.pv), y(point.uv)]);
  const pvPath = points.map((point, index) => `${index ? "L" : "M"}${x(index).toFixed(1)},${y(point.pv).toFixed(1)}`).join(" ");
  const uvPath = points.map((point, index) => `${index ? "L" : "M"}${x(index).toFixed(1)},${y(point.uv).toFixed(1)}`).join(" ");
  const labels = points.map((point, index) => ({ point, index })).filter(({ index }) => {
    const step = realtimeWindow <= 5 ? 1 : realtimeWindow <= 10 ? 2 : 5;
    return index === 0 || index === points.length - 1 || index % step === 0;
  });
  const last = points[points.length - 1];
  return `<div class="realtime-chart chart-hover-root"><div class="realtime-chart-summary"><span>最新一分钟</span><strong>${number(last.pv)} PV</strong><small>${number(last.uv)} UV</small></div>
    <svg viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" role="img" tabindex="0" aria-label="实时访客趋势，聚焦后使用左右方向键查看数据点" data-chart-mode="realtime" data-chart-points="${escapeAttr(JSON.stringify(hoverPoints))}" data-plot-left="${pad.left}" data-plot-right="${width - pad.right}" data-plot-top="${pad.top}" data-plot-bottom="${height - pad.bottom}">
      <g class="chart-grid">${scale.ticks.map((tick) => `<line x1="${pad.left}" x2="${width - pad.right}" y1="${y(tick)}" y2="${y(tick)}"/>`).join("")}</g>
      <g class="chart-axis">${scale.ticks.map((tick) => `<text x="${pad.left - 7}" y="${y(tick) + 3}" text-anchor="end">${number(tick)}</text>`).join("")}
      ${labels.map(({ point, index }) => `<text class="${index === 0 || index === points.length - 1 ? "chart-edge-label" : ""}" x="${x(index)}" y="${height - 8}" text-anchor="${points.length === 1 ? "middle" : index === 0 ? "start" : index === points.length - 1 ? "end" : "middle"}">${escapeHtml(realtimeBucketLabel(point.start))}</text>`).join("")}
      </g>
      <path class="realtime-pv-area" d="${pvPath} L${x(points.length - 1).toFixed(1)},${height - pad.bottom} L${x(0).toFixed(1)},${height - pad.bottom} Z"/>
      <path class="realtime-pv-line" d="${pvPath}"/>
      <path class="realtime-uv-line" d="${uvPath}"/>
      <circle class="realtime-pv-point" cx="${x(points.length - 1)}" cy="${y(last.pv)}" r="3"/>
      <circle class="realtime-uv-point" cx="${x(points.length - 1)}" cy="${y(last.uv)}" r="3"/>
      ${chartHoverIndicator(pad.top, height - pad.bottom)}
    </svg>
    ${chartTooltipMarkup("realtime-chart-tooltip")}
  </div>`;
}

function realtimeBucketLabel(value) {
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return "";
  return localClockLabel(date);
}

function chartHoverIndicator(top, bottom) {
  return `<g class="chart-hover-indicator" aria-hidden="true" hidden>
    <line class="chart-hover-guide" x1="0" x2="0" y1="${top}" y2="${bottom}"/>
    <circle class="chart-hover-secondary" cx="0" cy="0" r="4" hidden/>
    <circle class="chart-hover-primary" cx="0" cy="0" r="4"/>
  </g>`;
}

function chartTooltipMarkup(id) {
  return `<div class="chart-hover-tooltip"${id ? ` id="${escapeAttr(id)}"` : ""} role="tooltip" hidden></div>`;
}

function trendTooltipBucketLabel(start, end) {
  const startDate = new Date(start);
  const endDate = new Date(end);
  if (Number.isNaN(startDate.valueOf()) || Number.isNaN(endDate.valueOf())) return trendBucketLabel(start, end);
  if (endDate - startDate === 60 * 60 * 1000) {
    const lastMinute = new Date(endDate.valueOf() - 60 * 1000);
    const label = `${localClockLabel(startDate)}~${localClockLabel(lastMinute)}`;
    return hasAdjacentTimezoneOffset(startDate, state.site?.timezone || "Asia/Shanghai")
      ? `${label} ${timezoneOffsetLabel(startDate, state.site?.timezone || "Asia/Shanghai")}`
      : label;
  }
  if (endDate - startDate < 20 * 60 * 60 * 1000) return trendBucketLabel(start, end);
  const finalDate = new Date(endDate.valueOf() - 1);
  const firstDay = localDateKey(startDate);
  const lastDay = localDateKey(finalDate);
  return firstDay === lastDay ? firstDay : `${firstDay} 至 ${lastDay}`;
}

function localDateKey(date) {
  const parts = siteDayFormat().formatToParts(date);
  const value = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  return `${value.year}-${value.month}-${value.day}`;
}

function localClockLabel(date) {
  return siteClockFormat().format(date);
}

function comparisonOffsetDays(compare = state.compare) {
  if (compare === "last_week") return 7;
  if (compare !== "previous") return 0;
  const days = Math.round((Date.parse(state.range.end) - Date.parse(state.range.start)) / 86400000) + 1;
  return Number.isFinite(days) && days > 0 ? days : 0;
}

function trendTooltipData(point, mode, compare = "") {
  const start = new Date(point[0]);
  const end = new Date(point[1]);
  if (mode === "realtime") {
    return {
      title: `${localDateKey(start)} ${realtimeBucketLabel(point[0])}`,
      rows: [
        { label: "浏览量（PV）", value: number(point[2]), tone: "primary" },
        { label: "访客数（UV）", value: number(point[3]), tone: "secondary" },
      ],
    };
  }
  const metric = state.metric;
  const selectedValue = Number(point[2] || 0);
  const comparisonValue = point[3];
  const currentDate = localDateKey(start);
  const baselineDate = shiftDate(currentDate, -comparisonOffsetDays(compare));
  const timeLabel = end - start === 60 * 60 * 1000 ? ` ${localClockLabel(start)}` : "";
  const rows = [{ label: `${currentDate}${timeLabel} · 当前周期`, value: number(selectedValue), tone: "primary" }];
  if (compare) {
    rows.push({ label: `${baselineDate}${timeLabel} · ${compareLabel(compare)}`, value: comparisonValue == null ? "无可比数据" : number(comparisonValue), tone: "secondary" });
  }
  return {
    title: trendTooltipBucketLabel(point[0], point[1]),
    rows,
    metric: metricLabel(metric),
  };
}

function realtimeDetailFilters(rows) {
  const values = (key) => [...new Set(rows.map((row) => key === "source" ? realtimeSourceFilter(row) : row[key]).filter(Boolean))].sort();
  const optionLabel = (key, value) => {
    if (key === "device") return deviceLabel(value);
    if (key === "browser" || key === "os") return identificationLabel(value);
    if (key === "host") return hostURL(value);
    if (key === "entry_path") return fullURL(value);
    return value;
  };
  const selected = (key, value) => String(state.realtimeFilters[key] || "") === String(value) ? " selected" : "";
  const select = (key, label, empty, extra = "") => `<label>${label}<select name="${key}" data-realtime-filter="${key}"><option value="">${empty}</option>${extra}${values(key).map((value) => `<option value="${escapeAttr(value)}"${selected(key, value)}>${escapeHtml(optionLabel(key, value))}</option>`).join("")}</select></label>`;
  const input = (key, label, placeholder, maxlength) => `<label>${label}<input type="search" name="${key}" maxlength="${maxlength}" data-realtime-filter="${key}" value="${escapeAttr(state.realtimeFilters[key] || "")}" placeholder="${placeholder}"></label>`;
  const standalone = (key, value) => {
    if (!value || values(key).includes(value)) return "";
    return `<option value="${escapeAttr(value)}" selected>${escapeHtml(optionLabel(key, value))}</option>`;
  };
  return `${select("host", "域名", "全部域名", standalone("host", state.realtimeFilters.host))}
    <label>访客类型<select name="visitor_type" data-realtime-filter="visitor_type"><option value="">全部访客</option>${["new", "old"].map(value => `<option value="${value}"${selected("visitor_type", value)}>${visitorTypeName(value)}</option>`).join("")}</select></label>
    ${input("ip", "IP 地址", "输入完整或部分 IP 地址", 45)}
    ${select("browser", "浏览器", "全部浏览器", standalone("browser", state.realtimeFilters.browser))}
    ${select("os", "操作系统", "全部系统", standalone("os", state.realtimeFilters.os))}
    ${select("device", "客户端", "全部客户端", standalone("device", state.realtimeFilters.device))}
    ${input("keyword", "搜索词", "输入搜索词", 255)}
    ${select("source", "来路", "全部来路", standalone("source", state.realtimeFilters.source))}
    ${select("entry_path", "入口页", "全部入口页", standalone("entry_path", state.realtimeFilters.entry_path))}
    <div class="realtime-filter-actions"><button class="solid-button realtime-query-button" type="submit" data-action="apply-realtime-filters">查询</button>${Object.keys(state.realtimeFilters).length ? '<button class="outline-button" type="button" data-action="clear-realtime-filters">清除</button>' : ""}</div>`;
}

function realtimeDetailTable(rows, realtimeWindow) {
  if (!rows.some((row) => String(row.key) === state.realtimeDetailKey)) state.realtimeDetailKey = null;
  if (!rows.length && state.page > 1) return emptyPageNotice(false);
  if (!rows.length) return `<div class="table-empty-state"><strong>当前窗口没有访问记录</strong><span>最近 ${realtimeWindow} 分钟内还没有页面访问。安装统计代码后，新的访问会出现在这里。</span></div>`;
  return `<div class="table-scroll realtime-table-scroll" tabindex="0" role="region" aria-label="实时访问明细"><table class="data-table realtime-table" id="realtime-detail-table">
    <thead><tr><th scope="col">明细</th><th scope="col">最近活动</th><th scope="col">访客类型</th><th scope="col">受访域名</th><th scope="col">地区 / 运营商</th><th scope="col">IP 地址</th><th scope="col">操作系统</th><th scope="col">浏览器</th><th scope="col">客户端</th><th scope="col">访问页数</th><th scope="col">访问时长</th><th scope="col">搜索词</th><th scope="col">来路</th><th scope="col">入口页</th></tr></thead>
    <tbody>${rows.map((row, index) => {
      const detailID = `realtime-visit-${index}`;
      const expanded = String(row.key) === state.realtimeDetailKey;
      const origin = sessionOrigin(row);
      return `<tr data-realtime-row>
      <td><button class="realtime-detail-toggle" type="button" aria-expanded="${expanded}" aria-controls="${detailID}" data-row-key="${escapeAttr(row.key)}"><span>${expanded ? "收起" : "详情"}</span></button></td>
      <td>${escapeHtml(formatDateTime(row.ended_at))}</td>
      <td>${visitorTypeBadge(row.visitor_type)}</td>
      <td class="session-host">${realtimeCellText(origin)}</td>
      <td>${realtimeCellText(realtimeRegion(row))}</td>
      <td class="ip-cell">${realtimeCellText(row.ip_display)}</td>
      <td>${realtimeCellText(identificationLabel(row.os))}</td>
      <td>${realtimeCellText(identificationLabel(row.browser))}</td>
      <td>${realtimeCellText(deviceLabel(row.device))}</td>
      <td>${number(row.page_views)}</td>
      <td>${realtimeCellText(realtimeDuration(row))}</td>
      <td>${realtimeCellText(row.keyword)}</td>
      <td>${realtimeCellText(sourceLabel(row))}</td>
      <td>${realtimeCellText(fullURL(row.entry_path, origin))}</td>
    </tr>${realtimeDetailRow(row, detailID, expanded, 14, origin, true)}`;
    }).join("")}</tbody>
  </table></div>`;
}

function realtimeCellText(value) {
  return `<span class="realtime-cell-text" title="${escapeAttr(value || "")}">${escapeHtml(value || "—")}</span>`;
}

function realtimeRegion(row) {
  const parts = [row.country, row.province, row.city, row.isp].map(v => String(v || "").trim()).filter(Boolean);
  const known = parts.filter(v => !/^(unknown|未知|未识别)$/i.test(v));
  return [...new Set(known)].join(" · ") || (parts.length ? "未识别" : "未记录");
}

function identificationLabel(value) {
  const label = String(value || "").trim();
  return !label ? "未记录" : label.toLowerCase() === "unknown" ? "未识别" : label;
}

function realtimeDuration(row) {
  return Number.isFinite(row.duration) && row.duration >= 0 ? durationClock(row.duration) : "未回传";
}

function deviceLabel(value) {
  return { desktop: "计算机", mobile: "手机", tablet: "平板", other: "其他" }[value] || identificationLabel(value);
}

function sourceLabel(row) {
  return fullURL(row.referrer || row.source_domain, row.source_domain) || realtimeSourceFilter(row);
}

function realtimeSourceFilter(row) {
  if (row.source_type === "search") return "搜索引擎";
  if (row.source_type === "direct") return "直接访问";
  return row.referrer || row.source_domain || "";
}

function fullURL(value, host = state.site?.domain) {
  const raw = String(value || "").trim();
  if (!raw) return "";
  try {
    if (/^https?:\/\//i.test(raw)) return new URL(raw).href;
    const base = host ? new URL(/^https?:\/\//i.test(host) ? host : `https://${host}`) : new URL(state.payload?.url_base || state.baseURL);
    if (raw === host) return base.href;
    const candidate = raw.startsWith("/") || /^[a-z][a-z0-9+.-]*:/i.test(raw) ? raw : `/${raw}`;
    const parsed = new URL(candidate, base);
    return ["http:", "https:"].includes(parsed.protocol) && parsed.hostname ? parsed.href : "";
  } catch (_) {}
  return "";
}

function hostURL(value) {
  const raw = String(value || "").trim();
  if (!raw) return "";
  try {
    if (/^https?:\/\//i.test(raw)) return new URL(raw).origin;
    const host = raw.replace(/^\/\//, "").split(/[/?#]/, 1)[0];
    if (!host) return "";
    const authority = host.includes(":") && !host.startsWith("[") && host.indexOf(":") !== host.lastIndexOf(":") ? "[" + host + "]" : host;
    return new URL("https://" + authority).origin;
  } catch (_) {
    return "";
  }
}

function sessionOrigin(row) {
  const host = hostURL(row.host);
  // 旧会话的主机字段可能不含协议、端口。入口 URL 与主机一致时以实际入口为准。
  try {
    const entry = new URL(row.entry_path);
    if (["https:", "http:"].includes(entry.protocol) && (!host || new URL(host).hostname === entry.hostname)) return entry.origin;
  } catch (_) {}
  return host;
}

function realtimeDetailRow(row, id, expanded, columnSpan, origin, showIP = false) {
  const fields = [
    ["本次访问开始", formatDateTime(row.started_at)], ["本次最近活动", formatDateTime(row.ended_at)],
    ["访问页数", `${number(row.page_views)} 页`], ["访问时长", realtimeDuration(row)],
    ["访客类型", visitorTypeName(row.visitor_type)],
    ["第一次来访时间", formatFullDateTime(row.first_seen_at) || "-"],
    ["上次浏览时间", formatFullDateTime(row.previous_seen_at) || "-"],
    ["本次为今日第", row.today_visit_number ? `${number(row.today_visit_number)} 次来访` : "-"],
  ];
  if (showIP) fields.push(["IP 地址", row.ip_display]);
  const detail = [
    ["地区 / 运营商", realtimeRegion(row)], ["客户端", deviceLabel(row.device)],
    ["操作系统", identificationLabel(row.os)], ["浏览器", identificationLabel(row.browser)],
    ["受访域名", origin], ["入口页", fullURL(row.entry_path, origin)], ["出口页", fullURL(row.exit_path, origin)],
    ["第一次来自", firstSourceLabel(row)], ["来路", sourceLabel(row)], ["搜索词", row.keyword],
    ["完整 UA", row.user_agent || "未记录", "realtime-user-agent"],
  ];
  const field = ([label, value, className = ""]) => `<div${className ? ` class="${className}"` : ""}><dt>${label}</dt><dd>${escapeHtml(value || "—")}</dd></div>`;
  return `<tr class="realtime-detail-row" id="${id}"${expanded ? "" : " hidden"}><td colspan="${columnSpan}"><div class="realtime-detail-expanded">
    <dl class="realtime-detail-summary">${fields.map(field).join("")}</dl><dl class="realtime-detail-fields">${detail.map(field).join("")}</dl>
  </div></td></tr>`;
}

function firstSourceLabel(row) {
  const referrer = fullURL(row.first_referrer || row.first_source_domain, row.first_source_domain);
  if (referrer) return referrer;
  return {
    direct: "直接访问",
    search: "搜索引擎",
    external: "外部链接",
    internal: "站内跳转",
  }[row.first_source_type] || "";
}

function toggleRealtimeDetail(row) {
  const selected = row.querySelector(".realtime-detail-toggle");
  const previous = row.parentElement.querySelector('.realtime-detail-toggle[aria-expanded="true"]');
  const expanded = previous !== selected;
  if (previous) setRealtimeDetailExpanded(previous, false);
  if (expanded) setRealtimeDetailExpanded(selected, true);
  state.realtimeDetailKey = expanded ? selected.dataset.rowKey : null;
}

function setRealtimeDetailExpanded(button, expanded) {
  button.setAttribute("aria-expanded", String(expanded));
  button.querySelector("span").textContent = expanded ? "收起" : "详情";
  document.getElementById(button.getAttribute("aria-controls")).hidden = !expanded;
}

function reportHeader(title, subtitle) {
  return `<header class="report-heading"><div><h1>${escapeHtml(title)}</h1><p>${escapeHtml(subtitle)}</p></div><div class="report-meta"><span>${escapeHtml(state.site.name)}</span><span>${escapeHtml(state.site.timezone)}</span><span>数据更新 <time data-report-updated>${payloadTime()}</time></span></div></header>`;
}

function filterBar(showVisitor = true, showDevice = false) {
  return `<section class="filter-bar">
    <div class="date-tabs" role="group" aria-label="日期范围">${[["today", "今天"], ["yesterday", "昨天"], ["7d", "近 7 天"], ["30d", "近 30 天"]].map(([key, label]) => `<button type="button" data-preset="${key}" aria-pressed="${state.preset === key}" class="${state.preset === key ? "active" : ""}">${label}</button>`).join("")}</div>
    ${showVisitor ? `<div class="visitor-tabs" role="group" aria-label="访客类型">${[["all", "全部访客"], ["new", "新访客"], ["old", "老访客"]].map(([key, label]) => `<button type="button" data-visitor="${key}" aria-pressed="${state.visitor === key}" class="${state.visitor === key ? "active" : ""}">${label}</button>`).join("")}</div>` : ""}
    ${showDevice ? visitsDeviceTabs() : ""}
    <form class="date-range" id="date-range-form"><label>开始日期<input id="range-start" type="date" value="${escapeAttr(state.range.start)}" required></label><span aria-hidden="true">至</span><label>结束日期<input id="range-end" type="date" value="${escapeAttr(state.range.end)}" required></label><button class="solid-button" type="submit">应用</button></form>
  </section>`;
}

function visitsDeviceTabs() {
  const selected = state.realtimeFilters.device || "all";
  const options = [["all", "全部客户端"], ["mobile", "手机"], ["tablet", "平板"], ["desktop", "计算机"]];
  return `<div class="visits-device-tabs" role="group" aria-label="按客户端类型筛选">${options.map(([value, label]) => `<button type="button" data-visits-device="${value}" aria-pressed="${selected === value}" class="${selected === value ? "active" : ""}">${label}</button>`).join("")}</div>`;
}

function ipReportFilter() {
  return `<form id="ip-report-filter" class="filter-bar ip-report-filter"><label>IP 地址<input id="ip-report-address" type="search" maxlength="45" value="${escapeAttr(state.realtimeFilters.ip || "")}" placeholder="示例：123.123.123.123"></label><button class="dark-button" type="submit">查询</button>${state.realtimeFilters.ip ? `<button class="outline-button" id="ip-report-clear" type="button">清除</button>` : ""}</form>`;
}

function compareControl() {
  const options = [["", "不对比"], ["previous", "上一周期"], ["last_week", "上周同期"]];
  return `<label class="trend-control"><span>对比周期</span><select data-compare-control="true" aria-label="对比周期">${options.map(([value, label]) => `<option value="${value}"${state.compare === value ? " selected" : ""}>${label}</option>`).join("")}</select></label>`;
}

function compareLabel(value) {
  return { previous: "上一周期", last_week: "上周同期" }[value] || "未启用对比";
}

function granularityLabel(value) {
  return { hour: "按小时", day: "按天", week: "按周", month: "每 30 天" }[value] || "自动";
}

function summaryStrip(summary, { source = false, sortable = true } = {}) {
  const metrics = source ? ["visits", "uv", "ip"] : ["ip", "uv", "pv", "visits"];
  return `<section class="summary-strip${metrics.length === 3 ? " three" : ""}">${metrics.map((metric) => summaryCell(metricLabel(metric), summary[metric], sortable ? metric : "")).join("")}</section>`;
}

function spiderSummaryStrip(summary, reason) {
  if (reason) return unavailableNote(reason, "蜘蛛统计");
  return `<section class="summary-strip spider-summary-strip">
    ${summaryCell("蜘蛛/爬虫种类", summary.crawler_types)}
    ${summaryCell("抓取次数", summary.crawl_count)}
    ${summaryCell("抓取页面数", summary.crawl_pages)}
    ${summaryCell("独立爬虫 IP", summary.crawler_ips)}
  </section>`;
}

function summaryCell(label, value, metric = "") {
  const body = `<span>${escapeHtml(label)}</span><strong>${number(value)}</strong><small>${escapeHtml(rangeLabel())}</small>`;
  if (!metric) return `<div class="summary-cell">${body}</div>`;
  const active = state.metric === metric;
  const action = ["overview", "trend"].includes(state.route) ? "切换图表指标" : "按此指标排序";
  return `<button class="summary-cell${active ? " active" : ""}" type="button" data-summary-metric="${metric}" aria-pressed="${active}" title="${action}">${body}</button>`;
}

function overviewTrendCard(payload) {
  const reason = payload.unavailable?.series;
  return `<section class="panel chart-card wide">${panelHeading("流量趋势", `${metricLabel(state.metric)} · ${rangeLabel()} · 可切换指标`)}<div class="panel-body">${reason ? unavailableNote(reason) : renderTrend(payload.series || [], state.metric)}</div></section>`;
}

function rankingCard(title, rows, dimension, metric = "pv", chart = false, reason) {
  if (reason) return `<section class="panel ranking-card ${chart ? "wide" : ""}">${panelHeading(title, "当前日期范围")}${unavailableNote(reason)}</section>`;
  if (!rows.length) return `<section class="panel ranking-card ${chart ? "wide" : ""}">${panelHeading(title, "当前日期范围")}<div class="table-empty-state"><strong>当前周期没有数据</strong><span>调整时间范围或等待新的访问后再查看。</span></div></section>`;
  const labelOf = (row) => {
    if (dimension === "page") return row.label && row.label !== row.key ? row.label : fullURL(row.key || row.label) || "未记录标题";
    const label = row.label || row.key || "未知";
    return dimension === "device" ? deviceLabel(label) : label;
  };
  const shown = rows.slice(0, 10);
  return `<section class="panel ranking-card ${chart ? "wide" : ""}">
    ${panelHeading(title, `按${metricLabel(metric)}降序`)}
    <div class="panel-body">${chart ? rankBars(shown, metric, dimension) : ""}<div class="table-scroll"><table class="rank-table"><thead><tr><th scope="col">${dimensionLabel(dimension)}</th><th scope="col">${metricLabel(metric)}</th><th scope="col">${metric === "pv" ? "PV" : "访问次数"}占比</th></tr></thead><tbody>
      ${shown.map((row, index) => {
        const label = labelOf(row);
        const url = dimension === "page" ? fullURL(row.key) : "";
        return `<tr><td title="${escapeAttr(url ? `${label} · ${url}` : label)}"><span class="rank-index">${index + 1}</span>${escapeHtml(label)}${url && url !== label ? `<small class="rank-url" title="${escapeAttr(url)}">${escapeHtml(url)}</small>` : ""}</td><td>${number(row[metric])}</td><td>${percent(row.share)}</td></tr>`;
      }).join("")}
    </tbody></table></div></div>
  </section>`;
}

function reportTable(rows, report, payload = state.payload) {
  if (!rows.length && report !== "domain" && isPaginatedReport(report) && (state.page > 1 || state.visitsCursor || payload?.next_cursor)) return emptyPageNotice(Boolean(payload?.next_cursor));
  if (report === "recent_search") return recentSearchTable(rows);
  if (report === "source_rise") return sourceRiseTable(rows);
  if (report === "loyalty" || report === "activity") return visitorBucketTable(rows, report);
  if (report === "domain") return domainTreeTable(rows, payload);
  const columns = tableSpec(report);
  if (!rows.length) {
    const presentation = REPORT_PRESENTATION[state.route] || {};
    return `<div class="table-empty-state"><strong>${escapeHtml(presentation.empty || "当前筛选没有数据")}</strong><span>可以调整时间范围、访客类型或筛选条件后再试。</span></div>`;
  }
  return `<div class="table-scroll" tabindex="0" role="region" aria-label="${escapeAttr(ROUTES[state.route].label)}明细"><table class="data-table report-table ${report === "ip" ? "ip-report-table" : ""}"><thead><tr>${columns.map((column) => `<th scope="col">${escapeHtml(column.label)}</th>`).join("")}</tr></thead><tbody>
    ${rows.map((row, index) => `<tr>${columns.map((column) => tableCell(row, column, index + (isPaginatedReport(report) ? (state.page - 1) * REPORT_PAGE_SIZE : 0))).join("")}</tr>`).join("")}
  </tbody></table></div>`;
}

function domainHostname(value) {
  const origin = hostURL(value) || fullURL(value);
  try {
    return new URL(origin).hostname.toLowerCase().replace(/^\[|\]$/g, "").replace(/\.$/, "");
  } catch (_) {
    return "";
  }
}

function domainParentHost(host, root) {
  if (!host || !root || host === root || !host.endsWith(`.${root}`)) return "";
  const prefix = host.slice(0, -(root.length + 1));
  const parts = prefix.split(".").filter(Boolean);
  if (parts.length <= 1) return root;
  return `${parts.slice(1).join(".")}.${root}`;
}

function domainTreeTable(rows, payload = {}) {
  let roots = Array.isArray(payload.domain_roots) ? payload.domain_roots : [];
  const selected = String(payload.domain_root || "").toLowerCase();
  const outsidePage = selected && payload.domain_root_summary && !roots.some(root => root.key === selected);
  if (outsidePage) roots = [...roots, {...payload.domain_root_summary, key: selected, label: selected, domains: payload.total}];
  if (!roots.length) {
    const presentation = REPORT_PRESENTATION.domains || {};
    if (payload.domain_roots_total > 0) return '<div class="table-empty-state"><strong>此页没有顶级域名</strong><span>请返回上一页查看当前排名。</span></div>';
    return `<div class="table-empty-state"><strong>${escapeHtml(presentation.empty || "当前周期没有受访域名数据")}</strong><span>可以调整日期范围后再试。</span></div>`;
  }
  const rootNodes = roots.map((root) => {
    const expanded = root.key === selected;
    const summary = {
      key: hostURL(root.key), label: root.label || root.key, dimension: "host",
      pv: Number(root.pv || 0), uv: Number(root.uv || 0), ip: Number(root.ip || 0),
      visits: Number(root.visits || 0), share: Number(root.share || 0), accuracy: root.accuracy,
      uv_accuracy: root.uv_accuracy, ip_accuracy: root.ip_accuracy,
    };
    const node = buildDomainTree(root.key, expanded ? rows : [], summary, root.domains);
    if (node) {
      node.expanded = expanded;
      node.outsidePage = expanded && outsidePage;
      node.domainCount = Number(root.domains || 0);
      if (expanded) node.origin = payload.domain_root_self?.key || node.children.find(child => child.self)?.row.key;
    }
    return node;
  }).filter(Boolean);
  const columns = tableSpec("domain").filter((column) => column.key !== "rank");
  const rowHTML = (node) => `<tr class="domain-tree-row${node.isRoot ? " domain-tree-root-row" : !node.row ? " domain-tree-group-row" : ""}" ${node.self ? "data-domain-self" : "data-domain-node"}="${escapeAttr(node.host)}">
    ${columns.map((column) => column.key === "label" ? domainTreeLabelCell(node) : domainTreeMetricCell(node, column)).join("")}
  </tr>`;
  return `<div class="table-scroll domain-tree-scroll" tabindex="0" role="region" aria-label="受访域名树">
    <table class="data-table report-table domain-tree-table"><thead><tr>${columns.map((column) => `<th scope="col">${escapeHtml(column.label)}</th>`).join("")}</tr></thead>
      ${rootNodes.map((root) => {
        if (!root.expanded) return `<tbody>${rowHTML(root)}</tbody>`;
        const children = [];
        appendVisibleDomainChildren(root, children);
        const pager = reportPagination(rows.length, ROUTES.domains, payload.total, root.host);
        return `<tbody>${rowHTML(root)}${pager ? `<tr class="domain-child-pagination-row"><td colspan="${columns.length}">${pager}</td></tr>` : ""}
          ${children.length ? children.map(rowHTML).join("") : `<tr class="domain-child-empty-row"><td colspan="${columns.length}">此页没有子域名记录</td></tr>`}</tbody>`;
      }).join("")}
    </table>
  </div>`;
}

function buildDomainTree(root, rows, rootSummary = null, domainCount = 0) {
  const rootHost = root || domainHostname(rows[0]?.key);
  const nodes = new Map();
  const ensureNode = (host) => {
    if (!host) return null;
    if (nodes.has(host)) return nodes.get(host);
    const node = {host, label: host, depth: 0, children: [], row: null, parent: null};
    nodes.set(host, node);
    return node;
  };
  const rootNode = ensureNode(rootHost);
  if (!rootNode) return null;
  rootNode.isRoot = true;
  rootNode.row = rootSummary || null;
  rootNode.domainCount = domainCount;
  for (const row of rows) {
    const host = domainHostname(row.key);
    if (!host || (host !== rootHost && !host.endsWith(`.${rootHost}`))) continue;
    if (host === rootHost) {
      rootNode.children.push({host, row, self: true, children: []});
      continue;
    }
    let node = ensureNode(host);
    node.row = row;
    // 一页可能只包含深层主机，须一直补齐到主域名才能把这条记录挂入树中。
    while (node !== rootNode && !node.parent) {
      const parent = ensureNode(domainParentHost(node.host, rootHost));
      node.parent = parent;
      parent.children.push(node);
      node = parent;
    }
  }
  const finalize = (node, depth) => {
    node.depth = depth;
    node.label = node.self ? "主域名自身" : node.host === rootHost ? node.host : node.host.slice(0, -(rootHost.length + 1));
    for (const child of node.children) finalize(child, depth + 1);
    node.children.sort((left, right) => right.sortScore - left.sortScore || left.host.localeCompare(right.host));
    node.sortScore = node.row ? Number(node.row[state.metric] ?? 0) : (node.children[0]?.sortScore ?? 0);
  };
  finalize(rootNode, 0);
  return rootNode;
}

function appendVisibleDomainChildren(node, visible) {
  for (const child of node.children) {
    visible.push(child);
    if (!state.collapsedDomainNodes.has(child.host)) appendVisibleDomainChildren(child, visible);
  }
}

function domainTreeLabelCell(node) {
  const expanded = node.isRoot ? Boolean(node.expanded) : !state.collapsedDomainNodes.has(node.host);
  const hasChildren = node.children.length > 0;
  const fullOrigin = node.isRoot ? (node.origin ? hostURL(node.origin) : "") : node.row ? hostURL(node.row.key) : "";
  const estimated = ["uv", "ip"].filter(key => (node.row?.[key + "_accuracy"] || node.row?.accuracy) === "estimated");
  const precision = estimated.length ? estimated.join("、").toUpperCase() + " 为估算值" : node.row?.accuracy === "exact" ? "精确去重" : "";
  const action = node.isRoot
    ? `<button class="domain-tree-toggle" type="button" data-domain-root-toggle="${escapeAttr(node.host)}" aria-expanded="${expanded}" aria-label="${expanded ? "收起" : "展开"} ${escapeAttr(node.host)}"><span aria-hidden="true">${expanded ? "⌄" : "›"}</span></button>`
    : hasChildren
      ? `<button class="domain-tree-toggle" type="button" data-domain-toggle="${escapeAttr(node.host)}" aria-expanded="${expanded}" aria-label="${expanded ? "收起" : "展开"} ${escapeAttr(node.host)}"><span aria-hidden="true">${expanded ? "⌄" : "›"}</span></button>`
      : `<span class="domain-tree-toggle-spacer" aria-hidden="true"></span>`;
  return `<td class="label-cell domain-tree-cell" role="treeitem" aria-level="${node.depth + 1}"${hasChildren || node.isRoot ? ` aria-expanded="${expanded}"` : ""}>
    <div class="domain-tree-node" style="--domain-depth:${node.depth}">
      ${action}
      <span class="domain-tree-copy">
        <strong>${escapeHtml(node.label || node.host)}</strong>
        ${fullOrigin ? `<a href="${escapeAttr(fullOrigin)}" target="_blank" rel="noopener noreferrer" title="${escapeAttr(fullOrigin)}">${escapeHtml(fullOrigin)}</a>` : ""}
        ${node.isRoot ? `<small>顶级域名汇总 · ${number(node.domainCount)} 个域名${precision ? " · " + precision : ""}${node.outsidePage ? " · 已展开，不在本页排名" : ""}</small>` : hasChildren ? `<small>本页 ${number(node.children.length)} 个直接子域名</small>` : ""}
      </span>
    </div>
  </td>`;
}

function domainTreeMetricCell(node, column) {
  const label = escapeAttr(column.label);
  if (!node.row) return `<td class="domain-tree-metric-empty" data-label="${label}">—</td>`;
  if (column.key === "share") return `<td data-label="${label}">${percent(node.row.share)}</td>`;
  if (["uv", "ip"].includes(column.key) && (node.row[column.key + "_accuracy"] || node.row.accuracy) === "estimated") {
    return `<td data-label="${label}">约 ${number(node.row[column.key])}</td>`;
  }
  return `<td data-label="${label}">${number(node.row[column.key])}</td>`;
}

function visitorBucketTable(rows, report) {
  if (!rows.length) {
    return `<div class="table-empty-state"><strong>当前周期没有${report === "activity" ? "活跃度" : "忠诚度"}数据</strong><span>调整日期范围或访客类型后再查看。</span></div>`;
  }
  const activity = report === "activity";
  return `<div class="table-scroll"><table class="data-table report-table visitor-bucket-table"><thead><tr><th scope="col">访客分桶</th><th scope="col">访客数（UV）</th><th scope="col">${activity ? "累计活跃天数" : "访问次数"}</th><th scope="col">访客占比</th></tr></thead><tbody>
    ${rows.map((row) => `<tr><td class="label-cell">${escapeHtml(row.label)}</td><td>${number(row.uv)}</td><td>${number(activity ? row.active_days : row.visits)}</td><td>${percent(row.share)}</td></tr>`).join("")}
  </tbody></table></div>`;
}

function recentSearchTable(rows) {
  if (!rows.length) {
    return '<div class="table-empty-state"><strong>当前周期没有最近搜索记录</strong><span>只有来源 URL 中存在可识别搜索词的访问才会显示。</span></div>';
  }
  return `<div class="table-scroll" tabindex="0" role="region" aria-label="最近搜索记录"><table class="data-table report-table recent-search-table"><thead><tr><th scope="col">本页序号</th><th scope="col">搜索时间</th><th scope="col">搜索词</th><th scope="col">搜索引擎</th><th scope="col">入口页</th><th scope="col">来路</th></tr></thead><tbody>
    ${rows.map((row, index) => {
      const entry = fullURL(row.entry_path);
      const referrer = fullURL(row.referrer || row.source_domain, row.source_domain);
      return `<tr><td class="rank-cell">${index + 1}</td><td>${escapeHtml(formatDateTime(row.started_at) || "—")}</td><td class="label-cell">${escapeHtml(row.keyword || row.label || "—")}</td><td>${escapeHtml(row.search_engine || "未知")}</td>${urlCell(entry)}${urlCell(referrer)}</tr>`;
    }).join("")}
  </tbody></table></div>`;
}

function sourceRiseTable(rows) {
  if (!rows.length) {
    return '<div class="table-empty-state"><strong>当前周期没有可比较的来源变化</strong><span>来源至少累计 5 次访问或对应指标后才会进入升降榜。</span></div>';
  }
  const metric = ["uv", "ip"].includes(state.metric) ? state.metric : "visits";
  const compareKey = { visits: "compare_visits", uv: "compare_uv", ip: "compare_ip" }[metric];
  return `<div class="table-scroll" tabindex="0" role="region" aria-label="来源升降榜"><table class="data-table report-table source-rise-table"><thead><tr><th scope="col">#</th><th scope="col">来路域名</th><th scope="col">当前 ${escapeHtml(metricLabel(metric))}</th><th scope="col">基准周期</th><th scope="col">变化率</th><th scope="col">访客数（UV）</th><th scope="col">独立 IP</th></tr></thead><tbody>
    ${rows.map((row, index) => {
      const current = Number(row[metric] || 0);
      const previous = Number(row[compareKey] || 0);
      const change = current > previous ? "metric-up" : current < previous ? "metric-down" : "";
      return `<tr><td class="rank-cell">${number(row.rank || (state.page - 1) * REPORT_PAGE_SIZE + index + 1)}</td><td class="label-cell" title="${escapeAttr(row.label || row.key || "")}">${escapeHtml(row.label || row.key || "未知")}</td><td>${number(current)}</td><td>${number(previous)}</td><td class="${change}">${comparisonRate(current, previous)}</td><td>${number(row.uv)}</td><td>${number(row.ip)}</td></tr>`;
    }).join("")}
  </tbody></table></div>`;
}

function urlCell(value) {
  if (!value) return '<td class="path-cell url-cell">—</td>';
  return `<td class="path-cell url-cell" title="${escapeAttr(value)}"><a href="${escapeAttr(value)}" target="_blank" rel="noopener noreferrer">${escapeHtml(value)}</a></td>`;
}

function reportVisual(payload, route) {
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  if (!rows.length) return "";
  if (state.route === "hotspot") return `<div class="report-distribution-visual page-heat-visual">${rankBars(rows, state.metric, "page")}</div>`;
  if (state.route === "source-overview") return `<div class="report-distribution-visual">${rankBars(rows, "visits", "source")}</div>`;
  if (route.report === "spider") return `<div class="report-distribution-visual spider-distribution-visual">${rankBars(rows, "crawl_count", "spider")}</div>`;
  if (route.report === "loyalty" || route.report === "activity") {
    return `<div class="visitor-composition chart-hover-root">${rows.map((row) => {
      const tooltipRows = [
        { label: "访客数（UV）", value: number(row.uv), tone: "primary" },
        { label: "访客占比", value: percent(row.share) },
        { label: route.report === "activity" ? "累计活跃天数" : "访问次数", value: number(route.report === "activity" ? row.active_days : row.visits) },
      ];
      return `<div class="visitor-composition-row" ${chartItemAttributes(row.label, tooltipRows)}><span>${escapeHtml(row.label)}</span><div class="bar-track"><i style="width:${Math.min(100, Math.max(0, Number(row.share || 0) * 100)).toFixed(1)}%"></i></div><b>${percent(row.share)}</b><strong>${number(row.uv)}</strong></div>`;
    }).join("")}${chartTooltipMarkup("visitor-bucket-tooltip")}</div>`;
  }
  if (["engine", "external", "internal", "keyword"].includes(route.report)) {
    return `<div class="report-distribution-visual">${rankBars(rows, "visits", route.report)}</div>`;
  }
  if (["browser", "device", "os", "region", "isp", "language", "resolution"].includes(route.report)) {
    return `<div class="report-distribution-visual">${rankBars(rows, state.metric, route.report)}</div>`;
  }
  if (route.report === "visitor") {
    if (!rows.some((row) => row.uv > 0)) return "";
    return `<div class="visitor-composition chart-hover-root">${rows.map((row) => {
      const label = row.label || row.key || "未知";
      const tooltipRows = [
        { label: "访客数（UV）", value: number(row.uv), tone: "primary" },
        { label: "占已分类访客", value: percent(row.share) },
      ];
      return `<div class="visitor-composition-row" ${chartItemAttributes(label, tooltipRows)}><span>${escapeHtml(label)}</span><div class="bar-track"><i class="${row.key === "new" ? "new" : "returning"}" style="width:${Math.min(100, Math.max(0, Number(row.share || 0) * 100)).toFixed(1)}%"></i></div><b>${percent(row.share)}</b><strong>${number(row.uv)}</strong></div>`;
    }).join("")}${chartTooltipMarkup("visitor-chart-tooltip")}</div>`;
  }
  return "";
}

function rankBars(rows, metric, dimension = "") {
  const shown = rows.slice(0, 8);
  const max = Math.max(1, ...shown.map((row) => Number(row[metric] || 0)));
  return `<div class="chart-metric-note">${escapeHtml(metricLabel(metric))} · 当前页前 ${number(shown.length)} 项</div><div class="horizontal-bars chart-hover-root">${shown.map((row) => {
    const value = Number(row[metric] || 0);
    const rawLabel = row.label || row.key || "未知";
    const label = dimension === "device" ? deviceLabel(rawLabel) : rawLabel;
    const tooltipRows = reportChartTooltipRows(row, metric, dimension);
    const tooltipLabel = dimension === "page" && row.key ? fullURL(row.key) : "";
    if (tooltipLabel) tooltipRows.push({ label: "完整 URL", value: tooltipLabel });
    return `<div ${chartItemAttributes(label, tooltipRows)}><span title="${escapeAttr(label)}">${escapeHtml(label)}</span><span class="bar-track"><i style="width:${(Math.max(0, value) / max * 100).toFixed(1)}%"></i></span><b class="bar-value">${number(value)}</b></div>`;
  }).join("")}${chartTooltipMarkup(`rank-chart-tooltip-${dimension || "ranking"}`)}</div>`;
}

function reportChartTooltipRows(row, metric, dimension) {
  const sourceDimension = ["source", "source_type", "engine", "search_engine", "external", "internal", "keyword", "recent_search", "source_rise", "source_domain", "source_path", "search_keyword"].includes(dimension);
  if (metric === "crawl_count") {
    return ["crawl_count", "crawl_pages", "crawler_ips"].map((field) => ({
      label: metricLabel(field),
      value: number(row[field]),
      tone: field === metric ? "primary" : "",
    })).concat(row.share === undefined || row.share === null ? [] : [{ label: "抓取占比", value: percent(row.share) }]);
  }
  const fields = metric === "visits" ? ["visits", "uv", "ip"] : ["pv", "uv", "ip", "visits"];
  return fields.filter((field) => !(sourceDimension && field === "pv")).map((field) => ({
    label: metricLabel(field),
    value: number(row[field]),
    tone: field === metric ? "primary" : "",
  })).concat(row.share === undefined || row.share === null ? [] : [{ label: `${metricLabel(metric)}占比`, value: percent(row.share) }]);
}

function chartItemAttributes(label, rows) {
  const tooltip = { title: label, rows };
  const accessibleLabel = [label, ...rows.map((row) => `${row.label} ${row.value}`)].join("，");
  return `data-chart-item="true" data-chart-tooltip="${escapeAttr(JSON.stringify(tooltip))}" tabindex="0" role="img" aria-label="${escapeAttr(accessibleLabel)}"`;
}

function visitorTable(payload) {
  const rows = payload.rows || [];
  const total = rows.reduce((sum, row) => sum + Number(row.uv || 0), 0);
  if (!total) return `<div class="table-empty-state"><strong>当前周期没有访客分类数据</strong><span>调整日期范围后再查看。</span></div>`;
  return `<div class="table-scroll"><table class="data-table visitor-report-table"><thead><tr><th scope="col">访客类型</th><th scope="col">访客数（UV）</th><th scope="col">占已分类访客</th></tr></thead><tbody><tr><td>已分类访客</td><td>${number(total)}</td><td>100.00%</td></tr>${rows.map((row) => `<tr><td>${escapeHtml(row.label)}</td><td>${number(row.uv)}</td><td>${percent(row.share)}</td></tr>`).join("")}</tbody></table></div>`;
}

// 逐日列出可核实人数，替代只能看一天的日期下拉。未分类日的零值不可证明，显示“—”。
function visitorDaysTable(days) {
  const count = (value, partial) => partial && Number(value || 0) === 0 ? "—" : number(value);
  const rows = days.map((day) => {
    const partial = day.state === "partial" || Number(day.unclassified_visitors || 0) > 0;
    const label = escapeHtml(localDateKey(new Date(day.start)));
    return `<tr><td>${label}</td><td>${count(day.new_visitors, partial)}</td><td>${count(day.old_visitors, partial)}</td><td>${number(day.unclassified_visitors || 0)}</td></tr>`;
  }).join("");
  return `<div class="table-scroll"><table class="data-table visitor-report-table"><caption class="sr-only">各统计日可核实的新老访客人数</caption><thead><tr><th scope="col">统计日期</th><th scope="col">新访客</th><th scope="col">老访客</th><th scope="col">未分类访客</th></tr></thead><tbody>${rows}</tbody></table></div>`;
}

function visitorCoverageDetail(payload) {
  const reason = payload.unavailable.rows;
  if (reason !== "detail_coverage_unavailable") return unavailableNote(reason, "访客分类");
  const days = (Array.isArray(payload.visitor_days) ? payload.visitor_days : [])
    .filter((day) => day && Number.isFinite(Date.parse(day.start)) && [day.new_visitors, day.old_visitors].every((n) => Number.isSafeInteger(n) && n >= 0))
    .map((day) => {
      const unclassified = day.unclassified_visitors == null ? 0 : Number(day.unclassified_visitors);
      return {
        ...day,
        unclassified_visitors: Number.isSafeInteger(unclassified) && unclassified >= 0 ? unclassified : null,
        state: day.state === "partial" || unclassified > 0 ? "partial" : "complete",
      };
    })
    .filter((day) => day.unclassified_visitors !== null)
    .sort((a, b) => Date.parse(b.start) - Date.parse(a.start));
  if (!days.length) return '<p class="metric-data-note" role="status">缺少完整的首次来访记录，无法核实整个周期的新老访客人数。请确认网站已使用最新统计代码。</p>';
  const partial = days.some((day) => day.state === "partial");
  const note = partial
    ? '<p class="metric-data-note" role="status">首次来访记录覆盖不完整。下面展示已识别的新访客、老访客和未分类人数；未分类通常来自旧统计代码或已过期的首次记录。</p>'
    : '<p class="metric-data-note" role="status">缺少完整的首次来访记录，无法核实整个周期的新老访客人数。</p>';
  return `${note}<div class="panel-title"><h3>可核实的单日人数</h3></div>${visitorDaysTable(days)}<p class="report-scope-note">按各日期的零点区分新老访客。未分类人数单独展示，不同日期的人数不能相加作为周期人数。</p>`;
}

function tableSpec(report) {
  if (report === "page") return [{ key: "rank", label: "#" }, { key: "label", label: "页面标题" }, { key: "path", label: "完整 URL" }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }, { key: "share", label: `${metricLabel(state.metric)}占比` }];
  if (report === "landing") return [{ key: "rank", label: "#" }, { key: "path", label: "入口页完整 URL" }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }];
  if (report === "ip") return [{ key: "rank", label: "#" }, { key: "label", label: "IP 地址" }, { key: "country", label: "国家/地区" }, { key: "province", label: "省/州/邦" }, { key: "isp", label: "运营商" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }];
  if (report === "spider") return [{ key: "rank", label: "#" }, { key: "label", label: "蜘蛛/爬虫" }, { key: "crawl_count", label: "抓取次数" }, { key: "share", label: "抓取占比", percent: true }, { key: "crawl_pages", label: "抓取页面数" }, { key: "crawler_ips", label: "独立爬虫 IP" }, { key: "started_at", label: "首次抓取" }, { key: "ended_at", label: "最近抓取" }];
  if (report === "source") return [{ key: "rank", label: "#" }, { key: "label", label: "来源分类" }, { key: "visits", label: "访问次数" }, { key: "uv", label: "访客数（UV）" }, { key: "ip", label: "独立 IP" }, { key: "share", label: "访问次数占比", percent: true }];
  if (["engine", "external", "internal", "keyword"].includes(report)) {
    return [{ key: "rank", label: "#" }, { key: "label", label: dimensionLabel(report) }, { key: "visits", label: "访问次数" }, { key: "uv", label: "访客数（UV）" }, { key: "ip", label: "独立 IP" }, { key: "share", label: "访问次数占比", percent: true }];
  }
  if (report === "domain") {
    const columns = [{ key: "rank", label: "#" }, { key: "label", label: "受访域名" }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }];
    if (state.metric === "pv") columns.push({ key: "share", label: "PV 占比", percent: true });
    return columns;
  }
  const base = [{ key: "rank", label: "#" }, { key: "label", label: dimensionLabel(report) }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }];
  if (state.metric === "pv" && ["browser", "device", "os", "region", "isp", "language", "resolution"].includes(report)) base.push({ key: "share", label: "PV 占比", percent: true });
  return base;
}

function tableCell(row, column, index) {
  if (column.key === "rank") return `<td class="rank-cell">${index + 1}</td>`;
  if (column.key === "started_at" || column.key === "ended_at") return `<td>${escapeHtml(formatDateTime(row[column.key]) || "—")}</td>`;
  if (["crawl_count", "crawl_pages", "crawler_ips"].includes(column.key)) return `<td>${number(row[column.key])}</td>`;
  if (["country", "province", "isp"].includes(column.key)) return `<td class="label-cell">${escapeHtml(row[column.key] || "—")}</td>`;
  if (column.key === "label") {
    const rawLabel = state.route === "pages" && (!row.label || row.label === row.key) ? "未记录标题" : row.label || row.key || "未知";
    const label = row.dimension === "device" ? deviceLabel(rawLabel) : row.dimension === "host" ? hostURL(rawLabel) : rawLabel;
    const hint = ["engine", "external", "internal", "domain", "referrer", "referrer-path"].includes(state.route) || ["host", "source_domain", "source_path"].includes(row.dimension) ? (row.dimension === "host" ? hostURL(row.key) : fullURL(row.key)) : row.key || label;
    return `<td class="label-cell" title="${escapeAttr(hint)}">${escapeHtml(label)}</td>`;
  }
  if (column.key === "path") return `<td class="label-cell path-cell url-cell" title="${escapeAttr(fullURL(row.key))}">${escapeHtml(fullURL(row.key) || "—")}</td>`;
  if (column.key === "share") return `<td>${percent(row.share)}</td>`;
  return `<td>${number(row[column.key])}</td>`;
}

function trendBaseline(point, metric) {
  if (!point || point.compare_coverage?.accuracy === "unavailable") return null;
  // Go 省略数值为零的对比字段；只有对应时段确有覆盖时才能补零。
  return point[`compare_${metric}`] ?? (point.compare_coverage ? 0 : null);
}

function renderTrend(series, metric, showComparison = false) {
  const tabs = `<div class="chart-tabs" role="group" aria-label="趋势指标">${["ip", "uv", "pv", "visits"].map((value) => `<button type="button" data-chart-metric="${value}" aria-pressed="${metric === value}" class="${metric === value ? "active" : ""}">${metricLabel(value)}</button>`).join("")}</div>`;
  const points = Array.isArray(series) ? series.filter(Boolean) : [];
  if (!points.length) return `${tabs}<div class="empty-chart">这个周期还没有趋势数据</div>`;
  const key = metric;
  const comparisons = points.map(point => showComparison ? trendBaseline(point, key) : null);
  const width = 900, height = 220, pad = { left: 48, right: 18, top: 16, bottom: 34 };
  const rawMax = Math.max(...points.map(point => Number(point[key] || 0)), ...comparisons.filter(value => value !== null));
  const max = rawMax > 0 ? rawMax * 1.12 : 1;
  const scale = chartScale(max);
  const starts = points.map(p => Date.parse(p.start));
  const validTimes = starts.every((at, i) => Number.isFinite(at) && (!i || at > starts[i - 1]));
  const x = (i) => pad.left + (points.length === 1 ? .5 : validTimes ? (starts[i] - starts[0]) / (starts.at(-1) - starts[0]) : i / (points.length - 1)) * (width - pad.left - pad.right);
  const gapBefore = points.map((_, i) => i > 0 && validTimes && starts[i] > Date.parse(points[i - 1].end));
  const plotHeight = height - pad.top - pad.bottom;
  const y = (value) => pad.top + plotHeight - Number(value || 0) / scale.max * plotHeight;
  const hoverPoints = points.map((point, index) => [
    point.start, point.end, Number(point[key] || 0), comparisons[index], x(index), y(point[key]),
    comparisons[index] === null ? null : y(comparisons[index]),
  ]);
  const baseline = pad.top + plotHeight;
  const strokes = (values, compare) => {
    const line = [], area = [], markers = [];
    let first = 0;
    values.forEach((value, i) => {
      if (value == null) return;
      const start = values[i - 1] == null || gapBefore[i];
      if (start) first = i;
      const segment = `${start ? "M" : "L"}${x(i).toFixed(1)},${y(value).toFixed(1)}`;
      line.push(segment);
      if (!compare) area.push(segment);
      if (values[i + 1] == null || gapBefore[i + 1]) {
        if (!compare) area.push(`L${x(i).toFixed(1)},${baseline} L${x(first).toFixed(1)},${baseline} Z`);
        if (i === first || i === values.length - 1) markers.push(`<circle class="chart-last-point${compare ? " compare" : ""}" cx="${x(i)}" cy="${y(value)}" r="3.2"/>`);
      }
    });
    return {line: line.join(" "), area: area.join(" "), markers: markers.join("")};
  };
  const current = strokes(points.map(p => p[key] ?? 0), false);
  const comparison = strokes(comparisons, true);
  const legend = `<span><i class="legend-current"></i>当前周期 · ${escapeHtml(metricLabel(metric))}</span>${showComparison ? `<span><i class="legend-previous"></i>${escapeHtml(compareLabel(state.compare))}</span>` : ""}`;
  const last = points[points.length - 1];
  const previous = comparisons[points.length - 1];
  const summary = `<div class="chart-point-summary"><span>最新 ${escapeHtml(trendBucketLabel(last.start, last.end))}</span><strong>${number(last[key])}</strong>${showComparison ? `<small>基准 ${number(previous)}</small>` : ""}</div>`;
  let lastLabelX = -Infinity;
  const labelGap = (width - pad.left - pad.right) / 7;
  const labels = points.map((point, index) => {
    const first = index === 0;
    const end = index === points.length - 1;
    if (!first && !end && (x(index) - lastLabelX < labelGap || x(points.length - 1) - x(index) < labelGap)) return "";
    lastLabelX = x(index);
    const anchor = points.length === 1 ? "middle" : first ? "start" : end ? "end" : "middle";
    return `<text class="x-label${first || end ? " chart-edge-label" : ""}" x="${x(index)}" y="${height - 10}" text-anchor="${anchor}">${escapeHtml(trendBucketLabel(point.start, point.end))}</text>`;
  }).join("");
  return `<div class="trend-chart chart-hover-root"><div class="trend-chart-head">${tabs}<div class="chart-legend">${legend}</div></div>${summary}
    <svg viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" role="img" tabindex="0" aria-label="${escapeAttr(metricLabel(metric))}趋势，聚焦后使用左右方向键查看各时间点数据" data-chart-mode="trend" data-chart-compare="${showComparison ? escapeAttr(state.compare) : ""}" data-chart-points="${escapeAttr(JSON.stringify(hoverPoints))}" data-plot-left="${pad.left}" data-plot-right="${width - pad.right}" data-plot-top="${pad.top}" data-plot-bottom="${baseline}">
      <g class="chart-grid">${scale.ticks.map((tick) => `<line x1="${pad.left}" x2="${width - pad.right}" y1="${y(tick)}" y2="${y(tick)}"/>`).join("")}</g>
      <g class="chart-axis">${scale.ticks.map((tick) => `<text x="${pad.left - 8}" y="${y(tick) + 4}" text-anchor="end">${chartNumber(tick)}</text>`).join("")}</g>
      <path class="chart-area" d="${current.area}"/>
      ${comparison.line ? `<path class="chart-line compare" d="${comparison.line}"/>${comparison.markers}` : ""}
      <path class="chart-line" d="${current.line}"/>${current.markers}
      ${labels}
      ${chartHoverIndicator(pad.top, baseline)}
    </svg>${chartTooltipMarkup("trend-chart-tooltip")}</div>`;
}

function chartNumber(value) {
  if (value >= 1e8) return `${number(value / 1e8)}亿`;
  if (value >= 1e4) return `${(value / 1e4).toFixed(1).replace(/\.0$/, "")}万`;
  return number(value);
}

function chartScale(value) {
  const target = Math.max(1, Number(value || 1));
  const magnitude = 10 ** Math.max(0, Math.floor(Math.log10(target)) - 1);
  const step = Math.ceil(target / 4 / magnitude) * magnitude;
  return { max: step * 4, ticks: [0, step, step * 2, step * 3, step * 4] };
}

function trendComparisonSummary(summary, metric) {
  const valueKey = metric;
  const current = Number(summary[valueKey] || 0);
  const previous = trendBaseline(summary, valueKey);
  const comparable = state.compare && previous !== null;
  const delta = comparable ? current - previous : 0;
  const trendClass = delta > 0 ? "up" : delta < 0 ? "down" : "flat";
  return `<div class="trend-comparison-summary">
    <div><span>当前周期</span><strong>${number(current)}</strong></div>
    <div><span>基准周期</span><strong>${state.compare ? number(previous) : "未启用"}</strong></div>
    <div><span>差值</span><strong class="${trendClass}">${comparable ? `${delta > 0 ? "+" : ""}${number(delta)}` : "—"}</strong></div>
    <div><span>变化率</span><strong class="${trendClass}">${comparable ? comparisonRate(current, previous) : "—"}</strong></div>
  </div>`;
}

function comparisonRate(current, previous) {
  if (!previous) return current > 0 ? "新增" : "—";
  const change = (current - previous) / previous * 100;
  return `${change > 0 ? "+" : ""}${change.toFixed(2)}%`;
}

function trendDetailTable(rows, series, showComparison = state.compare !== "", granularity = trendGranularity()) {
  if (!rows.length) return `<div class="table-empty-state"><strong>当前周期没有趋势数据</strong><span>调整日期范围或时间粒度后再试。</span></div>`;
  const multiDayHours = state.range.start !== state.range.end && granularity === "hour";
  const labels = rows.map((row, index) => {
    const point = series[index];
    return escapeHtml(multiDayHours && point ? trendBucketLabel(point.start, point.end) : row.label);
  });
  const change = (row, index, tag) => {
    if (!showComparison) return "";
    const current = Number(row[state.metric] || 0);
    const previous = trendBaseline(series[index], state.metric);
    if (previous === null) return `<${tag}>无可比数据</${tag}>`;
    return `<${tag} class="${current > previous ? "metric-up" : current < previous ? "metric-down" : ""}">${comparisonRate(current, previous)}</${tag}>`;
  };
  return `<div class="trend-detail-desktop table-scroll"><table class="data-table trend-detail-table"><thead><tr><th>时间</th><th>独立 IP</th><th>访客数（UV）</th><th>浏览量（PV）</th><th>访问次数</th>${showComparison ? `<th>${escapeHtml(metricLabel(state.metric))}变化</th>` : ""}</tr></thead><tbody>
    ${rows.map((row, index) => `<tr><td class="label-cell">${labels[index]}</td><td>${number(row.ip)}</td><td>${number(row.uv)}</td><td>${number(row.pv)}</td><td>${number(row.visits)}</td>${change(row, index, "td")}</tr>`).join("")}
  </tbody></table></div>
  <div class="trend-detail-mobile">${rows.map((row, index) => `<article class="trend-mobile-row"><header><strong>${labels[index]}</strong>${change(row, index, "span")}</header><div><span>独立 IP<b>${number(row.ip)}</b></span><span>访客数（UV）<b>${number(row.uv)}</b></span><span>浏览量（PV）<b>${number(row.pv)}</b></span><span>访问次数<b>${number(row.visits)}</b></span></div></article>`).join("")}</div>`;
}

function settingsPageShell(isGlobal, body) {
  const related = isGlobal ? "account" : state.deploymentAdmin ? "settings" : "sites";
  return `<div class="settings-page settings-console"><header class="page-heading"><h1>${ROUTES[isGlobal ? "settings" : "account"].label}</h1><a href="${escapeAttr(routeURL(related))}" data-route="${related}">${escapeHtml(ROUTES[related].label)}</a></header>${body}</div>`;
}

function renderSettingsView() {
  const isGlobal = state.route === "settings";
  document.getElementById("content").innerHTML = settingsPageShell(isGlobal, isGlobal ? globalSettingsPage() : accountSetting());
  return activateSettingsSection(isGlobal ? "retention" : "profile");
}

function settingsWorkspace(sections) {
  return `<div class="settings-workspace" id="settings-workspace">
    <div class="settings-nav">
      <div class="settings-tabs" role="tablist" aria-label="设置分区" aria-orientation="vertical">
        ${sections.map(([key, title], index) => `<button type="button" role="tab" id="settings-tab-${key}" data-settings-tab="${key}" aria-controls="settings-pane-${key}" aria-selected="${index === 0}" tabindex="${index === 0 ? 0 : -1}">${escapeHtml(title)}</button>`).join("")}
      </div>
      <select id="settings-section-select" aria-label="设置分区">${sections.map(([key, title]) => `<option value="${key}">${escapeHtml(title)}</option>`).join("")}</select>
    </div>
    <div class="settings-panes">${sections.map(([key, , body = ""], index) => `<div id="settings-pane-${key}" role="tabpanel" aria-labelledby="settings-tab-${key}" tabindex="0"${index ? " hidden" : ""}><div id="settings-notice-${key}" role="status" hidden></div><div id="settings-body-${key}">${body}</div></div>`).join("")}</div>
  </div>`;
}

function selectSettingsSection(key) {
  const workspace = document.getElementById("settings-workspace");
  if (!workspace) return;
  const tabs = Array.from(workspace.querySelectorAll("[data-settings-tab]"));
  if (!tabs.some(tab => tab.dataset.settingsTab === key)) return;
  for (const tab of tabs) {
    const active = tab.dataset.settingsTab === key;
    tab.setAttribute("aria-selected", String(active));
    tab.tabIndex = active ? 0 : -1;
    document.getElementById(tab.getAttribute("aria-controls")).hidden = !active;
  }
  document.getElementById("settings-section-select").value = key;
  // 长分区滚动后切换时，新分区仍从标题开始。
  if (workspace.getBoundingClientRect().top < (document.querySelector(".product-bar")?.offsetHeight || 0)) {
    workspace.scrollIntoView({ block: "start" });
  }
  if (key !== state.settingsSection) return activateSettingsSection(key);
}

function handleSettingsTabKey(event) {
  const tab = event.target.closest("[data-settings-tab]");
  if (!tab || !["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const tabs = Array.from(tab.parentElement.querySelectorAll("[data-settings-tab]"));
  const current = tabs.indexOf(tab);
  const index = event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1
    : (current + (event.key === "ArrowDown" ? 1 : -1) + tabs.length) % tabs.length;
  event.preventDefault();
  selectSettingsSection(tabs[index].dataset.settingsTab);
  tabs[index].focus({ preventScroll: true });
}

function globalSettingsPage() {
  return settingsWorkspace([
    ["retention", "数据保留周期"], ["aggregation", "Redis 热聚合"], ["runtime", "系统运行与限额"], ["connections", "服务连接"],
    ["ipdb", "IP 库更新"], ["login", "后台登录入口"],
  ]);
}

function retentionPanel(settings) {
  const rows = [
    ["raw", "旧版原始事件清理", "仅用于历史 MariaDB 明细兼容清理，新采集不会写入逐 PV 明细。", 1, settings.raw_event_retention_days ?? 90],
    ["detail", "旧版会话明细清理", "清理历史会话和受访页面兼容记录。新采集的会话明细保存在 Redis。", 1, settings.detail_retention_days ?? 180],
    ["aggregate", "MariaDB 聚合数据", "趋势、来源、地区和 IP 日聚合。填 0 表示不自动清理。", 0, settings.aggregate_retention_days ?? 0],
    ["ip", "IP 日聚合与地址字段", "用于 IP 报表的日聚合和地址保留。", 1, settings.ip_fact_retention_days ?? 30],
    ["visitor", "旧版访客首次访问事实", "仅用于旧版身份兼容清理。新采集使用 Redis 累计 HLL。", 0, settings.visitor_retention_days ?? 0],
  ];
  return `<section class="settings-panel"><div class="settings-panel-head"><div><h2>数据保留周期</h2><p>对全部网站生效。Redis 热明细由 <code>GOSTAT_REDIS_DETAIL_TTL</code> 控制，MariaDB 负责历史聚合。</p></div></div>
    <form id="global-retention-form">
      ${rows.map(([key, label, note, min, value]) => `<div class="retention-row"><div><label for="global-retention-${key}">${label}</label><small id="retention-note-${key}">${note}</small></div><span class="input-with-unit"><input id="global-retention-${key}" type="number" min="${min}" max="3650" value="${escapeAttr(value)}" aria-describedby="retention-note-${key} retention-unit-${key}" required><span id="retention-unit-${key}">天</span></span></div>`).join("")}
      <div class="settings-form-foot"><p>最长 3650 天。旧版会话明细不能短于旧版原始事件，非零的聚合周期不能短于旧版会话明细。</p><button class="solid-button" type="submit">保存保留周期</button></div>
    </form>
    <div class="panel-title"><h3 id="retention-job-title">清理进度</h3><button class="text-icon-button" id="retention-job-refresh" type="button" aria-label="刷新清理进度" title="刷新清理进度" hidden>${refreshIcon()}</button></div>
    <div id="retention-job-details" aria-live="polite"></div>
    <p id="retention-job-message" class="metric-data-note" role="status"></p>
  </section>`;
}

function aggregationPanel(settings = {}, status = {}) {
  const enabled = settings.enabled ?? status.enabled;
  const detailSeconds = settings.detail_ttl_seconds ?? status.detail_ttl_seconds ?? 86400;
  const aggregateSeconds = settings.aggregate_ttl_seconds ?? status.aggregate_ttl_seconds ?? 21600;
  const dedupeSeconds = settings.dedupe_ttl_seconds ?? status.dedupe_ttl_seconds ?? 3600;
  const flushSeconds = settings.flush_interval_seconds ?? status.flush_interval_seconds ?? 60;
  const persistenceReady = status.persistence_ready ?? status.aof_ready;
  const mode = enabled == null ? "待检查" : enabled ? "已启用" : "未启用";
  const persistence = persistenceReady === true ? "正常" : persistenceReady === false ? "异常" : "待检查";
  const policy = status.maxmemory_policy || "待检查";
  const policyLabel = policy === "noeviction" ? "noeviction（禁止淘汰）" : /lfu|allkeys|volatile/i.test(policy) ? `${policy}（可淘汰）` : policy;
  const evicted = status.evicted_keys;
  return `<section class="settings-panel aggregation-panel">
    <div class="settings-panel-head"><div><h2>Redis 热聚合</h2><p>采集请求只写 Redis，Flusher 将累计快照写入 MariaDB。此页展示当前运行参数，不修改进程配置。</p></div><span class="settings-scope">${escapeHtml(mode)}</span></div>
    <div class="runtime-live-strip" aria-label="Redis 热聚合状态">
      <div><span>运行模式</span><strong id="aggregation-mode">${escapeHtml(mode)}</strong></div>
      <div><span>Redis 明细保留</span><strong id="aggregation-detail-ttl">${escapeHtml(durationLabel(detailSeconds))}</strong></div>
      <div><span>Redis 聚合快照</span><strong id="aggregation-aggregate-ttl">${escapeHtml(durationLabel(aggregateSeconds))}</strong></div>
      <div><span>事件去重</span><strong id="aggregation-dedupe-ttl">${escapeHtml(durationLabel(dedupeSeconds))}</strong></div>
      <div><span>Flusher 间隔</span><strong id="aggregation-flush-interval">${escapeHtml(durationLabel(flushSeconds))}</strong></div>
      <div><span>Redis 持久化守卫</span><strong id="aggregation-aof">${escapeHtml(persistence)}</strong></div>
      <div><span>Redis 内存策略</span><strong id="aggregation-policy">${escapeHtml(policyLabel)}</strong></div>
      <div><span>已淘汰 Key</span><strong id="aggregation-evicted">${number(evicted)}</strong></div>
    </div>
    <details class="runtime-queue-help" open><summary>数据边界</summary><p>Redis 保存当日实时计数、HLL、会话和有界近期明细；MariaDB 只保存日/小时/维度/IP 聚合及每日估算。超过 Redis 明细周期后，访问明细不再承诺逐会话回查。</p><p>生产环境必须开启 AOF；设置 maxmemory 时必须使用 noeviction。可淘汰策略会丢失未消费事件或实时明细，Flusher 只能跳过缺失热 Key，不能恢复已淘汰数据。</p><p>修改保留时间或 Flusher 间隔后，重启程序才会生效。</p></details>
  </section>`;
}

function durationLabel(seconds) {
  const value = Number(seconds || 0);
  if (value % 86400 === 0) return `${value / 86400} 天`;
  if (value % 3600 === 0) return `${value / 3600} 小时`;
  if (value % 60 === 0) return `${value / 60} 分钟`;
  return `${value} 秒`;
}

function connectionSettingsPanel(connections, runtime) {
  const database = connections.database || {};
  const redisSettings = connections.redis || {};
  return `<section class="settings-panel"><div class="settings-panel-head"><div><h2>服务连接</h2><p>MariaDB 保存历史聚合，Redis 承担采集、热聚合和短期明细。保存后需重启程序才会生效。</p></div><span id="runtime-restart-status" class="settings-scope" role="status"${connections.restart_required ? "" : " hidden"}>已保存，重启后生效</span></div>
    <form id="runtime-settings-form" class="runtime-form">
      <fieldset><legend>MariaDB 数据库</legend><div class="runtime-fields db-fields">
        <label><span>主机地址</span><input id="runtime-db-host" value="${escapeAttr(database.host || "")}" required autocomplete="off"></label>
        <label><span>端口</span><input id="runtime-db-port" type="number" min="1" max="65535" value="${escapeAttr(database.port || 3306)}" required></label>
        <label><span>数据库名</span><input id="runtime-db-name" value="${escapeAttr(database.name || "")}" required autocomplete="off"></label>
        <label><span>用户名</span><input id="runtime-db-user" value="${escapeAttr(database.user || "")}" required autocomplete="username"></label>
        ${runtimePasswordField("db")}
      </div></fieldset>
      <fieldset><legend>Redis 热写与队列</legend><div class="runtime-fields redis-fields">
        <label><span>主机地址</span><input id="runtime-redis-host" value="${escapeAttr(redisSettings.host || "")}" required autocomplete="off"></label>
        <label><span>端口</span><input id="runtime-redis-port" type="number" min="1" max="65535" value="${escapeAttr(redisSettings.port || 6379)}" required></label>
        <label><span>Redis 数据库编号</span><input id="runtime-redis-db" type="number" min="0" value="${escapeAttr(redisSettings.db ?? 0)}" required></label>
        ${runtimePasswordField("redis")}
      </div></fieldset>
      <fieldset><legend>IP 地址库</legend><div class="runtime-fields geo-fields">
        <label><span>IP 库文件路径</span><input id="runtime-geo-path" value="${escapeAttr(connections.geo_ipdb_path || runtime.geo_ipdb_path || "")}" required autocomplete="off"></label>
      </div></fieldset>
      <div id="runtime-checks" class="runtime-checks" aria-live="polite"></div>
      <div class="settings-form-foot"><p>配置文件：<span id="runtime-config-path">${escapeHtml(runtime.runtime_config_path || "由 GOSTAT_RUNTIME_CONFIG_PATH 指定")}</span></p><div class="form-actions"><button class="outline-button" type="button" data-action="test-runtime-settings">测试连接</button><button class="solid-button" type="submit">测试并保存</button></div></div>
    </form>
  </section>`;
}

function adminLoginPanel(adminLogin = {}) {
  const suffix = adminLogin.suffix || "";
  const loginPath = adminLogin.login_path || (suffix ? `/${suffix}` : "/login");
  const loginURL = adminLogin.login_url || `${state.baseURL}${loginPath}`;
  return `<section class="settings-panel admin-login-panel">
    <div class="settings-panel-head"><div><h2>后台登录入口</h2><p>修改登录页地址，减少自动化扫描。该设置只改变入口位置，不替代密码、限流和 HTTPS。</p></div><span class="settings-scope">立即生效</span></div>
    <form id="admin-login-form" class="form-stack admin-login-form">
      <label><span>登录后缀</span><input id="admin-login-suffix" value="${escapeAttr(suffix)}" minlength="4" maxlength="48" pattern="[A-Za-z0-9_\\-]{4,48}" autocomplete="off" autocapitalize="none" spellcheck="false"><small>可用 4 至 48 位字母、数字、下划线或连字符。留空恢复默认登录地址。</small></label>
      <div class="notice-box"><strong>登录地址预览</strong><span><code id="admin-login-url">${escapeHtml(loginURL)}</code></span></div>
      <p class="metric-data-note">启用自定义后缀后，旧 /login 地址会返回 404。请先记录新地址再保存。</p>
      <div class="form-actions"><button class="solid-button" type="submit">保存登录后缀</button></div>
    </form>
  </section>`;
}

function runtimeStatusPanel(fallback = {}) {
  const status = state.runtimeStatus || {};
  const limits = status.limits || {
    collect_rate_per_minute: fallback.collect_rate_per_minute || 0,
    collect_peer_rate_per_minute: fallback.collect_peer_rate_per_minute || 0,
    login_rate_per_minute: fallback.login_rate_per_minute || 0,
    query_rate_per_minute: fallback.query_rate_per_minute || 0,
    export_rate_per_minute: fallback.export_rate_per_minute || 0,
  };
  const process = status.process || fallback;
  const queue = status.queue || {};
  const counts = status.counts || {};
  const aggregation = status.aggregation || {};
  const aggregateSeconds = aggregation.aggregate_ttl_seconds || 21600;
  const dedupeSeconds = aggregation.dedupe_ttl_seconds || 3600;
  const deadRetentionDays = Number(queue.dead_retention_days || 30);
  const memoryPolicy = queue.maxmemory_policy || aggregation.maxmemory_policy || "待检查";
  const evictedKeys = queue.evicted_keys ?? aggregation.evicted_keys;
  const limitRows = [
    ["collect", "网站采集限额", "每个网站的每个来源地址", limits.collect_rate_per_minute, 1000000],
    ["collect_peer", "来源地址总限额", "同一来源地址跨网站累计", limits.collect_peer_rate_per_minute, 10000000],
    ["login", "登录尝试限额", "每个来源地址", limits.login_rate_per_minute, 100000],
    ["query", "报表查询限额", "每个登录账号", limits.query_rate_per_minute, 1000000],
    ["export", "数据导出限额", "每个登录账号", limits.export_rate_per_minute, 100000],
  ];
  return `<section class="settings-panel runtime-live-panel">
    <div class="settings-panel-head"><div><h2>系统运行与限额</h2><p>每 10 秒刷新采集队列和限流使用情况。</p></div><div class="runtime-live-actions"><span id="runtime-live-updated" class="settings-scope" role="status">正在读取</span><button class="text-icon-button" type="button" data-action="refresh-runtime-status" aria-label="刷新运行状态" title="刷新运行状态">${refreshIcon()}</button></div></div>
    <div class="runtime-live-strip" aria-label="实时队列和规模">
      <div><span>待处理采集事件</span><strong id="runtime-queue-length">${queue.available ? number(queue.stream_length) : "暂无"}</strong></div>
      <div><span>处理中事件</span><strong id="runtime-queue-pending">${queue.available ? number(queue.pending) : "暂无"}</strong></div>
      <div><span id="runtime-queue-dead-label">近 ${number(deadRetentionDays)} 天失败事件</span><strong id="runtime-queue-dead" class="${Number(queue.dead || 0) > 0 ? "metric-down" : ""}">${queue.available ? number(queue.dead) : "暂无"}</strong></div>
      <div><span>最久等待时长</span><strong id="runtime-queue-age">${queue.available ? runtimeAge(queue.oldest_age_seconds) : "暂无"}</strong></div>
      <div><span>网站数量</span><strong id="runtime-site-count">${counts.error ? "暂无" : number(counts.sites || 0)}</strong></div>
      <div><span>Redis 热聚合</span><strong id="runtime-aggregation-mode">${aggregation.enabled ? "已启用" : "未启用"}</strong></div>
      <div><span>Redis 明细保留</span><strong id="runtime-aggregation-ttl">${escapeHtml(durationLabel(aggregation.detail_ttl_seconds || 86400))}</strong></div>
      <div><span>Redis 聚合快照</span><strong id="runtime-aggregation-aggregate-ttl">${escapeHtml(durationLabel(aggregateSeconds))}</strong></div>
      <div><span>事件去重</span><strong id="runtime-aggregation-dedupe-ttl">${escapeHtml(durationLabel(dedupeSeconds))}</strong></div>
      <div><span>Flusher 间隔</span><strong id="runtime-aggregation-flush">${escapeHtml(durationLabel(aggregation.flush_interval_seconds || 60))}</strong></div>
      <div><span>Redis 持久化守卫</span><strong id="runtime-aggregation-aof">${(aggregation.persistence_ready ?? aggregation.aof_ready) === true ? "正常" : (aggregation.persistence_ready ?? aggregation.aof_ready) === false ? "异常" : "待检查"}</strong></div>
      <div><span>Redis 内存策略</span><strong id="runtime-aggregation-policy">${escapeHtml(memoryPolicy)}</strong></div>
      <div><span>已淘汰 Key</span><strong id="runtime-aggregation-evicted">${number(evictedKeys)}</strong></div>
      <div><span>采集并发数</span><strong>${number(process.workers || 0)}</strong></div>
    </div>
    <details class="runtime-queue-help"><summary>队列与热聚合说明</summary><p>连续处理 5 次仍失败的事件会进入失败队列。系统保留最近 ${number(deadRetentionDays)} 天的记录，过期记录会自动物理清理。</p><p>Redis 负责采集队列、实时计数、HLL、会话和短期明细；Flusher 将累计快照写入 MariaDB 聚合。队列清空后，数值为 0 属于正常现象。</p><p>生产模式要求 AOF 正常，并在设置 maxmemory 时使用 noeviction，避免重启或淘汰丢失当日热数据。</p></details>
    <form id="runtime-limits-form" class="runtime-limit-form">
      <h3>每分钟访问限额</h3><p class="metric-data-note">用量显示本分钟单个限流对象的最高通过次数。多实例部署时，各进程独立计数。</p>
      <div class="runtime-limit-head" aria-hidden="true"><span>限流对象</span><span>最高用量 / 生效上限</span><span>修改上限</span></div>
      ${limitRows.map(([key, title, note, value, max]) => `<div class="runtime-limit-item" data-runtime-limit="${key}">
        <div class="runtime-limit-title"><label for="runtime-limit-${key}">${escapeHtml(title)}</label><small>${escapeHtml(note)}</small></div>
        <div class="runtime-limit-usage"><span class="runtime-limit-value"><span class="runtime-mobile-label">最高用量 / 生效上限</span><span><b data-runtime-peak>—</b> / <span data-runtime-effective>${number(value)}</span> 次</span></span><span class="runtime-limit-track" aria-hidden="true"><i data-runtime-bar></i></span><small data-runtime-caption>正在读取本分钟用量</small></div>
        <div class="runtime-limit-edit"><span class="runtime-mobile-label" aria-hidden="true">修改上限</span><span class="input-with-unit"><input id="runtime-limit-${key}" name="${key}" type="number" min="1" max="${max}" value="${escapeAttr(value || 1)}" required aria-label="${escapeAttr(title)}每分钟上限"><span aria-hidden="true">次</span></span></div>
      </div>`).join("")}
      <div class="settings-form-foot"><p>新限额保存后立即生效。</p><button class="solid-button" type="submit">保存限流设置</button></div>
    </form>
    <h3 class="runtime-process-title">部署信息</h3>
    <div class="runtime-grid runtime-process-grid">
      <div><span>对外访问地址</span><strong>${escapeHtml(process.base_url || state.baseURL)}</strong></div>
      <div><span>限流使用的来源地址</span><strong>${process.trust_proxy_headers ? "受信代理转发或 TCP 对端" : "TCP 对端地址"}</strong></div>
      <div><span>安全 Cookie</span><strong id="runtime-secure-cookie">${process.secure_cookies ? "已启用" : "未启用"}</strong></div>
      <div><span>监控指标</span><strong id="runtime-metrics">${process.metrics_enabled ? "已启用" : "未开启"}</strong></div>
      <div><span>IP 地址库</span><strong id="runtime-geo-ready">${process.geo_ready ? "已加载" : "未加载"}</strong></div>
      <div><span>账号数量</span><strong id="runtime-user-count">${counts.error ? "暂无" : number(counts.users || 0)}</strong></div>
    </div>
  </section>`;
}

function runtimeAge(seconds) {
  const value = Number(seconds || 0);
  if (value <= 0) return "0 秒";
  if (value < 60) return `${value.toFixed(value < 10 ? 1 : 0)} 秒`;
  if (value < 3600) return `${(value / 60).toFixed(1)} 分钟`;
  return `${(value / 3600).toFixed(1)} 小时`;
}

function ipdbUpdatePanel(status) {
  const intervals = [[0, "不自动更新"], [24, "每天检查一次"], [72, "每 3 天检查一次"], [168, "每 7 天检查一次"]];
  return `<section class="settings-panel ipdb-settings-panel" id="ipdb-update-panel">
    <div class="settings-panel-head"><div><h2>IP 库更新</h2><p>从 QQWry 检查标准版 IP 库更新。下载并通过校验后会自动生效，无需重启服务。</p></div><button class="outline-button" type="button" data-action="update-ipdb"${status.running ? " disabled" : ""}>${status.running ? "正在检查更新" : "检查更新"}</button></div>
    <div id="ipdb-update-status" aria-live="polite">${ipdbStatusDetails(status)}</div>
    <form id="ipdb-schedule-form" class="form-stack ipdb-schedule-form"><label>自动更新<select id="ipdb-interval">${intervals.map(([value, label]) => `<option value="${value}"${value === status.interval_hours ? " selected" : ""}>${label}</option>`).join("")}</select></label><button class="solid-button" type="submit">保存自动更新设置</button></form>
  </section>`;
}

function settingsDateTime(value, empty = "暂无记录") {
  return value ? new Date(value).toLocaleString("zh-CN", { hour12: false }) : empty;
}

function ipdbStatusDetails(status) {
  const results = { updated: "已更新到最新版本", unchanged: "当前已是最新版本", failed: "上次更新失败，继续使用上一版本" };
  const version = status.version || (status.build_time ? settingsDateTime(status.build_time) : "未加载");
  const result = status.running ? "正在下载并校验更新" : (results[status.result] || "尚未检查更新");
  return `<dl class="ipdb-status-grid"><div><dt>当前版本</dt><dd>${escapeHtml(version)}</dd></div><div><dt>上次更新成功</dt><dd>${escapeHtml(settingsDateTime(status.last_updated_at))}</dd></div><div><dt>上次检查</dt><dd>${escapeHtml(settingsDateTime(status.last_checked_at))}</dd></div><div><dt>下次自动检查</dt><dd>${status.interval_hours ? escapeHtml(settingsDateTime(status.next_update_at, "等待安排")) : "未开启"}</dd></div></dl>
    <p class="ipdb-result${status.result === "failed" && !status.running ? " error" : ""}">${escapeHtml(result)}${status.error && !status.running ? `。原因：${escapeHtml(status.error)}` : ""}<span>文件位置：${escapeHtml(status.path || "未配置")}</span></p>`;
}

function runtimePasswordField(service) {
  return `<div class="runtime-password"><label><span>密码</span><input id="runtime-${service}-password" type="password" placeholder="留空则沿用当前密码" autocomplete="new-password"></label>
    <label class="runtime-clear"><input id="runtime-${service}-clear" type="checkbox">删除已保存的密码</label></div>`;
}

function accountSetting() {
  return settingsWorkspace([
    ["profile", "账号信息", `<section class="settings-panel"><h2>账号信息</h2><dl class="key-value-list"><div><dt>用户名</dt><dd>${escapeHtml(state.account?.username || "—")}</dd></div><div><dt>显示名称</dt><dd>${escapeHtml(state.account?.name || "—")}</dd></div><div><dt>可管理网站</dt><dd>${number(state.sites.length)}</dd></div></dl></section>`],
    ["password", "修改登录密码", `<section class="settings-panel"><div class="settings-panel-head"><div><h2>修改登录密码</h2><p>新密码需为 8 至 72 字节（UTF-8）。保存后当前登录会失效，请使用新密码重新登录。</p></div></div><form id="account-password-form" class="form-stack"><label>当前密码<input id="password-current" type="password" autocomplete="current-password" required></label><label>新密码<input id="password-new" type="password" autocomplete="new-password" required></label><label>确认新密码<input id="password-confirm" type="password" autocomplete="new-password" required></label><div class="form-actions"><button class="solid-button" type="submit">修改密码</button></div></form></section>`],
    ["audit", "操作记录", `<section class="settings-panel"><div class="settings-panel-head"><div><h2>操作记录</h2><p>最近 100 条账号和网站操作。</p></div></div><div class="audit-list" id="account-audit"><span class="muted">正在读取操作记录</span></div></section>`],
  ]);
}

const AUDIT_ACTION_LABELS = {
  "global.retention.update": "更新数据保存周期",
  "ipdb.schedule.update": "更新 IP 库自动检查设置",
  "ipdb.update.start": "开始更新 IP 库",
  "runtime.connections.update": "更新服务连接配置",
  "runtime.limits.update": "更新访问限流设置",
  "site.data.clear.complete": "完成清空网站统计数据",
  "site.data.clear.request": "清空网站统计数据",
  "site.delete": "删除网站",
  "site.delete.complete": "完成删除网站",
  "site.key.rotate": "重置网站统计密钥",
  "site.retention.update": "更新网站数据保存周期",
  "site.update": "修改网站设置",
  "user.password.change": "修改登录密码",
};

const AUDIT_TARGET_LABELS = {
  global: "全局设置",
  retention_job: "数据清理任务",
  site: "网站",
  user: "账号",
};

function auditActionLabel(action) {
  return AUDIT_ACTION_LABELS[action] || "其他操作";
}

function auditTargetLabel(item) {
  const label = AUDIT_TARGET_LABELS[item.target_type] || "系统对象";
  return item.target_id ? `${label} #${item.target_id}` : label;
}

function auditRows(payload) {
  const items = Array.isArray(payload.items) ? payload.items : [];
  return items.length
      ? items.map((item) => `<div class="audit-row"><b>${escapeHtml(auditActionLabel(item.action))}</b><span>${escapeHtml(auditTargetLabel(item))}</span><time>${escapeHtml(formatDateTime(item.created_at))}</time></div>`).join("")
      : '<span class="muted">暂时没有操作记录</span>';
}

function renderExportView() {
  document.getElementById("content").innerHTML = `<div class="settings-page"><header class="page-heading"><div><h1>导出数据</h1><p>${escapeHtml(state.site.name)} · ${escapeHtml(state.site.timezone)}</p></div><a class="outline-button" data-route="sites" href="${escapeAttr(routeURL("sites"))}">返回网站列表</a></header><section class="panel settings-panel"><div class="settings-panel-head"><div><h2>CSV 流量汇总</h2><p>导出 ${escapeHtml(rangeLabel())} 的 PV、UV、IP 与访问次数。</p></div><button type="button" class="solid-button" data-action="download-report">下载 CSV</button></div>${periodCountNote()}<p class="form-error" id="export-error" role="alert"></p></section></div>`;
}

function exportQuery() {
  const params = new URLSearchParams({ site_id: String(state.site.id), start: state.range.start, end: state.range.end });
  if (state.visitor !== "all") params.set("visitor", state.visitor);
  return params.toString();
}

async function downloadReport(button) {
  if (button.disabled) return;
  const errorNode = document.getElementById("export-error");
  errorNode.textContent = "";
  button.disabled = true;
  button.textContent = "正在生成";
  const controller = new AbortController();
  exportRequest?.abort();
  exportRequest = controller;
  try {
    const response = await apiResponse(`/api/admin/export?${exportQuery()}`, { headers: { Accept: "text/csv" }, signal: controller.signal });
    const file = await response.blob();
    if (button.isConnected && !controller.signal.aborted) downloadFile(file, "gostat-report.csv");
  } catch (error) {
    if (button.isConnected && !controller.signal.aborted && !error.auth) errorNode.textContent = error.message;
  } finally {
    if (exportRequest === controller) exportRequest = null;
    button.disabled = false;
    button.textContent = "下载 CSV";
  }
}

function renderEmptySites() {
  syncSiteLabels();
  document.getElementById("content").innerHTML = `<div class="empty-site-page"><span class="empty-mark">＋</span><h1>还没有统计网站</h1><p>添加网站后即可获取统计代码并开始采集数据。</p><button class="solid-button" type="button" data-action="open-add-site">添加网站</button></div>`;
}

function renderPageState(kind, title, message, action, callback) {
  document.getElementById("content").innerHTML = `<section class="page-state ${kind}"><h1>${escapeHtml(title)}</h1><p>${escapeHtml(message)}</p><button class="solid-button" type="button" id="state-action">${escapeHtml(action)}</button></section>`;
  document.getElementById("state-action").addEventListener("click", callback);
}

function renderSignedOutState(title, message) {
  state.sessionGeneration++;
  state.initialized = false;
  state.settingsSuspended = true;
  document.querySelectorAll("dialog[open]").forEach((dialog) => dialog.close());
  stopReportRequest();
  state.payload = null;
  state.payloadKey = "";
  resetSettingsWorkspace();
  exportRequest?.abort();
  siteMetricsController?.abort();
  siteMetricsController = null;
  stopRealtime();
  closeClearDataView();
  state.configSiteID = null;
  state.site = null;
  state.sites = [];
  state.account = null;
  state.deploymentAdmin = false;
  state.trackingSite = null;
  state.globalSettings = state.runtimeStatus = state.ipdbUpdate = null;
  for (const node of document.querySelectorAll(".site-switch, .account-nav, .product-nav, #mobile-menu-button, #sidebar, #nav-scrim")) node.hidden = true;
  document.querySelector(".analysis-shell")?.classList.add("sidebar-hidden");
  document.body?.classList.remove("navigation-open");
  for (const form of document.querySelectorAll("dialog form")) form.reset();
  document.getElementById("clear-data-confirmation")?.removeAttribute("placeholder");
  for (const node of document.querySelectorAll("#site-menu, #report-nav, #current-site-label, #account-name-label, #tracking-code, #code-dialog-site, #code-copy-status, #site-action-name, #site-action-domain, #clear-data-site-name, dialog .form-error, #toast")) node.replaceChildren();
  document.getElementById("toast")?.classList.remove("show");
  const content = document.getElementById("content");
  content.removeAttribute?.("aria-busy");
  content.innerHTML = `<section class="page-state"><h1>${escapeHtml(title)}</h1><p>${escapeHtml(message)}</p></section>`;
  content.focus?.({preventScroll: true});
  document.title = `${title} · gostat`;
}

function handleChartPointer(event) {
  const svg = event.target.closest?.("[data-chart-mode]");
  const item = event.target.closest?.("[data-chart-item]");
  const root = (svg || item)?.closest(".chart-hover-root");
  if (event.type === "pointerdown") {
    document.querySelectorAll(".chart-hover-root.chart-tooltip-visible").forEach((activeRoot) => {
      if (activeRoot !== root) hideChartTooltip(activeRoot);
    });
  }
  if (svg) {
    const index = chartPointIndex(svg, event.clientX);
    showChartPoint(svg, index, event.clientX, event.clientY);
    if (event.type === "pointerdown") svg._chartPinned = event.pointerType === "touch";
    else if (event.pointerType !== "touch") svg._chartPinned = false;
    svg._chartInputMode = "pointer";
    if (root) root._chartPinned = svg._chartPinned;
    return;
  }
  if (item) {
    showChartItem(item, event.clientX, event.clientY);
    if (root) {
      if (event.type === "pointerdown") root._chartPinned = event.pointerType === "touch";
      else if (event.pointerType !== "touch") root._chartPinned = false;
      root._chartInputMode = "pointer";
    }
  }
}

function handleChartPointerOut(event) {
  const svg = event.target.closest?.("[data-chart-mode]");
  if (svg) {
    if (svg.contains(event.relatedTarget) || svg._chartPinned) return;
    hideChartTooltip(svg.closest(".chart-hover-root"));
    return;
  }
  const item = event.target.closest?.("[data-chart-item]");
  if (!item) return;
  const root = item.closest(".chart-hover-root");
  if (event.relatedTarget?.closest?.("[data-chart-item]")?.closest(".chart-hover-root") === root || root?._chartPinned) return;
  hideChartTooltip(root);
}

function handleChartFocusIn(event) {
  const svg = event.target.closest?.("[data-chart-mode]");
  if (svg) {
    const points = chartPoints(svg);
    if (!points.length) return;
    svg._chartPinned = true;
    svg._chartInputMode = "keyboard";
    const root = svg.closest(".chart-hover-root");
    if (root) root._chartPinned = true;
    showChartPoint(svg, svg._chartIndex ?? 0);
    return;
  }
  const item = event.target.closest?.("[data-chart-item]");
  if (!item) return;
  const root = item.closest(".chart-hover-root");
  if (root) {
    root._chartPinned = true;
    root._chartInputMode = "keyboard";
  }
  showChartItem(item);
}

function handleChartFocusOut(event) {
  const svg = event.target.closest?.("[data-chart-mode]");
  const item = event.target.closest?.("[data-chart-item]");
  const root = (svg || item)?.closest(".chart-hover-root");
  if (!root) return;
  const nextItem = event.relatedTarget?.closest?.("[data-chart-item]");
  if (nextItem?.closest(".chart-hover-root") === root) {
    showChartItem(nextItem);
    return;
  }
  if (event.relatedTarget?.closest?.("[data-chart-mode]")?.closest(".chart-hover-root") === root) return;
  hideChartTooltip(root);
}

function handleChartKeydown(event) {
  const svg = event.target.closest?.("[data-chart-mode]");
  if (svg) {
    if (event.key === "Escape") {
      hideChartTooltip(svg.closest(".chart-hover-root"));
      return;
    }
    const points = chartPoints(svg);
    if (!points.length) return;
    let index = svg._chartIndex ?? 0;
    if (event.key === "ArrowLeft" || event.key === "ArrowUp") index--;
    else if (event.key === "ArrowRight" || event.key === "ArrowDown") index++;
    else if (event.key === "Home") index = 0;
    else if (event.key === "End") index = points.length - 1;
    else return;
    event.preventDefault();
    svg._chartPinned = true;
    svg._chartInputMode = "keyboard";
    showChartPoint(svg, Math.max(0, Math.min(points.length - 1, index)));
    return;
  }
  const item = event.target.closest?.("[data-chart-item]");
  if (!item) return;
  if (event.key === "Escape") {
    hideChartTooltip(item.closest(".chart-hover-root"));
    return;
  }
  const items = [...item.closest(".chart-hover-root").querySelectorAll("[data-chart-item]")];
  const index = items.indexOf(item);
  const nextIndex = event.key === "ArrowDown" || event.key === "ArrowRight" ? index + 1
    : event.key === "ArrowUp" || event.key === "ArrowLeft" ? index - 1
      : event.key === "Home" ? 0 : event.key === "End" ? items.length - 1 : -1;
  if (nextIndex < 0) return;
  event.preventDefault();
  items[Math.max(0, Math.min(items.length - 1, nextIndex))]?.focus();
}

function chartPoints(svg) {
  if (svg._chartPoints) return svg._chartPoints;
  try {
    svg._chartPoints = JSON.parse(svg.dataset.chartPoints || "[]");
  } catch (_) {
    svg._chartPoints = [];
  }
  return svg._chartPoints;
}

function chartPointIndex(svg, clientX) {
  const points = chartPoints(svg);
  if (points.length < 2) return 0;
  const bounds = svg.getBoundingClientRect();
  if (!bounds.width) return 0;
  const width = svg.viewBox?.baseVal?.width || 900;
  const x = (clientX - bounds.left) / bounds.width * width;
  let lo = 0, hi = points.length - 1;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (points[mid][4] < x) lo = mid + 1;
    else hi = mid;
  }
  return lo > 0 && x - points[lo - 1][4] < points[lo][4] - x ? lo - 1 : lo;
}

function showChartPoint(svg, index, clientX, clientY) {
  const points = chartPoints(svg);
  const point = points[index];
  if (!point) return;
  svg._chartIndex = index;
  const root = svg.closest(".chart-hover-root");
  const tooltip = root?.querySelector(".chart-hover-tooltip");
  const indicator = svg.querySelector(".chart-hover-indicator");
  if (!root || !tooltip || !indicator) return;
  indicator.removeAttribute("hidden");
  const x = Number(point[4]);
  const primaryY = Number(point[5]);
  const secondaryY = point[6] === null || point[6] === undefined ? null : Number(point[6]);
  const guide = indicator.querySelector(".chart-hover-guide");
  const primary = indicator.querySelector(".chart-hover-primary");
  const secondary = indicator.querySelector(".chart-hover-secondary");
  guide.setAttribute("x1", x);
  guide.setAttribute("x2", x);
  primary.setAttribute("cx", x);
  primary.setAttribute("cy", primaryY);
  if (secondaryY === null) secondary.setAttribute("hidden", "");
  else secondary.removeAttribute("hidden");
  if (secondaryY !== null) {
    secondary.setAttribute("cx", x);
    secondary.setAttribute("cy", secondaryY);
  }
  const data = trendTooltipData(point, svg.dataset.chartMode, svg.dataset.chartCompare || "");
  renderChartTooltip(tooltip, data);
  if (tooltip.id) svg.setAttribute("aria-describedby", tooltip.id);
  const label = [data.title, data.metric, ...data.rows.map((row) => `${row.label} ${row.value}`)].filter(Boolean).join("，");
  svg.setAttribute("aria-label", label);
  const bounds = svg.getBoundingClientRect();
  const viewBoxHeight = svg.viewBox?.baseVal?.height || 220;
  const viewBoxWidth = svg.viewBox?.baseVal?.width || 900;
  const anchorX = clientX ?? bounds.left + x / viewBoxWidth * bounds.width;
  const anchorY = clientY ?? bounds.top + primaryY / viewBoxHeight * bounds.height;
  const plotTop = bounds.top - root.getBoundingClientRect().top + Number(svg.dataset.plotTop || 0) + 5;
  positionChartTooltip(root, tooltip, anchorX, anchorY, plotTop);
}

function showChartItem(item, clientX, clientY) {
  const root = item.closest(".chart-hover-root");
  const tooltip = root?.querySelector(".chart-hover-tooltip");
  if (!root || !tooltip) return;
  let data;
  try {
    data = JSON.parse(item.dataset.chartTooltip || "{}");
  } catch (_) {
    return;
  }
  renderChartTooltip(tooltip, data);
  if (tooltip.id) item.setAttribute("aria-describedby", tooltip.id);
  const bounds = item.getBoundingClientRect();
  positionChartTooltip(root, tooltip, clientX ?? bounds.left + bounds.width / 2, clientY ?? bounds.top);
}

function renderChartTooltip(tooltip, data) {
  tooltip.replaceChildren();
  const heading = document.createElement("strong");
  heading.className = "chart-hover-tooltip-title";
  heading.textContent = data.title || "统计数据";
  tooltip.append(heading);
  if (data.metric) {
    const metric = document.createElement("span");
    metric.className = "chart-hover-tooltip-metric";
    metric.textContent = data.metric;
    tooltip.append(metric);
  }
  const rows = document.createElement("div");
  rows.className = "chart-hover-tooltip-rows";
  for (const rowData of data.rows || []) {
    const row = document.createElement("div");
    row.className = `chart-hover-tooltip-row${rowData.tone ? ` ${rowData.tone}` : ""}`;
    const label = document.createElement("span");
    label.textContent = rowData.label || "";
    const value = document.createElement("b");
    value.textContent = rowData.value ?? "—";
    row.append(label, value);
    rows.append(row);
  }
  tooltip.append(rows);
  tooltip.hidden = false;
  tooltip.closest(".chart-hover-root")?.classList.add("chart-tooltip-visible");
}

function positionChartTooltip(root, tooltip, clientX, clientY, minTop = 8) {
  const rootBounds = root.getBoundingClientRect();
  const width = tooltip.offsetWidth || 230;
  const height = tooltip.offsetHeight || 70;
  const left = Math.max(8, Math.min(rootBounds.width - width - 8, clientX - rootBounds.left - width / 2));
  let top = clientY - rootBounds.top - height - 12;
  if (top < minTop) top = clientY - rootBounds.top + 12;
  top = Math.max(minTop, Math.min(rootBounds.height - height - 8, top));
  tooltip.style.left = `${left}px`;
  tooltip.style.top = `${top}px`;
}

function hideChartTooltip(root) {
  if (!root) return;
  const tooltip = root.querySelector(".chart-hover-tooltip");
  if (tooltip) {
    tooltip.hidden = true;
    if (tooltip.id) root.querySelectorAll(`[aria-describedby="${CSS.escape(tooltip.id)}"]`).forEach((node) => node.removeAttribute("aria-describedby"));
  }
  root.querySelectorAll("[data-chart-mode]").forEach((svg) => {
    const indicator = svg.querySelector(".chart-hover-indicator");
    if (indicator) indicator.setAttribute("hidden", "");
    svg._chartPinned = false;
  });
  root._chartPinned = false;
  root.classList.remove("chart-tooltip-visible");
}

function handleWorkspaceClick(event) {
  const settingsTab = event.target.closest("[data-settings-tab]");
  if (settingsTab) return selectSettingsSection(settingsTab.dataset.settingsTab);
  const domainRootToggle = event.target.closest("[data-domain-root-toggle]");
  if (domainRootToggle) return toggleDomainRoot(domainRootToggle.dataset.domainRootToggle);
  const domainToggle = event.target.closest("[data-domain-toggle]");
  if (domainToggle) return toggleDomainNode(domainToggle.dataset.domainToggle);
  const rootRow = event.target.closest(".domain-tree-root-row");
  if (rootRow && !event.target.closest("a, button") && window.getSelection()?.isCollapsed) return toggleDomainRoot(rootRow.dataset.domainNode);
  if (event.target.closest('[data-action="retry-settings-section"]')) return refreshSettingsSection(true);
  if (event.target.closest("#retention-job-refresh")) return refreshRetentionJob();
  if (event.target.closest('[data-action="refresh-runtime-status"]')) return refreshRuntimeStatus();
  const updateIPDB = event.target.closest('[data-action="update-ipdb"]');
  if (updateIPDB) {
    changeIPDBUpdates(updateIPDB, "POST");
    return;
  }
  const testButton = event.target.closest('[data-action="test-runtime-settings"]');
  if (testButton) {
    if (testButton.form.reportValidity()) checkRuntimeSettings(testButton.form, false);
    return;
  }
  const realtimeRow = event.target.closest("[data-realtime-row]");
  if (realtimeRow) {
    if (event.target.closest(".realtime-detail-toggle") || window.getSelection()?.isCollapsed) toggleRealtimeDetail(realtimeRow);
    return;
  }
  const rootPageButton = event.target.closest("[data-root-page]");
  if (rootPageButton) return changeReportPage("root", rootPageButton.dataset.rootPage);
  const pageButton = event.target.closest("[data-report-page]");
  if (pageButton) return changeReportPage("report", pageButton.dataset.reportPage);
  const visitsPageButton = event.target.closest("[data-visits-page]");
  if (visitsPageButton) return changeReportPage("visits", visitsPageButton.dataset.visitsPage);
  const visitsDeviceButton = event.target.closest("[data-visits-device]");
  if (visitsDeviceButton) {
    const device = visitsDeviceButton.dataset.visitsDevice;
    if ((state.realtimeFilters.device || "all") === device) return;
    if (device === "all") delete state.realtimeFilters.device;
    else state.realtimeFilters.device = device;
    resetVisitsPagination();
    state.realtimeDetailKey = null;
    route({ hydrate: false });
    return;
  }
  const chartMetric = event.target.closest("button[data-chart-metric]");
  const summaryMetric = event.target.closest("[data-summary-metric]");
  if (chartMetric || (summaryMetric && ["overview", "trend"].includes(state.route))) {
    const metric = chartMetric?.dataset.chartMetric || summaryMetric?.dataset.summaryMetric;
    if (!["ip", "uv", "pv", "visits"].includes(metric) || metric === state.metric) return;
    state.metric = metric;
    if (state.payload) {
      syncReportURL();
      renderSelectedMetric(state.payload);
      document.querySelector(`[${chartMetric ? "data-chart-metric" : "data-summary-metric"}="${metric}"]`)?.focus({ preventScroll: true });
    } else loadReport();
    return;
  }
  const realtimeWindow = event.target.closest("[data-realtime-window]");
  if (realtimeWindow) {
    if (state.realtimeWindow === Number(realtimeWindow.dataset.realtimeWindow)) return;
    state.realtimeWindow = Number(realtimeWindow.dataset.realtimeWindow);
    state.page = 1;
    state.realtimeDetailKey = null;
    loadReport();
    return;
  }
  if (event.target.closest('[data-action="refresh-realtime"]')) {
    if (!state.reportPending) loadReport();
    return;
  }
  if (event.target.closest('[data-action="refresh-overview"]')) {
    if (!state.reportPending) loadReport();
    return;
  }
  if (event.target.closest('[data-action="trend-view-day"]')) {
    state.granularity = "day";
    loadReport();
    return;
  }
  if (event.target.id === "ip-report-clear") {
    state.realtimeFilters.ip = "";
    state.page = 1;
    loadReport();
    return;
  }
  if (summaryMetric) {
    const metric = summaryMetric.dataset.summaryMetric;
    if (state.metric === metric && state.page === 1) return;
    if (["ip", "uv", "pv", "visits"].includes(metric)) {
      state.metric = metric;
      state.page = 1;
      loadReport();
    }
    return;
  }
  if (event.target.closest('[data-action="clear-realtime-filters"]')) {
    state.realtimeFilters = {};
    state.page = 1;
    state.realtimeDetailKey = null;
    loadReport();
    return;
  }
  if (event.target.closest('[data-action="clear-visits-filters"]')) {
    state.realtimeFilters = {};
    resetVisitsPagination();
    state.realtimeDetailKey = null;
    loadReport();
    return;
  }
  const action = event.target.closest("[data-action]");
  if (action) {
    if (action.dataset.action === "open-add-site") openAddSite();
    if (action.dataset.action === "open-report") openReport(Number(action.dataset.siteId));
    if (action.dataset.action === "open-code") openTrackingCode(Number(action.dataset.siteId));
    if (action.dataset.action === "open-config") openSiteConfig(Number(action.dataset.siteId));
    if (action.dataset.action === "clear-progress") openClearSiteData(Number(action.dataset.siteId));
    if (action.dataset.action === "delete-site") openSiteAction("delete", action.dataset.siteId);
    if (action.dataset.action === "retry-site-metrics") loadSiteMetrics();
    if (action.dataset.action === "download-report") downloadReport(action);
    return;
  }
  const preset = event.target.closest("[data-preset]");
  if (preset) {
    setPreset(preset.dataset.preset);
    return;
  }
  const visitor = event.target.closest("[data-visitor]");
  if (visitor) {
    if (visitor.dataset.visitor === state.visitor && state.page === 1 && !state.visitsCursor) return;
    state.visitor = visitor.dataset.visitor;
    if (state.route === "trend") state.granularity = "";
    resetReportPagination();
    route({ hydrate: false });
    return;
  }
}

function changeReportPage(scope, target) {
  const data = state.payload;
  if (!data || (state.reportPending && state.reportRequest?.key !== state.payloadKey)) return;
  const previousPageState = {page: state.page, rootPage: state.rootPage, domainRoot: state.domainRoot,
    realtimeDetailKey: state.realtimeDetailKey, visitsCursor: state.visitsCursor, visitsCursorHistory: state.visitsCursorHistory};
  if (scope === "visits" && (target === "next" || target === "previous")) {
    const knownPage = !state.visitsCursor || state.page > 1;
    if (target === "next") {
      if (!data.next_cursor) return;
      state.visitsCursorHistory = [...state.visitsCursorHistory.slice(1 - CURSOR_HISTORY_LIMIT), data.next_cursor];
      state.visitsCursor = data.next_cursor;
      // 有界筛选可能不足一整页就返回续读游标，此后没有可验证的绝对页码。
      state.page = knownPage && data.rows?.length === REPORT_PAGE_SIZE ? state.page + 1 : 1;
    } else if (state.visitsCursorHistory.length > 1) {
      state.visitsCursorHistory = state.visitsCursorHistory.slice(0, -1);
      state.visitsCursor = state.visitsCursorHistory.at(-1) || "";
      if (knownPage) state.page = Math.max(1, state.page - 1);
    } else if (state.page > 1 || state.visitsCursor) {
      const previous = state.page - 1;
      resetVisitsPagination();
      if (previous >= 1 && previous <= MAX_REPORT_PAGE) state.page = previous;
    } else return;
  } else {
    const total = scope === "root" ? data.domain_roots_total : data.unavailable?.total ? null : data.total;
    const page = parsePageNumber(target, Math.min(MAX_REPORT_PAGE, reportPageCount(total) ?? MAX_REPORT_PAGE));
    if (page == null) return;
    if (scope === "root" && state.route === "domains") {
      if (page === state.rootPage) return;
      state.rootPage = page;
      state.domainRoot = "";
      state.page = 1;
    } else if (scope === "visits" && usesReportCursor(state.route)) {
      if (page === state.page && !(page === 1 && state.visitsCursor)) return;
      resetVisitsPagination();
      state.page = page;
    } else if (scope === "report" && isPaginatedReport(ROUTES[state.route].report)) {
      if (page === state.page) return;
      state.page = page;
    } else return;
  }
  state.realtimeDetailKey = null;
  return loadReport({previousPageState});
}

function handleTrendControlChange(event) {
  const domainSort = event.target.closest("[data-domain-sort]");
  if (domainSort) {
    state.metric = domainSort.value;
    resetReportPagination();
    loadReport();
    return;
  }
  const compare = event.target.closest("[data-compare-control]");
  if (compare) {
    state.compare = compare.value;
    loadReport();
    return;
  }
  const granularity = event.target.closest("[data-granularity-control]");
  if (granularity) {
    state.granularity = granularity.value === "auto" ? "" : granularity.value;
    loadReport();
  }
}

function toggleDomainRoot(root) {
  const next = String(root || "").trim();
  const expanding = state.domainRoot !== next;
  state.domainRoot = expanding ? next : "";
  state.domainFocusRoot = next;
  state.collapsedDomainNodes.clear();
  state.page = 1;
  const button = document.querySelector(`[data-domain-root-toggle="${CSS.escape(next)}"]`);
  if (button) {
    button.setAttribute("aria-busy", "true");
  }
  history.pushState(null, "", routeURL(state.route));
  loadReport();
}

function toggleDomainNode(host) {
  if (!host) return;
  if (state.collapsedDomainNodes.has(host)) state.collapsedDomainNodes.delete(host);
  else state.collapsedDomainNodes.add(host);
  if (!state.payload) return;
  renderReport(state.payload, true);
  document.querySelector(`[data-domain-toggle="${CSS.escape(host)}"]`)?.focus({preventScroll: true});
}

function readRealtimeFilters(form) {
  const filters = {};
  for (const [key, entry] of new FormData(form)) {
    const value = key === "ip" ? entry.trim().replace(/\*+$/, "") : entry.trim();
    if (value) filters[key] = ["browser", "os"].includes(key) && (value === "未识别" || value === "未知") ? "unknown" : value;
  }
  return filters;
}

function stopSettingsReads(keepConfig = false) {
  settingsRead?.controller.abort();
  settingsRead = null;
  if (!keepConfig) {
    settingsConfigRead?.controller.abort();
    settingsConfigRead = null;
  }
  stopRuntimeStatusPolling();
  window.clearTimeout?.(state.ipdbTimer);
  state.ipdbTimer = null;
}

function resetSettingsWorkspace() {
  stopSettingsReads();
  state.settingsSection = null;
  state.globalSettings = state.runtimeStatus = state.ipdbUpdate = state.retentionJob = null;
}

// 保存周期、热聚合和登录入口来自同一个响应；切换这些分区时沿用在途读取。
function readSettingsConfig() {
  if (state.globalSettings) return Promise.resolve(state.globalSettings);
  if (!settingsConfigRead) {
    const read = {controller: new AbortController()};
    settingsConfigRead = read;
    read.done = api("/api/admin/global-settings", {signal: read.controller.signal}).then(settings => {
      if (settingsConfigRead === read) state.globalSettings = settings;
      return settings;
    }).finally(() => { if (settingsConfigRead === read) settingsConfigRead = null; });
  }
  return settingsConfigRead.done;
}

function applySettingsSave(values) {
  if (state.globalSettings) {
    Object.assign(state.globalSettings, values);
    return true;
  }
  // 页面恢复时启动的读可能早于保存；让当前分区重新取得完整配置。
  if (settingsConfigRead) {
    stopSettingsReads();
    activateSettingsSection(state.settingsSection, true);
  }
  return false;
}

function activateSettingsSection(key, fresh = false) {
  stopSettingsReads(["retention", "aggregation", "login", "connections"].includes(key));
  state.settingsSection = key;
  if (state.settingsSuspended || key === "profile" || key === "password" ||
      (document.hidden && ["runtime", "ipdb"].includes(key))) return;
  if (key === "ipdb" && document.getElementById("ipdb-update-panel")?.dataset.saving) return;
  settingsRead = {key, controller: new AbortController()};
  return refreshSettingsSection(fresh);
}

function refreshSettingsSection(fresh = false) {
  const read = settingsRead;
  if (!read || state.settingsSuspended) return;
  if (!read.pending) read.pending = readSettingsPane(read, fresh).finally(() => { read.pending = null; });
  return read.pending;
}

function syncDraft(id, value) {
  const input = document.getElementById(id);
  if (!input || value == null) return;
  if (input.value === input.defaultValue) input.value = String(value);
  input.defaultValue = String(value);
}

async function readSettingsPane(read, fresh) {
  const { key, controller } = read;
  const body = document.getElementById(`settings-body-${key}`);
  const notice = document.getElementById(`settings-notice-${key}`);
  if (!body || !notice) return;
  const active = () => settingsRead === read && body.isConnected && !controller.signal.aborted;
  const options = {signal: controller.signal};
  const first = !body.dataset.settingsReady;
  const revalidate = Boolean(body.dataset.revalidate);
  fresh ||= revalidate;
  notice.hidden = !first && !revalidate;
  if (!notice.hidden) notice.innerHTML = '<div class="page-loader"><span class="loader-ring"></span><span>正在加载设置</span></div>';
  try {
    if (key === "retention" || key === "aggregation" || key === "login") {
      const settings = await readSettingsConfig();
      if (!active()) return;
      if (key === "retention") {
        if (first) body.innerHTML = retentionPanel(settings.retention);
        else if (fresh) {
          for (const [id, name] of Object.entries(RETENTION_FIELDS)) syncDraft("global-retention-" + id, settings.retention[name]);
        }
      } else if (key === "aggregation") {
        let status = state.runtimeStatus?.aggregation;
        let statusError;
        if (first || fresh) {
          try {
            const runtime = await api("/api/admin/runtime-status", options);
            if (!active()) return;
            status = runtime.aggregation;
            state.runtimeStatus = {...(state.runtimeStatus || {}), aggregation: status};
          } catch (error) {
            if (!active() || error.auth) return;
            status = undefined;
            statusError = error;
          }
        }
        if (first) body.innerHTML = aggregationPanel(settings.aggregation, status);
        else {
          const panel = body.querySelector(".aggregation-panel");
          if (panel) panel.outerHTML = aggregationPanel(settings.aggregation, status);
        }
        if (statusError) {
          body.dataset.settingsReady = "true";
          delete body.dataset.revalidate;
          body.hidden = false;
          throw new Error("Redis 实时状态读取失败。" + statusError.message);
        }
      } else if (first) body.innerHTML = adminLoginPanel(settings.admin_login);
      else if (fresh) {
        syncDraft("admin-login-suffix", settings.admin_login?.suffix || "");
        updateAdminLoginPreview();
      }
    } else if (key === "connections") {
      if (first || revalidate) {
        const connections = await api("/api/admin/runtime-settings", options);
        if (!active()) return;
        const runtime = state.globalSettings?.runtime || state.runtimeStatus?.process || {};
        if (first) body.innerHTML = connectionSettingsPanel(connections, runtime);
        else {
          for (const [id, value] of Object.entries({"db-host": connections.database?.host, "db-port": connections.database?.port,
            "db-name": connections.database?.name, "db-user": connections.database?.user, "redis-host": connections.redis?.host,
            "redis-port": connections.redis?.port, "redis-db": connections.redis?.db, "geo-path": connections.geo_ipdb_path || runtime.geo_ipdb_path})) syncDraft("runtime-" + id, value);
          document.getElementById("runtime-restart-status").hidden = !connections.restart_required;
        }
        body.dataset.settingsReady = "true";
        delete body.dataset.revalidate;
        body.hidden = false;
        notice.hidden = true;
      }
      // 表单先可用；配置文件说明可独立重试，不重建表单或丢失草稿。
      const runtime = state.globalSettings?.runtime || state.runtimeStatus?.process;
      const configPath = runtime?.runtime_config_path || (!state.globalSettings && (await readSettingsConfig()).runtime?.runtime_config_path);
      if (!active()) return;
      if (configPath) document.getElementById("runtime-config-path").textContent = configPath;
    } else if (key === "runtime") {
      const status = await api("/api/admin/runtime-status", options);
      if (!active()) return;
      state.runtimeStatus = status;
      if (first) body.innerHTML = runtimeStatusPanel();
      updateRuntimeStatusPanel(status);
      startRuntimeStatusPolling();
    } else if (key === "ipdb") {
      const status = await api("/api/admin/ipdb-updates", options);
      if (!active()) return;
      if (first) body.innerHTML = ipdbUpdatePanel(status);
      refreshIPDBStatus(document.getElementById("ipdb-update-panel"), status);
    } else if (key === "audit") {
      const audit = document.getElementById("account-audit");
      audit.textContent = "";
      notice.hidden = false;
      notice.textContent = "正在读取操作记录";
      const payload = await api("/api/admin/audit", options);
      if (!active()) return;
      audit.innerHTML = auditRows(payload);
    }
    body.dataset.settingsReady = "true";
    delete body.dataset.revalidate;
    body.hidden = false;
    notice.hidden = true;
    if (key === "retention") await showRetentionJob(state.globalSettings.config_version);
  } catch (error) {
    if (!active() || error.auth) return;
    notice.hidden = false;
    const stale = !first && !body.hidden && ["runtime", "ipdb"].includes(key) ? "刷新失败，仍显示上次数据。" : "";
    notice.innerHTML = `<p class="form-error">${escapeHtml(stale + (error.message || "读取失败"))} <button type="button" class="text-button" data-action="retry-settings-section">重试</button></p>`;
    if (key === "runtime" && !first) startRuntimeStatusPolling();
    if (key === "ipdb" && !first) scheduleIPDBPoll();
  }
}

function refreshRuntimeStatus() {
  if (state.settingsSection === "runtime" && !document.hidden) return refreshSettingsSection(true);
}

function updateRuntimeStatusPanel(status) {
  if (!status) return;
  state.runtimeStatus = status;
  const queue = status.queue || {};
  const counts = status.counts || {};
  const process = status.process || {};
  const aggregation = status.aggregation || {};
  const deadRetentionDays = Number(queue.dead_retention_days || 30);
  const setText = (id, value) => {
    const node = document.getElementById(id);
    if (node) node.textContent = value;
  };
  setText("runtime-queue-length", queue.available ? number(queue.stream_length) : "暂无");
  setText("runtime-queue-pending", queue.available ? number(queue.pending) : "暂无");
  setText("runtime-queue-dead-label", `近 ${number(deadRetentionDays)} 天失败事件`);
  setText("runtime-queue-dead", queue.available ? number(queue.dead) : "暂无");
  setText("runtime-queue-age", queue.available ? runtimeAge(queue.oldest_age_seconds) : "暂无");
  setText("runtime-site-count", counts.error ? "暂无" : number(counts.sites || 0));
  setText("runtime-aggregation-mode", aggregation.enabled ? "已启用" : "未启用");
  setText("runtime-aggregation-ttl", durationLabel(aggregation.detail_ttl_seconds || 86400));
  setText("runtime-aggregation-aggregate-ttl", durationLabel(aggregation.aggregate_ttl_seconds || 21600));
  setText("runtime-aggregation-dedupe-ttl", durationLabel(aggregation.dedupe_ttl_seconds || 3600));
  setText("runtime-aggregation-flush", durationLabel(aggregation.flush_interval_seconds || 60));
  const persistenceReady = aggregation.persistence_ready ?? aggregation.aof_ready;
  setText("runtime-aggregation-aof", persistenceReady === true ? "正常" : persistenceReady === false ? "异常" : "待检查");
  setText("runtime-aggregation-policy", queue.maxmemory_policy || aggregation.maxmemory_policy || "待检查");
  setText("runtime-aggregation-evicted", number(queue.evicted_keys ?? aggregation.evicted_keys));
  setText("runtime-user-count", counts.error ? "暂无" : number(counts.users || 0));
  setText("runtime-secure-cookie", process.secure_cookies ? "已启用" : "未启用");
  setText("runtime-metrics", process.metrics_enabled ? "已启用" : "未开启");
  setText("runtime-geo-ready", process.geo_ready ? "已加载" : "未加载");
  const dead = document.getElementById("runtime-queue-dead");
  dead?.classList.toggle("metric-down", Number(queue.dead || 0) > 0);
  for (const [key, limit] of Object.entries(status.limits || {})) {
    const shortKey = key.replace(/_rate_per_minute$/, "");
    const usage = status.usage?.[shortKey];
    const input = document.getElementById(`runtime-limit-${shortKey}`);
    if (input && input.defaultValue !== String(limit)) {
      // 每个输入独立保留草稿；其余字段随当前生效的限额更新。
      if (input.value === input.defaultValue) input.value = String(limit);
      input.defaultValue = String(limit);
    }
    const item = document.querySelector?.(`[data-runtime-limit="${shortKey}"]`);
    if (!item) continue;
    item.querySelector("[data-runtime-effective]").textContent = number(limit);
    item.querySelector("[data-runtime-peak]").textContent = usage ? number(usage.peak_key_requests) : "—";
    item.querySelector("[data-runtime-bar]").style.width = `${(100 * (usage?.utilization || 0)).toFixed(1)}%`;
    item.querySelector("[data-runtime-caption]").textContent = usage
      ? `通过 ${number(usage.approved)} 次，拒绝 ${number(usage.rejected)} 次。活跃对象 ${number(usage.active_keys)} 个，峰值对象剩余 ${number(usage.remaining)} 次。`
      : "暂无本分钟用量数据";
  }
  const updated = document.getElementById("runtime-live-updated");
  if (updated && status.updated_at) {
    updated.textContent = `更新于 ${new Date(status.updated_at).toLocaleTimeString("zh-CN", { hour12: false })}`;
  }
}

function startRuntimeStatusPolling() {
  stopRuntimeStatusPolling();
  if (state.settingsSection !== "runtime" || state.settingsSuspended || document.hidden) return;
  state.runtimeTimer = window.setInterval(() => {
    if (!document.hidden) refreshRuntimeStatus();
  }, 10000);
}

function stopRuntimeStatusPolling() {
  if (state.runtimeTimer) window.clearInterval(state.runtimeTimer);
  state.runtimeTimer = null;
}

function updateAdminLoginPreview() {
  const input = document.getElementById("admin-login-suffix");
  const target = document.getElementById("admin-login-url");
  if (!input || !target) return;
  const suffix = input.value.trim();
  if (suffix && !/^[A-Za-z0-9_-]{4,48}$/.test(suffix)) {
    target.textContent = "请输入 4 至 48 位有效后缀";
    return;
  }
  const path = suffix ? `/${suffix}` : "/login";
  target.textContent = `${String(state.baseURL || window.location.origin).replace(/\/+$/, "")}${path}`;
}

async function saveAdminLoginSuffix(form) {
  const input = document.getElementById("admin-login-suffix");
  const button = form.querySelector('button[type="submit"]');
  if (!input || button.disabled) return;
  const suffix = input.value.trim();
  if (suffix && !/^[A-Za-z0-9_-]{4,48}$/.test(suffix)) {
    toast("登录后缀需为 4 至 48 位字母、数字、连字符或下划线", true);
    input.focus();
    return;
  }
  const current = state.globalSettings?.admin_login?.suffix || "";
  if (suffix === current) {
    toast("登录后缀没有变化");
    return;
  }
  const targetPath = suffix ? `/${suffix}` : "/login";
  const targetURL = `${String(state.baseURL || window.location.origin).replace(/\/+$/, "")}${targetPath}`;
  if (!window.confirm(`保存后旧登录地址会立即失效，新登录地址为：\n${targetURL}\n\n请确认已记录新地址。`)) return;
  button.disabled = true;
  button.textContent = "正在保存";
  try {
    const response = await api("/api/admin/login-settings", {
      method: "PUT",
      body: JSON.stringify({ suffix }),
    });
    if (!form.isConnected) return;
    applySettingsSave({admin_login: response});
    input.defaultValue = response.suffix || "";
    if (input.value.trim() === suffix) {
      input.value = input.defaultValue;
      document.getElementById("admin-login-url").textContent = response.login_url || targetURL;
    } else updateAdminLoginPreview();
    toast(response.suffix ? "后台登录后缀已保存并立即生效" : "已恢复默认登录地址 /login");
  } catch (error) {
    if (form.isConnected && !error.auth) toast(error.message, true);
  } finally {
    button.disabled = false;
    button.textContent = "保存登录后缀";
  }
}

async function saveRuntimeLimits(form) {
  const payload = {};
  for (const key of ["collect", "collect_peer", "login", "query", "export"]) {
    const input = document.getElementById(`runtime-limit-${key}`);
    const value = Number(input?.value);
    if (!Number.isInteger(value) || value < 1) {
      toast("限流额度必须是大于 0 的整数", true);
      input?.focus();
      return;
    }
    payload[`${key}_rate_per_minute`] = value;
  }
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  button.textContent = "正在保存";
  try {
    await api("/api/admin/runtime-limits", { method: "PUT", body: JSON.stringify(payload) });
    toast("访问限流设置已保存并立即生效");
    if (form.isConnected && state.settingsSection === "runtime") await activateSettingsSection("runtime", true);
  } catch (error) {
    toast(error.message, true);
  } finally {
    button.disabled = false;
    button.textContent = "保存限流设置";
  }
}

function showRetentionJob(id) {
  state.retentionJob = { id, loading: false };
  return refreshRetentionJob();
}

async function refreshRetentionJob() {
  const task = state.retentionJob;
  const button = document.getElementById("retention-job-refresh");
  const read = settingsRead;
  if (!button?.isConnected || read?.key !== "retention" || !task || task.loading) return;
  const details = document.getElementById("retention-job-details");
  const message = document.getElementById("retention-job-message");
  task.loading = true;
  button.hidden = false;
  button.disabled = true;
  message.textContent = "正在读取清理进度";
  const current = () => button.isConnected && settingsRead === read && state.retentionJob === task;
  try {
    if (button.dataset.jobId !== String(task.id)) {
      button.dataset.jobId = String(task.id);
      details.innerHTML = "";
      document.getElementById("retention-job-title").textContent = task.id ? `清理进度 #${task.id}` : "清理进度";
    }
    if (!task.id) {
      button.hidden = task.id === 0;
      message.textContent = task.id === 0 ? "当前没有需要执行的清理任务" : "服务端未返回清理任务编号，请刷新页面后重试";
      return;
    }
    const job = await api(`/api/admin/retention-jobs/${encodeURIComponent(task.id)}`, {signal: read.controller.signal});
    if (!current()) return;
    details.innerHTML = retentionJobDetails(job);
    message.textContent = "";
  } catch (error) {
    if (current() && !error.auth) {
      const stale = details.innerHTML ? "，当前仍显示上次结果" : "";
      message.textContent = `清理进度读取失败${stale}。${error.message}`;
    }
  } finally {
    task.loading = false;
    if (current()) button.disabled = false;
  }
}

function retentionJobDetails(job) {
  const labels = { scheduled: "等待执行", running: "正在清理", complete: "清理完成", failed: "清理失败，请查看错误详情", superseded: "已被新的保留设置替代" };
  const status = Object.hasOwn(labels, job.status) ? labels[job.status] : "状态未知";
  return `<dl class="ipdb-status-grid"><div><dt>任务状态</dt><dd>${status}</dd></div><div><dt>已清理数据行数</dt><dd>${number(job.deleted_rows)}</dd></div>
    <div><dt>计划执行时间</dt><dd>${settingsDateTime(job.scheduled_at)}</dd></div><div><dt>完成时间</dt><dd>${settingsDateTime(job.finished_at, "尚未结束")}</dd></div></dl>
    ${job.error ? `<p class="form-error">错误详情：${escapeHtml(job.error)}</p>` : ""}`;
}

function refreshIPDBStatus(panel, status) {
  if (!panel?.isConnected || state.settingsSuspended) return;
  state.ipdbUpdate = status;
  const details = panel.querySelector("#ipdb-update-status");
  const html = ipdbStatusDetails(status);
  if (details.innerHTML !== html) details.innerHTML = html;
  const button = panel.querySelector('[data-action="update-ipdb"]');
  button.disabled = status.running;
  button.textContent = status.running ? "正在检查更新" : "检查更新";
  const interval = panel.querySelector("#ipdb-interval");
  if (interval && status.interval_hours != null) {
    const draft = interval.value;
    const previous = [...interval.options].find(option => option.defaultSelected) || interval.options[0];
    const clean = draft === previous.value;
    for (const option of interval.options) option.defaultSelected = Number(option.value) === status.interval_hours;
    interval.value = clean ? String(status.interval_hours) : draft;
  }
  if (state.settingsSection === "ipdb") scheduleIPDBPoll();
}

function scheduleIPDBPoll() {
  window.clearTimeout?.(state.ipdbTimer);
  const read = settingsRead;
  if (read?.key !== "ipdb" || document.hidden) return;
  state.ipdbTimer = window.setTimeout(() => {
    if (settingsRead === read && !document.hidden) refreshSettingsSection(true);
  }, state.ipdbUpdate?.running ? 1500 : 30000);
}

async function changeIPDBUpdates(button, method, data) {
  const panel = button.closest("#ipdb-update-panel");
  if (button.disabled || panel.dataset.saving) return;
  panel.dataset.saving = "true";
  stopSettingsReads();
  const check = panel.querySelector('[data-action="update-ipdb"]');
  const save = panel.querySelector('button[type="submit"]');
  check.disabled = save.disabled = true;
  let status;
  try {
    const options = { method };
    if (data) options.body = JSON.stringify(data);
    status = await api("/api/admin/ipdb-updates", options);
    if (panel.isConnected && method === "PUT") toast("IP 地址库自动更新设置已保存");
  } catch (error) {
    if (panel.isConnected && !error.auth) toast(error.message, true);
  } finally {
    delete panel.dataset.saving;
    save.disabled = false;
    check.disabled = Boolean((status || state.ipdbUpdate)?.running);
    if (panel.isConnected && state.settingsSection === "ipdb" && !state.settingsSuspended && !document.hidden) {
      if (status && !document.getElementById("settings-body-ipdb").dataset.revalidate) {
        settingsRead = {key: "ipdb", controller: new AbortController()};
        document.getElementById("settings-notice-ipdb").hidden = true;
        refreshIPDBStatus(panel, status);
      } else activateSettingsSection("ipdb", true);
    }
  }
}

async function checkRuntimeSettings(form, save) {
  const payload = runtimeSettingsPayload();
  const controls = form.querySelectorAll("fieldset, button");
  const button = form.querySelector(save ? 'button[type="submit"]' : '[data-action="test-runtime-settings"]');
  if (button.disabled) return;
  const label = button.textContent;
  controls.forEach((control) => { control.disabled = true; });
  button.textContent = save ? "正在测试并保存" : "正在测试连接";
  renderRuntimeChecks([]);
  try {
    const response = await api(save ? "/api/admin/runtime-settings" : "/api/admin/runtime-settings/test", {
      method: save ? "PUT" : "POST", body: JSON.stringify(payload),
    });
    if (!form.isConnected) return;
    renderRuntimeChecks(response.checks || []);
    if (save) {
      form.querySelectorAll('input:not([type="password"]):not([type="checkbox"])').forEach(input => { input.defaultValue = input.value; });
      form.querySelectorAll('input[type="password"]').forEach((input) => { input.value = ""; input.disabled = false; });
      form.querySelectorAll('.runtime-clear input').forEach((input) => { input.checked = false; });
      document.getElementById("runtime-restart-status").hidden = !response.restart_required;
      toast(response.restart_required ? "数据服务连接已保存，重启服务后生效" : "数据服务连接已保存");
    }
  } catch (error) {
    if (form.isConnected) {
      renderRuntimeChecks(error.body?.checks || []);
      toast(error.message, true);
    }
  } finally {
    controls.forEach((control) => { control.disabled = false; });
    button.textContent = label;
  }
}

function runtimeSettingsPayload() {
  return {
    database: {
      host: document.getElementById("runtime-db-host").value.trim(),
      port: Number(document.getElementById("runtime-db-port").value),
      name: document.getElementById("runtime-db-name").value.trim(),
      user: document.getElementById("runtime-db-user").value.trim(),
      password: document.getElementById("runtime-db-password").value,
      clear_password: document.getElementById("runtime-db-clear").checked,
    },
    redis: {
      host: document.getElementById("runtime-redis-host").value.trim(),
      port: Number(document.getElementById("runtime-redis-port").value),
      db: Number(document.getElementById("runtime-redis-db").value),
      password: document.getElementById("runtime-redis-password").value,
      clear_password: document.getElementById("runtime-redis-clear").checked,
    },
    geo_ipdb_path: document.getElementById("runtime-geo-path").value.trim(),
  };
}

function renderRuntimeChecks(checks) {
  const node = document.getElementById("runtime-checks");
  if (!node) return;
  if (!checks.length) {
    node.innerHTML = "";
    return;
  }
  node.innerHTML = checks.map((check) => `<span class="${check.ok ? "ok" : "fail"}"><i></i>${escapeHtml(check.message)}</span>`).join("");
}

function handleWorkspaceSubmit(event) {
  const scope = event.target.dataset?.pageJump;
  if (scope) {
    event.preventDefault();
    const input = event.target.elements.namedItem("page");
    const page = parsePageNumber(input.value, Number(input.max));
    if (page == null) {
      input.setCustomValidity(`请输入 1 至 ${input.max} 之间的整数页码`);
      input.reportValidity();
      input.setCustomValidity("");
      return;
    }
    return changeReportPage(scope, page);
  }
  if (event.target.id === "visits-filter-form") {
    event.preventDefault();
    state.realtimeFilters = readRealtimeFilters(event.target);
    resetVisitsPagination();
    state.realtimeDetailKey = null;
    loadReport();
    return;
  }
  if (event.target.id === "realtime-filter-form") {
    event.preventDefault();
    state.realtimeFilters = readRealtimeFilters(event.target);
    state.page = 1;
    state.realtimeDetailKey = null;
    loadReport();
    return;
  }
  if (event.target.id === "ipdb-schedule-form") {
    event.preventDefault();
    const interval = Number(event.target.querySelector("select").value);
    changeIPDBUpdates(event.target.querySelector('button[type="submit"]'), "PUT", { interval_hours: interval });
    return;
  }
  if (event.target.id === "date-range-form") {
    event.preventDefault();
    const start = document.getElementById("range-start").value;
    const end = document.getElementById("range-end").value;
    if (!validRange(start, end)) {
      toast("请选择有效日期，结束日期须晚于或等于开始日期，最多 366 天", true);
      return;
    }
    state.range = { start, end };
    state.preset = "custom";
    resetReportPagination();
    route({ hydrate: false });
    return;
  }
  if (event.target.id === "site-search-form") {
    event.preventDefault();
    filterSites();
    return;
  }
  if (event.target.id === "ip-report-filter") {
    event.preventDefault();
    const value = document.getElementById("ip-report-address").value.trim();
    state.realtimeFilters.ip = value;
    state.page = 1;
    loadReport();
    return;
  }
  if (event.target.id === "account-password-form") {
    event.preventDefault();
    changePassword(event);
    return;
  }
  if (event.target.id === "global-retention-form") {
    event.preventDefault();
    saveGlobalRetention(event);
    return;
  }
  if (event.target.id === "admin-login-form") {
    event.preventDefault();
    saveAdminLoginSuffix(event.target);
    return;
  }
  if (event.target.id === "runtime-settings-form") {
    event.preventDefault();
    checkRuntimeSettings(event.target, true);
    return;
  }
  if (event.target.id === "runtime-limits-form") {
    event.preventDefault();
    saveRuntimeLimits(event.target);
  }
}

async function changePassword(event) {
  const current = document.getElementById("password-current").value;
  const next = document.getElementById("password-new").value;
  if (next !== document.getElementById("password-confirm").value) {
    toast("两次输入的新密码不一致，请重新输入", true);
    return;
  }
  const byteLength = new TextEncoder().encode(next).length;
  if (byteLength < 8 || byteLength > 72) {
    toast("新密码需为 8 至 72 字节（UTF-8）", true);
    return;
  }
  const button = event.target.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  button.textContent = "正在修改";
  try {
    await api("/api/admin/password", {
      method: "POST",
      body: JSON.stringify({ current_password: current, new_password: next }),
    });
  } catch (error) {
    button.disabled = false;
    button.textContent = "修改密码";
    toast(error.message, true);
    return;
  }
  renderSignedOutState("密码已修改", "请使用新密码从您保存的后台登录地址重新登录。");
}

async function saveGlobalRetention(event) {
  const form = event.target;
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  const payload = Object.fromEntries(Object.entries(RETENTION_FIELDS).map(([id, name]) =>
    [name, Number(document.getElementById("global-retention-" + id).value)]));
  if (payload.detail_retention_days < payload.raw_event_retention_days) {
    toast("访问会话明细不能短于原始访问事件", true);
    return;
  }
  if (payload.aggregate_retention_days > 0 && payload.aggregate_retention_days < payload.detail_retention_days) {
    toast("有限的统计汇总周期不能短于访问会话明细", true);
    return;
  }
  const current = state.globalSettings?.retention;
  if (!current) return;
  const changed = Object.entries(payload).filter(([key, days]) => days !== current[key]);
  if (!changed.length) {
    toast("数据保存周期没有变化");
    return;
  }
  const shortened = changed.some(([key, days]) => days > 0 && (current[key] === 0 || days < current[key]));
  if (shortened && !window.confirm("缩短周期会永久清理所有网站中已超过新周期的数据，且无法恢复。确定继续吗？")) return;
  button.disabled = true;
  button.textContent = "正在保存";
  try {
    const response = await api("/api/admin/global-settings", { method: "PUT", body: JSON.stringify(payload) });
    if (!form.isConnected) return;
    for (const [id, name] of Object.entries(RETENTION_FIELDS)) {
      document.getElementById("global-retention-" + id).defaultValue = String(response.retention?.[name] ?? payload[name]);
    }
    toast("数据保存周期已更新");
    if (applySettingsSave(response)) return showRetentionJob(response.job_id ?? response.config_version);
  } catch (error) {
    if (form.isConnected && !error.auth) toast(error.message, true);
  } finally {
    button.disabled = false;
    button.textContent = "保存周期设置";
  }
}

function openReport(id) {
  selectSite(id);
  navigate("overview");
}

function openTrackingCode(id, notice = "") {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site) return;
  state.trackingSite = site;
  const endpoint = window.location.protocol === "https:" ? state.baseURL.replace(/^http:/, "https:") : state.baseURL;
  let scriptURL;
  try { scriptURL = new URL("/assets/tracker.js", endpoint); } catch (_) { scriptURL = new URL("/assets/tracker.js", window.location.origin); }
  document.getElementById("tracking-code").textContent = `<script async src="${escapeAttr(scriptURL.href)}"\n  data-site-key="${escapeAttr(site.public_key)}"></script>`;
  document.getElementById("code-dialog-site").textContent = site.name;
  document.getElementById("code-copy-status").textContent = notice;
  openDialog("code-dialog");
}

function openSiteConfig(id) {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site || site.can_manage === false) return;
  closeClearDataView();
  state.configSiteID = site.id;
  document.getElementById("config-site-name").value = site.name || "";
  document.getElementById("config-site-domain").value = site.domain || "";
  setTimezoneValue("config-site-timezone", site.timezone);
  syncClearDataButton(site);
  openDialog("site-config-dialog");
}

function openAddSite() {
  if (!document.getElementById("new-site-timezone").options.length) populateTimezoneSelects();
  openDialog("add-site-dialog");
}

function openDialog(id) {
  const dialog = document.getElementById(id);
  if (!dialog || dialog.open) return;
  const errorNode = dialog.querySelector(".form-error");
  if (errorNode) errorNode.textContent = "";
  dialog.showModal();
}

function closeDialog(id) {
  const dialog = document.getElementById(id);
  if (dialog?.open) dialog.close();
}

async function writeSite(url, options) {
  try {
    const result = await api(url, options);
    return {site: result.site || result, notice: ""};
  } catch (error) {
    // 数据库已提交时沿用服务端返回的网站，避免重复创建或再次重置密钥。
    if (!state.initialized) throw error;
    if (error.body?.error !== "site_cache_pending" || !error.body.site?.id) throw error;
    return {site: error.body.site, notice: error.message};
  }
}

async function addSite(event) {
  event.preventDefault();
  await siteDialogRequest("add-site-dialog", async () => {
    const {site, notice} = await writeSite("/api/admin/sites", {
      method: "POST",
      body: JSON.stringify({
        name: document.getElementById("new-site-name").value.trim(),
        domain: document.getElementById("new-site-domain").value.trim(),
        timezone: document.getElementById("new-site-timezone").value,
      }),
    });
    if (!site?.id) throw new Error("网站创建响应格式异常");
    state.sites.push(site);
    event.target.reset();
    setTimezoneValue("new-site-timezone", "Asia/Shanghai");
    closeDialog("add-site-dialog");
    toast(notice || "网站已添加", Boolean(notice));
    if (!state.site) selectSite(Number(site.id));
    if (state.route === "sites") route({ hydrate: false });
    else populateSiteChrome();
  });
}

async function saveSite(event) {
  event.preventDefault();
  const id = state.configSiteID;
  await siteDialogRequest("site-config-dialog", async () => {
    const {site, notice} = await writeSite(`/api/admin/sites/${id}`, {
      method: "PUT",
      body: JSON.stringify({
        name: document.getElementById("config-site-name").value.trim(),
        domain: document.getElementById("config-site-domain").value.trim(),
        timezone: document.getElementById("config-site-timezone").value,
      }),
    });
    if (Number(site.id) !== Number(id)) throw new Error("网站设置已提交，请刷新网站列表确认结果");
    replaceSite(site);
    closeDialog("site-config-dialog");
    toast(notice || "网站设置已保存", Boolean(notice));
    if (state.route === "sites") route({ hydrate: false });
  });
}

const SITE_ACTIONS = {
  reset: {
    title: "重置密钥", confirm: "确认重置", pending: "正在重置…", submit: resetSiteKey,
    description: "旧统计代码将立即失效，历史数据会保留。请用新代码替换网站上的统计代码，以继续采集访问数据。",
  },
  delete: {
    title: "删除网站", confirm: "永久删除", pending: "正在删除…", submit: deleteSite,
    description: "网站配置和统计密钥会立即删除，全部统计数据将在后台永久清除。此操作无法撤销。",
  },
};

function openSiteAction(operation, siteID) {
  const site = state.sites.find((item) => Number(item.id) === Number(siteID));
  const dialog = document.getElementById("site-action-dialog");
  if (!site || site.can_manage === false || dialog.open) return;
  const action = SITE_ACTIONS[operation];
  dialog.dataset.operation = operation;
  dialog.dataset.siteId = String(site.id);
  document.getElementById("site-action-title").textContent = action.title;
  document.getElementById("site-action-name").textContent = site.name;
  document.getElementById("site-action-domain").textContent = site.domain;
  document.getElementById("site-action-description").textContent = action.description;
  document.getElementById("confirm-site-action").textContent = action.confirm;
  openDialog(dialog.id);
}

function submitSiteAction(event) {
  event.preventDefault();
  const dialog = event.currentTarget.closest("dialog");
  if (!dialog.open) return;
  const action = SITE_ACTIONS[dialog.dataset.operation];
  const id = Number(dialog.dataset.siteId);
  return siteDialogRequest(dialog.id, () => action.submit(id), action.pending);
}

async function resetSiteKey(id) {
  const {site, notice} = await writeSite(`/api/admin/sites/${id}/rotate-key`, { method: "POST" });
  if (Number(site.id) !== id || !site.public_key) throw new Error("无法读取新密钥，请刷新网站列表并重新获取统计代码");
  replaceSite(site);
  closeDialog("site-action-dialog");
  openTrackingCode(id, ["密钥已重置，请将新代码替换到网站上。", notice].filter(Boolean).join(" "));
}

async function deleteSite(id) {
  await api(`/api/admin/sites/${id}`, { method: "DELETE" });
  state.sites = state.sites.filter((site) => Number(site.id) !== id);
  if (Number(state.site?.id) === id) {
    state.site = null;
    if (state.sites.length) selectSite(Number(state.sites[0].id));
    else rememberSiteSelection();
  }
  closeDialog("site-action-dialog");
  closeDialog("site-config-dialog");
  toast("网站已删除");
  if (state.route === "sites") {
    await route({ hydrate: false });
    const next = document.getElementById("site-search") || document.querySelector('#content [data-action="open-add-site"]');
    next?.focus({ preventScroll: true });
  }
}

function syncClearDataButton(site) {
  const button = document.getElementById("open-clear-site-data");
  if (button) button.textContent = site?.clearing_at ? "查看清空进度" : "清空数据";
}

function stopClearDataPolling(view = state.clearDataView) {
  if (!view) return;
  view.read?.abort();
  view.read = null;
  window.clearTimeout(view.timer);
}

function closeClearDataView() {
  if (!state.clearDataView) return;
  stopClearDataPolling();
  state.clearDataView = null;
  const dialog = document.getElementById("clear-site-data-dialog");
  dialog.removeAttribute("aria-busy");
  if (dialog.open) dialog.close();
}

function currentClearDataView(view) {
  return view && state.clearDataView === view && !state.settingsSuspended && document.getElementById("clear-site-data-dialog").open;
}

function openClearSiteData(id, manage = false) {
  const site = state.sites.find((item) => Number(item.id) === Number(id));
  if (!site) return;
  closeClearDataView();
  const view = {site, manage: manage && site.can_manage !== false, job: null, following: Boolean(site.clearing_at), submitting: false};
  state.clearDataView = view;
  document.getElementById("clear-site-data-title").textContent = view.manage ? "清空统计数据" : "清空进度";
  document.getElementById("clear-data-site-name").textContent = site.name;
  document.getElementById("clear-data-confirmation").placeholder = site.domain;
  document.getElementById("clear-data-count").textContent = "";
  document.getElementById("clear-data-pause").hidden = true;
  closeDialog("site-config-dialog");
  openDialog("clear-site-data-dialog");
  return readClearDataJob(view);
}

function clearDataConfirmation(view, enabled) {
  view.canSubmit = enabled;
  const input = document.getElementById("clear-data-confirmation");
  const button = document.getElementById("confirm-clear-site-data");
  input.value = "";
  input.disabled = button.disabled = !enabled;
  document.getElementById("clear-data-fields").hidden = button.hidden = !enabled;
  button.textContent = view.job?.status === "failed" ? "确认重试清空" : "清空统计数据";
}

async function readClearDataJob(view, jobID) {
  if (!currentClearDataView(view) || view.submitting) return;
  stopClearDataPolling(view);
  const controller = new AbortController();
  view.read = controller;
  const status = document.getElementById("clear-data-status");
  document.getElementById("refresh-clear-data").hidden = true;
  if (!jobID) {
    clearDataConfirmation(view, false);
    status.textContent = "正在读取清空进度";
  }
  try {
    const response = await apiResponse(`/api/admin/sites/${view.site.id}/clear-data/${jobID || "latest"}`, {signal: controller.signal});
    const empty = !jobID && response.status === 204;
    const job = empty ? null : await response.json();
    if (controller.signal.aborted || !currentClearDataView(view)) return;
    if (!empty && (!job || (jobID && job.id !== jobID))) throw new Error("清空任务响应无效");
    showClearDataJob(view, job);
  } catch (error) {
    if (error.auth || controller.signal.aborted || !currentClearDataView(view)) return;
    clearDataConfirmation(view, false);
    status.textContent = error.message;
    document.getElementById("clear-data-count").textContent = "";
    document.getElementById("clear-data-pause").hidden = true;
    document.getElementById("refresh-clear-data").hidden = false;
    if (jobID && ![403, 404].includes(error.status)) {
      view.timer = window.setTimeout(() => readClearDataJob(view, jobID), 3000);
    }
  }
}

function showClearDataJob(view, job) {
  const labels = {preparing: "正在准备清空", scheduled: "等待执行", running: "正在清空", failed: "清空失败", complete: "清空完成"};
  if (job && (!(job.id > 0) || Number(job.site_id) !== Number(view.site.id) || !Object.hasOwn(labels, job.status))) {
    throw new Error("清空任务响应无效");
  }
  view.job = job;
  const active = ["preparing", "scheduled", "running"].includes(job?.status);
  const failed = job?.status === "failed";
  document.getElementById("clear-data-status").textContent = job ? labels[job.status] : "暂无清空任务";
  document.getElementById("clear-data-count").textContent = job ? `已处理 ${number(job.deleted_rows)} 条` : "";
  document.getElementById("clear-data-pause").hidden = !active;
  if (active || failed) view.following = true;
  clearDataConfirmation(view, view.manage && (failed || !job || (job.status === "complete" && !view.following)));
  if (job) {
    const wasPaused = Boolean(view.site.clearing_at);
    view.site.clearing_at = job.status === "complete" ? null : job.created_at;
    if (wasPaused && !view.site.clearing_at) completeSiteDataClear(view.site.id);
    else if (!wasPaused && view.site.clearing_at && state.route === "sites") loadSiteMetrics(view.site.id);
  }
  if (active) view.timer = window.setTimeout(() => readClearDataJob(view, job.id), 1000);
}

async function submitClearSiteData(event) {
  event.preventDefault();
  const view = state.clearDataView;
  if (!currentClearDataView(view) || !view.canSubmit || view.submitting) return;
  const dialog = document.getElementById("clear-site-data-dialog");
  const errorNode = dialog.querySelector(".form-error");
  const confirmation = document.getElementById("clear-data-confirmation").value.trim();
  if (confirmation.toLowerCase() !== view.site.domain.trim().toLowerCase()) {
    errorNode.textContent = "请输入完整网站域名以确认清空";
    return;
  }
  const body = {confirmation};
  if (view.job?.status === "failed") body.retry_job_id = view.job.id;
  view.submitting = true;
  view.following = true;
  dialog.setAttribute("aria-busy", "true");
  const button = document.getElementById("confirm-clear-site-data");
  button.disabled = true;
  button.textContent = "正在提交";
  errorNode.textContent = "";
  try {
    const job = await api(`/api/admin/sites/${view.site.id}/clear-data`, {method: "POST", body: JSON.stringify(body)});
    if (!currentClearDataView(view)) return;
    if (!job?.id) throw new Error("未收到清空任务编号");
    showClearDataJob(view, job);
    return;
  } catch (error) {
    if (error.auth || !currentClearDataView(view)) return;
    errorNode.textContent = error.message;
    if (error.status === 403) view.manage = false;
  } finally {
    view.submitting = false;
    if (state.clearDataView === view) dialog.removeAttribute("aria-busy");
  }
  // 响应丢失时只读取最近的任务，不自动重发清空请求。
  return readClearDataJob(view);
}

function completeSiteDataClear(siteID) {
  if (state.route === "sites") loadSiteMetrics(siteID);
  else if (ROUTES[state.route].type === "report" && Number(state.site?.id) === Number(siteID)) {
    stopReportRequest();
    state.payloadKey = "";
    loadReport();
  }
}

async function siteDialogRequest(id, request, pendingLabel = "正在保存…") {
  const dialog = document.getElementById(id);
  if (dialog.getAttribute("aria-busy") === "true") return;
  const controls = dialog.querySelectorAll("button, input, select");
  const submit = dialog.querySelector('button[type="submit"]');
  const label = submit.textContent;
  const errorNode = dialog.querySelector(".form-error");
  errorNode.textContent = "";
  dialog.setAttribute("aria-busy", "true");
  submit.textContent = pendingLabel;
  controls.forEach((control) => { control.disabled = true; });
  try {
    await request();
  } catch (error) {
    if (!error.auth) errorNode.textContent = error.message;
  } finally {
    dialog.removeAttribute("aria-busy");
    submit.textContent = label;
    controls.forEach((control) => { control.disabled = false; });
    if (dialog.open) submit.focus();
  }
}

function replaceSite(site) {
  const index = state.sites.findIndex((item) => Number(item.id) === Number(site.id));
  if (index >= 0) state.sites[index] = site;
  if (Number(state.site?.id) === Number(site.id)) {
    const timezoneChanged = state.site.timezone !== site.timezone;
    state.site = site;
    if (timezoneChanged && state.preset !== "custom") setPreset(state.preset, false);
  }
  populateSiteChrome();
}

async function copyTrackingCode() {
  const code = document.getElementById("tracking-code");
  const status = document.getElementById("code-copy-status");
  try {
    await navigator.clipboard.writeText(code.textContent);
    status.textContent = "统计代码已复制。";
  } catch {
    const range = document.createRange();
    range.selectNodeContents(code);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    status.textContent = "已选中统计代码，请手动复制。";
  }
}

function downloadTracker() {
  const blob = new Blob([document.getElementById("tracking-code").textContent], { type: "text/html;charset=utf-8" });
  downloadFile(blob, `${state.trackingSite?.domain || "gostat"}-tracking-code.html`);
}

function downloadFile(file, filename) {
  const url = URL.createObjectURL(file);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function writeSiteMetricRow(row, entry, updatedAt) {
  const today = entry?.today;
  for (const cell of row.querySelectorAll("[data-metric]")) {
    const key = cell.dataset.metric;
    cell.textContent = number(key.startsWith("yesterday_") ? entry?.yesterday?.[key.slice(10)] : today?.[key]);
  }
  if (SITE_TOTAL_METRICS.every(key => Number.isFinite(today?.[key]))) siteDailyMetrics.set(row, { today, updatedAt });
  else siteDailyMetrics.delete(row);
}

function* siteMetricBatches(sites) {
  // 保留未发出行的表格顺序，搜索变化时可重新优先取匹配行。
  const pending = new Set(sites);
  while (pending.size > SITE_METRICS_FIRST_BATCH_SIZE) {
    const search = state.siteSearch;
    const query = search.trim().toLowerCase();
    let ordered = [...pending];
    let size = SITE_METRICS_FIRST_BATCH_SIZE;
    if (query) {
      const visible = [], hidden = [];
      for (const site of ordered) (siteSearchText(site).includes(query) ? visible : hidden).push(site);
      ordered = visible.concat(hidden);
      size = visible.length ? Math.min(visible.length, SITE_METRICS_FIRST_BATCH_SIZE) : SITE_METRICS_BATCH_SIZE;
    }
    for (let next = 0; next < ordered.length && search === state.siteSearch;) {
      const batch = ordered.slice(next, next + size);
      for (const site of batch) pending.delete(site);
      next += batch.length;
      size = SITE_METRICS_BATCH_SIZE;
      yield batch;
    }
  }
  if (pending.size) yield [...pending];
}

function siteMetricsView() {
  const status = document.getElementById("site-metrics-status");
  const retry = document.querySelector('[data-action="retry-site-metrics"]');
  const rows = new Map(Array.from(document.querySelectorAll("[data-site-row]"), row => [row.dataset.siteRow, row]));
  return {status, retry, rows};
}

function loadSiteMetrics(invalidateSiteID) {
  const view = siteMetricsView();
  if (!view.status || !view.retry || (view.retry.disabled && invalidateSiteID == null)) return;
  if (invalidateSiteID != null) {
    const row = view.rows.get(String(invalidateSiteID));
    if (row) writeSiteMetricRow(row, null);
    updateSiteTotals({});
  }
  const pending = state.sites.filter(site => {
    const row = view.rows.get(String(site.id));
    return row && !siteDailyMetrics.has(row);
  });
  return readSiteMetrics(pending, view);
}

async function readSiteMetrics(sites, view) {
  const batches = siteMetricBatches(sites);
  siteMetricsController?.abort();
  const controller = new AbortController();
  siteMetricsController = controller;
  const active = () => !controller.signal.aborted && (!view || view.status.isConnected);
  const read = async () => {
    for (const batch of batches) {
      if (!active()) return;
      try {
        const query = new URLSearchParams({ site_ids: batch.map(site => site.id).join(",") });
        const payload = await api(`/api/admin/v2/site-metrics?${query}`, { signal: controller.signal });
        if (!active()) return;
        const entries = new Map(payload.sites.map(entry => [String(entry.site_id), entry]));
        const instant = payload.updated_at;
        const updatedAt = typeof instant === "string" && /T\d{2}:\d{2}.*(?:Z|[+-]\d{2}:\d{2})$/i.test(instant)
          ? Date.parse(instant) : NaN;
        for (const site of batch) {
          const id = String(site.id);
          writeSiteMetricRow(view.rows.get(id), entries.get(id), updatedAt);
        }
      } catch (error) {
        if (error.auth) controller.abort();
      }
    }
  };
  // 首批只依赖已授权的站点列表，可以和建表并行；响应在当前同步渲染完成后才会写入。
  const loading = Promise.all(Array.from({ length: SITE_METRICS_CONCURRENCY }, read));
  if (!view) {
    renderSitesView();
    view = siteMetricsView();
  }
  const {status, retry, rows} = view;
  retry.disabled = true;
  retry.hidden = true;
  status.textContent = "正在加载今日流量";
  await loading;
  if (siteMetricsController === controller) siteMetricsController = null;
  if (!active()) return;
  let failed = 0;
  for (const row of rows.values()) if (!siteDailyMetrics.has(row)) failed++;
  const totals = {};
  let cutoffLabel = "";
  if (!failed) {
    let earliest = Infinity;
    for (const key of SITE_TOTAL_METRICS) totals[key] = 0;
    for (const row of rows.values()) {
      const { today, updatedAt } = siteDailyMetrics.get(row);
      for (const key of SITE_TOTAL_METRICS) totals[key] += today[key];
      // 任一行缺少有效时间时，NaN 会让全站截止时间保持为空。
      earliest = Math.min(earliest, updatedAt);
    }
    if (Number.isFinite(earliest)) {
      cutoffLabel = `统计截止时间 ${formatFullDateTime(new Date(earliest))}（${state.site?.timezone || "Asia/Shanghai"}）`;
    }
  }
  updateSiteTotals(totals);
  status.textContent = failed ? `${number(failed)} 个网站的今日数据未能读取，暂不显示全部网站汇总。` : cutoffLabel;
  retry.hidden = !failed;
  retry.disabled = false;
}

function updateSiteTotals(totals) {
  for (const metric of SITE_TOTAL_METRICS) {
    const target = document.getElementById(`site-total-${metric}`);
    if (target) target.textContent = number(totals[metric]);
  }
}

function startReportRefresh(route) {
  stopRealtime();
  state.realtimeTimer = window.setInterval(() => {
    if (!document.hidden && state.route === route && !state.reportPending) loadReport();
  }, route === "spider" ? 5000 : 30000);
}

function stopRealtime() {
  if (state.realtimeTimer) window.clearInterval(state.realtimeTimer);
  state.realtimeTimer = null;
}

function setSidebar(open, restoreFocus = false) {
  const sidebar = document.getElementById("sidebar");
  const button = document.getElementById("mobile-menu-button");
  const scrim = document.getElementById("nav-scrim");
  const wasOpen = sidebar.classList.contains("open");
  open = open && mobileNavigation.matches;
  sidebar.classList.toggle("open", open);
  scrim.classList.toggle("open", open);
  document.body.classList.toggle("navigation-open", open);
  button.setAttribute("aria-expanded", String(open));
  button.setAttribute("aria-label", open ? "关闭菜单" : "打开菜单");
  scrim.tabIndex = open ? 0 : -1;
  if (open) {
    closeSiteMenu();
    sidebar.querySelector(".mobile-product-nav a")?.focus({ preventScroll: true });
  } else if (wasOpen && restoreFocus) {
    button.focus();
  }
}

function renderLoading(message) {
  document.getElementById("content").innerHTML = `<div class="page-loader" role="status"><span class="loader-ring" aria-hidden="true"></span><span>${escapeHtml(message)}</span></div>`;
}

function panelHeading(title, subtitle) {
  return `<div class="panel-title"><div><h2>${escapeHtml(title)}</h2><span>${escapeHtml(subtitle)}</span></div></div>`;
}

function todayTrafficTable(values, missing = {}) {
  const rows = [
    ["today", "今日", values.today],
    ["yesterday", "昨日", values.yesterday],
    ["forecast", "预计今日", values.forecast],
    ["yesterday_at_now", "昨日此时", values.yesterdayAtNow],
  ];
  const columns = [
    ["uv", "访客数（UV）", "number"],
    ["ip", "独立 IP", "number"],
    ["pv", "浏览量（PV）", "number"],
    ["sessions", "访问次数", "number"],
    ["bounce_rate", "跳出率", "percent"],
    ["avg_duration", "平均访问时长", "duration"],
  ];
  const gaps = new Map();
  for (const [key, label] of rows) {
    const reason = missing[`overview.${key}`];
    if (reason) gaps.set(reason, [...(gaps.get(reason) || []), label]);
  }
  return `<div class="today-traffic-grid"><div class="today-traffic-grid-head"><span>时间</span>${columns.map(([, label, , short]) => `<span>${escapeHtml(short || label)}</span>`).join("")}</div>
    ${rows.map(([key, label, data]) => `<div class="today-traffic-grid-row" data-traffic-row="${key}"><span class="today-traffic-period">${escapeHtml(label)}</span>${columns.map(([field, label, type]) => `<div class="today-traffic-value" data-field="${field}"><span>${escapeHtml(label)}</span><strong>${trafficValue(field === "bounce_rate" && !data?.bounce_rate_available ? null : data?.[field], type)}</strong></div>`).join("")}</div>`).join("")}
  </div><div class="traffic-metric-note"><span><b>UV</b>按匿名访客 ID 去重</span><span><b>IP</b>按网络出口地址去重</span><span><b>访问次数</b>按 30 分钟无活动分会话</span></div>${[...gaps].map(([reason, labels]) => unavailableNote(reason, labels.join("、"))).join("")}`;
}

function trafficValue(value, type) {
  if (value == null || !Number.isFinite(Number(value))) return "—";
  if (type === "percent") return `${(Number(value || 0) * 100).toFixed(0)}%`;
  if (type === "duration") return durationClock(value);
  return number(value);
}

function durationClock(seconds) {
  const value = Math.max(0, Math.round(Number(seconds || 0) * 10) / 10);
  if (value < 60) return `${value.toFixed(1)} 秒`;
  const hours = Math.floor(value / 3600);
  const minutes = Math.floor(value % 3600 / 60);
  const remainder = Math.floor(value % 60);
  if (hours > 0) return `${hours} 小时 ${minutes} 分 ${remainder} 秒`;
  return `${minutes} 分 ${remainder} 秒`;
}

function paginationCount(summary) {
  return `<div class="pagination"><span class="pagination-summary">${escapeHtml(summary)}</span></div>`;
}

function emptyPageNotice(hasNext) {
  return `<div class="table-empty-state"><strong>本页没有匹配记录</strong><span>${hasNext ? "仍有明细可继续查询。" : "可返回之前的页码，或调整筛选条件。"}</span></div>`;
}

function reportPageCount(total) {
  return Number.isSafeInteger(total) && total >= 0 ? Math.max(1, Math.ceil(total / REPORT_PAGE_SIZE)) : null;
}

function paginationBar({scope, label, page, pages, summary, className, hasPrevious, hasNext, firstLink = false}) {
  const max = Math.min(pages ?? MAX_REPORT_PAGE, MAX_REPORT_PAGE);
  const previous = Math.min(max, (page || 1) - 1);
  const button = (forward) => {
    const name = forward ? "下一页" : firstLink ? "返回首页" : scope !== "visits" && previous < page - 1 ? `返回第 ${previous} 页` : "上一页";
    const target = scope === "visits" ? (forward ? "next" : "previous") : forward ? page + 1 : previous;
    return `<button class="outline-button pagination-arrow" type="button" title="${name}" aria-label="${name}" data-${scope}-page="${target}"${(forward ? hasNext : hasPrevious) ? "" : " disabled"}>${navIcon(forward ? "next" : firstLink ? "first" : "previous")}</button>`;
  };
  const position = page == null ? "当前页" : `第 ${number(page)}${pages != null && page <= pages ? ` / ${number(pages)}` : ""} 页`;
  return `<nav class="pagination ${className}" data-pager="${scope}" aria-label="${escapeAttr(label)}分页">
    <span class="pagination-summary">${escapeHtml(summary)}${pages > MAX_REPORT_PAGE ? ` · 最多可跳至第 ${MAX_REPORT_PAGE} 页` : ""}</span>
    <div class="pagination-controls">${button(false)}<span class="pagination-position" aria-current="page">${position}</span>${button(true)}
      <form class="pagination-jump" data-page-jump="${scope}" aria-label="${escapeAttr(label)}跳页">
        <input type="number" inputmode="numeric" name="page" min="1" max="${max}" step="1" required autocomplete="off" placeholder="页码" aria-label="${escapeAttr(label)}目标页码" title="请输入 1 至 ${max} 的整数">
        <button class="outline-button" type="submit">跳转</button>
      </form>
    </div></nav>`;
}

function numberedPagination({scope, label, count, total, page, prefix = "", unit = "条", className = "", truncated = false, hideSingle = false}) {
  const pages = reportPageCount(total);
  const hasPrevious = page > 1;
  const hasNext = page < MAX_REPORT_PAGE && (pages == null ? count === REPORT_PAGE_SIZE : page < pages);
  if (!hasPrevious && !hasNext) {
    if (!count || hideSingle) return "";
    return paginationCount(`${prefix}${truncated ? "已列出" : "共"} ${number(count)} ${unit}`);
  }
  const first = (page - 1) * REPORT_PAGE_SIZE + 1;
  const shown = count ? `第 ${number(first)}–${number(first + count - 1)} ${unit}` : "此页无记录";
  const summary = `${prefix}${shown}${pages == null ? "" : ` · ${truncated ? "已列出" : "共"} ${number(total)} ${unit}`}`;
  return paginationBar({scope, label, page, pages, summary, className, hasPrevious, hasNext});
}

function reportPagination(count, route, total, domain = "") {
  if (!isPaginatedReport(route.report)) return count ? paginationCount(`显示 ${number(count)} 条${route.report === "spider" ? " · 最多 100 条" : ""}`) : "";
  const label = domain ? `${domain} 下的域名` : route.label;
  return numberedPagination({scope: "report", label, count, total, page: state.page, prefix: domain ? `${label} · ` : "",
    className: domain ? "domain-child-pagination" : "report-pagination", hideSingle: Boolean(domain)});
}

function domainRootPagination(payload) {
  return numberedPagination({scope: "root", label: "顶级域名", count: payload.domain_roots?.length || 0, total: payload.domain_roots_total,
    page: payload.domain_root_page || state.rootPage, prefix: "顶级域名", unit: "个", className: "domain-root-pagination", truncated: payload.domain_roots_truncated});
}

function dimensionLabel(key) {
  return {
    source: "来源分类", source_type: "来源分类", search_keyword: "搜索词", source_domain: "来路域名", source_path: "来路页面", page: "页面", landing: "入口页面", region: "省份 / 地区", browser: "浏览器", device: "客户端类型", os: "操作系统", visitor: "访客类型", loyalty: "访问次数分桶", activity: "活跃天数分桶", isp: "运营商", language: "页面语言", resolution: "屏幕分辨率", ip: "IP 地址", spider: "蜘蛛/爬虫", keyword: "搜索词", recent_search: "最近搜索", source_rise: "来源升降榜", engine: "搜索引擎", external: "来路域名", internal: "来路页面", domain: "受访域名",
  }[key] || "名称";
}

function metricLabel(key) {
  return {
    ip: "独立 IP",
    uv: "访客数（UV）",
    pv: "浏览量（PV）",
    visits: "访问次数",
    crawler_types: "蜘蛛/爬虫种类",
    crawl_count: "抓取次数",
    crawl_pages: "抓取页面数",
    crawler_ips: "独立爬虫 IP",
    active_days: "活跃天数",
  }[key] || key;
}

function visitorLabel() {
  return { all: "全部访客", new: "新访客", old: "老访客" }[state.visitor];
}

function visitorTypeName(type) {
  if (type === "new") return "新访客";
  if (type === "old") return "老访客";
  return "未知";
}

function visitorTypeBadge(type) {
  const style = type === "new" || type === "old" ? " " + type : "";
  return `<span class="visitor-type${style}">${visitorTypeName(type)}</span>`;
}

function rangeLabel() {
  return state.range.start === state.range.end ? state.range.start : `${state.range.start} 至 ${state.range.end}`;
}

function unavailableNote(reason, label = "当前筛选") {
  if (!reason) return "";
  if (reason === "spider_rollup_building") return '<p class="metric-data-note" role="status">正在汇总已记录的蜘蛛访问，完成后自动显示。</p>';
  if (reason === "spider_retention") return '<p class="metric-data-note" role="status">所选日期已超出蜘蛛统计的保存周期。</p>';
  if (reason === "spider_hot_unavailable") return '<p class="metric-data-note" role="status">暂时无法读取实时抓取数据，本时段尚无可展示的已落库记录。</p>';
  const detail = reason === "detail_coverage_unavailable" ? "该时段的明细覆盖不足" :
    reason === "joint_dimension_unavailable" ? "所选周期缺少该筛选组合的统计，可缩短日期范围或减少筛选条件" : "该时段缺少所需统计";
  return `<p class="metric-data-note" role="status">${escapeHtml(label)}的数据不可用。${detail}。</p>`;
}

function periodCountNote(coverage, rows, label = "所选周期") {
  if (!coverage) return "";
  if (coverage.accuracy === "unavailable") return unavailableNote(coverage.reason || "unavailable", label);
  const notes = [];
  if (coverage.state === "partial") notes.push("仅覆盖可追溯的数据");
  if (coverage.reason === "archived_ip") notes.push("独立 IP 包含历史归档估算");
  else if (coverage.reason === "daily_cohort_estimate") notes.push("跨日新老访客按每日新增人数与周期 UV 估算");
  else if (coverage.accuracy === "estimated") notes.push("去重指标为估算值");
  if (rows?.some((row) => row.accuracy === "estimated")) notes.push("部分明细为估算值");
  if (!notes.length) return "";
  const range = coverage.start && coverage.end && coverage.start !== coverage.end
    ? `（${formatDateTime(coverage.start)} 至 ${formatDateTime(coverage.end)} 前）` : "";
  return `<p class="metric-data-note">${escapeHtml(label + range)}：${notes.join("，")}。</p>`;
}

function bucketLabel(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return String(value);
  return siteHourFormat().format(date);
}

function trendBucketLabel(start, end) {
  const startDate = new Date(start);
  const endDate = new Date(end);
  if (Number.isNaN(startDate.valueOf())) return String(start || "");
  const timeZone = state.site?.timezone || "Asia/Shanghai";
  if (!Number.isNaN(endDate.valueOf()) && endDate - startDate >= 20 * 60 * 60 * 1000) {
    return siteShortDateFormat(timeZone).format(startDate);
  }
  const label = bucketLabel(start);
  if (endDate - startDate === 60 * 60 * 1000 && hasAdjacentTimezoneOffset(startDate, timeZone)) {
    return `${label} ${timezoneOffsetLabel(startDate, timeZone)}`;
  }
  return label;
}

function hasAdjacentTimezoneOffset(date, timeZone) {
  const offset = timezoneOffsetLabel(date, timeZone);
  return [-1, 1].some((direction) => timezoneOffsetLabel(new Date(date.valueOf() + direction * 60 * 60 * 1000), timeZone) !== offset);
}

function timezoneOffsetLabel(date, timeZone) {
  return siteOffsetFormat(timeZone).formatToParts(date)
    .find((part) => part.type === "timeZoneName")?.value || "GMT";
}

function number(value) {
  if (value === undefined || value === null || value === "") return "—";
  const numeric = Number(value);
  return Number.isFinite(numeric) ? metricNumber.format(numeric) : "—";
}

function percent(value) {
  if (value === undefined || value === null || value === "") return "—";
  const numeric = Number(value);
  return Number.isFinite(numeric) ? `${(numeric * 100).toFixed(2)}%` : "—";
}

function payloadTime() {
  return formatDateTime(state.payload?.updated_at) || "未提供";
}

function formatDateTime(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return "";
  return siteDateTimeFormat().format(date);
}

function formatFullDateTime(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return "";
  const parts = siteFullDateTimeFormat().formatToParts(date);
  const valueByType = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  return `${valueByType.year}-${valueByType.month}-${valueByType.day} ${valueByType.hour}:${valueByType.minute}:${valueByType.second}`;
}

function validDate(value) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value || "")) return false;
  const date = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(date.valueOf()) && date.toISOString().slice(0, 10) === value;
}

function validRange(start, end) {
  return validDate(start) && validDate(end) && start <= end && Date.parse(end) - Date.parse(start) < 366 * 86400000;
}

function shiftDate(value, days) {
  const date = new Date(`${value}T00:00:00Z`);
  date.setUTCDate(date.getUTCDate() + days);
  return date.toISOString().slice(0, 10);
}

async function apiResponse(url, options = {}) {
  const headers = { Accept: "application/json", ...(options.headers || {}) };
  if (options.body) headers["Content-Type"] = "application/json";
  const method = (options.method || "GET").toUpperCase();
  if (!["GET", "HEAD", "OPTIONS"].includes(method)) {
    const csrf = readCookie("gostat_csrf");
    if (csrf) headers["X-CSRF-Token"] = csrf;
  }
  let response;
  try {
    response = await fetch(url, { ...options, headers, credentials: "same-origin", cache: "no-store" });
  } catch (error) {
    if (options.signal?.aborted) throw error;
    throw new Error("无法连接统计服务");
  }
  options.signal?.throwIfAborted();
  if (response.status === 401) {
    renderSignedOutState("登录已过期", "为避免暴露后台登录后缀，页面不会自动跳转。请打开您保存的后台登录地址。");
    const error = new Error("登录已过期");
    error.auth = true;
    throw error;
  }
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    options.signal?.throwIfAborted();
    if (response.status === 403 && state.deploymentAdmin && (body.error === "deployment_admin_required" ||
        (method === "GET" && /^\/api\/admin\/(?:global-settings|runtime-settings|runtime-status|ipdb-updates|retention-jobs)(?:\/|$)/.test(url)))) {
      state.deploymentAdmin = false;
      updateSettingsLink();
      if (state.route === "settings") navigate("account", {replace: true});
    }
    const requestID = body.request_id ? `（请求编号：${body.request_id}）` : "";
    const error = new Error((body.message || body.error || `请求失败（${response.status}）`) + requestID);
    error.status = response.status;
    error.body = body;
    throw error;
  }
  return response;
}

async function api(url, options) {
  // 登出时服务端可能已经提交写操作，但随后到达的响应不能恢复旧会话的界面。
  const generation = state.sessionGeneration;
  try {
    const response = await apiResponse(url, options);
    const result = response.status === 204 ? {} : await response.json();
    if (generation === state.sessionGeneration) return result;
  } catch (error) {
    if (error.auth || generation === state.sessionGeneration) throw error;
  }
  const error = new Error("登录会话已结束");
  error.auth = true;
  throw error;
}

function readCookie(name) {
  const item = document.cookie.split(";").map((value) => value.trim()).find((value) => value.startsWith(`${name}=`));
  if (!item) return "";
  const value = item.slice(name.length + 1);
  try {
    return decodeURIComponent(value);
  } catch (_) {
    return value;
  }
}

async function logout(event) {
  event.preventDefault();
  const button = event.currentTarget;
  if (button.disabled) return;
  button.disabled = true;
  try {
    await api("/api/auth/logout", { method: "POST" });
    renderSignedOutState("已退出登录", "如需继续使用，请打开您保存的后台登录地址。");
  } catch (error) {
    button.disabled = false;
    if (!error.auth) toast(`退出失败。${error.message}`, true);
  }
}

function toast(message, error = false) {
  const node = document.getElementById("toast");
  node.textContent = message;
  node.className = `toast show${error ? " error" : ""}`;
  window.clearTimeout(toast.timer);
  toast.timer = window.setTimeout(() => { node.className = "toast"; }, 2800);
}

function escapeHtml(value) {
  return String(value ?? "").replace(/[&<>"']/g, (character) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[character]));
}

function escapeAttr(value) {
  return escapeHtml(value);
}
