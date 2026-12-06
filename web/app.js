"use strict";

const ROUTES = {
  sites: { label: "网站列表", type: "sites" },
  overview: { label: "网站概况", type: "report", report: "overview", group: "overview" },
  realtime: { label: "实时访客", type: "report", report: "realtime", group: "traffic" },
  visits: { label: "访问明细", type: "report", report: "visits", group: "traffic" },
  trend: { label: "趋势分析", type: "report", report: "trend", group: "traffic" },
  "source-overview": { label: "来源概况", type: "report", report: "source", group: "source" },
  "source-summary": { label: "来源汇总", type: "report", report: "source", group: "source" },
  engine: { label: "搜索引擎", type: "report", report: "engine", group: "source" },
  external: { label: "外部链接", type: "report", report: "external", group: "source" },
  keywords: { label: "关键词", type: "report", report: "keyword", group: "source" },
  pages: { label: "受访页面", type: "report", report: "page", group: "content" },
  landing: { label: "入口页面", type: "report", report: "landing", group: "content" },
  domains: { label: "受访域名", type: "report", report: "domain", group: "content" },
  browser: { label: "浏览器", type: "report", report: "browser", group: "visitor" },
  device: { label: "客户端", type: "report", report: "device", group: "visitor" },
  os: { label: "操作系统", type: "report", report: "os", group: "visitor" },
  visitor: { label: "新老访客", type: "report", report: "visitor", group: "visitor" },
  region: { label: "区域分布", type: "report", report: "region", group: "visitor" },
  isp: { label: "运营商", type: "report", report: "isp", group: "visitor" },
  language: { label: "语言", type: "report", report: "language", group: "visitor" },
  resolution: { label: "分辨率", type: "report", report: "resolution", group: "visitor" },
  ip: { label: "IP 地址", type: "report", report: "ip", group: "visitor" },
  spider: { label: "蜘蛛统计", type: "report", report: "spider", group: "spider" },
  export: { label: "导出数据", type: "export" },
  settings: { label: "设置", type: "settings" },
  account: { label: "账号设置", type: "settings" },
};

const NAV = [
  { id: "overview", label: "网站概况", items: [["overview", "网站概况"]] },
  { id: "traffic", label: "流量分析", items: [["realtime", "实时访客"], ["visits", "访问明细"], ["trend", "趋势分析"]] },
  { id: "source", label: "来源分析", items: [["source-overview", "来源概况"], ["source-summary", "来源汇总"], ["engine", "搜索引擎"], ["external", "外部链接"], ["keywords", "关键词"]] },
  { id: "content", label: "访问分析", items: [["pages", "受访页面"], ["landing", "入口页面"], ["domains", "受访域名"]] },
  { id: "visitor", label: "访客分析", items: [["browser", "浏览器"], ["device", "客户端"], ["os", "操作系统"], ["visitor", "新老访客"], ["region", "区域分布"], ["isp", "运营商"], ["language", "语言"], ["resolution", "分辨率"], ["ip", "IP 地址"]] },
  { id: "spider", label: "蜘蛛统计", items: [["spider", "蜘蛛统计"]] },
  { id: "export", label: "导出数据", items: [["export", "导出数据"]] },
];

const LEGACY_ROUTES = {
  "/visits": "visits", "/overview": "overview", "/realtime": "realtime", "/online": "realtime",
  "/trend": "trend", "/compare": "trend", "/source": "source-overview",
  "/engine": "engine", "/keyword": "keywords", "/search": "keywords",
  "/external": "external", "/page": "pages", "/pages": "pages",
  "/landing": "landing", "/domain": "domains", "/domains": "domains",
  "/region": "region", "/regions": "region", "/visitor": "visitor",
  "/new_visitors": "visitor", "/new-visitors": "visitor", "/settings": "settings",
};

const REPORT_PRESENTATION = {
  "source-overview": { panel: "来源分类", dimension: "来源分类", description: "按直接访问、搜索引擎、外部链接和站内跳转归类。", empty: "当前周期没有来源分类数据" },
  "source-summary": { panel: "来源分类汇总", dimension: "来源分类", description: "汇总各来源分类的访问次数、访客与独立 IP。", empty: "当前周期没有来源汇总数据" },
  engine: { panel: "搜索引擎来源", dimension: "搜索引擎", description: "按识别到的搜索引擎统计自然搜索访问。", empty: "当前周期没有搜索引擎来源" },
  external: { panel: "外部来路域名", dimension: "外部来路域名", description: "按外部来源域名统计访问次数、访客与独立 IP。", empty: "当前周期没有外部链接来源" },
  keywords: { panel: "搜索关键词", dimension: "搜索关键词", description: "展示来源 URL 中能够可靠识别的搜索词。", empty: "当前周期没有可识别的搜索词" },
  pages: { panel: "页面访问明细", dimension: "页面", description: "页面标题用于识别内容，完整 URL 用于定位页面。", empty: "当前周期没有被访问的页面" },
  landing: { panel: "入口页面明细", dimension: "入口页面 URL", description: "按每次访问的入口页面汇总访问次数、访客与浏览量。", empty: "当前周期没有入口页面数据" },
  domains: { panel: "受访域名明细", dimension: "受访域名", description: "同一网站绑定多个域名时，可按受访域名分别查看。", empty: "当前周期没有受访域名数据" },
  browser: { panel: "浏览器分布", dimension: "浏览器", description: "按浏览器识别结果统计访问与访客。", empty: "当前周期没有浏览器数据" },
  device: { panel: "客户端类型分布", dimension: "客户端类型", description: "按计算机、手机、平板等客户端类型统计。", empty: "当前周期没有客户端数据" },
  os: { panel: "操作系统分布", dimension: "操作系统", description: "按客户端操作系统统计访问与访客。", empty: "当前周期没有操作系统数据" },
  visitor: { panel: "新老访客构成", dimension: "访客类型", description: "新访客按首次有效访问归属，老访客按历史首次访问判断。", empty: "当前周期没有新老访客数据" },
  region: { panel: "地区分布", dimension: "省份 / 地区", description: "地区来自 IP 库解析结果，同一地区内的 IP 独立去重。", empty: "当前周期没有地区数据" },
  isp: { panel: "运营商分布", dimension: "运营商", description: "运营商来自 IP 库解析结果。", empty: "当前周期没有运营商数据" },
  language: { panel: "页面语言分布", dimension: "页面语言", description: "语言来自浏览器上报的页面语言。", empty: "当前周期没有语言数据" },
  resolution: { panel: "屏幕分辨率分布", dimension: "屏幕分辨率", description: "分辨率来自客户端上报的屏幕尺寸。", empty: "当前周期没有分辨率数据" },
  ip: { panel: "IP 访问明细", dimension: "IP 地址", description: "展示访问 IP、国家/地区、省/州/邦、运营商及对应 PV、UV。", empty: "当前周期没有 IP 访问数据" },
  spider: { panel: "蜘蛛/爬虫统计", dimension: "蜘蛛/爬虫", description: "仅展示机器抓取数据，不纳入网站真实流量与访客统计。", empty: "当前周期没有蜘蛛或爬虫访问数据" },
};

const state = {
  initialized: false,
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
  realtimeWindow: 5,
  realtimeFilters: {},
  realtimeDetailKey: null,
  visitsCursor: "",
  visitsCursorHistory: [""],
  payload: null,
  payloadKey: "",
  reportPending: false,
  reportRequest: null,
  page: 1,
  requestID: 0,
  expanded: new Set(["traffic", "source", "visitor"]),
  realtimeTimer: null,
  trackingSite: null,
  configSiteID: null,
  baseURL: window.location.origin,
  globalSettings: null,
  retentionJob: null,
  runtimeSettings: null,
  ipdbUpdate: null,
  ipdbTimer: null,
  settingsSuspended: false,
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
  stopRealtime();
  clearTimeout(state.ipdbTimer);
});
window.addEventListener("pageshow", (event) => {
  state.settingsSuspended = false;
  if (event.persisted && state.route === "realtime") loadReport();
  if (event.persisted && state.route === "settings") {
    refreshIPDBStatus(document.getElementById("ipdb-update-panel"), state.ipdbUpdate);
    return showRetentionJob();
  }
});

const REPORT_PAGE_SIZE = 20;
const MAX_REPORT_PAGE = 500;
const SITE_METRICS_CONCURRENCY = 4;
const metricNumber = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 0 });

async function init() {
  populateTimezoneSelects();
  try {
    const bootstrap = await api("/api/admin/bootstrap");
    state.sites = Array.isArray(bootstrap.sites) ? bootstrap.sites : [];
    state.account = bootstrap.user || null;
    state.deploymentAdmin = bootstrap.deployment_admin === true;
    const settingsLink = document.getElementById("settings-link");
    const settingsRoute = state.deploymentAdmin ? "settings" : "account";
    settingsLink.href = routeURL(settingsRoute);
    settingsLink.dataset.route = settingsRoute;
    settingsLink.title = state.deploymentAdmin ? "打开全局设置" : "打开账号设置";
    state.baseURL = bootstrap.base_url || window.location.origin;
    let saved;
    try { saved = Number(localStorage.getItem("gostat.site")); } catch (_) {}
    state.site = state.sites.find((site) => Number(site.id) === saved) || state.sites[0] || null;
    populateSiteChrome();
    state.initialized = true;
    await route();
  } catch (error) {
    if (!error.auth) renderPageState("error", "无法读取网站", error.message, "重新加载", init);
  }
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
    button.addEventListener("click", () => closeDialog(button.dataset.closeDialog));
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
  document.getElementById("rotate-site-key").addEventListener("click", rotateSiteKey);
  document.getElementById("delete-site").addEventListener("click", deleteSite);
  document.getElementById("account-name").title = "打开账号设置";
  document.getElementById("content").addEventListener("click", handleWorkspaceClick);
  document.getElementById("content").addEventListener("submit", handleWorkspaceSubmit);
  document.getElementById("content").addEventListener("change", handleTrendControlChange);
  document.getElementById("content").addEventListener("pointermove", handleChartPointer);
  document.getElementById("content").addEventListener("pointerdown", handleChartPointer);
  document.getElementById("content").addEventListener("pointerout", handleChartPointerOut);
  document.getElementById("content").addEventListener("focusin", handleChartFocusIn);
  document.getElementById("content").addEventListener("focusout", handleChartFocusOut);
  document.getElementById("content").addEventListener("keydown", handleChartKeydown);
  document.getElementById("content").addEventListener("input", (event) => {
    if (event.target.id === "site-search") filterSites();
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
  if (!event.target.closest('[data-action="open-add-site"]')) return;
  closeSiteMenu();
  openAddSite();
}

async function route(options = {}) {
  if (!state.initialized) return;
  state.requestID++;
  state.reportRequest?.abort();
  stopRealtime();
  clearTimeout(state.ipdbTimer);
  setSidebar(false);
  closeSiteMenu();
  if (options.hydrate !== false) hydrateFromURL();
  const path = window.location.pathname.replace(/\/+$/, "") || "/";
  let key = LEGACY_ROUTES[path] || "sites";
  if (path.startsWith("/analysis/")) {
    key = path.split("/").pop();
  } else if (path.startsWith("/settings/")) {
    const subpath = path.slice("/settings/".length).split("/").filter(Boolean).pop() || "account";
    key = subpath === "general" ? "settings" : subpath;
  }
  if (["retention", "filterip", "filterkw"].includes(key)) {
    history.replaceState(null, "", `/settings/general${window.location.search}${window.location.hash}`);
    key = "settings";
  }
  if (key === "settings" && !state.deploymentAdmin) {
    key = "account";
    history.replaceState(null, "", routeURL(key));
  }
  const available = Object.hasOwn(ROUTES, key);
  const previousRoute = state.route;
  state.route = available ? key : "sites";
  if (state.route === "visits") {
    delete state.realtimeFilters.ip;
    if (!["mobile", "tablet", "desktop"].includes(state.realtimeFilters.device)) delete state.realtimeFilters.device;
  }
  if (state.route !== previousRoute && ROUTES[state.route].group) state.expanded.add(ROUTES[state.route].group);
  if (ROUTES[state.route].type !== "report") {
    state.payload = null;
    state.payloadKey = "";
    state.realtimeDetailKey = null;
    state.reportPending = false;
    document.getElementById("content").removeAttribute("aria-busy");
  }
  updateChrome();
  if (!available) {
    renderPageState("error", "报表不可用", "此报表链接已失效。", "返回网站列表", () => navigate("sites"));
    return;
  }
  if (ROUTES[state.route].type === "settings") {
    if (state.route === "settings") await loadGlobalSettings();
    else {
      renderSettingsView();
      loadAccountAudit();
    }
    return;
  }
  if (!state.sites.length) {
    renderEmptySites();
    return;
  }
  if (state.route === "sites") {
    renderSitesView();
    loadSiteMetrics();
    return;
  }
  if (ROUTES[state.route].type === "export") {
    renderExportView();
    return;
  }
  await loadReport();
}

function hydrateFromURL() {
  const params = new URLSearchParams(window.location.search);
  const savedSite = params.get("site");
  if (savedSite) {
    const site = state.sites.find((item) => String(item.id) === savedSite);
    if (site) state.site = site;
  }
  setPreset("today", false);
  const start = params.get("start") || "";
  const end = params.get("end") || "";
  if (validRange(start, end)) {
    state.range = { start, end };
    const preset = params.get("preset");
    state.preset = ["today", "yesterday", "7d", "30d"].includes(preset) ? preset : "custom";
  }
  const visitor = params.get("visitor") || "all";
  state.visitor = ["all", "new", "old"].includes(visitor) ? visitor : "all";
  const compare = params.has("compare") ? params.get("compare") : "";
  state.compare = ["previous", "last_week"].includes(compare) ? compare : "";
  const granularity = params.get("granularity");
  state.granularity = ["hour", "day", "week", "month"].includes(granularity) ? granularity : "";
  const page = Number(params.get("page"));
  state.page = Number.isInteger(page) && page > 0 && page <= MAX_REPORT_PAGE ? page : 1;
  const metric = params.get("metric") || "ip";
  state.metric = ["ip", "uv", "pv", "visits"].includes(metric) ? metric : "ip";
  const realtimeWindow = Number(params.get("realtime_window"));
  state.realtimeWindow = [1, 5, 10, 30].includes(realtimeWindow) ? realtimeWindow : 5;
  state.realtimeFilters = {};
  for (const key of ["host", "visitor_type", "ip", "browser", "os", "device", "keyword", "source", "entry_path"]) {
    const value = params.get(key);
    if (value) state.realtimeFilters[key] = value;
  }
  state.visitsCursor = params.get("cursor") || "";
  state.visitsCursorHistory = history.state?.visitsCursors || [state.visitsCursor];
}

function routeURL(key, extra = {}) {
  const params = new URLSearchParams();
  params.set("site", state.site?.id || "");
  params.set("start", state.range.start);
  params.set("end", state.range.end);
  params.set("preset", state.preset);
  params.set("visitor", state.visitor);
  if (key === "trend" && state.compare) params.set("compare", state.compare);
  if (state.granularity && key === "trend") params.set("granularity", state.granularity);
  params.set("metric", state.metric);
  if (key === state.route && key !== "visits" && state.page > 1 && isPaginatedReport(ROUTES[key].report)) params.set("page", String(state.page));
  if (key === "realtime") {
    params.set("realtime_window", String(state.realtimeWindow));
    if (state.route === "realtime") {
      for (const [name, value] of Object.entries(state.realtimeFilters)) params.set(name, value);
    }
  }
  if (key === "visits" && state.route === "visits") {
    if (state.visitsCursor) params.set("cursor", state.visitsCursor);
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

function navigate(key, options = {}) {
  const url = routeURL(key, options.extra);
  if (options.replace) history.replaceState(null, "", url);
  else history.pushState(null, "", url);
  route();
}

function setPreset(preset, refresh = true) {
  const today = siteLocalDate(state.site?.timezone);
  const end = today;
  let start = today;
  if (preset === "yesterday") start = shiftDate(today, -1);
  if (preset === "7d") start = shiftDate(today, -6);
  if (preset === "30d") start = shiftDate(today, -29);
  if (preset === "yesterday") state.range = { start, end: start };
  else state.range = { start, end };
  state.preset = preset;
  state.page = 1;
  if (state.route === "visits") resetVisitsPagination();
  if (refresh) route({ hydrate: false });
}

function populateSiteChrome() {
  syncSiteLabels();
  if (!state.site) return;
  document.getElementById("current-site-label").textContent = state.site.name;
  document.getElementById("site-switcher").title = `${state.site.name} · ${state.site.domain}`;
  document.getElementById("sidebar-footnote").textContent = state.site.timezone;
  const menu = document.getElementById("site-menu");
  menu.innerHTML = state.sites.map((site) => `<button type="button" data-site-id="${escapeAttr(site.id)}" class="${Number(site.id) === Number(state.site.id) ? "active" : ""}"><b>${escapeHtml(site.name)}</b><span>${escapeHtml(site.domain)}</span></button>`).join("") + `<button class="new-site" type="button" data-action="open-add-site">＋ 添加网站</button>`;
  menu.querySelectorAll("[data-site-id]").forEach((button) => {
    button.addEventListener("click", () => {
      selectSite(Number(button.dataset.siteId));
      document.getElementById("site-switcher").focus();
      route({ hydrate: false });
    });
  });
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
    state.site = site;
    state.realtimeFilters = {};
    state.page = 1;
    resetVisitsPagination();
    state.realtimeDetailKey = null;
    if (state.preset !== "custom") setPreset(state.preset, false);
    rememberSiteSelection();
  }
}

function resetVisitsPagination() {
  state.visitsCursor = "";
  state.visitsCursorHistory = [""];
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
  if (open) setSidebar(false);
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
  const sections = state.site ? NAV : [];
  root.innerHTML = `<div class="mobile-product-nav"><div class="nav-title">工作台</div>${productLinks}</div>${sections.length ? '<div class="nav-title">统计报表</div>' : ""}` + sections.map((section) => {
    const expanded = state.expanded.has(section.id);
    const single = section.items.length === 1 && section.items[0][0] === section.id;
    if (single) {
      const [key, label] = section.items[0];
      const current = state.route === key;
      return `<a class="nav-section direct ${current ? "active" : ""}" href="${escapeAttr(routeURL(key))}" data-nav-key="${key}"${current ? ' aria-current="page"' : ""}><span>${escapeHtml(label)}</span></a>`;
    }
    const active = section.items.some(([key]) => state.route === key);
    return `<section class="nav-section ${expanded ? "expanded" : ""} ${active ? "active" : ""}">
      <button type="button" class="nav-section-toggle" data-nav-section="${escapeAttr(section.id)}" aria-expanded="${expanded}"><span class="nav-symbol">${escapeHtml(navInitial(section.label))}</span><span>${escapeHtml(section.label)}</span><svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><path d="m7 10 5 5 5-5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg></button>
      <div class="nav-children" ${expanded ? "" : "hidden"}>${section.items.map(([key, label]) => {
        const current = state.route === key;
        return `<a href="${escapeAttr(routeURL(key))}" data-nav-key="${key}" class="${current ? "active" : ""}"${current ? ' aria-current="page"' : ""}>${escapeHtml(label)}</a>`;
      }).join("")}</div>
    </section>`;
  }).join("");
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

function navInitial(label) {
  return { "网站概况": "概", "流量分析": "流", "来源分析": "源", "访问分析": "访", "访客分析": "客", "蜘蛛统计": "查", "导出数据": "出", "统计设置": "设" }[label] || String(label || "").slice(0, 1);
}

async function loadReport() {
  const requestID = ++state.requestID;
  state.reportRequest?.abort();
  const controller = new AbortController();
  state.reportRequest = controller;
  const content = document.getElementById("content");
  const report = ROUTES[state.route].report;
  const endpoint = report === "overview" ? "/api/admin/v2/overview" : `/api/admin/v2/report/${report}`;
  const url = `${endpoint}?${reportQuery()}`;
  const key = `${state.route}:${url}`;
  const refreshing = state.payloadKey === key && Boolean(content.querySelector(".report-page"));
  const active = document.activeElement;
  const selector = content.contains(active) ? reportControlSelector(active) : "";
  syncReportURL();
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
    if (requestID !== state.requestID) return;
    state.payload = payload || {};
    state.payloadKey = key;
    renderReport(state.payload, refreshing);
    if (selector && [document.body, content].includes(document.activeElement)) {
      const next = content.querySelector(selector);
      if (next && !next.disabled) next.focus({ preventScroll: true });
      else content.focus({ preventScroll: true });
    }
  } catch (error) {
    if (requestID !== state.requestID || error.auth) return;
    if (refreshing) {
      const status = content.querySelector(".report-refresh-status");
      status.hidden = false;
      status.textContent = `刷新失败，仍显示上次结果（${payloadTime()}）。${error.message}`;
      const badge = content.querySelector(".live-badge");
      if (badge) badge.textContent = "等待下次刷新";
    } else {
      renderPageState("error", "报表加载失败", error.message, "重新加载", loadReport);
      const reset = document.createElement("button");
      reset.type = "button";
      reset.className = "outline-button";
      reset.textContent = "重置筛选";
      reset.addEventListener("click", () => {
        state.realtimeFilters = {};
        state.visitor = "all";
        setPreset("today");
      });
      content.querySelector(".page-state").append(reset);
    }
  } finally {
    if (requestID === state.requestID) {
      state.reportRequest = null;
      state.reportPending = false;
      content.removeAttribute("aria-busy");
      if (report === "realtime" && state.payload) startRealtime();
    }
  }
}

function reportControlSelector(control) {
  const attribute = ["data-action", "data-chart-metric", "data-summary-metric", "data-preset", "data-granularity-control", "data-compare-control", "data-visitor", "data-realtime-window"].find((name) => control.hasAttribute(name));
  return attribute ? `[${attribute}="${CSS.escape(control.getAttribute(attribute))}"]` : "";
}

function syncReportURL() {
  const next = routeURL(state.route);
  const current = `${window.location.pathname}${window.location.search}`;
  if (next !== current) history.replaceState(null, "", next);
}

function reportQuery() {
  const filters = state.realtimeFilters || {};
  const currentRoute = ROUTES[state.route];
  const { report } = currentRoute;
  const compare = report === "trend" ? state.compare || "none" : "none";
  const metric = ["source", "engine", "external", "keyword"].includes(report) ? "visits" : report === "overview" ? "" : state.metric;
  const params = new URLSearchParams({
    site_id: String(state.site.id),
    compare,
    metric,
    page_size: String(REPORT_PAGE_SIZE),
  });
  if (report !== "realtime") {
    params.set("start", state.range.start);
    params.set("end", state.range.end);
    if (supportsVisitorDates(report) && state.visitor !== "all") params.set("visitor", state.visitor);
    params.set("granularity", report === "trend" ? trendGranularity() : "");
  }
  if (isPaginatedReport(report) && report !== "visits") params.set("page", String(state.page));
  if (report === "realtime") {
    params.set("window", String(state.realtimeWindow));
    for (const [key, value] of Object.entries(filters)) params.set(key, value);
  }
  if (report === "visits") {
    if (state.visitsCursor) params.set("cursor", state.visitsCursor);
    for (const [key, value] of Object.entries(filters)) {
      if (key !== "ip") params.set(key, value);
    }
  }
  if (report === "ip" && filters.ip) params.set("ip", filters.ip);
  return params.toString();
}

function isPaginatedReport(report) {
  return Boolean(report) && !["overview", "realtime", "trend", "source", "spider", "visitor"].includes(report);
}

function supportsVisitorDates(report) {
  return !["ip", "spider", "visitor", "landing", "visits"].includes(report);
}

function renderSitesView() {
  const rows = state.sites.map((site) => siteRow(site)).join("");
  const accountName = state.account?.name || state.account?.username || "管理员";
  const demoHint = state.sites.some((site) => String(site.name || "").includes("[demo]"))
    ? '<p class="demo-data-hint">当前含演示数据网站，仅用于界面与功能验证。</p>'
    : "";
  const siteCount = number(state.sites.length);
  document.getElementById("content").innerHTML = `
    <div class="sites-page">
      <header class="page-heading">
        <div><span class="page-kicker">网站管理</span><h1>网站列表</h1><p>${escapeHtml(accountName)}，管理 ${siteCount} 个统计网站，快速查看今日与昨日流量。</p>${demoHint}</div>
        <button class="solid-button" type="button" data-action="open-add-site">添加网站</button>
      </header>
      <section class="site-list-panel">
        <div class="site-list-tools">
          <form id="site-search-form"><label>搜索网站<input id="site-search" type="search" value="${escapeAttr(state.siteSearch)}" placeholder="网站名称或域名"></label></form>
          <span id="site-search-count" role="status">${siteCount} 个网站</span>
        </div>
        <div class="table-scroll" tabindex="0" role="region" aria-label="网站列表">
          <table class="site-table">
            <thead><tr><th>网站</th><th>今日 PV</th><th>今日 IP</th><th>今日 UV</th><th>昨日 PV</th><th>昨日 IP</th><th>昨日 UV</th><th>操作</th></tr></thead>
            <tbody>${rows}<tr id="site-search-empty" hidden><td colspan="8" class="site-search-empty">没有匹配的网站</td></tr></tbody>
          </table>
        </div>
        <div class="site-list-foot"><span>数据按各网站时区统计</span><div><span id="site-metrics-status" role="status"></span><button class="text-button" type="button" data-action="retry-site-metrics" hidden>重试</button></div></div>
      </section>
    </div>`;
  filterSites();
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

function siteRow(site) {
  return `<tr data-site-row="${escapeAttr(site.id)}" data-site-search="${escapeAttr(`${site.name} ${site.domain}`.toLowerCase())}">
    <td><button class="site-name-button" data-action="open-report" data-site-id="${escapeAttr(site.id)}" title="${escapeAttr(`${site.name} · ${site.domain}`)}"><b>${escapeHtml(site.name)}</b><span>${escapeHtml(site.domain)}</span></button></td>
    <td class="site-metric" data-metric="pv" data-label="今日 PV">—</td><td class="site-metric" data-metric="ip" data-label="今日 IP">—</td><td class="site-metric" data-metric="uv" data-label="今日 UV">—</td>
    <td class="site-metric muted" data-metric="yesterday_pv" data-label="昨日 PV">—</td><td class="site-metric muted" data-metric="yesterday_ip" data-label="昨日 IP">—</td><td class="site-metric muted" data-metric="yesterday_uv" data-label="昨日 UV">—</td>
    <td><div class="row-actions"><button data-action="open-report" data-site-id="${escapeAttr(site.id)}">查看报表</button><button data-action="open-code" data-site-id="${escapeAttr(site.id)}">获取代码</button><button data-action="open-config" data-site-id="${escapeAttr(site.id)}">网站设置</button><button data-action="delete-site" data-site-id="${escapeAttr(site.id)}">删除</button></div></td>
  </tr>`;
}

function renderReport(payload, refreshing = false) {
  const route = ROUTES[state.route];
  const form = refreshing && document.getElementById("realtime-filter-form");
  const active = document.activeElement;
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
  const forecast = overview.yesterday_at_now_end ? { ...card("forecast"), bounce_rate: null, avg_duration: null } : {};
  const yesterdayAtNow = overview.yesterday_at_now_end ? card("yesterday_at_now") : {};
  const comparisonTime = formatDateTime(overview.yesterday_at_now_end);
  const series = payload.series || [];
  const rank = (key, title, dimension, metric, chart) => rankingCard(title, overview[key] || [], dimension, metric, chart, missing[`overview.${key}`]);
  return `<div class="report-page">
    ${reportHeader("网站概况", "查看今日流量、趋势变化与主要来源")}
    ${filterBar()}
    <section class="metric-highlight"><span>${escapeHtml(metricLabel(state.metric))}</span><strong>${number(summary[state.metric])}</strong><small>${escapeHtml(rangeLabel())} · ${escapeHtml(visitorLabel())}</small></section>
    ${periodCountNote(summary.coverage || payload.coverage)}
    <section class="panel traffic-panel today-traffic-panel">
      <div class="panel-title"><div><h2>实时概况</h2><span>${escapeHtml(visitorLabel())} · 按网站时区统计</span></div><div class="traffic-panel-meta"><span>查询时间 ${payloadTime()}</span><button class="text-button" type="button" data-action="refresh-overview">刷新概况</button></div></div>
      ${todayTrafficTable({today, yesterday, forecast, yesterdayAtNow})}
      ${unavailableNote(["today", "yesterday", "forecast", "yesterday_at_now"].map(key => missing[`overview.${key}`]).find(Boolean))}
      <p class="traffic-note">${comparisonTime ? `昨日同期截至 ${escapeHtml(comparisonTime)}。预计今日按今日已过时段推算。` : "暂无昨日同期数据。"}</p>
    </section>
    <div class="report-grid overview-grid">
      ${chartCard("流量趋势", series, true, false, missing.series)}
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

function renderReportPage(payload, route) {
  if (route.report === "realtime") return renderRealtimePage(payload);
  if (route.report === "visits") return renderVisitsPage(payload);
  const missing = payload.unavailable || {};
  const summary = missing.summary ? {} : payload.summary || {};
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  const presentation = REPORT_PRESENTATION[state.route] || {};
  const dimension = presentation.dimension || dimensionLabel(route.report);
  const source = ["source", "engine", "external", "keyword"].includes(route.report);
  const visitorFilter = supportsVisitorDates(route.report);
  const sortable = !source && visitorFilter;
  return `<div class="report-page">
    ${reportHeader(route.label, reportDescription(route) || `${rangeLabel()} · ${visitorLabel()}`)}
    ${filterBar(visitorFilter)}
      ${route.report === "ip" ? ipReportFilter() : ""}
      ${route.report === "spider" ? spiderSummaryStrip(payload.spider || {}, missing.spider) : summaryStrip(summary, { source, sortable: sortable || route.report === "landing" })}
      ${route.report === "spider" ? "" : periodCountNote(summary.coverage || payload.coverage, payload.rows)}
      ${route.report === "spider" ? '<p class="report-scope-note">蜘蛛与爬虫只在本页展示，不纳入真实流量、访客和 IP 统计。</p>' : ""}
    <section class="panel report-list-panel">
        ${missing.rows ? "" : reportVisual(payload, route)}
      ${panelHeading(presentation.panel || route.label, presentation.description || dimension)}
        ${missing.rows ? unavailableNote(missing.rows) : route.report === "visitor" ? visitorTable(payload) : reportTable(rows, route.report)}
      ${missing.rows ? "" : reportPagination(rows.length, route, payload.total)}
    </section>
  </div>`;
}

function renderVisitsPage(payload) {
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  return `<div class="report-page visits-page">
    ${reportHeader("访问明细", `${rangeLabel()} · 按会话查看每次访问`)}
    ${filterBar(false, true)}
    <section class="panel realtime-details-panel visits-details-panel">
      <div class="panel-title realtime-details-title">
        <div><h2>会话访问明细</h2><span>按最近活动时间倒序排列</span></div>
        <span class="realtime-total">本页 ${number(rows.length)} 条记录</span>
      </div>
      <form class="realtime-detail-filters visits-detail-filters" id="visits-filter-form">
        ${visitsDetailFilters()}
      </form>
      ${visitsDetailTable(rows)}
      ${visitsPagination(rows, payload.next_cursor)}
    </section>
  </div>`;
}

function visitsDetailFilters() {
  const value = (key) => escapeAttr(state.realtimeFilters[key] || "");
  const input = (key, label, placeholder, maxlength) => `<label>${label}<input type="search" name="${key}" maxlength="${maxlength}" value="${value(key)}" placeholder="${placeholder}"></label>`;
  const hasFilters = Object.keys(state.realtimeFilters).some((key) => key !== "ip");
  return `<input type="hidden" name="device" value="${value("device")}">
    ${input("host", "受访域名", "输入域名", 255)}
    <label>访客类型<select name="visitor_type"><option value="">全部访客</option><option value="new"${state.realtimeFilters.visitor_type === "new" ? " selected" : ""}>新访客</option><option value="old"${state.realtimeFilters.visitor_type === "old" ? " selected" : ""}>老访客</option></select></label>
    ${input("browser", "浏览器", "输入浏览器名称", 64)}
    ${input("os", "操作系统", "输入系统名称", 64)}
    ${input("keyword", "关键词", "输入搜索关键词", 255)}
    ${input("source", "来路", "输入来源名称或域名", 2048)}
    ${input("entry_path", "入口页", "输入页面地址或路径", 2048)}
    <div class="realtime-filter-actions"><button class="solid-button realtime-query-button" type="submit">查询</button>${hasFilters ? '<button class="outline-button" type="button" data-action="clear-visits-filters">清除</button>' : ""}</div>`;
}

function visitsDetailTable(rows) {
  if (!rows.some((row) => String(row.key) === state.realtimeDetailKey)) state.realtimeDetailKey = null;
  if (!rows.length) return `<div class="table-empty-state"><strong>所选日期范围内没有访问记录</strong><span>调整日期或筛选条件后重试。</span></div>`;
  return `<div class="table-scroll visits-table-scroll" tabindex="0" role="region" aria-label="访问明细">
    <table class="data-table visits-table">
      <thead><tr><th scope="col">详情</th><th scope="col">最近活动</th><th scope="col">访客类型</th><th scope="col">受访域名</th><th scope="col">地区 / 运营商</th><th scope="col">浏览器</th><th scope="col">访问页数</th><th scope="col">访问时长</th></tr></thead>
      <tbody>${rows.map((row, index) => {
        const detailID = `visit-detail-${index}`;
        const expanded = String(row.key) === state.realtimeDetailKey;
        return `<tr data-realtime-row>
          <td><button class="realtime-detail-toggle" type="button" aria-expanded="${expanded}" aria-controls="${detailID}" data-row-key="${escapeAttr(row.key)}"><span>${expanded ? "收起" : "详情"}</span></button></td>
          <td>${realtimeCellText(formatDateTime(row.ended_at))}</td>
          <td><span class="visitor-type ${row.visitor_type === "new" ? "new" : "old"}">${row.visitor_type === "new" ? "新访客" : "老访客"}</span></td>
          <td>${realtimeCellText(fullURL(row.host))}</td>
          <td>${realtimeCellText(realtimeRegion(row))}</td>
          <td>${realtimeCellText(row.browser)}</td>
          <td>${number(row.page_views)}</td>
          <td>${realtimeCellText(realtimeDuration(row))}</td>
        </tr>${realtimeDetailRow(row, detailID, expanded, 8)}`;
      }).join("")}</tbody>
    </table>
  </div>`;
}

function visitsPagination(rows, nextCursor) {
  const hasPrevious = state.visitsCursorHistory.length > 1;
  const hasNext = Boolean(nextCursor);
  if (!state.visitsCursor && !hasNext && rows.length === 0) return "";
  return `<nav class="pagination visits-pagination" aria-label="访问明细分页">
    <span>当前页 ${number(rows.length)} 条记录</span>
    <button class="outline-button" type="button" data-visits-page="previous"${state.visitsCursor ? "" : " disabled"}>${!hasPrevious && state.visitsCursor ? "返回首页" : "上一页"}</button>
    <button class="outline-button" type="button" data-visits-page="next"${hasNext ? "" : " disabled"}>下一页</button>
  </nav>`;
}

function renderTrendPage(payload, route) {
  const summary = payload.summary || {};
  return `<div class="report-page">
    ${reportHeader(route.label, `${rangeLabel()} · ${visitorLabel()}`)}
    ${filterBar()}
    <section class="trend-controls" aria-label="趋势设置">${granularityControl()}${compareControl()}</section>
    ${summaryStrip(payload.unavailable?.summary ? {} : summary)}
    ${periodCountNote(summary.coverage || payload.coverage)}
    ${summary.compare_coverage && summary.compare_coverage.accuracy !== "exact" ? periodCountNote(summary.compare_coverage, null, "对比周期") : ""}
    ${trendPanel(payload)}
  </div>`;
}

function reportDescription(route) {
  return {
    page: "查看页面标题、完整 URL、访客与浏览表现",
    landing: "查看每次访问最先到达的入口页面",
    domain: "查看不同受访域名带来的访问与访客",
    source: "查看直接访问、搜索引擎、外部链接与站内跳转",
    engine: "查看搜索引擎带来的访问与访客",
    external: "查看来自外部网站的来路域名",
    keyword: "查看能够可靠识别的搜索关键词",
    browser: "查看访客使用的浏览器构成",
    device: "查看计算机、手机和平板等客户端构成",
    os: "查看访客使用的操作系统构成",
    visitor: "查看新访客与老访客的构成和占比",
    region: "查看访客所在地区的分布情况",
    isp: "查看访客所属运营商的分布情况",
    language: "查看访问页面的语言分布",
    resolution: "查看访客屏幕分辨率的分布",
    ip: "查看 IP、国家/地区、省/州/邦、运营商与访问表现",
    spider: "仅展示蜘蛛与爬虫抓取，不纳入真实流量与访客统计",
  }[route.report] || `${rangeLabel()} · ${visitorLabel()}`;
}

function trendGranularity() {
  if (state.visitor !== "all") return "day";
  const days = (Date.parse(state.range.end) - Date.parse(state.range.start)) / 86400000 + 1;
  return state.granularity || (days === 1 ? "hour" : days <= 60 ? "day" : "week");
}

function granularityControl() {
  const visitorScoped = state.visitor !== "all";
  const selected = visitorScoped ? "day" : state.granularity || "auto";
  const options = visitorScoped
    ? [["day", "按天（新老访客）"]]
    : [["auto", `自动（当前按${granularityLabel(trendGranularity())}）`], ["hour", "按小时"], ["day", "按天"], ["week", "按 7 天"], ["month", "按 30 天"]];
  return `<label class="trend-control"><span>时间粒度</span><select data-granularity-control="true" aria-label="时间粒度"${visitorScoped ? " disabled" : ""}>${options.map(([value, label]) => `<option value="${value}"${selected === value ? " selected" : ""}>${label}</option>`).join("")}</select></label>`;
}

function trendPanel(payload) {
  const summary = payload.summary || {};
  const series = payload.series || [];
  const rows = payload.rows || [];
  const missing = payload.unavailable || {};
  const compare = Boolean(state.compare) && !missing["series.compare"];
  return `<section class="panel trend-panel">${panelHeading("流量趋势", state.compare ? compareLabel(state.compare) : rangeLabel())}
    <div class="panel-body">
      ${missing.series ? unavailableNote(missing.series) : renderTrend(series, state.metric, compare)}
      ${missing.summary || missing["summary.compare"] ? "" : trendComparisonSummary(summary, state.metric)}
    </div>
  </section>
  <section class="panel">
    ${panelHeading("趋势明细", `${rangeLabel()} · 时间粒度：${granularityLabel(trendGranularity())}`)}
    ${missing.rows ? unavailableNote(missing.rows) : trendDetailTable(rows, series, compare)}
  </section>`;
}

function renderRealtimePage(payload) {
  const summary = payload.summary || {};
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  const realtimeWindow = [1, 5, 10, 30].includes(Number(payload.window)) ? Number(payload.window) : state.realtimeWindow;
  const coverage = payload.coverage;
  const windowLabel = coverage?.start && coverage?.end ? `${formatDateTime(coverage.start)} 至 ${formatDateTime(coverage.end)}` : `最近 ${realtimeWindow} 分钟`;
  return `<div class="report-page realtime-page">
    <header class="report-heading realtime-heading">
      <div><span class="page-kicker">实时数据</span><h1>实时访客</h1><p>每 30 秒刷新 · ${escapeHtml(state.site.timezone)}</p></div>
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
        <div class="panel-title"><div><h2>最近 ${realtimeWindow} 分钟</h2><span>实时概览</span></div><button class="text-icon-button" type="button" data-action="refresh-realtime" aria-label="刷新实时访客">${refreshIcon()}</button></div>
        <div class="active-visitor-hero"><strong>${number(summary.uv)}</strong><span>活跃访客（UV）</span><small>统计窗口内访问过页面的独立访客</small></div>
        <div class="active-metric-row"><span>浏览量（PV）<b>${number(summary.pv)}</b></span><span>访问次数<b>${number(summary.visits)}</b></span><span>独立 IP<b>${number(summary.ip)}</b></span></div>
      </section>
      <section class="panel realtime-chart-card">
        <div class="panel-title"><div><h2>最近 ${realtimeWindow} 分钟</h2><span>实时趋势</span></div><button class="text-icon-button" type="button" data-action="refresh-realtime" aria-label="刷新实时趋势">${refreshIcon()}</button></div>
        <div class="panel-body realtime-chart-body">
          ${renderRealtimeChart(payload.series || [], realtimeWindow)}
          <div class="realtime-chart-legend"><span class="pv"><i></i>浏览量（PV）</span><span class="uv"><i></i>访客数（UV）</span></div>
        </div>
      </section>
    </div>
    <section class="panel realtime-details-panel">
      <div class="panel-title realtime-details-title">
        <div><h2>访问明细</h2><span>按访问会话展示，每次访问一条记录；筛选条件仅作用于当前窗口。</span></div>
        <span class="realtime-total">${number(payload.total ?? rows.length)} 条访问记录</span>
      </div>
      <form class="realtime-detail-filters" id="realtime-filter-form">
        ${realtimeDetailFilters(rows)}
      </form>
      ${realtimeDetailTable(rows, realtimeWindow)}
      ${rows.length ? realtimePagination(payload.total ?? rows.length) : ""}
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
  return new Intl.DateTimeFormat("zh-CN", { timeZone: state.site?.timezone || "Asia/Shanghai", hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(date);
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
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: state.site?.timezone || "Asia/Shanghai",
    year: "numeric", month: "2-digit", day: "2-digit",
  }).formatToParts(date);
  const value = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  return `${value.year}-${value.month}-${value.day}`;
}

function localClockLabel(date) {
  return new Intl.DateTimeFormat("zh-CN", {
    timeZone: state.site?.timezone || "Asia/Shanghai",
    hour: "2-digit", minute: "2-digit", hourCycle: "h23",
  }).format(date);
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
  const comparisonValue = Number(point[3] || 0);
  const currentDate = localDateKey(start);
  const baselineDate = shiftDate(currentDate, -comparisonOffsetDays(compare));
  const timeLabel = end - start === 60 * 60 * 1000 ? ` ${localClockLabel(start)}` : "";
  const rows = [{ label: `${currentDate}${timeLabel} · 当前周期`, value: number(selectedValue), tone: "primary" }];
  if (compare) {
    rows.push({ label: `${baselineDate}${timeLabel} · ${compareLabel(compare)}`, value: number(comparisonValue), tone: "secondary" });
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
    if (key === "visitor_type") return value === "new" ? "新访客" : value === "old" ? "老访客" : value;
    if (key === "device") return deviceLabel(value);
    if (key === "host") return fullURL(value, value);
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
    ${select("visitor_type", "访客类型", "全部访客", standalone("visitor_type", state.realtimeFilters.visitor_type))}
    ${input("ip", "IP 地址", "输入完整或部分 IP 地址", 45)}
    ${select("browser", "浏览器", "全部浏览器", standalone("browser", state.realtimeFilters.browser))}
    ${select("os", "操作系统", "全部系统", standalone("os", state.realtimeFilters.os))}
    ${select("device", "客户端", "全部客户端", standalone("device", state.realtimeFilters.device))}
    ${input("keyword", "关键词", "输入搜索关键词", 255)}
    ${select("source", "来路", "全部来路", standalone("source", state.realtimeFilters.source))}
    ${select("entry_path", "入口页", "全部入口页", standalone("entry_path", state.realtimeFilters.entry_path))}
    <div class="realtime-filter-actions"><button class="solid-button realtime-query-button" type="submit" data-action="apply-realtime-filters">查询</button>${Object.keys(state.realtimeFilters).length ? '<button class="outline-button" type="button" data-action="clear-realtime-filters">清除</button>' : ""}</div>`;
}

function realtimeDetailTable(rows, realtimeWindow) {
  if (!rows.some((row) => String(row.key) === state.realtimeDetailKey)) state.realtimeDetailKey = null;
  if (!rows.length) return `<div class="table-empty-state"><strong>当前窗口没有访问记录</strong><span>最近 ${realtimeWindow} 分钟内还没有页面访问。安装统计代码后，新的访问会出现在这里。</span></div>`;
  return `<div class="table-scroll realtime-table-scroll" tabindex="0" role="region" aria-label="实时访问明细"><table class="data-table realtime-table" id="realtime-detail-table">
    <thead><tr><th scope="col">明细</th><th scope="col">最近活动</th><th scope="col">访客类型</th><th scope="col">受访域名</th><th scope="col">地区 / 运营商</th><th scope="col">IP 地址</th><th scope="col">操作系统</th><th scope="col">浏览器</th><th scope="col">客户端</th><th scope="col">访问页数</th><th scope="col">访问时长</th><th scope="col">关键词</th><th scope="col">来路</th><th scope="col">入口页</th></tr></thead>
    <tbody>${rows.map((row, index) => {
      const detailID = `realtime-visit-${index}`;
      const expanded = String(row.key) === state.realtimeDetailKey;
      return `<tr data-realtime-row>
      <td><button class="realtime-detail-toggle" type="button" aria-expanded="${expanded}" aria-controls="${detailID}" data-row-key="${escapeAttr(row.key)}"><span>${expanded ? "收起" : "查看"}</span></button></td>
      <td>${escapeHtml(formatDateTime(row.ended_at))}</td>
      <td><span class="visitor-type ${row.visitor_type === "new" ? "new" : "old"}">${row.visitor_type === "new" ? "新访客" : "老访客"}</span></td>
      <td>${realtimeCellText(fullURL(row.host))}</td>
      <td>${realtimeCellText(realtimeRegion(row))}</td>
      <td class="ip-cell">${realtimeCellText(row.ip_display)}</td>
      <td>${realtimeCellText(row.os || "未知")}</td>
      <td>${realtimeCellText(row.browser || "未知")}</td>
      <td>${realtimeCellText(deviceLabel(row.device))}</td>
      <td>${number(row.page_views)}</td>
      <td>${realtimeCellText(realtimeDuration(row))}</td>
      <td>${realtimeCellText(row.keyword)}</td>
      <td>${realtimeCellText(sourceLabel(row))}</td>
      <td>${realtimeCellText(fullURL(row.entry_path))}</td>
    </tr>${realtimeDetailRow(row, detailID, expanded, 14, true)}`;
    }).join("")}</tbody>
  </table></div>`;
}

function realtimeCellText(value) {
  return `<span class="realtime-cell-text" title="${escapeAttr(value || "")}">${escapeHtml(value || "—")}</span>`;
}

function realtimeRegion(row) {
  return [...new Set([row.country, row.province, row.city, row.isp].filter(Boolean))].join(" · ");
}

function realtimeDuration(row) {
  return row.duration > 0 ? durationLabel(row.duration) : "未回传";
}

function deviceLabel(value) {
  return { desktop: "计算机", mobile: "手机", tablet: "平板", other: "其他" }[value] || value || "未知";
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

function realtimeDetailRow(row, id, expanded, columnSpan, showIP = false) {
  const fields = [
    ["访问开始", formatDateTime(row.started_at)], ["最近活动", formatDateTime(row.ended_at)],
    ["访问页数", `${number(row.page_views)} 页`], ["访问时长", realtimeDuration(row)],
    ["访客类型", row.visitor_type === "new" ? "新访客" : "老访客"],
  ];
  if (showIP) fields.push(["IP 地址", row.ip_display]);
  const detail = [
    ["地区 / 运营商", realtimeRegion(row)], ["客户端", [deviceLabel(row.device), row.os, row.browser].filter(Boolean).join(" · ")],
    ["受访域名", fullURL(row.host)], ["入口页", fullURL(row.entry_path)], ["出口页", fullURL(row.exit_path)],
    ["来路", sourceLabel(row)], ["关键词", row.keyword],
  ];
  const field = ([label, value]) => `<div><dt>${label}</dt><dd>${escapeHtml(value || "—")}</dd></div>`;
  return `<tr class="realtime-detail-row" id="${id}"${expanded ? "" : " hidden"}><td colspan="${columnSpan}"><div class="realtime-detail-expanded">
    <dl class="realtime-detail-summary">${fields.map(field).join("")}</dl><dl class="realtime-detail-fields">${detail.map(field).join("")}</dl>
  </div></td></tr>`;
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
  button.querySelector("span").textContent = expanded ? "收起" : "查看";
  document.getElementById(button.getAttribute("aria-controls")).hidden = !expanded;
}

function durationLabel(seconds) {
  return durationClock(seconds);
}

function realtimePagination(total) {
  return `<div class="pagination"><span>最多展示最近 20 条，当前窗口共 ${number(total)} 条访问记录</span></div>`;
}

function reportHeader(title, subtitle) {
  return `<header class="report-heading"><div><span class="page-kicker">数据分析</span><h1>${escapeHtml(title)}</h1><p>${escapeHtml(subtitle)}</p></div><div class="report-meta"><span>${escapeHtml(state.site.name)}</span><span>${escapeHtml(state.site.timezone)}</span><span>查询时间 ${payloadTime()}</span></div></header>`;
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
  const options = [["all", "全部设备"], ["mobile", "手机"], ["tablet", "平板"], ["desktop", "PC"]];
  return `<div class="visits-device-tabs" role="group" aria-label="按设备类型筛选">${options.map(([value, label]) => `<button type="button" data-visits-device="${value}" aria-pressed="${selected === value}" class="${selected === value ? "active" : ""}">${label}</button>`).join("")}</div>`;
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
  return { hour: "小时", day: "天", week: "7 天", month: "30 天" }[value] || "小时";
}

function summaryStrip(summary, { source = false, sortable = true } = {}) {
  const metrics = source ? ["visits", "uv", "ip"] : ["ip", "uv", "pv", "visits"];
  return `<section class="summary-strip${metrics.length === 3 ? " three" : ""}">${metrics.map((metric) => summaryCell(metricLabel(metric), summary[metric], sortable ? metric : "")).join("")}</section>`;
}

function spiderSummaryStrip(summary, reason) {
  if (reason) return unavailableNote(reason, "蜘蛛统计");
  return `<section class="summary-strip spider-summary-strip">
    ${summaryCell("蜘蛛/爬虫种类", summary.crawler_types)}
    ${summaryCell("爬取次数", summary.crawl_count)}
    ${summaryCell("爬取页面数", summary.crawl_pages)}
    ${summaryCell("独立爬虫 IP", summary.crawler_ips)}
  </section>`;
}

function summaryCell(label, value, metric = "") {
  const body = `<span>${escapeHtml(label)}</span><strong>${number(value)}</strong><small>${escapeHtml(rangeLabel())}</small>`;
  if (!metric) return `<div class="summary-cell">${body}</div>`;
  const active = state.metric === metric;
  const action = state.route === "trend" ? "切换为" : "按此指标排序";
  return `<button class="summary-cell${active ? " active" : ""}" type="button" data-summary-metric="${metric}" aria-pressed="${active}" title="${action}">${body}</button>`;
}

function chartCard(title, series, large = false, showComparison = false, reason) {
  return `<section class="panel chart-card ${large ? "wide" : ""}">${panelHeading(title, `${metricLabel(state.metric)} · ${rangeLabel()} · 可切换指标`)}<div class="panel-body">${reason ? unavailableNote(reason) : renderTrend(series, state.metric, showComparison)}</div></section>`;
}

function rankingCard(title, rows, dimension, metric = "pv", chart = false, reason) {
  if (reason) return `<section class="panel ranking-card ${chart ? "wide" : ""}">${panelHeading(title, "当前日期范围")}${unavailableNote(reason)}</section>`;
  if (!rows.length) return `<section class="panel ranking-card ${chart ? "wide" : ""}">${panelHeading(title, "当前日期范围")}<div class="table-empty-state"><strong>当前周期没有数据</strong><span>调整时间范围或等待新的访问后再查看。</span></div></section>`;
  const labelOf = (row) => {
    if (dimension === "page") return row.label && row.label !== row.key ? row.label : fullURL(row.key || row.label) || "未记录标题";
    return row.label || row.key || "未知";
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

function reportTable(rows, report) {
  const columns = tableSpec(report);
  if (!rows.length) {
    const presentation = REPORT_PRESENTATION[state.route] || {};
    return `<div class="table-empty-state"><strong>${escapeHtml(presentation.empty || "当前筛选没有数据")}</strong><span>可以调整时间范围、访客类型或筛选条件后再试。</span></div>`;
  }
  return `<div class="table-scroll" tabindex="0" role="region" aria-label="${escapeAttr(ROUTES[state.route].label)}明细"><table class="data-table report-table ${report === "ip" ? "ip-report-table" : ""}"><thead><tr>${columns.map((column) => `<th scope="col">${escapeHtml(column.label)}</th>`).join("")}</tr></thead><tbody>
    ${rows.map((row, index) => `<tr>${columns.map((column) => tableCell(row, column, index + (isPaginatedReport(report) ? (state.page - 1) * REPORT_PAGE_SIZE : 0))).join("")}</tr>`).join("")}
  </tbody></table></div>`;
}

function reportVisual(payload, route) {
  const rows = Array.isArray(payload.rows) ? payload.rows : [];
  if (!rows.length) return "";
  if (state.route === "source-overview") return `<div class="report-distribution-visual">${rankBars(rows, "visits", "source")}</div>`;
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
    const label = row.label || row.key || "未知";
    const tooltipRows = reportChartTooltipRows(row, metric, dimension);
    const tooltipLabel = dimension === "page" && row.key ? fullURL(row.key) : "";
    if (tooltipLabel) tooltipRows.push({ label: "完整 URL", value: tooltipLabel });
    return `<div ${chartItemAttributes(label, tooltipRows)}><span title="${escapeAttr(label)}">${escapeHtml(label)}</span><span class="bar-track"><i style="width:${(Math.max(0, value) / max * 100).toFixed(1)}%"></i></span><b class="bar-value">${number(value)}</b></div>`;
  }).join("")}${chartTooltipMarkup(`rank-chart-tooltip-${dimension || "ranking"}`)}</div>`;
}

function reportChartTooltipRows(row, metric, dimension) {
  const sourceDimension = ["source", "engine", "external", "keyword", "source_domain", "search_keyword"].includes(dimension);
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

function tableSpec(report) {
  if (report === "page") return [{ key: "rank", label: "#" }, { key: "label", label: "页面标题" }, { key: "path", label: "完整 URL" }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }, { key: "share", label: `${metricLabel(state.metric)}占比` }];
  if (report === "landing") return [{ key: "rank", label: "#" }, { key: "path", label: "入口页完整 URL" }, { key: "ip", label: "独立 IP" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }, { key: "visits", label: "访问次数" }];
  if (report === "ip") return [{ key: "rank", label: "#" }, { key: "label", label: "IP 地址" }, { key: "country", label: "国家/地区" }, { key: "province", label: "省/州/邦" }, { key: "isp", label: "运营商" }, { key: "uv", label: "访客数（UV）" }, { key: "pv", label: "浏览量（PV）" }];
  if (report === "spider") return [{ key: "rank", label: "#" }, { key: "label", label: "蜘蛛/爬虫" }, { key: "crawl_count", label: "爬取次数" }, { key: "crawl_pages", label: "爬取页面数" }, { key: "crawler_ips", label: "独立爬虫 IP" }];
  if (report === "source") return [{ key: "rank", label: "#" }, { key: "label", label: "来源分类" }, { key: "visits", label: "访问次数" }, { key: "uv", label: "访客数（UV）" }, { key: "ip", label: "独立 IP" }, { key: "share", label: "访问次数占比", percent: true }];
  if (["engine", "external", "keyword"].includes(report)) {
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
  if (["crawl_count", "crawl_pages", "crawler_ips"].includes(column.key)) return `<td>${number(row[column.key])}</td>`;
  if (["country", "province", "isp"].includes(column.key)) return `<td class="label-cell">${escapeHtml(row[column.key] || "—")}</td>`;
  if (column.key === "label") {
    const label = state.route === "pages" && (!row.label || row.label === row.key) ? "未记录标题" : row.label || row.key || "未知";
    const hint = ["engine", "external", "domain"].includes(state.route) || row.dimension === "host" || row.dimension === "source_domain" ? fullURL(row.key) : row.key || label;
    return `<td class="label-cell" title="${escapeAttr(hint)}">${escapeHtml(label)}</td>`;
  }
  if (column.key === "path") return `<td class="label-cell path-cell url-cell" title="${escapeAttr(fullURL(row.key))}">${escapeHtml(fullURL(row.key) || "—")}</td>`;
  if (column.key === "share") return `<td>${percent(row.share)}</td>`;
  return `<td>${number(row[column.key])}</td>`;
}

function renderTrend(series, metric, showComparison = false) {
  const tabs = `<div class="chart-tabs" role="group" aria-label="趋势指标">${["ip", "uv", "pv", "visits"].map((value) => `<button type="button" data-chart-metric="${value}" aria-pressed="${metric === value}" class="${metric === value ? "active" : ""}">${metricLabel(value)}</button>`).join("")}</div>`;
  const points = Array.isArray(series) ? series.filter(Boolean) : [];
  if (!points.length) return `${tabs}<div class="empty-chart">这个周期还没有趋势数据</div>`;
  const key = metric;
  const compareKey = `compare_${key}`;
  const width = 900, height = 220, pad = { left: 48, right: 18, top: 16, bottom: 34 };
  const values = points.flatMap((point) => showComparison ? [Number(point[key] || 0), Number(point[compareKey] || 0)] : [Number(point[key] || 0)]);
  const rawMax = Math.max(...values);
  const max = rawMax > 0 ? rawMax * 1.12 : 1;
  const scale = chartScale(max);
  const x = (index) => pad.left + (points.length === 1 ? .5 : index / (points.length - 1)) * (width - pad.left - pad.right);
  const plotHeight = height - pad.top - pad.bottom;
  const y = (value) => pad.top + plotHeight - Number(value || 0) / scale.max * plotHeight;
  const hoverPoints = points.map((point, index) => [
    point.start, point.end, Number(point[key] || 0), Number(point[compareKey] || 0), x(index), y(point[key]),
    showComparison ? y(point[compareKey]) : null,
  ]);
  const path = points.map((point, index) => `${index ? "L" : "M"}${x(index).toFixed(1)},${y(point[key]).toFixed(1)}`).join(" ");
  const comparePath = points.map((point, index) => `${index ? "L" : "M"}${x(index).toFixed(1)},${y(point[compareKey]).toFixed(1)}`).join(" ");
  const baseline = pad.top + plotHeight;
  const area = `${path} L${x(points.length - 1).toFixed(1)},${baseline} L${x(0).toFixed(1)},${baseline} Z`;
  const legend = `<span><i class="legend-current"></i>当前周期 · ${escapeHtml(metricLabel(metric))}</span>${showComparison ? `<span><i class="legend-previous"></i>${escapeHtml(compareLabel(state.compare))}</span>` : ""}`;
  const last = points[points.length - 1];
  const previous = showComparison ? Number(last[compareKey] || 0) : null;
  const summary = `<div class="chart-point-summary"><span>最新 ${escapeHtml(trendBucketLabel(last.start, last.end))}</span><strong>${number(last[key])}</strong>${showComparison ? `<small>基准 ${number(previous)}</small>` : ""}</div>`;
  const labels = points.map((point, index) => {
    const first = index === 0;
    const end = index === points.length - 1;
    if (!first && !end && index % Math.ceil(points.length / 6) !== 0) return "";
    const anchor = points.length === 1 ? "middle" : first ? "start" : end ? "end" : "middle";
    return `<text class="x-label${first || end ? " chart-edge-label" : ""}" x="${x(index)}" y="${height - 10}" text-anchor="${anchor}">${escapeHtml(trendBucketLabel(point.start, point.end))}</text>`;
  }).join("");
  return `<div class="trend-chart chart-hover-root"><div class="trend-chart-head">${tabs}<div class="chart-legend">${legend}</div></div>${summary}
    <svg viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" role="img" tabindex="0" aria-label="${escapeAttr(metricLabel(metric))}趋势，聚焦后使用左右方向键查看各时间点数据" data-chart-mode="trend" data-chart-metric="${escapeAttr(metric)}" data-chart-compare="${showComparison ? escapeAttr(state.compare) : ""}" data-chart-points="${escapeAttr(JSON.stringify(hoverPoints))}" data-plot-left="${pad.left}" data-plot-right="${width - pad.right}" data-plot-top="${pad.top}" data-plot-bottom="${baseline}">
      <g class="chart-grid">${scale.ticks.map((tick) => `<line x1="${pad.left}" x2="${width - pad.right}" y1="${y(tick)}" y2="${y(tick)}"/>`).join("")}</g>
      <g class="chart-axis">${scale.ticks.map((tick) => `<text x="${pad.left - 8}" y="${y(tick) + 4}" text-anchor="end">${chartNumber(tick)}</text>`).join("")}</g>
      <path class="chart-area" d="${area}"/>
      ${showComparison ? `<path class="chart-line compare" d="${comparePath}"/><circle class="chart-last-point compare" cx="${x(points.length - 1)}" cy="${y(last[compareKey])}" r="3.2"/>` : ""}
      <path class="chart-line" d="${path}"/><circle class="chart-last-point" cx="${x(points.length - 1)}" cy="${y(last[key])}" r="3.2"/>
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
  const previous = Number(summary[`compare_${valueKey}`] || 0);
  const delta = current - previous;
  const trendClass = delta > 0 ? "up" : delta < 0 ? "down" : "flat";
  return `<div class="trend-comparison-summary">
    <div><span>当前周期</span><strong>${number(current)}</strong></div>
    <div><span>基准周期</span><strong>${state.compare ? number(previous) : "未启用"}</strong></div>
    <div><span>差值</span><strong class="${trendClass}">${state.compare ? `${delta > 0 ? "+" : ""}${number(delta)}` : "—"}</strong></div>
    <div><span>变化率</span><strong class="${trendClass}">${state.compare ? comparisonRate(current, previous) : "—"}</strong></div>
  </div>`;
}

function comparisonRate(current, previous) {
  if (!previous) return current > 0 ? "新增" : "—";
  const change = (current - previous) / previous * 100;
  return `${change > 0 ? "+" : ""}${change.toFixed(2)}%`;
}

function trendDetailTable(rows, series, showComparison = state.compare !== "") {
  if (!rows.length) return `<div class="table-empty-state"><strong>当前周期没有趋势数据</strong><span>调整日期范围或时间粒度后再试。</span></div>`;
  const rowLabel = (row, index) => {
    const point = series[index];
    return point && trendGranularity() === "hour" && state.range.start !== state.range.end ? trendBucketLabel(point.start, point.end) : row.label;
  };
  const change = (row, index, tag) => {
    if (!showComparison) return "";
    const current = Number(row[state.metric] || 0);
    const previous = Number(series[index]?.[`compare_${state.metric}`] || 0);
    return `<${tag} class="${current > previous ? "metric-up" : current < previous ? "metric-down" : ""}">${comparisonRate(current, previous)}</${tag}>`;
  };
  return `<div class="trend-detail-desktop table-scroll"><table class="data-table trend-detail-table"><thead><tr><th>时间</th><th>独立 IP</th><th>访客数（UV）</th><th>浏览量（PV）</th><th>访问次数</th>${showComparison ? `<th>${escapeHtml(metricLabel(state.metric))}变化</th>` : ""}</tr></thead><tbody>
    ${rows.map((row, index) => `<tr><td class="label-cell">${escapeHtml(rowLabel(row, index))}</td><td>${number(row.ip)}</td><td>${number(row.uv)}</td><td>${number(row.pv)}</td><td>${number(row.visits)}</td>${change(row, index, "td")}</tr>`).join("")}
  </tbody></table></div>
  <div class="trend-detail-mobile">${rows.map((row, index) => `<article class="trend-mobile-row"><header><strong>${escapeHtml(rowLabel(row, index))}</strong>${change(row, index, "span")}</header><div><span>独立 IP<b>${number(row.ip)}</b></span><span>访客数（UV）<b>${number(row.uv)}</b></span><span>浏览量（PV）<b>${number(row.pv)}</b></span><span>访问次数<b>${number(row.visits)}</b></span></div></article>`).join("")}</div>`;
}

function renderSettingsView() {
  const route = ROUTES[state.route];
  const isGlobal = state.route === "settings";
  const body = isGlobal ? globalSettingsPage() : accountSetting();
  const kicker = isGlobal ? "系统设置" : "账户与安全";
  const subtitle = isGlobal
    ? "管理数据保存周期、服务连接和 IP 库更新。"
    : `管理 ${state.account?.username || "管理员"} 的登录密码与操作记录。`;
  document.getElementById("content").innerHTML = `<div class="settings-page"><header class="page-heading"><div><span class="page-kicker">${escapeHtml(kicker)}</span><h1>${escapeHtml(route.label)}</h1><p>${escapeHtml(subtitle)}</p></div><a class="outline-button" href="${escapeAttr(routeURL("sites"))}">返回网站列表</a></header>${body}</div>`;
  if (isGlobal) refreshIPDBStatus(document.getElementById("ipdb-update-panel"), state.ipdbUpdate);
}

function globalSettingsPage() {
  const settings = state.globalSettings?.retention || {};
  const runtime = state.globalSettings?.runtime || {};
  const connections = state.runtimeSettings || {};
  const database = connections.database || {};
  const redisSettings = connections.redis || {};
  return `<section class="panel settings-panel global-settings-panel retention-panel"><div class="settings-panel-head"><div><h2>数据保存周期</h2><p>对所有网站统一生效。缩短周期会永久删除超期数据，延长周期不会恢复已删除数据。</p></div><span class="settings-scope">全局策略</span></div>
    <form id="global-retention-form" class="retention-form-grid">
      <label><span>原始事件</span><small>页面浏览与离开事件</small><span class="input-with-unit"><input id="global-retention-raw" type="number" min="1" max="3650" value="${escapeAttr(settings.raw_event_retention_days ?? 90)}" required><b>天</b></span></label>
      <label><span>会话明细</span><small>会话、页面视图和来源明细</small><span class="input-with-unit"><input id="global-retention-detail" type="number" min="1" max="3650" value="${escapeAttr(settings.detail_retention_days ?? 180)}" required><b>天</b></span></label>
      <label><span>聚合数据</span><small>报表聚合与日级 sketch</small><span class="input-with-unit"><input id="global-retention-aggregate" type="number" min="0" max="3650" value="${escapeAttr(settings.aggregate_retention_days ?? 0)}" required><b>天</b></span></label>
      <label><span>IP 指纹</span><small>用于独立 IP 去重的事实</small><span class="input-with-unit"><input id="global-retention-ip" type="number" min="1" max="3650" value="${escapeAttr(settings.ip_fact_retention_days ?? 30)}" required><b>天</b></span></label>
      <label><span>访客首次事实</span><small>用于新访客与老访客判断</small><span class="input-with-unit"><input id="global-retention-visitor" type="number" min="0" max="3650" value="${escapeAttr(settings.visitor_retention_days ?? 0)}" required><b>天</b></span></label>
      <div class="retention-form-foot"><div class="form-actions"><button class="solid-button" type="submit">保存全局周期</button></div></div>
    </form>
    <div class="notice-box"><strong>保存规则</strong><span>聚合数据和访客首次事实填 0 表示不自动清理。原始事件、会话明细和 IP 指纹为 1 至 3650 天。会话明细不能短于原始事件，有限的聚合周期不能短于会话明细。</span></div>
    <div class="panel-title"><h2 id="retention-job-title">清理任务</h2><button class="text-icon-button" id="retention-job-refresh" type="button" aria-label="刷新清理任务" title="刷新清理任务" hidden>${refreshIcon()}</button></div>
    <div id="retention-job-details" aria-live="polite"></div>
    <p id="retention-job-message" class="metric-data-note" role="status"></p>
  </section>
  <section class="panel settings-panel global-settings-panel connection-settings-panel"><div class="settings-panel-head"><div><h2>连接配置</h2><p>保存前测试 MariaDB、Redis 和 QQWry IPDB，重启服务后应用。</p></div><span id="runtime-restart-status" class="settings-scope" role="status"${connections.restart_required ? "" : " hidden"}>已保存，等待重启</span></div>
    <form id="runtime-settings-form" class="runtime-form">
      <fieldset><legend>MariaDB</legend><div class="runtime-fields db-fields">
        <label><span>主机</span><input id="runtime-db-host" value="${escapeAttr(database.host || "")}" required autocomplete="off"></label>
        <label><span>端口</span><input id="runtime-db-port" type="number" min="1" max="65535" value="${escapeAttr(database.port || 3306)}" required></label>
        <label><span>数据库</span><input id="runtime-db-name" value="${escapeAttr(database.name || "")}" required autocomplete="off"></label>
        <label><span>用户名</span><input id="runtime-db-user" value="${escapeAttr(database.user || "")}" required autocomplete="username"></label>
        ${runtimePasswordField("db")}
      </div></fieldset>
      <fieldset><legend>Redis</legend><div class="runtime-fields redis-fields">
        <label><span>主机</span><input id="runtime-redis-host" value="${escapeAttr(redisSettings.host || "")}" required autocomplete="off"></label>
        <label><span>端口</span><input id="runtime-redis-port" type="number" min="1" max="65535" value="${escapeAttr(redisSettings.port || 6379)}" required></label>
        <label><span>数据库编号</span><input id="runtime-redis-db" type="number" min="0" value="${escapeAttr(redisSettings.db ?? 0)}" required></label>
        ${runtimePasswordField("redis")}
      </div></fieldset>
      <fieldset><legend>IP 库</legend><div class="runtime-fields geo-fields">
        <label><span>QQWry IPDB 路径（服务端）</span><input id="runtime-geo-path" value="${escapeAttr(connections.geo_ipdb_path || runtime.geo_ipdb_path || "")}" required autocomplete="off"></label>
      </div></fieldset>
      <div id="runtime-checks" class="runtime-checks" aria-live="polite"></div>
      <div class="runtime-form-foot"><div class="runtime-security-note"><strong>配置文件</strong><span>${escapeHtml(runtime.runtime_config_path || "由 GOSTAT_RUNTIME_CONFIG_PATH 指定")}</span></div><div class="form-actions"><button class="outline-button" type="button" data-action="test-runtime-settings">测试连接</button><button class="solid-button" type="submit">测试并保存</button></div></div>
    </form>
  </section>
  ${ipdbUpdatePanel(state.ipdbUpdate)}
  <section class="panel settings-panel global-settings-panel"><div class="settings-panel-head"><div><h2>账号安全</h2><p>管理 ${escapeHtml(state.account?.username || "gostat")} 的密码与操作记录。</p></div><a class="outline-button" href="${escapeAttr(routeURL("account"))}">管理账号</a></div></section>
  <section class="panel settings-panel global-settings-panel"><div class="settings-panel-head"><div><h2>系统运行信息</h2><p>部署参数由环境变量控制，修改后需要重启服务。</p></div><span class="settings-scope">只读</span></div>
    <div class="runtime-grid">
      <div><span>访问地址</span><strong>${escapeHtml(runtime.base_url || state.baseURL)}</strong></div>
      <div><span>采集 worker</span><strong>${number(runtime.workers || 0)} 个</strong></div>
      <div><span>采集限流</span><strong>${number(runtime.collect_rate_per_minute || 0)} 次 / 分钟</strong></div>
      <div><span>登录限流</span><strong>${number(runtime.login_rate_per_minute || 0)} 次 / 分钟</strong></div>
      <div><span>限流身份</span><strong>${runtime.trust_proxy_headers ? "指定代理的 XFF 或 TCP 对端" : "TCP 对端"}</strong></div>
      <div><span>采集跨站限流</span><strong>${number(runtime.collect_peer_rate_per_minute || 0)} 次 / 分钟</strong></div>
      <div><span>安全 Cookie</span><strong>${runtime.secure_cookies ? "已开启" : "未开启"}</strong></div>
      <div><span>Prometheus</span><strong>${runtime.metrics_enabled ? "已启用" : "未配置"}</strong></div>
      <div><span>IP 库</span><strong id="runtime-geo-ready">${state.ipdbUpdate?.build_time ? "已加载" : "未加载"}</strong></div>
    </div>
  </section>`;
}

function ipdbUpdatePanel(status) {
  const intervals = [[0, "关闭"], [24, "每 24 小时"], [72, "每 3 天"], [168, "每 7 天"]];
  return `<section class="panel settings-panel global-settings-panel ipdb-settings-panel" id="ipdb-update-panel">
    <div class="settings-panel-head"><div><h2>IP 库更新</h2><p>从 QQWry 下载标准版，验证通过后自动加载。</p></div><button class="outline-button" type="button" data-action="update-ipdb"${status.running ? " disabled" : ""}>${status.running ? "正在更新" : "立即更新"}</button></div>
    <div id="ipdb-update-status" aria-live="polite">${ipdbStatusDetails(status)}</div>
    <form id="ipdb-schedule-form" class="form-stack ipdb-schedule-form"><label>定时更新<select id="ipdb-interval">${intervals.map(([value, label]) => `<option value="${value}"${value === status.interval_hours ? " selected" : ""}>${label}</option>`).join("")}</select></label><button class="solid-button" type="submit">保存更新周期</button></form>
  </section>`;
}

function settingsDateTime(value) {
  return value ? new Date(value).toLocaleString("zh-CN", { hour12: false }) : "—";
}

function ipdbStatusDetails(status) {
  const results = { updated: "已更新", unchanged: "已是最新版本", failed: "更新失败" };
  const version = status.version || (status.build_time ? settingsDateTime(status.build_time) : "未加载");
  const result = status.running ? "正在下载和校验" : (results[status.result] || "尚未检查");
  return `<dl class="ipdb-status-grid"><div><dt>当前版本</dt><dd>${escapeHtml(version)}</dd></div><div><dt>最近成功更新</dt><dd>${escapeHtml(settingsDateTime(status.last_updated_at))}</dd></div><div><dt>最近检查</dt><dd>${escapeHtml(settingsDateTime(status.last_checked_at))}</dd></div><div><dt>下次更新</dt><dd>${status.interval_hours ? escapeHtml(settingsDateTime(status.next_update_at)) : "已关闭"}</dd></div></dl>
    <p class="ipdb-result${status.result === "failed" && !status.running ? " error" : ""}">${escapeHtml(result)}${status.error && !status.running ? ` · ${escapeHtml(status.error)}` : ""}<span>${escapeHtml(status.path)}</span></p>`;
}

function runtimePasswordField(service) {
  return `<div class="runtime-password"><label><span>密码</span><input id="runtime-${service}-password" type="password" placeholder="留空沿用当前密码" autocomplete="new-password"></label>
    <label class="runtime-clear"><input id="runtime-${service}-clear" type="checkbox">清除已保存密码</label></div>`;
}

function accountSetting() {
  return `<section class="panel settings-panel"><div class="settings-panel-head"><div><h2>账户信息</h2><p>当前登录的管理员账户。</p></div></div><div class="key-value-list"><div><span>用户名</span><strong>${escapeHtml(state.account?.username || "gostat")}</strong></div><div><span>显示名称</span><strong>${escapeHtml(state.account?.name || "管理员")}</strong></div><div><span>网站数量</span><strong>${number(state.sites.length)}</strong></div></div></section>
    <section class="panel settings-panel"><div class="settings-panel-head"><div><h2>修改密码</h2><p>新密码的 UTF-8 长度须为 12 至 72 字节。修改成功后需要重新登录。</p></div></div><form id="account-password-form" class="form-stack"><label>当前密码<input id="password-current" type="password" autocomplete="current-password" required></label><label>新密码<input id="password-new" type="password" autocomplete="new-password" required></label><label>确认新密码<input id="password-confirm" type="password" autocomplete="new-password" required></label><div class="form-actions"><button class="solid-button" type="submit">更新密码</button></div></form></section>
    <section class="panel settings-panel"><div class="settings-panel-head"><div><h2>操作记录</h2><p>最近 100 条网站与账户操作。</p></div></div><div class="audit-list" id="account-audit"><span class="muted">正在读取操作记录</span></div></section>`;
}

async function loadAccountAudit() {
  const node = document.getElementById("account-audit");
  if (!node) return;
  try {
    const payload = await api("/api/admin/audit");
    const items = Array.isArray(payload.items) ? payload.items : [];
    node.innerHTML = items.length
      ? items.map((item) => `<div class="audit-row"><code>${escapeHtml(item.action)}</code><span>${escapeHtml(item.target_type)} ${escapeHtml(item.target_id || "")}</span><time>${escapeHtml(formatDateTime(item.created_at))}</time></div>`).join("")
      : '<span class="muted">暂无操作记录</span>';
  } catch (error) {
    node.innerHTML = `<span class="muted">审计日志暂时不可用：${escapeHtml(error.message)}</span>`;
  }
}

function renderExportView() {
  document.getElementById("content").innerHTML = `<div class="settings-page"><header class="page-heading"><div><h1>导出数据</h1><p>${escapeHtml(state.site.name)} · ${escapeHtml(state.site.timezone)}</p></div><a class="outline-button" href="${escapeAttr(routeURL("sites"))}">返回网站列表</a></header><section class="panel settings-panel"><div class="settings-panel-head"><div><h2>CSV 流量汇总</h2><p>导出 ${escapeHtml(rangeLabel())} 的 PV、UV、IP 与访问次数。</p></div><button type="button" class="solid-button" data-action="download-report">下载 CSV</button></div>${periodCountNote()}<p class="form-error" id="export-error" role="alert"></p></section></div>`;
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
  try {
    const response = await apiResponse(`/api/admin/export?${exportQuery()}`, { headers: { Accept: "text/csv" } });
    const file = await response.blob();
    if (button.isConnected) downloadFile(file, "gostat-report.csv");
  } catch (error) {
    if (!error.auth) errorNode.textContent = error.message;
  } finally {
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
  const left = Number(svg.dataset.plotLeft || 0);
  const right = Number(svg.dataset.plotRight || width);
  const progress = Math.max(0, Math.min(1, (x - left) / (right - left)));
  return Math.round(progress * (points.length - 1));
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
  if (event.target.closest("#retention-job-refresh")) return refreshRetentionJob();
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
  const pageButton = event.target.closest("[data-report-page]");
  if (pageButton) {
    state.page = Number(pageButton.dataset.reportPage);
    history.pushState(null, "", routeURL(state.route));
    loadReport();
    return;
  }
  const visitsPageButton = event.target.closest("[data-visits-page]");
  if (visitsPageButton) {
    if (visitsPageButton.dataset.visitsPage === "next" && state.payload?.next_cursor) {
      state.visitsCursorHistory.push(state.payload.next_cursor);
    } else if (visitsPageButton.dataset.visitsPage === "previous" && state.visitsCursorHistory.length > 1) {
      state.visitsCursorHistory.pop();
    } else {
      resetVisitsPagination();
    }
    state.visitsCursor = state.visitsCursorHistory.at(-1) || "";
    state.realtimeDetailKey = null;
    history.pushState({ visitsCursors: [...state.visitsCursorHistory] }, "", routeURL(state.route));
    loadReport();
    return;
  }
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
  const chartMetric = event.target.closest("[data-chart-metric]");
  if (chartMetric) {
    state.metric = chartMetric.dataset.chartMetric || "ip";
    syncReportURL();
    if (state.route === "trend") loadReport();
    else {
      const status = document.querySelector(".report-refresh-status");
      renderReport(state.payload || {});
      document.querySelector(".report-refresh-status").replaceWith(status);
      document.querySelector(`[data-chart-metric="${state.metric}"]`)?.focus({ preventScroll: true });
    }
    return;
  }
  const realtimeWindow = event.target.closest("[data-realtime-window]");
  if (realtimeWindow) {
    state.realtimeWindow = Number(realtimeWindow.dataset.realtimeWindow);
    syncReportURL();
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
  if (event.target.id === "ip-report-clear") {
    state.realtimeFilters.ip = "";
    state.page = 1;
    syncReportURL();
    loadReport();
    return;
  }
  const summaryMetric = event.target.closest("[data-summary-metric]");
  if (summaryMetric) {
    const metric = summaryMetric.dataset.summaryMetric;
    if (["ip", "uv", "pv", "visits"].includes(metric)) {
      state.metric = metric;
      state.page = 1;
      syncReportURL();
      loadReport();
    }
    return;
  }
  if (event.target.closest('[data-action="clear-realtime-filters"]')) {
    state.realtimeFilters = {};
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
    if (action.dataset.action === "delete-site") deleteSiteFromList(Number(action.dataset.siteId), action);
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
    state.visitor = visitor.dataset.visitor;
    if (state.route === "trend") state.granularity = "";
    state.page = 1;
    route({ hydrate: false });
    return;
  }
}

function handleTrendControlChange(event) {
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

function readRealtimeFilters(form) {
  const filters = {};
  for (const [key, entry] of new FormData(form)) {
    const value = key === "ip" ? entry.trim().replace(/\*+$/, "") : entry.trim();
    if (value) filters[key] = value;
  }
  return filters;
}

async function loadGlobalSettings() {
  const requestID = state.requestID;
  const content = document.getElementById("content");
  if (state.route === "settings" && content) {
    content.innerHTML = `<div class="settings-page"><header class="page-heading"><div><span class="page-kicker">系统设置</span><h1>设置</h1><p>正在读取全局配置。</p></div><a class="outline-button" href="${escapeAttr(routeURL("sites"))}">返回网站列表</a></header><div class="page-loader"><span class="loader-ring"></span><span>正在加载设置</span></div></div>`;
  }
  try {
    const [settings, runtime, ipdb] = await Promise.all([
      api("/api/admin/global-settings"),
      api("/api/admin/runtime-settings"),
      api("/api/admin/ipdb-updates"),
    ]);
    if (requestID !== state.requestID) return;
    state.globalSettings = settings;
    state.runtimeSettings = runtime;
    state.ipdbUpdate = ipdb;
    if (state.route === "settings") {
      renderSettingsView();
      await showRetentionJob(settings.config_version);
    }
  } catch (error) {
    if (!error.auth && requestID === state.requestID && state.route === "settings") {
      renderPageState("error", "设置加载失败", error.message, "重新加载", loadGlobalSettings);
    }
  }
}

function showRetentionJob(id) {
  state.retentionJob = { id, loading: false };
  return refreshRetentionJob();
}

async function refreshRetentionJob() {
  const task = state.retentionJob;
  const button = document.getElementById("retention-job-refresh");
  if (!button?.isConnected || state.settingsSuspended || !task || task.loading) return;
  const details = document.getElementById("retention-job-details");
  const message = document.getElementById("retention-job-message");
  task.loading = true;
  button.hidden = false;
  button.disabled = true;
  message.textContent = "正在读取任务进度";
  const current = () => button.isConnected && !state.settingsSuspended && state.retentionJob === task;
  try {
    if (task.id == null) {
      // 恢复的浏览器页面可能早于在其他标签页中保存的策略。
      const settings = await api("/api/admin/global-settings");
      if (!current()) return;
      task.id = settings.config_version;
    }
    if (button.dataset.jobId !== String(task.id)) {
      button.dataset.jobId = String(task.id);
      details.innerHTML = "";
      document.getElementById("retention-job-title").textContent = task.id ? `清理任务 #${task.id}` : "清理任务";
    }
    if (!task.id) {
      button.hidden = task.id === 0;
      message.textContent = task.id === 0 ? "暂无配置清理任务" : "服务端未提供清理任务编号";
      return;
    }
    const job = await api(`/api/admin/retention-jobs/${encodeURIComponent(task.id)}`);
    if (!current()) return;
    details.innerHTML = retentionJobDetails(job);
    message.textContent = "";
  } catch (error) {
    if (current() && !error.auth) {
      const stale = details.innerHTML ? "，仍显示上次结果" : "";
      message.textContent = `任务进度读取失败${stale}。${error.message}`;
    }
  } finally {
    task.loading = false;
    if (current()) button.disabled = false;
  }
}

function retentionJobDetails(job) {
  const labels = { scheduled: "等待执行", running: "正在清理", complete: "已完成", failed: "清理失败", superseded: "已被新配置替换" };
  const status = Object.hasOwn(labels, job.status) ? labels[job.status] : "未知状态";
  return `<dl class="ipdb-status-grid"><div><dt>任务状态</dt><dd>${status}</dd></div><div><dt>已删除行数</dt><dd>${number(job.deleted_rows)}</dd></div>
    <div><dt>计划时间</dt><dd>${settingsDateTime(job.scheduled_at)}</dd></div><div><dt>结束时间</dt><dd>${settingsDateTime(job.finished_at)}</dd></div></dl>
    ${job.error ? `<p class="form-error">错误摘要：${escapeHtml(job.error)}</p>` : ""}`;
}

function refreshIPDBStatus(panel, status) {
  if (!panel?.isConnected || state.settingsSuspended) return;
  clearTimeout(state.ipdbTimer);
  state.ipdbUpdate = status;
  const details = panel.querySelector("#ipdb-update-status");
  const html = ipdbStatusDetails(status);
  if (details.innerHTML !== html) details.innerHTML = html;
  const button = panel.querySelector('[data-action="update-ipdb"]');
  button.disabled = status.running;
  button.textContent = status.running ? "正在更新" : "立即更新";
  document.getElementById("runtime-geo-ready").textContent = status.build_time ? "已加载" : "未加载";
  state.ipdbTimer = setTimeout(async () => {
    if (!panel.isConnected || state.settingsSuspended) return;
    try {
      refreshIPDBStatus(panel, await api("/api/admin/ipdb-updates"));
    } catch (error) {
      if (!error.auth) refreshIPDBStatus(panel, status);
    }
  }, status.running ? 1500 : 30000);
}

async function changeIPDBUpdates(button, method, data) {
  const panel = button.closest("#ipdb-update-panel");
  button.disabled = true;
  try {
    const options = { method };
    if (data) options.body = JSON.stringify(data);
    const status = await api("/api/admin/ipdb-updates", options);
    refreshIPDBStatus(panel, status);
    if (panel.isConnected && method === "PUT") toast("IP 库更新周期已保存");
  } catch (error) {
    button.disabled = false;
    if (panel.isConnected) toast(error.message, true);
  } finally {
    if (method === "PUT") button.disabled = false;
  }
}

async function checkRuntimeSettings(form, save) {
  const payload = runtimeSettingsPayload();
  const controls = form.querySelectorAll("fieldset, button");
  const button = form.querySelector(save ? 'button[type="submit"]' : '[data-action="test-runtime-settings"]');
  if (button.disabled) return;
  const label = button.textContent;
  controls.forEach((control) => { control.disabled = true; });
  button.textContent = save ? "正在测试并保存" : "正在测试";
  renderRuntimeChecks([]);
  try {
    const response = await api(save ? "/api/admin/runtime-settings" : "/api/admin/runtime-settings/test", {
      method: save ? "PUT" : "POST", body: JSON.stringify(payload),
    });
    if (!form.isConnected) return;
    renderRuntimeChecks(response.checks || []);
    if (save) {
      form.querySelectorAll('input[type="password"]').forEach((input) => { input.value = ""; input.disabled = false; });
      form.querySelectorAll('.runtime-clear input').forEach((input) => { input.checked = false; });
      document.getElementById("runtime-restart-status").hidden = !response.restart_required;
      toast(response.restart_required ? "连接配置已保存，重启服务后生效" : "连接配置已保存");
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

async function deleteSiteFromList(id, button) {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site || button?.disabled || !window.confirm(`确定删除“${site.name}”吗？网站将停止采集并移出列表。已有数据仍按全局保存周期保留。`)) return;
  if (button) button.disabled = true;
  try {
    await api(`/api/admin/sites/${site.id}`, { method: "DELETE" });
    state.sites = state.sites.filter((item) => Number(item.id) !== Number(site.id));
    if (Number(state.site?.id) === Number(site.id)) {
      state.site = null;
      if (state.sites.length) selectSite(Number(state.sites[0].id));
      else rememberSiteSelection();
    }
    if (!button) closeDialog("site-config-dialog");
    toast("网站已删除");
    if (state.route === "sites") route({ hydrate: false });
  } catch (error) {
    if (!button) throw error;
    toast(error.message, true);
  } finally {
    if (button) button.disabled = false;
  }
}

function handleWorkspaceSubmit(event) {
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
    state.page = 1;
    if (state.route === "visits") resetVisitsPagination();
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
    syncReportURL();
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
  if (event.target.id === "runtime-settings-form") {
    event.preventDefault();
    checkRuntimeSettings(event.target, true);
  }
}

async function changePassword(event) {
  const current = document.getElementById("password-current").value;
  const next = document.getElementById("password-new").value;
  if (next !== document.getElementById("password-confirm").value) {
    toast("两次新密码输入不一致", true);
    return;
  }
  const byteLength = new TextEncoder().encode(next).length;
  if (byteLength < 12 || byteLength > 72) {
    toast("新密码的 UTF-8 长度须为 12 至 72 字节", true);
    return;
  }
  const button = event.target.querySelector('button[type="submit"]');
  if (button.disabled) return;
  button.disabled = true;
  button.textContent = "正在更新";
  try {
    await api("/api/admin/password", {
      method: "POST",
      body: JSON.stringify({ current_password: current, new_password: next }),
    });
  } catch (error) {
    button.disabled = false;
    button.textContent = "更新密码";
    toast(error.message, true);
    return;
  }
  window.location.replace("/login");
}

async function saveGlobalRetention(event) {
  const form = event.target;
  const button = form.querySelector('button[type="submit"]');
  if (button.disabled) return;
  const payload = {
    raw_event_retention_days: Number(document.getElementById("global-retention-raw").value),
    detail_retention_days: Number(document.getElementById("global-retention-detail").value),
    aggregate_retention_days: Number(document.getElementById("global-retention-aggregate").value),
    ip_fact_retention_days: Number(document.getElementById("global-retention-ip").value),
    visitor_retention_days: Number(document.getElementById("global-retention-visitor").value),
  };
  if (payload.detail_retention_days < payload.raw_event_retention_days) {
    toast("会话明细不能短于原始事件周期", true);
    return;
  }
  if (payload.aggregate_retention_days > 0 && payload.aggregate_retention_days < payload.detail_retention_days) {
    toast("有限的聚合数据保存周期不能短于会话明细周期", true);
    return;
  }
  const current = state.globalSettings.retention;
  const changed = Object.entries(payload).filter(([key, days]) => days !== current[key]);
  if (!changed.length) {
    toast("保存周期没有变化");
    return;
  }
  const shortened = changed.some(([key, days]) => days > 0 && (current[key] === 0 || days < current[key]));
  if (shortened && !window.confirm("缩短周期会永久删除所有网站的超期数据。确定继续吗？")) return;
  button.disabled = true;
  button.textContent = "正在保存";
  try {
    const response = await api("/api/admin/global-settings", { method: "PUT", body: JSON.stringify(payload) });
    if (!form.isConnected) return;
    Object.assign(state.globalSettings, response);
    toast("全局保存周期已更新");
    return showRetentionJob(response.job_id ?? response.config_version);
  } catch (error) {
    if (form.isConnected && !error.auth) toast(error.message, true);
  } finally {
    button.disabled = false;
    button.textContent = "保存全局周期";
  }
}

function openReport(id) {
  selectSite(id);
  navigate("overview");
}

function openTrackingCode(id) {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site) return;
  state.trackingSite = site;
  const endpoint = window.location.protocol === "https:" ? state.baseURL.replace(/^http:/, "https:") : state.baseURL;
  let scriptURL;
  try { scriptURL = new URL("/assets/tracker.js", endpoint); } catch (_) { scriptURL = new URL("/assets/tracker.js", window.location.origin); }
  document.getElementById("tracking-code").textContent = `<script async src="${escapeAttr(scriptURL.href)}"\n  data-site-key="${escapeAttr(site.public_key)}"></script>`;
  document.getElementById("code-dialog-site").textContent = site.name;
  document.getElementById("code-copy-status").textContent = "";
  openDialog("code-dialog");
}

function openSiteConfig(id) {
  const site = state.sites.find((item) => Number(item.id) === id);
  if (!site) return;
  state.configSiteID = site.id;
  document.getElementById("config-site-name").value = site.name || "";
  document.getElementById("config-site-domain").value = site.domain || "";
  setTimezoneValue("config-site-timezone", site.timezone);
  openDialog("site-config-dialog");
}

function openAddSite() {
  openDialog("add-site-dialog");
}

function openDialog(id) {
  const dialog = document.getElementById(id);
  if (!dialog || dialog.open) return;
  const errorNode = dialog.querySelector(".form-error");
  if (errorNode) errorNode.textContent = "";
  dialog.showModal();
  if (id === "add-site-dialog") document.getElementById("new-site-name").focus();
  else dialog.querySelector(".modal-close")?.focus();
}

function closeDialog(id) {
  const dialog = document.getElementById(id);
  if (dialog?.open) dialog.close();
}

async function addSite(event) {
  event.preventDefault();
  await siteDialogRequest("add-site-dialog", async () => {
    const payload = await api("/api/admin/sites", {
      method: "POST",
      body: JSON.stringify({
        name: document.getElementById("new-site-name").value.trim(),
        domain: document.getElementById("new-site-domain").value.trim(),
        timezone: document.getElementById("new-site-timezone").value,
      }),
    });
    const site = payload.site || payload;
    if (!site?.id) throw new Error("网站创建响应格式异常");
    state.sites.push(site);
    event.target.reset();
    setTimezoneValue("new-site-timezone", "Asia/Shanghai");
    closeDialog("add-site-dialog");
    toast("网站已添加");
    if (!state.site) selectSite(Number(site.id));
    if (state.route === "sites") route({ hydrate: false });
    else populateSiteChrome();
  });
}

async function saveSite(event) {
  event.preventDefault();
  const id = state.configSiteID;
  await siteDialogRequest("site-config-dialog", async () => {
    const payload = await api(`/api/admin/sites/${id}`, {
      method: "PUT",
      body: JSON.stringify({
        name: document.getElementById("config-site-name").value.trim(),
        domain: document.getElementById("config-site-domain").value.trim(),
        timezone: document.getElementById("config-site-timezone").value,
      }),
    });
    replaceSite(payload);
    closeDialog("site-config-dialog");
    toast("网站设置已保存");
    if (state.route === "sites") route({ hydrate: false });
  });
}

async function rotateSiteKey() {
  if (!window.confirm("轮换后旧统计代码会立即失效，确定继续吗？")) return;
  const id = state.configSiteID;
  await siteDialogRequest("site-config-dialog", async () => {
    const payload = await api(`/api/admin/sites/${id}/rotate-key`, { method: "POST" });
    replaceSite(payload);
    closeDialog("site-config-dialog");
    toast("统计密钥已轮换");
  });
}

async function deleteSite() {
  await siteDialogRequest("site-config-dialog", () => deleteSiteFromList(Number(state.configSiteID)));
}

async function siteDialogRequest(id, request) {
  const dialog = document.getElementById(id);
  if (dialog.getAttribute("aria-busy") === "true") return;
  const controls = dialog.querySelectorAll("button, input, select");
  const errorNode = dialog.querySelector(".form-error");
  errorNode.textContent = "";
  dialog.setAttribute("aria-busy", "true");
  controls.forEach((control) => { control.disabled = true; });
  try {
    await request();
  } catch (error) {
    if (!error.auth) errorNode.textContent = error.message;
  } finally {
    dialog.removeAttribute("aria-busy");
    controls.forEach((control) => { control.disabled = false; });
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

async function loadSiteMetrics() {
  const status = document.getElementById("site-metrics-status");
  const retry = document.querySelector('[data-action="retry-site-metrics"]');
  if (!status || retry.disabled) return;
  const pending = [...document.querySelectorAll("[data-site-row]:not([data-metrics-loaded])")];
  retry.disabled = true;
  retry.hidden = true;
  status.textContent = "正在读取流量";
  let failed = 0;
  const read = async () => {
    while (status.isConnected && pending.length) {
      const row = pending.shift();
      const site = state.sites.find(({ id }) => String(id) === row.dataset.siteRow);
      if (!site) continue;
      try {
        const today = siteLocalDate(site.timezone);
        const query = new URLSearchParams({ site_id: String(site.id), start: today, end: today, compare: "none" });
        const payload = await api(`/api/admin/v2/overview?${query}`);
        const metrics = { ...payload.overview?.today };
        const yesterday = payload.overview?.yesterday || {};
        for (const metric of ["pv", "uv", "ip"]) metrics[`yesterday_${metric}`] = yesterday[metric];
        for (const cell of row.querySelectorAll("[data-metric]")) cell.textContent = number(metrics[cell.dataset.metric]);
        row.setAttribute("data-metrics-loaded", "");
      } catch (error) {
        if (error.auth) return;
        failed++;
      }
    }
  };
  await Promise.all(Array.from({ length: Math.min(pending.length, SITE_METRICS_CONCURRENCY) }, read));
  if (!status.isConnected) return;
  status.textContent = failed ? `${number(failed)} 个网站的流量读取失败` : "";
  retry.hidden = !failed;
  retry.disabled = false;
}

function siteLocalDate(timeZone) {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: timeZone || "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(new Date());
  const value = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  return `${value.year}-${value.month}-${value.day}`;
}

function startRealtime() {
  stopRealtime();
  state.realtimeTimer = window.setInterval(() => {
    if (!document.hidden && state.route === "realtime" && !state.reportPending) loadReport();
  }, 30000);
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

function todayTrafficTable(values) {
  const rows = [
    ["today", "今日", values.today],
    ["yesterday", "昨日", values.yesterday],
    ["forecast", "预计今日", values.forecast],
    ["yesterday_at_now", "昨日此时", values.yesterdayAtNow],
  ];
  const columns = [
    ["uv", "访客数（UV）", "number"],
    ["ip", "IP 数", "number"],
    ["pv", "浏览量（PV）", "number"],
    ["sessions", "会话数", "number"],
    ["bounce_rate", "跳出率", "percent"],
    ["avg_duration", "平均访问时长", "duration"],
  ];
  return `<div class="today-traffic-grid"><div class="today-traffic-grid-head"><span>时间</span>${columns.map(([, label, , short]) => `<span>${escapeHtml(short || label)}</span>`).join("")}</div>
    ${rows.map(([key, label, data]) => `<div class="today-traffic-grid-row" data-traffic-row="${key}"><span class="today-traffic-period">${escapeHtml(label)}</span>${columns.map(([field, label, type]) => `<div class="today-traffic-value" data-field="${field}"><span>${escapeHtml(label)}</span><strong>${trafficValue(field === "bounce_rate" && !data?.bounce_rate_available ? null : data?.[field], type)}</strong></div>`).join("")}</div>`).join("")}
  </div>`;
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

function reportPagination(count, route, total) {
  if (!isPaginatedReport(route.report)) {
    return count ? `<div class="pagination"><span>显示 ${number(count)} 条${route.report === "spider" ? " · 最多 100 条" : ""}</span></div>` : "";
  }
  const previous = state.page > 1;
  const next = state.page < MAX_REPORT_PAGE && count === REPORT_PAGE_SIZE && (total == null || state.page * REPORT_PAGE_SIZE < total);
  if (!count && !previous) return "";
  const first = (state.page - 1) * REPORT_PAGE_SIZE + 1;
  const shown = count ? `第 ${number(first)}–${number(first + count - 1)} 条` : "此页无记录";
  return `<nav class="pagination" aria-label="报表分页"><span>${shown}${total == null ? "" : ` · 共 ${number(total)} 条`}</span>
    <button class="outline-button" type="button" data-report-page="${state.page - 1}"${previous ? "" : " disabled"}>上一页</button>
    <button class="outline-button" type="button" data-report-page="${state.page + 1}"${next ? "" : " disabled"}>下一页</button>
  </nav>`;
}

function dimensionLabel(key) {
  return {
    source: "来源分类", search_keyword: "搜索关键词", source_domain: "来路域名", page: "页面", landing: "入口页面", region: "省份 / 地区", browser: "浏览器", device: "客户端类型", os: "操作系统", visitor: "访客类型", isp: "运营商", language: "页面语言", resolution: "屏幕分辨率", ip: "IP 地址", spider: "搜索引擎蜘蛛", keyword: "搜索关键词", engine: "搜索引擎", external: "外部来路域名", domain: "受访域名",
  }[key] || "名称";
}

function metricLabel(key) {
  return { ip: "独立 IP", uv: "访客数（UV）", pv: "浏览量（PV）", visits: "访问次数" }[key] || key;
}

function visitorLabel() {
  return { all: "全部访客", new: "新访客", old: "老访客" }[state.visitor];
}

function rangeLabel() {
  return state.range.start === state.range.end ? state.range.start : `${state.range.start} 至 ${state.range.end}`;
}

function unavailableNote(reason, label = "当前筛选") {
  if (!reason) return "";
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
  return new Intl.DateTimeFormat("zh-CN", { timeZone: state.site?.timezone || "Asia/Shanghai", month: "2-digit", day: "2-digit", hour: "2-digit", hourCycle: "h23" }).format(date);
}

function trendBucketLabel(start, end) {
  const startDate = new Date(start);
  const endDate = new Date(end);
  if (Number.isNaN(startDate.valueOf())) return String(start || "");
  const timeZone = state.site?.timezone || "Asia/Shanghai";
  if (!Number.isNaN(endDate.valueOf()) && endDate - startDate >= 20 * 60 * 60 * 1000) {
    return new Intl.DateTimeFormat("zh-CN", { timeZone, month: "2-digit", day: "2-digit" }).format(startDate);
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
  return new Intl.DateTimeFormat("en", { timeZone, timeZoneName: "longOffset" })
    .formatToParts(date)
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
  return new Intl.DateTimeFormat("zh-CN", {
    timeZone: state.site?.timezone || "Asia/Shanghai",
    month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
  }).format(date);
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
    response = await fetch(url, { ...options, headers, credentials: "same-origin" });
  } catch {
    throw new Error("无法连接统计服务");
  }
  if (response.status === 401) {
    window.location.replace("/login");
    const error = new Error("登录已过期");
    error.auth = true;
    throw error;
  }
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    const error = new Error(body.message || body.error || `请求失败（${response.status}）`);
    error.body = body;
    throw error;
  }
  return response;
}

async function api(url, options) {
  const response = await apiResponse(url, options);
  return response.status === 204 ? {} : response.json();
}

function readCookie(name) {
  const item = document.cookie.split(";").map((value) => value.trim()).find((value) => value.startsWith(`${name}=`));
  return item ? decodeURIComponent(item.slice(name.length + 1)) : "";
}

async function logout(event) {
  event.preventDefault();
  const button = event.currentTarget;
  if (button.disabled) return;
  button.disabled = true;
  try {
    await api("/api/auth/logout", { method: "POST" });
    window.location.replace("/login");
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
