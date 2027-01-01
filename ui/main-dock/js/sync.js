// Main docks share draft inputs and navigation through the existing local server.
(() => {
  if (typeof EventSource === 'undefined') return;
  const source = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  const panels = {'settings-panel': () => toggleSettings(), 'urls-panel': () => toggleUrlsPanel(), 'remote-panel': () => toggleRemotePanel(), 'party-panel': () => togglePartyPanel()};
  // Committed values arrive via app-settings; do not overwrite them with a stale UI snapshot.
  const savedSettingsControls = new Set([
    'input-font-scale-pct', 'slider-font-scale', 'toggle-show-viewer-count', 'toggle-popup-on-start',
    'toggle-shutdown-notify', 'toggle-enable-gpu', 'toggle-external-browser', 'select-update-channel',
    'toggle-auto-check-update', 'toggle-donation-banner', 'toggle-remote-card-pulse', 'toggle-split-stream-options'
  ]);
  // 방송 값은 아래의 변경분으로만 공유한다. 일반 UI 스냅샷에 같은 입력을 중복 저장하지 않는다.
  const broadcastControls = new Set([
    'live-title', 'category-id', 'category-type', 'category-search', 'select-watch-party',
    'toggle-adult', 'toggle-clip', 'toggle-overseas', 'toggle-paid-promotion', 'input-board-message'
  ]);
  const modals = {
    'modal-preset-load': [() => openPresetLoadModal(), () => closePresetLoadModal()],
    'modal-thumbnail': [() => openThumbnailModal(), () => closeThumbnailModal()],
    'modal-donation-board': [() => openDonationBoardModal(), () => closeDonationBoardModal()],
    'modal-mypage': [() => openMyPageModal(), () => closeMyPageModal()],
    'modal-updater': [() => openUpdateModal(), () => closeUpdateModal()],
  };
  for (const type of ['chat', 'video', 'mission', 'sub']) {
    modals[`modal-dsetting-${type}`] = [() => openDonationModal(type), () => closeDonationModal(type)];
  }
  let applying = false;
  let queued = null;
  let sequence = 0;
  let timer = null;
  let lastState = null;
  let lastSerialized = '';
  let sending = Promise.resolve();
  let queuedState = null;
  let localInteraction = false;
  let pendingScroll = null;
  let scrollSending = false;
  let scrollFrame = null;
  let lastScrollSent = 0;
  const remoteScrolls = new Map();
  const el = id => id === '__document' ? document.scrollingElement : document.getElementById(id);
  const visible = id => !!el(id) && !el(id).classList.contains('hidden');
  const controlSelector = 'input[id],select[id],textarea[id]';
  const renameSelector = '[id^="rename-box-"]';
  const detailsSelector = 'details:not(#party-donation-draft details):not(#fever-config details)';
  const indexSelector = [controlSelector, renameSelector, 'details'].join(',');
  const excludedControlScope = '#party-donation-draft, #party-donation-live, #party-donation-distribute-modal, #popover-chatmode, #fever-config';
  const privateControlID = /cookie|stream.?key|nid_|password|token|invite/i;
  const viewIDs = new Set([
    ...Object.keys(panels), ...Object.keys(modals), 'menu-drawer', 'popover-chatmode',
    'popover-donations', 'popover-replay-menu', 'watch-party-list', 'channel-popover-menu',
    'remote-vol-drawer', 'category-dropdown', 'category-error-msg',
    'overlay-editor', 'overlay-add-menu', 'tag-inline-box', 'btn-thumbnail', 'btn-remove-thumb',
    'thumbnail-summary-img', 'tag-chips-wrapper', 'thumbnail-summary-state',
    ...['choose','create','join','active'].map(step => 'party-step-' + step),
    ...['general','ui','shortcuts','info'].map(tab => 'tab-content-' + tab)
  ]);
  const viewSelector = Array.from(viewIDs, id => '#' + id).join(',');
  const trackedSelector = indexSelector + ',' + viewSelector;
  let observer = null;
  let indexDirty = true;
  let indexed = {controls:[], renames:[], details:[], nodes:new Set()};
  // Only initial or actual scroll events populate this set. Do not read layout
  // dimensions from unrelated controls/cards whenever one part of a dock changes.
  const scrolled = new Set(Array.from(document.querySelectorAll('[id]')).filter(area => area.scrollTop > 0));
  function rememberScroll(area) {
    if (area !== document.scrollingElement && area.id) {
      if (area.scrollTop > 0) scrolled.add(area);
      else scrolled.delete(area);
    }
  }
  function scrollAreas() {
    for (const area of scrolled) {
      if (!area.isConnected || !area.id || area.scrollTop <= 0) scrolled.delete(area);
    }
    return scrolled;
  }
  function syncControl(control) {
    return control?.matches(controlSelector) &&
      !control.closest(excludedControlScope) &&
      !control.id.startsWith('dsetting-') && !savedSettingsControls.has(control.id) &&
      !broadcastControls.has(control.id) && !privateControlID.test(control.id) &&
      control.type !== 'file' && control.type !== 'password' && !control.readOnly;
  }
  function syncElements() {
    const pending = observer?.takeRecords();
    if (pending?.length) onViewChanges(pending, false);
    if (indexDirty) {
      const nodes = Array.from(document.querySelectorAll(indexSelector));
      indexed = {
        controls:nodes.filter(node => node.matches(controlSelector)),
        renames:nodes.filter(node => node.matches(renameSelector)),
        details:nodes.filter(node => node.matches(detailsSelector)),
        nodes:new Set(nodes)
      };
      indexDirty = false;
    }
    return indexed;
  }
  function onViewChanges(records, allowSchedule = true) {
    if (indexDirty && (applying || !localInteraction)) return;
    let changed = false;
    for (const record of records) {
      const target = record.target;
      if (record.type === 'attributes') {
        if (record.attributeName === 'id' && (indexed.nodes.has(target) || target.matches(indexSelector))) {
          indexDirty = changed = true;
        }
        if (viewIDs.has(target.id) || target.matches(renameSelector) || target.matches(detailsSelector) ||
            ((record.attributeName === 'type' || record.attributeName === 'readonly') && target.matches(controlSelector))) {
          changed = true;
        }
        continue;
      }
      if (target.closest?.('select[id]') || ['tag-chips-wrapper','thumbnail-summary-state'].includes(target.id)) changed = true;
      for (const node of [...record.addedNodes, ...record.removedNodes]) {
        if (node.nodeType === 1 && (node.matches(trackedSelector) || node.querySelector(trackedSelector))) {
          indexDirty = changed = true;
        }
      }
    }
    if (changed && allowSchedule) schedule();
  }
  const post = message => {
    // Only collapse unsent snapshots for the same channel. Undo is an ordered action.
    const mergeable = message.state && !Object.values(message.state.draft?.changes || {}).some(change => 'undo' in change);
    if (mergeable && queuedState && queuedState.state.channel === message.state.channel) {
      queuedState.state = message.state;
      return;
    }
    queuedState = mergeable ? message : null;
    sending = sending.then(() => {
      if (queuedState === message) queuedState = null;
      return apiFetch('/dock-ui', {method:'POST', body:JSON.stringify({source, ...message})});
    }).catch(error => console.warn('독 상태 동기화 실패', error));
  };

  function sendScrollFrame(now) {
    scrollFrame = null;
    if (!pendingScroll || scrollSending) return;
    if (now - lastScrollSent < 32) { scrollFrame = requestAnimationFrame(sendScrollFrame); return; }
    const scroll = pendingScroll;
    pendingScroll = null;
    scrollSending = true;
    lastScrollSent = now;
    apiFetch('/dock-ui', {method:'POST', body:JSON.stringify({source,scroll})})
      .catch(error => console.warn('독 스크롤 동기화 실패', error))
      .finally(() => { scrollSending = false; if (pendingScroll && scrollFrame === null) scrollFrame = requestAnimationFrame(sendScrollFrame); });
  }

  function applyScroll(scroll) {
    if (scroll.channel !== userChannelId) return;
    const area = el(scroll.id);
    if (!area) return;
    rememberScroll(area);
    const existing = remoteScrolls.get(area);
    if (existing) { existing.ratio = scroll.ratio; return; }
    const target = {ratio:scroll.ratio};
    remoteScrolls.set(area,target);
    function step() {
      if (remoteScrolls.get(area) !== target) return;
      const position = target.ratio * Math.max(0,area.scrollHeight-area.clientHeight);
      const delta = position-area.scrollTop;
      const done = Math.abs(delta) <= 1 || matchMedia('(prefers-reduced-motion: reduce)').matches;
      const previous = area.scrollTop;
      area.scrollTop = done ? position : area.scrollTop + delta * .4;
      rememberScroll(area);
      if (done || previous === area.scrollTop) {
        const completedRatio = target.ratio;
        requestAnimationFrame(() => { if (remoteScrolls.get(area) !== target) return; if (target.ratio === completedRatio) remoteScrolls.delete(area); else step(); });
      }
      else requestAnimationFrame(step);
    }
    requestAnimationFrame(step);
  }

  function capture() {
    const state = {channel: userChannelId, panels:{}, modals:{}, controls:{}, scrolls:{}};
    for (const id of Object.keys(panels)) state.panels[id] = el(id)?.classList.contains('open') || false;
    for (const id of Object.keys(modals)) state.modals[id] = visible(id);
    state.drawer = el('menu-drawer')?.classList.contains('open') || false;
    state.menuPopover = ['popover-chatmode','popover-donations'].find(visible) || '';
    state.partyStep = ['choose','create','join','active'].find(step => visible(`party-step-${step}`)) || 'choose';
    const elements = syncElements();
    state.presetRenames = elements.renames.filter(box => !box.classList.contains('hidden')).map(box => box.id);
    state.details = elements.details.map(detail => detail.open);
    state.settingsTab = ['general','ui','shortcuts','info'].find(tab => !el(`tab-content-${tab}`)?.classList.contains('hidden')) || 'general';
    state.urlsTab = typeof activeUrlsPanelTab === 'string' ? activeUrlsPanelTab : 'layers';
    state.replay = visible('popover-replay-menu');
    state.watchPartyOpen = visible('watch-party-list');
    state.watchPartyHover = el('watch-party-list')?.dataset.hover || '';
    state.channelMenu = visible('channel-popover-menu');
    state.remoteTab = activeRemoteTab;
    state.missionSort = activeMissionSort;
    state.volumeDrawer = el('remote-vol-drawer')?.classList.contains('open') || false;
    state.filterEditor = Boolean(el('remote-filter-editor')?.open);
    state.tagInput = isTagInputOpen;
    state.categoryOpen = el('category-dropdown')?.style.display === 'block';
    state.categoryError = visible('category-error-msg');
    state.overlay = window.captureOverlayEditorView?.() || null;
    if (broadcastSettingsLoaded) {
      const changes = broadcastChangesSince(savedBroadcastBaseline);
      if (changes) state.draft = captureDraft(changes);
    }
    for (const control of elements.controls) {
      if (syncControl(control)) state.controls[control.id] = {value:control.value, checked:control.checked};
    }
    for (const area of scrollAreas()) {
      const range = area.scrollHeight - area.clientHeight;
      if (range > 0) state.scrolls[area.id] = Math.round(area.scrollTop / range * 10000) / 10000;
    }

    return state;
  }

  function captureDraft(changes) {
    const draft = {changes};
    if (changes.tags) draft.tagList = [...currentTags];
    if (changes.title) draft.title = el('live-title').value;
    if (changes.categoryId) {
      draft.confirmedValue = el('category-search').dataset.confirmedValue;
      draft.dropsSupported = isDropsSupported;
      draft.dropsAvailable = currentDropsCampaignNo;
    }
    return draft;
  }

  function applyDraft(draft) {
    const d = {};
    let conflict = false;
    const current = captureCurrentBroadcastState();
    for (const [field, {base, value, undo}] of Object.entries(draft.changes)) {
      if (undo !== undefined && current[field] !== undo) continue;
      if (savedBroadcastBaseline[field] === base) d[field] = value;
      else if (savedBroadcastBaseline[field] !== value) conflict = true;
    }
    if (d.watchPartyNo !== undefined && current.watchPartyNo !== d.watchPartyNo) {
      const party = availableWatchParties.find(p => String(p.watchPartyNo) === d.watchPartyNo && p.selectable !== false);
      if (!d.watchPartyNo || party) {
        el('select-watch-party').value = d.watchPartyNo;
        if (party) applyWatchPartyLock(party, false);
        else releaseWatchPartyLock(false);
      }
    }
    const category = d.categoryId !== undefined && d.categoryType !== undefined && d.categoryValue !== undefined && d.dropsCampaignNo !== undefined;
    applyBroadcastFieldsToForm({
      defaultLiveTitle: d.title !== undefined ? draft.title : undefined,
      category: category ? {categoryId:d.categoryId, categoryType:d.categoryType, categoryValue:d.categoryValue} : undefined,
      tags: d.tags !== undefined ? draft.tagList : undefined,
      adult:d.adult, clipActive:d.clipActive, paidPromotion:d.paidPromotion, replayPublishType:d.replayPublishType,
      krOnlyViewing:d.overseas === undefined ? undefined : !d.overseas
    }, {clearMissingTags:false});
    if (d.thumbnail !== undefined) {
      currentLiveSetting.defaultThumbnailImageUrl = d.thumbnail || null;
      updateThumbnailToolbarButton();
    }
    if (d.boardMessage !== undefined) {
      const board = el('input-board-message');
      if (board) board.value = d.boardMessage;
      onBoardMessageInput(d.boardMessage);
    }
    if (category) {
      el('category-search').dataset.confirmedValue = draft.confirmedValue || '';
      if (typeof updateSelectedCategory === 'function') updateSelectedCategory();
      currentDropsCampaignNo = draft.dropsAvailable;
      isDropsActive = !!d.dropsCampaignNo;
      isDropsSupported = !!draft.dropsSupported;
      updateDropsBadgeUI();
    }
    if (conflict) showToast('최신 방송 설정 유지', 'warn', '서버에서도 바뀐 항목은 이전 편집값으로 덮어쓰지 않았습니다.');
  }

  function schedule() {
    if (applying || !localInteraction) return;
    clearTimeout(timer);
    timer = setTimeout(() => {
      const state = capture();
      const serialized = JSON.stringify(state);
      if (serialized === lastSerialized) return;
      // 다른 독에서 같은 편집을 보고 있다면 직접 원복한 항목도 한 번만 전달한다.
      const previous = lastState;
      lastState = state;
      lastSerialized = serialized;
      let outgoing = state;
      if (broadcastSettingsLoaded && previous?.channel === state.channel && previous.draft?.changes) {
        const changes = {...state.draft?.changes};
        for (const [key, {base, value}] of Object.entries(previous.draft.changes)) {
          if (!changes[key] && base === savedBroadcastBaseline[key]) changes[key] = {base, value:base, undo:value};
        }
        if (Object.keys(changes).length) outgoing = {...state, draft:captureDraft(changes)};
      }
      post({state:outgoing});
    }, 80);
  }

  async function applyState(state) {
    if (!state || state.channel !== userChannelId) return;
    const opens = [];
    for (const [id, toggle] of Object.entries(panels)) {
      if (Boolean(state.panels?.[id]) !== Boolean(el(id)?.classList.contains('open'))) toggle();
    }
    switchSettingsTab(state.settingsTab);
    if (state.panels?.['urls-panel']) switchUrlsPanelTab(state.urlsTab);
    if (state.remoteTab !== activeRemoteTab) switchRemoteTab(state.remoteTab);
    if (state.missionSort !== activeMissionSort) setMissionSort(state.missionSort);
    if (state.volumeDrawer !== Boolean(el('remote-vol-drawer')?.classList.contains('open'))) {
      if (state.volumeDrawer) openRemoteVolumeDrawer(); else closeRemoteVolumeDrawer();
    }
    if (state.filterEditor) {
      if (!el('remote-filter-editor')?.open && typeof openRemoteFilterEditor === 'function') openRemoteFilterEditor();
    } else if (typeof closeRemoteFilterEditor === 'function') {
      closeRemoteFilterEditor(false);
    }
    if (state.drawer) {
      if (!el('menu-drawer')?.classList.contains('open')) openMenuDrawer();
      if (state.menuPopover) {
        if (!visible(state.menuPopover)) openMenuFeature(state.menuPopover.replace('popover-', ''));
      } else closeMenuLeftPopovers();
    } else closeMenuDrawer();
    for (const [id, actions] of Object.entries(modals)) {
      if (Boolean(state.modals?.[id]) !== visible(id)) opens.push(Promise.resolve(actions[state.modals?.[id] ? 0 : 1]()));
    }
    await Promise.all(opens);
    if (state.menuPopover && !visible(state.menuPopover)) openMenuLeftPopover(state.menuPopover);
    if (state.panels?.['party-panel'] && ['create', 'join'].includes(state.partyStep) && !currentPartyInfo?.participating) showPartySubView(state.partyStep);
    const elements = syncElements();
    for (const box of elements.renames) box.classList.toggle('hidden', !state.presetRenames?.includes(box.id));
    elements.details.forEach((detail,index) => { detail.open = !!state.details?.[index]; });
    if (state.overlay) await window.applyOverlayEditorView?.(state.overlay);
    if (state.channel !== userChannelId) return;
    if (state.draft?.changes && broadcastSettingsLoaded) applyDraft(state.draft);
    if (Boolean(state.tagInput) !== isTagInputOpen) {
      if (state.tagInput) openTagInput(); else closeTagInput();
    }
    for (const [id, value] of Object.entries(state.controls || {})) {
      const control = el(id);
      if (!syncControl(control) || !value || typeof value.value !== 'string') continue;
      if (control.value !== value.value) control.value = value.value;
      if(id==='remote-fever-volume')window.feverRemote?.syncDraft(value.value);
      if (typeof value.checked === 'boolean' && control.checked !== value.checked) control.checked = value.checked;
    }

    const timeout = el('select-watchdog-timeout');
    if (timeout && state.controls?.[timeout.id]) syncWatchdogTimeoutControls(timeout.value);
    syncStreamOptionIconButtons();
    setCategoryErrorState(Boolean(state.categoryError));
    checkBroadcastStateDirty();
    if (state.replay !== visible('popover-replay-menu')) toggleReplayMenu();
    window.setWatchPartyListOpen?.(!!state.watchPartyOpen);
    window.setWatchPartyListHover?.(state.watchPartyHover || '');
    if (Boolean(state.channelMenu) !== visible('channel-popover-menu')) toggleChannelMenu();
    const dropdown = el('category-dropdown');
    if (dropdown) {
      if (state.categoryOpen) {
        await refreshCategoryPicker();
      } else dropdown.style.display = 'none';
    }
    for (const area of scrollAreas()) {
      if (!(area.id in (state.scrolls || {}))) {
        area.scrollTop = 0;
        rememberScroll(area);
      }
    }
    for (const [id, ratio] of Object.entries(state.scrolls || {})) {
      const area = el(id);
      if (area && typeof ratio === 'number') {
        area.scrollTop = ratio * (area.scrollHeight - area.clientHeight);
        rememberScroll(area);
      }
    }
  }

  window.applyDockUI = async message => {
    if (!message || message.sequence <= sequence) return;
    if (message.state?.channel && (!broadcastSettingsLoaded || message.state.channel !== userChannelId)) return;
    sequence = message.sequence;
    if (message.source === source) return;
    if (message.scroll) { applyScroll(message.scroll); return; }
    if (message.confirm !== undefined) return;
    if (applying) { queued = message; return; }
    applying = true;
    clearTimeout(timer);
    try { await applyState(message.state); }
    catch (error) { console.warn('독 화면 동기화 실패', error); }
    finally {
      // Toggle helpers and awaited renderers can replace fields during restore.
      indexDirty = true;
      lastState = capture();
      lastSerialized = JSON.stringify(lastState);
      applying = false;
      if (queued) { const next = queued; queued = null; sequence = next.sequence - 1; window.applyDockUI(next); }
    }
  };
  const userChanged = () => { if (!applying) localInteraction = true; schedule(); };
  document.addEventListener('input', userChanged, true);
  document.addEventListener('change', userChanged, true);
  document.addEventListener('click', userChanged, true);
  document.addEventListener('wheel', userChanged, {passive:true,capture:true});
  document.addEventListener('scroll', event => {
    const area = event.target === document ? document.scrollingElement : event.target;
    if (!area) return;
    rememberScroll(area);
    if (applying || remoteScrolls.has(area)) return;
    const id = area === document.scrollingElement ? '__document' : area.id;
    if (!id) return;
    const range = area.scrollHeight-area.clientHeight;
    if (range <= 0) return;
    pendingScroll = {channel:userChannelId,id,ratio:Math.round(area.scrollTop/range*10000)/10000};
    if (!scrollSending && scrollFrame === null) scrollFrame = requestAnimationFrame(sendScrollFrame);
    schedule();
  }, true);
  document.addEventListener('wheel', () => remoteScrolls.clear(), {passive:true,capture:true});
  document.addEventListener('pointerdown', () => remoteScrolls.clear(), true);
  document.addEventListener('keydown', event => {
    if (['ArrowUp','ArrowDown','PageUp','PageDown','Home','End',' '].includes(event.key)) remoteScrolls.clear();
    if (event.key === 'Escape') userChanged();
  }, true);
  observer = new MutationObserver(records => onViewChanges(records));
  observer.observe(document.body, {subtree:true, childList:true, attributes:true, attributeFilter:['class','hidden','open','id','type','readonly']});
  // Some synchronized values are represented by a single attribute, not a class.
  for (const [id, attribute] of [['category-dropdown','style'], ['tag-inline-box','style'], ['watch-party-list','data-hover'], ['thumbnail-summary-img','src']]) {
    const element = el(id);
    if (element) observer.observe(element, {attributes:true, attributeFilter:['class','hidden','open','id',attribute], childList:true, subtree:true});
  }
  window.restoreDockUI = () => apiFetch('/dock-ui').then(response => response.ok ? response.json() : null).then(message => { if (message) window.applyDockUI(message); }).catch(() => {});
  window.restoreDockUI();
})();
