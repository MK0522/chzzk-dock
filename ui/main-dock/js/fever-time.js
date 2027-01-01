// Display-only Fever management. Official requests go through the account-guarded local backend.
window.feverTime = (() => {
  const $ = id => document.getElementById(id);
  const card = $('fever-status');
  if (!card) return {};
  const settingPanel = $('modal-dsetting-fever'), settingButton = $('btn-dsetting-fever');
  const threshold = $('fever-threshold'), cooltime = $('fever-cooltime'), apply = $('fever-setting-apply');
  const statuses = { IDLE: '발동 대기', COLLECTING: '모이는 중', RUNNING: '진행 중', IN_COOLTIME: '재발동 대기' };
  const id = () => typeof userChannelId === 'string' ? userChannelId : '';
  const fmt = n => Number(n).toLocaleString('ko-KR');
  const validNumber = n => typeof n === 'number' && Number.isFinite(n) && n >= 0;
  const integer = (value,min,max) => (typeof value === 'number' || typeof value === 'string' && value.trim() !== '') && Number.isInteger(Number(value)) && Number(value)>=min && Number(value)<=max;
  let channel = '', epoch = 0, section = null, deadline = 0, expired = false, nextPoll = 0;
  let statusPending = null, eventTimer = null;
  let setting = null, settingOpen = false;
  let settingTicket = 0, settingBusy = false;

  const current = (ch, seq) => !!ch && ch===channel && ch===id() && seq===epoch;
  const visible = () => !!channel && !document.hidden && !card.hidden && card.getClientRects().length > 0 && !document.querySelector('.settings-panel.open');
  const metric = (name,text) => {
    const el = $(name); el.hidden = !text; el.textContent = text || '';
  };

  function reset() {
    epoch++; channel = ''; section = null; deadline = nextPoll = 0; expired = false; statusPending = null;
    clearTimeout(eventTimer); eventTimer = null;
    settingTicket++; settingBusy = false;
    setting = null;
    closeSetting(false); settingButton.disabled=true;
    threshold.value = cooltime.value = '';
    $('fever-setting-feedback').textContent = '';

    card.hidden = true; card.removeAttribute('data-state');
    $('fever-status-label').textContent = '확인 중'; $('fever-status-data').hidden = true;
    $('fever-status-refresh').disabled = false;
    renderSetting();
  }
  function syncChannel() {
    const ch = id();
    if (ch === channel) return;
    reset(); channel = ch; card.hidden = !ch; settingButton.disabled=!ch;
  }

  function renderSection() {
    const status = section?.status;
    if (!Object.hasOwn(statuses,status||'')) {
      card.removeAttribute('data-state'); $('fever-status-data').hidden = true;
      return;
    }
    card.dataset.state = status; $('fever-status-label').textContent = statuses[status];
    const active = status === 'COLLECTING' || status === 'RUNNING';
    const count = section.activationUserCount, goal = section.threshold;
    metric('fever-count', status==='COLLECTING' && validNumber(count) && validNumber(goal) ? '인원 '+fmt(count)+' / '+fmt(goal)+'명' : '');
    metric('fever-level', status==='RUNNING' && validNumber(section.nextLevel) ? '다음 레벨 '+fmt(section.nextLevel) : '');
    metric('fever-cheese', active && validNumber(section.collectedCheeseAmount) ? '후원 '+fmt(section.collectedCheeseAmount)+' 치즈' : '');
    metric('fever-subscriptions', active && validNumber(section.collectedSubscriptionAmount) ? '구독 '+fmt(section.collectedSubscriptionAmount) : '');
    metric('fever-best', validNumber(section.channelBestLevel) ? (section.channelBestLevel>0?'최고 레벨 '+fmt(section.channelBestLevel):'최고 레벨 기록 없음') : Object.hasOwn(section,'channelBestLevel')&&section.channelBestLevel==null?'최고 레벨 기록 없음':'');
    renderCountdown();
    $('fever-status-data').hidden = !Array.from($('fever-status-data').children).some(el => !el.hidden);
  }
  function renderCountdown() {
    if (!section || section.status==='IDLE' || !deadline) { metric('fever-countdown',''); return; }
    const sec = Math.max(0,Math.ceil((deadline-Date.now())/1000));
    const pad = n => String(n).padStart(2,'0');
    const h = Math.floor(sec/3600), minutes = Math.floor(sec/60)%60;
    const value = section.status==='IN_COOLTIME' ? h+':'+pad(minutes)+':'+pad(sec%60) : pad(Math.floor(sec/60))+':'+pad(sec%60);
    metric('fever-countdown','남은 시간 '+value);
    // Like Studio, reconcile once after the server-provided deadline, not every second.
    if (!expired && Date.now() >= deadline+1000 && visible()) { expired=true; refreshStatus(true); }
  }
  async function refreshStatus(force=false) {
    syncChannel(); if (!visible() || statusPending) return;
    const ch=channel, seq=epoch, request={};
    statusPending=request; nextPoll=Date.now()+60000; $('fever-status-refresh').disabled=true;
    try {
      const res=await chzzkApi.getFeverSection(ch,force===true);
      if (!res.ok) throw new Error('section');
      const data=await res.json();
      if (!current(ch,seq)) return;
      if (!Object.hasOwn(statuses,data?.status||'')) throw new Error('invalid state');
      section=data;
      const remaining=section.remainingDurationMilli;
      deadline=validNumber(remaining)&&remaining>0?Date.now()+remaining:0;expired=false;
      renderSection();
    } catch {
      if (current(ch,seq)) { section=null; deadline=0; $('fever-status-label').textContent='조회 실패'; renderSection(); }
    } finally {
      if (statusPending===request) { statusPending=null; $('fever-status-refresh').disabled=false; }
    }
  }
  function tick() {
    syncChannel();if (!visible()) return;
    renderCountdown();
    if (!statusPending && Date.now() >= nextPoll) refreshStatus();
  }
  $('fever-status-refresh').addEventListener('click',()=>refreshStatus(true));
  document.addEventListener('visibilitychange',tick);
  window.addEventListener('dock-channel-ready',tick);
  setInterval(tick,1000);

  function renderSetting() {
    const enabled=!!setting && !settingBusy;
    threshold.disabled=cooltime.disabled=!enabled;
    apply.disabled=!enabled || !integer(threshold.value,2,25) || !integer(cooltime.value,1,8) ||
      (Number(threshold.value)===setting?.threshold && Number(cooltime.value)===setting?.cooltimeHours);
  }
  async function loadSetting() {
    syncChannel(); if (!channel || !settingOpen) return;
    const ch=channel,seq=epoch,ticket=++settingTicket;
    setting=null;settingBusy=true;threshold.value=cooltime.value='';
    $('fever-setting-feedback').textContent='불러오는 중…'; renderSetting();
    try {
      const res=await chzzkApi.getFeverSetting(ch);if(!res.ok)throw new Error('setting');
      const data=await res.json();
      if(!current(ch,seq)||ticket!==settingTicket||!settingOpen)return;
      if(!integer(data?.threshold,2,25)||!integer(data?.cooltimeHours,1,8))throw new Error('invalid setting');
      setting={threshold:Number(data.threshold),cooltimeHours:Number(data.cooltimeHours)};
      threshold.value=setting.threshold;cooltime.value=setting.cooltimeHours;

      $('fever-setting-feedback').textContent='';
    }catch{if(current(ch,seq)&&ticket===settingTicket)$('fever-setting-feedback').textContent='불러오지 못했어요. 닫았다 다시 열어 주세요.';}
    finally{if(current(ch,seq)&&ticket===settingTicket){settingBusy=false;renderSetting();}}
  }
  function closeSetting(focus=true) {
    settingOpen=false;settingTicket++;settingBusy=false;
    settingPanel.classList.add('hidden');
    if(focus)settingButton.focus();
  }
  async function openSetting() {
    syncChannel();
    if(!channel || settingOpen || (typeof checkLoginGuard==='function'&&!checkLoginGuard('피버타임 설정')))return;
    settingOpen=true;settingPanel.classList.remove('hidden');
    settingPanel.querySelector('.x').focus();
    await loadSetting();
  }
  settingButton.addEventListener('click',openSetting);
  settingPanel.querySelector('.x').addEventListener('click',()=>{if(!settingBusy)closeSetting();});
  settingPanel.addEventListener('click',e=>{if(e.target===settingPanel&&!settingBusy)closeSetting();});
  settingPanel.addEventListener('keydown',e=>{
    if(e.key==='Escape'){e.stopPropagation();if(!settingBusy)closeSetting();return;}
    if(e.key!=='Tab')return;
    const available=[...settingPanel.querySelectorAll('select:enabled,input:enabled,button:enabled')].filter(el=>el.getClientRects().length);
    if(e.target===(e.shiftKey?available[0]:available.at(-1))){e.preventDefault();(e.shiftKey?available.at(-1):available[0])?.focus();}
  });
  $('fever-chat-link').addEventListener('click',()=>{if(!settingBusy){closeSetting(false);openDonationModal('chat');}});
  threshold.addEventListener('change',renderSetting);cooltime.addEventListener('change',renderSetting);
  $('fever-setting-form').addEventListener('submit',async e=>{
    e.preventDefault();renderSetting();if(apply.disabled||!setting)return;
    const ch=channel,seq=epoch,ticket=settingTicket;
    const payload={threshold:Number(threshold.value),cooltimeHours:Number(cooltime.value)};
    if(!current(ch,seq))return;
    settingBusy=true;renderSetting();$('fever-setting-feedback').textContent='적용 중…';
    try{
      const res=await chzzkApi.saveFeverSetting(payload,ch);if(!res.ok)throw new Error('save');
      if(!current(ch,seq)||ticket!==settingTicket)return;
      setting=payload;$('fever-setting-feedback').textContent='적용했어요.';
    }catch{if(current(ch,seq)&&ticket===settingTicket)$('fever-setting-feedback').textContent='적용하지 못했어요. 다시 시도해 주세요.';}
    finally{if(current(ch,seq)&&ticket===settingTicket){settingBusy=false;renderSetting();}}
  });

  const popover=$('popover-donations');
  new MutationObserver(()=>{if(popover.classList.contains('hidden'))closeSetting(false);}).observe(popover,{attributes:true,attributeFilter:['class']});
  function onEvent(data) {
    if(data?.channelId!==channel||!current(channel,epoch))return;
    if(!visible())return;
    if(data.kind!=='fever-state'&&!String(data.item?.newsFeedType||'').startsWith('FEVERTIME_'))return;
    clearTimeout(eventTimer);eventTimer=setTimeout(()=>{eventTimer=null;refreshStatus();},250);
  }
  tick();return {reset,onEvent};
})();
