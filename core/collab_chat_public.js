(value) => {
  const official = 'https://chzzk.naver.com';
  const channelPath = /^\/live\/([a-f0-9]{32})\/chat\/?$/i;
  const topChannel = channelPath.exec(location.pathname)?.[1].toLowerCase();
  const bridge = window.chrome?.webview;
  if (window.top !== window || location.origin !== official || !topChannel || !bridge?.postMessage) return;

  if (!window.__dockPublicCollab) {
    if (!document.body) return;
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
    docStyle.textContent = [
      'html.dock-collab-view,html.dock-collab-view body{background:transparent!important;overflow:hidden!important}',
      'html.dock-collab-view:not(.dock-collab-own) body>#root{position:fixed!important;left:-220vw!important;width:100vw!important;height:100vh!important;pointer-events:none!important}',
      'html.dock-collab-own body>#root{box-sizing:border-box!important;position:fixed!important;inset:48px 0 0!important;height:calc(100% - 48px)!important}',
      '#dock-public-collab{display:block!important;position:fixed!important;inset:0;z-index:2147483635;pointer-events:none!important}'
    ].join('\n');
    document.head.append(docStyle);
    document.documentElement.classList.add('dock-collab-view');
    const css = make('style');
    css.textContent = [
      '*{box-sizing:border-box} [hidden]{display:none!important}',
      '.panel:not(.own){background:rgb(13 16 19 / var(--whole,0))}',
      '.feed{flex:1;min-height:0;overflow:auto;display:flex;flex-direction:column;align-items:stretch;gap:4px;padding:4px;pointer-events:auto;scrollbar-width:thin;overflow-anchor:auto}.feed::before{content:"";flex:none;margin-top:auto}',
      '.row{flex:none;border-radius:7px;border-inline-start:3px solid var(--tint);padding:4px 7px;background:color-mix(in srgb,var(--box-color) calc(var(--box,.82) * 100%),transparent);overflow-wrap:anywhere;text-shadow:0 1px 2px #111}',
      '.badge{font-size:.82em;color:var(--tint);margin-inline-end:6px}.panel[data-label=above] .badge{display:block;margin-inline-end:0}.panel[data-label=hidden] .badge{display:none}.who{font-weight:750;margin-inline-end:5px;padding-inline:.18em;border-radius:3px;-webkit-box-decoration-break:clone;box-decoration-break:clone;background-color:var(--nickname-background,#000);-webkit-text-stroke:0 transparent;text-shadow:none;filter:none}.message{white-space:pre-wrap}',
      '.message{-webkit-text-stroke:2px var(--ink-outline,#05080a);paint-order:stroke fill;text-shadow:0 0 2px var(--ink-shadow,#000c)}.badge,.name{-webkit-text-stroke:0 transparent;text-shadow:none}',
      '.panel.glow .row.recent{position:relative}.panel.glow .row.recent::after{content:"";position:absolute;inset:0;border-radius:inherit;pointer-events:none;border:2px solid var(--tint);box-shadow:inset 0 0 5px color-mix(in srgb,var(--tint) 78%,transparent),0 0 5px color-mix(in srgb,var(--tint) 70%,transparent);opacity:0;animation:dock-chat-arrival 2s ease-out both}@keyframes dock-chat-arrival{0%{opacity:.18}12%,36%{opacity:.95}100%{opacity:0}}@media(prefers-reduced-motion:reduce){.panel.glow .row.recent::after{display:none;animation:none}}',
      '.jump{position:absolute;bottom:8px;inset-inline-end:10px;background:#253c35;color:#d7ffef;pointer-events:auto}.panel.readonly .jump{display:none}',
      '.empty{margin:auto;text-align:center;padding:8px;color:#eee;background:#15181dd9;border-radius:8px}.frames{position:absolute;inset:48px 0 0;pointer-events:none}.frames iframe{border:0;position:absolute;inset:0;width:100%;height:100%;background:transparent;pointer-events:auto}.frames iframe.parked{transform:translateX(-220vw);pointer-events:none}',
      '.panel.readonly .feed{pointer-events:none;scrollbar-width:none}'
    ].join('\n') + `
.panel{height:100%;display:flex;flex-direction:column;pointer-events:none;position:relative;font:500 14px/1.5 "Malgun Gothic",system-ui,sans-serif;color:#edf2f4}
:host-context(html:not([data-overlay-mode])) .panel:not(.own){background:#17191c}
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
.filters{padding:6px;gap:3px;background:#181a1d;overflow-x:auto;scrollbar-width:thin;flex:none}.filters button{flex:1;min-width:46px;padding:3px;gap:4px}
.name{overflow:hidden;text-overflow:ellipsis}.dot{display:inline-block;width:7px;height:7px;border-radius:50%;background:var(--tint);flex:none}
.heading{flex:none;justify-content:flex-start;background:color-mix(in srgb,var(--tint) 10%,#17191c);color:#f4f5fa;padding:6px 10px;font-size:13px;font-weight:700;min-height:34px;border-radius:0}
.heading small{margin-left:auto;color:var(--tint);white-space:nowrap}.pin{flex:0 0 40%;border-bottom:1px solid #41454b}
.grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));grid-auto-rows:minmax(0,1fr);gap:2px}.grid .pane:only-child,.grid .pane:nth-child(3):last-child{grid-column:1/-1}
@media(max-width:335px){.grid{grid-template-columns:1fr}.bar{gap:3px;padding:0 4px}.bar>button{padding:4px 6px}.bar small{font-size:10px}.filters button{font-size:11px}}
.feed{scrollbar-color:#45484e transparent}
.panel:not(.readonly) .row:not(.custom) .who.plain{background:none;color:var(--tint)!important;padding:0}
.panel:not(.readonly) .row:not(.custom) .message{-webkit-text-stroke:0;text-shadow:none}
.single .badge{display:none}.panel:not(.readonly) .badge{display:inline-block;border-radius:5px;padding:1px 5px;background:color-mix(in srgb,var(--tint) 13%,#15181b);font-weight:700}
.panel:not(.readonly)[data-label=above] .badge{display:block;width:fit-content}.panel:not(.readonly)[data-label=hidden] .badge,.panel:not(.readonly) .single .badge{display:none}
.panel.readonly .bar,.panel.readonly .filters,.panel.readonly .heading small{display:none}.panel.readonly .heading{pointer-events:none}
.controls{display:flex;align-items:center;justify-content:space-between;padding:4px 8px;background:#1d1f22;border-top:1px solid #35383e;pointer-events:auto;flex:none}.controls small{color:#abb2bb}
.pop small:empty{display:none}.bar>small{overflow:hidden;text-overflow:ellipsis}.bar>button{flex:none}.pop{z-index:3}.panel.readonly .heading{background:rgb(23 25 28 / var(--whole,0))}.panel.readonly .pin{border:none}
`;
    const panel=make('div','panel'), bar=make('div','bar'), count=make('small');
    const options=make('div','pop'), board=make('div','board'), frames=make('div','frames');
    const controls=make('div','controls'), pause=make('button'), status=make('small');
    pause.type='button';
    pause.innerHTML='<svg aria-hidden="true" focusable="false" width="14" height="14" viewBox="0 0 24 24" fill="currentColor"><path d="M7 5h3v14H7zm7 0h3v14h-3z"/><path hidden d="M8 5v14l11-7z"/></svg>';
    const [pauseIcon,resumeIcon]=pause.querySelectorAll('path');
    const pauseLabel=make('span','','일시정지');
    pause.append(pauseLabel);
    const back=make('button','','← 합방 채팅'), write=make('button','','채팅 입력'), settings=make('button');
    settings.title='표시 설정';settings.setAttribute('aria-label',settings.title);
    settings.innerHTML='<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M3 6h6m4 0h8M3 12h11m4 0h3M3 18h3m4 0h11"/><circle cx="11" cy="6" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="18" r="2"/></svg>';
    const title=make('strong','','합방 채팅');
    bar.append(title,count,back,settings,options);
    controls.append(pause,status,write);
    panel.append(bar,board,frames,controls);scope.append(css,panel);document.body.append(host);
    const colors = ['#60edbf','#cca6ff','#7ccaff','#ffc189'];
    const maxRooms=200, maxPainted=400, launchInterval=500, connectionWindow=15000;
    let nextLaunch=0, pauseAt=0, paintFrame=0, pendingCount=0;
    const rooms = new Map(), logs = new WeakMap(), messages = new Map();
    let roomAt=[]; // Native rows refer to this document's validated config order.
    const selector = '[class*="_chatting_message_"]';
    let viewRev=0,viewSeq=0,viewKey='',navigation=null;
    let nextEventId=0, newestRendered=0, page='';
    const prefersReducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
    let selected = '', ownId = '', configured = false;
    let glow=false, boxAlpha=.82;
    const mode = () => document.documentElement.dataset.overlayMode || '2';
    const readOnly = () => mode() !== '2';
    let layout='A', pendingLayout='', filter='', paused=false, structure='', panes=[];
    let saveTimer;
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
        menu(null);settings.focus();selected='';filter='';
        if(layout!==key||note.textContent){
          layout=pendingLayout=key;note.textContent='저장 중…';
          clearTimeout(saveTimer);
          saveTimer=setTimeout(()=>{
            pendingLayout='';note.textContent='저장 실패 · 다시 선택해 주세요.';menu(options);tick();
          },9000);
          tick();
        }
        render(true);
      };
      options.append(button);return button;
    });
    options.append(note);
    back.onclick=()=>{selected='';menu(null);render(true)};
    function openChat(id){
      if(readOnly()||!rooms.has(id))return;
      restoreLog(rooms.get(id));
      selected=id;const r=rooms.get(id);if(id!==topChannel&&!r.frame)launchRooms.add(r);menu(null);pumpRooms();render();
    }
    write.onclick=()=>openChat(filter||ownId);
    const label=r=>r.mine?'내 채널':r.name;
    const atLatest=f=>f.scrollHeight-f.scrollTop-f.clientHeight<=36;
    function updateJump(p){p.jump.hidden=readOnly()||paused||(!p.endId&&atLatest(p.feed))}
    function follow(p){p.feed.scrollTop=p.feed.scrollHeight;updateJump(p)}
    const resize=new ResizeObserver(()=>{for(const p of panes)readOnly()?follow(p):updateJump(p)});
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
    function makePane(group,heading,cls=''){
      const section=make('section','pane '+cls),feed=make('div','feed'),empty=make('p','empty'),jump=make('button','jump','최신 채팅 ↓');
      const p={feed,empty,jump,group,ids:[],painted:new Set(),endId:0,rowsPerPage:100};panes.push(p);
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
      feed.append(empty);section.append(feed,jump);board.append(section);resize.observe(feed);
    }
    function channelButton(r,cls=''){
      const button=make('button',cls);
      if(r){button.style.setProperty('--tint',r.tint);button.append(make('span','dot'));button.title=r.name}
      button.append(make('span','name',r?label(r):'전체'));
      return button;
    }
    function merged(group){
      const filters=make('div','filters');
      for(const r of [null,...group]){
        const b=channelButton(r), id=r?.id||'';
        b.setAttribute('aria-pressed',String(filter===id));
        b.onclick=()=>{filter=id;render(true)};
        filters.append(b);
      }
      makePane(group.filter(r=>!filter||r.id===filter),filters);
    }
    function rebuild(list){
      dirtyPanes.clear();resize.disconnect();
      for(const p of panes)for(const id of p.painted)unmount(messages.get(id));
      board.replaceChildren();panes=[];
      for(const r of list)r.pane=null;
      board.classList.toggle('grid',layout==='C'&&!filter);
      if(layout==='B'&&ownId){
        const mine=rooms.get(ownId),head=channelButton(mine,'heading');
        head.append(make('small','','상단 고정'));head.title='내 채널 원본 채팅 열기';head.onclick=()=>openChat(mine.id);
        makePane([mine],head,list.length>1?'pin':'');
        if(list.length>1)merged(list.filter(r=>!r.mine));
      }else if(layout==='C'&&list.length){
        for(const r of list){
          if(filter&&filter!==r.id)continue;
          const head=channelButton(r,'heading');
          head.title=label(r)+(filter?' · 분할로 돌아가기':' 확대');
          head.append(make('small','',filter?'분할로 돌아가기':'⛶'));
          head.onclick=()=>{filter=filter?'':r.id;render(true)};
          makePane([r],head);
        }
      }else merged(list);
      for(const p of panes)p.rowsPerPage=Math.max(2,Math.min(200,Math.floor(maxPainted/panes.length)));
      // A structure change requests a fresh, bounded native snapshot.
    }
    function render(scroll=false){
      if(document.hidden){requestView();return;} // Keep receiving; pause display work only.
      const fixed=readOnly();
      if(fixed){filter='';selected='';menu(null);resume()}
      const room=rooms.get(selected),list=[...rooms.values()].sort((a,b)=>a.order-b.order);
      if(!rooms.has(filter)||(layout==='B'&&filter===ownId))filter='';
      panel.classList.toggle('readonly',fixed);
      panel.classList.toggle('own',!!room&&room.id===topChannel);
      document.documentElement.classList.toggle('dock-collab-own',!!room&&room.id===topChannel);
      back.hidden=!room;
      write.hidden=!filter&&list.length!==1;
      write.title=(rooms.get(filter||ownId)?.name||'')+' 원본 채팅 열기';
      count.textContent=room?label(room):(list.filter(r=>r.source==='ready'||r.log?.isConnected).length)+'/'+list.length+' 수신';
      layouts.forEach((b,i)=>b.setAttribute('aria-pressed',String('ABC'[i]===layout)));
      for(const r of list){
        if(r!==room&&r.source!=='browser'){launchRooms.delete(r);loadingRooms.delete(r);if(r.frame){r.frame.onload=null;r.frame.remove();r.frame=null;}}
        if(r.frame){const visible=r===room;r.frame.classList.toggle('parked',!visible);r.frame.inert=!visible;r.frame.setAttribute('aria-hidden',String(!visible))}
      }
      const wasHidden=board.hidden;
      board.hidden=!!room;controls.hidden=fixed||!!room;
      if(room){stopDisplay();requestView();return;}
      const key=JSON.stringify([layout,filter,fixed,list.map(r=>[r.id,r.name,r.mine,r.tint])]);
      if(structure!==key){structure=key;rebuild(list);scroll=true}
      requestView();
      if(scroll||wasHidden)schedulePaint();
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
      status.textContent=paused?'새 채팅 '+pendingCount+'개':'';
      for(const p of changed){
        p.empty.hidden=p.painted.size>0;
        if(p.empty.hidden)continue;
        const ready=p.group.some(r=>r.source==='ready'||r.log);
        p.empty.textContent=!configured?'채널을 확인하고 있어요':!rooms.size?'연결된 채널이 없어요':ready?'새 채팅을 기다리고 있어요':'공개 채팅에 연결 중이에요';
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
      const match=/^rgba?\(\s*(\d+(?:\.\d+)?)\s*(?:,\s*|\s+)(\d+(?:\.\d+)?)\s*(?:,\s*|\s+)(\d+(?:\.\d+)?)(?:\s*[,/]\s*[\d.%]+)?\s*\)$/i.exec(raw);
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
      element.style.setProperty(prefix+'-outline',light?'#fff':'#05080a');
      element.style.setProperty(prefix+'-shadow',light?'#000c':'#ffffff55');
    }
    function styleRow(m){
      const r=m.room;
      m.out.classList.toggle('custom',r.custom);
      m.out.style.setProperty('--tint',r.tint);
      m.out.style.setProperty('--box-color',cssRGB(r.box));
      textEdge(m.msg,'--ink',[237,242,244],r.surface);
      m.who.style.setProperty('--nickname-background',m.background);
      const badge=r.mine?'내 채널':r.name;
      if(m.badge.textContent!==badge)m.badge.textContent=badge;
    }
    // A style cache lasts only for one synchronous source-read pass. A later
    // mutation must re-check moderation, visibility, and nickname paint.
    function computed(el,cache){
      if(cache?.has(el))return cache.get(el);
      const style=el.ownerDocument.defaultView?.getComputedStyle(el);
      if(cache)cache.set(el,style);
      return style;
    }
    function hidden(el,styles){
      if(el.matches('[hidden],[aria-hidden="true"],[class*="_is_hidden_"],script,style,template'))return true;
      const style=computed(el,styles);
      if(!style)return true;
      return style.display==='none'||style.visibility==='hidden'||style.visibility==='collapse'||style.opacity==='0'||style.contentVisibility==='hidden';
    }
    function visibleText(el, limit, emoji, styles){
      if(hidden(el,styles))return {text:'',ink:null};
      // Skip the entire hidden subtree, not just its outer element. A moderation replacement
      // may retain old markup in the DOM; only the public, rendered version may be copied.
      const tw=el.ownerDocument.createTreeWalker(el,NodeFilter.SHOW_ELEMENT|NodeFilter.SHOW_TEXT,{
        acceptNode(n){return n.nodeType===1&&hidden(n,styles)?NodeFilter.FILTER_REJECT:NodeFilter.FILTER_ACCEPT;}
      });
      let text='',ink=null;
      for(let n=tw.nextNode();n && text.length<limit;n=tw.nextNode()){
        if(n.nodeType===3){text+=n.nodeValue;if(n.nodeValue.trim())ink=n.parentElement;}
        else if(n.tagName==='IMG'&&emoji)text+=n.alt||'';
        else if(n.tagName==='BR')text+='\n';
      }
      return {text:text.trim().slice(0,limit),ink};
    }
    const defaultNicknameInk='rgb(237, 242, 244)';
    function opaqueInk(color){
      const channels=rgb(color);
      return channels&&nicknameAlpha(color)>0?cssRGB(channels):'';
    }
    function visibleNicknameInk(leaf,button,styles){
      for(let el=leaf||button;el;el=el.parentElement){
        const style=computed(el,styles);
        const paint=style.webkitTextFillColor||style.color;
        const ink=opaqueInk(paint);
        if(ink)return ink;
        // Subscriber names may be transparent with a gradient painted through
        // the glyphs. Reuse only a solid stop, never remote images or CSS URLs.
        if((style.backgroundClip||style.webkitBackgroundClip).includes('text')
          &&/^(?:repeating-)?(?:linear|radial|conic)-gradient\(/i.test(style.backgroundImage)){
          for(const stop of style.backgroundImage.match(/rgba?\([^)]*\)/gi)||[]){
            const gradientInk=opaqueInk(stop);
            if(gradientInk)return gradientInk;
          }
        }
        if(el===button)break;
      }
      return defaultNicknameInk;
    }
    function setNickname(m,color){
      const ink=opaqueInk(color)||defaultNicknameInk;
      if(m.ink!==ink){
        m.ink=ink;m.who.style.color=ink;
        m.who.classList.toggle('plain',ink===defaultNicknameInk);
        m.who.style.setProperty('--nickname-background',m.background);
      }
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
      m.out=m.badge=m.who=m.msg=null;m.ink=undefined;
    }
    function materialize(m){
      if(!m.out){
        m.out=make('div','row');m.badge=make('span','badge');m.who=make('span','who');m.msg=make('span','message');
        m.out.append(m.badge,m.who,m.msg);rowOwner.set(m.out,m);m.restyle=true;m.dirty=true;
      }
      if(m.restyle){styleRow(m);m.restyle=false;}
      if(m.dirty){m.who.textContent=m.nick;m.msg.textContent=m.text;setNickname(m,m.color);m.dirty=false}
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
        if(m.background!==row.bg){m.background=row.bg;m.restyle=true;}
        if(m.nick!==row.nick||m.text!==row.text||m.color!==row.color){
          m.nick=row.nick;m.text=row.text;m.color=row.color;m.dirty=true;
        }
        if(room.pane)repaint.add(room.pane);
      }
      if(v.reset)for(const id of messages.keys())retiring.add(id);
      for(const meta of changedPanes){
        const p=panes[meta.index];if(!p)continue;
        if(Array.isArray(meta.ids)){
          for(const id of p.ids)retiring.add(id);
          // No duplicated history, browser sort, or retained-history scan.
          p.ids=meta.ids;dirty.set(p,meta.ids);
        }else if(meta.dropFront||Array.isArray(meta.append)){
          const drop=meta.dropFront||0, add=meta.append||[];
          if(!Number.isSafeInteger(drop)||drop<0||drop>p.ids.length||!Array.isArray(add)){requestView('',null,true);return;}
          for(let i=0;i<drop;i++)retiring.add(p.ids[i]);
          p.ids=p.ids.slice(drop).concat(add);dirty.set(p,add);
        }
        p.hasOlder=!!meta.older;p.hasNewer=!!meta.newer;p.endId=meta.anchored?1:0;
        p.firstUnread=meta.firstUnread||0;repaint.add(p);
      }
      if(v.reset)for(const p of panes)if(!dirty.has(p)){p.ids=[];p.hasOlder=p.hasNewer=false;p.endId=0;repaint.add(p);}
      for(const ids of dirty.values())for(const id of ids){
        if(!messages.has(id)){requestView('',null,true);return;}
        retiring.delete(id);
      }
      for(const id of retiring)drop(id);
      newestRendered=Number(v.newest)||0;pendingCount=Number(v.pending)||0;
      if(v.reset||repaint.size||oldCount!==pendingCount)schedulePaint(v.reset?panes:repaint);
    };

    // A single element retains its id through verified in-place moderation edits.
    // Looking the same does not make different original chat elements the same event.
    const encoder=new TextEncoder(), maxBatch=64, maxBytes=48*1024;
    // Snapshot DOM data synchronously. Send one bounded FIFO packet per task on overflow.
    // Chunk storage releases consumed work without shifting/copying a growing backlog.
    let first=null,last=null,scheduled=false,epoch=0,sendTimer=0;
    const sendTasks=typeof MessageChannel==='function'?new MessageChannel():null;
    if(sendTasks)sendTasks.port1.onmessage=e=>drainSend(e.data);
    function resetSend(){
      epoch++;first=last=null;scheduled=false;clearTimeout(sendTimer);sendTimer=0;
    }
    function queue(event){
      if(!last||last.items.length===maxBatch){
        const c={items:[],pos:0,next:null};
        if(last)last.next=c;else first=c;last=c;
      }
      last.items.push({event,room:rooms.get(event.channel)});
      if(!scheduled){
        scheduled=true;const token=epoch;queueMicrotask(()=>drainSend(token));
      }
    }
    function drainSend(token){
      if(token!==epoch)return;
      if(!page){resetSend();return}
      const head='{"page":'+JSON.stringify(page)+',"events":[';
      let bytes=head.length+2,examined=0;const parts=[];
      while(first&&examined<maxBatch){
        const slot=first.items[first.pos],e=slot.event;
        if(rooms.get(e.channel)===slot.room&&slot.room){
          const json=slot.json??JSON.stringify(e),size=slot.bytes??(encoder.encode(json).byteLength+1);
          if(parts.length&&bytes+size>maxBytes){slot.json=json;slot.bytes=size;break}
          parts.push(json);bytes+=size;
        }
        first.items[first.pos++]=null;examined++;
        if(first.pos===first.items.length){first=first.next;if(!first)last=null;}
      }
      if(parts.length)bridge.postMessage('collab-public:events:'+head+parts.join(',')+']}');
      if(token!==epoch)return;
      if(!first){scheduled=false;return}
      if(sendTasks)sendTasks.port2.postMessage(token);
      else sendTimer=setTimeout(()=>drainSend(token),0);
    }
    function withdraw(room,state){
      if(state&&!state.removed){
        state.removed=true;
        queue({id:state.id,channel:room.id,remove:true});
      }
    }
    // Read only explicitly dated public row metadata, never guess the date of a bare clock.
    function messageTime(node){
      const clock=node.querySelector(':scope > time[datetime],:scope > [class*="_time_"] time[datetime]');
      for(const raw of [clock?.getAttribute('datetime'),node.getAttribute('data-timestamp'),node.getAttribute('data-message-time')]){
        if(!raw)continue;
        let ms;
        if(/^\d{10}$/.test(raw))ms=Number(raw)*1000;
        else if(/^\d{13}$/.test(raw))ms=Number(raw);
        else if(/^\d{4}-\d\d-\d\dT.+(?:Z|[+-]\d\d:\d\d)$/i.test(raw))ms=Date.parse(raw);
        if(Number.isSafeInteger(ms)&&ms>=946684800000&&ms<=Date.now()+60000)return ms;
      }
      // CHZZK's popout currently keeps the timestamp on the React component
      // rendering this row. Only read its clock, never the backing chat list.
      const key=Object.keys(node).find(k=>k.startsWith('__reactFiber$'));
      let fiber=key&&node[key];
      for(let depth=0;fiber&&depth<5;depth++,fiber=fiber.return){
        const ms=fiber.memoizedProps?.chatMessage?.time;
        if(Number.isSafeInteger(ms)&&ms>=1701388800000&&ms<=Date.now()+60000)return ms;
      }
      return 0;
    }
    // React may attach the clock without mutating the DOM. Retry the most recent
    // undated rows once, together; later DOM updates can still supply the clock.
    const missingClocks=new Map();
    let clockRetry=0;
    function retryClock(r,node,state){
      if(missingClocks.size>=512)missingClocks.delete(missingClocks.keys().next().value);
      missingClocks.set(node,{r,state});
      if(clockRetry)return;
      clockRetry=setTimeout(()=>{
        clockRetry=0;
        for(const [el,{r,state}] of missingClocks){
          if(!state.sentAt&&!state.removed&&r.byNode.get(el)===state&&r.log?.contains(el)){
            const time=messageTime(el);if(time)observeRow(r,el,false,time);
          }
        }
        missingClocks.clear();
      },1000);
    }
    // Replay only a small slice per frame. Live observer events still use the
    // regular microtask bridge, so they do not wait behind snapshot extraction.
    const replayNodes=new Map();
    let replayFrame=0,replayTimer=0;
    function drainReplay(){
      const background=document.hidden,limit=background?4:16,until=performance.now()+(background?1:3);
      const styles=new WeakMap();
      for(let count=0;replayNodes.size&&count<limit&&(count===0||performance.now()<until);count++){
        const [node,{room,log,time}]=replayNodes.entries().next().value;
        replayNodes.delete(node);
        if(rooms.get(room.id)===room&&room.log===log&&log.contains(node))observeRow(room,node,true,time,styles);
      }
      scheduleReplay();
    }
    function scheduleReplay(){
      if(!replayNodes.size)return;
      if(document.hidden){
        // Rendering can pause, but parked source logs still virtualize older rows.
        if(replayFrame){cancelAnimationFrame(replayFrame);replayFrame=0;}
        if(!replayTimer)replayTimer=setTimeout(()=>{replayTimer=0;drainReplay()},100);
      }else{
        if(replayTimer){clearTimeout(replayTimer);replayTimer=0;}
        if(!replayFrame)replayFrame=requestAnimationFrame(()=>{replayFrame=0;drainReplay()});
      }
    }
    function queueReplay(room,node,time){
      if(replayNodes.has(node))return;
      replayNodes.set(node,{room,log:room.log,time});
      scheduleReplay();
    }
    function dropReplay(log){
      for(const [node,entry] of replayNodes)if(entry.log===log)replayNodes.delete(node);
    }
    function observeRow(r,node,history=false,snapshotTime,styles){
      let state=r.byNode.get(node);
      if(!r.log?.contains(node)){
        if(state&&hidden(node,styles))withdraw(r,state);
        return; // ordinary eviction/virtualization is not affirmative moderation.
      }
      for(let e=node;e;e=e.parentElement){
        if(hidden(e,styles)){withdraw(r,state);return;}
        if(e===r.log)break;
      }
      const name=node.querySelector(':scope > button[class*="_nickname_"]'), body=node.querySelector(':scope > span[class*="_text_"]');
      if(!name||!body){withdraw(r,state);return;}
      const nickname=visibleText(name,100,false,styles),nick=nickname.text,text=visibleText(body,2000,true,styles).text;
      if(!nick||!text){withdraw(r,state);return;}
      const color=visibleNicknameInk(nickname.ink,name,styles);
      if(!state){
        if(r.seen.has(node))return;
        r.seen.add(node);
        const sentAt=snapshotTime??messageTime(node);
        const historical=history||Boolean(sentAt&&sentAt<r.connectedAt);
        const afterId=historical&&!sentAt?r.historyAnchor:undefined;
        state={id:++nextEventId,sentAt,afterId,history:historical};
        if(historical&&sentAt)r.historyAnchor=state.id;
        r.byNode.set(node,state);
        if(!sentAt)retryClock(r,node,state);
      }else if(!state.removed&&!state.sentAt){
        state.sentAt=snapshotTime||messageTime(node);
      }
      if(state.removed)return;
      const prev=state.lastSent;
      if(prev&&prev.nick===nick&&prev.text===text&&prev.color===color&&prev.sentAt===state.sentAt&&prev.held===paused)return;
      const event={id:state.id,channel:r.id,nick,text,color,held:paused,history:state.history,sentAt:state.sentAt,afterId:state.afterId};
      state.lastSent=event;queue(event);
    }
    // One observer across same-origin chat documents preserves mutation-delivery
    // order globally, including A/B/A in one browser task. No text-based dedup.
    const observeOptions={childList:true,subtree:true,characterData:true,attributes:true,attributeFilter:['class','hidden','aria-hidden','style','datetime','data-timestamp','data-message-time']};
    function consume(records){
      if(!records.length)return;
      const changed=new Map(), initialCounts=new Map();
      const now=Date.now();
      function note(e,scan){
        if(e?.nodeType!==1)return;
        const row=e.closest(selector);
        const add=node=>{
          const log=node.closest('[role="log"]');
          const room=log&&logs.get(log);
          if(!room||room.log!==log||changed.has(node))return;
          changed.set(node,room);
          if(room.awaitingInitial)initialCounts.set(room,(initialCounts.get(room)||0)+1);
        };
        if(row)add(row);
        else if(scan)for(const child of e.querySelectorAll(selector))add(child);
      }
      for(const record of records){
        const el=record.target.nodeType===1?record.target:record.target.parentElement;
        note(el,record.type==='attributes');
        for(const added of record.addedNodes)note(added,true);
      }
      // An empty log can mount first and receive its snapshot in a later
      // mutation. Undated history must not get a newer clock than live rows
      // from a channel already connected. Keep global observer order intact.
      const styles=new WeakMap();
      for(const [node,room] of changed){
        if(replayNodes.has(node))continue;
        const bulk=(initialCounts.get(room)||0)>1&&now-room.connectedAt<=connectionWindow;
        const readingHistory=bulk||Boolean(room.historyStyle);
        const time=readingHistory?messageTime(node):undefined;
        if(!room.byNode.has(node)&&readingHistory&&((bulk&&!time)||(time&&time<room.connectedAt))){
          queueReplay(room,node,time||undefined);
        }else{
          observeRow(room,node,false,time,styles);
        }
      }
      for(const room of initialCounts.keys()){
        room.awaitingInitial=false;
        expandLog(room);
      }
    }
    const chatObserver=new MutationObserver(consume);
    function rebind(){
      consume(chatObserver.takeRecords());chatObserver.disconnect();
      for(const r of rooms.values())if(r.log)chatObserver.observe(r.log,observeOptions);
    }
    function currentDocument(r) {
      if(!r.frame)return r.id===topChannel?document:null;
      try{
        const f=r.frame.contentWindow, loc=f.location;
        if(loc.origin===official && channelPath.exec(loc.pathname)?.[1].toLowerCase()===r.id)return f.document;
      }catch{} // An unavailable origin/login redirect is never read or bypassed.
      return null;
    }
    // A chat log can mount after load or be replaced while the client connects.
    // Observe its document so the next polling tick is not the first chance to
    // read it. The shared row observer still owns message ordering and edits.
    function watchLog(r,d){
      if(r.watched===d)return;
      r.logWatch?.disconnect();
      r.watched=d;
      if(!d)return;
      r.logWatch??=new MutationObserver(records=>{
        if(r.log?.isConnected&&r.log.getAttribute('role')==='log')return;
        if(rooms.get(r.id)===r&&(r.log||records.some(record=>record.type==='attributes'||record.addedNodes.length))){
          attach(r);planRooms();
        }
      });
      r.logWatch.observe(d,{childList:true,subtree:true,attributes:true,attributeFilter:['role']});
    }
    // The public log virtualizes rows to its viewport. Expand only the
    // parked source, never the reader or the user's active input window.
    const expansionQueue=new Map();let expanding=null,expansionQueued=false;
    function pumpExpansion(){
      if(expanding||expansionQueued||!expansionQueue.size||document.hidden)return;
      expansionQueued=true;
      queueMicrotask(()=>{
        expansionQueued=false;if(expanding||document.hidden)return;
        for(const [r,log] of expansionQueue){
          expansionQueue.delete(r);
          if(selected===r.id||rooms.get(r.id)!==r||r.log!==log||!log.isConnected)continue;
          expanding=r;
          const doc=log.ownerDocument,style=r.historyStyle=doc.createElement('style');
          style.textContent='[data-dock-history]{height:32768px!important;min-height:32768px!important}';
          doc.head.append(style);log.setAttribute('data-dock-history','');
          r.restoreTimer=setTimeout(()=>restoreLog(r),1500);break;
        }
      });
    }
    function restoreLog(r){
      expansionQueue.delete(r);clearTimeout(r.restoreTimer);
      r.historyStyle?.remove();r.historyStyle=null;
      r.log?.removeAttribute('data-dock-history');
      if(expanding===r){expanding=null;pumpExpansion();}
    }
    function expandLog(r){
      if(!r.log||selected===r.id||expanding===r)return;
      expansionQueue.set(r,r.log);pumpExpansion();
    }
    function attach(r){
      if(r.source!=='browser'){retryRooms.delete(r);return;}
      const d=currentDocument(r);
      watchLog(r,d);
      const log=d?.querySelector('[role="log"]')||null;
      const previous=r.log;
      if(log)retryRooms.delete(r);else retryRooms.add(r);
      if(log===r.log)return;
      restoreLog(r);
      if(r.log){consume(chatObserver.takeRecords());dropReplay(r.log);logs.delete(r.log);}
      r.log=log;
      if(log){
        logs.set(log,r);
        r.connectedAt=Date.now();r.historyAnchor=undefined;
        // Snapshot the same public rows the viewer can see, in their DOM order.
        const initial=log.querySelectorAll(selector);
        r.awaitingInitial=initial.length===0;
        if(initial.length)expandLog(r);
        // Keep every valid timestamp even when adjacent rows lack one or arrive out of order.
        for(const node of initial)queueReplay(r,node);
      }
      if(log&&!previous)chatObserver.observe(log,observeOptions);else rebind();
      if(!board.hidden&&r.pane)updateEmpty([r.pane]);
    }
    const launchRooms=new Set(),retryRooms=new Set(),loadingRooms=new Set();
    let roomTimer=0;
    function purgeLoads(now){for(const r of loadingRooms)if(r.loadingUntil<=now)loadingRooms.delete(r)}
    function planRooms(){
      clearTimeout(roomTimer);roomTimer=0;if(document.hidden)return;
      const now=performance.now();let due=Infinity;
      if(launchRooms.size){
        purgeLoads(now);let gate=now;
        if(loadingRooms.size>=3)gate=Math.min(...Array.from(loadingRooms,r=>r.loadingUntil));
        due=Math.max(nextLaunch,gate);
      }
      for(const r of retryRooms)due=Math.min(due,r.checkAt||0);
      if(Number.isFinite(due))roomTimer=setTimeout(pumpRooms,Math.max(0,Math.ceil(due-now)));
    }
    function pumpRooms(){
      clearTimeout(roomTimer);roomTimer=0;if(document.hidden)return;
      const now=performance.now();purgeLoads(now);
      if(launchRooms.size&&now>=nextLaunch&&loadingRooms.size<3){
        const target=rooms.get(selected),r=launchRooms.has(target)?target:launchRooms.values().next().value;
        launchRooms.delete(r);loadingRooms.add(r);if(r.source==='browser')retryRooms.add(r);
        nextLaunch=now+launchInterval;r.loadingUntil=now+connectionWindow;
        const frame=r.frame=make('iframe','parked');frame.inert=true;frame.referrerPolicy='no-referrer';frame.title=r.name+' 채팅';
        frame.onload=()=>{
          if(rooms.get(r.id)!==r)return;
          loadingRooms.delete(r);r.checkDelay=500;r.checkAt=0;attach(r);planRooms();
        };
        frame.src='/live/'+r.id+'/chat';frames.append(frame);
        if(selected===r.id){frame.classList.remove('parked');frame.inert=false;frame.setAttribute('aria-hidden','false')}
      }
      for(const r of retryRooms){
        if(r.checkAt>now)continue;
        attach(r);r.checkDelay=r.log?500:Math.min(30000,(r.checkDelay||250)*2);r.checkAt=now+r.checkDelay;
      }
      // Once all logs are attached there is no timer; document observers and onload wake us.
      planRooms();
    }
    function sync(data){
      if(typeof data.page!=='string'||!/^[A-Za-z0-9_-]{1,128}$/.test(data.page))return;
      const newPage=page!==data.page;
      page=data.page;configured=true;
      const saved=['A','B','C'].includes(data.layout)?data.layout:'A';
      if(saved===pendingLayout){pendingLayout='';clearTimeout(saveTimer);note.textContent=''}
      if(!pendingLayout&&layout!==saved){layout=saved;filter=''}
      if(newPage){nextEventId=0;newestRendered=0;viewKey='';viewRev=viewSeq=0;}
      const wanted=new Set(), next=(data.enabled && Array.isArray(data.channels)?data.channels:[]).slice(0,maxRooms);
      const nextOwn=next.find(c=>c?.mine && /^[a-f0-9]{32}$/.test(c.id))?.id||'';
      glow=data.glow===true;if(!glow)stopEffects();
      panel.dataset.label=['hidden','inline','above'].includes(data.labelPlacement)?data.labelPlacement:'inline';
      panel.classList.toggle('glow',glow);
      const alpha=(v,d)=>(100-Math.max(0,Math.min(100,Number.isFinite(v)?v:d)))/100;
      const prevAlpha=boxAlpha;boxAlpha=alpha(data.box,18);
      panel.style.setProperty('--box',String(boxAlpha));panel.style.setProperty('--whole',String(alpha(data.whole,100)));
      if(newPage||ownId!==nextOwn){
        ownId=nextOwn;selected='';filter='';paused=false;chatObserver.takeRecords();resetSend();
        clearFeed();replayNodes.clear();
        for(const r of rooms.values()){
          restoreLog(r);watchLog(r,null);r.checkAt=0;
          r.source='pending';launchRooms.delete(r);retryRooms.delete(r);loadingRooms.delete(r);
          if(r.frame){r.frame.onload=null;r.frame.remove();r.frame=null;}
          r.byNode=new WeakMap();r.seen=new WeakSet();
          if(r.log){logs.delete(r.log);r.log=null;} // Reattach only after matching the new room list.
        }
      }
      roomAt=[];
      for(const [i,c] of (nextOwn?next:[]).entries()){
        if(!c || !/^[a-f0-9]{32}$/.test(c.id)||wanted.has(c.id))continue;wanted.add(c.id);
        let r=rooms.get(c.id);
        if(!r){
          r={id:c.id,frame:null,log:null,source:'pending',byNode:new WeakMap(),seen:new WeakSet()};
          rooms.set(c.id,r);structure='';
        }
        roomAt[i]=r;
        if(r.source==='browser')queueBrowser(r);
        const custom=/^#[a-f0-9]{6}$/i.test(c.color), nextTint=custom?c.color:colors[i%colors.length], nextName=String(c.name||'채널').slice(0,60), mine=!!c.mine;
        const restyle=r.tint!==nextTint||r.name!==nextName||r.mine!==mine||r.custom!==custom||prevAlpha!==boxAlpha;
        r.mine=mine;r.name=nextName;r.tint=nextTint;r.custom=custom;
        r.box=mix(dark,rgb(nextTint),custom ? .78 : .28);r.surface=mix(base,r.box,boxAlpha);
        r.order=i;if(r.frame)r.frame.title=r.name+' 채팅';
        if(restyle&&r.pane)for(const id of r.pane.painted){
          const m=messages.get(id);if(m?.room!==r||!m.out)continue;
          if(board.hidden||document.hidden)m.restyle=true;else styleRow(m);
        }
      }
      let needsRebind=newPage;
      if(rooms.size>wanted.size)discardRoomsExcept(wanted);
      for(const [id,r] of rooms)if(!wanted.has(id)){
        structure='';restoreLog(r);
        if(r.log){dropReplay(r.log);logs.delete(r.log);r.log=null;needsRebind=true;}
        watchLog(r,null);launchRooms.delete(r);retryRooms.delete(r);loadingRooms.delete(r);
        if(r.frame){r.frame.onload=null;r.frame.remove();}rooms.delete(id);
      }
      if(needsRebind)rebind();
      if(!rooms.has(selected))selected='';
      pumpRooms();render();
    }
    function queueBrowser(r){
      if(!r.frame&&r.id!==topChannel)launchRooms.add(r);
      else if(!r.log?.isConnected)retryRooms.add(r);
    }
    window.__dockCollabSource=(token,id,browser)=>{
      const r=rooms.get(id);
      if(token!==page||!r)return;
      r.source=browser?'browser':'ready';
      if(browser)queueBrowser(r);
      pumpRooms();render();
    };
    window.__dockPublicCollab=sync;
    // A missing reply is not a verified settings/account change.
    const tick=()=>{if(!document.hidden)bridge.postMessage(pendingLayout?'collab-public:layout:'+pendingLayout:'collab-public:sync');};
    setInterval(tick,2600);document.addEventListener('visibilitychange',()=>{
      if(document.hidden){requestView();stopDisplay();scheduleReplay();clearTimeout(roomTimer);roomTimer=0;return;}
      tick();pumpRooms();render(true);scheduleReplay();pumpExpansion();
    });tick();
  }
  if(value)window.__dockPublicCollab(value);
}
