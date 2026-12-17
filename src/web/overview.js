"use strict";

let overviewTimer;
const samples = [];
const colors = ["#087f79","#4d65cb"];
const rateKeys = ["putTps","getTransferredTps"];
const fmt = value => Number.isFinite(value) ? value.toLocaleString("zh-CN",{maximumFractionDigits:2}) : "—";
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
  row.append(node("h3",title),node("span","写入","put"),node("span","投递","out"));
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
  const start = points[0].time;
  const range = points.at(-1).time-start;
  const x = (p,i) => bars ? 138+i*146 : range ? 78+402*(p.time-start)/range : 279;
  const ticks = bars ? [0,1,2] : [...new Set([0,points.length-1])];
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
      shape.append(svgNode("title",{},p.label+" · "+(j?"投递 ":"写入 ")+fmt(v)+" 条/秒"));
      svg.append(shape);
    });
  });
  card.append(svg);
  return card;
}

function renderOverview(items) {
  const good = items.filter(item=>item.metrics);
  const sum = read => good.length ? good.reduce((total,item)=>total+read(item.metrics),0) : NaN;
  const averages = ["10 秒","1 分钟","10 分钟"].map((label,index)=>({
    label,values:rateKeys.map(key=>sum(m=>metric(m,key,index)))
  }));
  const daily = key => sum(m=>{
    const diff=metric(m,key+"TodayNow")-metric(m,key+"TodayMorning");
    return diff>=0 ? diff : NaN;
  });
  const now = Date.now();
  const warning = el("home-warning");
  warning.hidden = good.length===items.length && items.length>0;
  warning.textContent = items.length ? "部分主节点不可用，汇总仅包含成功读取的节点。":"当前环境没有注册 Broker";
  el("sample-time").textContent = "更新于 "+clock(now)+" · 主节点 "+good.length+"/"+items.length;
  el("totals").replaceChildren(...[
    ["写入 TPS",averages[0].values[0],"近 10 秒平均 · 条/秒"],
    ["投递 TPS",averages[0].values[1],"近 10 秒平均 · 条/秒"],
    ["今日写入",daily("msgPutTotal"),"条"],
    ["今日投递",daily("msgGetTotal"),"条"]
  ].map(([title,v,unit])=>{
    const card=node("div",null,"panel metric");
    card.append(node("span",title),node("strong",fmt(v)),node("small",unit));
    return card;
  }));
  const sample={coverage:JSON.stringify(good.map(item=>[item.cluster,item.name])),time:now,label:clock(now),values:averages[0].values};
  const previous = samples.at(-1);
  if (previous && previous.coverage !== sample.coverage) samples.length = 0;
  samples.push(sample);
  while (samples.length>120 || now-samples[0].time>1800000) samples.shift();
  el("charts").replaceChildren(
    chart("吞吐量对比","各时间窗口均值 · 条/秒 · 破折号表示暂无数据",averages,true),
    chart("实时趋势","当前页面已采样 "+samples.length+" 次 · 条/秒",samples,false)
  );
  table(el("nodes"),items.map(({cluster,name,metrics:m,error})=>({
    集群:cluster,Broker:name,状态:error||"已采集",版本:m?.brokerVersionDesc,
    "写入 TPS":fmt(metric(m,"putTps")),"投递 TPS":fmt(metric(m,"getTransferredTps")),
    "索引分发积压（字节）":fmt(metric(m,"dispatchBehindBytes")),
    累计写入失败:fmt(metric(m,"putMessageFailedTimes"))
  })));
}

function stopOverview() {
  clearTimeout(overviewTimer);
}

function startOverview(signal) {
  const reload=el("reload"), interval=el("interval"), cluster=el("home-cluster"), topic=el("home-topic");
  let initialized = false;
  async function loadFilters() {
    const [state, names] = await Promise.all([call({environment:env().id,action:"clusters"},signal), call({environment:env().id,action:"topic-names"},signal)]);
    const clusters = Object.keys(state.clusterAddrTable ?? {}).sort();
    choices(cluster, [["","全部集群"], ...clusters]);
    choices(topic, [["","全部 Topic"], ...(names.rows ?? []).filter(row=>!row.system).map(row=>[row.name,row.name])]);
    if (clusters.length) cluster.value = clusters[0];
    initialized = true;
  }
  function schedule() {
    stopOverview();
    if (!signal.aborted && Number(interval.value)>0)
      overviewTimer=setTimeout(()=>refresh(true),Number(interval.value)*1000);
  }
  async function refresh(background) {
    if (signal.aborted) return;
    if (background && document.hidden) return schedule();
    stopOverview();
    reload.disabled=interval.disabled=true;
    try {
      if (!initialized) await loadFilters();
      const result=await call({environment:env().id,action:"overview",cluster:cluster.value,topic:topic.value},signal,background);
      if (!signal.aborted) renderOverview(result);
    } catch (err) {
      if (signal.aborted) return;
      el("home-warning").hidden=false;
      el("home-warning").textContent=(samples.length ? "刷新失败，显示上次数据。" : "读取失败。")+err.message;
    } finally {
      if (!signal.aborted) {
        reload.disabled=interval.disabled=false;
        schedule();
      }
    }
  }
  reload.onclick=()=>refresh(false);
  interval.onchange=schedule;
  cluster.onchange=()=>refresh(false);
  topic.onchange=()=>refresh(false);
  refresh(false);
}
