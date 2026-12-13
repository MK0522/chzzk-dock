// Main docks share draft inputs and navigation through the existing local server.
(() => {
  if (typeof EventSource === 'undefined') return;
  const source = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  const panels = {'settings-panel': () => toggleSettings(), 'urls-panel': () => toggleUrlsPanel(), 'remote-panel': () => toggleRemotePanel(), 'party-panel': () => togglePartyPanel()};
  // Committed values arrive via app-settings; do not overwrite them with a stale UI snapshot.
  const savedSettingsControls = new Set([
    'input-font-scale-pct', 'slider-font-scale', 'toggle-show-viewer-count', 'toggle-popup-on-start',
    'toggle-shutdown-notify', 'toggle-enable-gpu', 'toggle-external-browser', 'toggle-beta-updates',
    'toggle-auto-check-update', 'toggle-donation-banner', 'toggle-remote-card-pulse', 'toggle-split-stream-options'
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
  let lastState = '';
  let confirmOwner = null;
  let sending = Promise.resolve();
  let localInteraction = false;
  let pendingScroll = null;
  let scrollSending = false;
  let scrollFrame = null;
  let lastScrollSent = 0;
  const remoteScrolls = new Map();
  const el = id => id === '__document' ? document.scrollingElement : document.getElementById(id);
  const visible = id => !!el(id) && !el(id).classList.contains('hidden');
  const post = message => {
    sending = sending.catch(() => {}).then(() => apiFetch('/dock-ui', {method:'POST', body:JSON.stringify({source, ...message})}));
    return sending;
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
    const existing = remoteScrolls.get(area);
    if (existing) { existing.ratio = scroll.ratio; return; }
    const target = {ratio:scroll.ratio};
    remoteScrolls.set(area,target);
    function step() {
      if (remoteScrolls.get(area) !== target) return;
      const position = target.ratio * Math.max(0,area.scrollHeight-area.clientHeight);
      const delta = position-area.scrollTop;
      const done = Math.abs(delta) < 1 || matchMedia('(prefers-reduced-motion: reduce)').matches;
      area.scrollTop = done ? position : area.scrollTop + delta * .4;
      if (done) {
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
    state.presetRenames = Array.from(document.querySelectorAll('[id^="rename-box-"]')).filter(box => !box.classList.contains('hidden')).map(box => box.id);
    state.details = Array.from(document.querySelectorAll('details:not(#party-donation-draft details)')).map(detail => detail.open);
    state.settingsTab = ['general','ui','shortcuts','info'].find(tab => !el(`tab-content-${tab}`)?.classList.contains('hidden')) || 'general';
    state.urlsTab = typeof activeUrlsPanelTab === 'string' ? activeUrlsPanelTab : 'layers';
    state.replay = visible('popover-replay-menu');
    state.watchPartyOpen = visible('watch-party-list');
    state.watchPartyHover = el('watch-party-list')?.dataset.hover || '';
    state.channelMenu = visible('channel-popover-menu');
    state.remoteTab = activeRemoteTab;
    state.missionSort = activeMissionSort;
    state.volumeDrawer = el('remote-vol-drawer')?.classList.contains('open') || false;
    state.filterColor = visible('filter-color-popover') ? activeFilterColorKey : null;
    state.tagInput = isTagInputOpen;
    state.categoryOpen = el('category-dropdown')?.style.display === 'block';
    state.categoryError = visible('category-error-msg');
    state.thumbnailView = !el('broadcast-card-thumbnail')?.classList.contains('hidden');
    state.overlay = window.captureOverlayEditorView?.() || null;
    if (broadcastSettingsLoaded) {
      const draft = captureCurrentBroadcastState();
      state.draft = {...draft, tagList:[...currentTags], party:activeWatchParty, dropsSupported:isDropsSupported, dropsAvailable:currentDropsCampaignNo};
    }
    for (const control of document.querySelectorAll('input[id],select[id],textarea[id]')) {
      if (control.closest('#party-donation-draft, #popover-chatmode')) continue;
      if (control.id.startsWith('dsetting-') || savedSettingsControls.has(control.id)) continue;
      if (control.type === 'file' || control.type === 'password' || control.readOnly || /cookie|stream.?key|nid_|password|token|invite/i.test(control.id)) continue;
      state.controls[control.id] = {value:control.value, checked:control.checked};
    }
    for (const area of document.querySelectorAll('[id]')) {
      const range = area.scrollHeight - area.clientHeight;
      if (range > 0 && area.scrollTop > 0) state.scrolls[area.id] = Math.round(area.scrollTop / range * 10000) / 10000;
    }
    if (visible('modal-custom-confirm')) {
      if (!confirmOwner) confirmOwner = source;
      state.confirm = {
        owner:confirmOwner,
        title:el('confirm-modal-title')?.textContent || '',
        message:el('confirm-modal-message')?.textContent || '',
        submessage:el('confirm-modal-submessage')?.textContent || '',
        icon:el('confirm-modal-icon')?.textContent || '',
        checkboxLabel:el('confirm-modal-checkbox')?.parentElement.textContent.trim() || '',
        checkboxChecked:!!el('confirm-modal-checkbox')?.checked,
        buttons:Array.from(el('confirm-modal-buttons')?.children || []).map(button => ({text:button.textContent, className:button.className})),
      };
    } else confirmOwner = null;
    return state;
  }

  function schedule() {
    if (applying || !localInteraction) return;
    clearTimeout(timer);
    timer = setTimeout(() => {
      const state = capture();
      const serialized = JSON.stringify(state);
      if (serialized === lastState) return;
      lastState = serialized;
      post({state});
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
    if (state.filterColor) openFilterColorPopover(null, state.filterColor);
    else closeFilterColorPopover();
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
    for (const box of document.querySelectorAll('[id^="rename-box-"]')) box.classList.toggle('hidden', !state.presetRenames?.includes(box.id));
    document.querySelectorAll('details:not(#party-donation-draft details)').forEach((detail,index) => { detail.open = !!state.details?.[index]; });
    if (state.overlay) await window.applyOverlayEditorView?.(state.overlay);
    if (state.draft && broadcastSettingsLoaded) {
      const d = state.draft;
      if (el('select-watch-party')?.value !== d.watchPartyNo) {
        if (el('select-watch-party')) el('select-watch-party').value = d.watchPartyNo;
        if (d.party && d.watchPartyNo) applyWatchPartyLock(d.party, false);
        else releaseWatchPartyLock(false);
      }
      applyBroadcastFieldsToForm({defaultLiveTitle:d.title, category:{categoryId:d.categoryId, categoryType:d.categoryType, categoryValue:d.categoryValue}, tags:d.tagList, adult:d.adult, clipActive:d.clipActive, krOnlyViewing:!d.overseas, paidPromotion:d.paidPromotion, replayPublishType:d.replayPublishType});
      currentLiveSetting.defaultThumbnailImageUrl = d.thumbnail || null;
      currentDonationBoardMessage = d.boardMessage;
      currentDropsCampaignNo = d.dropsAvailable;
      isDropsActive = !!d.dropsCampaignNo;
      isDropsSupported = !!d.dropsSupported;
      updateThumbnailToolbarButton();
      updateDropsBadgeUI();
    }
    if (Boolean(state.tagInput) !== isTagInputOpen) {
      if (state.tagInput) openTagInput(); else closeTagInput();
    }
    for (const [id, value] of Object.entries(state.controls || {})) {
      if (id.startsWith('dsetting-') || savedSettingsControls.has(id)) continue;
      const control = el(id);
      if (!control || control.closest('#popover-chatmode') || !['INPUT','SELECT','TEXTAREA'].includes(control.tagName) || control.type === 'file' || control.type === 'password' || control.readOnly) continue;
      control.value = value.value;
      if (typeof value.checked === 'boolean') control.checked = value.checked;
    }
    const timeout = el('select-watchdog-timeout');
    if (timeout && state.controls?.[timeout.id]) syncWatchdogTimeoutControls(timeout.value);
    window.renderWatchPartyList?.();
    syncStreamOptionIconButtons();
    setCategoryErrorState(Boolean(state.categoryError));
    checkBroadcastStateDirty();
    if (state.replay !== visible('popover-replay-menu')) toggleReplayMenu();
    window.setWatchPartyListOpen?.(!!state.watchPartyOpen);
    window.setWatchPartyListHover?.(state.watchPartyHover || '');
    if (Boolean(state.channelMenu) !== visible('channel-popover-menu')) toggleChannelMenu();
    toggleBroadcastThumbView(Boolean(state.thumbnailView));
    const dropdown = el('category-dropdown');
    if (dropdown) {
      if (state.categoryOpen) {
        const query = el('category-search')?.value.trim();
        if (query) await searchCategories(query);
        else await renderFavoritesDropdown();
      } else dropdown.style.display = 'none';
    }
    if (state.confirm) {
      confirmOwner = state.confirm.owner;
      if (confirmOwner !== source) {
        showNoticeModal({title:state.confirm.title, message:state.confirm.message, submessage:state.confirm.submessage,
          icon:state.confirm.icon, checkboxLabel:state.confirm.checkboxLabel, checkboxChecked:state.confirm.checkboxChecked,
          buttons:state.confirm.buttons.map((button,index) => ({...button,onClick:() => post({owner:confirmOwner,confirm:index})}))});
      }
    } else if (confirmOwner) {
      window.__resolveConfirmModal(false);
      confirmOwner = null;
    }
    if (state.confirm && el('confirm-modal-checkbox')) el('confirm-modal-checkbox').checked = state.confirm.checkboxChecked;
    for (const area of document.querySelectorAll('[id]')) {
      if (area.scrollTop > 0 && !(area.id in (state.scrolls || {}))) area.scrollTop = 0;
    }
    for (const [id, ratio] of Object.entries(state.scrolls || {})) {
      const area = el(id);
      if (area && typeof ratio === 'number') area.scrollTop = ratio * (area.scrollHeight - area.clientHeight);
    }
  }

  window.applyDockUI = async message => {
    if (!message || message.sequence <= sequence) return;
    if (message.state?.draft && !broadcastSettingsLoaded) return;
    sequence = message.sequence;
    if (message.source === source) return;
    if (message.scroll) { applyScroll(message.scroll); return; }
    if (message.confirm !== undefined) {
      if (message.owner === source) el('confirm-modal-buttons')?.children[message.confirm]?.click();
      return;
    }
    if (applying) { queued = message; return; }
    applying = true;
    clearTimeout(timer);
    try { await applyState(message.state); }
    catch (error) { console.warn('독 화면 동기화 실패', error); }
    finally {
      lastState = JSON.stringify(capture());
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
    if (!area || applying || remoteScrolls.has(area)) return;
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
  document.addEventListener('keydown', event => { if (event.key === 'Escape') userChanged(); });
  new MutationObserver(schedule).observe(document.body, {subtree:true, childList:true, attributes:true, attributeFilter:['class','hidden','open']});
  window.restoreDockUI = () => apiFetch('/dock-ui').then(response => response.ok ? response.json() : null).then(message => { if (message) window.applyDockUI(message); }).catch(() => {});
  window.restoreDockUI();
})();
