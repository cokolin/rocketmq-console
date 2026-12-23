"use strict";

function summarizeProgress(sample, previous) {
  const elapsed = previous ? (sample.sampledAt - previous.sampledAt) / 1000 : 0;
  const queueKey = queue => JSON.stringify([queue.topic, queue.brokerName, queue.queueId]);
  const before = new Map(previous?.queues.map(queue => [queueKey(queue), queue]));
  const counts = new Map();
  for (const queue of before.values()) {
    counts.set(queue.topic, (counts.get(queue.topic) ?? 0) + 1);
  }

  const topics = new Map();
  for (const queue of sample.queues) {
    if (!topics.has(queue.topic)) {
      topics.set(queue.topic, {topic:queue.topic, queues:0, lag:0n, written:0n, committed:0n});
    }
    const row = topics.get(queue.topic);
    row.queues++;
    const last = before.get(queueKey(queue));
    const end = BigInt(queue.brokerOffset);
    const commit = queue.consumerOffset === null ? -1n : BigInt(queue.consumerOffset);
    if (end < 0n || commit < 0n) row.lag = null;
    else if (row.lag !== null && end > commit) row.lag += end - commit;

    const oldEnd = last ? BigInt(last.brokerOffset) : -1n;
    const oldCommit = last?.consumerOffset != null ? BigInt(last.consumerOffset) : -1n;
    if (oldEnd < 0n || end < oldEnd) row.written = null;
    else if (row.written !== null) row.written += end - oldEnd;
    if (oldCommit < 0n || commit < oldCommit || oldEnd < 0n || end < oldEnd) row.committed = null;
    else if (row.committed !== null) row.committed += commit - oldCommit;
  }
  return [...topics.values()].map(({topic, queues, lag, written, committed}) => {
    const comparable = elapsed > 0 && counts.get(topic) === queues;
    return {
      topic, lag,
      incoming:comparable && written !== null ? Number(written) / elapsed : null,
      ack:comparable && committed !== null ? Number(committed) / elapsed : null
    };
  });
}

function renderProgress(output, rows, filter, order, selectTopic) {
  const matches = rows.filter(row => row.topic.toLowerCase().includes(filter));
  const keys = {
    lag: ["lag", "incoming", "ack"],
    incoming: ["incoming", "lag", "ack"],
    ack: ["ack", "lag", "incoming"]
  }[order];
  matches.sort((a,b) => {
    for (const key of keys) {
      const left = a[key], right = b[key];
      if (left === right) continue;
      return right === null || (left !== null && left > right) ? -1 : 1;
    }
    return a.topic.localeCompare(b.topic);
  });
  if (!matches.length) {
    output.replaceChildren(node("div", rows.length ? tr("没有匹配的 Topic") : tr("当前 Broker 暂无消费位点记录"), "empty"));
    return;
  }
  let maxLag = 1, maxRate = 1;
  for (const row of matches) {
    maxLag = Math.max(maxLag, Number(row.lag));
    maxRate = Math.max(maxRate, row.incoming ?? 0, row.ack ?? 0);
  }
  const metrics = [
    ["lag", tr("堆积（条）"), maxLag],
    ["incoming", tr("写入速度（条/秒）"), maxRate],
    ["ack", tr("ACK 速度（条/秒）"), maxRate]
  ];
  const chart = node("table", null, "progress-chart");
  const header = chart.createTHead().insertRow();
  for (const title of ["Topic", ...metrics.map(([,label]) => label)]) {
    const heading = node("th", title);
    heading.scope = "col";
    header.append(heading);
  }
  const body = chart.createTBody();
  for (const row of matches) {
    const line = body.insertRow();
    const topic = node("th", selectTopic ? null : row.topic);
    if (selectTopic) topic.append(button(row.topic, () => selectTopic(row.topic)));
    topic.scope = "row";
    line.append(topic);
    for (const [key,,maxValue] of metrics) {
      const cell = line.insertCell();
      const value = row[key];
      cell.textContent = value === null ? "—" : value.toLocaleString(uiLocale,{maximumFractionDigits:2});
      if (value !== null) {
        const bar = node("meter", null, "progress-" + key);
        bar.max = maxValue;
        bar.value = Number(value);
        bar.setAttribute("aria-hidden", "true");
        cell.append(bar);
      }
    }
  }
  output.replaceChildren(chart);
}

function startGroupProgress(section, {broker, group}, sample, initialStats, signal) {
  const controls = node("div", null, "bar progress-controls");
  const filter = node("input");
  filter.type = "search";
  filter.placeholder = tr("筛选 Topic");
  filter.setAttribute("aria-label", tr("筛选 Topic"));
  const order = node("select");
  order.setAttribute("aria-label", tr("指标排序"));
  choices(order, [["lag",tr("按堆积排序")],["incoming",tr("写入速度排序")],["ack",tr("ACK速度排序")]]);
  const refresh = button(tr("立即刷新"), () => collect(false), "link");
  const picker = button(tr("选择其他 Topic"),loadTopics);
  const topics = node("select");
  topics.hidden = true;
  topics.setAttribute("aria-label",tr("选择集群中的 Topic"));
  topics.onchange = () => {
    if (topics.value) chooseTopic(topics.value);
    topics.value = "";
  };
  async function loadTopics() {
    picker.disabled = true;
    try {
      const data = await request("topic-names",{cluster:el("cluster").value},signal);
      if (signal.aborted) return;
      const names = data.rows.filter(row=>!row.system).map(row=>row.name);
      if (!names.length) throw Error(tr("当前集群暂无业务 Topic"));
      choices(topics,[["",tr("请选择 Topic")],...names]);
      picker.hidden = true;
      topics.hidden = false;
      topics.focus();
    } catch (err) {
      if (!signal.aborted) status.textContent = err.message;
    } finally {
      picker.disabled = false;
    }
  }
  controls.append(filter, order, refresh, picker, topics);
  const caption = node("p", tr("当前 Broker ") + broker + tr(" · 约每 10 秒采样"), "progress-note");
  const status = node("p", null, "progress-note");
  status.setAttribute("role", "status");
  const output = node("div", null, "progress-scroll");
  const note = node("p", tr("堆积按队列末尾位点与已提交消费位点之差汇总。写入和 ACK 速度按两次采样间的位点增量估算。"), "progress-note");
  section.append(caption, controls, status, output, note);
  if (initialStats && !initialStats.error) {
    const raw = node("details", null, "progress-raw");
    const data = node("div");
    raw.append(node("summary", tr("打开详情时的 Broker 位点")), data);
    showData(data, initialStats);
    section.append(raw);
  }

  let timer, pendingSample, previous, rows = [], topicView;
  function showQueues() {
    if (!topicView) return;
    const {topic,queueRows,sampleStatus} = topicView;
    sampleStatus.textContent = status.textContent;
    const visible = (previous?.queues ?? []).filter(queue => queue.topic === topic);
    if (!visible.length) {
      queueRows.textContent = tr("当前 Broker 暂无该 Topic 的队列位点记录。");
      return;
    }
    table(queueRows, visible.sort((a,b) => a.brokerName.localeCompare(b.brokerName) || a.queueId-b.queueId)
      .map(q => ({
        Broker:q.brokerName, 队列:q.queueId, 提交位点:q.consumerOffset, 拉取位点:q.pullOffset,
        末尾位点:q.brokerOffset,
        堆积:q.consumerOffset == null || BigInt(q.consumerOffset) < 0n ? null :
          String(BigInt(q.brokerOffset) > BigInt(q.consumerOffset) ? BigInt(q.brokerOffset)-BigInt(q.consumerOffset) : 0n),
        "最后已消费消息的入库时间":q.lastTimestamp ? new Date(q.lastTimestamp).toLocaleString(uiLocale) : null
      })));
  }
  function chooseTopic(topic) {
    if (signal.aborted || topicView) return;
    const modal = node("dialog",null,"topic-progress");
    const header = node("div",null,"bar");
    const heading = node("h2",topic);
    heading.id = "topic-progress-heading";
    modal.setAttribute("aria-labelledby",heading.id);
    const close = button(tr("关闭"),()=>modal.close());
    header.append(heading,close);
    const sampleStatus = node("p",null,"progress-note");
    const queueRows = node("div",null,"progress-scroll queue-list");
    modal.append(header,node("p",[env().label,el("cluster").value,group,broker].join(" / "),"reset-scope"),
      node("h3",tr("分队列位点")),sampleStatus,queueRows);
    const controller = new AbortController();
    topicView = {modal,topic,queueRows,sampleStatus};
    modal.oncancel = event => { if (close.disabled) event.preventDefault(); };
    modal.onclose = () => {
      controller.abort();
      modal.remove();
      topicView = undefined;
    };
    document.body.append(modal);
    modal.showModal();
    showQueues();
    const target = {broker,group,topic,cluster:el("cluster").value};
    setupGroupReset(modal,target,refreshProgress,close,controller.signal);
    setupGroupRetry(modal,target,controller.signal);
  }
  const update = () => renderProgress(output, rows, filter.value.trim().toLowerCase(), order.value, chooseTopic);
  filter.oninput = order.onchange = update;
  signal.addEventListener("abort", () => {
    clearTimeout(timer);
    topicView?.modal.close();
  }, {once:true});

  function show(current) {
    rows = summarizeProgress(current, previous);
    status.textContent = previous
      ? tr("采样于 ") + clock(current.sampledAt) + tr(" · — 表示暂无可用数据")
      : tr("采样于 ") + clock(current.sampledAt) + tr(" · 正在等待下一次采样计算速度");
    previous = current;
    update();
    showQueues();
  }

  function schedule() {
    timer = setTimeout(() => collect(true), 10000);
  }

  function collect(background) {
    if (!pendingSample) {
      pendingSample = sampleProgress(background).finally(() => { pendingSample = undefined; });
    }
    return pendingSample;
  }

  async function sampleProgress(background) {
    clearTimeout(timer);
    if (signal.aborted) return;
    if (background && document.hidden) {
      previous = undefined;
      schedule();
      return;
    }
    refresh.disabled = true;
    try {
      const current = await call({environment:env().id, action:"group-progress", broker, group}, signal, background);
      if (!signal.aborted) {
        show(current);
        return true;
      }
    } catch (err) {
      if (!signal.aborted) {
        status.textContent = (rows.length ? tr("刷新失败，保留上次图表。 ") : tr("读取失败。 ")) + err.message;
        if (topicView) topicView.sampleStatus.textContent = status.textContent;
        previous = undefined;
      }
    } finally {
      if (!signal.aborted) {
        refresh.disabled = false;
        schedule();
      }
    }
  }

  if (sample) show(sample);
  else status.textContent = uiError(initialStats?.error) ?? tr("Broker 暂未返回可用的消费队列位点");
  schedule();
  async function refreshProgress() {
    await pendingSample;
    // A reset moves the committed offset without processing messages.
    previous = undefined;
    return collect(false);
  }
}
