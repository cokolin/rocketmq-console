"use strict";
const form = document.querySelector("form");
const submit = form.querySelector("button");
const statusText = document.getElementById("status");
async function loadOptions() {
  const response = await fetch("/api/login-options");
  if (!response.ok) throw Error();
  const selected = new URLSearchParams(location.search).get("env");
  for (const item of await response.json()) {
    const match = selected === item.id;
    form.elements.environment.add(new Option(item.label, item.id, match, match));
  }
  submit.disabled = false;
}
window.addEventListener("pageshow", () => form.reset());
loadOptions().catch(()=>{ statusText.textContent = tr("读取环境失败，请刷新重试"); });
form.onsubmit = async event => {
  event.preventDefault();
  if (!form.checkValidity()) {
    statusText.textContent = tr("请选择环境并填写 ACL 用户名和密码。");
    form.querySelector(":invalid")?.focus();
    return;
  }
  submit.disabled = true;
  statusText.textContent = "";
  try {
    const response = await fetch("/api/login", {
      method: "POST",
      headers: {"Content-Type":"application/json", "X-Console-Request":"console"},
      body: JSON.stringify(Object.fromEntries(new FormData(form)))
    });
    if (response.status === 204) {
      form.reset();
      const channel = new BroadcastChannel("rocketmq-console-logout");
      channel.postMessage("login");
      channel.close();
      location.replace("/");
      return;
    }
    statusText.textContent = uiError((await response.json()).error) || tr("登录失败");
  } catch {
    statusText.textContent = tr("连接失败，请重试");
  }
  form.elements.password.value = "";
  submit.disabled = false;
};
