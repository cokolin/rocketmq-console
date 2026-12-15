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
  resources: ["资源（逗号分隔）", "text"], actions: ["动作", "text"],
  sourceIps: ["来源 IP（逗号分隔）", "text", true], decision: ["授权结果", ["Allow", "Deny"]]
};
const topicFields = ["broker", "topic", "readQueues", "writeQueues", "perm", "messageType"];
const groupFields = ["broker", "group", "consumeEnable", "retryMaxTimes", "consumeTimeoutMinute"];
const pages = {
  "集群": [["clusters", "集群拓扑", ["cluster"]], ["broker", "Broker 配置和运行指标", ["broker"]]],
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
async function call(payload, signal) {
  const response = await fetch("/api/operation", {
    method: "POST",
    headers: {"Content-Type": "application/json", "X-Console-Request": "console"},
    body: JSON.stringify(payload),
    signal
  });
  const body = await response.json();
  if (!response.ok) throw new Error(body.error);
  return body;
}

const env = () => environments.find(item => item.id === el("environment").value);
const dialog = el("dialog");
let page = "集群", topology = {}, rows = [], version = 0, detailVersion = 0;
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
    .flatMap(([name, broker]) => Object.entries(broker.brokerAddrs).filter(([id]) => !masterOnly || id === "0")
      .map(([id,address]) => ({name, address, id, cluster:broker.cluster})));
}

function request(action, data = {}, signal) {
  return call({environment:env().id, action, ...data}, signal);
}

function table(output, values, actions) {
  output.replaceChildren();
  if (!values.length) {
    output.append(node("div","没有匹配记录","empty"));
    return;
  }
  const t = node("table");
  const columns = [...new Set(values.flatMap(Object.keys))];
  const header = t.createTHead().insertRow();
  for (const key of columns) header.append(node("th",key));
  if (actions) header.append(node("th","操作"));
  const body = t.createTBody();
  values.forEach((value,i) => {
    const row = body.insertRow();
    for (const key of columns) {
      const v = value[key];
      const td = row.insertCell();
      if (v && typeof v === "object") {
        const d = node("details");
        d.append(node("summary","查看详情"),node("pre",JSON.stringify(v,null,2)));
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

function render() {
  const keyword = el("search").value.trim().toLowerCase();
  const list = rows.filter(r => (!r.system || el("show-system").checked) &&
    (!el("kind").value || r.types?.includes(el("kind").value)) &&
    Object.values(r).some(v => String(v).toLowerCase().includes(keyword)));
  el("count").textContent = list.length + " 条";
  const output = el("results");
  const broker = el("scope").value;
  const writable = env().writable && brokers(true).some(b => b.address === broker);
  if (page === "集群") {
    table(output,list.map(b => ({Broker:b.name,节点:b.id === "0" ? "Master" : "Slave",ID:b.id,地址:b.address})),
      i => [button("配置与指标",()=>detail("broker",{broker:list[i].address})),
        ...["消费组","生产者","ACL 用户"].map(p => button(p,()=>selectPage(p,list[i].address)))]);
  } else if (page === "Topic") {
    table(output,list.map(r => ({Topic:r.name,类型:r.types?.join(" / ") || (r.system ? "系统" : loadingTypes ? "读取中…" : "未获取")})), i => {
      const topic = list[i].name;
      const links = [button("路由",()=>detail("topic-route",{topic})),button("配置",()=>detail("topic",{topic})),
        button("查消息",()=>selectPage("消息",topic))];
      if (env().writable && !list[i].system) links.push(button("修改",()=>detail("topic-update",{topic})),
        button("删除",()=>detail("topic-delete",{topic}),"link danger"));
      return links;
    });
  } else if (page === "消费组") {
    table(output,list.map(r => ({消费组:r.name,允许消费:r.consumeEnable?"是":"否",最大重试:r.retryMaxTimes,"超时（分钟）":r.consumeTimeoutMinute})),i=>{
      const r = list[i], data = {broker,group:r.name};
      const links = [button("消费详情",()=>detail("group",data))];
      if (writable && !r.system) links.push(button("修改",()=>detail("group-update",{...r,...data})),
        button("删除",()=>detail("group-delete",data),"link danger"));
      return links;
    });
  } else if (page === "ACL 用户") {
    table(output,list.map(r=>({用户名:r.username,类型:r.type,状态:r.status})),i=>{
      const data = {...list[i],broker};
      const links = [button("查看授权",()=>detail("acl",data))];
      if (writable) links.push(button("修改用户",()=>detail("user-update",data)),button("修改授权",()=>detail("acl-update",data)));
      return links;
    });
  } else table(output,list);
}

async function selectPage(name, selected = "") {
  const changed = name !== page;
  page = name;
  const current = ++version;
  pending?.abort();
  pending = new AbortController();
  const signal = pending.signal;
  const read = (action,data) => request(action,data,signal);
  for (const tab of el("tabs").children) tab.setAttribute("aria-current",tab.textContent === page ? "page":"false");
  const cluster = page === "集群", topics = page === "Topic", messages = page === "消息";
  const scope = el("scope");
  el("title").textContent = name;
  el("results").replaceChildren();
  el("status").textContent = "正在读取…";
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
    const nodes = brokers();
    choices(scope,cluster ? Object.keys(state.clusterAddrTable ?? {}).sort() :
      nodes.map(b=>[b.address,b.name+" · "+b.address]),selected);
    scope.hidden = topics;
    el("toolbar").hidden = messages;
    el("system-filter").hidden = !topics && page !== "消费组";
    el("system-label").textContent = topics ? "系统 Topic":"系统消费组";
    el("kind").hidden = !topics;
    el("search").placeholder = "搜索"+name;
    const create = pages[page].find(([a])=>a.endsWith("-create"));
    if (create && env().writable && brokers(true).length) {
      el("create").hidden = false;
      el("create").textContent = "＋ "+create[1];
      el("create").onclick = ()=>detail(create[0],{broker:scope.value});
    }
    if (messages || topics) {
      const names = await read("topic-names");
      if (current !== version) return;
      rows = names.rows;
      if (messages) {
        setupMessages(selected);
        return;
      }
      loadingTypes = true;
      render();
      el("status").textContent = "正在读取 Broker 类型…";
      const data = await read("topics");
      if (current !== version) return;
      rows = data.rows;
      loadingTypes = false;
      el("status").textContent = data.warnings?.join("，") || "";
    } else if (cluster) {
      rows = nodes.filter(b=>b.cluster === scope.value);
      el("status").textContent = "";
    } else {
      if (!scope.value) throw Error("当前环境没有可用 Broker");
      const data = await read(pages[name][0][0],{broker:scope.value});
      if (current !== version) return;
      rows = data ?? [];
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
    input.value = value ?? "";
  }
  label.append(input);
  parent.append(label);
  return input;
}

function showData(container, data) {
  const entries = Object.entries(data).map(([字段,值])=>({字段,值}));
  table(container,entries);
}

function edit(action, values, targets = {}) {
  const [,title,keys] = pages[page].find(([key])=>key === action);
  const inputs = el("inputs");
  inputs.replaceChildren();
  const defaults = action === "topic-create" ? {readQueues:8,writeQueues:8,perm:6,messageType:"NORMAL"} :
    action === "group-create" ? {consumeEnable:true,retryMaxTimes:16,consumeTimeoutMinute:10} : {};
  for (const key of keys) {
    if ((key === "broker" && !action.endsWith("-create")) ||
        (["username","group","topic"].includes(key) && values[key])) continue;
    if (key === "messageType" && action === "topic-update") {
      inputs.append(node("label","消息类型 · "+(values.messageType || "UNSPECIFIED")));
      continue;
    }
    const options = key === "broker" ? brokers(true).map(b=>[b.address,b.name+" · "+b.address]) : targets[key];
    const initial = values[key] ?? defaults[key];
    const control = field(inputs,key,initial,options);
    if (Array.isArray(fields[key][1]) && initial != null) {
      const match = fields[key][1].find(item=>item.toLowerCase() === String(initial).toLowerCase());
      if (match) control.value = match;
    }
    if (key === "password") control.placeholder = "留空保留当前密码";
    if (key === "actions") {
      control.parentElement.replaceWith(node("span","动作"));
      const box = node("div",null,"bar");
      for (const a of ["Pub","Sub","Get","List","Create","Update","Delete","All"]) {
        const label = node("label",a);
        const check = node("input");
        check.type = "checkbox";
        check.value = a;
        label.prepend(check);
        box.append(label);
      }
      inputs.append(box);
    }
  }
  el("editor").hidden = false;
  el("save").textContent = action.endsWith("delete") ? "确认删除":"保存";
  el("editor").onsubmit = async e=>{
    e.preventDefault();
    if (saving) return;
    const data = {};
    for (const key of keys) {
      if (action === "topic-update" && key === "messageType") continue;
      const v = e.target.elements.namedItem(key)?.value ?? values[key];
      if (v !== "" && v != null) data[key] = String(v);
    }
    if (action === "acl-update") {
      data.actions = [...inputs.querySelectorAll(":checked")].map(c=>c.value).join(",");
      if (!data.actions) { el("notice").textContent = "请选择授权动作"; return; }
    }
    if (!confirm([env().label,title,data.broker ?? data.cluster,data.topic ?? data.group ?? data.username].join(" / "))) return;
    saving = el("save").disabled = el("close").disabled = true;
    el("detail").inert = true;
    el("notice").textContent = "正在提交…";
    try {
      const result = await request(action,data);
      if (action === "topic-delete") {
        el("editor").hidden = true;
        el("notice").textContent = "各节点删除状态";
        showData(el("detail"),result);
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
  notice.textContent = "正在读取…";
  dialog.showModal();
  try {
    if (values.topic) {
      const route = await request("topic-route",values);
      if (current !== detailVersion) return;
      const targets = (route.brokerDatas ?? []).flatMap(b=>brokers(write).filter(n=>n.name === b.brokerName && b.brokerAddrs[n.id] === n.address));
      notice.textContent = "";
      if (action === "topic-route") {
        table(out,route.queueDatas.map(q=>({Broker:q.brokerName,主节点:targets.find(n=>n.name===q.brokerName && n.id==="0")?.address,
          读队列:q.readQueueNums,写队列:q.writeQueueNums,权限:q.perm})));
        return;
      }
      if (!targets.length) throw Error("该 Topic 没有可用的路由节点");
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
        notice.textContent = "正在读取配置…";
        try {
          const result = await request("topic",{topic:values.topic,broker});
          if (current !== detailVersion || seq !== serial) return;
          const config = result.topicConfig ?? result;
          const messageType = config.attributes?.["message.type"] || "UNSPECIFIED";
          notice.textContent = "";
          if (write) edit(action,{...values,broker,messageType,readQueues:config.readQueueNums,writeQueues:config.writeQueueNums,perm:config.perm});
          else showData(panel,{消息类型:messageType,...config});
        } catch (err) {
          if (current === detailVersion && seq === serial) notice.textContent = err.message;
        }
      };
      select.onchange();
    } else if (write) {
      notice.textContent = action === "acl-update" ? "请核对现有授权后再提交。资源示例 Topic:orders":"";
      edit(action,values);
    } else {
      const result = await request(action,values);
      if (current !== detailVersion) return;
      notice.textContent = "";
      if (action === "group" || action === "broker") {
        for (const [key,label] of Object.entries({configuration:"配置",connections:"在线连接",consumption:"消费进度",runtime:"运行指标"})) {
          if (result[key] == null) continue;
          out.append(node("h3",label));
          const section = node("div");
          out.append(section);
          showData(section,result[key].table ?? result[key]);
        }
      } else showData(out,result);
    }
  } catch (err) {
    if (current === detailVersion) notice.textContent = err.message;
  }
}

function setupMessages(selected, action = "messages-time") {
  const form = el("command");
  form.hidden = false;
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
    if (!topic.value || !controls.queue) return;
    const target = topic.value;
    el("submit").disabled = true;
    choices(controls.brokerName,[]);
    choices(controls.queue,[]);
    try {
      const route = await request("topic-route",{topic:target});
      if (!topic.isConnected || page !== "消息" || topic.value !== target) return;
      const queues = route.queueDatas.filter(q=>q.readQueueNums>0);
      if (!queues.length) throw Error("没有可读队列");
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
    el("status").textContent = "正在查询…";
    el("results").replaceChildren();
    try {
      const result = await request(action,data);
      if (current !== version) return;
      el("status").textContent = "";
      table(el("results"),result?.messages ?? result ?? []);
      cursor = result?.nextOffset;
      el("next").hidden = !result?.hasMore;
    } catch (err) {
      if (current === version) el("status").textContent = err.message;
    }
  }
  form.onsubmit = e=>{
    e.preventDefault();
    previous = Object.fromEntries(new FormData(form));
    for (const key of ["from","to"]) if (previous[key]) previous[key] = new Date(previous[key]).toISOString();
    query(previous);
  };
  el("next").onclick = ()=>query({...previous,offset:String(cursor)});
}

async function initialize() {
  const response = await fetch("/api/environments");
  if (!response.ok) throw Error("读取环境失败");
  environments = await response.json();
  choices(el("environment"),environments.map(e=>[e.id,e.label]));
  choices(el("kind"),[["","全部类型"],...fields.messageType[1],"UNSPECIFIED"]);
  for (const name of Object.keys(pages)) el("tabs").append(button(name,()=>selectPage(name),"tab"));
  el("environment").onchange = ()=>{
    el("mode").textContent = env().writable ? "可写":"只读";
    selectPage(page);
  };
  el("refresh").onclick = ()=>selectPage(page,page === "消息" ? el("fields").querySelector("select")?.value : el("scope").value);
  el("scope").onchange = ()=>selectPage(page,el("scope").value);
  el("search").oninput = el("show-system").onchange = el("kind").onchange = render;
  el("close").onclick = ()=>dialog.close();
  dialog.oncancel = e=>{ if (saving) e.preventDefault(); };
  dialog.onclose = ()=>{ ++detailVersion; el("inputs").replaceChildren(); };
  el("environment").onchange();
}

initialize().catch(err=>{el("status").textContent = err.message;});
