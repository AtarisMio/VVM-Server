"use strict";
const $ = id => document.getElementById(id);
const audio = document.querySelector("audio");
const dialog = document.querySelector("dialog");
const svgNS = "http://www.w3.org/2000/svg";
const paths = {
  inbox: "M6 18h12M6 18a5 5 0 1 1 0-10 5 5 0 1 1 0 10M18 18a5 5 0 1 1 0-10 5 5 0 1 1 0 10",
  play: "M7 4v16l13-8z",
  pause: "M6 5h3v14H6z M15 5h3v14h-3z",
  add: "M4 3H8l2 5-3 2a16 16 0 0 0 7 7l2-3 5 2v4c0 1-1 2-2 2A20 20 0 0 1 2 5q0-2 2-2M14 6h8M18 2v8",
  wave: "M2 10v4m5-9v14m5-17v20m5-16v12m5-9v6"
};
function icon(name, size = 20) {
  const svg = document.createElementNS(svgNS, "svg");
  const path = document.createElementNS(svgNS, "path");
  svg.setAttribute("viewBox","0 0 24 24");
  svg.setAttribute("width",size);
  svg.setAttribute("height",size);
  svg.setAttribute("aria-hidden","true");
  path.setAttribute("d",paths[name]);
  path.setAttribute("stroke","currentColor");
  path.setAttribute("stroke-width",1.7);
  path.setAttribute("stroke-linecap","round");
  path.setAttribute("stroke-linejoin","round");
  path.setAttribute("fill",["play","pause"].includes(name)?"currentColor":"none");
  svg.append(path);
  return svg;
}
function add(el,tag,value) {
  const node = document.createElement(tag);
  if (value != null) node.textContent = value;
  el.append(node);
  return node;
}
const pad = n => String(n).padStart(2,"0");
const clock = seconds => pad(Math.floor(seconds/60))+":"+pad(Math.floor(seconds%60));
function stamp(value, full = false) {
  const d = new Date(value);
  if (!Number.isFinite(d.getTime())) return "时间未知";
  const day = pad(d.getMonth()+1)+"/"+pad(d.getDate());
  const time = pad(d.getHours())+":"+pad(d.getMinutes());
  return full ? d.getFullYear()+"/"+day+"  "+time+":"+pad(d.getSeconds()) : day+"  "+time;
}
const base = box => "/api/boxes/"+encodeURIComponent(box);
const pathFor = (box,msg) => base(box)+"/messages/"+encodeURIComponent(msg.uid);
let state = {boxes: [], events: []};
let current = "", active = "", simulating = "", pending = "", deleting = "";
let itemSnapshot = "", eventSnapshot = "", request = 0;
let duration = 0, bars = [], waveRequest = 0, hasPlayed = false, unread = false;
const positions = new Map();
function report(message) {
  $("alert").textContent = message;
  $("alert").hidden = !message;
}
async function write(path,method,body) {
  const response = await fetch(path,{
    method,headers:{"X-VVM-Demo":"1","Content-Type":"application/json"},
    body:JSON.stringify(body), signal:AbortSignal.timeout(45000)
  });
  if (!response.ok) {
    const payload = await response.json().catch(()=>({}));
    throw new Error(payload.error || "操作失败，请稍后重试。");
  }
}
async function refresh() {
  const id = ++request;
  try {
    const response = await fetch("/api/state",{cache:"no-store",signal:AbortSignal.timeout(8000)});
    if (!response.ok) throw new Error();
    const snapshot = await response.json();
    if (id !== request) return;
    state = snapshot;
    $("status").textContent = "服务在线";
    $("status").className = "live";
    render();
  } catch {
    if (id !== request) return;
    $("status").textContent = "同步中断，重试中";
    $("status").className = "fail";
    if (!current) $("emptitle").textContent = "暂时无法连接信箱";
  }
}
function renderBoxes() {
  const nav = $("boxes");
  for (const [index,box] of state.boxes.entries()) {
    let button = nav.children[index];
    if (!button || button.dataset.box !== box.id) {
      button = document.createElement("button");
      if (nav.children[index]) nav.children[index].replaceWith(button);
      else nav.append(button);
      button.dataset.box = box.id;
      add(button,"i").append(icon("inbox",23));
      const label = add(button,"span");
      add(label,"strong"); add(label,"small");
      add(button,"b");
      button.onclick = () => {
        current = box.id;
        report("");
        render();
      };
    }
    button.setAttribute("aria-pressed",String(current === box.id));
    button.querySelector("strong").textContent = box.name || "信箱";
    button.querySelector("small").textContent = "分机 "+box.id;
    const badge = button.querySelector("b");
    badge.textContent = (box.unread || 0)+" 未读";
    badge.className = box.unread ? "new":"";
  }
  while (nav.children.length > state.boxes.length) nav.lastChild.remove();
}
function renderItems(box,messages) {
  const snapshot = JSON.stringify([box.id,messages.map(m=>[m.uid,m.seen,m.caller,m.duration_ms,m.received_at])]);
  const list = $("items");
  if (itemSnapshot !== snapshot) {
    itemSnapshot = snapshot;
    const focused = document.activeElement?.dataset.msg;
    list.replaceChildren();
    if (!messages.length) add(list,"p","暂无留言");
    for (const m of messages) {
      const button = add(list,"button");
      button.dataset.msg = pathFor(box.id,m);
      const caller = add(button,"strong",m.caller || "未知来电");
      if (!m.seen) caller.className = "unread";
      const sub = add(button,"small",stamp(m.received_at));
      add(sub,"span",clock(Math.ceil(m.duration_ms/1000)));
      button.setAttribute("aria-label",[m.caller,m.seen?"已读":"未读",stamp(m.received_at)].join(" "));
      button.onclick = () => render(button.dataset.msg);
      if (focused === button.dataset.msg) button.focus({preventScroll:true});
    }
  }
  for (const item of list.children) item.setAttribute("aria-current",String(item.dataset.msg === active));
}
function render(preferred = active) {
  const box = state.boxes.find(b=>b.id === current) || state.boxes[0];
  if (!box) return;
  current = box.id;
  const messages = box.messages || [];
  const msg = messages.find(m=>pathFor(current,m) === preferred) || messages[0];
  const next = msg ? pathFor(current,msg) : "";
  if (next !== active) {
    if (active) positions.set(active,audio.currentTime);
    audio.pause();
    audio.removeAttribute("src");
    audio.load();
    bars = [];
    active = next;
    hasPlayed = false;
    if (msg) {
      duration = msg.duration_ms/1000;
      audio.src = active+"/audio";
      $("audiofile").href = audio.src;
      $("audiofile").download = "vvm-"+current+"-"+msg.uid+".wav";
      $("mime").href = active+"/mime";
      $("mime").download = "vvm-"+current+"-"+msg.uid+".eml";
      loadWave(active);
    }
  }
  renderBoxes();
  $("title").textContent = current+" 留言";
  $("count").textContent = messages.length+" 条";
  renderItems(box,messages);
  $("empty").hidden = !!msg;
  $("detail").hidden = !msg;
  if (msg) {
    unread = !msg.seen;
    $("caller").textContent = msg.caller || "未知来电";
    $("time").textContent = stamp(msg.received_at,true)+" · 分机 "+current;
    $("tag").textContent = msg.seen?"已读":"未读";
    $("tag").className = msg.seen?"":"live";
    $("kind").textContent = msg.demo?"预设示例 · 非自动识别":msg.transcript?"已提供":"暂无转写";
    $("text").textContent = msg.transcript || "没有转写文本，可直接播放录音。";
    $("seen").textContent = msg.seen?"标为未读":"标为已读";
    $("seen").disabled = $("remove").disabled = !!pending;
    $("seen").onclick = () => change(active,!msg.seen);
    $("remove").onclick = () => {
      deleting = active;
      $("deleteHint").textContent = "将从分机 "+current+" 的信箱移除 "+(msg.caller||"未知来电")+" 的录音和转写。";
      dialog.showModal();
    };
    draw();
  } else {
    const waiting = simulating === current;
    $("emptitle").textContent = waiting?"正在接收模拟来电…":"信箱里还没有留言";
    $("hint").textContent = waiting?"正在通过本机 SIP 和 RTP 录入示例语音。":"点击「模拟 SIP 来电」录入示例语音。";
  }
  $("simulate").replaceChildren(icon(simulating?"wave":"add",18),simulating?"录制中 · "+simulating:"模拟 SIP 来电");
  $("simulate").disabled = !!simulating;
  $("address").textContent = "SIP "+state.sip+"  ·  IMAPS "+state.imap;
  const events = (state.events || []).slice(-60).reverse();
  const key = JSON.stringify(events);
  if (eventSnapshot !== key) {
    eventSnapshot = key;
    const log = $("events");
    log.replaceChildren();
    if (!events.length) add(log,"li","等待来电");
    for (const e of events) {
      const li = add(log,"li");
      add(li,"time",stamp(e.at,true).slice(-8));
      add(li,"b",e.box || "—");
      add(li,"span",e.step);
    }
  }
}
async function change(path,seen) {
  if (!path || pending) return;
  pending = path;
  report("");
  render();
  try {
    if (seen === undefined) {
      await write(path,"DELETE");
      positions.delete(path);
    } else await write(path,"PUT",{seen});
  } catch(e) { report(e.message); }
  finally {
    pending = "";
    await refresh();
    render();
  }
}
dialog.onclose = () => {
  if (dialog.returnValue === "delete") change(deleting);
  dialog.returnValue = "";
  deleting = "";
};
$("simulate").onclick = async () => {
  if (simulating || !current) return;
  const box = current;
  simulating = box;
  report("");
  render();
  try {
    await write(base(box)+"/demo","POST",{});
    await refresh();
    if (current === box && audio.paused) render("");
  } catch(e) { report(e.message); }
  finally { simulating = ""; render(); }
};
// Build a waveform from the real WAV. Browsers without Web Audio still play the file.
async function loadWave(path) {
  const id = ++waveRequest;
  try {
    const response = await fetch(path+"/audio");
    if (!response.ok) return;
    const data = await response.arrayBuffer();
    const context = new OfflineAudioContext(1,1,8000);
    const buffer = await context.decodeAudioData(data);
    if (id !== waveRequest || path !== active) return;
    const pcm = buffer.getChannelData(0);
    const step = Math.max(1,Math.ceil(pcm.length/100));
    for (let i=0;i<pcm.length;i+=step) {
      let peak = 0;
      for (let j=i;j<Math.min(i+step,pcm.length);j++) peak = Math.max(peak,Math.abs(pcm[j]));
      bars.push(peak);
    }
    const max = Math.max(.001,...bars);
    bars = bars.map(v=>Math.sqrt(v/max));
    draw();
  } catch { /* The timeline fallback is independent of decoding for playback. */ }
}
function draw() {
  const end = Number.isFinite(audio.duration) ? audio.duration : duration;
  const ratio = end ? audio.currentTime/end : 0;
  $("seek").value = Math.round(ratio*1000);
  // Match the whole-second duration in Content-Duration and the VVM notification.
  const total = Math.ceil(end);
  $("clock").textContent = clock(audio.ended ? total : audio.currentTime)+" / "+clock(total);
  $("seek").setAttribute("aria-valuetext",$("clock").textContent);
  const c = $("wave").getContext("2d");
  c.clearRect(0,0,1200,80);
  if (bars.length) {
    const step = 1200/bars.length;
    bars.forEach((v,i)=>{
      const h = 6+v*68;
      c.fillStyle = i/bars.length < ratio?"#008276":"#87bec2";
      c.fillRect(i*step,40-h/2,step*.62,h);
    });
  } else {
    c.fillStyle = "#a2c7cd"; c.fillRect(0,36,1200,8);
    c.fillStyle = "#008276"; c.fillRect(0,36,1200*ratio,8);
  }
  const label = audio.paused ? "播放录音" : "暂停录音";
  if ($("play").getAttribute("aria-label") !== label || !$("play").firstChild) {
    $("play").replaceChildren(icon(audio.paused ? "play" : "pause"));
    $("play").setAttribute("aria-label",label);
  }
}
audio.onloadedmetadata = () => {
  const pos = positions.get(active);
  if (pos && pos<audio.duration) audio.currentTime = pos;
  draw();
};
audio.ontimeupdate = audio.onpause = audio.onended = draw;
audio.onplaying = () => {
  draw();
  if (!hasPlayed && unread) change(active,true);
  hasPlayed = true;
};
audio.onerror = () => {if (audio.hasAttribute("src")) report("录音加载失败，请稍后重试。");};
$("seek").oninput = () => {audio.currentTime = duration*Number($("seek").value)/1000;draw();};
$("play").onclick = async () => {
  if (!audio.paused) return audio.pause();
  try {await audio.play();} catch(e) {if (e.name !== "AbortError") report("录音暂时无法播放，请尝试下载。");}
};
$("illustration").append(icon("inbox",43));
async function poll() {
  await refresh();
  setTimeout(poll,2000);
}
poll();
