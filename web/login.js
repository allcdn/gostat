"use strict";

document.getElementById("login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = event.target.querySelector("button");
  if (button.disabled) return;
  button.disabled = true;
  button.textContent = "正在登录";
  const error = document.getElementById("login-error");
  error.textContent = "";
  try {
    const response = await fetch("/api/auth/login", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({
        username: document.getElementById("username").value.trim(),
        password: document.getElementById("password").value,
      }),
    });
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      const requestID = body.request_id ? `（请求编号：${body.request_id}）` : "";
      throw new Error((body.message || "用户名或密码不正确") + requestID);
    }
    window.location.replace("/user/");
  } catch (err) {
    error.textContent = err instanceof TypeError ? "无法连接统计服务，请重试。" : err.message;
    button.disabled = false;
    button.textContent = "登录";
  }
});
