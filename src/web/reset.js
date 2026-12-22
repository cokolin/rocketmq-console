"use strict";

function setupGroupReset(section, {broker,group}, sample, refreshProgress) {
  const scope = brokers().find(item => item.address === broker)?.cluster;
  if (!scope) return;
  const panel = node("details",null,"reset-block");
  panel.append(node("summary","重置指定 Topic 的消费位点"));
  panel.append(node("p", [env().label,scope,group].join(" / "), "reset-scope"));

  const form = node("form");
  form.noValidate = true;
  const inputs = node("div",null,"fields");
  const topic = field(inputs,"topic","");
  const topicOptions = node("datalist");
  topicOptions.id = "reset-topic-options";
  for (const name of [...new Set(sample?.queues.map(queue => queue.topic))].sort()) {
    topicOptions.append(new Option(name,name));
  }
  topic.setAttribute("list",topicOptions.id);
  const modeLabel = node("label","目标位点");
  const mode = node("select");
  choices(mode,[["latest","最新（跳过积压）"],["earliest","最早可用"],["time","指定时间"],["offset","指定单队列位点"]]);
  modeLabel.append(mode);
  inputs.append(modeLabel);
  const specific = node("div",null,"fields");
  const byTime = node("div",null,"fields");
  const timestamp = field(byTime,"from","");
  timestamp.parentElement.firstChild.textContent = "目标时间（本地时区）";
  const brokerName = field(specific,"brokerName",brokers(true).find(item=>item.address===broker)?.name,
    [...new Set(brokers(true).filter(item=>item.cluster===scope).map(item=>item.name))]);
  const queue = field(specific,"queue","");
  queue.min = 0;
  const offset = node("input");
  offset.inputMode = "numeric";
  offset.pattern = "[0-9]+";
  const offsetLabel = node("label","目标位点");
  offsetLabel.append(offset);
  specific.append(offsetLabel);
  const preview = node("button","预览");
  form.append(inputs,topicOptions,byTime,specific,preview);
  const feedback = node("p",null,"progress-note");
  feedback.setAttribute("role","status");
  const result = node("div");
  panel.append(form,feedback,result);
  section.append(panel);

  let busy = false;
  const controller = new AbortController();
  dialog.addEventListener("close", () => controller.abort(), {once:true});
  function clearPreview() {
    result.replaceChildren();
    feedback.textContent = "";
    byTime.hidden = timestamp.disabled = mode.value !== "time";
    specific.hidden = mode.value !== "offset";
    for (const control of [brokerName,queue,offset]) control.disabled = specific.hidden;
    offset.required = !specific.hidden;
  }
  clearPreview();
  form.oninput = clearPreview;
  section.showResetTopic = name => {
    if (busy) return;
    panel.open = true;
    if (topic.value !== name) {
      topic.value = name;
      clearPreview();
    }
  };
  function displayRows(parent, rows, applied) {
    const statuses = {verified:"已回读验证",unverified:"结果未验证",denied:"Broker 拒绝",
      mismatch:"回读不一致",not_attempted:"未执行"};
    const output = node("div",null,"progress-scroll");
    table(output,rows.map(q=>({
      Broker:q.broker, 队列:q.queue, 原位点:q.current, 最小:q.min, 预览时末尾位点:q.max, 目标:q.target,
      预计跳过:q.skip, 预计重放:q.replay,
      ...(applied ? {回读位点:q.observed,结果:statuses[q.status],说明:q.error} : {})
    })));
    parent.append(output);
  }

  function waitForRequest(value) {
    busy = form.inert = value;
  }
  form.onsubmit = async event => {
    event.preventDefault();
    if (busy) return;
    clearPreview();
    waitForRequest(true);
    feedback.textContent = "正在读取路由、离线状态和队列位点…";
    const target = {cluster:scope,group,topic:topic.value,mode:mode.value};
    if (mode.value === "time") target.timestamp = new Date(timestamp.value).toISOString();
    if (mode.value === "offset") Object.assign(target,{brokerName:brokerName.value,queue:queue.value,offset:offset.value});
    try {
      const plan = await request("group-reset-preview",target,controller.signal);
      if (controller.signal.aborted) return;
      feedback.textContent = "已检查集群内主 Broker 的离线状态。";
      const label = [env().label,plan.cluster,plan.group,plan.topic].join(" / ");
      result.append(node("p",label,"reset-scope"));
      displayRows(result,plan.queues,false);
      for (const note of plan.notes) result.append(node("p",note,"progress-note"));
      if (!plan.planId) return;
      const confirmForm = node("form");
      confirmForm.noValidate = true;
      const confirmLabel = node("label","再次输入消费组名确认");
      const typed = node("input");
      typed.required = true;
      typed.autocomplete = "off";
      confirmLabel.append(typed);
      const submit = node("button","执行位点重置");
      confirmForm.append(node("p","预览有效至 " + new Date(plan.expiresAt).toLocaleTimeString("zh-CN"),"progress-note"),
        confirmLabel,submit);
      result.append(confirmForm);
      confirmForm.onsubmit = async event => {
        event.preventDefault();
        if (busy) return;
        if (!typed.value.trim()) {
          feedback.textContent = "请输入完整的消费组名以确认执行。";
          typed.focus();
          return;
        }
        if (typed.value !== group) {
          feedback.textContent = "输入的消费组名与预览不一致。";
          return;
        }
        if (!confirm("确认重置以下范围的消费位点？\n" + label)) return;
        waitForRequest(true);
        saving = el("close").disabled = true;
        confirmForm.inert = true;
        feedback.textContent = "正在复核、执行并回读，请保持消费组离线…";
        try {
          const applied = await request("group-reset",{cluster:plan.cluster,group:plan.group,
            topic:plan.topic,planId:plan.planId,confirmGroup:typed.value},controller.signal);
          result.replaceChildren(node("p",label,"reset-scope"));
          displayRows(result,applied.queues,true);
          for (const note of applied.notes) result.append(node("p",note,"progress-note"));
          const verified = applied.queues.filter(q=>q.status === "verified").length;
          const summary = "已验证 " + verified + " / " + applied.queues.length + " 条队列。";
          feedback.textContent = summary + "消费进度正在刷新。";
          const refreshed = await refreshProgress();
          feedback.textContent = summary + (refreshed ? "已刷新当前 Broker 的消费进度。"
            : "消费进度刷新失败，请点击「立即刷新」。");
        } catch (err) {
          feedback.textContent = err.message + "。请先重新预览并检查当前位点。";
        } finally {
          confirmForm.remove();
          saving = el("close").disabled = false;
          waitForRequest(false);
        }
      };
    } catch (err) {
      if (!controller.signal.aborted) feedback.textContent = err.message;
    } finally {
      waitForRequest(false);
    }
  };
}

function setupGroupRetry(section, group) {
  const panel = node("details",null,"reset-block");
  const form = node("form",null,"bar");
  form.noValidate = true;
  const label = node("label","原 Topic（查 POP 重试时填写）");
  const topic = node("input");
  label.append(topic);
  const query = node("button","查询路由");
  form.append(label,query);
  const status = node("p",null,"progress-note");
  status.setAttribute("role","status");
  const rows = node("div",null,"progress-scroll");
  panel.append(node("summary","重试和死信 Topic"),form,status,rows);
  section.append(panel);
  const controller = new AbortController();
  dialog.addEventListener("close", () => controller.abort(), {once:true});
  function clear() {
    status.textContent = "";
    rows.replaceChildren();
  }
  topic.oninput = clear;
  section.selectRetryTopic = name => {
    if (query.disabled || topic.value === name) return;
    topic.value = name;
    clear();
  };
  form.onsubmit = async event => {
    event.preventDefault();
    if (!topic.value.trim()) {
      status.textContent = "请输入原 Topic 后再查询重试路由。";
      topic.focus();
      return;
    }
    clear();
    query.disabled = topic.disabled = true;
    status.textContent = "正在查询路由…";
    try {
      const data = await request("group-retry-topics",{group,topic:topic.value},controller.signal);
      const states = {registered:"已注册",no_route:"无路由",unverified:"未验证"};
      status.textContent = "路由状态仅表示 Topic 是否可发现。";
      table(rows,data.map(item=>({Topic:item.topic,类型:item.kind,路由:states[item.status],Broker:item.brokers?.join(", ")})));
    } catch (err) {
      if (!controller.signal.aborted) status.textContent = err.message;
    } finally {
      query.disabled = topic.disabled = false;
    }
  };
}
