// A snapshot populates the list. Only live packets can trigger a notification.
window.remoteLive = (() => {
  const seen = new Set();
  const pending = new Map();
  const pulses = new Map();
  const byId = id => document.getElementById(id);
  const isOpen = () => byId('remote-panel')?.classList.contains('open');
  let channel = '', online = false, refreshTimer, focusKey, syncState = false;
  function donationKey(item) {
    const id = item.donationId;
    if (!(typeof id === 'string' && id.trim()) && !(Number.isSafeInteger(id) && id > 0)) return '';
    return 'donation:' + item.newsFeedType + ':' + id;
  }
  const key = item => item.newsFeedNo != null ? 'feed:' + item.newsFeedNo :
    donationKey(item) || JSON.stringify([item.newsFeedType, item.createdDate, item.user?.nickname, item.payAmount, item.donationText]);

  // Socket and HTTP may differ in whether the same donation has a feed number.
  function findFeed(items, item) {
    const id = key(item), donation = donationKey(item);
    return items.find(row => key(row) === id || (donation &&
      (row.newsFeedNo == null) !== (item.newsFeedNo == null) && donationKey(row) === donation));
  }

  function reset() {
    channel = '';
    online = false;
    focusKey = null;
    clearTimeout(refreshTimer);
    refreshTimer = null;
    syncState = false;
    resetRemoteControls();
    seen.clear();
    pending.clear();
    pulses.clear();
    cachedNewsFeeds = [];
    newsFeedReqSeq++;
    isFetchingNewsFeed = false;
    for (const id of ['donation-banner', 'remote-feed-list', 'remote-mission-active-list', 'remote-mission-completed-list']) {
      byId(id)?.replaceChildren();
    }
  }

  function matches(item) {
    const type = item.newsFeedType;
    if (activeRemoteTab === 'party') return type.startsWith('PARTY');
    if (activeRemoteTab === 'mission') return type.includes('MISSION');
    if (activeRemoteTab === 'video') return type.includes('VIDEO');
    if (!Object.values(remoteFilterChips).some(Boolean)) return false;
    if (type.startsWith('PREDICTION_') || (type.startsWith('PARTY_') && type !== 'PARTY_DONATION')) return true;
    return remoteFilterChips[getFeedCategoryKey(type)];
  }

  function merge(items) {
    const now = Date.now();
    const recent = [];
    for (const [id, event] of pending) {
      const row = findFeed(items, event.item);
      if (row || now - event.time > 15000) pending.delete(id);
      else if (matches(event.item)) recent.unshift(event.item);
      if (row && key(row) !== id) {
        const resolved = key(row);
        if (focusKey === id) focusKey = resolved;
        if (pulses.has(id)) pulses.set(resolved, pulses.get(id));
        pulses.delete(id);
      }
    }
    return recent.concat(items).slice(0, 20);
  }

  function markCards() {
    const now = Date.now();
    for (const [id, start] of pulses) if (now-start >= 2220) pulses.delete(id);
    for (const card of document.querySelectorAll('#remote-panel [data-feed-key]')) {
      const id = card.dataset.feedKey;
      if (id === focusKey) {
        focusKey = null;
        card.scrollIntoView({block:'nearest'});
        pulses.set(id, now);
      }
      if (!pulses.has(id) || !byId('toggle-remote-card-pulse')?.checked) continue;
      const elapsed = now - pulses.get(id);
      card.style.setProperty('--pulse-delay', -elapsed + 'ms');
      card.classList.add('remote-fresh');
      setTimeout(() => card.classList.remove('remote-fresh'), 2220 - elapsed);
    }
  }

  function banner(item, id) {
    const stack = byId('donation-banner');
    if (!stack || !byId('toggle-donation-banner')?.checked || IS_STANDALONE_REMOTE_VIEW) return;
    const sender = item.anonymous ? '익명의 후원자' : item.user?.nickname || '후원자';
    const amount = extractFeedAmount(item, {});
    const message = extractFeedText(item, {});
    const open = () => {
      if (channel !== userChannelId) return;
      focusKey = id;
      pending.set(id, {item, time:Date.now()});
      remoteFilterChips.DONATION = true;
      byId('feed-filter-donation')?.classList.add('on');
      if (activeRemoteTab !== 'all') cachedNewsFeeds = [];
      activeRemoteTab = 'all';
      if (isOpen()) switchRemoteTab('all');
      else toggleRemotePanel();
      if (!isOpen()) return;
      cachedNewsFeeds = merge(cachedNewsFeeds);
      renderRemoteFeed(cachedNewsFeeds);
      stack.replaceChildren();
    };
    const row = domEl('div', {className:'remote-gift'},
      domEl('div', {}, domEl('strong', {text:sender}),
        domEl('b', {text:amount ? amount.toLocaleString() + ' 치즈' : '새 후원'}),
        message ? domEl('p', {text:message}) : null),
      domEl('button', {type:'button', text:'리모컨', on:{click:open}}),
      domEl('button', {type:'button', text:'×', attrs:{'aria-label':'닫기'}, on:{click:()=>row.remove()}}));
    stack.prepend(row);
    while (stack.children.length > 2) stack.lastElementChild.remove();
    setTimeout(()=>row.remove(),6500);
  }

  function receive(data) {
    if (data.kind === 'disconnected') {
      if (!data.channelId || data.channelId === userChannelId) online = false;
      return;
    }
    if (!userChannelId || data.channelId !== userChannelId) return;
    if (channel && channel !== userChannelId) reset();
    channel = userChannelId;
    if (!data.local) online = true;
    const item = data.item;
    if (typeof item?.newsFeedType === 'string') {
      const id = key(item);
      if (seen.has(id) && !item.newsFeedType.includes('MISSION') && !item.newsFeedType.includes('VIDEO')) return;
      seen.add(id);
      if (seen.size > 256) seen.delete(seen.values().next().value);
      if (!isOpen()) {
        if (data.kind === 'donation' || item.newsFeedType === 'PARTY_DONATION') banner(item,id);
        return;
      }
      if (!matches(item)) return;
      const existing = findFeed(cachedNewsFeeds, item);
      if (!existing) {
        pending.set(id,{item,time:Date.now()});
        if (pending.size > 20) pending.delete(pending.keys().next().value);
      }
      pulses.set(existing ? key(existing) : id, Date.now());
      if (activeRemoteTab !== 'mission') {
        if (!existing) cachedNewsFeeds = [item,...cachedNewsFeeds].slice(0,20);
        renderRemoteFeed(cachedNewsFeeds);
      }
    }
    if (!isOpen()) return;
    if (data.kind === 'state' || data.kind === 'connected') syncState = true;
    if (refreshTimer) return;
    refreshTimer = setTimeout(()=>{
      refreshTimer = null;
      if (!isOpen() || channel !== userChannelId) return;
      if (syncState) loadRemoteState();
      syncState = false;
      fetchNewsFeed(true);
    },450);
  }
  return { receive, reset, key, merge, markCards, connected:()=>online };
})();

window.receiveRemoteFeed = window.remoteLive.receive;

// Diagnostics stay on the local server; never forward event data or exception text.
window.reportRemoteIssue = (() => {
  const allowed = new Set(['FEED_FAILED', 'STATE_FAILED', 'STALE_ACTION', 'CONTROL_BLOCKED', 'ACTION_FAILED',
    'SKIP_DISABLED', 'VOLUME_DISABLED', 'MISSION_DISABLED', 'SSE_LOST', 'LIVE_RENDER_FAILED']);
  const last = new Map();
  return code => {
    const now = Date.now();
    if (!allowed.has(code) || now - last.get(code) < 2000 || typeof apiFetch !== 'function') return;
    last.set(code, now);
    apiFetch('/chzzkdock/remote/diagnostic', {
      method: 'POST', body: JSON.stringify(code), skipSessionCheck: true, timeout: 2000
    }).catch(() => {});
  };
})();

document.getElementById('remote-panel')?.addEventListener?.('pointerdown', event => {
  const el = event.target?.closest?.('button:disabled, input:disabled');
  if (!el) return;
  const code = el.id === 'btn-remote-skip' ? 'SKIP_DISABLED' :
    el.closest('#remote-vol-drawer') ? 'VOLUME_DISABLED' :
    el.closest('#remote-tab-content-mission') ? 'MISSION_DISABLED' : 'CONTROL_BLOCKED';
  window.reportRemoteIssue(code);
}, true);

async function saveRemotePreference(input, field) {
  const value = input.checked;
  input.disabled = true;
  if (!await saveAppSettingField(field, value)) input.checked = !value;
  input.disabled = false;
  if (!document.getElementById('toggle-donation-banner').checked) {
    document.getElementById('donation-banner').replaceChildren();
  }
}

function remoteEmpty(message, action, click) {
  const box = domEl('div', {className:'remote-empty',text:message},
    domEl('button', {type:'button',text:action,on:{click}}));
  document.getElementById('remote-feed-list').replaceChildren(box);
}
