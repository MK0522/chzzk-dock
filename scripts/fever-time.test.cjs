const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync('ui/main-dock/js/fever-time.js','utf8');
const flush=()=>new Promise(resolve=>setImmediate(resolve));
class El {
  constructor(id=''){this.id=id;this.children=[];this.hidden=false;this.disabled=false;this.open=false;this.value='';this.textContent='';this.dataset={};this.handlers={};this.attrs={};this.lookup={};this.classes=new Set();this.classList={contains:v=>this.classes.has(v),add:v=>this.classes.add(v),remove:v=>this.classes.delete(v)};}
  set className(v){this.cls=v;}
  set innerHTML(v){for(const selector of ['.fever-alert-switch>span','input','select','button','.fever-sound'])this.lookup[selector]=new El();}
  querySelector(key){return this.lookup[key]||(this.lookup[key]=new El());}
  focus(){}
  append(...nodes){this.children.push(...nodes);}
  replaceChildren(...nodes){this.children=nodes;}
  addEventListener(event,fn){this.handlers[event]=fn;}
  emit(event){return this.handlers[event]?.({preventDefault(){}});}
  setAttribute(k,v){this.attrs[k]=v;}
  removeAttribute(k){delete this.attrs[k];}
  getClientRects(){return this.hidden?[]:[{}];}
}
function harness(overrides={}){
  const nodes=new Map(),wHandlers={},dHandlers={},timers=new Map(),calls=[],audio=[];
  let now=1000,seq=0,interval,overlay=false;
  const $=id=>{if(!nodes.has(id))nodes.set(id,new El(id));return nodes.get(id);};
  for(const suffix of ['count','countdown','level','cheese','subscriptions','best'])$('fever-status-data').append($('fever-'+suffix));
  $('fever-status').hidden=true;$('fever-minimum').hidden=true;
  const wrap=(name,value)=>(...args)=>{calls.push([name,...args]);return Promise.resolve({ok:true,json:async()=>typeof value==='function'?value(...args):value});};
  const sound='https://ssl.pstatic.net/static/nng/glive/audio/example.mp3';
  const api={
    getFeverSection:wrap('section',{status:'COLLECTING',remainingDurationMilli:5000,activationUserCount:3,threshold:5,collectedCheeseAmount:100,collectedSubscriptionAmount:2,channelBestLevel:2}),
    getFeverSetting:wrap('setting',{threshold:5,cooltimeHours:2,chatMinCurrencyPayAmount:1000}),saveFeverSetting:wrap('save',{}),
    getFeverAlert:wrap('alert',{activationAlertActive:true,levelAchievedAlertActive:false,bestLevelAlertActive:false,activationAlertSoundUrl:sound,alertVolume:50}),
    getFeverSounds:wrap('sounds',{defaultAlertSoundList:[{name:'safe',url:sound},{name:'unsafe',url:'https://evil.invalid/a'}]}),patchFeverAlert:wrap('patch',{}),...overrides
  };
  const context={window:{addEventListener:(e,fn)=>wHandlers[e]=fn},
    document:{hidden:false,getElementById:$,createElement:()=>new El(),querySelector:()=>overlay?{}:null,addEventListener:(e,fn)=>dHandlers[e]=fn},
    userChannelId:'A',chzzkApi:api,URL,console,Date:{now:()=>now},
    setInterval:fn=>{interval=fn;return 1;},setTimeout:(fn)=>{timers.set(++seq,fn);return seq;},clearTimeout:k=>timers.delete(k),
    MutationObserver:class{observe(){}},Audio:class{constructor(url){audio.push(url);}pause(){}play(){return Promise.resolve();}}
  };
  vm.createContext(context);vm.runInContext(source,context);
  return {$,calls,context,sound,audio,advance:n=>{now+=n;interval();},active:v=>{overlay=!v;},timers:()=>{for(const [id,fn] of [...timers]){timers.delete(id);fn();}},ready:()=>wHandlers['dock-channel-ready']?.()};
}
const count=(h,name)=>h.calls.filter(c=>c[0]===name).length;

test('status uses active view, actual fields, local countdown and one expiry refresh',async()=>{
  const h=harness();await flush();
  assert.equal(count(h,'section'),1);assert.match(h.$('fever-count').textContent,/3 \/ 5/);
  assert.match(h.$('fever-best').textContent,/2/);assert.match(h.$('fever-countdown').textContent,/00:05/);
  h.advance(1000);await flush();assert.equal(count(h,'section'),1);
  assert.match(h.$('fever-countdown').textContent,/00:04/);
  h.active(false);h.advance(61000);await flush();assert.equal(count(h,'section'),1);
  h.active(true);h.advance(1);await flush();assert.equal(count(h,'section'),2);assert.equal(h.calls.at(-1)[2],true);
  h.context.window.feverTime.onEvent({channelId:'wrong',kind:'fever-state'});h.timers();await flush();assert.equal(count(h,'section'),2);
  h.context.window.feverTime.onEvent({channelId:'A',kind:'fever-state'});h.context.window.feverTime.onEvent({channelId:'A',item:{newsFeedType:'FEVERTIME_ENDED'}});h.timers();await flush();assert.equal(count(h,'section'),3);
});

test('only expanded settings fetch; both official values validated; stale account response is discarded',async()=>{
  const h=harness();await flush();assert.equal(count(h,'setting'),0);
  h.$('btn-dsetting-fever').emit('click');await flush();
  assert.equal(count(h,'setting'),1);assert.equal(h.$('fever-setting-apply').disabled,true);
  h.$('fever-threshold').value='26';h.$('fever-threshold').emit('change');assert.equal(h.$('fever-setting-apply').disabled,true);
  h.$('fever-threshold').value='7';h.$('fever-threshold').emit('change');assert.equal(h.$('fever-setting-apply').disabled,false);
  await h.$('fever-setting-form').emit('submit');await flush();
  assert.deepEqual(JSON.parse(JSON.stringify(h.calls.find(c=>c[0]==='save').slice(1))),[{threshold:7,cooltimeHours:2},'A']);
  h.context.userChannelId='B';h.ready();await flush();
  assert.equal(h.$('modal-dsetting-fever').classList.contains('hidden'),true);assert.equal(h.$('fever-threshold').value,'');assert.equal(h.$('fever-threshold').disabled,true);
});

test('official activation and cooldown selects offer only allowed choices and save changed values once',async()=>{
  const html=fs.readFileSync('ui/main-dock/index.html','utf8');
  for(const [id,min,max,suffix] of [['fever-threshold',2,25,'명 이상'],['fever-cooltime',1,8,'시간']]){
    const select=html.match(new RegExp('<select id="'+id+'"[^>]*>([\\s\\S]*?)</select>'))?.[1];
    assert.ok(select);
    const options=[...select.matchAll(/<option value="(\d+)">([^<]+)<\/option>/g)].map(m=>[Number(m[1]),m[2]]);
    assert.deepEqual(options,Array.from({length:max-min+1},(_,i)=>[min+i,(min+i)+suffix]));
  }
  assert.match(html,/id="fever-setting-apply"[^>]*>완료<\/button>/);
  const h=harness();await flush();h.$('btn-dsetting-fever').emit('click');await flush();
  const select=(id,v)=>{h.$(id).value=String(v);h.$(id).emit('change');};
  select('fever-threshold',2);select('fever-cooltime',1);
  assert.equal(count(h,'save'),0);assert.equal(h.$('fever-setting-apply').disabled,false);
  await h.$('fever-setting-form').emit('submit');await flush();
  assert.deepEqual(JSON.parse(JSON.stringify(h.calls.find(c=>c[0]==='save').slice(1))),[{threshold:2,cooltimeHours:1},'A']);
  assert.equal(h.$('fever-setting-apply').disabled,true);
  select('fever-threshold',25);select('fever-cooltime',8);
  await h.$('fever-setting-form').emit('submit');await flush();
  assert.deepEqual(JSON.parse(JSON.stringify(h.calls.filter(c=>c[0]==='save').at(-1).slice(1))),[{threshold:25,cooltimeHours:8},'A']);
  select('fever-cooltime',9);await h.$('fever-setting-form').emit('submit');
  select('fever-threshold',1);select('fever-cooltime',8);await h.$('fever-setting-form').emit('submit');
  assert.equal(count(h,'save'),2);
});

test('Fever management has only activation settings and existing chat donation shortcut; no panel alert reads',async()=>{
  const html=fs.readFileSync('ui/main-dock/index.html','utf8'),config=html.match(/<main id="fever-config"[\s\S]*?<\/main>/)?.[0];
  assert.ok(config);assert.match(config,/피버타임 발동 설정/);assert.match(config,/채팅 후원에 설정된 최소 후원 금액이 적용됩니다\./);assert.match(config,/id="fever-chat-link"/);
  assert.doesNotMatch(config,/fever-alert-panel|fever-minimum|fever-alert-volume|type="checkbox"/);
  const h=harness();await flush();h.$('btn-dsetting-fever').emit('click');await flush();
  h.context.window.feverTime.onEvent({kind:'fever-alert',channelId:'A',item:{alertVolume:70}});await flush();
  assert.equal(count(h,'setting'),1);assert.equal(count(h,'alert'),0);assert.equal(count(h,'sounds'),0);assert.equal(count(h,'patch'),0);
});

test('remote volume uses only a targeted read on open and one final PATCH, disabled when all alerts are off',async()=>{
  const slider=new El('remote-fever-volume'),label=new El('remote-fever-volume-label'),calls=[],toasts=[];
  let active=true;
  const context={window:{},document:{getElementById:id=>id===slider.id?slider:label},userChannelId:'A',
    showToast:(...args)=>toasts.push(args),chzzkApi:{
      getFeverAlert:ch=>{calls.push(['read',ch]);return Promise.resolve({ok:true,json:async()=>({activationAlertActive:active,levelAchievedAlertActive:false,bestLevelAlertActive:false,alertVolume:45})});},
      patchFeverAlert:(payload,ch)=>{calls.push(['write',payload,ch]);return Promise.resolve({ok:true});}
    }};
  vm.createContext(context);vm.runInContext(fs.readFileSync('ui/main-dock/js/fever-remote.js','utf8'),context);
  assert.equal(calls.length,0);await context.window.feverRemote.open();
  assert.equal(slider.disabled,false);assert.equal(label.textContent,'45%');
  slider.value='60';slider.emit('input');slider.value='72';slider.emit('input');
  assert.equal(calls.length,1);assert.equal(label.textContent,'72%');
  await slider.emit('change');assert.deepEqual(JSON.parse(JSON.stringify(calls.at(-1))),['write',{alertVolume:72},'A']);
  await slider.emit('change');assert.equal(calls.length,2);
  context.window.feverRemote.close();active=false;await context.window.feverRemote.open();assert.equal(slider.disabled,true);
  slider.value='90';await slider.emit('change');assert.equal(calls.length,3);
  context.window.feverRemote.onEvent({kind:'fever-alert',channelId:'wrong',item:{activationAlertActive:true,alertVolume:99}});assert.equal(slider.disabled,true);
  context.window.feverRemote.onEvent({kind:'fever-alert',channelId:'A',item:{activationAlertActive:true,alertVolume:20}});
  assert.equal(slider.disabled,false);assert.equal(label.textContent,'20%');assert.equal(calls.length,3);
});

test('late settings response after account switch cannot populate fields',async()=>{
  let resolve;
  const h=harness({getFeverSetting:()=>new Promise(r=>{resolve=r;})});await flush();
  h.$('btn-dsetting-fever').emit('click');
  h.context.userChannelId='B';h.ready();await flush();
  resolve({ok:true,json:async()=>({threshold:25,cooltimeHours:8})});await flush();
  assert.equal(h.$('modal-dsetting-fever').classList.contains('hidden'),true);assert.equal(h.$('fever-threshold').value,'');assert.equal(h.$('fever-threshold').disabled,true);
});
