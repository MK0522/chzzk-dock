// ============================================================
//  CHZZK OBS Dock - Moderation, Donations & Remote Controller
//  ui/main-dock/js/moderation.js
// ============================================================

var currentDonationState = {
  chatDonationActive: false,
  videoDonationActive: false,
  missionDonationActive: false
};

var currentChatModeState = {
  chatEmojiMode: false,
  chatSlowModeSec: 0
};

var currentRevenueDate = new Date(new Date().getFullYear(), new Date().getMonth(), 1);
var revenuePrivacyState = { total: true, settlement: true, count: true };
var revenueCache = {};
var cachedNewsFeeds = [];
var currentPartyInfo = null;
var isRemoteAlertPaused = false;
var activeRemoteTab = 'all';
var activeMissionSort = 'LATEST';
var locallySettledMissions = {};
var remotePollTimer = null;

var remoteFilterChips = {
  FOLLOW: true,
  SUB: true,
  DONATION: true,
  AD: true,
  SHOP: true
};

var customFilterColors = {};
var activeFilterColorKey = null;
const REMOTE_FILTER_LABELS = {
  FOLLOW: '팔로우',
  SUB: '구독',
  DONATION: '후원',
  AD: '광고',
  SHOP: '상품 구매'
};

var remoteVolumeTimers = {};

// ===== 공통 물방울 슬라이딩 알약 탭 헬퍼 =====
function moveLiquidPill(groupOrId, activeBtn, animate = true) {
  const group = typeof groupOrId === 'string' ? document.getElementById(groupOrId) : groupOrId;
  if (!group || !activeBtn) return;
  const pill = group.querySelector(':scope > .liquid-pill');
  if (!pill) return;
  if (!activeBtn.offsetWidth || !activeBtn.offsetHeight) return;
  if (!animate) pill.style.transition = 'none';
  pill.style.transform = 'none';
  pill.style.left = `${activeBtn.offsetLeft}px`;
  pill.style.top = `${activeBtn.offsetTop}px`;
  pill.style.width = `${activeBtn.offsetWidth}px`;
  pill.style.height = `${activeBtn.offsetHeight}px`;
  if (!animate) {
    void pill.offsetWidth;
    pill.style.transition = '';
  }
}

// ===== 팝오버 공통 레지스트리 & 제어 (채널, 채팅모드, 후원, 파티, 다시보기) =====
const POPOVER_REGISTRY = [
  {
    id: 'channel-popover-menu',
    triggerId: 'header-channel-name',
    onClose: () => {
      document.getElementById('channel-popover-menu')?.classList.add('hidden');
      if (typeof stopChannelPopoverPolling === 'function') stopChannelPopoverPolling();
    }
  },
  {
    id: 'popover-chatmode',
    triggerIds: ['menu-item-chatmode', 'menu-drawer', 'menu-left-popover'],
    onClose: () => closeMenuLeftPopoverEntry('popover-chatmode')
  },
  {
    id: 'popover-donations',
    triggerIds: ['menu-item-donations', 'menu-drawer', 'menu-left-popover', 'modal-dsetting-chat', 'modal-dsetting-video', 'modal-dsetting-mission', 'modal-dsetting-sub', 'modal-custom-confirm'],
    onClose: () => closeMenuLeftPopoverEntry('popover-donations')
  },
  {
    id: 'popover-replay-menu',
    triggerId: 'replay-picker-wrap',
    onClose: () => {
      if (typeof closeReplayMenu === 'function') closeReplayMenu();
      else document.getElementById('popover-replay-menu')?.classList.add('hidden');
    }
  }
];

function closeAllPopovers(exceptId = '') {
  POPOVER_REGISTRY.forEach(entry => {
    if (entry.id === exceptId) return;
    if (typeof entry.onClose === 'function') entry.onClose();
    else document.getElementById(entry.id)?.classList.add('hidden');
  });
  if (!exceptId) {
    const drawer = document.getElementById('menu-drawer');
    if (drawer?.classList.contains('open')) closeMenuDrawer();
  }
}

// 바깥 클릭 시 열려 있는 플로팅 팝오버 자동 닫기 (단일 리스너 · 내부 DOM 교체/제거 안전)
document.addEventListener('click', (e) => {
  const path = typeof e.composedPath === 'function' ? e.composedPath() : null;
  const containsTarget = (el) => Boolean(el && (el.contains(e.target) || (path && path.includes(el))));
  POPOVER_REGISTRY.forEach(entry => {
    const popover = document.getElementById(entry.id);
    if (!popover || popover.classList.contains('hidden')) return;
    const ids = Array.isArray(entry.triggerIds) ? entry.triggerIds : (entry.triggerId ? [entry.triggerId] : []);
    const matchedTrigger = ids.some(id => containsTarget(document.getElementById(id)));
    if (!containsTarget(popover) && !matchedTrigger) {
      if (typeof entry.onClose === 'function') entry.onClose();
      else popover.classList.add('hidden');
    }
  });
});

// ===== 우측 슬라이드 도구 메뉴 서랍 & 좌측 플로팅 팝오버 제어 =====
const MENU_POPOVER_TRIGGERS = {
  'popover-donations': 'menu-item-donations',
  'popover-chatmode': 'menu-item-chatmode'
};

function closeMenuLeftPopoverEntry(id) {
  const triggerId = MENU_POPOVER_TRIGGERS[id];
  if (triggerId) document.getElementById(triggerId)?.classList.remove('is-popover-active');
  document.getElementById(id)?.classList.add('hidden');
  const anyOpen = Object.keys(MENU_POPOVER_TRIGGERS).some(
    (pid) => !document.getElementById(pid)?.classList.contains('hidden')
  );
  if (!anyOpen) {
    document.getElementById('menu-left-popover')?.classList.add('hidden');
  }
}

function closeMenuLeftPopovers(exceptId = '') {
  Object.entries(MENU_POPOVER_TRIGGERS).forEach(([id, triggerId]) => {
    const triggerEl = document.getElementById(triggerId);
    if (id === exceptId) return;
    triggerEl?.classList.remove('is-popover-active');
    document.getElementById(id)?.classList.add('hidden');
  });
  if (!exceptId) {
    document.getElementById('menu-left-popover')?.classList.add('hidden');
  }
}

function positionMenuLeftPopover(triggerId) {
  const container = document.getElementById('menu-left-popover');
  const trigger = document.getElementById(triggerId);
  if (!container || !trigger || typeof trigger.getBoundingClientRect !== 'function') return;
  const zoom = (typeof getComputedStyle === 'function'
    ? parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--chzzk-zoom'))
    : 1) || 1;
  const desiredTop = trigger.getBoundingClientRect().top / zoom;
  const viewportH = (typeof window !== 'undefined' && window.innerHeight ? window.innerHeight : 720) / zoom;
  const popH = container.offsetHeight || 260;
  const top = Math.max(12, Math.min(desiredTop, viewportH - popH - 12));
  container.style.top = `${Math.round(top)}px`;
}

function openMenuDrawer() {
  if (typeof closeAllPopovers === 'function') closeAllPopovers();
  closeMenuLeftPopovers();
  const drawer = document.getElementById('menu-drawer');
  const backdrop = document.getElementById('menu-drawer-backdrop');
  const btn = document.getElementById('btn-menu-drawer');
  drawer?.classList.add('open');
  backdrop?.classList.add('open');
  drawer?.setAttribute('aria-hidden', 'false');
  btn?.setAttribute('aria-expanded', 'true');
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

function openMenuLeftPopover(popoverId) {
  closeAllPopovers(popoverId);
  closeMenuLeftPopovers(popoverId);

  const drawer = document.getElementById('menu-drawer');
  const backdrop = document.getElementById('menu-drawer-backdrop');
  const btn = document.getElementById('btn-menu-drawer');
  if (drawer && !drawer.classList.contains('open')) {
    drawer.classList.add('open');
    backdrop?.classList.add('open');
    drawer.setAttribute('aria-hidden', 'false');
    btn?.setAttribute('aria-expanded', 'true');
  }

  const container = document.getElementById('menu-left-popover');
  const target = document.getElementById(popoverId);
  const triggerId = MENU_POPOVER_TRIGGERS[popoverId];
  container?.classList.remove('hidden');
  target?.classList.remove('hidden');
  document.getElementById(triggerId)?.classList.add('is-popover-active');
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
  if (typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(() => positionMenuLeftPopover(triggerId));
  }
}

function closeMenuDrawer() {
  const drawer = document.getElementById('menu-drawer');
  const backdrop = document.getElementById('menu-drawer-backdrop');
  const btn = document.getElementById('btn-menu-drawer');
  drawer?.classList.remove('open');
  backdrop?.classList.remove('open');
  drawer?.setAttribute('aria-hidden', 'true');
  btn?.setAttribute('aria-expanded', 'false');
  closeMenuLeftPopovers();
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

function toggleMenuDrawer() {
  const drawer = document.getElementById('menu-drawer');
  if (drawer && drawer.classList.contains('open')) closeMenuDrawer();
  else openMenuDrawer();
}

function openMenuFeature(feature) {
  if (feature === 'party') {
    togglePartyPanel();
    return;
  }
  if (feature === 'donations') {
    toggleDonationsPopover();
    return;
  }
  if (feature === 'chatmode') {
    toggleChatModePopover();
    return;
  }
  closeMenuDrawer();
  if (feature === 'remote') {
    if (typeof toggleRemotePanel === 'function') toggleRemotePanel();
  } else if (feature === 'urls') {
    if (typeof toggleUrlsPanel === 'function') toggleUrlsPanel('layers');
  } else if (feature === 'studio-urls') {
    if (typeof toggleUrlsPanel === 'function') toggleUrlsPanel('urls');
  } else if (feature === 'settings') {
    if (typeof toggleSettings === 'function') toggleSettings();
  }
}

function toggleChatModePopover() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('실시간 채팅 모드')) return;
  const popover = document.getElementById('popover-chatmode');
  if (!popover) return;
  if (popover.classList.contains('hidden')) {
    openMenuLeftPopover('popover-chatmode');
    fetchChatSettingsOnly();
  } else {
    closeMenuLeftPopovers();
  }
}

function toggleDonationsPopover() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('후원 제어')) return;
  const popover = document.getElementById('popover-donations');
  if (!popover) return;
  if (popover.classList.contains('hidden')) {
    openMenuLeftPopover('popover-donations');
    refreshDonationsAndRevenue(true);
  } else {
    closeMenuLeftPopovers();
  }
}

async function refreshDonationsAndRevenue(silent = false) {
  const icon = document.getElementById('donations-popover-refresh-icon');
  if (icon) icon.classList.add('animate-spin');
  try {
    await fetchDonationsAndChatMode(silent);
  } finally {
    if (icon) setTimeout(() => icon.classList.remove('animate-spin'), 350);
  }
}

let chatModeRevision = 0;

function syncChatModeFromDock(chat) {
  chatModeRevision++;
  applyChatModeUI(chat);
}

function applyChatModeUI(chat) {
  currentChatModeState = {
    chatEmojiMode: !!chat.emojiOnly,
    chatSlowModeSec: Number(chat.slowSec) || 0
  };
  const elEmoji = document.getElementById('toggle-emoji-mode');
  const elSlow = document.getElementById('select-slow-mode');
  const elSlowStatus = document.getElementById('slow-mode-status');
  if (elEmoji) elEmoji.checked = currentChatModeState.chatEmojiMode;
  if (elSlow) elSlow.value = String(currentChatModeState.chatSlowModeSec);
  if (elSlowStatus) {
    if (currentChatModeState.chatSlowModeSec > 0) {
      elSlowStatus.textContent = formatSlowSec(currentChatModeState.chatSlowModeSec);
      elSlowStatus.className = 'text-[10px] text-[#00FFA3] font-bold font-mono';
    } else {
      elSlowStatus.textContent = 'OFF';
      elSlowStatus.className = 'text-[10px] text-slate-400 font-mono font-semibold';
    }
  }
}

async function fetchChatSettingsOnly() {
  const revision = chatModeRevision;
  const icon = document.getElementById('chatmode-refresh-icon');
  if (icon) icon.classList.add('animate-spin');
  try {
    const [modeRes, ruleRes] = await Promise.all([
      chzzkApi.getChatMode(),
      chzzkApi.getChatRule().catch(() => null)
    ]);
    if (modeRes && modeRes.ok) {
      const chat = await modeRes.json();
      if (revision === chatModeRevision) applyChatModeUI(chat);
    }
    if (ruleRes && ruleRes.ok) {
      const ruleData = await ruleRes.json();
      const chatContent = ruleData.content || ruleData;
      if (chatContent) {
        if (chatContent.chatAvailableGroup && typeof setSelectedChatGroup === 'function') {
          setSelectedChatGroup(chatContent.chatAvailableGroup);
        }
        const elMin = document.getElementById('min-follower-minute');
        if (elMin && chatContent.minFollowerMinute !== undefined) {
          elMin.value = chatContent.minFollowerMinute;
        }
        const elSubEx = document.getElementById('toggle-sub-exception');
        if (elSubEx && chatContent.allowSubscriberInFollowerMode !== undefined) {
          elSubEx.checked = chatContent.allowSubscriberInFollowerMode;
        }
      }
    }
  } catch (e) {
    console.warn('채팅 모드 조회 오류:', e);
  } finally {
    if (icon) setTimeout(() => icon.classList.remove('animate-spin'), 350);
  }
}



// ===== 외부 브라우저 및 웹뷰 창 제어 =====
async function openExternalUrl(url, label = '페이지') {
  if (!url || (!url.startsWith('https://') && !url.startsWith('http://'))) {
    showToast('열기 실패', 'warn', '유효한 웹 URL이 아닙니다.');
    return false;
  }
  try {
    const res = await apiFetch(`/open-browser?url=${encodeURIComponent(url)}`);
    if (res.ok) {
      showToast('기본 브라우저 열기', 'info', `${label}을(를) 브라우저로 열었습니다.`);
      return true;
    }
    const data = await res.json().catch(() => ({}));
    showToast('브라우저 열기 실패', 'error', data.message || '브라우저 실행에 실패했습니다.');
    return false;
  } catch (e) {
    console.error('브라우저 열기 요청 실패:', e);
    showToast('브라우저 열기 실패', 'error', '서버 통신 상태를 확인하세요.');
    return false;
  }
}

function setChatButtonActive(isOpen) {
  const btn = document.getElementById('header-btn-chat');
  if (!btn) return;
  btn.classList.toggle('is-active', !!isOpen);
  btn.setAttribute('aria-pressed', isOpen ? 'true' : 'false');
}

async function syncChatWindowBtnState() {
  if (!document.getElementById('header-btn-chat')) return;
  try {
    const res = await chzzkApi.openChatWebview('', { status: true });
    if (!res.ok) return;
    const data = await res.json();
    setChatButtonActive(!!data.open);
  } catch {}
}

if (typeof window !== 'undefined') {
  window.addEventListener('focus', syncChatWindowBtnState);
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', syncChatWindowBtnState, { once: true });
  } else {
    syncChatWindowBtnState();
  }
}

async function openChatWebview() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('채팅창 열기')) return;
  try {
    if (!userChannelId) await resolveChannelId();
    const res = await chzzkApi.openChatWebview(userChannelId, { toggle: true });
    if (res.ok) {
      const data = await res.json();
      setChatButtonActive(data.status !== 'closed' && (data.open ?? data.status === 'started'));
      if (data.status === 'closed') {
        showToast('💬 채팅창 닫힘', 'info', data.message || '실시간 채팅창을 닫았습니다.', { replace: true });
      } else if (data.status === 'started') {
        showToast('💬 채팅창 실행됨', 'success', data.message || '독립 채팅창이 열렸습니다.', { replace: true });
      } else {
        showToast('채팅창 알림', 'info', data.message || '채팅창이 실행되었습니다.', { replace: true });
      }
    } else {
      showToast('채팅창 실행 실패', 'error', '서버에서 채팅창을 열지 못했습니다.');
    }
  } catch (e) {
    showToast('실행 오류', 'error', e.message);
  }
}

async function openCustomRemoteWebview() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('커스텀 리모컨 새 창')) return;
  try {
    const res = await chzzkApi.openCustomRemoteWebview();
    if (res.ok) {
      const data = await res.json();
      if (data.status === 'started') {
        showToast('📱 커스텀 리모컨 창 실행됨', 'success', '독립 커스텀 리모컨 창이 열렸습니다.');
      }
      if (!IS_STANDALONE_REMOTE_VIEW && document.getElementById('remote-panel')?.classList.contains('open')) {
        toggleRemotePanel();
      }
    } else {
      showToast('리모컨 실행 실패', 'error', '서버에서 커스텀 리모컨 창을 열지 못했습니다.');
    }
  } catch (e) {
    showToast('실행 오류', 'error', e.message);
  }
}

async function openRemoteWebview() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('리모컨 미니 창')) return;
  try {
    if (!userChannelId) await resolveChannelId();
    const res = await chzzkApi.openRemoteWebview(userChannelId);
    if (res.ok) {
      const data = await res.json();
      if (data.status === 'started') {
        showToast('🎮 리모컨 창 실행됨', 'success', '독립 리모컨 미니 창이 열렸습니다.');
      } else {
        showToast('리모컨 창 알림', 'info', data.message || '리모컨 창이 실행되었습니다.');
      }
    } else {
      showToast('리모컨 실행 실패', 'error', '서버에서 리모컨 창을 열지 못했습니다.');
    }
  } catch (e) {
    showToast('실행 오류', 'error', e.message);
  }
}

// ===== 치지직 공식 규격 리모컨 (Verified BFF Controller) =====
const REMOTE_CHIP_TYPE_FILTERS = {
  FOLLOW: 'FOLLOW',
  SUB: 'SUBSCRIPTION,GIFT',
  DONATION: 'DONATION,MISSION,MISSION_PARTICIPATION,VIDEO,PARTY_DONATION',
  AD: 'LIVE_AD',
  SHOP: 'STREAMER_SHOP_PURCHASE'
};

function startRemotePolling() {
  stopRemotePolling();
  let cycles = 0;
  remotePollTimer = setInterval(() => {
    const panel = document.getElementById('remote-panel');
    if (!panel || !panel.classList.contains('open')) {
      stopRemotePolling();
      return;
    }
    if (document.hidden || isFetchingNewsFeed) return;
    // Reconcile occasionally even on a healthy stream, and poll on disconnect.
    if (window.remoteLive?.connected() && ++cycles < 6) return;
    cycles = 0;
    fetchNewsFeed(true);
  }, 10000);
}

function stopRemotePolling() {
  if (remotePollTimer) {
    clearInterval(remotePollTimer);
    remotePollTimer = null;
  }
}

let remoteAdTimelineState = null;

async function refreshRemoteAdTimeline() {
  if (typeof chzzkApi?.getAdTimeline !== 'function') return null;
  try {
    const res = await chzzkApi.getAdTimeline();
    if (!res.ok) return null;
    remoteAdTimelineState = await res.json();
    return remoteAdTimelineState;
  } catch (_) {
    return null;
  }
}

const IS_STANDALONE_REMOTE_VIEW = typeof window !== 'undefined' &&
  typeof window.location?.search === 'string' &&
  new URLSearchParams(window.location.search).get('view') === 'remote';

function openRemotePanelData() {
  loadRemoteState();
  refreshRemoteAdTimeline().then(() => {
    if (activeRemoteTab !== 'mission' && Array.isArray(cachedNewsFeeds) && cachedNewsFeeds.length > 0) {
      renderRemoteFeed(cachedNewsFeeds);
    }
  });
  switchRemoteTab(activeRemoteTab || 'all');
  startRemotePolling();
  openRemoteNoticeModal();
  requestAnimationFrame(() => {
    const activeBtn = document.getElementById(`remote-tab-btn-${activeRemoteTab || 'all'}`);
    moveLiquidPill('remote-liquid-tabs', activeBtn, false);
  });
}

function toggleRemotePanel() {
  if (IS_STANDALONE_REMOTE_VIEW) return;
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('치지직 리모컨')) return;
  toggleSidePanel('remote-panel', {
    onOpen: openRemotePanelData,
    onClose: () => {
      closeRemoteVolumeDrawer();
      stopRemotePolling();
    }
  });
}

if (IS_STANDALONE_REMOTE_VIEW && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
  document.addEventListener('DOMContentLoaded', () => {
    const panel = document.getElementById('remote-panel');
    if (panel) panel.classList.add('open');
    document.body?.classList?.add('panel-open');
    document.getElementById('btn-custom-remote-popout')?.classList?.add('hidden');
    document.getElementById('btn-close-remote-panel')?.classList?.add('hidden');
    requestAnimationFrame(() => {
      const activeBtn = document.getElementById(`remote-tab-btn-${activeRemoteTab || 'all'}`);
      moveLiquidPill('remote-liquid-tabs', activeBtn, false);
    });
  });
}

function openRemoteVolumeDrawer() {
  document.getElementById('remote-vol-backdrop')?.classList.add('open');
  document.getElementById('remote-vol-drawer')?.classList.add('open');
}

function closeRemoteVolumeDrawer() {
  document.getElementById('remote-vol-backdrop')?.classList.remove('open');
  document.getElementById('remote-vol-drawer')?.classList.remove('open');
}

function syncPauseAlertButtonUI() {
  const iconEl = document.getElementById('icon-remote-pause');
  const textEl = document.getElementById('text-remote-pause');
  const btnEl = document.getElementById('btn-remote-pause-alert');
  const state = document.getElementById('remote-alert-state');
  if (state) {
    state.textContent = isRemoteAlertPaused ? '● 알림 정지 중' : '● 알림 켜짐';
    state.classList.toggle('paused', isRemoteAlertPaused);
  }
  btnEl?.setAttribute('aria-pressed', String(isRemoteAlertPaused));
  if (isRemoteAlertPaused) {
    if (iconEl) iconEl.textContent = '▶️';
    if (textEl) textEl.textContent = '알림 재개';
    if (btnEl) btnEl.className = 'py-2 px-2 rounded-xl bg-amber-950/60 hover:bg-amber-900/80 border border-amber-600/50 text-amber-300 font-bold text-xs transition-colors cursor-pointer flex items-center justify-center gap-1.5 shadow-md';
  } else {
    if (iconEl) iconEl.textContent = '⏸️';
    if (textEl) textEl.textContent = '알림 정지';
    if (btnEl) btnEl.className = 'py-2 px-2 rounded-xl bg-[#1E1936] hover:bg-[#28214A] border border-[#5C3BFF]/40 text-[#C4B5FD] font-bold text-xs transition-colors cursor-pointer flex items-center justify-center gap-1.5';
  }
}

function applyRemoteVolumesUI(vols, videoDonationActive = true) {
  const setSlider = (sliderId, labelId, val) => {
    const num = Math.max(0, Math.min(100, Number(val ?? 70)));
    const s = document.getElementById(sliderId);
    const l = document.getElementById(labelId);
    if (s) s.value = num;
    if (l) l.textContent = `${num}%`;
    return num;
  };
  setSlider('remote-tts-volume', 'remote-tts-vol-label', vols.tts);
  setSlider('remote-video-volume', 'remote-video-vol-label', vols.video);
  setSlider('remote-alert-chat-vol', 'remote-alert-chat-label', vols.chatAlert);
  setSlider('remote-alert-video-vol', 'remote-alert-video-label', vols.videoAlert);
  setSlider('remote-alert-mission-vol', 'remote-alert-mission-label', vols.missionAlert);

  const vidSlider = document.getElementById('remote-video-volume');
  const vidRow = document.getElementById('remote-video-vol-row');
  const vidTitle = document.getElementById('remote-video-vol-title');
  const vidOffBadge = document.getElementById('remote-video-off-badge');
  const enabled = videoDonationActive !== false;
  if (vidSlider) vidSlider.disabled = false;
  if (vidRow) vidRow.classList.remove('opacity-45');
  if (vidTitle) vidTitle.textContent = '영상 후원 볼륨';
  if (vidOffBadge) vidOffBadge.classList.toggle('hidden', enabled);
}

async function loadRemoteState() {
  try {
    const res = await chzzkApi.getRemoteState();
    if (!res.ok) return;
    const data = await res.json();
    isRemoteAlertPaused = !!data.paused;
    syncPauseAlertButtonUI();
    applyRemoteVolumesUI(data.volumes || {}, data.videoDonationActive !== false);
  } catch (e) {
    console.warn('[Remote] 초기 상태 동기화 오류:', e);
  }
}

function sendVolumeCommandDebounced(targetType, volumeVal) {
  clearTimeout(remoteVolumeTimers[targetType]);
  remoteVolumeTimers[targetType] = setTimeout(async () => {
    try {
      const res = await chzzkApi.setRemoteVolume(targetType, volumeVal);
      if (res.ok) {
        const labels = {
          TTS: '채팅 후원 TTS',
          VIDEO: '영상 후원',
          CHAT: '채팅후원 알림음',
          VIDEO_ALERT: '영상후원 알림음',
          MISSION: '미션후원 알림음'
        };
        showToast('🔊 볼륨 저장 완료', 'info', `${labels[targetType] || targetType}: ${volumeVal}%`);
      } else {
        const err = await res.json().catch(() => ({}));
        showToast('볼륨 변경 실패', 'error', err.message || '서버 볼륨 설정을 반영하지 못했습니다.');
      }
    } catch (e) {
      showToast('볼륨 변경 오류', 'error', e.message);
    }
  }, 350);
}

function onTTSVolumeChange(val) {
  const num = Number(val);
  const lbl = document.getElementById('remote-tts-vol-label');
  if (lbl) lbl.textContent = `${num}%`;
  sendVolumeCommandDebounced('TTS', num);
}

function onVideoVolumeChange(val) {
  const num = Number(val);
  const lbl = document.getElementById('remote-video-vol-label');
  if (lbl) lbl.textContent = `${num}%`;
  sendVolumeCommandDebounced('VIDEO', num);
}

function onAlertVolumeChange(type, val) {
  const num = Number(val);
  const map = {
    chat: { labelId: 'remote-alert-chat-label', target: 'CHAT' },
    video: { labelId: 'remote-alert-video-label', target: 'VIDEO_ALERT' },
    mission: { labelId: 'remote-alert-mission-label', target: 'MISSION' }
  };
  const cfg = map[type];
  if (!cfg) return;
  const lbl = document.getElementById(cfg.labelId);
  if (lbl) lbl.textContent = `${num}%`;
  sendVolumeCommandDebounced(cfg.target, num);
}

async function postponeMidrollAd() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('중간 광고 미루기')) return;
  try {
    const res = await chzzkApi.postponeAd();
    if (res.ok) {
      const data = await res.json().catch(() => null);
      if (data?.timeline) {
        remoteAdTimelineState = data.timeline;
        if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
      } else {
        refreshRemoteAdTimeline().then(() => {
          if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
        });
      }
      showToast('⏰ 광고 10분 미루기 완료', 'success', '중간 광고 시작 시간을 10분 연장했습니다.');
      fetchNewsFeed(true);
    } else {
      const err = await res.json().catch(() => ({}));
      refreshRemoteAdTimeline().then(() => {
        if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
      });
      showToast('광고 미루기 실패', 'error', err.message || '중간 광고를 미룰 수 없습니다.');
    }
  } catch (e) {
    showToast('광고 미루기 오류', 'error', e.message);
  }
}

async function skipTTS() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('TTS 넘기기')) return;
  try {
    const res = await chzzkApi.sendRemoteCommand('SKIP');
    if (res.ok) {
      showToast('⏭️ TTS 넘기기 완료', 'success', '현재 재생 중인 TTS 후원을 건너뛰었습니다.');
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('TTS 넘기기 실패', 'error', err.message || '네이버 스튜디오 명령 전달 실패');
    }
  } catch (e) {
    showToast('오류 발생', 'error', e.message);
  }
}

async function togglePauseAlert() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('알림 정지/재개')) return;
  const nextPaused = !isRemoteAlertPaused;
  try {
    const res = await chzzkApi.setRemotePause(nextPaused);
    if (res.ok) {
      isRemoteAlertPaused = nextPaused;
      syncPauseAlertButtonUI();
      showToast(
        nextPaused ? '⏸️ 방송 알림 일시정지' : '▶️ 방송 알림 재개',
        nextPaused ? 'info' : 'success',
        nextPaused ? '후원 알림 송출이 일시 중단되었습니다.' : '후원 알림 송출이 재개되었습니다.'
      );
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('알림 제어 실패', 'error', err.message || '알림 정지/재개 상태를 변경할 수 없습니다.');
    }
  } catch (e) {
    showToast('오류 발생', 'error', e.message);
  }
}

async function replayVideoDonation(donationId, newsFeedNo, cmd = 'PLAY') {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('영상 후원 제어')) return;
  try {
    const res = await chzzkApi.sendRemoteCommand(cmd, donationId, newsFeedNo);
    if (res.ok) {
      const labels = { PLAY: '▶ 영상 재생 요청', STOP: '■ 영상 중지 요청', IGNORE: '영상 숨김 요청' };
      showToast(labels[cmd] || '영상 명령 완료', 'success');
      fetchNewsFeed(true);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('영상 제어 실패', 'error', err.message || '명령을 실행할 수 없습니다.');
    }
  } catch (e) {
    showToast('영상 제어 오류', 'error', e.message);
  }
}

async function replayTTSDonation(donationId, newsFeedNo, isSub = false) {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('TTS 다시 듣기')) return;
  const cmd = isSub ? 'SUBSCRIPTION_TTS_REPLAY' : 'DONATION_TTS_REPLAY';
  try {
    const res = await chzzkApi.sendRemoteCommand(cmd, donationId, newsFeedNo);
    if (res.ok) {
      showToast('🔊 TTS 다시 재생 요청', 'success');
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('TTS 다시 재생 실패', 'error', err.message || 'TTS 재생을 요청할 수 없습니다.');
    }
  } catch (e) {
    showToast('TTS 재생 오류', 'error', e.message);
  }
}

function toggleRemoteFilterChip(key) {
  if (!(key in remoteFilterChips)) return;
  remoteFilterChips[key] = !remoteFilterChips[key];
  const btn = document.getElementById(`feed-filter-${key.toLowerCase()}`);
  if (btn) btn.classList.toggle('on', remoteFilterChips[key]);
  fetchNewsFeed();
}

function hexToRgba(hex, alpha) {
  const clean = String(hex || '').replace('#', '');
  if (clean.length !== 6) return '';
  const r = parseInt(clean.slice(0, 2), 16);
  const g = parseInt(clean.slice(2, 4), 16);
  const b = parseInt(clean.slice(4, 6), 16);
  return `rgba(${r}, ${g}, ${b}, ${alpha})`;
}

function parseHexRgb(hex) {
  const clean = String(hex || '').replace('#', '');
  if (clean.length !== 6) return [0, 255, 163];
  return [
    parseInt(clean.slice(0, 2), 16),
    parseInt(clean.slice(2, 4), 16),
    parseInt(clean.slice(4, 6), 16)
  ];
}

function rgbToHex(r, g, b) {
  const toHex = (n) => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, '0');
  return `#${toHex(r)}${toHex(g)}${toHex(b)}`.toUpperCase();
}

function rgbToHsl(r, g, b) {
  const rn = r / 255, gn = g / 255, bn = b / 255;
  const max = Math.max(rn, gn, bn), min = Math.min(rn, gn, bn);
  let h = 0, s = 0;
  const l = (max + min) / 2;
  if (max !== min) {
    const d = max - min;
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    switch (max) {
      case rn: h = (gn - bn) / d + (gn < bn ? 6 : 0); break;
      case gn: h = (bn - rn) / d + 2; break;
      case bn: h = (rn - gn) / d + 4; break;
    }
    h *= 60;
  }
  return [h, s, l];
}

function hslToRgb(h, s, l) {
  const c = (1 - Math.abs(2 * l - 1)) * s;
  const hp = (h % 360) / 60;
  const x = c * (1 - Math.abs((hp % 2) - 1));
  let r1 = 0, g1 = 0, b1 = 0;
  if (hp >= 0 && hp < 1) { r1 = c; g1 = x; }
  else if (hp < 2) { r1 = x; g1 = c; }
  else if (hp < 3) { g1 = c; b1 = x; }
  else if (hp < 4) { g1 = x; b1 = c; }
  else if (hp < 5) { r1 = x; b1 = c; }
  else { r1 = c; b1 = x; }
  const m = l - c / 2;
  return [Math.round((r1 + m) * 255), Math.round((g1 + m) * 255), Math.round((b1 + m) * 255)];
}

function relativeLuminance(rgb) {
  const lin = rgb.map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * lin[0] + 0.7152 * lin[1] + 0.0722 * lin[2];
}

function contrastRatio(rgbA, rgbB) {
  const l1 = relativeLuminance(rgbA);
  const l2 = relativeLuminance(rgbB);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function blendAlphaOver(fgRgb, alpha, baseRgb) {
  return [
    Math.round(fgRgb[0] * alpha + baseRgb[0] * (1 - alpha)),
    Math.round(fgRgb[1] * alpha + baseRgb[1] * (1 - alpha)),
    Math.round(fgRgb[2] * alpha + baseRgb[2] * (1 - alpha))
  ];
}

// 방법 A: 선택한 색조(Hue)·채도는 유지하면서 현재 테마 배경에서 WCAG AA(>=4.5:1)를 만족하도록 명도만 자동 보정
function getAccessibleFilterFgColor(hex, tintAlpha = 0.13, surfaceKind = 'chip') {
  const upper = String(hex || '').toUpperCase();
  if (!/^#[0-9A-F]{6}$/.test(upper)) return upper;

  const isLight = typeof document !== 'undefined' && document.documentElement?.getAttribute?.('data-theme') === 'light';
  const rawRgb = parseHexRgb(upper);

  let baseRgb;
  if (isLight) {
    baseRgb = surfaceKind === 'card' ? [255, 255, 255] : [248, 250, 252];
  } else {
    baseRgb = surfaceKind === 'card' ? [9, 13, 19] : [13, 17, 25];
  }
  const effectiveBg = tintAlpha > 0 ? blendAlphaOver(rawRgb, tintAlpha, baseRgb) : baseRgb;

  if (contrastRatio(rawRgb, effectiveBg) >= 4.5) {
    return upper;
  }

  const [h, s, origL] = rgbToHsl(rawRgb[0], rawRgb[1], rawRgb[2]);
  const bgLum = relativeLuminance(effectiveBg);
  const targetRatio = 4.65;

  let lo = bgLum > 0.5 ? 0 : origL;
  let hi = bgLum > 0.5 ? origL : 1;
  let bestRgb = bgLum > 0.5 ? [15, 23, 42] : [248, 250, 252];

  for (let i = 0; i < 16; i++) {
    const mid = (lo + hi) / 2;
    const candidate = hslToRgb(h, s, mid);
    const passes = contrastRatio(candidate, effectiveBg) >= targetRatio;
    if (bgLum > 0.5) {
      // 라이트 배경: 가능한 원래 색 밝기에 가까운 가장 높은 명도를 찾음
      if (passes) {
        bestRgb = candidate;
        lo = mid;
      } else {
        hi = mid;
      }
    } else {
      // 다크 배경: 가능한 원래 색 밝기에 가까운 가장 낮은 명도를 찾음
      if (passes) {
        bestRgb = candidate;
        hi = mid;
      } else {
        lo = mid;
      }
    }
  }
  return rgbToHex(bestRgb[0], bestRgb[1], bestRgb[2]);
}

function setChipCssColorVars(btn, hex) {
  if (!btn) return;
  if (typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex)) {
    const upper = hex.toUpperCase();
    const fgHex = getAccessibleFilterFgColor(upper, 0.13, 'chip');
    btn.style.setProperty('--chip-bg', hexToRgba(upper, 0.13));
    btn.style.setProperty('--chip-border', hexToRgba(upper, 0.48));
    btn.style.setProperty('--chip-fg', fgHex);
  } else {
    btn.style.removeProperty('--chip-bg');
    btn.style.removeProperty('--chip-border');
    btn.style.removeProperty('--chip-fg');
  }
}

function applyRemoteFilterChipColors(colorsMap) {
  const next = {};
  if (colorsMap && typeof colorsMap === 'object') {
    Object.keys(REMOTE_FILTER_LABELS).forEach(k => {
      const hex = colorsMap[k];
      if (typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex)) {
        next[k] = hex.toUpperCase();
      }
    });
  }
  customFilterColors = next;
  Object.keys(REMOTE_FILTER_LABELS).forEach(k => {
    const btn = document.getElementById(`feed-filter-${k.toLowerCase()}`);
    setChipCssColorVars(btn, customFilterColors[k] || '');
  });
  applyRemoteFilterColorsToFeedCards();
  if (activeFilterColorKey) {
    const label = document.getElementById('filter-color-target-label');
    if (label) {
      const curColor = customFilterColors[activeFilterColorKey] || '#00FFA3';
      label.style.color = getAccessibleFilterFgColor(curColor, 0, 'popover');
    }
  }
}

function refreshRemoteFilterChipContrast() {
  applyRemoteFilterChipColors(customFilterColors);
}

function getFeedCategoryKey(fType) {
  const upper = String(fType || '').toUpperCase();
  if (upper === 'LIVE_AD' || upper === 'MIDROLL_AD' || upper.includes('AD')) return 'AD';
  if (upper === 'FOLLOW' || upper === 'FOLLOW_CHANNEL') return 'FOLLOW';
  if (upper === 'STREAMER_SHOP_PURCHASE') return 'SHOP';
  if (upper === 'SUBSCRIPTION' || upper === 'GIFT' || upper === 'SUBSCRIPTION_GIFT') return 'SUB';
  return 'DONATION';
}

function applyRemoteFilterColorsToFeedCards(previewKey = null, previewHex = null) {
  const cards = document.querySelectorAll('#remote-feed-list .remote-feed-card');
  cards.forEach(card => {
    const cat = card.dataset.feedCat;
    const hex = (previewKey && cat === previewKey) ? previewHex : customFilterColors[cat];
    if (typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex)) {
      const upper = hex.toUpperCase();
      const fgHex = getAccessibleFilterFgColor(upper, 0.16, 'card');
      card.style.setProperty('--msg-bg', hexToRgba(upper, 0.10));
      card.style.setProperty('--msg-border', hexToRgba(upper, 0.48));
      card.style.setProperty('--msg-badge-bg', hexToRgba(upper, 0.16));
      card.style.setProperty('--msg-fg', fgHex);
      card.setAttribute('data-custom-colored', 'true');
    } else {
      card.style.removeProperty('--msg-bg');
      card.style.removeProperty('--msg-border');
      card.style.removeProperty('--msg-badge-bg');
      card.style.removeProperty('--msg-fg');
      card.removeAttribute('data-custom-colored');
    }
  });
}

function openFilterColorPopover(ev, key) {
  if (ev) {
    ev.preventDefault();
    ev.stopPropagation();
  }
  if (!REMOTE_FILTER_LABELS[key]) return;
  activeFilterColorKey = key;
  const pop = document.getElementById('filter-color-popover');
  const label = document.getElementById('filter-color-target-label');
  const picker = document.getElementById('filter-color-picker');
  const curColor = customFilterColors[key] || '#00FFA3';
  if (label) {
    label.textContent = REMOTE_FILTER_LABELS[key];
    label.style.color = getAccessibleFilterFgColor(curColor, 0, 'popover');
  }
  if (picker) picker.value = curColor;
  if (pop) pop.classList.remove('hidden');
}

function closeFilterColorPopover() {
  const pop = document.getElementById('filter-color-popover');
  if (pop && !pop.classList.contains('hidden')) {
    pop.classList.add('hidden');
  }
  activeFilterColorKey = null;
  applyRemoteFilterChipColors(customFilterColors);
}

function previewFilterChipColor(hex) {
  if (!activeFilterColorKey || !/^#[0-9a-fA-F]{6}$/.test(hex || '')) return;
  const btn = document.getElementById(`feed-filter-${activeFilterColorKey.toLowerCase()}`);
  setChipCssColorVars(btn, hex);
  applyRemoteFilterColorsToFeedCards(activeFilterColorKey, hex);
  const label = document.getElementById('filter-color-target-label');
  if (label) label.style.color = getAccessibleFilterFgColor(hex, 0, 'popover');
}

function setFilterChipColor(key, hex) {
  const targetKey = key || activeFilterColorKey;
  if (!targetKey || !REMOTE_FILTER_LABELS[targetKey]) return;
  if (typeof hex !== 'string' || !/^#[0-9a-fA-F]{6}$/.test(hex)) return;
  const upper = hex.toUpperCase();
  customFilterColors[targetKey] = upper;
  applyRemoteFilterChipColors(customFilterColors);
  const label = document.getElementById('filter-color-target-label');
  const picker = document.getElementById('filter-color-picker');
  if (label) label.style.color = getAccessibleFilterFgColor(upper, 0, 'popover');
  if (picker) picker.value = upper;
  if (typeof saveAppSettingField === 'function') {
    saveAppSettingField('remote_filter_colors', customFilterColors);
  }
}

function resetFilterChipColor(resetAll) {
  if (resetAll) {
    customFilterColors = {};
  } else if (activeFilterColorKey) {
    delete customFilterColors[activeFilterColorKey];
  }
  applyRemoteFilterChipColors(customFilterColors);
  if (typeof saveAppSettingField === 'function') {
    saveAppSettingField('remote_filter_colors', customFilterColors, resetAll ? '필터 색상이 기본값으로 초기화되었습니다.' : '선택한 필터 색상이 기본값으로 복원되었습니다.');
  }
  closeFilterColorPopover();
}

document.addEventListener('click', (e) => {
  const pop = document.getElementById('filter-color-popover');
  if (!pop || pop.classList.contains('hidden')) return;
  if (pop.contains(e.target) || e.target.closest('.remote-filter-chip')) return;
  closeFilterColorPopover();
});

function switchRemoteTab(tab) {
  if (activeRemoteTab !== tab) {
    cachedNewsFeeds = [];
    document.getElementById('remote-feed-list')?.replaceChildren();
  }
  activeRemoteTab = tab;
  if (tab !== 'all') closeFilterColorPopover();
  ['all', 'video', 'mission', 'party'].forEach(t => {
    document.getElementById(`remote-tab-btn-${t}`)?.classList.toggle('active', t === tab);
  });
  moveLiquidPill('remote-liquid-tabs', document.getElementById(`remote-tab-btn-${tab}`), true);

  const filterBar = document.getElementById('remote-filter-bar');
  const feedContent = document.getElementById('remote-tab-content-feed');
  const missionContent = document.getElementById('remote-tab-content-mission');

  if (filterBar) filterBar.classList.toggle('hidden', tab !== 'all');
  if (feedContent) feedContent.classList.toggle('hidden', tab === 'mission');
  if (missionContent) {
    missionContent.classList.toggle('hidden', tab !== 'mission');
    if (tab === 'mission') {
      requestAnimationFrame(() => {
        const activeSortBtn = document.getElementById(activeMissionSort === 'AMOUNT' ? 'mission-sort-amount' : 'mission-sort-latest');
        moveLiquidPill('mission-sort-group', activeSortBtn, false);
      });
    }
  }
  fetchNewsFeed();
}

function getActiveTypeFiltersForTab() {
  if (activeRemoteTab === 'video') return 'VIDEO';
  if (activeRemoteTab === 'mission') return 'MISSION, MISSION_PARTICIPATION';
  if (activeRemoteTab === 'party') return 'PARTY,PARTY_DONATION';
  const parts = Object.entries(remoteFilterChips)
    .filter(([, on]) => on)
    .map(([k]) => REMOTE_CHIP_TYPE_FILTERS[k]);
  if (parts.length) parts.push('PARTY');
  return parts.join(',');
}

// ===== 실시간 후원 피드 & 미션 판정 로직 =====
function formatTimeAgo(timestamp) {
  if (!timestamp && timestamp !== 0) return '';
  let date;
  if (typeof timestamp === 'number') {
    date = new Date(timestamp < 10000000000 ? timestamp * 1000 : timestamp);
  } else if (typeof timestamp === 'string') {
    const clean = timestamp.trim().replace(' ', 'T');
    date = new Date(clean);
    if (isNaN(date.getTime())) date = new Date(timestamp);
  } else {
    date = new Date(timestamp);
  }
  if (isNaN(date.getTime())) return '';
  const diffSec = Math.floor((Date.now() - date.getTime()) / 1000);
  if (diffSec < 60) return '방금 전';
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}분 전`;
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) return `${diffHour}시간 전`;
  return `${Math.floor(diffHour / 24)}일 전`;
}

function parseExtraJson(item) {
  if (!item?.extraJson || typeof item.extraJson !== 'string') return {};
  try {
    return JSON.parse(item.extraJson) || {};
  } catch (_) {
    return {};
  }
}

function extractFeedAmount(item, ex) {
  return Number(
    item.payAmount ??
    item.donationAmount ??
    item.missionDonation?.amount ??
    ex.payAmount ??
    ex.amount ??
    ex.donationAmount ??
    0
  ) || 0;
}

function extractFeedText(item, ex) {
  return (
    item.donationText ||
    item.donationVideoDescription ||
    item.missionDonation?.missionText ||
    item.title ||
    item.message ||
    ex.donationText ||
    ex.missionText ||
    ex.message ||
    ''
  );
}

let isFetchingNewsFeed = false;
let newsFeedReqSeq = 0;
async function fetchNewsFeed(silent = false) {
  if (!userChannelId || (silent && isFetchingNewsFeed)) return;
  const seq = ++newsFeedReqSeq;
  const channelAtRequest = userChannelId;
  const tabAtRequest = activeRemoteTab;
  const typeFilters = getActiveTypeFiltersForTab();
  if (tabAtRequest === 'all' && !typeFilters) {
    cachedNewsFeeds = [];
    isFetchingNewsFeed = false;
    remoteEmpty('모든 필터가 꺼져 있습니다.', '전체 켜기', () => {
      for (const key of Object.keys(remoteFilterChips)) {
        remoteFilterChips[key] = true;
        document.getElementById('feed-filter-' + key.toLowerCase())?.classList.add('on');
      }
      fetchNewsFeed();
    });
    return;
  }
  isFetchingNewsFeed = true;
  try {
    const res = await chzzkApi.getRemoteFeeds(typeFilters, 20);
    if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
    if (res.ok) {
      const data = await res.json();
      if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
      const items = data.feeds || [];
      cachedNewsFeeds = Array.isArray(items) ? items : [];
      if (window.remoteLive) cachedNewsFeeds = window.remoteLive.merge(cachedNewsFeeds);
      if (cachedNewsFeeds.some(it => {
        const t = it?.newsFeedType || '';
        return t === 'LIVE_AD' || t === 'MIDROLL_AD' || t.includes('AD');
      })) {
        await refreshRemoteAdTimeline();
        if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
      }
      if (activeRemoteTab === 'mission') {
        renderMissionList(cachedNewsFeeds);
        window.remoteLive?.markCards();
      } else {
        renderRemoteFeed(cachedNewsFeeds);
      }
    } else if (!silent) {
      const err = await res.json().catch(() => ({}));
      if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
      if (activeRemoteTab !== 'mission' && !cachedNewsFeeds.length) remoteEmpty('내역을 불러오지 못했습니다.', '다시 시도', () => fetchNewsFeed());
      showToast('피드 조회 실패', 'error', err.message || '피드 데이터를 불러오지 못했습니다.');
    }
  } catch (e) {
    if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
    console.error('fetchNewsFeed failed:', e);
    if (!silent && activeRemoteTab !== 'mission' && !cachedNewsFeeds.length) remoteEmpty('내역을 불러오지 못했습니다.', '다시 시도', () => fetchNewsFeed());
    if (!silent) showToast('피드 통신 오류', 'error', e.message);
  } finally {
    if (seq === newsFeedReqSeq) {
      isFetchingNewsFeed = false;
    }
  }
}

function renderRemoteFeed(items) {
  const container = document.getElementById('remote-feed-list');
  if (!container) return;

  const list = items || [];
  if (list.length === 0) {
    const emptyMsg = activeRemoteTab === 'party'
      ? '최근 파티 후원 내역이 없습니다'
      : activeRemoteTab === 'video'
        ? '최근 영상 후원 내역이 없습니다'
        : '조건에 맞는 방송 알림 내역이 없습니다';
    container.replaceChildren(
      domEl('div', {
        className: 'text-center py-10 text-[11px] text-slate-400 bg-[#090D13] rounded-lg border border-[#1A2333]/60',
        text: emptyMsg
      })
    );
    return;
  }

  const typeMeta = {
    DONATION: { icon: '🧀', label: '치즈', color: 'text-amber-400' },
    DONATION_CHAT_CURRENCY: { icon: '🧀', label: '치즈', color: 'text-amber-400' },
    VIDEO: { icon: '🎬', label: '영도', color: 'text-indigo-400' },
    DONATION_VIDEO_CURRENCY: { icon: '🎬', label: '영도', color: 'text-indigo-400' },
    MISSION: { icon: '🎯', label: '미션', color: 'text-emerald-400' },
    MISSION_PARTICIPATION: { icon: '🎯', label: '미션참여', color: 'text-emerald-400' },
    DONATION_MISSION_SUGGESTION: { icon: '🎯', label: '미션', color: 'text-emerald-400' },
    DONATION_MISSION_PARTICIPATION: { icon: '🎯', label: '미션참여', color: 'text-emerald-400' },
    PARTY: { icon: '🎉', label: '파티', color: 'text-pink-400' },
    PARTY_DONATION: { icon: '🎉', label: '파티후원', color: 'text-pink-400' },
    SUBSCRIPTION: { icon: '⭐', label: '구독', color: 'text-cyan-400' },
    GIFT: { icon: '🎁', label: '구독선물', color: 'text-cyan-400' },
    SUBSCRIPTION_GIFT: { icon: '🎁', label: '구독선물', color: 'text-cyan-400' },
    FOLLOW: { icon: '❤️', label: '팔로우', color: 'text-rose-400' },
    FOLLOW_CHANNEL: { icon: '❤️', label: '팔로우', color: 'text-rose-400' },
    STREAMER_SHOP_PURCHASE: { icon: '🛍️', label: '상품구매', color: 'text-emerald-300' }
  };

  container.replaceChildren(...list.map(item => {
    const ex = parseExtraJson(item);
    const fType = item.newsFeedType || '';
    const feedCat = getFeedCategoryKey(fType);
    const itemTime = item.createdDate || item.createTime || item.donationTime || ex.createdDate;
    const timeStr = formatTimeAgo(itemTime);
    const safeNewsFeedNo = item.newsFeedNo != null ? item.newsFeedNo : null;
    const nickname = item.anonymous ? '익명의 후원자' : item.user?.nickname || '시청자';
    const payAmt = extractFeedAmount(item, ex);
    const amountStr = payAmt > 0 ? `${payAmt.toLocaleString()} 치즈` : '';
    const partyLabel = {
      PARTY_DONATION_START: '파티 후원이 시작됐습니다.',
      PARTY_DONATION_FINISH: '파티 후원이 종료됐습니다.',
      PARTY_FINISH: '파티가 종료됐습니다.',
      PARTY_MEMBER_LEAVE: '파티에서 나갔습니다.',
      PARTY_MEMBER_EXCLUDE: '파티에서 제외됐습니다.'
    }[fType];
    const bodyText = partyLabel || extractFeedText(item, ex);
    const donationId = item.donationId || '';

    if (fType === 'LIVE_AD' || fType === 'MIDROLL_AD' || fType.includes('AD')) {
      const adTitle = bodyText || '5분 뒤 중간 광고가 시작됩니다.';
      const tl = remoteAdTimelineState;
      const maxCnt = (tl && tl.maxPostponeCount) ? tl.maxPostponeCount : 2;
      const remCnt = (tl && typeof tl.remainedPostponeCount === 'number') ? tl.remainedPostponeCount : null;
      const blocked = tl ? (tl.postponeBlockedReason || '') : '';
      const canPostpone = !blocked && (remCnt === null || remCnt > 0);
      let statusText = '방송 당 최대 2회 10분 미루기';
      let statusCls = 'text-[10.5px] text-slate-400';
      if (tl) {
        if (canPostpone && remCnt !== null) {
          statusText = `미루기 가능 · 남은 횟수 ${remCnt}/${maxCnt}`;
          statusCls = 'remote-ad-status-on text-[10.5px]';
        } else if (blocked === 'EXHAUSTED' || blocked === 'RECHARGING' || remCnt === 0) {
          statusText = `남은 횟수 소진 (0/${maxCnt})`;
        } else if (blocked === 'UNDER_1MIN') {
          statusText = '1분 미만 연기 불가';
          statusCls = 'text-[10.5px] text-amber-300 font-semibold';
        } else if (blocked === 'PLAYING') {
          statusText = '광고 재생 중';
          statusCls = 'text-[10.5px] text-purple-300 font-semibold';
        } else if (blocked === 'OFFLINE') {
          statusText = '방송 오프라인';
        } else if (blocked) {
          statusText = '미루기 불가';
        }
      }
      const btnCls = canPostpone
        ? 'remote-ad-btn-on px-2.5 py-0.5 rounded text-[10.5px] font-bold transition-all flex-shrink-0'
        : 'remote-ad-btn-off px-2.5 py-0.5 rounded text-[10.5px] font-bold flex-shrink-0';
      return domEl('div', {
        className: 'remote-feed-card p-2.5 rounded-lg bg-[#090D13] border border-[#1A2333] hover:border-[#1E2738] transition-colors text-xs space-y-1.5',
        dataset: { feedCat, feedKey: window.remoteLive?.key(item) }
      },
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
            domEl('span', { className: 'msg-badge-accent px-1.5 py-0.5 rounded bg-[#161F2E] text-slate-300 border border-[#243044] text-[9px] font-black flex-shrink-0', text: 'AD' }),
            domEl('span', { className: 'font-bold text-slate-100 truncate text-[11.5px]', text: adTitle })
          ),
          timeStr ? domEl('span', { className: 'text-[10px] text-slate-400 font-medium flex-shrink-0', text: timeStr }) : null
        ),
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('span', { className: statusCls, text: statusText }),
          domEl('button', {
            type: 'button',
            className: btnCls,
            attrs: canPostpone ? {} : { disabled: 'disabled' },
            text: '⏰ 10분 미루기',
            on: canPostpone ? { click: () => postponeMidrollAd() } : {}
          })
        )
      );
    }

    if (fType === 'FOLLOW' || fType === 'FOLLOW_CHANNEL') {
      return domEl('div', {
        className: 'remote-feed-card p-2 rounded-lg bg-[#090D13] border border-[#1A2333] text-xs flex items-center justify-between gap-2',
        dataset: { feedCat, feedKey: window.remoteLive?.key(item) }
      },
        domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
          domEl('span', { text: '❤️' }),
          domEl('span', { className: 'msg-tag-accent font-bold text-slate-200 truncate max-w-[140px]', text: nickname }),
          domEl('span', { className: 'text-slate-300 text-[11px] truncate', text: '님이 팔로우했습니다.' })
        ),
        timeStr ? domEl('span', { className: 'text-[10px] text-slate-400 font-medium flex-shrink-0', text: timeStr }) : null
      );
    }

    if (fType === 'STREAMER_SHOP_PURCHASE') {
      return domEl('div', {
        className: 'remote-feed-card p-2 rounded-lg bg-[#090D13] border border-[#1A2333] text-xs space-y-1',
        dataset: { feedCat, feedKey: window.remoteLive?.key(item) }
      },
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
            domEl('span', { text: '🛍️' }),
            domEl('span', { className: 'font-bold text-slate-200 truncate', text: nickname }),
            domEl('span', { className: 'msg-badge-accent text-[9.5px] px-1 rounded bg-[#161F2E] border border-[#243044] text-emerald-300 font-medium', text: '상품구매' })
          ),
          timeStr ? domEl('span', { className: 'text-[10px] text-slate-400 flex-shrink-0', text: timeStr }) : null
        ),
        bodyText ? domEl('div', { className: 'text-[11px] text-slate-300 truncate', text: bodyText }) : null
      );
    }

    const meta = typeMeta[fType] || (partyLabel && typeMeta.PARTY) || { icon: '💬', label: '알림', color: 'text-slate-300' };
    const isVideo = fType === 'VIDEO' || fType === 'DONATION_VIDEO_CURRENCY' || !!item.videoId;
    const isSub = fType === 'SUBSCRIPTION' || fType === 'GIFT' || fType === 'SUBSCRIPTION_GIFT';
    const isChatTTS = !isVideo && (fType === 'DONATION' || fType === 'DONATION_CHAT_CURRENCY' || isSub) && item.donationId;

    return domEl('div', {
      className: 'remote-feed-card p-2 rounded-lg bg-[#090D13] border border-[#1A2333] hover:border-[#1E2738] transition-colors text-xs space-y-1.5',
      dataset: { feedCat, feedKey: window.remoteLive?.key(item) }
    },
      domEl('div', { className: 'flex items-center justify-between gap-2' },
        domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
          domEl('span', { text: meta.icon }),
          domEl('span', { className: 'font-bold text-slate-200 truncate max-w-[120px]', text: nickname }),
          domEl('span', { className: `msg-badge-accent text-[9.5px] px-1 py-0.2 rounded border border-transparent font-medium bg-[#161F2E] ${meta.color}`, text: meta.label })
        ),
        domEl('div', { className: 'flex items-center gap-2 flex-shrink-0' },
          amountStr ? domEl('span', { className: 'msg-tag-accent font-mono font-bold text-[#00FFA3] text-[11px]', text: amountStr }) : null,
          timeStr ? domEl('span', { className: 'text-[10px] text-slate-400 font-medium', text: timeStr }) : null
        )
      ),
      bodyText ? domEl('div', { className: 'text-[11px] text-slate-300 break-words leading-snug bg-[#05080C]/70 p-1.5 rounded', text: bodyText }) : null,
      (isVideo && donationId) ? domEl('div', { className: 'flex justify-end gap-1.5' },
        domEl('button', {
          type: 'button',
          className: 'px-2 py-0.5 rounded bg-[#161F2E] hover:bg-[#00FFA3]/20 text-[#00FFA3] border border-[#00FFA3]/40 text-[10px] font-bold cursor-pointer transition-all',
          text: '▶ 재생',
          on: { click: () => replayVideoDonation(donationId, safeNewsFeedNo, 'PLAY') }
        }),
        domEl('button', {
          type: 'button',
          className: 'px-2 py-0.5 rounded bg-[#121721] hover:bg-[#1E2738] text-slate-300 border border-[#1E2738] text-[10px] cursor-pointer transition-all',
          text: '■ 중지',
          on: { click: () => replayVideoDonation(donationId, safeNewsFeedNo, 'STOP') }
        })
      ) : null,
      isChatTTS ? domEl('div', { className: 'flex justify-end' },
        domEl('button', {
          type: 'button',
          className: 'px-2 py-0.5 rounded bg-[#161F2E] hover:bg-[#5C3BFF]/25 text-slate-200 hover:text-white border border-[#243044] text-[10px] font-medium cursor-pointer transition-all',
          text: '🔊 다시 듣기',
          on: { click: () => replayTTSDonation(donationId, safeNewsFeedNo, isSub) }
        })
      ) : null
    );
  }));
  applyRemoteFilterColorsToFeedCards();
  window.remoteLive?.markCards();
}

function setMissionSort(sortType) {
  activeMissionSort = sortType;
  const btnLatest = document.getElementById('mission-sort-latest');
  const btnAmount = document.getElementById('mission-sort-amount');
  btnLatest?.classList.toggle('active', sortType === 'LATEST');
  btnAmount?.classList.toggle('active', sortType === 'AMOUNT');
  moveLiquidPill('mission-sort-group', sortType === 'AMOUNT' ? btnAmount : btnLatest, true);
  renderMissionList(cachedNewsFeeds);
}

function renderMissionList(items) {
  const activeContainer = document.getElementById('remote-mission-active-list');
  const completedContainer = document.getElementById('remote-mission-completed-list');
  const activeCountBadge = document.getElementById('remote-mission-active-count');
  const completedCountBadge = document.getElementById('remote-mission-completed-count');
  if (!activeContainer || !completedContainer) return;

  const missionItems = (items || [])
    .filter(i => i.newsFeedType && i.newsFeedType.includes('MISSION'))
    .map(item => {
      const ex = parseExtraJson(item);
      const md = item.missionDonation || ex.missionDonation || {};
      const missionId = String(md.missionDonationId || item.missionDonationId || md.relatedMissionDonationId || item.donationId || '');
      const payAmount = extractFeedAmount(item, ex);
      const missionText = extractFeedText(item, ex) || '미션 내용 없음';
      const rawStatus = (md.status || item.status || ex.status || '').toUpperCase();
      return { item, md, missionId, payAmount, missionText, rawStatus };
    });

  missionItems.sort((a, b) => {
    if (activeMissionSort === 'AMOUNT') {
      return b.payAmount - a.payAmount;
    }
    const aTime = a.item.createdDate || a.item.newsFeedNo || 0;
    const bTime = b.item.createdDate || b.item.newsFeedNo || 0;
    return bTime > aTime ? 1 : bTime < aTime ? -1 : 0;
  });

  const activeList = [];
  const completedList = [];

  missionItems.forEach(entry => {
    const localStatus = entry.missionId ? locallySettledMissions[entry.missionId] : null;
    let isCompleted = false;
    let outcome = localStatus || null;

    if (localStatus) {
      isCompleted = true;
    } else if (['SUCCESS', 'SUCCEED', 'COMPLETED_SUCCESS'].includes(entry.rawStatus) || (entry.item.newsFeedType || '').includes('SUCCEED')) {
      isCompleted = true;
      outcome = 'succeed';
    } else if (['FAIL', 'FAILED', 'REJECT', 'REJECTED'].includes(entry.rawStatus) || (entry.item.newsFeedType || '').includes('FAIL')) {
      isCompleted = true;
      outcome = 'fail';
    } else if (['COMPLETED', 'SETTLED', 'CANCELED'].includes(entry.rawStatus) || (entry.item.newsFeedType || '').includes('SETTLED')) {
      isCompleted = true;
      outcome = 'completed';
    }

    if (isCompleted) {
      completedList.push({ ...entry, outcome });
    } else {
      activeList.push(entry);
    }
  });

  if (activeCountBadge) activeCountBadge.textContent = `${activeList.length}건`;
  if (completedCountBadge) completedCountBadge.textContent = `${completedList.length}건`;

  if (activeList.length === 0) {
    activeContainer.replaceChildren(
      domEl('div', {
        className: 'text-center py-6 text-[10.5px] text-slate-400 bg-[#090D13] rounded-lg border border-[#1A2333]/60',
        text: '현재 진행 중인 미션이 없습니다'
      })
    );
  } else {
    activeContainer.replaceChildren(...activeList.map(entry => {
      const nickname = entry.item.anonymous ? '익명의 후원자' : entry.item.user?.nickname || '후원자';
      const amount = entry.payAmount > 0 ? `${entry.payAmount.toLocaleString()} 치즈` : '';
      return domEl('div', { dataset: { feedKey: window.remoteLive?.key(entry.item) }, className: 'p-2 rounded-lg bg-[#090D13] border border-[#1A2333] space-y-1.5 text-xs' },
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
            domEl('span', { text: '🎯' }),
            domEl('span', { className: 'font-bold text-slate-200 truncate', text: nickname })
          ),
          domEl('span', { className: 'font-mono text-[#00FFA3] font-bold text-[11px] flex-shrink-0', text: amount })
        ),
        domEl('div', {
          className: 'text-[11px] text-slate-300 bg-[#05080C] p-2 rounded border border-[#1E2738]/50 break-words leading-normal',
          text: entry.missionText || ''
        }),
        entry.missionId ? domEl('div', { className: 'grid grid-cols-2 gap-1.5 pt-0.5' },
          domEl('button', {
            type: 'button',
            className: 'py-1 rounded bg-emerald-950/80 hover:bg-emerald-900 border border-emerald-700/60 text-[#00FFA3] font-bold text-[10.5px] cursor-pointer transition-colors',
            text: '✅ 성공 판정',
            on: { click: () => settleMission(entry.missionId, 'succeed') }
          }),
          domEl('button', {
            type: 'button',
            className: 'py-1 rounded bg-rose-950/80 hover:bg-rose-900 border border-rose-700/60 text-rose-300 font-bold text-[10.5px] cursor-pointer transition-colors',
            text: '❌ 실패 판정',
            on: { click: () => settleMission(entry.missionId, 'fail') }
          })
        ) : null
      );
    }));
  }

  if (completedList.length === 0) {
    completedContainer.replaceChildren(
      domEl('div', {
        className: 'text-center py-6 text-[10.5px] text-slate-500 bg-[#090D13] rounded-lg border border-[#1A2333]/60',
        text: '완료된 미션 내역이 없습니다'
      })
    );
  } else {
    completedContainer.replaceChildren(...completedList.map(entry => {
      const nickname = entry.item.anonymous ? '익명의 후원자' : entry.item.user?.nickname || '후원자';
      const amount = entry.payAmount > 0 ? `${entry.payAmount.toLocaleString()} 치즈` : '';
      let badgeClass = 'text-[9.5px] px-1.5 py-0.2 rounded font-bold bg-slate-800 text-slate-300 border border-slate-700';
      let badgeText = '🏁 완료';
      if (entry.outcome === 'succeed') {
        badgeClass = 'text-[9.5px] px-1.5 py-0.2 rounded font-bold bg-emerald-950 text-emerald-400 border border-emerald-800/60';
        badgeText = '✅ 성공';
      } else if (entry.outcome === 'fail') {
        badgeClass = 'text-[9.5px] px-1.5 py-0.2 rounded font-bold bg-rose-950 text-rose-400 border border-rose-800/60';
        badgeText = '❌ 실패';
      }
      return domEl('div', { dataset: { feedKey: window.remoteLive?.key(entry.item) }, className: 'p-2 rounded-lg bg-[#070A0F] border border-[#161F2E] space-y-1.5 text-xs opacity-80' },
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
            domEl('span', { className: 'text-slate-400', text: '🎯' }),
            domEl('span', { className: 'font-medium text-slate-300 truncate', text: nickname }),
            domEl('span', { className: badgeClass, text: badgeText })
          ),
          domEl('span', { className: 'font-mono text-slate-400 text-[10.5px] flex-shrink-0', text: amount })
        ),
        domEl('div', {
          className: 'text-[10.5px] text-slate-400 bg-[#05080C]/80 p-1.5 rounded border border-[#1A2333]/40 break-words leading-tight',
          text: entry.missionText || ''
        })
      );
    }));
  }
}

async function settleMission(missionDonationId, outcome) {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('미션 판정')) return;
  try {
    locallySettledMissions[missionDonationId] = outcome;
    const res = await chzzkApi.settleMission(outcome, missionDonationId);
    if (res.ok) {
      showToast(outcome === 'succeed' ? '🎉 미션 성공 판정 완료' : '⚠️ 미션 실패 처리 완료', 'success');
      fetchNewsFeed(true);
    } else {
      delete locallySettledMissions[missionDonationId];
      const data = await res.json().catch(() => ({}));
      showToast('미션 판정 실패', 'error', data.message || '판정 요청 전달 실패');
      renderMissionList(cachedNewsFeeds);
    }
  } catch (e) {
    delete locallySettledMissions[missionDonationId];
    showToast('오류 발생', 'error', e.message);
    renderMissionList(cachedNewsFeeds);
  }
}

// ===== 치지직 합방 파티 관리 (메인 독 페이지) =====
function resetPartyInviteMask() {
  const input = document.getElementById('field-party-invite-url');
  const btn = document.getElementById('btn-party-invite-mask');
  if (input) input.type = 'password';
  if (btn) {
    btn.textContent = '보기';
    btn.title = '초대 링크 보기';
  }
}

let partyReturnFocus = null;
const partyStudioNoticeKey = 'chzzk_party_studio_notice_dismissed_v2';
let partyStudioNoticeDismissed = false;
let partyStudioNoticeOpen = false;

function showPartyStudioNotice(panel) {
  try {
    partyStudioNoticeDismissed ||= localStorage.getItem(partyStudioNoticeKey) === '1';
  } catch (_) {}
  const modal = document.getElementById('modal-custom-confirm');
  if (!modal || partyStudioNoticeDismissed || partyStudioNoticeOpen ||
      document.querySelector('dialog[open]') ||
      [...document.querySelectorAll('[id^="modal-"]:not(.hidden):not([hidden])')]
        .some(el => el.getClientRects().length)) return;

  let acknowledge;
  const keepFocus = event => {
    if (event.key !== 'Tab') return;
    event.preventDefault();
    acknowledge?.focus();
  };
  showNoticeModal({
    variant: 'party-studio',
    icon: 'i',
    title: '파티 후원 종료·정산 안내',
    message: '파티 후원 종료와 정산은 치지직 스튜디오에서 진행해 주세요.',
    submessage: '후원금이 있을 때는 독의 종료·정산 기능이 아직 검증되지 않았어요. 왼쪽 위 ‘스튜디오에서 열기’를 눌러 주세요.',
    buttons: [{
      text: '알겠어요',
      className: 'party-studio-notice-ack',
      onClick: () => {
        partyStudioNoticeDismissed = true;
        try { localStorage.setItem(partyStudioNoticeKey, '1'); } catch (_) {}
        window.__resolveConfirmModal(true);
      }
    }],
    onClose: () => {
      partyStudioNoticeOpen = false;
      modal.removeEventListener('keydown', keepFocus);
      if (!panel.classList.contains('open')) return;
      panel.inert = false;
      if (modal.classList.contains('hidden')) {
        document.getElementById('btn-party-open-studio')?.focus({ preventScroll: true });
      }
    }
  });
  partyStudioNoticeOpen = true;
  panel.inert = true;
  acknowledge = document.querySelector('#confirm-modal-buttons button');
  modal.addEventListener('keydown', keepFocus);
  acknowledge?.focus({ preventScroll: true });
}

function openPartyStudio() {
  if (!partyPageVisible()) return;
  const channel = userChannelId;
  if (typeof channel !== 'string' || !/^[0-9a-f]{32}$/i.test(channel)) {
    showToast('스튜디오 열기 실패', 'warn', '독에서 선택한 치지직 채널을 확인해 주세요.');
    return;
  }
  return openExternalUrl('https://studio.chzzk.naver.com/' + channel + '/party', '치지직 스튜디오 파티');
}

function setPartyHomeCovered(covered) {
  const home = document.getElementById('main-view');
  if (home) home.inert = covered;
  document.body.classList.toggle('party-page-open', covered);
}

function closePartyPanel(panel = document.getElementById('party-panel'), restoreFocus = false) {
  panel?.classList.remove('open');
  if (partyStudioNoticeOpen) window.__resolveConfirmModal(false);
  if (panel) panel.inert = true;
  setPartyHomeCovered(false);
  stopPartyPolling();
  if (typeof syncPartyDonationDraft === 'function') syncPartyDonationDraft(null, '');
  if (typeof nativePartyDonation !== 'undefined') nativePartyDonation.sync(null, '');
  resetPartyInviteMask();
  showPartySubView('choose');
  if (restoreFocus) (partyReturnFocus || document.getElementById('btn-menu-drawer'))?.focus({ preventScroll: true });
  partyReturnFocus = null;
}

function togglePartyPanel() {
  const panel = document.getElementById('party-panel');
  if (!panel) return;
  if (!panel.classList.contains('open') && typeof checkLoginGuard === 'function' && !checkLoginGuard('파티')) return;
  toggleSidePanel('party-panel', {
    onOpen: () => {
      const home = document.getElementById('main-view');
      partyReturnFocus = home?.contains(document.activeElement) ? document.activeElement : null;
      panel.inert = false;
      setPartyHomeCovered(true);
      document.getElementById('party-page-content').scrollTop = 0;
      if (currentPartyInfo?.participating && currentPartyInfo.myChannelId === userChannelId) {
        renderActivePartyView(currentPartyInfo);
        showPartySubView('active');
      } else showPartySubView('choose');
      document.getElementById('party-page-title')?.focus();
      showPartyStudioNotice(panel);
      void refreshPartyStatus();
    },
    onClose: () => closePartyPanel(panel, true)
  });
}
function showPartySubView(step) {
  if (step !== 'active') closePartyRoster();
  ['choose', 'create', 'join', 'active'].forEach(s => {
    document.getElementById(`party-step-${s}`)?.classList.toggle('hidden', s !== step);
  });
  if (step === 'create') document.getElementById('input-party-create-name')?.focus();
  if (step === 'join') document.getElementById('input-party-join-link')?.focus();
}

async function pastePartyInviteClipboard() {
  const input = document.getElementById('input-party-join-link');
  try {
    const text = await navigator.clipboard.readText();
    if (text && input) {
      input.value = text.trim();
      showToast('📋 초대 링크 붙여넣기 완료', 'info');
    } else {
      showToast('클립보드 비어 있음', 'warn', '복사된 초대 링크가 없습니다.');
    }
  } catch (e) {
    showToast('붙여넣기 안내', 'warn', 'Ctrl+V로 초대 링크를 직접 붙여넣어 주세요.');
    input?.focus();
  }
}

function createPartyAvatarNode(member, sizeClass = 'party-avatar-stack-item', fallbackClass = '') {
  const name = member?.channelName || '멤버';
  const imgUrl = typeof safeHttpUrl === 'function' ? safeHttpUrl(member?.channelImageUrl || '') : '';
  const fallbackSpan = () => domEl('span', {
    className: `${sizeClass} ${fallbackClass}`.trim(),
    text: name.slice(0, 1)
  });
  if (!imgUrl) return fallbackSpan();
  const img = domEl('img', {
    src: imgUrl,
    alt: name,
    className: `${sizeClass} ${fallbackClass}`.trim()
  });
  img.addEventListener('error', () => {
    img.replaceWith(fallbackSpan());
  }, { once: true });
  return img;
}

function updatePartyToolbarButtonUI(data) {
  const btn = document.getElementById('btn-party-panel');
  const labelText = document.getElementById('party-btn-text');
  const badge = document.getElementById('party-btn-count-badge');
  const chip = document.getElementById('channel-party-chip');
  const active = !!(data && data.participating);
  const members = Array.isArray(data?.members) ? data.members : [];
  const count = data ? (data.memberCount || members.length || 1) : 0;
  if (btn) {
    btn.classList.toggle('party-btn-participating', active);
    btn.title = active ? (partyStatusCode(data) === 'WAITING' ? '파티 대기 중' : '파티 진행 중') : '파티 만들기 또는 참가';
  }
  if (labelText) labelText.textContent = '파티';
  if (badge) {
    badge.classList.toggle('hidden', !active);
    badge.classList.toggle('inline-flex', active);
    if (active) badge.textContent = `${count}명`;
  }
  if (chip) {
    chip.classList.toggle('hidden', !active);
    if (active && typeof chip.replaceChildren === 'function') {
      const visibleMembers = members.slice(0, 4);
      const nodes = visibleMembers.map(m => createPartyAvatarNode(m, 'party-avatar-stack-item'));
      if (members.length > 4) {
        nodes.push(domEl('span', { className: 'party-avatar-stack-extra', text: `+${members.length - 4}` }));
      }
      if (nodes.length === 0) {
        nodes.push(domEl('span', { className: 'px-1.5 text-[9.5px] font-extrabold text-[#00FFA3]', text: `${count}명` }));
      }
      chip.replaceChildren(...nodes);
      chip.title = `파티 참여자 ${count}명`;
    } else if (!active && typeof chip.replaceChildren === 'function') {
      chip.replaceChildren();
      chip.title = '';
    }
  }
}

async function openPartyMemberLive(channelId, channelName) {
  if (!channelId) return;
  try {
    const res = await chzzkApi.openChannelLive(channelId);
    if (res.ok) {
      showToast('기본 브라우저 열기', 'info', `${channelName || '멤버'}님의 방송을 열었습니다.`);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('방송 열기 실패', 'error', err.message || '채널을 열 수 없습니다.');
    }
  } catch (e) {
    showToast('방송 열기 오류', 'error', e.message);
  }
}

function partyHostForChannel(data, channel) {
  return !!channel && data?.participating === true && data.isHost === true &&
    data.myChannelId === channel && Number.isSafeInteger(data.partyNo) && data.partyNo > 0;
}

function partyStatusCode(data) {
  return typeof data?.status === 'string' ? data.status.trim().toUpperCase() : '';
}

function isPartyGuest(member, channel) {
  return member?.isHost === false && member.isMe !== true && typeof member.channelId === 'string' &&
    member.channelId.length > 0 && member.channelId !== channel;
}

function partyCanStart(data, channel) {
  return partyHostForChannel(data, channel) && partyStatusCode(data) === 'WAITING' &&
    Array.isArray(data.members) && data.members.some(member => isPartyGuest(member, channel));
}

let partyStartInFlight = false;
let partyRemoveInFlight = false;

function partyGuestCanRemove(member, channel) {
  return isPartyGuest(member, channel) && /^[a-zA-Z0-9_-]{16,64}$/.test(member.channelId) &&
    Number.isSafeInteger(member.partyMemberNo) && member.partyMemberNo > 0;
}

document.getElementById('party-panel')?.addEventListener('click', event => {
  const control = event.target.closest('button:enabled, .party-mode-choice span');
  if (!control?.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  control.animate([
    { boxShadow: 'inset 0 0 0 2px var(--party-mint)', filter: 'brightness(1.18)' },
    { boxShadow: 'inset 0 0 0 1px transparent', filter: 'brightness(1)' }
  ], { duration: 230 });
}, true);

function closePartyRoster(restoreFocus = false) {
  const button = document.getElementById('party-stack');
  if (button?.getAttribute('aria-expanded') !== 'true') return false;
  button.setAttribute('aria-expanded', 'false');
  document.getElementById('party-roster-list').hidden = true;
  if (restoreFocus) button.focus({ preventScroll: true });
  return true;
}

function togglePartyRoster() {
  if (closePartyRoster()) return;
  const button = document.getElementById('party-stack');
  const list = document.getElementById('party-roster-list');
  const viewport = button.closest('.party-page-content').getBoundingClientRect();
  const rect = button.getBoundingClientRect();
  const scale = rect.width / button.offsetWidth || 1;
  const above = rect.top - viewport.top;
  const below = viewport.bottom - rect.bottom;
  list.classList.toggle('below', above < below);
  list.style.maxHeight = Math.max(92, Math.max(above, below) / scale - 8) + 'px';
  list.hidden = false;
  button.setAttribute('aria-expanded', 'true');
  list.scrollTop = 0;
  list.scrollIntoView({ block: 'nearest' });
  document.getElementById('party-roster-close').focus({ preventScroll: true });
}

document.addEventListener('pointerdown', event => {
  if (!event.target.closest?.('#party-roster')) closePartyRoster();
});
document.addEventListener('focusin', event => {
  if (!event.target.closest?.('#party-roster')) closePartyRoster();
});

function updatePartyRoster(data, status, members, count, changed) {
  const stack = document.getElementById('party-stack');
  if (!stack) return;
  const phase = document.getElementById('party-phase');
  const compact = !!status && status !== 'WAITING';
  phase.hidden = !status;
  phase.textContent = compact ? '진행 중' : '대기 중';
  phase.classList.toggle('running', compact);
  if (changed || !compact) closePartyRoster();
  stack.hidden = !compact;
  document.getElementById('party-roster').classList.toggle('compact', compact);
  document.getElementById('party-roster-list').hidden = compact && stack.getAttribute('aria-expanded') !== 'true';
  if (!compact) return;
  document.getElementById('party-stack-count').textContent = count + '명';
  if (!changed) return;
  const faces = members.slice(0, 5).map(member => {
    const face = createPartyAvatarNode(member, 'party-stack-face');
    face.dataset.partyAvatar = member.channelId;
    face.dataset.partyMemberNo = String(member.partyMemberNo);
    return face;
  });
  if (members.length > 5) faces.push(domEl('span', { className: 'party-stack-face', text: '+' + (members.length - 5) }));
  document.getElementById('party-stack-faces').replaceChildren(...faces);
}

function renderActivePartyView(data, manualRefresh = false) {
  const countEl = document.getElementById('party-member-count');
  const hostControls = document.getElementById('party-host-controls');
  const editInput = document.getElementById('input-party-edit-name');
  const inviteInput = document.getElementById('field-party-invite-url');
  const listEl = document.getElementById('party-member-list');
  const exitBtn = document.getElementById('btn-party-exit');

  const isHost = partyHostForChannel(data, userChannelId);
  const status = partyStatusCode(data);
  const waiting = isHost && status === 'WAITING';
  const canStart = partyCanStart(data, userChannelId);
  const startBtn = document.getElementById('btn-party-start');
  if (startBtn) {
    startBtn.classList.toggle('hidden', !waiting);
    startBtn.disabled = !canStart || partyStartInFlight || !!exitBtn?.disabled;
  }
  document.getElementById('party-start-unavailable')?.classList.toggle('hidden', !waiting || canStart);
  const canEditDonationDraft = isHost && !!status && !waiting;
  document.getElementById('party-donation-actions')?.classList.toggle('hidden', !canEditDonationDraft);
  if (typeof syncPartyDonationDraft === 'function') {
    syncPartyDonationDraft(canEditDonationDraft ? data : null, userChannelId, manualRefresh);
  }
  if (typeof nativePartyDonation !== 'undefined') {
    nativePartyDonation.sync(canEditDonationDraft ? data : null, userChannelId, manualRefresh);
  }
  const members = Array.isArray(data.members) ? data.members : [];
  const count = data.memberCount || members.length || 1;

  if (countEl) countEl.textContent = String(count);
  if (hostControls) hostControls.classList.toggle('hidden', !isHost);
  if (isHost) {
    if (editInput && document.activeElement !== editInput) {
      editInput.value = data.partyName || '';
    }
    if (inviteInput) {
      inviteInput.value = data.inviteUrl || (data.inviteToken ? `https://studio.chzzk.naver.com/party-invite/${data.inviteToken}` : '');
    }
  }

  const showGuestRemoval = member => waiting && isPartyGuest(member, userChannelId);
  const removalNote = document.getElementById('party-remove-unavailable');
  if (removalNote) removalNote.hidden = !waiting || !members.some(member => showGuestRemoval(member) && !partyGuestCanRemove(member, userChannelId));
  const listKey = JSON.stringify([userChannelId, data.partyNo, isHost, status,
    members.map(({ live, liveLookup, ...profile }) => profile)]);
  updatePartyRoster(data, status, members, count, listEl?.dataset.partyListKey !== listKey);
  if (listEl && listEl.dataset.partyListKey !== listKey) {
    listEl.dataset.partyListKey = listKey;
    if (members.length === 0) {
      listEl.replaceChildren(
        domEl('div', { className: 'text-center py-3 text-[11px] text-slate-400', text: '참여자 정보를 불러오는 중...' })
      );
    } else {
      listEl.replaceChildren(...members.map(m => {
        const name = m.channelName || '멤버';
        const rowClass = 'party-member-row' + (m.isMe ? ' is-me' : '') + (m.isHost ? ' is-host-row' : '');
        const avatarStateClass = m.isMe ? 'is-me' : (m.isHost ? 'is-host' : '');
        const avatarNode = createPartyAvatarNode(
          m,
          'party-member-avatar w-6 h-6 rounded-full object-cover border flex items-center justify-center text-[10px] font-bold flex-shrink-0',
          avatarStateClass
        );
        avatarNode.dataset.partyAvatar = m.channelId;
        avatarNode.dataset.partyMemberNo = String(m.partyMemberNo);
        const liveLabel = domEl('span', { className: 'party-member-live-label', dataset: { partyAvatarStatus: m.channelId }, text: '방송 중' });
        liveLabel.hidden = true;
        const memberButton = domEl('button', {
          type: 'button',
          className: `w-full min-w-0 px-2 py-1.5 rounded-md border ${rowClass} flex items-center justify-between cursor-pointer transition-colors`,
          title: `클릭하여 기본 브라우저에서 ${name} 방송 열기`,
          on: { click: () => openPartyMemberLive(m.channelId || '', name) }
        },
          domEl('div', { className: 'flex items-center gap-2 min-w-0' },
            avatarNode,
            domEl('span', { className: 'party-member-name text-[11.5px] truncate', text: name }),
            m.isMe ? domEl('span', { className: 'party-me-badge text-[9px] px-1 py-0.2 rounded font-bold flex-shrink-0', text: '나' }) : null
          ),
          domEl('span', { className: 'party-member-tags' }, m.isHost ? domEl('span', { className: 'party-host-badge', text: '방장' }) : null, liveLabel)
        );
        if (!showGuestRemoval(m)) return memberButton;
        const ready = waiting && partyGuestCanRemove(m, userChannelId);
        return domEl('div', { className: 'party-guest-row' }, memberButton,
          domEl('button', {
            type: 'button', className: 'party-remove-button', text: '×', disabled: !ready,
            title: ready ? name + ' 제외' : '게스트 정보를 확인한 뒤 제외할 수 있습니다.',
            attrs: { 'aria-label': name + ' 제외', 'aria-describedby': waiting && !ready ? 'party-remove-unavailable' : null },
            on: ready ? { click: event => void removePartyGuest(m, data.partyNo, status, event.currentTarget) } : {}
          }));
      }));
    }
  }

  paintPartyLiveAvatars(members);
  if (exitBtn) {
    exitBtn.classList.toggle('hidden', data.isHost ? !isHost || !status : data.myChannelId !== userChannelId || !userChannelId);
    if (isHost) {
      exitBtn.textContent = waiting ? '파티 취소' : '파티 종료';
      exitBtn.onclick = () => endPartySubmit(status);
    } else {
      exitBtn.textContent = '🚪 파티 나가기';
      exitBtn.onclick = leavePartySubmit;
    }
  }
}

const PARTY_POLL_MS = 10000;
let partyPollTimer = null;
let partyLiveExpiryTimer = null;
let partyLiveScope = null;
let partyPollGeneration = 0;
let partyRefreshInFlight = null;
let partyManualFeedback = false;

function partyPageVisible() {
  return !!document.getElementById('party-panel')?.classList.contains('open') && !document.hidden;
}

function partyAccountCurrent(channel, sequence) {
  return userChannelId === channel && broadcastLoadSequence === sequence;
}

function partyViewCurrent(channel, sequence) {
  return partyPageVisible() && partyAccountCurrent(channel, sequence);
}

function stopPartyPolling() {
  clearTimeout(partyPollTimer);
  partyPollTimer = null;
  partyPollGeneration++;
  partyLiveScope = null;
  partyManualFeedback = false;
}

function resetPartyAccountState() {
  currentPartyInfo = null;
  updatePartyToolbarButtonUI(null);
  closePartyPanel();
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

function paintPartyLiveAvatars(members) {
  const byId = new Map(members.map(member => [member.channelId, member]));
  for (const label of document.querySelectorAll('#party-panel [data-party-live-text]')) {
    label.textContent = byId.get(label.dataset.partyLiveText)?.live ? '방송 중' : '';
  }
  for (const avatar of document.querySelectorAll('#party-panel [data-party-avatar]')) {
    const id = avatar.dataset.partyAvatar;
    const member = byId.get(id);
    const live = member?.live === true && String(member.partyMemberNo) === avatar.dataset.partyMemberNo;
    avatar.classList.toggle('party-avatar-live', live && avatar.tagName === 'IMG');
    const pill = avatar.closest('button.party-member-pill');
    if (pill) {
      if (live) pill.setAttribute('aria-description', '방송 중');
      else pill.removeAttribute('aria-description');
    }
    const label = avatar.closest('.party-member-row')?.querySelector('[data-party-avatar-status]') || avatar.nextElementSibling;
    if (label?.dataset.partyAvatarStatus === id) label.hidden = !live;
  }
}

function applyPartyMemberLive(update) {
  if (!partyPageVisible() || typeof update?.key !== 'string' || !update.key || typeof update.live !== 'boolean') return;
  // A fast lookup can finish before the roster and its invitation link reach the dock.
  const pending = partyRefreshInFlight;
  if (pending?.generation === partyPollGeneration && partyAccountCurrent(pending.channel, pending.sequence) &&
      pending.live.size < 32) pending.live.set(update.key, update.live);
  const scope = partyLiveScope;
  if (!scope || currentPartyInfo !== scope.data || scope.data.partyNo !== scope.partyNo ||
      !partyAccountCurrent(scope.data.myChannelId, scope.sequence)) return;
  const member = scope.data.members.find(m => m.liveLookup === update.key);
  if (!member) return;
  delete member.liveLookup;
  member.live = update.live;
  paintPartyLiveAvatars(scope.data.members);
}

function trackPartyLiveRoster(data, request) {
  clearTimeout(partyLiveExpiryTimer);
  partyLiveScope = null;
  if (!data.participating || !Array.isArray(data.members) || !data.members.some(m => m.live || m.liveLookup)) return;
  if (request.generation === partyPollGeneration && partyPageVisible()) {
    partyLiveScope = { data, partyNo: data.partyNo, sequence: request.sequence };
    for (const member of data.members) {
      if (!request.live.has(member.liveLookup)) continue;
      member.live = request.live.get(member.liveLookup);
      delete member.liveLookup;
    }
  }
  partyLiveExpiryTimer = setTimeout(() => {
    if (currentPartyInfo !== data) return;
    partyLiveScope = null;
    for (const member of data.members) {
      member.live = false;
      delete member.liveLookup;
    }
    paintPartyLiveAvatars(data.members);
  }, PARTY_POLL_MS * 2 + 5000);
}

function schedulePartyPolling() {
  clearTimeout(partyPollTimer);
  partyPollTimer = null;
  if (!userChannelId || !partyPageVisible()) return;
  const channel = userChannelId;
  const sequence = broadcastLoadSequence;
  partyPollTimer = setTimeout(() => {
    partyPollTimer = null;
    if (partyViewCurrent(channel, sequence)) {
      void refreshPartyStatus(false, false, true);
    }
  }, PARTY_POLL_MS);
}

document.addEventListener?.('visibilitychange', () => {
  if (document.hidden) stopPartyPolling();
  else if (partyPageVisible()) void refreshPartyStatus();
});

async function refreshPartyStatus(showFeedback = false, afterCurrent = false, polling = false) {
  if (!userChannelId) return null;
  const channel = userChannelId;
  const sequence = broadcastLoadSequence;
  const generation = partyPollGeneration;
  const current = () => partyAccountCurrent(channel, sequence);
  const sameView = () => partyPollGeneration === generation;
  const refreshIcon = document.getElementById('party-refresh-icon');
  if (partyRefreshInFlight) {
    const pending = partyRefreshInFlight;
    if (!afterCurrent && (pending.includeLive || !partyPageVisible()) && pending.channel === channel && pending.sequence === sequence && pending.generation === generation) {
      if (showFeedback) {
        partyManualFeedback = true;
        refreshIcon?.classList.add('animate-spin');
      }
      return pending.promise;
    }
    await pending.promise;
    if (!current() || (polling && !sameView())) return null;
    return refreshPartyStatus(showFeedback, afterCurrent, polling);
  }

  partyManualFeedback = showFeedback;
  if (showFeedback) refreshIcon?.classList.add('animate-spin');
  const request = { channel, sequence, generation, includeLive: partyPageVisible(), live: new Map(), promise: null };
  partyRefreshInFlight = request;
  request.promise = Promise.resolve().then(async () => {
    const usable = () => current() && (!polling || sameView());
    const notify = (...args) => { if (partyManualFeedback && sameView() && current()) showToast(...args); };
    try {
      if (!usable()) return null;
      const res = await chzzkApi.getParty(request.includeLive);
      if (!usable()) return null;
      if (!res.ok) throw new Error('파티 정보 요청 실패');
      const data = await res.json();
      if (!usable()) return null;
      if (data?.myChannelId !== channel || typeof data.participating !== 'boolean') throw new Error('파티 정보 확인 실패');
      currentPartyInfo = data;
      trackPartyLiveRoster(data, request);
      updatePartyToolbarButtonUI(data);

      if (partyPageVisible()) {
        if (data.participating) {
          renderActivePartyView(data, partyManualFeedback);
          if (document.getElementById('party-step-active')?.classList.contains('hidden')) showPartySubView('active');
        } else {
          if (typeof syncPartyDonationDraft === 'function') syncPartyDonationDraft(null, '');
  if (typeof nativePartyDonation !== 'undefined') nativePartyDonation.sync(null, '');
          const creating = !document.getElementById('party-step-create')?.classList.contains('hidden');
          const joining = !document.getElementById('party-step-join')?.classList.contains('hidden');
          if (!creating && !joining) showPartySubView('choose');
        }
      }
      notify('파티 정보 새로고침 완료', 'info');
      return data;
    } catch (_) {
      if (usable() && partyPageVisible() && typeof syncPartyDonationDraft === 'function') syncPartyDonationDraft.markUncertain();
      if (usable() && partyPageVisible() && typeof nativePartyDonation !== 'undefined') nativePartyDonation.markUncertain();
      notify('파티 정보 새로고침 실패', 'error', '잠시 후 다시 시도해 주세요.');
      return null;
    } finally {
      partyManualFeedback = false;
      refreshIcon?.classList.remove('animate-spin');
      partyRefreshInFlight = null;
      schedulePartyPolling();
    }
  });
  return request.promise;
}
function extractPartyInviteToken(raw) {
  if (!raw || typeof raw !== 'string') return '';
  let str = raw.trim();
  const matchInvite = str.match(/party-invite\/([a-zA-Z0-9_-]+)/i);
  if (matchInvite && matchInvite[1]) return matchInvite[1];
  const matchTokenParam = str.match(/[?&]token=([a-zA-Z0-9_-]+)/i);
  if (matchTokenParam && matchTokenParam[1]) return matchTokenParam[1];
  return str.replace(/^["'<(\[]+|["'>)\]]+$/g, '');
}

async function joinPartyByInviteLink(inputId) {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('파티 합류')) return;
  const input = document.getElementById(inputId);
  const token = extractPartyInviteToken(input ? input.value : '');
  if (!token) {
    showToast('초대 링크 확인', 'warn', '유효한 파티 초대 링크나 코드를 입력해 주세요.');
    input?.focus();
    return;
  }
  try {
    const res = await chzzkApi.joinParty(token);
    if (res.ok) {
      const data = await res.json().catch(() => ({}));
      const title = data.partyName ? `"${data.partyName}"` : '파티';
      showToast(`🎉 ${title} 합류 완료!`, 'success');
      if (input) input.value = '';
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('파티 합류 실패', 'error', err.message || '초대 링크가 만료되었거나 이미 종료된 파티입니다.');
    }
  } catch (e) {
    showToast('합류 오류 발생', 'error', e.message);
  }
}

async function leavePartySubmit() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('파티 나가기')) return;
  const partyNo = currentPartyInfo?.partyNo;
  if (!partyNo) return;
  const ok = await showConfirmModal({
    title: '파티 퇴장',
    message: '정말 현재 파티에서 퇴장하시겠습니까?',
    confirmText: '퇴장하기',
    cancelText: '취소',
    danger: true,
    icon: '🏃'
  });
  if (!ok) return;

  try {
    const res = await chzzkApi.leaveParty(partyNo);
    if (res.ok) {
      showToast('🚪 파티 퇴장 완료', 'info');
      currentPartyInfo = null;
      showPartySubView('choose');
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('파티 퇴장 실패', 'error', err.message || '파티 나가기 실패');
    }
  } catch (e) {
    showToast('오류 발생', 'error', e.message);
  }
}

let partyInviteDialogBusy = false;

function partyInviteScope() {
  const channel = userChannelId;
  const sequence = broadcastLoadSequence;
  const view = partyPollGeneration;
  const partyNo = currentPartyInfo?.partyNo;
  const current = () => channel === userChannelId && sequence === broadcastLoadSequence &&
    view === partyPollGeneration && partyPageVisible() && currentPartyInfo?.partyNo === partyNo &&
    partyHostForChannel(currentPartyInfo, channel);
  return Number.isSafeInteger(partyNo) && partyNo > 0 && current() ? { partyNo, current } : null;
}

async function togglePartyInviteLinkVisibility() {
  const scope = partyInviteScope();
  const input = document.getElementById('field-party-invite-url');
  const button = document.getElementById('btn-party-invite-mask');
  if (input?.type === 'text') { resetPartyInviteMask(); return; }
  if (partyInviteDialogBusy || !scope || !input?.value) return;
  const link = input.value;
  partyInviteDialogBusy = true;
  try {
    const ok = await showConfirmModal({
      title: '초대 링크 보기', message: '초대 링크가 화면에 표시돼요.',
      submessage: '방송이나 화면 공유에 노출되지 않는지 확인해 주세요.', confirmText: '링크 보기'
    });
    if (!ok || !scope.current() || input.value !== link) return;
    input.type = 'text';
    if (button) {
      button.textContent = '숨기기';
      button.title = '초대 링크 숨기기';
    }
    input.focus({ preventScroll: true });
  } finally {
    partyInviteDialogBusy = false;
  }
}

async function reissuePartyInviteToken() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('초대 링크 재발급')) return;
  const scope = partyInviteScope();
  if (!scope || partyInviteDialogBusy) return;
  partyInviteDialogBusy = true;
  try {
    const ok = await showConfirmModal({
      title: '초대 링크 재발급', message: '새 초대 링크를 만들까요?',
      submessage: '아직 파티에 들어오지 않은 사람에게는 새 링크를 다시 보내 주세요.', confirmText: '재발급'
    });
    if (!ok || !scope.current()) return;
    const res = await chzzkApi.reissuePartyToken(scope.partyNo);
    if (!scope.current()) return;
    if (res.ok) {
      const data = await res.json();
      if (!scope.current()) return;
      const input = document.getElementById('field-party-invite-url');
      resetPartyInviteMask();
      if (input && data.inviteUrl) input.value = data.inviteUrl;
      showToast('초대 링크 재발급 완료', 'success');
    } else {
      const err = await res.json().catch(() => ({}));
      if (scope.current()) showToast('재발급 실패', 'error', err.message || '초대 링크 재발급 실패');
    }
  } catch (e) {
    if (scope.current()) showToast('오류 발생', 'error', e.message);
  } finally {
    partyInviteDialogBusy = false;
  }
}

async function createPartySubmit() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('파티 만들기')) return;
  const input = document.getElementById('input-party-create-name');
  const partyName = input ? input.value.trim() : '';
  if (!partyName) {
    showToast('입력 확인', 'warn', '생성할 파티명을 입력해 주세요.');
    input?.focus();
    return;
  }
  try {
    const res = await chzzkApi.createParty(partyName);
    if (res.ok) {
      showToast('🎉 파티 생성 완료!', 'success', `"${partyName}" 파티가 생성되었습니다.`);
      if (input) input.value = '';
      const createLen = document.getElementById('party-create-len');
      if (createLen) createLen.textContent = '0/60';
      resetPartyInviteMask();
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('파티 생성 실패', 'error', err.message || '파티 생성 요청 실패');
    }
  } catch (e) {
    showToast('오류 발생', 'error', e.message);
  }
}

async function renamePartySubmit() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('파티명 변경')) return;
  const input = document.getElementById('input-party-edit-name');
  const partyName = input ? input.value.trim() : '';
  if (!partyName) {
    showToast('입력 확인', 'warn', '수정할 파티명을 입력해 주세요.');
    input?.focus();
    return;
  }
  try {
    const res = await chzzkApi.renameParty(partyName);
    if (res.ok) {
      showToast('💾 파티명 변경 완료', 'success', `"${partyName}"`);
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('파티명 변경 실패', 'error', err.message || '파티명 수정 요청 실패');
    }
  } catch (e) {
    showToast('오류 발생', 'error', e.message);
  }
}

async function removePartyGuest(member, partyNo, status, button) {
  if (status !== 'WAITING' || !button || button.disabled || partyRemoveInFlight || partyStartInFlight ||
      document.getElementById('btn-party-exit')?.disabled ||
      document.getElementById('party-donation-draft')?.open) return;
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('게스트 제외')) return;
  const channel = userChannelId;
  const sequence = broadcastLoadSequence;
  const accountCurrent = () => userChannelId === channel && broadcastLoadSequence === sequence;
  const sameParty = data => partyHostForChannel(data, channel) && data.partyNo === partyNo &&
    partyStatusCode(data) === status;
  const targetsGuest = data => Array.isArray(data?.members) && data.members.some(guest =>
    partyGuestCanRemove(guest, channel) && guest.channelId === member.channelId && guest.partyMemberNo === member.partyMemberNo);
  const ready = () => partyPageVisible() && accountCurrent() && sameParty(currentPartyInfo) && targetsGuest(currentPartyInfo);
  if (!ready()) return;
  partyRemoveInFlight = true;
  button.disabled = true;
  try {
    const yes = await showConfirmModal({
      title: '게스트 제외', message: (member.channelName || '이 게스트') + ' 님을 파티에서 제외할까요?',
      confirmText: '제외', cancelText: '취소', danger: true
    });
    if (!yes || !accountCurrent()) return;
    if (!ready()) {
      showToast('파티 상태가 바뀌었습니다.', 'warn');
      return;
    }
    const result = await chzzkApi.excludePartyGuest(channel, partyNo, member.channelId, member.partyMemberNo, status);
    if (!accountCurrent()) return;
    const error = result.ok ? null : await result.json().catch(() => ({}));
    if (!accountCurrent()) return;
    const latest = await refreshPartyStatus(false, true);
    if (!accountCurrent()) return;
    if (result.ok && sameParty(latest) && Array.isArray(latest.members) &&
        !latest.members.some(m => m?.channelId === member.channelId || m?.partyMemberNo === member.partyMemberNo)) {
      showToast('게스트를 제외했습니다.', 'info');
    } else showToast('제외 결과를 확인하지 못했습니다.', 'warn', error?.message || '멤버 목록을 확인해 주세요.');
  } catch (_) {
    if (accountCurrent()) {
      showToast('제외 결과를 확인하지 못했습니다.', 'warn', '멤버 목록을 확인해 주세요.');
      await refreshPartyStatus(false, true);
    }
  } finally {
    partyRemoveInFlight = false;
    if (button.isConnected) button.disabled = !ready();
  }
}

async function startPartySubmit() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('파티 시작')) return;
  const channel = userChannelId;
  const partyNo = currentPartyInfo?.partyNo;
  const session = broadcastLoadSequence;
  const button = document.getElementById('btn-party-start');
  const accountCurrent = () => userChannelId === channel && broadcastLoadSequence === session;
  const stillEligible = () => accountCurrent() && currentPartyInfo?.partyNo === partyNo &&
    partyCanStart(currentPartyInfo, channel);
  if (!button || button.disabled || partyStartInFlight || partyRemoveInFlight || !stillEligible() ||
      document.getElementById('btn-party-exit')?.disabled) return;
  partyStartInFlight = true;
  button.disabled = true;
  button.setAttribute('aria-busy', 'true');
  try {
    const confirmed = await showConfirmModal({
      title: '파티 시작',
      message: '초대한 게스트와 파티를 시작하시겠습니까?',
      confirmText: '파티 시작',
      cancelText: '닫기'
    });
    if (!confirmed || !accountCurrent()) return;
    if (!stillEligible()) {
      showToast('파티 상태가 바뀌었습니다.', 'warn', '파티 정보를 확인한 후 다시 시도해 주세요.');
      return;
    }
    const res = await chzzkApi.startParty(channel, partyNo);
    if (!accountCurrent()) return;
    const err = res.ok ? null : await res.json().catch(() => ({}));
    if (!accountCurrent()) return;
    const latest = await refreshPartyStatus(false, true);
    if (!accountCurrent()) return;
    if (!res.ok) {
      showToast('파티 시작을 확인하지 못했습니다.', 'error', err?.message || '다시 누르기 전에 파티 상태를 확인해 주세요.');
    } else if (partyHostForChannel(latest, channel) && latest.partyNo === partyNo &&
        partyStatusCode(latest) && partyStatusCode(latest) !== 'WAITING') {
      showToast('파티 시작 완료', 'info');
    } else {
      showToast('파티 상태를 확인하지 못했습니다.', 'warn', '다시 누르기 전에 파티 정보를 새로고침해 주세요.');
    }
  } catch (_) {
    if (accountCurrent()) {
      showToast('파티 시작을 확인하지 못했습니다.', 'error', '다시 누르기 전에 파티 상태를 확인해 주세요.');
      await refreshPartyStatus(false, true);
    }
  } finally {
    partyStartInFlight = false;
    button.removeAttribute('aria-busy');
    button.disabled = !partyCanStart(currentPartyInfo, userChannelId) || !!document.getElementById('btn-party-exit')?.disabled;
  }
}

async function endPartySubmit(status) {
  if (partyStartInFlight || partyRemoveInFlight) return;
  const waiting = status === 'WAITING';
  const label = waiting ? '파티 취소' : '파티 종료';
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard(label)) return;
  const channel = userChannelId;
  const partyNo = currentPartyInfo?.partyNo;
  const session = broadcastLoadSequence;
  const matches = party => partyHostForChannel(party, channel) &&
    party.partyNo === partyNo && partyStatusCode(party) === status;
  const stillCurrent = () => userChannelId === channel && broadcastLoadSequence === session && matches(currentPartyInfo);
  const button = document.getElementById('btn-party-exit');
  if (!status || !button || button.disabled || !stillCurrent()) return;
  button.disabled = true;
  try {
    const confirmed = await showConfirmModal({
      title: label,
      message: waiting ? '대기 중인 파티를 취소하시겠습니까?' : '현재 파티를 종료하시겠습니까?',
      submessage: '모든 참여자의 파티 연결이 종료됩니다.',
      confirmText: label,
      cancelText: '닫기',
      danger: true,
      icon: '🛑'
    });
    if (!confirmed || !stillCurrent()) return;

    const latest = await refreshPartyStatus(false, true);
    if (userChannelId !== channel || broadcastLoadSequence !== session) return;
    if (!latest) {
      showToast('파티 상태 확인 실패', 'error', '새로고침한 다음 다시 시도해 주세요.');
      return;
    }
    if (!stillCurrent() || !matches(latest)) {
      showToast('파티 상태가 바뀌었습니다.', 'warn', '파티 정보를 새로고침해 주세요.');
      return;
    }

    const res = await chzzkApi.endParty(status);
    if (!stillCurrent()) return;
    if (res.ok) {
      showToast(label + ' 완료', 'info');
      currentPartyInfo = null;
      showPartySubView('choose');
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      if (stillCurrent()) showToast(label + ' 실패', 'error', waiting ? '파티 상태를 확인한 후 다시 시도해 주세요.' : err.message || '파티 종료 실패');
    }
  } catch (e) {
    if (stillCurrent()) showToast(label + ' 실패', 'error', e.message);
  } finally {
    button.disabled = false;
    const startBtn = document.getElementById('btn-party-start');
    if (startBtn) startBtn.disabled = !partyCanStart(currentPartyInfo, userChannelId) || partyStartInFlight;
  }
}

const DONATION_TYPES = {
  chat: { target: 'chat', name: '채팅 후원', fields: {
    min: ['min-amount', 'minCurrencyPayAmount'], exposure: ['exposure', 'exposureDonationAmount'], envelope: ['envelope', 'useLargeDonationEnvelope']
  }},
  video: { target: 'video', name: '영상 후원', fields: {
    min: ['min-cheese', 'minCurrencyPayAmount'], per: ['sec-cheese', 'payAmountPerSecond'], duration: ['max-duration', 'maxDurationLength'],
    auto: ['autoplay', 'isAutoPlay'], title: ['title', 'isTitleExpose'], filter: ['spam', 'spamFilterLevel']
  }},
  mission: { target: 'mission', name: '미션 후원', fields: {
    min: ['min-amount', 'minCurrencyPayAmount'], rate: ['fail-rate', 'failCheeringRate'], show: ['exposure', 'exposureAmount']
  }},
  sub: { target: 'subscription', name: '구독 알림', fields: {
    alarm: ['alert-vol', 'alertVolume'], tts: ['tts-active', 'ttsActive'], volume: ['tts-vol', 'ttsVolume']
  }}
};

let donationEditor = null;
let donationRevision = 0;
let donationSwitches = new Set();

function donationToggle(type) {
  return document.getElementById(type === 'sub' ? 'toggle-sub-alert' : `toggle-${type}-donation`);
}

function resetDonationAccountState() {
  donationRevision++;
  if (donationEditor?.confirming) window.__resolveConfirmModal?.(false);
  donationEditor?.modal.classList.add('hidden');
  closeMenuLeftPopoverEntry('popover-donations');
  donationEditor = null;
  donationSwitches = new Set();
  const errors = document.getElementById('donation-menu-failures');
  if (errors) {
    errors.textContent = '';
    errors.hidden = true;
  }
  for (const type of Object.keys(DONATION_TYPES)) {
    const el = donationToggle(type);
    if (el) {
      el.checked = false;
      el.disabled = true;
    }
    if (type !== 'sub') currentDonationState[type + 'DonationActive'] = false;
  }
  updateDonationDetailButtonsState();
}

function donationFailure(box, key, title, hint, retry) {
  if (!box) return;
  box.querySelector(`[data-retry="${key}"]`)?.closest('.failure').remove();
  if (title) {
    box.append(domEl('div', { className: 'failure', attrs: { role: 'alert' } },
      domEl('div', {}, domEl('strong', { text: title }), domEl('span', { text: hint })),
      domEl('button', { type: 'button', className: 'retry', text: '재시도', dataset: { retry: key },
        attrs: { 'aria-label': title + ' 재시도' }, on: { click: retry } })));
  }
  box.hidden = !box.childElementCount;
}

function updateDonationDetailButtonsState() {
  for (const [type, config] of Object.entries(DONATION_TYPES)) {
    const toggle = donationToggle(type);
    const btn = document.getElementById('btn-dsetting-' + type);
    if (!btn) continue;
    btn.disabled = !toggle?.checked || toggle.disabled;
    btn.title = btn.disabled ? config.name + ' 활성화 시 설정 가능' : config.name + ' 세부 설정 열기';
  }
}

async function checkChannelMonetization() {
  const res = await chzzkApi.getProfile();
  if (!res.ok) throw new Error('구독 권한 조회 실패');
  return !!(await res.json()).subscriptionAvailable;
}

function donationValues(type, d) {
  if (!d || typeof d !== 'object' || !Object.keys(d).length) return null;
  const min = Number(d.minCurrencyPayAmount ?? d.chatMinCurrencyPayAmount ?? 1000);
  switch (type) {
    case 'chat':
      return { min, exposure: Number(d.exposureDonationAmount) > 0,
        envelope: !!(d.useLargeDonationEnvelope ?? d.allowHighDonationEnvelope) };
    case 'video':
      if (![0, 1, 2, 3].includes(Number(d.spamFilterLevel ?? 0))) return null;
      return { min, per: Number(d.payAmountPerSecond ?? 30), duration: Number(d.maxDurationLength ?? 60),
        auto: !!d.isAutoPlay, title: !!d.isTitleExpose, filter: Number(d.spamFilterLevel ?? 0) };
    case 'mission':
      return { min, rate: Number(d.failCheeringRate ?? 10), show: d.exposureAmount !== false };
    case 'sub':
      return { alarm: Number(d.alertVolume ?? 70), tts: !!d.ttsActive, volume: Number(d.ttsVolume ?? 70) };
  }
}

function setDonationFields(type, values) {
  for (const [key, [suffix]] of Object.entries(DONATION_TYPES[type].fields)) {
    const el = document.getElementById('dsetting-' + type + '-' + suffix);
    const value = values[key];
    if (key === 'filter') {
      const radio = el.querySelector('input[value="' + value + '"]');
      if (radio) radio.checked = true;
    } else if (typeof value === 'boolean') el.checked = value;
    else el.value = key === 'min' || key === 'per' ? value.toLocaleString('ko-KR') : value;
  }
}

function donationEditorCurrent(editor) {
  return editor === donationEditor && editor.channel === userChannelId;
}

async function openDonationModal(type) {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('후원 설정')) return;
  const modal = document.getElementById('modal-dsetting-' + type);
  if (!modal || !userChannelId || donationEditor || donationSwitches.size) return;
  const editor = { type, modal, channel: userChannelId, errors: modal.querySelector('.failures'), busy: false };
  donationEditor = editor;
  modal.classList.remove('hidden');
  const close = modal.querySelector('.x');
  if (close) {
    modal.tabIndex = -1;
    modal.onclick = event => {
      if (event.target === modal) closeDonationModal(type);
    };
    modal.onkeydown = event => {
      if (event.key !== 'Tab') return;
      const available = [...modal.querySelectorAll('input:enabled, button:enabled')]
        .filter(el => el.getClientRects().length && (el.type !== 'radio' || el.checked));
      const boundary = event.shiftKey ? available[0] : available.at(-1);
      if (event.target === modal || event.target === boundary) {
        event.preventDefault();
        (event.shiftKey ? available.at(-1) : available[0])?.focus();
      }
    };
    close.disabled = false;
    close.onclick = () => closeDonationModal(type);
    close.focus();
    modal.querySelector('.save').onclick = () => saveDonationChanges(editor);
    modal.querySelector('.restore').onclick = () => {
      setDonationFields(type, editor.saved);
      changedDonationField(editor);
    };
    modal.oninput = event => {
      const el = event.target;
      const key = el.dataset.key;
      if (!key || !editor.saved || editor.busy) return;
      if (type === 'chat' && key !== 'min') {
        saveDonationChanges(editor, key, el.checked);
        return;
      }
      if (key === 'min' || key === 'per') formatDonationAmount(el);
      changedDonationField(editor);
    };
    for (const btn of modal.querySelectorAll('[data-shift]')) {
      btn.onclick = () => {
        const rate = modal.querySelector('[data-key="rate"]');
        const value = Number(rate.value) || editor.saved.rate;
        rate.value = Math.min(90, Math.max(10, Math.round(value / 5) * 5 + Number(btn.dataset.shift)));
        changedDonationField(editor);
      };
    }
  }
  await loadDonationEditor(editor);
}

async function loadDonationEditor(editor) {
  if (!donationEditorCurrent(editor)) return;
  const { type, modal, channel, errors } = editor;
  const loading = modal.querySelector('.loading');
  const main = modal.querySelector('main');
  const footer = modal.querySelector('footer');
  if (main) {
    errors.textContent = '';
    errors.hidden = main.hidden = true;
    if (footer) footer.hidden = true;
    const banner = modal.querySelector('.banner');
    if (banner) banner.hidden = true;
    loading.hidden = false;
  }
  try {
    if (type === 'sub') {
      const qualified = await checkChannelMonetization();
      if (!donationEditorCurrent(editor)) return;
      if (!qualified) {
        closeDonationModal(type);
        showToast('구독 기능 잠김', 'warn', '구독 설정은 프로 또는 파트너 등급 전용 기능입니다.');
        return;
      }
    }
    const res = await chzzkApi.getDonationDetails(channel);
    if (!res.ok) throw new Error('후원 설정 조회 실패');
    const details = await res.json();
    if (!donationEditorCurrent(editor)) return;
    donationRevision++;
    for (const [kind, config] of Object.entries(DONATION_TYPES)) {
      const data = details[config.target];
      const values = donationValues(kind, data);
      if (values) setDonationFields(kind, values);
      if (kind === type) editor.saved = values;
      const active = kind === 'sub' ? data?.alertActive : data?.donationActive;
      if (typeof active !== 'boolean') continue;
      donationToggle(kind).checked = active;
      donationToggle(kind).disabled = false;
      if (kind !== 'sub') currentDonationState[kind + 'DonationActive'] = active;
    }
    updateDonationDetailButtonsState();
    if (!editor.saved) throw new Error('세부 설정 누락');
    if (!main) return;
    loading.hidden = true;
    main.hidden = false;
    main.scrollTop = 0;
    if (footer) footer.hidden = false;
    renderDonationEditor(editor);
  } catch {
    if (!donationEditorCurrent(editor)) return;
    if (loading) loading.hidden = true;
    if (main) main.hidden = true;
    if (footer) footer.hidden = true;
    donationFailure(errors, 'load', '불러오기 실패', '설정을 다시 불러와 주세요.', () => loadDonationEditor(editor));
  }
}

async function closeDonationModal(type) {
  const editor = donationEditor;
  if (!editor || editor.type !== type || editor.busy || editor.confirming) return;
  if (editor.dirty && donationEditorCurrent(editor)) {
    editor.confirming = true;
    const discard = await showConfirmModal({
      title: '저장하지 않고 닫을까요?', message: '저장하지 않은 변경 사항이 사라집니다.',
      confirmText: '변경 버리기', cancelText: '계속 수정', danger: true
    });
    editor.confirming = false;
    if (editor !== donationEditor) return;
    if (!discard) {
      editor.modal.querySelector('.x').focus();
      return;
    }
  }
  editor.modal.classList.add('hidden');
  donationEditor = null;
  document.getElementById('btn-dsetting-' + type)?.focus();
  fetchDonationsAndChatMode(true);
}

function formatDonationAmount(el) {
  const digits = el.value.replaceAll(',', '');
  if (!/^\d+$/.test(digits) || !Number.isSafeInteger(Number(digits))) return;
  const tail = el.value.slice(el.selectionStart).replaceAll(',', '').length;
  el.value = Number(digits).toLocaleString('ko-KR');
  let caret = el.value.length;
  for (let i = 0; caret && i < tail;) if (el.value[--caret] !== ',') i++;
  el.setSelectionRange(caret, caret);
}

function donationInputError(type, key, n) {
  if (!Number.isSafeInteger(n) || n < 1) return '1 이상의 정수를 입력해 주세요.';
  if (key === 'min' && type === 'chat' && n < 1000) return '최소 1,000치즈부터 가능합니다.';
  if (key === 'duration' && n > 600) return '1~600초 사이로 입력해 주세요.';
  if (key === 'rate' && (n < 10 || n > 90 || n % 5)) return '10~90% 사이에서 5씩 조절해 주세요.';
  return '';
}

function changedDonationField(editor) {
  editor.notice = '';
  donationFailure(editor.errors, 'draft');
  renderDonationEditor(editor);
}

function renderDonationEditor(editor) {
  const { type, modal, saved, busy, errors } = editor;
  const values = {};
  let invalid = false;
  for (const el of modal.querySelectorAll('[data-key]')) {
    const key = el.dataset.key;
    el.disabled = !!busy;
    if (el.type === 'checkbox') values[key] = el.checked;
    else if (el.type === 'radio') {
      if (el.checked) values[key] = Number(el.value);
    } else if (el.type === 'range') {
      values[key] = Number(el.value);
      document.getElementById(el.id + '-label').textContent = el.value + '%';
      el.style.setProperty('--p', el.value + '%');
    } else {
      const digits = key === 'min' || key === 'per' ? el.value.replaceAll(',', '') : el.value;
      values[key] = /^\d+$/.test(digits) ? Number(digits) : NaN;
      const error = document.getElementById(el.id + '-error');
      const hint = donationInputError(type, key, values[key]);
      error.textContent = hint;
      error.hidden = !hint;
      el.setAttribute('aria-invalid', String(!!hint));
      el.classList.toggle('long', el.value.length >= 8);
      el.classList.toggle('extra', el.value.length > 9);
      if (hint) invalid = true;
    }
  }
  if (type === 'video') {
    const limits = [null, ['2,000', '200'], ['30,000', '5,000'], ['300,000', '10,000']][values.filter];
    modal.querySelector('.all').hidden = !limits;
    const criteria = modal.querySelector('.criteria');
    if (limits) {
      criteria.replaceChildren(
        domEl('div', {}, '조회수', domEl('b', { text: limits[0] + '회 이상' })),
        domEl('div', {}, '좋아요', domEl('b', { text: limits[1] + '개 이상' })));
    } else criteria.textContent = '모든 유튜브 영상을 허용합니다.';
  } else if (type === 'mission') {
    const { min, rate } = values;
    for (const bt of modal.querySelectorAll('[data-shift]')) {
      bt.disabled = !!busy || (bt.dataset.shift === '-5' ? rate <= 10 : rate >= 90);
    }
    const example = modal.querySelector('.example');
    if (invalid) example.textContent = '입력값을 확인하면 예시가 표시됩니다.';
    else {
      const base = Math.max(5000, Math.ceil(min / 1000) * 1000);
      const amount = (base / 100) * rate;
      example.replaceChildren(
        domEl('p', { text: `예시 · ${base.toLocaleString('ko-KR')}치즈 후원 시` }),
        domEl('p', {}, '응원금 ', domEl('b', { text: Math.max(1000, amount).toLocaleString('ko-KR') + '치즈' }),
          amount < 1000 ? ' · 최소 금액 적용' : ` · ${rate}% 적용`));
    }
  } else if (type === 'sub') {
    modal.querySelector('[data-key="volume"]').disabled = !!busy || !values.tts;
    modal.querySelector('#dsetting-sub-tts-off').hidden = values.tts;
  }

  const changes = Object.entries(values).filter(([key, value]) =>
    (type !== 'chat' || key === 'min') && value !== saved[key]);
  editor.dirty = changes.length > 0;
  editor.changes = invalid ? null : Object.fromEntries(changes);
  const save = modal.querySelector('.save');
  save.disabled = !!busy || invalid || !editor.dirty || !!errors.querySelector('[data-retry="draft"]');
  save.textContent = busy === 'draft' ? '저장 중' : type === 'chat' ? '금액 저장' : '저장';
  modal.querySelector('.restore').hidden = !editor.dirty;
  for (const btn of modal.querySelectorAll('.restore, .x, .retry')) btn.disabled = !!busy;
  const state = modal.querySelector('.state');
  state.dataset.status = busy === 'draft' ? 'busy' : invalid ? 'error' : editor.notice ? 'ok' : '';
  state.textContent = busy === 'draft' ? '저장 중…' : invalid ? '입력값 확인' : editor.notice ||
    (editor.dirty ? type === 'chat' ? '금액 변경됨' : changes.length + '개 변경' : type === 'chat' ? '최소 1,000치즈' : '변경 없음');
}

async function saveDonationChanges(editor, key = 'draft', checked) {
  if (!donationEditorCurrent(editor) || editor.busy || !editor.saved) return;
  const { type, modal, errors, channel } = editor;
  const instant = key !== 'draft';
  if (!instant && (!editor.changes || !editor.dirty)) return;
  const changes = instant ? { [key]: checked } : editor.changes;
  const payload = {};
  for (const [field, value] of Object.entries(changes)) {
    const [, prop] = DONATION_TYPES[type].fields[field];
    payload[prop] = field === 'exposure' ? (value ? 1000 : 0) : value;
  }
  const title = instant ? (key === 'exposure' ? '금액 표시' : '고액 봉투') :
    { chat: '후원 금액', video: '영상 설정', mission: '미션 설정', sub: '구독 알림' }[type];
  const banner = modal.querySelector('.banner');
  const toggle = instant && modal.querySelector(`[data-key="${key}"]`);
  const focus = document.activeElement;
  if (modal.contains(focus)) modal.focus({ preventScroll: true });
  editor.busy = key;
  if (instant) {
    toggle.checked = checked;
    banner.hidden = false;
    banner.textContent = '변경 중…';
  }
  renderDonationEditor(editor);
  try {
    const save = { chat: chzzkApi.saveDonationDetailChat, video: chzzkApi.saveDonationDetailVideo,
      mission: chzzkApi.saveDonationDetailMission, sub: chzzkApi.saveDonationDetailSubscription }[type];
    const res = await save(payload, channel);
    if (!donationEditorCurrent(editor)) return;
    if (!res.ok) throw new Error('후원 설정 저장 실패');
    Object.assign(editor.saved, changes);
    donationFailure(errors, key);
    if (instant) banner.textContent = title + (checked ? ' 켜짐' : ' 꺼짐');
    else editor.notice = type === 'chat' ? '금액 저장됨' : '저장됨';
  } catch {
    if (!donationEditorCurrent(editor)) return;
    if (instant) {
      toggle.checked = editor.saved[key];
      banner.hidden = true;
    }
    donationFailure(errors, key, '저장 실패 · ' + title, instant ? '이전 상태로 되돌렸습니다.' : '입력값을 유지했습니다.',
      () => saveDonationChanges(editor, key, checked));
  } finally {
    editor.busy = false;
    if (donationEditorCurrent(editor)) {
      renderDonationEditor(editor);
      if (document.activeElement === modal) {
        const retry = errors.querySelector('[data-retry="' + key + '"]');
        const fallback = modal.querySelector('[data-key]:enabled');
        (retry || (focus.isConnected && !focus.disabled ? focus : fallback)).focus({ preventScroll: true });
      }
    }
  }
}

async function fetchDonationsAndChatMode(silent = false) {
  const request = ++donationRevision;
  const revision = chatModeRevision;
  const channel = userChannelId;
  const read = async request => {
    const res = await request;
    return res.ok ? res.json() : null;
  };
  const [chat, donations] = await Promise.allSettled([
    read(chzzkApi.getChatMode()), read(chzzkApi.getDonations())
  ]);
  if (channel !== userChannelId || request !== donationRevision || donationSwitches.size) return;
  if (chat.value && revision === chatModeRevision) applyChatModeUI(chat.value);

  const d = donations.value;
  const errors = document.getElementById('donation-menu-failures');
  if (!d || Object.values(DONATION_TYPES).some(({ target }) => typeof d[target] !== 'boolean')) {
    donationFailure(errors, 'load', '불러오기 실패', '후원 상태를 다시 확인해 주세요.', () => refreshDonationsAndRevenue());
    return;
  }
  donationFailure(errors, 'load');
  for (const [type, { target }] of Object.entries(DONATION_TYPES)) {
    const el = donationToggle(type);
    el.checked = d[target];
    el.disabled = false;
    if (type !== 'sub') currentDonationState[type + 'DonationActive'] = d[target];
  }
  updateDonationDetailButtonsState();
  if (!silent) showToast('후원 설정 갱신 완료', 'success');
}

async function updateDonationSetting(type, silent = false, retryValue) {
  type = type.toLowerCase();
  const config = DONATION_TYPES[type];
  const el = donationToggle(type);
  if (!config || !el || donationSwitches.has(type)) return;
  const enabled = retryValue ?? el.checked;
  const channel = userChannelId;
  if (!channel) return;
  const previous = type === 'sub' ? retryValue === undefined ? !enabled : el.checked : currentDonationState[type + 'DonationActive'];
  const errors = document.getElementById('donation-menu-failures');
  const switches = donationSwitches;
  const valid = () => channel === userChannelId && switches === donationSwitches;
  switches.add(type);
  donationRevision++;
  el.disabled = true;
  updateDonationDetailButtonsState();
  try {
    if (type === 'sub' && enabled) {
      const qualified = await checkChannelMonetization();
      if (!valid()) return;
      if (!qualified) {
        el.checked = false;
        donationFailure(errors, type);
        showToast('구독 설정 잠김', 'warn', '구독 알림은 프로 또는 파트너 등급 전용 기능입니다.');
        return;
      }
    }
    const res = await chzzkApi.toggleDonation(config.target, enabled, channel);
    if (!res.ok) throw new Error('후원 설정 저장 실패');
    const don = await res.json();
    if (!valid()) return;
    const active = don[config.target];
    if (typeof active !== 'boolean') throw new Error('후원 상태 확인 실패');
    el.checked = active;
    if (type !== 'sub') currentDonationState[type + 'DonationActive'] = active;
    donationFailure(errors, type);
    if (!silent) showToast(config.name + (active ? ' 켜짐' : ' 꺼짐'), 'success');
  } catch {
    if (!valid()) return;
    el.checked = previous;
    if (!silent) donationFailure(errors, type, '저장 실패 · ' + config.name, '이전 상태로 되돌렸습니다.',
      () => valid() && updateDonationSetting(type, false, enabled));
  } finally {
    if (valid()) {
      donationRevision++;
      switches.delete(type);
      el.disabled = false;
      updateDonationDetailButtonsState();
    }
  }
}

function formatSlowSec(sec) {
  if (sec >= 60) return `${sec / 60}분`;
  return `${sec}초`;
}

async function updateChatEmojiMode(enabled) {
  const el = document.getElementById('toggle-emoji-mode');
  try {
    const res = await chzzkApi.setEmojiMode(enabled);
    if (res.ok) {
      const chat = await res.json();
      currentChatModeState.chatEmojiMode = !!chat.emojiOnly;
      if (el) el.checked = currentChatModeState.chatEmojiMode;
      showToast(currentChatModeState.chatEmojiMode ? '😀 이모티콘 전용 모드 ON' : '💬 일반 채팅 모드로 전환', 'success');
    } else {
      if (el) el.checked = currentChatModeState.chatEmojiMode;
      showToast('이모티콘 모드 변경 실패', 'error', '쿠키 로그인 상태를 확인하세요.');
    }
  } catch (e) {
    if (el) el.checked = currentChatModeState.chatEmojiMode;
    showToast('통신 오류', 'error', e.message);
  }
}

async function updateChatSlowMode(sec) {
  const el = document.getElementById('select-slow-mode');
  const elStatus = document.getElementById('slow-mode-status');
  try {
    const res = await chzzkApi.setSlowMode(sec);
    if (res.ok) {
      const chat = await res.json();
      currentChatModeState.chatSlowModeSec = Number(chat.slowSec) || 0;
      if (el) el.value = String(currentChatModeState.chatSlowModeSec);
      if (elStatus) {
        if (currentChatModeState.chatSlowModeSec > 0) {
          elStatus.textContent = formatSlowSec(currentChatModeState.chatSlowModeSec);
          elStatus.className = 'text-[10px] text-[#00FFA3] font-bold font-mono';
          showToast(`⏱️ 저속 모드 (${formatSlowSec(currentChatModeState.chatSlowModeSec)}) 설정 완료`, 'success');
        } else {
          elStatus.textContent = 'OFF';
          elStatus.className = 'text-[10px] text-slate-400 font-mono font-semibold';
          showToast('⏱️ 저속 모드 해제 완료', 'success');
        }
      }
    } else {
      if (el) el.value = String(currentChatModeState.chatSlowModeSec);
      showToast('저속 모드 변경 실패', 'error', '쿠키 로그인 상태를 확인하세요.');
    }
  } catch (e) {
    if (el) el.value = String(currentChatModeState.chatSlowModeSec);
    showToast('통신 오류', 'error', e.message);
  }
}

async function applyChatRuleInstant() {
  const group = getSelectedChatGroup();
  const minMin = group === 'FOLLOWER' ? (parseInt(document.getElementById('min-follower-minute')?.value) || 0) : 0;
  const subEx = !!document.getElementById('toggle-sub-exception')?.checked;

  const payloadChat = {
    chatAvailableGroup: group,
    minFollowerMinute: minMin,
    allowSubscriberInFollowerMode: subEx
  };

  try {
    const res = await chzzkApi.saveChatRule(payloadChat);
    if (res.ok) {
      const groupNames = { ALL: '모두', FOLLOWER: '팔로워 전용', MANAGER: '운영자 전용' };
      let msg = `채팅 권한: ${groupNames[group] || group}`;
      if (group === 'FOLLOWER') {
        msg += minMin > 0 ? ` (${minMin}분 이상)` : ' (제한 없음)';
      }
      showToast(msg, 'success');
    } else {
      let chatErrorMsg = '채팅 권한 변경에 실패했습니다.';
      try {
        const errChat = await res.json();
        if (errChat && errChat.message) chatErrorMsg = errChat.message;
      } catch (e) {}
      showToast('채팅 권한 변경 실패', 'error', chatErrorMsg);
    }
  } catch (err) {
    showToast('채팅 권한 변경 오류', 'error', err.message);
  }
}

function onChatGroupChange(val, skipApi = false) {
  const opts = document.getElementById('follower-options');
  if (opts) {
    opts.style.display = val === 'FOLLOWER' ? 'flex' : 'none';
  }
  if (!skipApi) {
    applyChatRuleInstant();
  }
}

function getSelectedChatGroup() {
  const selected = document.querySelector('input[name="chatAvailableGroup"]:checked');
  return selected ? selected.value : 'ALL';
}

function setSelectedChatGroup(val) {
  const el = document.querySelector(`input[name="chatAvailableGroup"][value="${val}"]`);
  if (el) {
    el.checked = true;
  } else {
    const defaultEl = document.querySelector('input[name="chatAvailableGroup"][value="ALL"]');
    if (defaultEl) defaultEl.checked = true;
  }
  onChatGroupChange(val, true);
}

// ===== 방송 URL, 스트림 키 & 오버레이 패널 전환 =====
let activeUrlsPanelTab = 'layers';
let sourceUrlSession = null;
let pendingStreamKey = null;

function switchUrlsPanelTab(tab) {
  const layers = tab === 'layers';
  if (!layers && !checkLoginGuard('방송 URL 및 스트림 키 확인')) return;
  activeUrlsPanelTab = layers ? 'layers' : 'urls';
  document.getElementById('urls-panel').classList.toggle('source-url-page', !layers);
  document.getElementById('urls-panel-title-text').textContent = layers ? '오버레이 설정' : '소스 URL';
  document.getElementById('tab-content-urls').hidden = layers;
  const layersPanel = document.getElementById('tab-content-layers');
  layersPanel.hidden = !layers;
  document.getElementById('urls-panel-refresh').hidden = layers;
  if (layers) {
    resetSourceUrls();
    layersPanel.querySelector('.overlay-manager')?.dispatchEvent(new Event('overlay-activated'));
  } else if (!sourceUrlSession) {
    fetchStreamingInfo();
  }
}

function toggleUrlsPanel(initialTab = null) {
  toggleSidePanel('urls-panel', {
    onOpen: () => {
      const hasLogin = userChannelId || (serverConfig.nid_aut && serverConfig.nid_ses);
      switchUrlsPanelTab(initialTab || ((hasLogin && activeUrlsPanelTab === 'urls') ? 'urls' : 'layers'));
    },
    onClose: resetSourceUrls
  });
}

function openOverlaySettingsPanel() {
  const panel = document.getElementById('urls-panel');
  if (panel && !panel.classList.contains('open')) {
    toggleUrlsPanel('layers');
    return;
  }
  switchUrlsPanelTab('layers');
}

function sourceUrlCurrent(session) {
  return !!session && session === sourceUrlSession && !!userChannelId && session.channel === userChannelId;
}

function setSourceVisibility(input, show) {
  const eye = input.nextElementSibling;
  input.type = show ? 'text' : 'password';
  eye.title = show ? '숨기기' : '보기';
  eye.setAttribute('aria-label', input.getAttribute('aria-label') + ' ' + eye.title);
  eye.setAttribute('aria-pressed', String(show));
}

function maskSourceUrls(root = document) {
  for (const input of root.querySelectorAll('.source-field input[type="text"]')) setSourceVisibility(input, false);
}

function initSourceUrlFields() {
  const template = document.getElementById('source-field-actions');
  for (const row of document.querySelectorAll('#tab-content-urls .source-field')) {
    const input = row.querySelector('input');
    row.append(template.content.cloneNode(true));
    const eye = row.querySelector('.source-eye');
    const copy = row.querySelector('.source-copy');
    const label = input.getAttribute('aria-label');
    eye.setAttribute('aria-controls', input.id);
    setSourceVisibility(input, false);
    eye.onclick = () => {
      const reveal = input.type === 'password';
      maskSourceUrls();
      if (reveal && input.value && sourceUrlCurrent(sourceUrlSession)) setSourceVisibility(input, true);
    };
    copy.setAttribute('aria-label', label + ' 복사');
    copy.onclick = () => copyFieldValue(input.id, label, copy);
  }
  for (const group of document.querySelectorAll('#tab-content-urls details')) {
    group.addEventListener('toggle', () => { if (!group.open) maskSourceUrls(group); });
  }
  document.addEventListener('visibilitychange', () => { if (document.hidden) maskSourceUrls(); });
  window.addEventListener('pagehide', () => maskSourceUrls());
}

function setSourceValue(input, value, placeholder = '값 없음') {
  if (!input) return;
  input.value = typeof value === 'string' ? value : '';
  input.placeholder = input.value ? '' : placeholder;
  for (const button of input.parentElement?.querySelectorAll?.('button') || []) {
    button.disabled = !input.value;
  }
}

function populateLocalDockUrlInputs() {
  const origin = window.location.origin;
  setSourceValue(document.getElementById('field-main-dock-url'), origin + '/');
  setSourceValue(document.getElementById('field-mini-dock-url'), origin + '/mini');
  setSourceValue(document.getElementById('field-stats-dock-url'), origin + '/stats');
}

function resetSourceUrls() {
  if (!sourceUrlSession) return;
  sourceUrlSession = null;
  maskSourceUrls();
  for (const input of document.querySelectorAll('.source-field input')) setSourceValue(input, '', '');
  document.querySelectorAll('#tab-content-urls .source-done').forEach(clearSourceFeedback);
}

function closeAccountSourceUrls() {
  if (!sourceUrlSession) return;
  resetSourceUrls();
  document.getElementById('urls-panel').classList.remove('open');
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

function setSourceActions(enabled) {
  document.getElementById('source-reissue').disabled = !enabled;
  for (const button of document.querySelectorAll('.source-tests button')) button.disabled = !enabled;
}

async function fetchStreamingInfo() {
  if (activeUrlsPanelTab !== 'urls' || !document.getElementById('urls-panel').classList.contains('open')) return;
  resetSourceUrls();
  const session = sourceUrlSession = { channel: userChannelId };
  const errorBox = document.getElementById('source-url-error');
  errorBox.hidden = true;
  setSourceActions(false);
  const remoteFields = document.querySelectorAll('.source-field [data-source-key]');
  for (const input of remoteFields) setSourceValue(input, '', '불러오는 중…');
  if (!userChannelId) session.channel = await resolveChannelId();
  if (session !== sourceUrlSession) return;
  if (!sourceUrlCurrent(session)) {
    for (const input of remoteFields) setSourceValue(input, '', '로그인 필요');
    showToast('로그인 필요', 'warn', '치지직 로그인 설정을 먼저 완료해 주세요.');
    return;
  }
  populateLocalDockUrlInputs();
  // 재발급 중 다시 열면 이전 키를 먼저 가져오지 않도록 요청 완료를 기다린다.
  if (pendingStreamKey) await pendingStreamKey;
  if (!sourceUrlCurrent(session)) return;
  try {
    const res = await chzzkApi.getStreamingUrls();
    const data = res.ok ? await res.json() : null;
    if (!sourceUrlCurrent(session)) return;
    if (!data || typeof data.streamKey !== 'string') throw new Error('missing source data');
    for (const input of remoteFields) setSourceValue(input, data[input.dataset.sourceKey]);
    setSourceActions(true);
    return true;
  } catch {
    if (!sourceUrlCurrent(session)) return;
    for (const input of remoteFields) setSourceValue(input, '', '조회 실패');
    errorBox.hidden = false;
    return false;
  }
}

async function reissueStreamKey() {
  const session = sourceUrlSession;
  const button = document.getElementById('source-reissue');
  if (!sourceUrlCurrent(session) || button.disabled || pendingStreamKey || !checkLoginGuard('스트림 키 재발급')) return;
  maskSourceUrls();
  const ok = await showConfirmModal({
    title: '스트림 키를 재발급할까요?',
    message: '기존 키는 더 이상 쓸 수 없습니다.',
    submessage: '다음 방송 전 OBS 방송 설정에 새 키를 넣어 주세요.',
    confirmText: '재발급',
    cancelText: '취소',
    danger: true,
    icon: ''
  });
  if (!sourceUrlCurrent(session)) return;
  button.focus();
  if (!ok || pendingStreamKey) return;
  pendingStreamKey = replaceStreamKey(session);
  try { await pendingStreamKey; } finally { pendingStreamKey = null; }
}

async function replaceStreamKey(session) {
  const input = document.getElementById('field-stream-key');
  const button = document.getElementById('source-reissue');
  maskSourceUrls();
  button.disabled = true;
  setSourceValue(input, '', '재발급 중…');
  try {
    const res = await chzzkApi.reissueStreamKey();
    const data = res.ok ? await res.json() : null;
    if (!sourceUrlCurrent(session)) return;
    if (typeof data?.streamKey !== 'string' || !data.streamKey.trim()) throw new Error('missing key');
    maskSourceUrls();
    setSourceValue(input, data.streamKey);
    button.disabled = false;
    showToast('스트림 키 재발급 완료', 'success', 'OBS 방송 설정에 새 스트림 키를 업데이트하세요.');
  } catch {
    if (!sourceUrlCurrent(session)) return;
    setSourceValue(input, '', '재확인 필요');
    showToast('재발급 결과 확인 실패', 'error', '새로고침으로 현재 스트림 키를 확인하세요.');
  }
}

function clearSourceFeedback(button) {
  clearTimeout(button.feedbackTimer);
  button.classList.remove('source-done');
}

function markSourceDone(button) {
  clearSourceFeedback(button);
  button.classList.add('source-done');
  button.feedbackTimer = setTimeout(() => clearSourceFeedback(button), 1350);
}

async function sendDonationTestAlert(type, btn) {
  const session = sourceUrlSession;
  if (!sourceUrlCurrent(session) || btn.disabled || !checkLoginGuard('후원 테스트 알림 발송')) return;
  clearSourceFeedback(btn);
  btn.disabled = true;
  try {
    const res = await chzzkApi.sendDonationTest(type);
    if (!sourceUrlCurrent(session)) return;
    if (!res.ok) throw new Error('test failed');
    markSourceDone(btn);
    showToast('테스트 알림 발송', 'success', btn.getAttribute('aria-label') + ' 알림을 오버레이로 전송했습니다.');
  } catch {
    if (sourceUrlCurrent(session)) showToast('테스트 알림 실패', 'error', '오버레이로 알림을 보내지 못했습니다.');
  } finally {
    if (sourceUrlCurrent(session)) btn.disabled = false;
  }
}

function copyWithSelection(value) {
  const previous = document.activeElement;
  const scratch = document.createElement('textarea');
  scratch.readOnly = true;
  scratch.value = value;
  scratch.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
  document.body.appendChild(scratch);
  try {
    scratch.select();
    return document.execCommand('copy') === true;
  } catch {
    return false;
  } finally {
    scratch.value = '';
    scratch.remove();
    previous?.focus({ preventScroll: true });
  }
}

async function copyFieldValue(fieldId, label, button) {
  const input = document.getElementById(fieldId);
  const value = input?.value;
  const session = sourceUrlSession;
  const current = () => input?.value === value && (!button || sourceUrlCurrent(session));
  if (!value || !current()) {
    showToast('복사 실패', 'warn', '복사할 값이 없습니다.');
    return;
  }
  if (button) clearSourceFeedback(button);
  let copied = false;
  try {
    await navigator.clipboard.writeText(value);
    copied = true;
  } catch {
    if (current()) copied = copyWithSelection(value);
  }
  if (!current()) return;
  if (!copied) {
    showToast('복사 실패', 'error', '클립보드에 복사하지 못했습니다.');
    return;
  }
  if (button) markSourceDone(button);
  showToast(label + ' 복사 완료', 'success');
}

function openRevenueNoticeModal() {
  showBetaNoticeModal('revenue', {
    icon: '🚧',
    title: '기능 준비 중 안내',
    message: '후원 수익 요약 기능은 현재 개발 및 연동 테스트 진행 중인 베타 기능입니다.',
    submessage: 'ℹ️ 정확한 후원 수익 집계 및 정산 내역은 치지직 스튜디오 공식 웹사이트의 정산 관리 메뉴에서 확인해 주시기 바랍니다.'
  });
}

function openRemoteNoticeModal() {
  showBetaNoticeModal('remote', {
    icon: '🚧',
    title: '리모컨 베타 기능 안내',
    message: '리모컨 패널은 현재 개발 및 연동 테스트 진행 중인 베타 기능입니다.',
    submessage: 'ℹ️ 일부 기능(후원 관리·음량 조절 등)이 정상 동작하지 않을 경우 상단의 "치지직 리모컨 ↗" 버튼으로 공식 리모컨 창을 이용해 주세요.'
  });
}

function getFormattedYM(date) {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, '0');
  return `${y}${m}`;
}

function updateRevenueDisplayDate() {
  const disp = document.getElementById('revenue-month-display');
  if (disp) {
    const y = currentRevenueDate.getFullYear();
    const m = currentRevenueDate.getMonth() + 1;
    disp.textContent = `${y}년 ${m}월`;
  }
}

function changeRevenueMonth(delta) {
  currentRevenueDate.setDate(1);
  currentRevenueDate.setMonth(currentRevenueDate.getMonth() + delta);
  updateRevenueDisplayDate();
  fetchRevenueSummary();
}

function syncMasterRevenuePrivacyLabel() {
  const anyPrivate = revenuePrivacyState.total || revenuePrivacyState.settlement || revenuePrivacyState.count;
  const labelEl = document.getElementById('label-toggle-rev-all');
  if (labelEl) labelEl.textContent = anyPrivate ? '전체 표시' : '전체 가림';
}

function toggleRevenueFieldPrivacy(field) {
  if (field !== 'total' && field !== 'settlement' && field !== 'count') return;
  revenuePrivacyState[field] = !revenuePrivacyState[field];
  const isPrivate = revenuePrivacyState[field];
  const elMap = {
    total: 'revenue-total-amount',
    settlement: 'revenue-settlement-amount',
    count: 'revenue-donation-count'
  };
  const elAmount = document.getElementById(elMap[field]);
  if (elAmount) elAmount.classList.toggle('blur-[5px]', isPrivate);
  syncMasterRevenuePrivacyLabel();
}

function toggleAllRevenuePrivacy() {
  const shouldReveal = revenuePrivacyState.total || revenuePrivacyState.settlement || revenuePrivacyState.count;
  const nextPrivate = !shouldReveal;
  ['total', 'settlement', 'count'].forEach(field => {
    revenuePrivacyState[field] = nextPrivate;
  });
  document.getElementById('revenue-total-amount')?.classList.toggle('blur-[5px]', nextPrivate);
  document.getElementById('revenue-settlement-amount')?.classList.toggle('blur-[5px]', nextPrivate);
  document.getElementById('revenue-donation-count')?.classList.toggle('blur-[5px]', nextPrivate);
  syncMasterRevenuePrivacyLabel();
}

let revenueFetchSeq = 0;
async function fetchRevenueSummary() {
  if (!userChannelId) await resolveChannelId();
  if (!userChannelId) return;

  const seq = ++revenueFetchSeq;
  const ym = getFormattedYM(currentRevenueDate);
  updateRevenueDisplayDate();

  const spinner = document.getElementById('revenue-loading-spinner');
  if (spinner) spinner.style.display = 'inline-block';

  if (revenueCache[ym]) {
    renderRevenueData(revenueCache[ym]);
    if (spinner) spinner.style.display = 'none';
    return;
  }

  try {
    const res = await chzzkApi.getRevenueSummary(ym);
    if (seq !== revenueFetchSeq) return;
    if (res.ok) {
      const data = await res.json();
      if (seq !== revenueFetchSeq) return;
      const content = data.content || data;
      revenueCache[ym] = content;
      renderRevenueData(content);
    } else if (res.status === 403) {
      renderRevenueError('수익 창출 계약(프로/파트너) 이후 확인 가능합니다.');
    } else {
      renderRevenueError('해당 월 수익 데이터를 불러올 수 없습니다.');
    }
  } catch (e) {
    if (seq !== revenueFetchSeq) return;
    renderRevenueError(e.message);
  } finally {
    if (seq === revenueFetchSeq && spinner) spinner.style.display = 'none';
  }
}

function renderRevenueData(content) {
  const summaryList = content?.summaryList || [];
  const item = summaryList.length > 0 ? summaryList[0] : null;

  const elTotal = document.getElementById('revenue-total-amount');
  const elSettlement = document.getElementById('revenue-settlement-amount');
  const elCount = document.getElementById('revenue-donation-count');
  const elStatus = document.getElementById('revenue-settlement-status');
  const elPaidDate = document.getElementById('revenue-paid-date');

  if (!item) {
    if (elTotal) elTotal.textContent = '₩ 0';
    if (elSettlement) elSettlement.textContent = '₩ 0';
    if (elCount) elCount.textContent = '0건';
    if (elStatus) {
      elStatus.textContent = '내역 없음';
      elStatus.className = 'px-2 py-0.5 rounded text-[10px] font-bold bg-[#161F2E] text-slate-400';
    }
    if (elPaidDate) elPaidDate.textContent = '-';
    return;
  }

  const total = (item.totalRevenue || 0).toLocaleString();
  const settlement = (item.totalSettlement || 0).toLocaleString();
  const count = (item.donationCount || 0).toLocaleString();

  if (elTotal) elTotal.textContent = `₩ ${total}`;
  if (elSettlement) elSettlement.textContent = `₩ ${settlement}`;
  if (elCount) elCount.textContent = `${count}건`;

  const statusMap = {
    NONE: { label: '미정산 (NONE)', class: 'bg-[#161F2E] text-slate-400' },
    WAITING: { label: '정산 대기 중', class: 'bg-amber-950/80 text-amber-300 border border-amber-800/50' },
    IN_PROGRESS: { label: '정산 진행 중', class: 'bg-blue-950/80 text-blue-300 border border-blue-800/50' },
    SETTLED: { label: '정산 완료', class: 'bg-emerald-950/80 text-[#00FFA3] border border-emerald-800/50' }
  };

  const st = statusMap[item.settlementStatus] || { label: item.settlementStatus || 'NONE', class: 'bg-[#161F2E] text-slate-400' };
  if (elStatus) {
    elStatus.textContent = st.label;
    elStatus.className = `px-2 py-0.5 rounded text-[10px] font-bold ${st.class}`;
  }

  if (elPaidDate) {
    if (Array.isArray(item.paidSettlementDate)) {
      elPaidDate.textContent = `${item.paidSettlementDate[0]}년 ${item.paidSettlementDate[1]}월`;
    } else if (item.paidSettlementDate) {
      elPaidDate.textContent = String(item.paidSettlementDate);
    } else {
      elPaidDate.textContent = '-';
    }
  }
}

function renderRevenueError(msg) {
  const elTotal = document.getElementById('revenue-total-amount');
  const elSettlement = document.getElementById('revenue-settlement-amount');
  const elStatus = document.getElementById('revenue-settlement-status');
  if (elTotal) elTotal.textContent = '-';
  if (elSettlement) elSettlement.textContent = '-';
  if (elStatus) {
    elStatus.textContent = msg;
    elStatus.className = 'px-2 py-0.5 rounded text-[10px] font-medium bg-red-950/80 text-red-300 border border-red-800/50';
  }
}

// 초기 로드 시 로컬 독 URL 사전 바인딩 및 물방울 탭 알약 초기화
function syncAllVisibleLiquidPills() {
  [
    'remote-liquid-tabs',
    'mission-sort-group',
    'settings-liquid-nav'
  ].forEach(id => {
    const active = document.querySelector(`#${id} .liquid-tab-btn.active, #${id} .settings-nav-btn.active`);
    if (active) moveLiquidPill(id, active, false);
  });
}

document.addEventListener('DOMContentLoaded', () => {
  initSourceUrlFields();
  requestAnimationFrame(syncAllVisibleLiquidPills);
});

let resizePillRafId = 0;
window.addEventListener('resize', () => {
  if (resizePillRafId) return;
  resizePillRafId = requestAnimationFrame(() => {
    resizePillRafId = 0;
    syncAllVisibleLiquidPills();
  });
});
if (document.fonts && document.fonts.ready) {
  document.fonts.ready.then(syncAllVisibleLiquidPills).catch(() => {});
}
