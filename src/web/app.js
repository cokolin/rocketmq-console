"use strict";

const el = id => document.getElementById(id);
function permissionLabel(value) {
  const access = [tr("不可读写"), tr("只写"), tr("只读"), tr("可读写")];
  if (!/^[0-7]$/.test(String(value))) return value ?? "—";
  return value + " · " + access[value >> 1] + (value & 1 ? tr("，可作继承模板") : "");
}

const fields = {
  broker: [tr("Broker 地址"), "broker"], cluster: [tr("集群名"), "cluster"], topic: ["Topic", "text"],
  group: [tr("消费组"), "text"], brokerName: [tr("Broker 名称"), "brokerName"], queue: [tr("队列 ID"), "number"],
  readQueues: ["readQueueNums", "number", true], writeQueues: ["writeQueueNums", "number", true],
  perm: [tr("权限 perm"), ["0", "1", "2", "3", "4", "5", "6", "7"], true],
  messageType: [tr("消息类型"), ["NORMAL", "FIFO", "DELAY", "TRANSACTION", "PRIORITY", "LITE", "MIXED"], true],
  queueType: [tr("队列类型"), ["SimpleCQ", "BatchCQ"]],
  cleanupPolicy: [tr("清理策略"), ["DELETE", "COMPACTION"]],
  consumeMessageOrderly: [tr("顺序消费"), "checkbox"],
  consumeFromMinEnable: [tr("允许从最小位点消费"), "checkbox"],
  consumeBroadcastEnable: [tr("允许广播消费"), "checkbox"],
  notifyConsumerIdsChangedEnable: [tr("消费者变更通知"), "checkbox"],
  priorityFactor: [tr("优先级因子（0～100）"), "number"],
  retryQueueNums: [tr("重试队列数"), "number"],
  brokerId: [tr("消费 Broker ID"), "number"],
  whichBrokerWhenConsumeSlowly: [tr("慢消费 Broker ID"), "number"],
  retryPolicy: [tr("重试策略"), ["CUSTOMIZED", "EXPONENTIAL"]],
  consumeEnable: [tr("允许消费"), "checkbox"], retryMaxTimes: [tr("最大重试次数"), "number", true],
  consumeTimeoutMinute: [tr("消费超时（分钟）"), "number", true], removeOffset: [tr("清理消费位点"), "checkbox"],
  from: [tr("开始时间（本地）"), "datetime-local"], to: [tr("结束时间（本地）"), "datetime-local"],
  key: [tr("消息 Key"), "text"], messageId: [tr("消息 ID"), "text"],
  filter: [tr("用户过滤"), "text", true], username: [tr("用户名"), "text"], confirmUsername: [tr("再次输入用户名"), "text"], password: [tr("新密码"), "password", true],
  type: [tr("用户类型"), ["Normal", "Super"]], status: [tr("用户状态"), ["Enable", "Disable"]],
  resources: [tr("资源（逗号分隔）"), "text"], actions: [tr("动作"), "text"],
  sourceIps: [tr("来源 IP（逗号分隔）"), "text", true], decision: [tr("授权结果"), ["Allow", "Deny"]]
};
const topicAdvanced = ["queueType", "cleanupPolicy"];
const groupAdvanced = ["retryPolicy", "retryQueueNums", "consumeFromMinEnable", "consumeBroadcastEnable",
  "notifyConsumerIdsChangedEnable", "brokerId", "whichBrokerWhenConsumeSlowly"];
const topicFields = ["broker", "topic", "readQueues", "writeQueues", "perm", "messageType", ...topicAdvanced];
const groupFields = ["broker", "group", "consumeEnable", "consumeMessageOrderly", "retryMaxTimes", "consumeTimeoutMinute", "priorityFactor", ...groupAdvanced];
const pages = {
  "集群": [["clusters", tr("集群拓扑"), ["cluster"]], ["broker", tr("Broker 配置和运行指标"), ["broker"]]],
  "Topic": [["topics", tr("查看列表")], ["topic", tr("查看配置"), ["broker", "topic"]],
    ["topic-route", tr("查看路由"), ["topic"]], ["topic-create", tr("新增 Topic"), topicFields, true],
    ["topic-update", tr("修改 Topic"), topicFields, true], ["topic-delete", tr("删除集群内 Topic"), ["cluster", "topic"], true]],
  "消费组": [["groups", tr("查看列表"), ["broker"]], ["group", tr("消费组配置、连接和积压"), ["broker", "group"]],
    ["group-create", tr("新增消费组"), groupFields, true], ["group-update", tr("修改消费组"), groupFields, true],
    ["group-delete", tr("删除消费组"), ["broker", "group", "removeOffset"], true]],
  "生产者": [["producers", tr("查看在线连接"), ["broker"]]],
  "消息": [["messages-time", tr("按时间范围分页"), ["topic", "brokerName", "queue", "from", "to"]],
    ["messages-key", tr("按 Key 查询"), ["topic", "key", "from", "to"]], ["messages-id", tr("按 ID 查询"), ["topic", "messageId"]]],
  "ACL 用户": [["users", tr("查看用户"), ["broker", "filter"]], ["acl", tr("查看授权"), ["broker", "username"]],
    ["user-create", tr("新增用户"), ["broker", "username", "type", "status", "password"], true],
    ["acl-create", tr("新增授权"), ["broker", "username", "resources", "actions", "sourceIps", "decision"], true],
    ["user-update", tr("修改用户"), ["broker", "username", "type", "status", "password"], true],
    ["user-delete", tr("删除用户"), ["broker", "username", "confirmUsername"], true],
    ["acl-update", tr("修改授权"), ["broker", "username", "resources", "actions", "sourceIps", "decision"], true]]
};
let environments = [];
async function call(payload, signal, background = false) {
  const response = await fetch("/api/operation", {
    method: "POST",
    headers: {"Content-Type": "application/json", "X-Console-Request": "console", "X-Console-Background": background ? "1" : "0"},
    body: JSON.stringify(payload),
    signal
  });
  if (response.status === 401) showLogin();
  const body = await response.json();
  if (!response.ok) throw new Error(uiError(body.error));
  return body;
}

const env = () => environments[0];
const dialog = el("dialog");
let page = "首页", topology = {}, rows = [], version = 0, detailVersion = 0;
let pending, previous, cursor, saving = false, loadingTypes = false;

function node(tag, text, className) {
  const element = document.createElement(tag);
  if (text != null) element.textContent = text;
  if (className) element.className = className;
  return element;
}

function button(title, fn, style = "link") {
  const b = node("button", title, style);
  b.type = "button";
  b.onclick = fn;
  return b;
}

function choices(select, items, selected) {
  select.replaceChildren();
  for (const item of items) {
    const [value, title] = Array.isArray(item) ? item : [item, item];
    select.add(new Option(title, value));
  }
  if ([...select.options].some(o => o.value === String(selected))) select.value = selected;
}

function brokers(masterOnly = false) {
  return Object.entries(topology.brokerAddrTable ?? {}).sort(([a],[b]) => a.localeCompare(b))
    .filter(([,broker]) => broker.cluster === el("cluster").value)
    .flatMap(([name, broker]) => Object.entries(broker.brokerAddrs).filter(([id]) => !masterOnly || id === "0")
      .map(([id,address]) => ({name, address, id, cluster:broker.cluster})));
}

function request(action, data = {}, signal) {
  return call({environment:env().id, action, ...data}, signal);
}

function table(output, values, actions, sort) {
  output.replaceChildren();
  if (!values.length) {
    output.append(node("div",tr("没有匹配记录"),"empty"));
    return;
  }
  const t = node("table");
  if (sort === producerSort) t.className = "producers";
  const columns = [...new Set(values.flatMap(Object.keys))];
  const header = t.createTHead().insertRow();
  for (const key of columns) {
    const heading = node("th",sort ? null : tr(key));
    if (sort) {
      const active = sort.key === key;
      heading.setAttribute("aria-sort",active ? (sort.ascending ? "ascending" : "descending") : "none");
      const arrow = active ? (sort.ascending ? " ↑" : " ↓") : " ↕";
      heading.append(button(tr(key)+arrow,()=>{
        sort.ascending = active ? !sort.ascending : key !== "最近更新时间";
        sort.key = key;
        render();
      },"sort-column"));
    }
    header.append(heading);
  }
  if (actions) header.append(node("th",tr("操作")));
  const body = t.createTBody();
  values.forEach((value,i) => {
    const row = body.insertRow();
    for (const key of columns) {
      const v = value[key];
      const td = row.insertCell();
      if (v && typeof v === "object") {
        const d = node("details");
        d.append(node("summary",tr("查看详情")),node("pre",JSON.stringify(v,null,2)));
        td.append(d);
      } else if (key === "类型") td.append(node("span",v,"badge"));
      else td.textContent = v ?? "—";
    }
    if (actions) {
      const cell = row.insertCell();
      cell.className = "actions";
      cell.append(...actions(i));
    }
  });
  output.append(t);
}

const producerSort = {key:"",ascending:true};
const producerOrder = new Intl.Collator(uiLocale,{numeric:true});
const producerTime = new Intl.DateTimeFormat(uiLocale,{
  year:"numeric",month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",second:"2-digit",hourCycle:"h23"
});

function groupProducers(records) {
  const clients = new Map();
  for (const row of records) {
    const id = row["客户端 ID"];
    // Keep records without an ID separate because they may be unrelated clients.
    const key = id || row;
    if (!clients.has(key)) {
      clients.set(key, {id, groups:new Set(), addresses:new Set(), versions:new Set(), latest:null});
    }
    const client = clients.get(key);
    client.groups.add(row.生产者组 ?? "—");
    client.addresses.add(row.地址 ?? "—");
    client.versions.add(row.版本 ?? "—");
    const time = Number(row.最近更新时间);
    if (Number.isFinite(time) && time > (client.latest ?? 0)) client.latest = time;
  }
  const lines = values => [...values].sort(producerOrder.compare).join("\n");
  return [...clients.values()].map(client=>({
    "客户端 ID":client.id || "—",
    生产者组:lines(client.groups),
    地址:lines(client.addresses),
    最近更新时间:client.latest,
    版本:lines(client.versions)
  }));
}

function renderProducers(output, list) {
  const {key,ascending} = producerSort;
  if (key) list.sort((a,b)=>{
    const left = a[key], right = b[key];
    if (left == null || right == null) return Number(left == null)-Number(right == null);
    const comparison = key === "最近更新时间" ? Number(left)-Number(right) : producerOrder.compare(left,right);
    return ascending ? comparison : -comparison;
  });
  table(output,list.map(row=>{
    const date = new Date(Number(row.最近更新时间));
    return {...row,最近更新时间:date.getTime()>0 ? producerTime.format(date) : "—"};
  }),null,producerSort);
}

function render() {
  const keyword = el("search").value.trim().toLowerCase();
  const list = rows.filter(r => (!r.system || el("show-system").checked) &&
    (!el("kind").value || r.types?.includes(el("kind").value)) &&
    Object.values(r).some(v => String(v).toLowerCase().includes(keyword)));
  el("count").textContent = list.length + tr(" 条");
  const output = el("results");
  const broker = el("scope").value;
  const writable = env().writable && brokers(true).some(b => b.address === broker);
  if (page === "集群") {
    table(output,list.map(b => ({Broker:b.name,节点:b.id === "0" ? "Master" : "Slave",ID:b.id,地址:b.address})),
      i => [button(tr("配置与指标"),()=>detail("broker",{broker:list[i].address})),
        ...["消费组","生产者","ACL 用户"].map(p => button(tr(p),()=>selectPage(p,list[i].address)))]);
  } else if (page === "Topic") {
    table(output,list.map(r => ({
      Topic:r.name,
      类型:r.types?.join(" / ") || (r.system ? tr("系统") : loadingTypes ? tr("读取中…") : tr("未获取")),
      读队列数:r.queueCounts?.map(pair=>pair.split("-")[0]).join(" / ") || (loadingTypes ? tr("读取中…") : "—"),
      写队列数:r.queueCounts?.map(pair=>pair.split("-")[1]).join(" / ") || (loadingTypes ? tr("读取中…") : "—")
    })), i => {
      const topic = list[i].name;
      const links = [button(tr("路由"),()=>detail("topic-route",{topic})),button(tr("配置"),()=>detail("topic",{topic})),
        button(tr("查消息"),()=>selectPage("消息",topic))];
      if (env().writable && !list[i].system) links.push(button(tr("修改"),()=>detail("topic-update",{topic})),
        button(tr("删除"),()=>detail("topic-delete",{topic}),"link danger"));
      return links;
    });
  } else if (page === "消费组") {
    table(output,list.map(r => ({消费组:r.name,允许消费:r.consumeEnable?tr("是"):tr("否"),顺序消费:r.consumeMessageOrderly?tr("是"):tr("否"),
      优先级因子:r.priorityFactor,重试策略:r.retryPolicy,最大重试:r.retryMaxTimes,"超时（分钟）":r.consumeTimeoutMinute})),i=>{
      const r = list[i], data = {broker,group:r.name};
      const details = button(tr("消费详情"),()=>selectGroup(data));
      details.setAttribute("aria-pressed",String(activeGroup?.group === r.name));
      const links = [details];
      if (writable && !r.system) links.push(button(tr("修改"),()=>detail("group-update",{...r,...data})),
        button(tr("删除"),()=>detail("group-delete",data),"link danger"));
      return links;
    });
    if (activeGroup && !list.some(row=>row.name === activeGroup.group)) clearGroup();
  } else if (page === "生产者") {
    renderProducers(output,list);
  } else if (page === "ACL 用户") {
    table(output,list.map(r=>({用户名:r.username+(r.protected?tr(" （连接账号 · 只读）"):""),类型:r.type,状态:r.status})),i=>{
      const data = {...list[i],broker};
      const links = [button(tr("查看授权"),()=>detail("acl",{broker, username:data.username}))];
      if (writable && !data.protected) {
        links.push(button(tr("修改用户"),()=>detail("user-update",data)), button(tr("删除用户"),()=>detail("user-delete",data),"link danger"),
          button(tr("新增授权"),()=>detail("acl-create",data)),button(tr("修改授权"),()=>detail("acl-update",data)));
      }
      return links;
    });
  } else table(output,list);
}

let activeGroup;
function clearGroup() {
  activeGroup?.controller.abort();
  activeGroup = undefined;
  el("group-detail").hidden = true;
  el("group-content").replaceChildren();
}

async function selectGroup({broker,group}) {
  const section = el("group-detail");
  const content = el("group-content");
  for (const row of el("results").querySelectorAll("tbody tr")) {
    row.querySelector("button").setAttribute("aria-pressed",String(row.cells[0].textContent === group));
  }
  clearGroup();
  const controller = new AbortController();
  const {signal} = controller;
  activeGroup = {broker,group,controller};
  section.hidden = false;
  el("group-heading").textContent = tr("消费详情 · ") + group;
  content.textContent = tr("正在读取…");
  section.scrollIntoView({block:"start"});
  try {
    const data = await request("group",{broker,group,includeProgress:"true"},signal);
    if (signal.aborted) return;
    const progress = node("div");
    content.replaceChildren(node("h3",tr("消费进度")),progress);
    startGroupProgress(progress,{broker,group},data.progress,data.consumption,signal);
    for (const [key,title] of [["connections",tr("在线连接")],["configuration",tr("消费组配置")]]) {
      const panel = node("details");
      const body = node("div",null,"progress-scroll");
      panel.append(node("summary",title),body);
      content.append(panel);
      showData(body,data[key] ?? {});
    }
  } catch (err) {
    if (!signal.aborted) content.textContent = err.message;
  }
}

async function selectPage(name, selected = "") {
  clearGroup();
  const changed = name !== page;
  page = name;
  const current = ++version;
  pending?.abort();
  pending = new AbortController();
  const signal = pending.signal;
  const read = (action,data) => request(action,data,signal);
  for (const tab of el("tabs").children) tab.setAttribute("aria-current",tab.dataset.page === page ? "page":"false");
  stopOverview();
  el("home").hidden = page !== "首页";
  el("operations").hidden = page === "首页";
  if (page === "首页") return startOverview(signal);
  const cluster = page === "集群", topics = page === "Topic", messages = page === "消息";
  const scope = el("scope");
  el("title").textContent = tr(name);
  el("results").replaceChildren();
  el("status").textContent = tr("正在读取…");
  el("count").textContent = "";
  el("toolbar").hidden = true;
  el("command").hidden = true;
  el("fields").replaceChildren();
  el("next").hidden = true;
  el("create").hidden = true;
  if (changed || !selected) {
    el("search").value = "";
    el("show-system").checked = false;
    el("kind").value = "";
  }
  rows = [];
  try {
    const state = await read("clusters");
    if (current !== version) return;
    topology = state;
    const clusterSelect = el("cluster");
    const clusters = Object.keys(state.clusterAddrTable ?? {}).sort();
    choices(clusterSelect,clusters,clusterSelect.value || clusters[0]);
    const filter = {cluster:clusterSelect.value};
    const nodes = brokers();
    choices(scope,nodes.map(b=>[b.address,b.name+" · "+b.address]),selected);
    scope.hidden = cluster || topics || messages;
    el("search").hidden = messages;
    el("toolbar").hidden = false;
    el("system-filter").hidden = !topics && page !== "消费组";
    el("system-label").textContent = topics ? tr("系统 Topic"):tr("系统消费组");
    el("kind").hidden = !topics;
    el("search").placeholder = tr("搜索")+" "+tr(name);
    if (!filter.cluster) throw Error(tr("当前环境没有可用集群"));
    const create = pages[page].find(([a])=>a.endsWith("-create"));
    if (create && env().writable && brokers(true).length) {
      el("create").hidden = false;
      el("create").textContent = "＋ "+create[1];
      el("create").onclick = ()=>detail(create[0],{broker:scope.value});
    }
    if (messages || topics) {
      const names = await read("topic-names",filter);
      if (current !== version) return;
      rows = names.rows;
      if (messages) {
        setupMessages(selected);
        return;
      }
      loadingTypes = true;
      render();
      el("status").textContent = tr("正在读取 Topic 类型和队列数…");
      const data = await read("topics",filter);
      if (current !== version) return;
      rows = data.rows;
      loadingTypes = false;
      el("status").textContent = data.warnings?.map(uiError).join(tr("，")) || "";
    } else if (cluster) {
      rows = nodes;
      el("status").textContent = "";
    } else {
      if (!scope.value) throw Error(tr("当前集群没有可用 Broker"));
      const data = await read(pages[name][0][0],{broker:scope.value});
      if (current !== version) return;
      rows = page === "生产者" ? groupProducers(data ?? []) : data ?? [];
      el("status").textContent = "";
    }
    render();
  } catch (err) {
    if (current !== version) return;
    if (topics && rows.length) { loadingTypes = false; render(); }
    el("status").textContent = err.message;
  }
}

function field(parent, key, value, options) {
  const [title,kind,optional] = fields[key];
  const label = node("label",title);
  const items = options ?? (Array.isArray(kind) ? kind : null);
  const input = node(items ? "select":"input");
  input.name = key;
  input.required = !optional;
  if (items) choices(input,items,value);
  else {
    input.type = kind;
    if (kind === "checkbox") {
      input.required = false;
      input.checked = value === true;
      label.className = key === "removeOffset" ? "cleanup-offset" : "toggle";
    } else input.value = value ?? "";
  }
  label.append(input);
  parent.append(label);
  return input;
}

function showData(container, data) {
  const entries = Object.entries(data).map(([字段,值])=>({字段:tr(字段),值}));
  table(container,entries);
}

const aclActions = ["Pub","Sub","Get","List","Create","Update","Delete","All"];

function aclRuleGroups(acl) {
  const groups = new Map();
  if (!Array.isArray(acl?.policies)) return [];
  for (const policy of acl.policies) {
    if (policy?.policyType !== "Custom" || !Array.isArray(policy.entries)) return [];
    for (const entry of policy.entries) {
      const ips = entry?.sourceIps ?? [];
      if (typeof entry?.resource !== "string" || !entry.resource || /[,;\s]/.test(entry.resource) ||
          !Array.isArray(entry.actions) || !entry.actions.length || !entry.actions.every(a=>aclActions.includes(a)) ||
          !Array.isArray(ips) || !ips.every(ip=>typeof ip === "string" && ip && !/[,;\s]/.test(ip)) ||
          !["Allow","Deny"].includes(entry.decision)) return [];
      const actions = [...entry.actions].sort().join(",");
      const sourceIps = [...ips].sort().join(",");
      const key = JSON.stringify([actions,sourceIps,entry.decision]);
      if (!groups.has(key)) groups.set(key,{actions,sourceIps,decision:entry.decision,resources:[]});
      groups.get(key).resources.push(entry.resource);
    }
  }
  return [...groups.values()].map(rule=>({...rule,resources:rule.resources.join(",")}));
}

function editAuthorization(out, notice, values, acl) {
  const rules = aclRuleGroups(acl);
  const hint = tr("保存会替换所填资源的动作、来源 IP 和授权结果，未列出的资源保留原授权。");
  if (!rules.length) {
    notice.textContent = (acl?.ok ? tr("暂无授权，请手动填写。") : tr("无法安全回填现有授权，请核对原始规则并手动填写。")) + hint;
    if (acl && !acl.ok) showData(out,acl);
    edit("acl-update",values);
    return;
  }
  function showRule(rule) {
    notice.textContent = hint;
    edit("acl-update",{...values,...rule});
  }
  if (rules.length > 1) {
    const select = node("select");
    select.setAttribute("aria-label",tr("选择要修改的授权规则"));
    choices(select,rules.map((rule,i)=>[String(i),rule.resources+" · "+rule.decision+" · "+rule.actions+" · "+(rule.sourceIps || tr("全部来源"))]));
    select.onchange = ()=>showRule(rules[select.selectedIndex]);
    out.append(select);
  }
  showRule(rules[0]);
}

function edit(action, values, targets = {}) {
  const [,title,keys] = pages[page].find(([key])=>key === action);
  const inputs = el("inputs");
  inputs.replaceChildren();
  inputs.classList.toggle("acl-form", action === "acl-create" || action === "acl-update");
  const groupForm = action === "group-create" || action === "group-update";
  const topicForm = action === "topic-create" || action === "topic-update";
  const formKeys = keys;
  const defaults = topicForm ? {readQueues:8,writeQueues:8,perm:6,messageType:"NORMAL",queueType:"SimpleCQ",cleanupPolicy:"DELETE"} :
    groupForm ? {consumeEnable:true,consumeMessageOrderly:false,retryMaxTimes:16,consumeTimeoutMinute:15,
      priorityFactor:100,consumeFromMinEnable:true,consumeBroadcastEnable:false,notifyConsumerIdsChangedEnable:true,
      retryQueueNums:1,retryPolicy:"CUSTOMIZED",brokerId:0,whichBrokerWhenConsumeSlowly:1} : {};
  const advanced = node("details",null,"advanced");
  const extra = node("div",null,"fields");
  advanced.append(node("summary",tr("高级配置")),extra);
  const initialValues = {};
  const getValue = control => control.type === "checkbox" ? String(control.checked) : control.value;
  for (const key of formKeys) {
    if ((key === "broker" && (!action.endsWith("-create") || action === "acl-create")) ||
        (["username","group","topic"].includes(key) && values[key])) continue;
    const container = groupAdvanced.includes(key) || topicAdvanced.includes(key) ? extra : inputs;
    if (action === "topic-update" && ["messageType",...topicAdvanced].includes(key)) {
      container.append(node("label",fields[key][0]+tr("（只读） · ")+(values[key] ?? defaults[key])));
      continue;
    }
    if (key === "actions") {
      const group = node("fieldset",null,"acl-actions");
      const box = node("div");
      const selected = new Set(String(values.actions ?? "").split(",").filter(Boolean));
      for (const a of aclActions) {
        const label = node("label",a);
        const check = node("input");
        check.type = "checkbox";
        check.value = a;
        check.checked = selected.has(a);
        label.prepend(check);
        box.append(label);
      }
      group.append(node("legend",tr("动作")),box);
      inputs.append(group);
      continue;
    }
    const options = key === "broker" ? brokers(true).map(b=>[b.address,b.name+" · "+b.address]) : targets[key];
    const initial = values[key] ?? defaults[key];
    const control = field(container,key,initial,options);
    if (key === "perm") {
      for (const option of control.options) option.textContent = permissionLabel(option.value);
      control.after(node("small",tr("读允许消费，写允许发送。自动创建 Topic 时可从模板继承读写权限。")));
    }
    if (key === "priorityFactor") { control.min = 0; control.max = 100; }
    if (key === "consumeTimeoutMinute" || key === "readQueues" || key === "writeQueues") control.min = 1;
    else if (control.type === "number") control.min = 0;
    if (container === extra) control.oninvalid = ()=>{advanced.open = true;};
    if (Array.isArray(fields[key][1]) && initial != null) {
      const match = fields[key][1].find(item=>item.toLowerCase() === String(initial).toLowerCase());
      if (match) control.value = match;
    }
    initialValues[key] = getValue(control);
    if (key === "password") {
      control.required = action === "user-create";
      control.placeholder = control.required ? tr("请输入初始密码") : tr("留空保留当前密码");
      control.autocomplete = "new-password";
    }
  }
  if (groupForm || topicForm) {
    inputs.append(advanced);
    if (groupForm) {
      const policy = extra.querySelector("[name=retryPolicy]");
      const hint = node("small");
      policy.onchange = ()=>{
        hint.textContent = policy.value === "EXPONENTIAL" ?
          tr("指数退避。默认从 5 秒开始，每次翻倍，上限 2 小时。") :
          tr("按间隔表重试。保留已有自定义间隔，首次创建使用 RocketMQ 默认表。");
      };
      policy.onchange();
      advanced.append(hint);
    } else {
      advanced.append(node("small",tr("队列类型和清理策略创建后不可修改。使用 COMPACTION 前请核对 Broker 配置。")));
    }
  }
  el("editor").hidden = false;
  el("editor").noValidate = true;
  el("save").textContent = action.endsWith("delete") ? tr("确认删除"):tr("保存");
  el("editor").onsubmit = async e=>{
    e.preventDefault();
    if (saving) return;
    if (!e.target.checkValidity()) {
      el("notice").textContent = tr("请先填写或修正标记为必填的字段。");
      e.target.querySelector(":invalid")?.focus();
      return;
    }
    const data = {};
    for (const key of keys) {
      const control = e.target.elements.namedItem(key);
      if (!control && !["broker","topic","group","username"].includes(key)) continue;
      const v = control ? getValue(control) : values[key];
      if (control && ["group-update","topic-update"].includes(action) && v === initialValues[key]) continue;
      if (v !== "" && v != null) data[key] = String(v);
    }
    if (action === "user-delete" && data.confirmUsername !== data.username) {
      el("notice").textContent = tr("请输入准确的 ACL 用户名以确认删除");
      return;
    }
    if (action === "acl-update" || action === "acl-create") {
      data.actions = [...inputs.querySelectorAll(".acl-actions input:checked")].map(c=>c.value).join(",");
      if (!data.actions) { el("notice").textContent = tr("请选择授权动作"); return; }
    }
    if (action === "topic-update" && (Number(data.readQueues) < values.readQueues ||
        Number(data.writeQueues) < values.writeQueues) && !confirm(tr("缩减队列可能导致积压消息无法读取或顺序变化。确认已完成迁移？"))) return;
    const confirmation = [env().label,title,data.broker ?? data.cluster,data.topic ?? data.group ?? data.username];
    if (action === "group-delete") {
      confirmation.push(data.removeOffset === "true" ? tr("同时清理该 Broker 上此组所有 Topic 的消费位点") : tr("保留消费位点"));
    }
    if (!confirm(confirmation.join(" / "))) return;
    saving = el("save").disabled = el("close").disabled = true;
    el("detail").inert = true;
    el("notice").textContent = tr("正在提交…");
    try {
      const result = await request(action,data);
      if (action === "topic-delete") {
        el("editor").hidden = true;
        el("notice").textContent = tr("各节点删除状态");
        showData(el("detail"),Object.fromEntries(Object.entries(result).map(([name,status])=>[name,uiError(status)])));
      } else dialog.close();
      selectPage(page,page === "Topic" ? "" : data.broker);
    } catch (err) {
      el("notice").textContent = err.message;
    } finally {
      saving = el("save").disabled = el("close").disabled = el("detail").inert = false;
    }
  };
}

async function detail(action, values) {
  const [,title,,write] = pages[page].find(([key])=>key === action);
  const current = ++detailVersion;
  const out = el("detail");
  const notice = el("notice");
  el("heading").textContent = [title,values.topic ?? values.group ?? values.username ?? values.broker].filter(Boolean).join(" · ");
  out.replaceChildren();
  el("editor").hidden = true;
  notice.textContent = tr("正在读取…");
  dialog.showModal();
  try {
    if (values.topic) {
      const route = await request("topic-route",{...values,cluster:el("cluster").value});
      if (current !== detailVersion) return;
      const targets = (route.brokerDatas ?? []).flatMap(b=>brokers(write).filter(n=>n.name === b.brokerName && b.brokerAddrs[n.id] === n.address));
      notice.textContent = "";
      if (action === "topic-route") {
        table(out,route.queueDatas.map(q=>({Broker:q.brokerName,主节点:targets.find(n=>n.name===q.brokerName && n.id==="0")?.address,
          读队列:q.readQueueNums,写队列:q.writeQueueNums,权限:permissionLabel(q.perm)})));
        return;
      }
      if (!targets.length) throw Error(tr("该 Topic 没有可用的路由节点"));
      if (action === "topic-delete") {
        edit(action,values,{cluster:[...new Set(targets.map(n=>n.cluster))]});
        return;
      }
      const select = node("select");
      choices(select,targets.map(n=>[n.address,n.name+" · "+n.address]));
      const panel = node("div");
      out.append(select,panel);
      let serial = 0;
      select.onchange = async ()=>{
        const seq = ++serial;
        const broker = select.value;
        panel.replaceChildren();
        el("editor").hidden = true;
        notice.textContent = tr("正在读取配置…");
        try {
          const result = await request("topic",{topic:values.topic,broker});
          if (current !== detailVersion || seq !== serial) return;
          const config = result.topicConfig ?? result;
          const messageType = config.attributes?.["message.type"] || "UNSPECIFIED";
          notice.textContent = "";
          if (write) edit(action,{...values,broker,messageType,queueType:config.attributes?.["queue.type"],
            cleanupPolicy:config.attributes?.["cleanup.policy"],readQueues:config.readQueueNums,writeQueues:config.writeQueueNums,perm:config.perm});
          else showData(panel,{消息类型:messageType,...config,perm:permissionLabel(config.perm)});
        } catch (err) {
          if (current === detailVersion && seq === serial) notice.textContent = err.message;
        }
      };
      select.onchange();
    } else if (write) {
      if (action === "acl-update") {
        const {broker,username} = values;
        const acl = await request("acl",{broker,username});
        if (current !== detailVersion) return;
        editAuthorization(out,notice,{broker,username},acl);
        return;
      }
      notice.textContent = action === "acl-create" ? tr("资源示例 Topic:orders。相同资源的现有授权会被更新。"):"";
      edit(action,values);
    } else {
      const result = await request(action,values);
      if (current !== detailVersion) return;
      notice.textContent = "";
      if (action === "broker") {
        for (const [key,label] of Object.entries({configuration:tr("配置"),runtime:tr("运行指标")})) {
          if (result[key] == null) continue;
          out.append(node("h3",label));
          const section = node("div");
          out.append(section);
          showData(section,result[key].table ?? result[key]);
        }
      } else if (action === "acl" && result?.ok === true) {
        out.textContent = tr("该用户暂无单独配置的授权规则");
      } else showData(out,result);
    }
  } catch (err) {
    if (current === detailVersion) notice.textContent = err.message;
  }
}

function setupMessages(selected, action = "messages-time") {
  const form = el("command");
  form.hidden = false;
  form.noValidate = true;
  const box = el("fields");
  box.replaceChildren();
  el("results").replaceChildren();
  el("next").hidden = true;
  el("status").textContent = "";
  const list = rows.filter(r=>!r.system || r.name === selected).map(r=>r.name);
  const topic = field(box,"topic",selected,list);
  el("methods").replaceChildren(...pages["消息"].map(([key,label])=>
    button(label,()=>setupMessages(topic.value,key),key === action ? "active":"method")));
  const controls = {};
  for (const key of pages["消息"].find(([k])=>k===action)[2].slice(1)) {
    const time = new Date(Date.now() - (key === "from" ? 3600000 : 0));
    time.setMinutes(time.getMinutes()-time.getTimezoneOffset());
    controls[key] = field(box,key,fields[key][1] === "datetime-local" ? time.toISOString().slice(0,16) : "",
      ["brokerName","queue"].includes(key) ? [] : undefined);
  }
  function reset() {
    ++version;
    el("results").replaceChildren();
    el("next").hidden = true;
    el("status").textContent = "";
  }
  form.oninput = reset;
  topic.onchange = async ()=>{
    reset();
    el("submit").disabled = !topic.value;
    if (!topic.value) el("status").textContent = tr("当前集群没有可查询的 Topic");
    if (!topic.value || !controls.queue) return;
    const target = topic.value;
    el("submit").disabled = true;
    choices(controls.brokerName,[]);
    choices(controls.queue,[]);
    try {
      const route = await request("topic-route",{topic:target,cluster:el("cluster").value});
      if (!topic.isConnected || page !== "消息" || topic.value !== target) return;
      const queues = route.queueDatas.filter(q=>q.readQueueNums>0);
      if (!queues.length) throw Error(tr("没有可读队列"));
      choices(controls.brokerName,queues.map(q=>q.brokerName));
      controls.brokerName.onchange = ()=>{
        const n = queues.find(q=>q.brokerName===controls.brokerName.value).readQueueNums;
        choices(controls.queue,Array.from({length:Math.min(65536,n)},(_,i)=>String(i)));
      };
      controls.brokerName.onchange();
      el("submit").disabled = false;
    } catch (err) {
      if (topic.isConnected && page === "消息" && topic.value === target) el("status").textContent = err.message;
    }
  };
  topic.onchange();
  async function query(data) {
    const current = ++version;
    el("next").hidden = true;
    el("status").textContent = tr("正在查询…");
    el("results").replaceChildren();
    try {
      const result = await request(action,{...data,cluster:el("cluster").value});
      if (current !== version) return;
      el("status").textContent = "";
      const messages = result?.messages ?? result ?? [];
      table(el("results"),messages.map(({topic, ...message}) => message));
      cursor = result?.nextOffset;
      el("next").hidden = !result?.hasMore;
    } catch (err) {
      if (current === version) el("status").textContent = err.message;
    }
  }
  form.onsubmit = e=>{
    e.preventDefault();
    if (!form.checkValidity()) {
      el("status").textContent = tr("请先填写查询所需的字段。");
      form.querySelector(":invalid")?.focus();
      return;
    }
    previous = Object.fromEntries(new FormData(form));
    for (const key of ["from","to"]) if (previous[key]) previous[key] = new Date(previous[key]).toISOString();
    query(previous);
  };
  el("next").onclick = ()=>query({...previous,offset:String(cursor)});
}

async function initialize() {
  const response = await fetch("/api/environments");
  if (response.status === 401) return showLogin();
  if (!response.ok) throw Error(tr("读取环境失败"));
  environments = await response.json();
  el("environment").textContent = env().label;
  el("account").textContent = env().username;
  el("account").title = env().username;
  choices(el("kind"),[["",tr("全部类型")],...fields.messageType[1],"UNSPECIFIED"]);
  for (const name of ["首页",...Object.keys(pages)]) {
    const tab = button(tr(name),()=>selectPage(name),"tab");
    tab.dataset.page = name;
    el("tabs").append(tab);
  }
  el("refresh").onclick = ()=>selectPage(page,page === "消息" ? el("fields").querySelector("select")?.value : el("scope").value);
  el("scope").onchange = ()=>selectPage(page,el("scope").value);
  el("cluster").onchange = ()=>selectPage(page);
  el("search").oninput = el("show-system").onchange = el("kind").onchange = render;
  el("close").onclick = ()=>dialog.close();
  dialog.oncancel = e=>{ if (saving) e.preventDefault(); };
  dialog.onclose = ()=>{ ++detailVersion; el("inputs").replaceChildren(); };
  // A manual-refresh or inactive tab should also leave the console after expiry.
  async function checkSession() {
    if (document.hidden) return;
    try {
      const res = await fetch("/api/environments");
      if (res.status === 401) return showLogin();
      if (!res.ok) return;
      const [active] = await res.json();
      if (active.id !== env().id || active.username !== env().username) location.reload();
    } catch {
      // Temporary network errors do not establish that the session expired.
    }
  }
  setInterval(checkSession, 30000);
  document.addEventListener("visibilitychange", checkSession);
  selectPage(page);
}

function showLogin() {
  document.body.hidden = true;
  location.replace("/login.html");
}

const logoutChannel = new BroadcastChannel("rocketmq-console-logout");
logoutChannel.onmessage = event => {
  if (event.data === "login") location.reload();
  else showLogin();
};
window.addEventListener("pagehide", () => { document.body.hidden = true; });
window.addEventListener("pageshow", event => {
  if (event.persisted) location.reload();
});
el("logout").onclick = logout;
async function logout() {
  el("logout").disabled = true;
  try {
    const response = await fetch("/api/logout", {
      method: "POST", headers: {"X-Console-Request":"console"}
    });
    if (response.status !== 204) throw Error();
    logoutChannel.postMessage("logout");
    showLogin();
  } catch {
    el("logout").disabled = false;
    alert(tr("登出失败，请检查连接后重试"));
  }
};

initialize().catch(err=>{el("operations").hidden = false; el("status").textContent = err.message;});
