(() => {
  const storageKey = "gostat.theme";
  const darkScheme = window.matchMedia?.("(prefers-color-scheme: dark)");
  const themeColor = document.querySelector('meta[name="theme-color"]');
  let mode = "system";
  let storedValue = null;
  let select;

  function normalizeMode(value) {
    return value === "light" || value === "dark" ? value : "system";
  }

  function applyTheme() {
    const dark = mode === "dark" || (mode === "system" && darkScheme?.matches);
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    themeColor.content = dark ? "#1c1c1f" : "#ffffff";
    if (select) select.value = mode;
  }

  function syncStoredMode() {
    try {
      const value = window.localStorage.getItem(storageKey);
      // 写入失败时保留当前页的选择，直到存储中的值发生变化。
      if (value !== storedValue) {
        storedValue = value;
        mode = normalizeMode(value);
      }
    } catch {}
    applyTheme();
  }

  syncStoredMode();
  document.addEventListener("DOMContentLoaded", () => {
    select = document.getElementById("theme-mode");
    if (!select) return;
    select.value = mode;
    select.addEventListener("change", () => {
      mode = normalizeMode(select.value);
      try {
        window.localStorage.setItem(storageKey, mode);
        storedValue = mode;
      } catch {}
      applyTheme();
    });
  });

  darkScheme?.addEventListener?.("change", applyTheme);
  window.addEventListener("storage", (event) => {
    if (event.key === storageKey || event.key === null) syncStoredMode();
  });
  window.addEventListener("pageshow", syncStoredMode);
})();
