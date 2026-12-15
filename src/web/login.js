"use strict";
const form = document.querySelector("form");
const submit = form.querySelector("button");
const statusText = document.getElementById("status");
window.addEventListener("pageshow", () => form.reset());
form.onsubmit = async event => {
  event.preventDefault();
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
      location.replace("/");
      return;
    }
    statusText.textContent = "登录失败，请检查用户名和密码";
  } catch {
    statusText.textContent = "连接失败，请重试";
  }
  form.elements.password.value = "";
  submit.disabled = false;
};
