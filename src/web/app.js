"use strict";

const el = id => document.getElementById(id);
const fields = {
  broker: ["Broker 地址", "broker"], cluster: ["集群名", "cluster"], topic: ["Topic", "text"],
  group: ["消费组", "text"], brokerName: ["Broker 名称", "brokerName"], queue: ["队列 ID", "number"],
  readQueues: ["readQueueNums", "number", true], writeQueues: ["writeQueueNums", "number", true],
  perm: ["权限 perm", ["4", "6", "7", "2", "0", "1", "3", "5"], true],
  messageType: ["消息类型", ["NORMAL", "FIFO", "DELAY", "TRANSACTION", "PRIORITY", "LITE", "MIXED"], true],
  consumeEnable: ["允许消费", ["true", "false"], true], retryMaxTimes: ["最大重试次数", "number", true],
  consumeTimeoutMinute: ["消费超时（分钟）", "number", true], removeOffset: ["清理消费位点", ["false", "true"]],
  from: ["开始时间（本地）", "datetime-local"], to: ["结束时间（本地）", "datetime-local"],
  key: ["消息 Key", "text"], messageId: ["消息 ID", "text"],
  filter: ["用户过滤", "text", true], username: ["用户名", "text"], password: ["新密码", "password", true],
  type: ["用户类型", ["Normal", "Super"]], status: ["用户状态", ["Enable", "Disable"]],
  resources: ["资源（逗号分隔）", "text"], actions: ["动作（逗号分隔）", "text"],
  sourceIps: ["来源 IP（逗号分隔）", "text", true], decision: ["授权结果", ["Allow", "Deny"]]
};
const topicFields = ["broker", "topic", "readQueues", "writeQueues", "perm", "messageType"];
const groupFields = ["broker", "group", "consumeEnable", "retryMaxTimes", "consumeTimeoutMinute"];
const pages = {
  "集群": [["clusters", "集群拓扑"], ["broker", "Broker 配置和运行指标", ["broker"]]],
  "Topic": [["topics", "查看列表"], ["topic", "查看配置", ["broker", "topic"]],
    ["topic-route", "查看路由", ["topic"]], ["topic-create", "新增 Topic", topicFields, true],
    ["topic-update", "修改 Topic", topicFields, true], ["topic-delete", "删除集群内 Topic", ["cluster", "topic"], true]],
  "消费组": [["groups", "查看列表", ["broker"]], ["group", "消费组配置、连接和积压", ["broker", "group"]],
    ["group-create", "新增消费组", groupFields, true], ["group-update", "修改消费组", groupFields, true],
    ["group-delete", "删除消费组", ["broker", "group", "removeOffset"], true]],
  "生产者": [["producers", "查看在线连接", ["broker"]]],
  "消息": [["messages-time", "按时间范围分页", ["topic", "brokerName", "queue", "from", "to"]],
    ["messages-key", "按 Key 查询", ["topic", "key", "from", "to"]], ["messages-id", "按 ID 查询", ["topic", "messageId"]]],
  "ACL 用户": [["users", "查看用户", ["broker", "filter"]], ["acl", "查看授权", ["broker", "username"]],
    ["user-update", "修改用户", ["broker", "username", "type", "status", "password"], true],
    ["acl-update", "修改授权", ["broker", "username", "resources", "actions", "sourceIps", "decision"], true]]
};
let environments = [];
let page = "集群";
let topology = {};
let cursor;
let previous;
let environmentVersion = 0;

function addOption(select, value, label) {
  select.add(new Option(label, value));
}

function selectPage(name) {
  page = name;
  el("title").textContent = name;
  for (const button of el("tabs").children) {
    button.setAttribute("aria-current", button.textContent === name ? "page" : "false");
  }
  const writable = environments.find(env => env.id === el("environment").value)?.writable;
  el("operation").replaceChildren();
  for (const [action, title, , write] of pages[name]) {
    if (!write || writable) addOption(el("operation"), action, title);
  }
  renderFields();
}

function renderFields() {
  const operation = pages[page].find(([action]) => action === el("operation").value);
  el("fields").replaceChildren();
  el("results").replaceChildren();
  el("status").textContent = "";
  el("next").hidden = true;
  for (const field of operation?.[2] ?? []) {
    const [title, kind, optional] = fields[field];
    const wrapper = document.createElement("label");
    wrapper.textContent = title + (optional ? "（可选）" : "");
    let choices = Array.isArray(kind) ? kind : null;
    const brokerData = Object.entries(topology.brokerAddrTable ?? {});
    if (kind === "cluster") choices = Object.keys(topology.clusterAddrTable ?? {});
    if (kind === "brokerName") choices = brokerData.map(([name]) => name);
    if (kind === "broker") choices = brokerData.flatMap(([, item]) =>
      Object.entries(item.brokerAddrs ?? {}).filter(([role]) => !operation[3] || role === "0").map(([, value]) => value));
    const control = document.createElement(choices?.length ? "select" : "input");
    control.name = field;
    control.required = !optional;
    if (choices?.length) {
      if (optional) addOption(control, "", "保留默认值或当前值");
      for (const choice of new Set(choices)) addOption(control, choice, choice);
    } else {
      control.type = ["number", "password", "datetime-local"].includes(kind) ? kind : "text";
      if (kind === "datetime-local") {
        const date = new Date(Date.now() - (field === "from" ? 3_600_000 : 0));
        date.setMinutes(date.getMinutes() - date.getTimezoneOffset());
        control.value = date.toISOString().slice(0, 16);
      }
      if (field === "queue") control.value = "0";
    }
    wrapper.append(control);
    el("fields").append(wrapper);
  }
}

async function call(payload) {
  const response = await fetch("/api/operation", {
    method: "POST",
    headers: {"Content-Type": "application/json", "X-Console-Request": "console"},
    body: JSON.stringify(payload)
  });
  const body = await response.json();
  if (!response.ok) throw new Error(body.error);
  return body;
}

async function changeEnvironment() {
  const id = el("environment").value;
  const version = ++environmentVersion;
  topology = {};
  const env = environments.find(item => item.id === id);
  el("mode").textContent = env?.writable ? "可写" : "只读";
  selectPage(page);
  el("submit").disabled = true;
  try {
    const data = await call({environment: id, action: "clusters"});
    if (version !== environmentVersion) return;
    topology = data;
    renderFields();
    if (page === "集群") renderResult(data);
  } catch (error) {
    if (version === environmentVersion) el("status").textContent = error.message;
  } finally {
    if (version === environmentVersion) el("submit").disabled = false;
  }
}

function content(value) {
  if (value === null || typeof value !== "object") return document.createTextNode(String(value ?? ""));
  const details = document.createElement("details");
  const summary = document.createElement("summary");
  summary.textContent = "展开";
  const pre = document.createElement("pre");
  pre.textContent = JSON.stringify(value, null, 2);
  details.append(summary, pre);
  return details;
}

function renderResult(data) {
  const output = el("results");
  output.replaceChildren();
  let values = data.messages ?? data;
  if (data.brokerAddrTable) {
    values = Object.entries(data.brokerAddrTable).flatMap(([broker, item]) =>
      Object.entries(item.brokerAddrs ?? {}).map(([id, address]) => ({集群: item.cluster, Broker: broker, ID: id, 地址: address})));
  }
  if (!Array.isArray(values)) {
    values = Object.entries(values).map(([字段, 值]) => ({字段, 值}));
  } else if (values.some(value => typeof value !== "object")) {
    values = values.map(名称 => ({名称}));
  }
  if (!values.length) {
    output.textContent = "没有匹配记录";
    return;
  }
  const table = document.createElement("table");
  const columns = [...new Set(values.flatMap(value => Object.keys(value)))];
  const header = table.createTHead().insertRow();
  for (const key of columns) {
    const th = document.createElement("th");
    th.textContent = key;
    header.append(th);
  }
  const tbody = table.createTBody();
  for (const value of values) {
    const row = tbody.insertRow();
    for (const key of columns) row.insertCell().append(content(value[key]));
  }
  output.append(table);
}

async function execute(payload) {
  const version = environmentVersion;
  const action = payload.action;
  el("submit").disabled = true;
  el("next").hidden = true;
  el("status").textContent = "正在请求 RocketMQ…";
  try {
    const result = await call(payload);
    if (version !== environmentVersion || action !== el("operation").value) return;
    el("status").textContent = "请求完成";
    renderResult(result);
    cursor = result.nextOffset;
    el("next").hidden = !result.hasMore;
  } catch (error) {
    if (version === environmentVersion) {
      el("results").replaceChildren();
      el("status").textContent = error.message;
    }
  } finally {
    if (version === environmentVersion) el("submit").disabled = false;
  }
}

el("command").addEventListener("submit", event => {
  event.preventDefault();
  const [action, title, , write] = pages[page].find(([name]) => name === el("operation").value);
  const data = Object.fromEntries([...new FormData(event.currentTarget)].filter(([, value]) => value !== ""));
  for (const field of ["from", "to"]) if (data[field]) data[field] = new Date(data[field]).toISOString();
  const environment = el("environment").value;
  const envName = environments.find(item => item.id === environment).label;
  if (write && !confirm([envName, title, data.broker ?? data.cluster, data.topic ?? data.group ?? data.username].join(" / "))) return;
  previous = {environment, action, ...data};
  execute(previous);
});
el("next").addEventListener("click", () => execute({...previous, offset: cursor}));
el("environment").addEventListener("change", changeEnvironment);
el("operation").addEventListener("change", renderFields);

async function initialize() {
  const response = await fetch("/api/environments");
  if (!response.ok) throw new Error("读取环境失败");
  environments = await response.json();
  for (const env of environments) addOption(el("environment"), env.id, env.label);
  for (const title of Object.keys(pages)) {
    const button = document.createElement("button");
    button.textContent = title;
    button.addEventListener("click", () => selectPage(title));
    el("tabs").append(button);
  }
  await changeEnvironment();
}

initialize().catch(error => { el("status").textContent = error.message; });
