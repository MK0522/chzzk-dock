(value) => {
  const bridge = window.chrome?.webview;
  if (window.top !== window || location.protocol !== 'http:' || location.hostname !== '127.0.0.1' ||
      location.pathname !== '/collab-chat/renderer' || !bridge?.postMessage) return;

  function initPublicCollab() {
    const make = (tag, cls, label) => {
      const el = document.createElement(tag);
      if (cls) el.className = cls;
      if (label) el.textContent = label;
      return el;
    };
    // Only the native, dedicated collaboration overlay injects this script.
    const host = make('div'); host.id = 'dock-public-collab';
    const scope = host.attachShadow({mode:'closed'});
    const docStyle = make('style');
    docStyle.textContent='html,body{margin:0;background:transparent;overflow:hidden}#dock-public-collab{display:block;position:fixed;inset:0;pointer-events:none}';
    document.head.append(docStyle);
    document.documentElement.classList.add('dock-collab-view');
    const css = make('style');
    css.textContent = [
      '*{box-sizing:border-box} [hidden]{display:none!important}',
      '.panel{background:rgba(13,16,19,var(--whole,0))}',
      '.feed{flex:1;min-height:0;overflow:auto;display:flex;flex-direction:column;align-items:stretch;gap:4px;padding:4px;pointer-events:auto;scrollbar-width:thin;overflow-anchor:auto;font-size:calc(14px * var(--scale,1))}.feed::before{content:"";flex:none;margin-top:auto}',
      '.row{flex:none;border-radius:7px;border-inline-start:3px solid color-mix(in srgb,var(--tint) calc(var(--outline-alpha,1) * 100%),transparent);padding:4px 7px;background:color-mix(in srgb,var(--box-color) calc(var(--box,.82) * 100%),transparent);overflow-wrap:anywhere;text-shadow:0 1px 2px rgba(17,17,17,calc(var(--text-shadow-alpha,1) * var(--text-alpha,1)))}',
      '.badge{font-size:.82em;color:color-mix(in srgb,var(--tint) calc(var(--text-alpha,1) * 100%),transparent);margin-inline-end:6px}.panel[data-label=above] .badge{display:block;margin-inline-end:0}.panel[data-label=hidden] .badge{display:none}.who{font-weight:750;margin-inline-end:5px;border-radius:3px;-webkit-box-decoration-break:clone;box-decoration-break:clone;-webkit-text-stroke:0 transparent;text-shadow:none;filter:none}.message{white-space:pre-wrap}',
      '.message{color:var(--msg-color,#edf2f4);-webkit-text-stroke:var(--ink-stroke,2px) var(--ink-outline,#05080a);paint-order:stroke fill;text-shadow:0 0 2px var(--ink-shadow,#000c)}.badge,.name{-webkit-text-stroke:0 transparent;text-shadow:none}',
      '.emote{height:1.45em;width:auto;vertical-align:-0.32em;margin:0 1px;object-fit:contain;-webkit-text-stroke:0;filter:drop-shadow(0 1px 1px rgba(0,0,0,.6));opacity:var(--text-alpha,1)}',
      '.panel.glow .row.recent{position:relative}.panel.glow .row.recent::after{content:"";position:absolute;inset:0;border-radius:inherit;pointer-events:none;border:2px solid color-mix(in srgb,var(--tint) calc(var(--glow-alpha,1) * 100%),transparent);box-shadow:inset 0 0 5px color-mix(in srgb,var(--tint) calc(var(--glow-alpha,1) * 78%),transparent),0 0 5px color-mix(in srgb,var(--tint) calc(var(--glow-alpha,1) * 70%),transparent);opacity:0;animation:dock-chat-arrival 2s ease-out both}@keyframes dock-chat-arrival{0%{opacity:.18}12%,36%{opacity:.95}100%{opacity:0}}@media(prefers-reduced-motion:reduce){.panel.glow .row.recent::after{display:none;animation:none}}',
      '.jump{position:absolute;bottom:8px;inset-inline-end:10px;background:#253c35;color:#d7ffef;pointer-events:auto}.panel.readonly .jump{display:none}',
      '.empty{margin:auto;text-align:center;padding:8px;color:#eee;background:#15181dd9;border-radius:8px}',
      '.panel.readonly .feed{pointer-events:none;scrollbar-width:none}'
    ].join('\n') + `
.panel{height:100%;display:flex;flex-direction:column;pointer-events:none;position:relative;font:500 14px/1.5 "Malgun Gothic",system-ui,sans-serif;color:#edf2f4}
:host-context(html:not([data-overlay-mode])) .panel{background:#17191c}
.bar,.filters,.heading{display:flex;align-items:center;gap:6px;pointer-events:auto;background:#1d1f22;border-bottom:1px solid #35383e}
.bar{height:48px;flex:none;padding:0 9px;position:relative;z-index:2}
.bar strong{white-space:nowrap}.bar small{color:#61efc2;font-weight:700;margin-right:auto;white-space:nowrap}
button{display:flex;align-items:center;justify-content:center;gap:6px;min-height:32px;line-height:1.4;font-family:inherit;font-size:12px;font-weight:650;border:1px solid transparent;border-radius:8px;color:#dde1e6;background:transparent;padding:4px 8px;white-space:nowrap;cursor:pointer}
button:hover,.bar>button{background:#2b2e33}button[aria-pressed=true]{background:#203931;color:#66ffcf}button:focus-visible{outline:2px solid #87fbcb;outline-offset:-2px}
.bar>button:hover{background:#393e44}.bar>button[aria-expanded=true]{border-color:#61efc2}
.pop{position:absolute;right:6px;top:43px;max-height:calc(100vh - 48px);overflow:auto;width:min(258px,96%);padding:9px;background:#202226;border:1px solid #41454d;border-radius:11px;box-shadow:0 8px 24px #0007;display:flex;flex-direction:column;gap:4px}
.pop strong{font-size:12px;padding:3px 6px;color:#bcc2cc}.pop button{justify-content:flex-start;width:100%;white-space:normal;overflow-wrap:anywhere;min-height:37px;text-align:left;flex:none}.pop button[aria-pressed=true]::after{content:"✓";margin-left:auto}
.pop b{display:grid;place-items:center;width:24px;height:24px;border-radius:6px;background:#ffffff0c}.pop small{white-space:normal;padding:4px}
.board{flex:1;min-height:0;display:flex;flex-direction:column}.pane{position:relative;min-height:0;min-width:0;flex:1;display:flex;flex-direction:column}
.filters{display:grid;grid-template-columns:auto minmax(0,1fr) auto;padding:5px;gap:4px;background:#181a1d;flex:none}
.filters button{min-width:0;padding:3px 5px;gap:4px}.channels{display:grid;grid-auto-columns:minmax(0,1fr);grid-auto-flow:column;gap:2px}
.page-nav{display:flex;align-items:center;gap:2px}.page-nav button{width:28px}.page-nav button:disabled{opacity:.35;cursor:default}
.pane{container-type:inline-size}@container(max-width:400px){.filters.paged{grid-template-columns:1fr auto}.filters.paged>.channels{grid-column:1/-1;grid-row:2}.filters.paged>button{justify-self:start}}

button.offline .name{color:#a8adb5}button.offline .dot{background:transparent;border:1px solid #a8adb5}
.name{overflow:hidden;text-overflow:ellipsis}.dot{display:inline-block;width:7px;height:7px;border-radius:50%;background:var(--tint);flex:none}
.heading{flex:none;justify-content:flex-start;background:color-mix(in srgb,var(--tint) 10%,#17191c);color:#f4f5fa;padding:6px 10px;font-size:13px;font-weight:700;min-height:34px;border-radius:0}
.heading small{margin-left:auto;color:var(--tint);white-space:nowrap}.pin{flex:0 0 40%;border-bottom:1px solid #41454b}
.panel:not(.readonly) .grid{grid-auto-rows:minmax(154px,1fr);overflow-y:auto;pointer-events:auto;scrollbar-width:thin}.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));grid-auto-rows:minmax(0,1fr);gap:2px}.grid .pane:only-child,.grid .pane:nth-child(3):last-child{grid-column:1/-1}
@media(max-width:335px){.grid{grid-template-columns:1fr}.bar{gap:3px;padding:0 4px}.bar>button{padding:4px 6px}.bar small{font-size:10px}.filters button{font-size:11px}}
.feed{scrollbar-color:#45484e transparent}
.panel .who{padding:0;background:none;opacity:var(--text-alpha,1)}
.panel .who.chip{padding:0 .22em;background-color:var(--nickname-background,#000)}
.panel .who.gradient{background-clip:text;-webkit-background-clip:text}
.profile-badges:empty,.panel[data-show-badges=false] .profile-badges{display:none}
.profile-badges img{width:1.28em;height:1.28em;object-fit:contain;vertical-align:-.26em;margin-inline-end:2px;opacity:var(--text-alpha,1)}
.profile-badges img:last-child{margin-inline-end:4px}
.panel:not(.readonly) .row:not(.custom) .message{-webkit-text-stroke:0;text-shadow:none}
.single .badge{display:none}.panel:not(.readonly) .badge{display:inline-block;border-radius:5px;padding:1px 5px;background:color-mix(in srgb,var(--tint) 13%,#15181b);font-weight:700}
.panel:not(.readonly)[data-label=above] .badge{display:block;width:fit-content}.panel:not(.readonly)[data-label=hidden] .badge,.panel:not(.readonly) .single .badge{display:none}
.panel.readonly .bar,.panel.readonly .filters,.panel.readonly .controls,.panel.readonly .heading small{display:none}.panel.readonly .heading{pointer-events:none}
.controls{display:flex;align-items:center;justify-content:space-between;padding:4px 8px;background:#1d1f22;border-top:1px solid #35383e;pointer-events:auto;flex:none}.controls small{color:#abb2bb}
.pop small:empty{display:none}.bar>small{overflow:hidden;text-overflow:ellipsis}.bar>button{flex:none}.pop{z-index:3}.panel.readonly .heading{background:rgba(23,25,28,var(--whole,0))}.panel.readonly .pin{border:none}
`;
    const panel=make('div','panel'), bar=make('div','bar'), count=make('small');
    const options=make('div','pop'), board=make('div','board');
    const controls=make('div','controls'), pause=make('button'), status=make('small');
    pause.type='button';
    pause.innerHTML='<svg aria-hidden="true" focusable="false" width="14" height="14" viewBox="0 0 24 24" fill="currentColor"><path d="M7 5h3v14H7zm7 0h3v14h-3z"/><path hidden d="M8 5v14l11-7z"/></svg>';
    const [pauseIcon,resumeIcon]=pause.querySelectorAll('path');
    const pauseLabel=make('span','','일시정지');
    pause.append(pauseLabel);
    const write=make('button','','원본 채팅 열기'), settings=make('button');
    settings.title='표시 설정';settings.setAttribute('aria-label',settings.title);
    settings.innerHTML='<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M3 6h6m4 0h8M3 12h11m4 0h3M3 18h3m4 0h11"/><circle cx="11" cy="6" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="18" r="2"/></svg>';
    const title=make('strong','','합방 채팅');
    bar.append(title,count,settings,options);
    controls.append(pause,status,write);
    panel.append(bar,board,controls);scope.append(css,panel);document.body.append(host);
    const colors = ['#60edbf','#cca6ff','#7ccaff','#ffc189'];
    const maxRooms=200;
    let pauseAt=0, paintFrame=0, pendingCount=0;
    const rooms = new Map(), messages = new Map();
    let roomAt=[]; // Native rows refer to this document's validated config order.
    let viewRev=0,viewSeq=0,viewKey='',navigation=null;
    let newestRendered=0, page='';
    const prefersReducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
    let ownId = '', configured = false;
    let glow=false, boxAlpha=.82, wholeAlpha=0, textColor='#edf2f4', textOutlineColor='#05080a', textOutlineWidth=2, textAlpha=1, textOutlineAlpha=1, textShadowAlpha=1, outlineAlpha=1, glowAlpha=1;
    function applyPanelBackground(){
      if(document.documentElement.hasAttribute('data-overlay-mode')){
        panel.style.backgroundColor=`rgba(13,16,19,${wholeAlpha})`;
      }else{
        panel.style.backgroundColor='';
      }
    }
    new MutationObserver(applyPanelBackground).observe(document.documentElement,{attributes:true,attributeFilter:['data-overlay-mode']});
    const mode = () => document.documentElement.dataset.overlayMode || '2';
    const readOnly = () => mode() !== '2';
    let layout='A', filter='', paused=false, structure='', paneMode='', appearance='', panes=[], channelPage=0;
    const channelPageSize=5, channelButtons=new Map();
    const pending=new Map(), saved={layout:'A',badges:'on'};
    let saveTimer,showBadges=true;
    const activeKey=()=>pending.keys().next().value;
    const saveMessage=key=>'collab-public:'+key+':'+pending.get(key);
    function saveSetting(key,value){
      if(pending.get(key)===value)return;
      if(key===activeKey())stopSaveTimer();
      pending.set(key,value);
      note.textContent='저장 중…';
      if(key===activeKey())tick();
    }
    function stopSaveTimer(){
      clearTimeout(saveTimer);saveTimer=null;
    }
    function applySavedSettings(){
      if(!pending.has('badges'))applyBadges(saved.badges==='on');
      if(!pending.has('layout')&&layout!==saved.layout){layout=saved.layout;filter='';channelPage=0}
    }
    // Go ignores requests while another fetch is running. Time only accepted saves.
    window.__dockCollabSaving=message=>{
      const key=activeKey();
      if(!key||saveTimer||message!==saveMessage(key))return;
      saveTimer=setTimeout(()=>{
        stopSaveTimer();pending.delete(key);
        applySavedSettings();render(true);
        note.textContent='저장 실패 · 다시 선택해 주세요.';menu(options);tick();
      },9000);
    };
    options.append(make('strong','','표시 설정'));
    const note=make('small');
    function menu(open){
      options.hidden=!open;
      settings.setAttribute('aria-expanded',String(!!open));
    }
    menu(null);

    settings.onclick=()=>menu(options.hidden?options:null);
    document.addEventListener('pointerdown',e=>{if(!e.composedPath().includes(host))menu(null)},true);
    scope.addEventListener('pointerdown',e=>{if(!bar.contains(e.target))menu(null)});
    scope.addEventListener('keydown',e=>{
      if(e.key==='Escape'&&!options.hidden){
        e.stopPropagation();settings.focus();menu(null);
      }
    });
    const layouts=['시간순 통합','내 채널 고정','채널별 분할'].map((name,i)=>{
      const key='ABC'[i], button=make('button');
      button.append(make('b','',key),name);
      button.onclick=()=>{
        menu(null);settings.focus();filter='';channelPage=0;
        if(layout!==key||note.textContent){
          layout=key;saveSetting('layout',key);
        }
        render(true);
      };
      options.append(button);return button;
    });
    const badgeToggle=make('button','','시청자 배지 표시');
    function applyBadges(on){
      showBadges=on;panel.dataset.showBadges=String(on);badgeToggle.setAttribute('aria-pressed',String(on));
    }
    badgeToggle.onclick=()=>{
      applyBadges(!showBadges);
      saveSetting('badges',showBadges?'on':'off');
    };
    options.append(badgeToggle,note);
    function selectChannel(id){
      filter=id;
      // Clearing the view does not cancel previously clicked channels.
      if(page&&id&&rooms.has(id))bridge.postMessage('collab-public:select:'+JSON.stringify({page,channel:id}));
    }
    function openChat(id){
      if(page&&!readOnly()&&rooms.has(id))bridge.postMessage('collab-public:open:'+JSON.stringify({page,channel:id}));
    }
    write.onclick=()=>openChat(filter||ownId);
    const label=r=>r.mine?'내 채널':r.name;
    const atLatest=f=>f.scrollHeight-f.scrollTop-f.clientHeight<=36;
    function updateJump(p){p.jump.hidden=readOnly()||paused||(!p.endId&&atLatest(p.feed))}
    function follow(p){p.feed.scrollTop=p.feed.scrollHeight;updateJump(p)}
    const paneByFeed=new WeakMap();
    const resize=new ResizeObserver(entries=>{
      for(const {target} of entries){
        const p=paneByFeed.get(target);
        if(p)readOnly()?follow(p):updateJump(p);
      }
    });
    // The native buffer owns order, retention, pause boundaries and page cursors.
    // One in-flight revision identifies a complete view (not one source room).
    function requestView(action='',p,force=false){
      if(!page)return;
      const hidden=document.hidden||board.hidden, fixed=readOnly();
      const key=JSON.stringify([page,structure,layout,filter,paused,pauseAt,hidden,fixed]);
      if(!action&&!force&&viewKey===key)return;
      viewKey=key;viewSeq=0;navigation=p&&action&&action!=='anchor'?p:null;
      if(p&&action)p.autoAnchor=action==='anchor';
      bridge.postMessage('collab-public:view:'+JSON.stringify({page,rev:++viewRev,layout,filter,paused,pauseAt,hidden,fixed,action,pane:p?panes.indexOf(p):0,endId:action==='anchor'?p.ids[p.ids.length-1]:0}));
    }
    function makePane(group,heading){
      const section=make('section','pane'),feed=make('div','feed'),empty=make('p','empty'),jump=make('button','jump','최신 채팅 ↓');
      const p={section,feed,empty,jump,group,individual:heading?.classList.contains('heading'),ids:[],painted:new Set(),endId:0};
      for(const r of group)r.pane=p;
      feed.setAttribute('role','log');feed.setAttribute('aria-live','off');
      feed.setAttribute('aria-label',group.map(label).join(', ')+' 채팅');
      if(heading)section.append(heading);
      if(heading?.classList.contains('heading'))section.classList.add('single');
      const pages=make('div','controls'),older=make('button','','이전 채팅'),newer=make('button','','다음 채팅');
      pages.append(older,newer);section.append(pages);p.pages=pages;p.older=older;p.newer=newer;
      older.onclick=()=>{if(!older.disabled)requestView('older',p)};
      newer.onclick=()=>{if(!newer.disabled)requestView('newer',p)};
      jump.onclick=()=>requestView('latest',p);
      feed.onscroll=()=>{
        updateJump(p);
        if(!readOnly()&&!paused&&!p.navigate&&p.ids.length){
          if(p.autoAnchor&&atLatest(feed))requestView('latest',p);
          else if(viewSeq&&!p.endId&&!atLatest(feed))requestView('anchor',p);
        }
        if(activeGlow.size)schedulePaint([]);
      };
      feed.append(empty);section.append(feed,jump);paneByFeed.set(feed,p);resize.observe(feed);return p;
    }
    function refreshChannelButton(r){
      const button=channelButtons.get(r.id);if(!button)return;
      const labels={offline:'방송 오프라인',retrying:'다시 연결 중',unavailable:'수신 중지 · 채팅 창을 다시 열어 주세요'};
      const state=labels[r.source], hint=button.dataset.hint||r.name;
      button.classList.toggle('offline',r.source==='offline'||r.source==='unavailable');
      const title=state?hint+' · '+state:hint;
      if(button.title!==title){button.title=title;button.setAttribute('aria-label',title)}
    }
    function updateChannelButton(button,r,hint=''){
      if(button.style.getPropertyValue('--tint')!==r.tint)button.style.setProperty('--tint',r.tint);
      if(button.dataset.hint!==hint)button.dataset.hint=hint;
      const name=button.querySelector('.name'), text=label(r);
      if(name.textContent!==text)name.textContent=text;
      channelButtons.set(r.id,button);refreshChannelButton(r);
    }
    function channelButton(r,cls=''){
      const button=make('button',cls);
      button.type='button';
      if(r)button.append(make('span','dot'));
      button.append(make('span','name',r?label(r):'전체'));
      return button;
    }

    // Reconcile by node identity: adding a channel must not remount the chat
    // panes or filter buttons that are still in use.
    function syncChildren(parent,next){
      const keep=new Set(next);
      for(const node of [...parent.children])if(!keep.has(node))node.remove();
      let cursor=parent.firstElementChild;
      for(const node of next){
        if(node===cursor)cursor=cursor.nextElementSibling;
        else if(node.parentNode===parent&&parent.moveBefore)parent.moveBefore(node,cursor);
        else parent.insertBefore(node,cursor);
      }
    }
    function merged(){
      const filters=make('div','filters'), channels=make('div','channels'), nav=make('div','page-nav');
      let group=[];
      const filterButton=r=>{
        const b=channelButton(r), id=r?.id||'';
        b.dataset.id=id;
        b.onclick=()=>{
          if(filter===id)return;
          selectChannel(id);render(true);
          board.querySelector('.filters [aria-pressed="true"]')?.focus({preventScroll:true});
        };
        return b;
      };
      const all=filterButton(null), prev=make('button','','‹'), next=make('button','','›');
      for(const [b,name,step] of [[prev,'이전 채널',-1],[next,'다음 채널',1]]){
        b.type='button';b.title=name;b.setAttribute('aria-label',name);
        b.onclick=()=>{
          if(b.disabled)return;
          channelPage+=step;showPage();
          if(b.disabled)(step>0?prev:next).focus({preventScroll:true});
        };
      }
      function showPage(){
        const last=Math.max(0,Math.ceil(group.length/channelPageSize)-1);
        channelPage=Math.min(channelPage,last);
        const start=channelPage*channelPageSize;
        const previous=new Map([...channels.children].map(b=>[b.dataset.id,b]));
        for(const [id,b] of previous)if(channelButtons.get(id)===b)channelButtons.delete(id);
        syncChildren(channels,group.slice(start,start+channelPageSize).map(r=>{
          const b=previous.get(r.id)||filterButton(r);
          updateChannelButton(b,r);
          b.setAttribute('aria-pressed',String(filter===r.id));
          return b;
        }));
        all.setAttribute('aria-pressed',String(!filter));
        prev.disabled=channelPage===0;next.disabled=channelPage===last;
        nav.setAttribute('aria-label','채널 목록 '+(channelPage+1)+' / '+(last+1)+'페이지');
        nav.hidden=!last;filters.classList.toggle('paged',!!last);
      }
      nav.setAttribute('role','group');nav.append(prev,next);filters.append(all,channels,nav);
      const p=makePane([],filters);
      p.updateFilters=list=>{group=list;showPage()};
      return p;
    }
    function syncPanes(list,reset){
      const previous=new Map(panes.map(p=>[p.key,p])), next=[];
      channelButtons.clear();
      function add(key,group,create){
        const p=(!reset&&previous.get(key))||create();
        p.key=key;
        for(const r of p.group)if(r.pane===p)r.pane=null;
        p.group=group;
        for(const r of group)r.pane=p;
        const aria=group.map(label).join(', ')+' 채팅';
        if(p.feed.getAttribute('aria-label')!==aria)p.feed.setAttribute('aria-label',aria);
        next.push(p);
        return p;
      }
      function merge(group){
        const p=add('merged',group.filter(r=>!filter||r.id===filter),merged);
        p.updateFilters(group);
      }
      function channel(r,pinned){
        const p=add(r.id,[r],()=>{
          const head=channelButton(r,'heading');
          head.append(make('small','',pinned?'상단 고정':filter?'분할로 돌아가기':'⛶'));
          head.onclick=pinned?()=>openChat(r.id):()=>{selectChannel(filter?'':r.id);render(true)};
          const result=makePane([],head);
          result.head=head;
          return result;
        });
        updateChannelButton(p.head,r,pinned?'내 채널 원본 채팅 열기':label(r)+(filter?' · 분할로 돌아가기':' 확대'));
        p.section.classList.toggle('pin',pinned&&list.length>1);
      }
      board.classList.toggle('grid',layout==='C'&&!filter);
      if(layout==='B'&&ownId){
        channel(rooms.get(ownId),true);
        if(list.length>1)merge(list.filter(r=>!r.mine));
      }else if(layout==='C'&&list.length){
        for(const r of list)if(!filter||filter===r.id)channel(r,false);
      }else merge(list);

      const keep=new Set(next);
      for(const p of panes)if(!keep.has(p)){
        resize.unobserve(p.feed);paneByFeed.delete(p.feed);dirtyPanes.delete(p);
        for(const r of p.group)if(r.pane===p)r.pane=null;
        for(const id of p.painted)unmount(messages.get(id));

      }
      syncChildren(board,next.map(p=>p.section));
      panes=next;
    }
    function refreshCount(){
      const all=[...rooms.values()];
      const stopped=all.filter(r=>r.source==='unavailable');
      count.textContent=all.some(r=>r.source==='retrying')?'다시 연결 중':stopped.length===all.length&&all.length?'수신 중지':all.filter(r=>r.source==='ready').length+'/'+rooms.size+' 수신';
      count.title=stopped.length?stopped.map(label).join(', ')+' 수신 중지 · 채팅 창을 다시 열어 주세요':'';
    }
    function render(scroll=false){
      if(document.hidden){requestView();return;}
      const fixed=readOnly();
      if(fixed){filter='';menu(null);resume()}
      const list=[...rooms.values()].sort((a,b)=>a.order-b.order);
      if(!rooms.has(filter)||(layout==='B'&&filter===ownId))filter='';
      panel.classList.toggle('readonly',fixed);
      write.hidden=!filter&&list.length!==1;
      write.title=(rooms.get(filter||ownId)?.name||'')+' 원본 채팅 열기';
      refreshCount();
      layouts.forEach((b,i)=>b.setAttribute('aria-pressed',String('ABC'[i]===layout)));
      const nextMode=JSON.stringify([layout,filter,fixed]);
      const key=JSON.stringify([nextMode,list.map(r=>r.id)]);
      const style=JSON.stringify(list.map(r=>[r.name,r.mine,r.tint]));
      if(structure!==key||style!==appearance){
        const reset=paneMode!==nextMode;
        paneMode=nextMode;structure=key;appearance=style;
        syncPanes(list,reset);
        scroll||=reset;
      }
      requestView();
      if(scroll)schedulePaint();
      else updateEmpty();
    }
    function resume(){
      if(!paused)return;
      paused=false;
      pendingCount=0;
      // Go chooses the first unread page and returns its scroll target.
    }
    pause.onclick=()=>{
      if(paused){resume();requestView('resume');schedulePaint()}
      else {paused=true;pauseAt=newestRendered;pendingCount=0;stopEffects()}
      render();
    };
    function updateEmpty(changed=panes){
      if(document.hidden||board.hidden)return;
      pauseIcon.toggleAttribute('hidden',paused);
      resumeIcon.toggleAttribute('hidden',!paused);
      const label=paused?'이어보기':'일시정지';
      if(pauseLabel.textContent!==label)pauseLabel.textContent=label;
      const unread=paused?'새 채팅 '+pendingCount+'개':'';
      if(status.textContent!==unread)status.textContent=unread;
      for(const p of changed){
        p.empty.hidden=p.painted.size>0;
        if(p.empty.hidden)continue;
        const connected=p.group.filter(r=>r.source==='ready');
        const pending=p.group.some(r=>r.source==='pending');
        const allOffline=p.group.length>0&&p.group.every(r=>r.source==='offline');
        const terminal=p.group.length>0&&p.group.every(r=>r.source==='unavailable'||r.source==='offline');
        const retry=p.group.some(r=>r.source==='retrying');
        const text=!configured?'채널을 확인하고 있어요':!rooms.size?'연결할 채널이 없어요':
          allOffline?(filter||p.individual?'지금 방송 중이 아니에요':'현재 방송 중인 채널이 없어요'):
          terminal?'채팅을 열 수 없어요':
          connected.some(r=>r.history==='pending')?'최근 채팅을 확인하고 있어요':
          connected.some(r=>r.history==='late')?'최근 채팅 응답이 늦어요. 새 채팅은 받고 있어요':
          retry?'공개 채팅에 다시 연결하고 있어요':
          pending?'공개 채팅에 연결 중이에요':
          connected.length&&connected.every(r=>r.history==='empty')?'표시할 최근 채팅이 없어요':'새 채팅을 기다리고 있어요';
        if(p.empty.textContent!==text)p.empty.textContent=text;
      }
    }
    new MutationObserver(()=>render(true)).observe(document.documentElement,{attributes:true,attributeFilter:['data-overlay-mode']});
    function drop(id){
      const m=messages.get(id);
      if(m){unmount(m);messages.delete(id);}
    }
    function clearFeed(){
      for(const id of messages.keys())drop(id);
      for(const p of panes){p.ids=[];p.painted.clear();p.endId=0}
      pendingCount=0;
    }
    function discardRoomsExcept(wanted){
      for(const [id,m] of messages)if(!wanted.has(m.room.id))drop(id);
    }

    function rgb(color) {
      const raw=String(color);
      if(/^#[a-f0-9]{6}$/i.test(raw))return [1,3,5].map(i=>parseInt(raw.slice(i,i+2),16));
      const match=/^rgba?\(\s*(\d+(?:\.\d+)?)(?:\s*,\s*|\s+)(\d+(?:\.\d+)?)(?:\s*,\s*|\s+)(\d+(?:\.\d+)?)(?:\s*[,/]\s*[\d.%]+)?\s*\)$/i.exec(raw);
      return match?match.slice(1,4).map(Number):null;
    }
    const dark=[17,21,25], base=[13,16,19], white=[255,255,255];
    const mix=(from,to,f)=>from.map((v,i)=>Math.round(v+(to[i]-v)*f));
    const cssRGB=c=>'rgb('+c.join(', ')+')';
    const linear=x=>{const f=Math.min(255,x)/255;return f<=.04045?f/12.92:((f+.055)/1.055)**2.4;};
    const luminance=c=>.2126*linear(c[0])+.7152*linear(c[1])+.0722*linear(c[2]);
    function contrast(a,b){const x=luminance(a),y=luminance(b);return (Math.max(x,y)+.05)/(Math.min(x,y)+.05);}
    function nicknameAlpha(ink){
      if(!ink.includes('/')&&!ink.startsWith('rgba('))return 1;
      const m=/[,/]\s*(\d*\.?\d+)(%?)\s*\)$/.exec(ink);
      return m?Math.min(1,Math.max(0,Number(m[1])/(m[2]?100:1))):1;
    }
    function textEdge(element,prefix,ink,surface){
      const evaluate=contrast(ink,surface)>=4.5?ink:surface;
      const light=contrast(white,evaluate)>contrast(dark,evaluate);
      const edge=rgb(textOutlineColor)||(light?white:[5,8,10]);
      const strokeAlpha=textOutlineWidth>0?textOutlineAlpha:0;
      element.style.setProperty(prefix+'-outline',`rgba(${edge[0]},${edge[1]},${edge[2]},${strokeAlpha})`);
      element.style.setProperty(prefix+'-shadow',light?`rgba(0,0,0,${(0.8*textShadowAlpha).toFixed(3)})`:`rgba(255,255,255,${(0.333*textShadowAlpha).toFixed(3)})`);
    }
    function styleRow(m){
      const r=m.room;
      m.out.classList.toggle('custom',r.custom);
      m.out.style.setProperty('--tint',r.tint);
      m.out.style.setProperty('--box-color',cssRGB(r.box));
      textEdge(m.msg,'--ink',rgb(textColor)||[237,242,244],r.surface);
      setNickname(m,m.color);
      const badge=r.mine?'내 채널':r.name;
      if(m.badge.textContent!==badge)m.badge.textContent=badge;
    }
    const defaultNicknameInk='rgb(237, 242, 244)';
    function opaqueInk(color){
      const channels=rgb(color);
      return channels&&nicknameAlpha(color)>0?cssRGB(channels):'';
    }
    function setNickname(m,color){
      const ink=opaqueInk(color)||defaultNicknameInk;
      const gradient=/^#[a-f0-9]{6}$/i.test(m.end||'');
      m.who.classList.toggle('gradient',gradient);
      let background=m.background;
      if(!gradient&&background==='transparent'&&m.room.custom){
        const channels=rgb(ink);
        if(contrast(channels,m.room.surface)<4.5)background=contrast(channels,[0,0,0])>=4.5?'#000000':'#ffffff';
      }
      m.who.style.setProperty('--nickname-background',background);
      m.who.classList.toggle('chip',background!=='transparent'&&!gradient);
      m.who.style.backgroundImage=gradient?`linear-gradient(to right,${ink},${m.end})`:'';
      m.who.style.color=gradient?'transparent':ink;
    }
    function renderBadges(el,badges){
      const icons=[];
      for(const b of badges||[]){
        if(typeof b?.url!=='string'||!b.url.startsWith('https://'))continue;
        const img=make('img');img.alt=b.label||'';img.title=img.alt;img.decoding='async';img.referrerPolicy='no-referrer';
        img.addEventListener('error',()=>img.remove(),{once:true});img.src=b.url;icons.push(img);
      }
      el.replaceChildren(...icons);
    }
    // Capture arrivals when first presented; never restart an old row's animation.
    // A/B/C share one budget. A burst advances the bottom four instead of keeping the first four.
    const activeGlow=new Set(), pendingGlow=new Set(), rowOwner=new WeakMap(), retiredRows=new Set();
    function stopGlow(m){pendingGlow.delete(m);activeGlow.delete(m);m.out?.classList.remove('recent')}
    function stopEffects(){for(const m of activeGlow)stopGlow(m);pendingGlow.clear()}
    function stopDisplay(){
      if(paintFrame)cancelAnimationFrame(paintFrame);
      paintFrame=0;stopEffects(); // Keep dirty panes, feed, receiver and painted/expiry state.
    }
    board.addEventListener('animationend',event=>{
      if(event.animationName==='dock-chat-arrival'){
        const m=rowOwner.get(event.target);if(m)stopGlow(m);
      }
    });
    prefersReducedMotion.addEventListener?.('change',()=>{if(prefersReducedMotion.matches)stopEffects()});
    function flushGlow(){
      if(!glow||paused||document.hidden||board.hidden||prefersReducedMotion.matches){stopEffects();return;}
      if(!pendingGlow.size&&!activeGlow.size)return;
      const ranked=[...new Set([...activeGlow,...pendingGlow])].sort((a,b)=>b.orderAt-a.orderAt||b.id-a.id);
      const keep=new Set(),bounds=new Map();
      for(const m of ranked){
        if(keep.size===4)break;
        const p=m.room.pane;
        if(!m.out?.isConnected||!p?.tail?.has(m.id)||p.endId)continue;
        if(!bounds.has(p))bounds.set(p,p.feed.getBoundingClientRect());
        const row=m.out.getBoundingClientRect(),feed=bounds.get(p);
        if(row.bottom>Math.max(feed.top,0)&&row.top<Math.min(feed.bottom,window.innerHeight)&&
           row.right>Math.max(feed.left,0)&&row.left<Math.min(feed.right,window.innerWidth))keep.add(m);
      }
      for(const m of activeGlow)if(!keep.has(m))stopGlow(m);
      for(const m of keep)if(!activeGlow.has(m)&&pendingGlow.has(m)){
        m.out.classList.add('recent');activeGlow.add(m);
      }
      pendingGlow.clear();
    }
    // Go owns the full logical projection; materialize only the visible history page of each pane.
    function unmount(m){
      if(!m?.out)return;
      if(activeGlow.has(m)||pendingGlow.has(m))stopGlow(m);rowOwner.delete(m.out);
      if(board.hidden||document.hidden)retiredRows.add(m.out);else m.out.remove();
      m.out=m.badge=m.icons=m.who=m.msg=null;
    }
    const emoteToken=/\{:([A-Za-z0-9_-]{1,64}):\}/g;
    function sameEmojis(a,b){
      if(a===b)return true;
      if(!a||!b)return false;
      const ka=Object.keys(a),kb=Object.keys(b);
      if(ka.length!==kb.length)return false;
      for(const k of ka)if(a[k]!==b[k])return false;
      return true;
    }
    function renderMessage(el,text,emojis){
      if(!emojis||typeof emojis!=='object'||!text.includes('{:')){el.textContent=text;return;}
      emoteToken.lastIndex=0;
      let match,last=0,found=false;
      const frag=document.createDocumentFragment();
      while((match=emoteToken.exec(text))!==null){
        const url=emojis[match[1]];
        if(typeof url!=='string'||!url.startsWith('https://'))continue;
        found=true;
        if(match.index>last)frag.append(document.createTextNode(text.slice(last,match.index)));
        const token=match[0],img=make('img','emote');
        img.alt=token;img.title=match[1];img.referrerPolicy='no-referrer';img.decoding='async';
        img.addEventListener('error',()=>img.replaceWith(document.createTextNode(token)),{once:true});
        img.src=url;
        frag.append(img);
        last=match.index+match[0].length;
      }
      if(!found){el.textContent=text;return;}
      if(last<text.length)frag.append(document.createTextNode(text.slice(last)));
      el.replaceChildren(frag);
    }
    function materialize(m){
      if(!m.out){
        m.out=make('div','row');m.badge=make('span','badge');m.who=make('span','who');m.msg=make('span','message');
        m.icons=make('span','profile-badges');m.out.append(m.badge,m.icons,m.who,m.msg);rowOwner.set(m.out,m);m.restyle=true;m.dirty=true;
      }
      if(m.restyle){styleRow(m);m.restyle=false;}
      else if(m.dirty)setNickname(m,m.color);
      if(m.dirty){renderBadges(m.icons,m.badges);m.who.textContent=m.nick;renderMessage(m.msg,m.text,m.emojis);m.dirty=false}
    }
    function drawPane(p,atBottom=!p.endId&&(readOnly()||atLatest(p.feed))){
      if(document.hidden||board.hidden){dirtyPanes.add(p);return}
      const shown=p.ids;
      const want=new Set(shown);
      p.tail=new Set(atBottom?shown.slice(-4):[]);
      for(const id of p.painted)if(!want.has(id))unmount(messages.get(id));
      let after=null;
      for(let i=shown.length-1;i>=0;i--){
        const m=messages.get(shown[i]);materialize(m);
        if(m.out.parentNode!==p.feed||m.out.nextSibling!==after)p.feed.insertBefore(m.out,after);
        if(!m.shown&&!board.hidden&&!document.hidden&&!paused){
          m.shown=true;
          queue({id:shown[i],channel:m.room.id,painted:true});
          if(m.fresh&&glow&&p.tail.has(m.id)&&!prefersReducedMotion.matches)pendingGlow.add(m);
        }
        after=m.out;
      }
      p.painted=want;
      p.pages.hidden=readOnly()||(!p.hasOlder&&!p.endId);
      p.older.disabled=!p.hasOlder;p.newer.disabled=!p.hasNewer;
    }
    const dirtyPanes=new Set();
    function schedulePaint(changed=panes){
      for(const p of changed)dirtyPanes.add(p);
      if(paintFrame||board.hidden||document.hidden)return;
      paintFrame=requestAnimationFrame(()=>{
        paintFrame=0;if(board.hidden||document.hidden)return;
        for(const el of retiredRows)el.remove();retiredRows.clear();
        const work=[...dirtyPanes];dirtyPanes.clear();
        for(const p of work){
          const stick=!p.endId&&(readOnly()||(!paused&&atLatest(p.feed)));
          // Keep the same reading line across backfill, moderation and late clock corrections.
          // Only measure an on-screen anchor on an actual dirty non-tail page.
          let anchor=null,offset=0;
          if(!stick&&!p.navigate&&p.painted.size){
            const top=p.feed.getBoundingClientRect().top;
            for(const el of p.feed.children){const m=rowOwner.get(el);if(!m||messages.get(m.id)!==m||m.room.pane!==p)continue;
              const b=el.getBoundingClientRect();if(b.bottom>top){anchor=el;offset=b.top;break;}}
          }
          drawPane(p,stick);
          const unread=p.firstUnread&&messages.get(p.firstUnread)?.out;
          if(unread){p.feed.scrollTop+=unread.getBoundingClientRect().top-p.feed.getBoundingClientRect().top;updateJump(p);}
          else if(stick||p.navigate)follow(p);
          else {if(anchor?.isConnected)p.feed.scrollTop+=anchor.getBoundingClientRect().top-offset;updateJump(p);}
          p.firstUnread=0;p.navigate=false;
        }
        updateEmpty(work);flushGlow();
      });
    }
    // Keep only the union of the native pages. Their ordered IDs are authoritative.
    // Page metadata is sent only on change; row bodies arrive only on entry or edit.
    window.__dockPublicCollabFeed=packet=>{
      const v=packet?.view;
      if(!page||packet.page!==page||!v||v.rev!==viewRev||!Number.isSafeInteger(v.seq)||v.seq<=viewSeq)return;
      if(!v.reset&&(!viewSeq||v.seq!==viewSeq+1)){requestView('',null,true);return;}
      viewSeq=v.seq;
      if(document.hidden||board.hidden)return;
      const repaint=new Set(),retiring=new Set(),oldCount=pendingCount;
      const changedPanes=Array.isArray(v.panes)?v.panes:[];
      const dirty=new Map();
      if(navigation&&v.reset){navigation.navigate=true;navigation=null;}
      for(const row of Array.isArray(v.rows)?v.rows:[]){
        if(!Number.isSafeInteger(row?.id)||row.id<1||typeof row.nick!=='string'||typeof row.text!=='string'||typeof row.bg!=='string')continue;
        const room=roomAt[row.room];if(!room)continue;
        let m=messages.get(row.id);
        if(m&&m.room!==room){drop(row.id);m=null;}
        if(!m){m={id:row.id,room,shown:false};messages.set(row.id,m);}
        if(row.shown)m.shown=true;
        m.orderAt=Number(row.orderAt)||0;m.fresh=!m.shown&&row.fresh===true;
        if(m.background!==row.bg){m.background=row.bg;m.restyle=true;m.dirty=true;}
        const nextEmojis=row.emojis&&typeof row.emojis==='object'?row.emojis:null;
        const badges=Array.isArray(row.badges)?row.badges:null;
        const sameBadges=m.badges===badges||(m.badges&&badges&&m.badges.length===badges.length&&badges.every((b,i)=>b.url===m.badges[i].url&&b.label===m.badges[i].label));
        if(m.nick!==row.nick||m.text!==row.text||m.color!==row.color||m.end!==row.gradientEnd||!sameBadges||!sameEmojis(m.emojis,nextEmojis)){
          m.nick=row.nick;m.text=row.text;m.color=row.color;m.end=row.gradientEnd;m.badges=badges;m.emojis=nextEmojis;m.dirty=true;
        }
        if(room.pane&&(m.restyle||m.dirty))repaint.add(room.pane);
      }
      if(v.reset)for(const id of messages.keys())retiring.add(id);
      for(const meta of changedPanes){
        const p=panes[meta.index];if(!p)continue;
        if(Array.isArray(meta.ids)){
          for(const id of p.ids)retiring.add(id);
          // No duplicated history, browser sort, or retained-history scan.
          if(p.ids.length!==meta.ids.length||p.ids.some((id,i)=>id!==meta.ids[i]))repaint.add(p);
          p.ids=meta.ids;dirty.set(p,meta.ids);
        }else if(meta.dropFront||Array.isArray(meta.append)){
          const drop=meta.dropFront||0, add=meta.append||[];
          if(!Number.isSafeInteger(drop)||drop<0||drop>p.ids.length||!Array.isArray(add)){requestView('',null,true);return;}
          for(let i=0;i<drop;i++)retiring.add(p.ids[i]);
          p.ids=p.ids.slice(drop).concat(add);dirty.set(p,add);
          if(drop||add.length)repaint.add(p);
        }
        const older=!!meta.older,newer=!!meta.newer,end=meta.anchored?1:0,unread=meta.firstUnread||0;
        if(p.hasOlder!==older||p.hasNewer!==newer||p.endId!==end||unread||p.navigate)repaint.add(p);
        p.hasOlder=older;p.hasNewer=newer;p.endId=end;p.firstUnread=unread;
      }
      if(v.reset)for(const p of panes)if(!dirty.has(p)&&(p.ids.length||p.hasOlder||p.hasNewer||p.endId)){
        p.ids=[];p.hasOlder=p.hasNewer=false;p.endId=0;repaint.add(p);
      }
      for(const ids of dirty.values())for(const id of ids){
        if(!messages.has(id)){requestView('',null,true);return;}
        retiring.delete(id);
      }
      for(const id of retiring)drop(id);
      newestRendered=Number(v.newest)||0;pendingCount=Number(v.pending)||0;
      if(repaint.size||oldCount!==pendingCount)schedulePaint(repaint);
    };

    // Acknowledgments contain only Go IDs of rows actually displayed.
    let paintAcks=[],paintAckPending=false,paintEpoch=0;
    function resetSend(){paintEpoch++;paintAcks=[];paintAckPending=false;}
    function queue(event){
      paintAcks.push(event);
      if(!paintAckPending){
        paintAckPending=true;const epoch=paintEpoch;queueMicrotask(()=>drainSend(epoch));
      }
    }
    function drainSend(epoch){
      if(epoch!==paintEpoch)return;
      const events=paintAcks.splice(0,64).filter(e=>rooms.has(e.channel));
      if(page&&events.length)bridge.postMessage('collab-public:paint:'+JSON.stringify({page,events}));
      if(paintAcks.length)setTimeout(()=>drainSend(epoch),0);
      else paintAckPending=false;
    }
    function sync(data){
      if(typeof data.page!=='string'||!/^[A-Za-z0-9_-]{1,128}$/.test(data.page))return;
      const newPage=page!==data.page;
      page=data.page;configured=true;
      saved.layout=['A','B','C'].includes(data.layout)?data.layout:'A';
      saved.badges=data.showBadges===false?'off':'on';
      const key=activeKey();
      if(saveTimer&&pending.get(key)===saved[key]){
        stopSaveTimer();pending.delete(key);
        if(pending.size)tick();
        else if(note.textContent==='저장 중…')note.textContent='';
      }
      applySavedSettings();
      if(newPage){newestRendered=0;viewKey='';viewRev=viewSeq=0;}
      const wanted=new Set(), next=(data.enabled && Array.isArray(data.channels)?data.channels:[]).slice(0,maxRooms);
      const nextOwn=next.find(c=>c?.mine && /^[a-f0-9]{32}$/.test(c.id))?.id||'';
      glow=data.glow===true;if(!glow)stopEffects();
      panel.dataset.label=['hidden','inline','above'].includes(data.labelPlacement)?data.labelPlacement:'inline';
      panel.classList.toggle('glow',glow);
      const alpha=(v,d)=>(100-Math.max(0,Math.min(100,Number.isFinite(v)?v:d)))/100;
      const scale=Math.max(80,Math.min(170,Number.isFinite(data.scale)?data.scale:100));
      const nextText=/^#[a-f0-9]{6}$/i.test(data.textColor)?data.textColor.toLowerCase():'#edf2f4';
      const nextTextOutline=/^#[a-f0-9]{6}$/i.test(data.textOutlineColor)?data.textOutlineColor.toLowerCase():'#05080a';
      const nextTextAlpha=alpha(data.textOpacity,0);
      const nextTextOutlineAlpha=alpha(data.textOutlineOpacity,0);
      const nextTextShadowAlpha=alpha(data.textShadowOpacity,0);
      const nextOutlineAlpha=alpha(data.outlineOpacity,0);
      const nextGlowAlpha=alpha(data.glowOpacity,0);
      const nextTextOutlineWidth=Number.isFinite(data.textOutlineWidth)?Math.max(0,Math.min(4,data.textOutlineWidth)):2;
      const colorChanged=nextText!==textColor||nextTextOutline!==textOutlineColor||nextTextOutlineWidth!==textOutlineWidth||nextTextAlpha!==textAlpha||nextTextOutlineAlpha!==textOutlineAlpha||nextTextShadowAlpha!==textShadowAlpha||nextOutlineAlpha!==outlineAlpha||nextGlowAlpha!==glowAlpha;
      textColor=nextText;textOutlineColor=nextTextOutline;textOutlineWidth=nextTextOutlineWidth;textAlpha=nextTextAlpha;textOutlineAlpha=nextTextOutlineAlpha;textShadowAlpha=nextTextShadowAlpha;outlineAlpha=nextOutlineAlpha;glowAlpha=nextGlowAlpha;
      const tc=rgb(textColor)||[237,242,244];
      const prevAlpha=boxAlpha;boxAlpha=alpha(data.box,18);wholeAlpha=alpha(data.whole,100);
      const stroke=textOutlineWidth;
      panel.style.setProperty('--box',String(boxAlpha));panel.style.setProperty('--whole',String(wholeAlpha));panel.style.setProperty('--scale',String(scale/100));panel.style.setProperty('--msg-color',`rgba(${tc[0]},${tc[1]},${tc[2]},${textAlpha})`);panel.style.setProperty('--text-alpha',String(textAlpha));panel.style.setProperty('--text-shadow-alpha',String(textShadowAlpha));panel.style.setProperty('--outline-alpha',String(outlineAlpha));panel.style.setProperty('--glow-alpha',String(glowAlpha));panel.style.setProperty('--ink-stroke',`${stroke}px`);
      applyPanelBackground();
      if(colorChanged)for(const m of messages.values())if(m.out){if(board.hidden||document.hidden)m.restyle=true;else styleRow(m);}
      if(newPage||ownId!==nextOwn){
        ownId=nextOwn;filter='';channelPage=0;structure=paneMode='';paused=false;resetSend();clearFeed();
        for(const r of rooms.values()){r.source='pending';r.history=''}
      }
      roomAt=[];
      for(const [i,c] of (nextOwn?next:[]).entries()){
        if(!c || !/^[a-f0-9]{32}$/.test(c.id)||wanted.has(c.id))continue;wanted.add(c.id);
        let r=rooms.get(c.id);
        if(!r){
          r={id:c.id,source:'pending'};
          rooms.set(c.id,r);
        }
        roomAt[i]=r;
        const custom=/^#[a-f0-9]{6}$/i.test(c.color), nextTint=custom?c.color:colors[i%colors.length], nextName=String(c.name||'채널').slice(0,60), mine=!!c.mine;
        const restyle=r.tint!==nextTint||r.name!==nextName||r.mine!==mine||r.custom!==custom||prevAlpha!==boxAlpha;
        r.mine=mine;r.name=nextName;r.tint=nextTint;r.custom=custom;
        r.box=mix(dark,rgb(nextTint),custom ? .78 : .28);r.surface=mix(readOnly()?base:[23,25,28],r.box,boxAlpha);
        r.order=i;
        if(restyle&&r.pane)for(const id of r.pane.painted){
          const m=messages.get(id);if(m?.room!==r||!m.out)continue;
          if(board.hidden||document.hidden)m.restyle=true;else styleRow(m);
        }
      }
      if(rooms.size>wanted.size)discardRoomsExcept(wanted);
      for(const id of rooms.keys())if(!wanted.has(id))rooms.delete(id);
      render();
    }
    window.__dockCollabSource=(token,id,_browser,offline,retrying,unavailable,history)=>{
      const r=rooms.get(id);if(token!==page||!r)return;
      r.source=offline?'offline':retrying?'retrying':unavailable?'unavailable':'ready';
      if(r.source!=='ready')r.history='';
      else if(history==='pending'||history==='late'||history==='empty'||history==='loaded')r.history=history;
      refreshChannelButton(r);refreshCount();
      if(r.pane)updateEmpty([r.pane]);
    };
    window.__dockPublicCollab=sync;
    // A missing reply is not a verified settings/account change.
    function tick(){
      if(document.hidden)return;
      const key=activeKey();
      bridge.postMessage(key?saveMessage(key):'collab-public:sync');
    }
    setInterval(tick,2600);document.addEventListener('visibilitychange',()=>{
      if(document.hidden){requestView();stopDisplay();return;}
      tick();render(true);
    });tick();
  }
  if (!window.__dockPublicCollab) {
    if (!document.body) return;
    initPublicCollab();
  }
  if(value)window.__dockPublicCollab(value);
}
