function showToast(msg, type = 'success') {
  const t = document.getElementById('mini-toast');
  if (!t) return;
  t.className = `show ${type}`;
  t.textContent = msg;
  clearTimeout(t._timer);
  t._timer = setTimeout(() => {
    t.className = '';
  }, 2000);
}

let statusRetryTimer = null;
let statusRequestPending = null;
let chatModeRevision = 0;
let settingsChangesPending = 0;
let miniConnectFadeTimer = null;
let hasMiniSyncedOnce = false;
let lastMiniSyncHadError = false;
let miniSubscriptionAvailable = true;
let lastSlowSec = '0';

function applyMiniSubscriptionLock(available, unconfirmed = false) {
  miniSubscriptionAvailable = available !== false;
  const elSub = document.getElementById('toggle-d-sub');
  const labelSub = document.getElementById('label-d-sub');
  const lockSub = document.getElementById('lock-d-sub');
  if (elSub) {
    elSub.disabled = !miniSubscriptionAvailable;
    if (!miniSubscriptionAvailable) elSub.checked = false;
  }
  if (labelSub) {
    if (miniSubscriptionAvailable) {
      labelSub.classList.remove('mini-sub-locked');
      labelSub.title = '구독 알림 On/Off';
    } else {
      labelSub.classList.add('mini-sub-locked');
      labelSub.title = '구독 미활성 채널 (프로/파트너 전용)';
    }
  }
  if (lockSub && lockSub.style) {
    lockSub.style.display = miniSubscriptionAvailable ? 'none' : 'inline';
  }
}

function setMiniConnectionState(state, text = '') {
  const frame = document.getElementById('mini-frame');
  const label = document.getElementById('mini-status-label');
  const rows = document.getElementById('mini-controls-rows');
  if (miniConnectFadeTimer !== null) {
    clearTimeout(miniConnectFadeTimer);
    miniConnectFadeTimer = null;
  }
  if (frame) {
    frame.className = `mini-frame state-${state}`;
  }
  if (label) {
    label.textContent = text;
  }
  if (rows && rows.classList) {
    if (!hasMiniSyncedOnce && (state === 'error' || state === 'loading')) {
      rows.classList.add('mini-controls-dim');
    } else {
      rows.classList.remove('mini-controls-dim');
    }
  }
  if (state === 'connected') {
    miniConnectFadeTimer = setTimeout(() => {
      miniConnectFadeTimer = null;
      const f = document.getElementById('mini-frame');
      const l = document.getElementById('mini-status-label');
      if (f) f.className = 'mini-frame state-idle';
      if (l) l.textContent = '';
    }, 2000);
  }
}

function beginSettingsChange() {
  settingsChangesPending++;
  clearTimeout(statusRetryTimer);
  statusRetryTimer = null;
  statusRequestPending = null;
  document.getElementById('sync-icon')?.classList.remove('animate-spin');
}

function endSettingsChange() {
  if (--settingsChangesPending === 0) fetchAllStatus(false, { silent: true });
}

function scheduleStatusRetry() {
  if (statusRetryTimer === null) {
    statusRetryTimer = setTimeout(() => {
      statusRetryTimer = null;
      fetchAllStatus(true);
    }, 10000);
  }
}

function syncMiniChatMode(chat) {
  const elEmoji = document.getElementById('toggle-emoji');
  const elSlow = document.getElementById('select-slow');
  if (elEmoji) elEmoji.checked = !!chat.emojiOnly;
  const slowVal = String(chat.slowSec || 0);
  lastSlowSec = slowVal;
  if (elSlow) elSlow.value = slowVal;
}

async function fetchAllStatus(isRetry = false, options = {}) {
  if (statusRequestPending || settingsChangesPending) return;
  const isManual = !!(options && options.manual);
  const isSilent = !!(options && options.silent);
  const request = {};
  const revision = chatModeRevision;
  statusRequestPending = request;
  if (statusRetryTimer !== null) {
    clearTimeout(statusRetryTimer);
    statusRetryTimer = null;
  }
  const syncIcon = document.getElementById('sync-icon');
  if (syncIcon) syncIcon.classList.add('animate-spin');
  if (!hasMiniSyncedOnce || isRetry) {
    setMiniConnectionState('loading', isRetry ? '재연결 중...' : '연결 확인 중...');
  }

  function showStatusFailure(loginRequired = false) {
    lastMiniSyncHadError = true;
    const loginMessage = '로그인 필요 (메인 독 확인)';
    if (!isRetry && !isSilent) {
      if (loginRequired) showToast(loginMessage, 'warn');
      else showToast('상태 조회 실패. 10초 후 다시 확인합니다.', 'error');
    }
    setMiniConnectionState('error', loginRequired ? loginMessage : '연결 끊김 · 10초 후 재시도');
    scheduleStatusRetry();
  }

  try {
    const profilePromise = (typeof chzzkApi.getProfile === 'function')
      ? chzzkApi.getProfile().catch(() => null)
      : Promise.resolve(null);
    const [chatRes, donRes, profRes] = await Promise.all([
      chzzkApi.getChatMode(),
      profilePromise.then(() => chzzkApi.getDonations()),
      profilePromise
    ]);

    if (statusRequestPending !== request) return;

    if (chatRes.status === 401 || donRes.status === 401) return showStatusFailure(true);
    if (!chatRes.ok || !donRes.ok) return showStatusFailure();
    const [chat, don] = await Promise.all([chatRes.json(), donRes.json()]);
    if (statusRequestPending !== request) return;
    if (revision === chatModeRevision) syncMiniChatMode(chat);
    syncDonationUI(don);

    if (profRes && profRes.ok) {
      const prof = await profRes.json().catch(() => null);
      if (statusRequestPending !== request) return;
      // A successful backend subscription read takes precedence over the public profile.
      applyMiniSubscriptionLock(!don.subscriptionUnsupported && !don.subscriptionUnavailable &&
        (typeof don.subscription === 'boolean' || prof?.subscriptionAvailable !== false), !!don.subscriptionUnavailable);
    } else {
      applyMiniSubscriptionLock(!don.subscriptionUnsupported && !don.subscriptionUnavailable, !!don.subscriptionUnavailable);
    }
    hasMiniSyncedOnce = true;
    if (isRetry || lastMiniSyncHadError) {
      lastMiniSyncHadError = false;
      setMiniConnectionState('connected', '연결 복구됨');
      showToast('상태 동기화 복구', 'success');
    } else {
      setMiniConnectionState('idle', '');
      if (isManual) showToast('동기화 완료', 'success');
    }
  } catch (e) {
    if (statusRequestPending !== request) return;
    showStatusFailure();
  } finally {
    if (statusRequestPending === request) {
      statusRequestPending = null;
      if (syncIcon) syncIcon.classList.remove('animate-spin');
    }
  }
}

function syncDonationUI(don) {
  if (!don) return;
  for (const target of ['chat', 'video', 'mission', 'subscription']) {
    const el = document.getElementById(getDonationElementId(target));
    if (el) el.checked = !!don[target];
  }
}

async function updateEmojiMode(enabled) {
  beginSettingsChange();
  try {
    const res = await chzzkApi.setEmojiMode(enabled);
    if (res.ok) {
      const data = await res.json();
      document.getElementById('toggle-emoji').checked = !!data.emojiOnly;
      showToast(data.emojiOnly ? '이모티콘 전용 ON' : '이모티콘 전용 OFF');
    } else {
      document.getElementById('toggle-emoji').checked = !enabled;
      showToast('변경 실패 (로그인 확인)', 'error');
    }
  } catch (e) {
    document.getElementById('toggle-emoji').checked = !enabled;
    showToast('통신 오류. 서버 연결을 확인하고 다시 시도하세요.', 'error');
  } finally {
    endSettingsChange();
  }
}

async function updateSlowMode(sec) {
  beginSettingsChange();
  const elSlow = document.getElementById('select-slow');
  try {
    const res = await chzzkApi.setSlowMode(sec);
    if (res.ok) {
      const data = await res.json();
      const slowVal = String(data.slowSec);
      lastSlowSec = slowVal;
      if (elSlow) elSlow.value = slowVal;
      showToast(data.slowSec > 0 ? `저속 모드 (${data.slowSec}초)` : '저속 모드 OFF');
    } else {
      if (elSlow) elSlow.value = lastSlowSec;
      showToast('변경 실패 (로그인 확인)', 'error');
    }
  } catch (e) {
    if (elSlow) elSlow.value = lastSlowSec;
    showToast('통신 오류. 서버 연결을 확인하고 다시 시도하세요.', 'error');
  } finally {
    endSettingsChange();
  }
}

async function toggleDonation(target, enabled) {
  const targetLower = target.toLowerCase();
  const el = document.getElementById(getDonationElementId(targetLower));
  if (targetLower === 'subscription' && !miniSubscriptionAvailable) {
    if (el) el.checked = false;
    showToast('구독 미활성 채널 (프로/파트너 전용)', 'warn');
    return;
  }
  beginSettingsChange();
  const nameMap = { chat: '채팅 후원', video: '영상 후원', mission: '미션 후원', subscription: '구독 알림' };

  try {
    const res = await chzzkApi.toggleDonation(targetLower, enabled);
    if (res.ok) {
      const latestDon = await res.json();
      syncDonationUI(latestDon);
      showToast(`${nameMap[targetLower]} ${enabled ? 'ON' : 'OFF'}`);
    } else {
      if (el) el.checked = !enabled;
      showToast(`${nameMap[targetLower]} 변경 실패`, 'error');
    }
  } catch (e) {
    if (el) el.checked = !enabled;
    showToast('통신 오류. 서버 연결을 확인하고 다시 시도하세요.', 'error');
  } finally {
    endSettingsChange();
  }
}

function getDonationElementId(target) {
  return 'toggle-d-' + (target === 'subscription' ? 'sub' : target);
}

async function openChatWebview() {
  try {
    const res = await chzzkApi.openChatWebview();
    if (res.ok) return;
    if (res.status === 409) {
      const data = await res.json().catch(() => null);
      showToast(data?.message || '채팅 창 상태를 확인한 뒤 다시 시도해 주세요.', 'warn');
    } else if ([401, 403].includes(res.status)) {
      showToast('메인 독에서 로그인과 채널을 확인해 주세요.', 'warn');
    } else {
      showToast('채팅창을 열지 못했습니다.', 'error');
    }
  } catch {
    showToast('독 연결을 확인한 뒤 다시 시도해 주세요.', 'error');
  }
}

const onMiniChatMode = (chat) => {
  chatModeRevision++;
  syncMiniChatMode(chat);
};
if (typeof initDockThemeSync === 'function') {
  initDockThemeSync({ onChatMode: onMiniChatMode });
} else if (typeof connectDockEvents === 'function') {
  connectDockEvents(null, onMiniChatMode);
}

// 최초 실행만 가로 폭을 참고하고 이후에는 이 독에서 선택한 배치를 따른다.
window.addEventListener('DOMContentLoaded', () => {
  const preferWide = document.getElementById('mini-layout-wide');
  let layout;
  try { layout = localStorage.getItem('chzzk_mini_layout'); } catch {}
  preferWide.checked = layout === 'wide' || (layout !== 'compact' && window.innerWidth >= 470);
  preferWide.addEventListener('change', () => {
    try { localStorage.setItem('chzzk_mini_layout', preferWide.checked ? 'wide' : 'compact'); } catch {}
  });
  fetchAllStatus();
});
window.addEventListener('DOMContentLoaded', () => {
  document.getElementById('mini-popup')?.addEventListener('click', () => openChatWebview());
  document.getElementById('mini-refresh')?.addEventListener('click', () => fetchAllStatus(false, { manual: true }));
  document.getElementById('toggle-emoji')?.addEventListener('change', (e) => updateEmojiMode(e.target.checked));
  document.getElementById('select-slow')?.addEventListener('change', (e) => updateSlowMode(Number(e.target.value)));
  document.getElementById('toggle-d-chat')?.addEventListener('change', (e) => toggleDonation('CHAT', e.target.checked));
  document.getElementById('toggle-d-video')?.addEventListener('change', (e) => toggleDonation('VIDEO', e.target.checked));
  document.getElementById('toggle-d-mission')?.addEventListener('change', (e) => toggleDonation('MISSION', e.target.checked));
  document.getElementById('toggle-d-sub')?.addEventListener('change', (e) => toggleDonation('subscription', e.target.checked));
});