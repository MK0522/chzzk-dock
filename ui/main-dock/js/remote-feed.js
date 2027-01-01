// A snapshot populates the list. Only live packets can trigger a notification.
window.remoteLive = (() => {
  const seen = new Set();
  const pending = new Map();
  const PULSE_MS = 2220, MAX_PULSES = 4;
  let pulses = []; // Oldest to newest, independent of the feed history.
  function startPulse(id, now) {
    pulses = pulses.filter(p => p.id !== id && now - p.start < PULSE_MS);
    pulses.push({id, start: now});
    if (pulses.length > MAX_PULSES) pulses.shift();
  }
  const byId = id => document.getElementById(id);
  const isOpen = () => byId('remote-panel')?.classList.contains('open');
  const viewToken = Date.now().toString(36) + '-' + Math.random().toString(36).slice(2);
  let channel = '', online = false, stateTimer, focusKey, generation = null;
  let historyScope = '', historyRevision = 0, lastSequence = 0;
  function currentGeneration(next) {
    if (!Number.isSafeInteger(next)) return true; // legacy local reads
    if (generation != null && next < generation) return false;
    if (generation != null && next > generation) reset();
    generation = next;
    return true;
  }
  function resetHistory() {
    historyScope = '';
    historyRevision = 0;
  }
  function acceptHistory(typeFilters, data) {
    if (!currentGeneration(data.generation)) return false;
    if (typeFilters !== historyScope) {
      historyScope = typeFilters;
      historyRevision = 0;
    }
    if (data.revision > 0) {
      if (data.revision <= historyRevision) return false;
      historyRevision = data.revision;
    }
    return true;
  }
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
    clearTimeout(stateTimer);
    stateTimer = null;
    generation = null;
    historyScope = '';
    historyRevision = 0;
    lastSequence = 0;
    resetRemoteControls();
    seen.clear();
    pending.clear();
    pulses.length = 0;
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
    if (type.startsWith('PREDICTION_') || type.startsWith('FEVERTIME_') || (type.startsWith('PARTY_') && type !== 'PARTY_DONATION')) return true;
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
        const prev = pulses.findIndex(p => p.id === id);
        if (prev >= 0) {
          const other = pulses.findIndex(p => p.id === resolved);
          pulses[prev].id = resolved;
          if (other >= 0) pulses.splice(Math.min(prev, other), 1);
        }
      }
    }
    return recent.concat(items).slice(0, 20);
  }

  function markCards() {
    const now = Date.now();
    pulses = pulses.filter(p => now - p.start < PULSE_MS);
    const cards = document.querySelectorAll('#remote-panel [data-feed-key]');
    if (focusKey) {
      const focused = Array.from(cards).find(card => card.dataset.feedKey === focusKey);
      if (focused) {
        startPulse(focusKey, now);
        focusKey = null;
        focused.scrollIntoView({block:'nearest'});
      }
    }
    const pulseEnabled = IS_STANDALONE_REMOTE_VIEW
      ? document.documentElement.dataset.remoteCardPulse !== 'false' : byId('toggle-remote-card-pulse')?.checked;
    for (const card of cards) {
      const pulse = pulses.find(p => p.id === card.dataset.feedKey);
      if (!pulseEnabled || !pulse) {
        if (card.dataset.pulseStart != null) {
          card.classList.remove('remote-fresh');
          delete card.dataset.pulseStart;
        }
        continue;
      }
      const start = String(pulse.start);
      if (card.dataset.pulseStart === start) continue;
      card.dataset.pulseStart = start;
      const elapsed = now - Number(start);
      card.style.setProperty('--pulse-delay', -elapsed + 'ms');
      card.classList.remove('remote-fresh');
      card.classList.add('remote-fresh');
      setTimeout(() => {
        if (card.dataset.pulseStart === start) card.classList.remove('remote-fresh');
      }, PULSE_MS - elapsed);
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
      setRemoteFilterChip('DONATION', true);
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
    if (data.kind === 'transport-reconnected' || data.kind === 'transport-restarting') {
      // The first theme packet has already verified the parent Go instance.
      // Keep the account/history versions and seen IDs on same-process reconnect.
      lastSequence = 0;
      newsFeedReqSeq++;
      isFetchingNewsFeed = false;
      if (data.kind === 'transport-reconnected' && isOpen() && !document.hidden) fetchNewsFeed(true);
      return;
    }
    if (data.kind === 'disconnected') {
      if ((!data.channelId || data.channelId === userChannelId) &&
          (!Number.isSafeInteger(data.generation) || generation == null || data.generation >= generation)) online = false;
      return;
    }
    if (!userChannelId || data.channelId !== userChannelId) return;
    if (channel && channel !== userChannelId) reset();
    if (!currentGeneration(data.generation)) return;
    channel = userChannelId;
    window.feverTime?.onEvent(data);
    window.feverRemote?.onEvent(data);
    if (data.kind === 'history') {
      if (isOpen() && data.history?.size === 20) {
        applyRemoteHistory(data.history.typeFilters, {...data.history, generation: data.generation});
      }
      return;
    }
    if (!data.local) online = true;
    if (Number.isSafeInteger(data.sequence) && data.sequence > 0) {
      const gap = lastSequence > 0 && data.sequence > lastSequence + 1;
      lastSequence = Math.max(lastSequence, data.sequence);
      if (gap && isOpen() && !document.hidden) fetchNewsFeed(true);
    }
    if (data.kind === 'ad-state' && isOpen() && !document.hidden) {
      refreshRemoteAdTimeline().then(() => {
        if (channel === userChannelId && isOpen() && !document.hidden && activeRemoteTab !== 'mission') {
          renderRemoteFeed(cachedNewsFeeds);
        }
      });
    }
    const item = data.item;
    if (typeof item?.newsFeedType === 'string') {
      const id = key(item);
      const aliases = [id, donationKey(item)].filter(Boolean);
      const duplicate = aliases.some(alias => seen.has(alias));
      for (const alias of aliases) seen.add(alias);
      while (seen.size > 512) seen.delete(seen.values().next().value);
      if (duplicate) return;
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
      startPulse(existing ? key(existing) : id, Date.now());
      if (activeRemoteTab !== 'mission') {
        if (!existing) cachedNewsFeeds = [item,...cachedNewsFeeds].slice(0,20);
        if (!document.hidden) renderRemoteFeed(cachedNewsFeeds);
      }
    }
    if (!isOpen() || document.hidden || (data.kind !== 'state' && data.kind !== 'connected') || stateTimer) return;
    stateTimer = setTimeout(()=>{
      stateTimer = null;
      if (isOpen() && !document.hidden && channel === userChannelId) loadRemoteState();
    },450);
  }
  return { receive, reset, resetHistory, key, merge, markCards, acceptHistory, observeGeneration: currentGeneration, viewToken, connected:()=>online };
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
