"use strict";
const $ = id => document.getElementById(id);
const view = new URLSearchParams(location.search).get("view");
const overlay = view === "overlay";
const reader = overlay || view === "window";
const storageKey = "chzzk-collab-chat-v1";
const defaults = {enabled:false,auto:true,manual:[],box:18,whole:75};
const headers = {"X-Requested-With":"ChzzkDock"};
const limit = 4;
const validID = id => typeof id === "string" && /^[a-f0-9]{32}$/i.test(id);
const palette = ["teal","violet","blue","amber"];
const labels = {authorization_required:"채팅 읽기 권한 필요",connecting:"연결 중",connected:"채팅 수신 중",retrying:"다시 연결 중"};
const settingsNumber = (v,d) => Number.isInteger(v) && v>=0 && v<=100 ? v : d;
const bool = (v,d) => typeof v==="boolean" ? v : d;
const int = n => Number.isSafeInteger(n) && n>=0;
const records = new Map();
function safeAvatar(raw) {
  if (!raw || typeof raw !== "string") return "";
  try {
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.username || url.password || url.port) return "";
    if (!url.hostname.endsWith(".pstatic.net") && !url.hostname.endsWith(".naver.net")) return "";
    return url.href;
  } catch (_) {return "";}
}
function channel(raw) {
  if (!validID(raw?.id) || typeof raw?.name!=="string" || !raw.name.trim()) return null;
  return {id:raw.id.toLowerCase(),name:raw.name.trim().slice(0,100),avatar:safeAvatar(raw.avatar),followers:int(raw.followers)?raw.followers:null};
}
function register(raw) {
  const c=channel(raw);
  if (c) records.set(c.id,c);
  return c?.id ?? null;
}
function normalize(raw) {
  const d=raw && typeof raw==="object" ? raw : {};
  const manual=[];
  if (Array.isArray(d.manual)) for (const v of d.manual.slice(0,limit-1)) {
    const c=channel(v);
    if (c && !manual.some(x=>x.id===c.id)) manual.push(c);
  }
  return {enabled:bool(d.enabled,defaults.enabled),auto:bool(d.auto,defaults.auto),manual,
    box:settingsNumber(d.box,defaults.box),whole:settingsNumber(d.whole,defaults.whole)};
}
function readState() {
  try {return normalize(JSON.parse(localStorage.getItem(storageKey)));} catch (_) {return normalize(null);}
}
let state=readState(), own=null, party=[], partyKnown=false, rosterReady=false, rosterProblem=false;
let filter="all", searchResult=null, searchText="", searchBusy=false, messageRows=[], seq=0, feedScope="", feedProblem=false;
let statusByChannel=Object.create(null), feedGeneration=0;
state.manual.forEach(register);
function sourceKinds(id) {
  if (id===own) return ["내 채널"];
  return [...(state.auto && party.includes(id)?["파티원"]:[]),...(state.manual.some(c=>c.id===id)?["직접 추가"]:[])];
}
function allSelected() {
  return [...new Set([own,...state.manual.map(x=>x.id),...(state.auto?party:[])].filter(Boolean))];
}
function active() {
  return state.enabled && own ? allSelected().slice(0,limit) : [];
}
function syncFeedScope() {
  const ids=active();
  const key=ids.join(",");
  if (key===feedScope) return ids;
  feedScope=key;
  feedGeneration++;
  messageRows=messageRows.filter(m=>ids.includes(m.channelId));
  statusByChannel=Object.create(null);
  feedProblem=false;
  return ids;
}
function el(tag,content,classes) {
  const node=document.createElement(tag);
  if (content!=null) node.textContent=content;
  if (classes) node.className=classes;
  return node;
}
function button(label,fn) {
  const b=el("button",label);
  b.type="button"; b.onclick=fn; return b;
}
function avatar(id) {
  const c=records.get(id);
  const fallback=el("span",Array.from(c.name)[0],"avatar avatar-fallback");
  fallback.setAttribute("aria-hidden","true");
  if (!c.avatar) return fallback;
  const img=el("img",null,"avatar");
  img.alt=""; img.referrerPolicy="no-referrer";
  img.addEventListener("error",()=>img.replaceWith(fallback),{once:true});
  img.src=c.avatar;
  return img;
}
function rowFor(id,caption) {
  const c=records.get(id), row=el("li",null,"channel-row"+(id===own?" mine":""));
  const info=el("div",null,"channel-info");
  info.append(el("strong",c.name),el("small",caption));
  row.append(avatar(id),info);
  return row;
}
function setText(id, value) {
  if ($(id).textContent!==value) $(id).textContent=value;
}
function renderSettings() {
  $("channel-settings").hidden=!state.enabled;
  for (const k of ["enabled","auto"]) {
    setText(k,state[k]?"켜짐":"꺼짐");
    $(k).setAttribute("aria-checked",String(state[k]));
  }
  const ids=active(), roster=$("roster");
  const oldFocus=document.activeElement?.dataset?.removeChannel;
  setText("count",ids.length+"개");
  roster.replaceChildren(...ids.map(id=>{
    const c=records.get(id);
    const row=rowFor(id,sourceKinds(id).join(" · "));
    row.append(el("span",labels[statusByChannel[id]]??"확인 중","label"));
    if (id!==own && state.manual.some(x=>x.id===id)) {
      const b=button("빼기",()=>{
        state.manual=state.manual.filter(v=>v.id!==id);
        searchText=party.includes(id)&&state.auto ? "직접 추가를 해제했어요. 파티 동안은 목록에 남아요." : c.name+" 채널을 뺐어요.";
        save();
        $("query").focus();
      });
      b.dataset.removeChannel=id;
      b.setAttribute("aria-label",c.name+" 직접 추가 해제");
      row.append(b);
    }
    return row;
  }));
  if (oldFocus) Array.from(roster.querySelectorAll("button")).find(x=>x.dataset.removeChannel===oldFocus)?.focus();
  setText("roster-state",!rosterReady?"채널을 확인하고 있어요."
    : !own?"치지직 독에서 사용할 계정을 먼저 선택해 주세요."
    : rosterProblem||!partyKnown?"파티를 확인하지 못했어요. 이전에 확인한 목록은 유지해요."
    : state.auto && allSelected().length>limit?"최대 4개 채널을 볼 수 있어요. 직접 추가한 채널을 우선 표시해요.":"");
  for (const [id,key] of [["box","box"],["window","whole"]]) {
    $(id+"-opacity").value=state[key];
    $(id+"-value").value=state[key]+"%";
  }
  $("opacity-warning").hidden=state.box<80;
}
function renderResults() {
  const root=$("results"); root.replaceChildren();
  setText("feedback",searchText);
  $("find").disabled=searchBusy;
  if (!searchResult?.length) return;
  const list=el("ul",null,"result-list");
  for (const id of searchResult) {
    const c=records.get(id);
    const saved=state.manual.some(x=>x.id===id);
    const desc=int(c.followers)?"팔로워 "+c.followers.toLocaleString("ko-KR")+"명":"팔로워 수 미확인";
    const row=rowFor(id,desc);
    const b=button(id===own?"내 채널":saved?"추가됨":"추가",()=>{
      if (state.manual.length>=limit-1) {
        searchText="직접 추가는 최대 3개예요. 기존 채널을 먼저 빼 주세요."; renderResults(); return;
      }
      state.manual.push(c);
      searchText=c.name+" 채널을 추가했어요.";
      save();
      $("query").focus();
    });
    b.disabled=id===own||saved;
    b.setAttribute("aria-label",c.name+" 직접 추가");
    row.append(b); list.append(row);
  }
  root.append(el("p","채널 검색 결과","result-heading"),list);
}
let lastFilterKey="";
function renderChat() {
  const ids=active();
  document.body.classList.toggle("collab-disabled",overlay && !state.enabled);
  if (filter!=="all"&&!ids.includes(filter)) filter="all";
  const list=!overlay && ids.length>1?["all",...ids]:[];
  const filterKey=JSON.stringify([filter,list.map(id=>[id,records.get(id)?.name])]);
  if (filterKey!==lastFilterKey) {
    lastFilterKey=filterKey;
    $("filters").replaceChildren(...list.map(id=>{
      const b=button(id==="all"?"전체":records.get(id).name,()=>{
        filter=id; renderChat(); $("filters").querySelector('[aria-pressed=true]')?.focus();
      });
      b.setAttribute("aria-pressed",String(id===filter));
      return b;
    }));
    $("filters").hidden=!list.length;
  }
  const output=$("messages"), stage=$("stage");
  const visible=messageRows.filter(m=>ids.includes(m.channelId) && (filter==="all"||m.channelId===filter));
  const nearEnd=stage.scrollHeight-stage.clientHeight-stage.scrollTop<36;
  const previous=stage.scrollTop;
  const frag=document.createDocumentFragment();
  for (const m of visible) {
    const id=m.channelId;
    const tone=id===own?"teal":palette[1+ids.filter(key=>key!==own).indexOf(id)];
    const row=el("li",null,"message tone-"+tone);
    const label=el("span",records.get(id).name,"channel-label");
    if (id===own) label.append(el("span","내 채널","mine-label"));
    row.append(label,el("span",m.nickname,"nickname"),document.createTextNode(m.content));
    frag.append(row);
  }
  output.replaceChildren(frag);
  if (nearEnd) stage.scrollTop=stage.scrollHeight;
  else stage.scrollTop=previous;
  stage.style.setProperty("--box-alpha",String((100-state.box)/100));
  stage.style.setProperty("--window-alpha",String((100-state.whole)/100));
  let detail="";
  if (!state.enabled) detail=overlay?"":"합방 채팅이 꺼져 있어요.";
  else if (!own) detail=rosterReady?"치지직 독에서 사용할 계정을 먼저 선택해 주세요.":"채널을 확인하고 있어요.";
  else if (feedProblem) detail="채팅 연결을 확인하지 못했어요. 다시 연결하고 있어요.";
  else if (!visible.length) {
    const states=(filter==="all"?ids:[filter]).map(id=>statusByChannel[id]);
    detail=states.includes("connected")?(overlay?"":"새 채팅을 기다리고 있어요.")
      : states.length && states.every(x=>x==="authorization_required")?"채널의 채팅 읽기 권한이 필요해요.":"채팅 연결을 확인하고 있어요.";
  }
  setText("feed-state",detail);
}
function render({results=false}={}) {
  syncFeedScope();
  if (!reader) {renderSettings(); if (results) renderResults();}
  renderChat();
}
let settingsWriteTimer, settingsWrite=null, settingsDirty=false, settingsReading=false;
let settingsVersion=0, pendingSettings=null;
function writeLocal(current) {
  try {localStorage.setItem(storageKey,JSON.stringify(current));} catch (_) {}
}
function save() {
  settingsVersion++;
  writeLocal(state);
  pendingSettings=normalize(state);
  settingsDirty=true;
  clearTimeout(settingsWriteTimer);
  settingsWriteTimer=setTimeout(writeSettings,220);
  render({results:true});
}
async function writeSettings() {
  if (settingsWrite) return settingsWrite;
  if (!settingsDirty || !pendingSettings) return true;
  const revision=settingsVersion, payload=pendingSettings;
  settingsWrite=(async()=>{
    try {
      await request("/collab-chat/settings",{method:"PUT",body:payload,signal:AbortSignal.timeout(5000),parse:false});
      if (revision===settingsVersion) settingsDirty=false;
      return true;
    } catch (_) {
      // Keep this surface's last local choice until the Dock is reachable.
      return false;
    } finally {settingsWrite=null;}
  })();
  const success=await settingsWrite;
  return success && revision!==settingsVersion ? writeSettings() : success;
}
async function readSettings() {
  if (settingsReading || settingsWrite || settingsDirty) {
    if (settingsDirty && !settingsWrite) void writeSettings();
    return;
  }
  settingsReading=true;
  const revision=settingsVersion;
  try {
    const result=await request("/collab-chat/settings",{signal:AbortSignal.timeout(5000)});
    if (revision!==settingsVersion || settingsDirty) return;
    const next=normalize(result);
    if (JSON.stringify(next)===JSON.stringify(state)) return;
    state=next;
    state.manual.forEach(register);
    writeLocal(state);
    render({results:true});
  } catch (_) {
    // The app may be stopping or the settings route may be unavailable.
  } finally {settingsReading=false;}
}
async function request(path,{body,parse=true,...options}={}) {
  const response=await fetch(path,{...options,headers:body?{...headers,"Content-Type":"application/json"}:headers,cache:"no-store",...(body?{body:JSON.stringify(body)}:{})});
  if (!response.ok) {
    let message="";
    try {message=(await response.json())?.message||"";} catch (_) {}
    throw new Error(typeof message==="string"?message.slice(0,180):"");
  }
  return parse ? response.json() : undefined;
}
let rosterBusy=false, feedBusy=false;
async function getRoster() {
  if (rosterBusy) return;
  rosterBusy=true;
  try {
    const result=await request("/collab-chat/roster",{signal:AbortSignal.timeout(7000)});
    const before=own;
    own=register(result.own);
    if (before!==own) { party=[]; messageRows=[]; seq=0; filter="all"; }
    partyKnown=result.partyKnown===true;
    if (partyKnown) party=[...new Set((Array.isArray(result.party)?result.party.slice(0,64):[]).map(register).filter(id=>id&&id!==own))];
    rosterProblem=false;
  } catch (_) {
    rosterProblem=true;
  } finally {
    rosterBusy=false; rosterReady=true; render();
  }
}
async function getFeed() {
  if (feedBusy) return;
  const ids=syncFeedScope(), generation=feedGeneration;
  if (!ids.length) return;
  feedBusy=true;
  try {
    const result=await request("/collab-chat/feed",{method:"POST",body:{channels:ids,after:seq},signal:AbortSignal.timeout(5000)});
    if (generation!==feedGeneration) return;
    const states=Object.create(null);
    for (const id of ids) states[id]=Object.hasOwn(labels,result.states?.[id])?result.states[id]:"connecting";
    const statusChanged=ids.some(id=>states[id]!==statusByChannel[id]), recovered=feedProblem;
    statusByChannel=states; feedProblem=false;
    const rows=(Array.isArray(result.messages)?result.messages:[]).slice(0,300)
      .filter(m=>int(m?.seq)&&m.seq>seq&&ids.includes(m.channelId)&&typeof m.nickname==="string"&&typeof m.content==="string")
      .sort((a,b)=>a.seq-b.seq);
    if (rows.length) {
      messageRows=[...messageRows,...rows].slice(-300);
      seq=rows.at(-1).seq;
    }
    if (rows.length||statusChanged||recovered) render();
  } catch (_) {
    if (generation===feedGeneration && !feedProblem) {feedProblem=true;render();}
  } finally {feedBusy=false;}
}
if (overlay) {
  document.documentElement.classList.add("overlay");
  $("settings").hidden=true;
} else if (reader) {
  document.body.classList.add("window");
  setText("chat-kicker","새 창");
  $("settings").hidden=true;
  $("readonly-note").hidden=false;
  const native=window.chrome?.webview;
  if (native && typeof native.postMessage==="function") {
    const pin=$("native-pin");
    window.__updateTopmostUI=value=>{
      pin.setAttribute("aria-pressed",String(Boolean(value)));
      pin.textContent=value?"항상 위: 켜짐":"항상 위: 꺼짐";
    };
    pin.hidden=false;
    pin.onclick=()=>native.postMessage("toggle-topmost");
    native.postMessage("get-topmost-state");
  }
} else {
  const switchTab=looks=>{
    $("basic").hidden=looks; $("looks").hidden=!looks;
    $("basic-tab").setAttribute("aria-pressed",String(!looks));
    $("looks-tab").setAttribute("aria-pressed",String(looks));
  };
  $("enabled").onclick=()=>{state.enabled=!state.enabled; save();};
  $("auto").onclick=()=>{state.auto=!state.auto; save();};
  $("basic-tab").onclick=()=>switchTab(false);
  $("looks-tab").onclick=()=>switchTab(true);
  $("search").addEventListener("submit",async event=>{
    event.preventDefault();
    const query=$("query").value.trim();
    if (!query||searchBusy) return;
    searchBusy=true; searchResult=null; searchText="채널을 찾고 있어요."; renderResults();
    try {
      const result=await request("/collab-chat/search?"+new URLSearchParams({q:query}),{signal:AbortSignal.timeout(8500)});
      searchResult=[...new Set((Array.isArray(result.channels)?result.channels.slice(0,12):[]).map(register).filter(Boolean))];
      searchText=searchResult.length?"":"채널을 찾지 못했어요. 치지직 링크나 채널 ID로 다시 찾아보세요.";
    } catch (e) {searchText=e.message||"채널을 찾지 못했어요. 잠시 후 다시 시도해 주세요.";}
    finally {searchBusy=false; renderResults();}
  });
  for (const [id,key] of [["box","box"],["window","whole"]]) {
    $(id+"-opacity").oninput=e=>{state[key]=Number(e.target.value);save();};
  }
  $("reset").onclick=()=>{state.box=defaults.box;state.whole=defaults.whole;save();};
  for (const [id,target,label] of [["popout","window","새 창"],["open-overlay","overlay","오버레이"]]) {
    $(id).onclick=async()=>{
      if (!state.enabled && target==="overlay") {
        setText("popout-status","합방 채팅을 먼저 켜 주세요.");
        return;
      }
      $("popout").disabled=true; $("open-overlay").disabled=true;
      setText("popout-status",label+"를 열고 있어요.");
      try {
        clearTimeout(settingsWriteTimer);
        if (!await writeSettings() && target==="overlay") {
          setText("popout-status","설정을 저장하지 못했어요. 다시 눌러 주세요.");
          return;
        }
        // An edit made while saving must also reach the isolated overlay profile.
        if (settingsDirty && !await writeSettings() && target==="overlay") {
          setText("popout-status","설정을 저장하지 못했어요. 다시 눌러 주세요.");
          return;
        }
        await request("/collab-chat-webview?view="+target,{method:"POST"});
        setText("popout-status",label+"로 열었어요.");
      } catch (_) {setText("popout-status",label+"를 열지 못했어요. 다시 눌러 주세요.");}
      finally {$("popout").disabled=false; $("open-overlay").disabled=false;}
    };
  }
}
window.addEventListener("storage",e=>{
  if (!settingsDirty && (e.key===storageKey||e.key===null)) {state=readState();state.manual.forEach(register);render({results:true});}
});
document.body.hidden=false;
render();
void Promise.all([getRoster(),readSettings()]).then(getFeed);
setInterval(readSettings,4000);
setInterval(getRoster,8000);
setInterval(getFeed,1100);
