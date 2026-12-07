"use strict";

(function () {
  const form = document.getElementById("test-form");
  const keyInput = document.getElementById("site-key");
  const statusNode = document.getElementById("status");
  document.getElementById("test-page-url").textContent = new URL("/tracker-test", location.origin).href;

  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const button = form.querySelector('button[type="submit"]');
    if (button.disabled) return;
    const siteKey = keyInput.value.trim();
    if (!siteKey) {
      statusNode.textContent = "请填写网站密钥。";
      keyInput.focus();
      return;
    }
    const script = document.createElement("script");
    script.src = "/assets/tracker.js";
    script.dataset.siteKey = siteKey;
    script.dataset.siteHost = location.hostname;
    button.disabled = true;
    keyInput.disabled = true;
    statusNode.textContent = "正在加载统计脚本。";
    script.onload = () => {
      statusNode.textContent = "统计脚本已加载，请到实时访客确认是否收到测试浏览。";
      document.getElementById("tracker-reset").hidden = false;
    };
    script.onerror = () => {
      statusNode.textContent = "统计脚本加载失败，可以重试。";
      button.disabled = false;
      keyInput.disabled = false;
      script.remove();
    };
    document.body.appendChild(script);
  });
})();
