"use strict";

let overviewTimer;
const samples = [];
const colors = ["#087f79","#4d65cb"];
const rateKeys = ["putTps","getTransferredTps"];
const fmt = value => Number.isFinite(value) ? value.toLocaleString(uiLocale,{maximumFractionDigits:2}) : "—";
const clock = time => new Date(time).toTimeString().slice(0,8);

function metric(m,key,index=0) {
  const v = m?.[key]?.trim().split(/\s+/)[index];
  return v ? Number(v) : NaN;
}

function svgNode(tag, attrs, text) {
  const n = document.createElementNS("http://www.w3.org/2000/svg",tag);
  for (const [key,value] of Object.entries(attrs)) n.setAttribute(key,value);
  if (text !== undefined) n.textContent = text;
  return n;
}

function chart(title, caption, points, bars) {
  const card = node("section",null,"panel chart");
  const row = node("div",null,"bar");
  row.append(node("h3",title),node("span",tr("写入"),"put"),node("span",tr("投递"),"out"));
  card.append(row,node("small",caption));
  const svg = svgNode("svg",{viewBox:"0 0 520 208",role:"img","aria-label":title});
  const max = Math.max(1,...points.flatMap(p=>p.values).filter(Number.isFinite));
  const scale = Math.pow(10,Math.floor(Math.log10(max)));
  const top = Math.ceil(max/scale*2)*scale/2;
  const y = value => 173-145*value/top;
  const number = new Intl.NumberFormat("en",{notation:"compact",maximumFractionDigits:2});
  for (let i=0;i<=4;i++) {
    const v = top*i/4;
    svg.append(svgNode("line",{x1:60,x2:502,y1:y(v),y2:y(v),stroke:"#e2eaf0"}),
      svgNode("text",{x:52,y:y(v)+4,"text-anchor":"end"},number.format(v)));
  }
  const start = points[0]?.time;
  const range = points.at(-1)?.time-start;
  const x = (p,i) => bars ? 60+(i+.5)*442/points.length : range ? 78+402*(p.time-start)/range : 279;
  const ticks = bars ? points.map((_,i)=>i) : points.length ? [...new Set([0,points.length-1])] : [];
  for (const i of ticks) {
    const p=points[i];
    svg.append(svgNode("text",{x:x(p,i),y:198,"text-anchor":"middle"},p.label));
  }
  colors.forEach((color,j)=>{
    let last;
    points.forEach((p,i)=>{
      const v=p.values[j], px=x(p,i), py=y(v);
      if (!Number.isFinite(v)) {
        if (bars) svg.append(svgNode("text",{x:px+(j?20:-20),y:166,"text-anchor":"middle",fill:color},"—"));
        last=null;
        return;
      }
      let shape;
      if (bars) {
        const bx = px+(j ? 3:-37);
        shape = svgNode("rect",{x:bx,y:py,width:34,height:173-py,rx:3,fill:color});
        svg.append(svgNode("text",{x:bx+17,y:py-6,"text-anchor":"middle",fill:color},number.format(v)));
      } else {
        if (last) svg.append(svgNode("line",{x1:last.px,y1:last.py,x2:px,y2:py,stroke:color,"stroke-width":2.5}));
        last={px,py};
        shape=svgNode("circle",{cx:px,cy:py,r:points.length>30?2:4,fill:color});
      }
      shape.append(svgNode("title",{},p.label+" · "+(j?tr("投递 "):tr("写入 "))+fmt(v)+tr(" 条/秒")));
      svg.append(shape);
    });
  });
  card.append(svg);
  return card;
}

function renderOverview(items, scope, trendMinutes) {
  const topic = scope.topic;
  const good = items.filter(item=>topic ? item.traffic?.written || item.traffic?.delivered : item.metrics);
  const sum = read => {
    const values = items.map(read).filter(Number.isFinite);
    return values.length ? values.reduce((total,value)=>total+value,0) : NaN;
  };
  const topicKeys = ["written","delivered"];
  const brokerAverages = [tr("10 秒"),tr("1 分钟"),tr("10 分钟")].map((label,index)=>({
      label,values:rateKeys.map(key=>sum(item=>metric(item.metrics,key,index)))
  }));
  const extended = [[tr("1 小时"),"statsHour"],[tr("24 小时"),"statsDay"]];
  const windows = topic ? [[tr("1 分钟"),"statsMinute"],...extended] : extended;
  const averages = [
    ...(topic ? [] : brokerAverages),
    ...windows.map(([label,window])=>({
      label,values:topicKeys.map(key=>sum(item=>item.traffic?.[key]?.[window]?.tps))
    }))
  ];
  const daily = key => sum(({metrics})=>{
    const diff=metric(metrics,key+"TodayNow")-metric(metrics,key+"TodayMorning");
    return diff>=0 ? diff : NaN;
  });
  const windowLabel = topic ? tr("近 1 分钟") : tr("近 10 秒");
  const volumes = topic
    ? topicKeys.map((key,i)=>[tr("近 1 小时")+[tr("写入"),tr("投递")][i],sum(item=>item.traffic?.[key]?.statsHour?.sum),tr("条")])
    : [[tr("今日写入"),daily("msgPutTotal"),tr("条")],[tr("今日投递"),daily("msgGetTotal"),tr("条")]];
  const now = Date.now();
  const warning = el("home-warning");
  warning.hidden = items.length>0 && good.length===items.length && !items.some(item=>item.error);
  warning.textContent = items.length ? [tr("部分指标不可用，汇总仅包含成功读取的数据。"),
    ...items.filter(item=>item.error).map(item=>item.name+tr("：")+uiError(item.error))].join(" ")
    : topic ? tr("所选集群没有此 Topic 的 Broker。"):tr("所选范围没有注册 Broker。");
  el("sample-time").textContent = tr("更新于 ")+clock(now)+tr(" · 主节点 ")+good.length+"/"+items.length;
  el("totals").replaceChildren(...[
    [tr("写入量"),Math.round(averages[0].values[0]*10),tr("条/10秒")],
    [tr("投递量"),Math.round(averages[0].values[1]*10),tr("条/10秒")],
    ...volumes
  ].map(([title,v,unit])=>{
    const card=node("div",null,"panel metric");
    const heading = node("span",title);
    heading.append(node("small",unit));
    if (unit === tr("条/10秒")) heading.title = tr("按")+windowLabel+tr("的平均 TPS 折算");
    card.append(heading,node("strong",fmt(v)));
    return card;
  }));
  const sample={coverage:JSON.stringify([scope,good.map(item=>[item.cluster,item.name,
    !!item.traffic?.written,!!item.traffic?.delivered])]),time:now,label:clock(now),values:averages[0].values};
  const previous = samples.at(-1);
  if (previous && previous.coverage !== sample.coverage) samples.length = 0;
  samples.push(sample);
  while (samples.length>720 || now-samples[0].time>3600000) samples.shift();
  el("charts").replaceChildren(
    chart(tr("吞吐量对比"),tr("各窗口均值 · 1 小时和 24 小时使用 Broker 定期汇总"),averages,true),
    overviewTrend(windowLabel, trendMinutes)
  );
}

function overviewTrend(windowLabel, minutes) {
  const cutoff = Date.now()-minutes*60000;
  const points = samples.filter(sample=>sample.time>=cutoff);
  return chart(tr("吞吐量趋势"),windowLabel+tr("均值 · 近 ")+minutes+tr(" 分钟 · ")+points.length+tr(" 个页面采样点"),points,false);
}

function stopOverview() {
  clearTimeout(overviewTimer);
}

function summarizeBacklog(rows) {
  const pairs = new Set();
  let total = 0n;
  for (const row of rows) {
    const lag = BigInt(row.lag);
    if (lag <= 0n) continue;
    total += lag;
    pairs.add(JSON.stringify([row.group,row.topic]));
  }
  return {total, pairs:pairs.size};
}

function setupOverviewBacklog(signal) {
  const button = el("backlog-refresh"), more = el("backlog-more");
  const status = el("backlog-status"), output = el("backlog-rows");
  const warning = el("backlog-warning");
  const totalLabel = el("backlog-total"), pairLabel = el("backlog-pairs");
  let pending, scope, rows = [], visible;
  signal.addEventListener("abort",()=>pending?.abort(),{once:true});
  function render() {
    table(output,rows.slice(0,visible).map(row=>({
      集群:row.cluster, Broker:row.broker, Topic:row.topic, 消费组:row.group,
      "堆积（条）":BigInt(row.lag).toLocaleString(uiLocale),
      "写入速度（条/秒）":fmt(row.writeTps), "消费速度（投递，条/秒）":fmt(row.consumeTps)
    })));
    more.hidden = visible>=rows.length;
    more.textContent = tr("显示更多（")+Math.min(visible,rows.length)+"/"+rows.length+tr("）");
  }
  async function refresh(background = false) {
    if (!scope || signal.aborted) return;
    if (background && button.disabled) return;
    pending?.abort();
    const controller = new AbortController();
    pending = controller;
    button.disabled = true;
    if (!background) status.textContent = tr("正在读取各主 Broker 的消费堆积…");
    try {
      const result = await call({environment:env().id,action:"overview-backlog",...scope},controller.signal,background);
      if (controller.signal.aborted) return;
      rows = result.rows;
      const {total,pairs} = summarizeBacklog(rows);
      const warnings = result.warnings ?? [];
      const prefix = result.partial ? "≥ " : "";
      totalLabel.textContent = result.partial && !rows.length ? "—" : prefix + total.toLocaleString(uiLocale);
      pairLabel.textContent = result.partial && !rows.length ? "—" : prefix + fmt(pairs);
      status.textContent = rows.length+tr(" 条 @ ")+clock(result.sampledAt);
      warning.hidden = !warnings.length;
      warning.textContent = warnings.map(uiError).join(tr("。"));
      render();
    } catch (err) {
      if (!controller.signal.aborted) {
        totalLabel.textContent = pairLabel.textContent = "—";
        status.textContent = "";
        warning.hidden = false;
        warning.textContent = (rows.length ? tr("刷新失败，显示上次数据。") : tr("读取失败。"))+err.message;
      }
    } finally {
      if (!controller.signal.aborted) button.disabled = false;
    }
  }
  button.onclick = () => refresh();
  more.onclick = () => { visible+=50; render(); };
  function setScope(selected) {
    pending?.abort();
    scope = selected;
    rows = [];
    visible = 50;
    totalLabel.textContent = pairLabel.textContent = "—";
    output.replaceChildren();
    more.hidden = true;
    button.disabled = !scope;
    warning.hidden = true;
    status.textContent = "";
    if (scope) refresh();
  }
  return {setScope,refresh};
}

function startOverview(signal) {
  const reload=el("reload"), interval=el("interval"), cluster=el("home-cluster"), topic=el("home-topic");
  const trend = el("trend-window");
  const backlog = setupOverviewBacklog(signal);
  let initialized = false;
  let pending, topicsCluster, displayedScope, backlogScope;
  const warning = el("home-warning");
  signal.addEventListener("abort",()=>pending?.abort(),{once:true});
  function schedule() {
    stopOverview();
    if (!signal.aborted && Number(interval.value)>0)
      overviewTimer=setTimeout(()=>refresh(true),Number(interval.value)*1000);
  }
  async function refresh(background) {
    if (signal.aborted) return;
    if (background && document.hidden) return schedule();
    stopOverview();
    pending?.abort();
    const controller = new AbortController();
    pending = controller;
    const read = (action,data) => call({environment:env().id,action,...data},controller.signal,background);
    const clearMetrics = () => {
      displayedScope = undefined;
      samples.length = 0;
      for (const id of ["totals","charts"]) el(id).replaceChildren();
      el("sample-time").textContent = tr("正在读取…");
      warning.hidden = true;
    };
    reload.disabled=interval.disabled=true;
    try {
      if (!initialized) {
        clearMetrics();
        cluster.disabled = topic.disabled = true;
        const state = await read("clusters");
        if (controller.signal.aborted) return;
        const clusters = Object.keys(state.clusterAddrTable ?? {}).sort();
        choices(cluster, [["",tr("全部集群")], ...clusters],clusters[0]);
        cluster.disabled = false;
        initialized = true;
      }
      const selectedCluster = cluster.value;
      if (topicsCluster !== selectedCluster) {
        clearMetrics();
        backlog.setScope();
        topicsCluster = undefined;
        backlogScope = undefined;
        topic.disabled = true;
        choices(topic,[["",tr("全部 Topic")]]);
        const names = await read("topic-names",{cluster:selectedCluster});
        if (controller.signal.aborted) return;
        choices(topic, [["",tr("全部 Topic")], ...(names.rows ?? []).filter(row=>!row.system).map(row=>row.name)]);
        topicsCluster = selectedCluster;
        topic.disabled = false;
      }
      const scope = {cluster:selectedCluster, topic:topic.value};
      const key = JSON.stringify(scope);
      if (key !== displayedScope) clearMetrics();
      if (key !== backlogScope) {
        backlogScope = key;
        backlog.setScope(scope);
      } else {
        backlog.refresh(background);
      }
      el("home-scope").textContent = (scope.cluster || tr("全部集群")) + " / " + (scope.topic || tr("全部 Topic")) +
        (scope.topic ? tr(" · 投递按 Broker 报告的消费组汇总") : tr(" · 主 Broker 运行指标汇总"));
      const result = await read("overview",{...scope,includeTraffic:"true"});
      if (!controller.signal.aborted) {
        renderOverview(result,scope,Number(trend.value));
        displayedScope = key;
      }
    } catch (err) {
      if (controller.signal.aborted) return;
      warning.hidden = false;
      warning.textContent = (displayedScope ? tr("刷新失败，显示上次数据。") : tr("读取失败。"))+err.message;
      if (!displayedScope) el("sample-time").textContent = "";
    } finally {
      if (!controller.signal.aborted) {
        reload.disabled=interval.disabled=false;
        schedule();
      }
    }
  }
  reload.onclick=()=>refresh(false);
  interval.onchange=schedule;
  trend.onchange=()=>{
    const current = el("charts").lastElementChild;
    if (current) current.replaceWith(overviewTrend(topic.value ? tr("近 1 分钟") : tr("近 10 秒"),Number(trend.value)));
  };
  cluster.onchange=()=>refresh(false);
  topic.onchange=()=>refresh(false);
  backlog.setScope();
  refresh(false);
}
