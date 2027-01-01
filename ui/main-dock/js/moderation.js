// ============================================================
//  CHZZK OBS Dock - Moderation, Donations & Remote Controller
//  ui/main-dock/js/moderation.js
// ============================================================

const IS_STANDALONE_REMOTE_VIEW = typeof window !== 'undefined' &&
  typeof window.location?.search === 'string' &&
  new URLSearchParams(window.location.search).get('view') === 'remote';

var currentDonationState = {
  chatDonationActive: false,
  videoDonationActive: false,
  missionDonationActive: false
};

var cachedNewsFeeds = [];
var currentPartyInfo = null;
var isRemoteAlertPaused = null;
let remoteCanSendCommands = false;
var activeRemoteTab = 'all';
var activeMissionSort = 'LATEST';
const pendingMissions = new Set();
const recentReplays = new Set();
const ignoredVideos = new Set();
let missionDeadlineTimer;
let remoteStateSeq = 0;
let pauseSaving = false;
var remotePollTimer = null;

var remoteFilterChips = {
  FOLLOW: true,
  SUB: true,
  DONATION: true,
  AD: true,
  SHOP: true
};

var customFilterColors = {};
var remoteFilterDraft = null;
const REMOTE_FILTER_KEYS = ['FOLLOW', 'SUB', 'DONATION', 'AD', 'SHOP'];
const REMOTE_FILTER_LABELS = {
  FOLLOW: '팔로우',
  SUB: '구독',
  DONATION: '후원',
  AD: '광고',
  SHOP: '상품 구매'
};
const REMOTE_FILTER_DEFAULTS = {
  FOLLOW: '#FB7185',
  SUB: '#22D3EE',
  DONATION: '#00D99A',
  AD: '#FBBF24',
  SHOP: '#A78BFA'
};
const REMOTE_FILTER_SWATCHES = [
  ['그린', '#00FFA3'],
  ['스카이', '#38BDF8'],
  ['퍼플', '#A78BFA'],
  ['핑크', '#F472B6'],
  ['앰버', '#FBBF24'],
  ['코랄', '#FB7185']
];
const REMOTE_FILTER_SAMPLES = {
  FOLLOW: { title: '노을빛 · 팔로우', body: '채널을 팔로우했습니다.', time: '21:03' },
  SUB: { title: '달콩 · 구독 6개월', body: '벌써 반년이네요. 응원합니다!', time: '21:01' },
  DONATION: { title: '여름밤 · 2,000 치즈', body: '오늘 합방 너무 재밌어요!', time: '21:04' },
  AD: { title: '중간 광고 · 5분 전', body: '5분 뒤 중간 광고가 시작됩니다.', time: '20:59' },
  SHOP: { title: '바다별 · 상품 구매', body: '방송 기념 스티커를 구매했습니다.', time: '20:58' }
};

var remoteVolumeTimers = {};
const pendingVolumeWrites = new Map();
const pendingSkips = new Set();
let missionLoadState = '';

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
    triggerIds: ['menu-item-chatmode', 'menu-drawer', 'menu-left-popover', 'modal-custom-confirm'],
    onClose: () => window.chatSettings?.close()
  },
  {
    id: 'popover-donations',
    triggerIds: ['menu-item-donations', 'menu-drawer', 'menu-left-popover', 'modal-dsetting-chat', 'modal-dsetting-video', 'modal-dsetting-mission', 'modal-dsetting-sub', 'modal-dsetting-fever', 'modal-custom-confirm'],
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
  if (IS_STANDALONE_REMOTE_VIEW) return;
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

// ===== 왼쪽 도구 메뉴와 채팅·후원 설정 =====
const MENU_POPOVER_TRIGGERS = {
  'popover-donations': 'menu-item-donations'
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
  layoutQuickMenu();
}

function closeMenuLeftPopovers(exceptId = '') {
  if (exceptId !== 'popover-chatmode') window.chatSettings?.close();
  Object.entries(MENU_POPOVER_TRIGGERS).forEach(([id, triggerId]) => {
    const triggerEl = document.getElementById(triggerId);
    if (id === exceptId) return;
    triggerEl?.classList.remove('is-popover-active');
    document.getElementById(id)?.classList.add('hidden');
  });
  if (!exceptId) {
    document.getElementById('menu-left-popover')?.classList.add('hidden');
    layoutQuickMenu();
  }
}

// Keep the drawer logically open for dock sync even when a quick panel replaces it.
function layoutQuickMenu() {
  const drawer = document.getElementById('menu-drawer');
  if (!drawer) return;
  const zoom = parseFloat(document.body?.style?.zoom) || 1;
  const side = window.innerWidth / zoom >= 452;
  const quick = document.getElementById('popover-chatmode')?.open ||
    document.getElementById('menu-left-popover')?.classList.contains('hidden') === false;
  document.body?.classList?.toggle('quick-side', side);
  const open = drawer.classList.contains('open');
  if (open && quick && !side && drawer.contains?.(document.activeElement)) {
    const chatOpen = document.getElementById('popover-chatmode')?.open;
    document.getElementById(chatOpen ? 'chat-settings-close' : 'close-quick-donation')?.focus?.({preventScroll:true});
  }
  drawer.inert = !open || Boolean(quick && !side);
  for (const id of ['menu-item-chatmode', 'menu-item-donations']) {
    const button = document.getElementById(id);
    button?.setAttribute('aria-expanded', String(open && button.classList.contains('is-popover-active')));
  }
}

function syncDockBackground(hasOpenPanel) {
  const blocked = hasOpenPanel || document.getElementById('menu-drawer')?.classList.contains('open');
  for (const id of ['main-view', 'dock-server-offline-banner']) {
    const el = document.getElementById(id);
    if (el) el.inert = Boolean(blocked);
  }
}

if (!IS_STANDALONE_REMOTE_VIEW && typeof window !== 'undefined') window.addEventListener?.('resize', layoutQuickMenu);

function closeQuickDonation() {
  closeMenuLeftPopoverEntry('popover-donations');
  document.getElementById('menu-item-donations')?.focus?.({preventScroll:true});
}

function closeToolPanel(id, toggle) {
  const panel = document.getElementById(id);
  const origin = panel?.dataset?.menuOrigin;
  toggle();
  if (origin && !panel.classList.contains('open')) {
    openMenuDrawer(origin);
  }
}

function openMenuDrawer(focusId = 'menu-item-chatmode') {
  if (typeof closeAllPopovers === 'function') closeAllPopovers();
  closeMenuLeftPopovers();
  const drawer = document.getElementById('menu-drawer');
  const backdrop = document.getElementById('menu-drawer-backdrop');
  const btn = document.getElementById('btn-menu-drawer');
  drawer?.classList.add('open');
  backdrop?.classList.add('open');
  drawer?.setAttribute('aria-hidden', 'false');
  btn?.setAttribute('aria-expanded', 'true');
  layoutQuickMenu();
  document.getElementById(focusId)?.focus?.();
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

function openMenuLeftPopover(popoverId) {
  if (popoverId === 'popover-chatmode') return window.chatSettings?.open();
  const switching = Boolean(document.getElementById('popover-chatmode')?.open);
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
  container?.classList.toggle("quick-switch", switching);
  container?.classList.remove('hidden');
  target?.classList.remove('hidden');
  document.getElementById(triggerId)?.classList.add('is-popover-active');
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
  layoutQuickMenu();
  document.getElementById('close-quick-donation')?.focus?.({preventScroll:true});
}

function closeMenuDrawer() {
  const drawer = document.getElementById('menu-drawer');
  const backdrop = document.getElementById('menu-drawer-backdrop');
  const btn = document.getElementById('btn-menu-drawer');
  const wasOpen = drawer?.classList.contains('open');
  drawer?.classList.remove('open');
  backdrop?.classList.remove('open');
  btn?.setAttribute('aria-expanded', 'false');
  closeMenuLeftPopovers();
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
  if (wasOpen) btn?.focus?.({preventScroll:true});
  drawer?.setAttribute('aria-hidden', 'true');
}

function toggleMenuDrawer() {
  const drawer = document.getElementById('menu-drawer');
  if (drawer && drawer.classList.contains('open')) closeMenuDrawer();
  else openMenuDrawer();
}

function openMenuFeature(feature) {
  const fromDrawer = document.getElementById('menu-drawer')?.classList.contains('open');
  if (feature === 'donations') {
    toggleDonationsPopover();
    return;
  }
  if (feature === 'chatmode') {
    if (document.getElementById('popover-chatmode')?.open) window.chatSettings.close(true);
    else window.chatSettings.open();
    return;
  }
  closeMenuDrawer();
  if (feature === 'mypage') return openMyPageModal(fromDrawer);
  if (feature === 'party') togglePartyPanel();
  else if (feature === 'remote') {
    if (typeof toggleRemotePanel === 'function') toggleRemotePanel();
  } else if (feature === 'urls') {
    if (typeof toggleUrlsPanel === 'function') toggleUrlsPanel('layers');
  } else if (feature === 'studio-urls') {
    if (typeof toggleUrlsPanel === 'function') toggleUrlsPanel('urls');
  } else if (feature === 'settings') {
    if (typeof toggleSettings === 'function') toggleSettings();
  }
  const target = feature === 'studio-urls' ? 'urls' : feature;
  const panel = document.getElementById(target + '-panel');
  if (fromDrawer && panel?.classList.contains('open')) {
    panel.dataset.menuOrigin = feature === 'party' ? 'btn-party-panel' :
      feature === 'settings' ? 'btn-settings' : 'menu-item-' + feature;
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
  for (const type of Object.keys(DONATION_TYPES)) setDonationSummary(type);
  updateDonationDetailButtonsState();
  if (icon) icon.classList.add('animate-spin');
  try {
    await fetchDonationSwitches(silent);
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

if (!IS_STANDALONE_REMOTE_VIEW && typeof window !== 'undefined') {
  window.addEventListener('focus', syncChatWindowBtnState);
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', syncChatWindowBtnState, { once: true });
  } else {
    syncChatWindowBtnState();
  }
}

function setToolWindowPending(id, pending) {
  const button = document.getElementById(id);
  if (!button || (pending && button.disabled)) return false;
  button.disabled = pending;
  button.setAttribute('aria-busy', String(pending));
  return true;
}

async function openChatWebview() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('채팅창 열기')) return;
  if (!setToolWindowPending('header-btn-chat', true)) return;
  try {
    const res = await chzzkApi.openChatWebview(userChannelId || '', { toggle: true });
    if (res.ok) {
      const data = await res.json();
      setChatButtonActive(data.status !== 'closed' && (data.open ?? data.status === 'started'));
      if (data.status === 'closed') {
        showToast('💬 채팅창 닫힘', 'info', data.message || '실시간 채팅창을 닫았습니다.');
      } else if (data.status === 'started') {
        showToast('💬 채팅창 실행됨', 'success', data.message || '독립 채팅창이 열렸습니다.');
      } else {
        showToast('채팅창 알림', 'info', data.message || '채팅창이 실행되었습니다.');
      }
    } else {
      const data = await res.json().catch(() => ({}));
      showToast('채팅창 실행 실패', 'error', data.message || '서버에서 채팅창을 열지 못했습니다.');
    }
  } catch (e) {
    showToast('실행 오류', 'error', e.message);
  } finally {
    setToolWindowPending('header-btn-chat', false);
    void syncChatWindowBtnState();
  }
}

async function openCustomRemoteWebview() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('커스텀 리모컨 새 창')) return;
  if (!setToolWindowPending('btn-custom-remote-popout', true)) return;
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
      const data = await res.json().catch(() => ({}));
      showToast('리모컨 실행 실패', 'error', data.message || '서버에서 커스텀 리모컨 창을 열지 못했습니다.');
    }
  } catch (e) {
    showToast('실행 오류', 'error', e.message);
  } finally {
    setToolWindowPending('btn-custom-remote-popout', false);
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
    if (isRemoteAlertPaused == null || !window.remoteLive?.connected()) loadRemoteState();
    fetchNewsFeed(true);
  }, 10000);
}

function stopRemotePolling() {
  clearTimeout(missionDeadlineTimer);
  if (remotePollTimer) {
    clearInterval(remotePollTimer);
    remotePollTimer = null;
  }
}

let remoteAdTimelineState = null;

async function refreshRemoteAdTimeline() {
  const channel = userChannelId;
  if (!channel || typeof chzzkApi?.getAdTimeline !== 'function') return null;
  let timeline = null;
  try {
    const res = await chzzkApi.getAdTimeline(channel);
    if (res.ok) timeline = await res.json();
  } catch (_) { window.reportRemoteIssue?.('STATE_FAILED'); }
  if (channel !== userChannelId) return null;
  remoteAdTimelineState = timeline;
  return timeline;
}

function openRemotePanelData({ showNotice = true } = {}) {
  isRemoteAlertPaused = null;
  remoteCanSendCommands = false;
  syncPauseAlertButtonUI();
  applyRemoteVolumesUI({});
  loadRemoteState();
  refreshRemoteAdTimeline().then(() => {
    if (activeRemoteTab !== 'mission' && Array.isArray(cachedNewsFeeds) && cachedNewsFeeds.length > 0) {
      renderRemoteFeed(cachedNewsFeeds);
    }
  });
  switchRemoteTab(activeRemoteTab || 'all');
  startRemotePolling();
  if (showNotice) openRemoteNoticeModal();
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

function openRemoteVolumeDrawer() {
  loadRemoteState();
  document.getElementById('btn-remote-vol-open')?.setAttribute('aria-expanded', 'true');
  document.getElementById('remote-vol-backdrop')?.classList.add('open');
  document.getElementById('remote-vol-drawer')?.classList.add('open');
  window.feverRemote?.open();
}

function closeRemoteVolumeDrawer() {
  document.getElementById('btn-remote-vol-open')?.setAttribute('aria-expanded', 'false');
  document.getElementById('remote-vol-backdrop')?.classList.remove('open');
  document.getElementById('remote-vol-drawer')?.classList.remove('open');
  window.feverRemote?.close();
}

function syncPauseAlertButtonUI() {
  const iconEl = document.getElementById('icon-remote-pause');
  const textEl = document.getElementById('text-remote-pause');
  const btnEl = document.getElementById('btn-remote-pause-alert');
  const state = document.getElementById('remote-alert-state');
  const skip = document.getElementById('btn-remote-skip');
  const unknown = isRemoteAlertPaused == null;
  if (state) {
    state.textContent = unknown ? '알림 상태 미확인' : isRemoteAlertPaused ? '● 알림 정지 중' : '● 알림 켜짐';
    state.classList.toggle('paused', unknown || isRemoteAlertPaused);
  }
  if (skip) skip.disabled = pauseSaving || !remoteCanSendCommands || pendingSkips.has(userChannelId);
  if (btnEl) {
    btnEl.disabled = pauseSaving;
    btnEl.setAttribute('aria-pressed', String(isRemoteAlertPaused === true));
  }
  if (textEl) textEl.textContent = unknown ? '다시 확인' : isRemoteAlertPaused ? '알림 재개' : '알림 일시정지';
  iconEl?.setAttribute('d', unknown ? 'M3 5v6h6M3 11a9 9 0 1 1 1.7 6.3' : isRemoteAlertPaused
    ? 'M5 10a7 7 0 0 1 14 0c0 4 2 6 2 7H3c0-1 2-3 2-7ZM10 20a2.3 2.3 0 0 0 4 0M3 4l-1 2m19-2 1 2'
    : 'M3 3l18 18M5.5 8.5A11 11 0 0 0 5 12c0 3-2 4-2 5h14M9 4a7 7 0 0 1 10 6.5c0 1.5.2 2.4.6 3.3M10 20a2.3 2.3 0 0 0 4 0');
}

const remoteVolumeFields = {
  TTS: ['remote-tts-volume', 'remote-tts-vol-label', 'tts', '채팅 후원 TTS'],
  VIDEO: ['remote-video-volume', 'remote-video-vol-label', 'video', '영상 후원'],
  CHAT: ['remote-alert-chat-vol', 'remote-alert-chat-label', 'chatAlert', '채팅후원 알림음'],
  VIDEO_ALERT: ['remote-alert-video-vol', 'remote-alert-video-label', 'videoAlert', '영상후원 알림음'],
  MISSION: ['remote-alert-mission-vol', 'remote-alert-mission-label', 'missionAlert', '미션후원 알림음']
};

function applyRemoteVolumesUI(vols, videoDonationActive, enabled = {}) {
  for (const [type, [id, labelId, key]] of Object.entries(remoteVolumeFields)) {
    const slider = document.getElementById(id);
    const label = document.getElementById(labelId);
    const value = vols[key];
    const known = Number.isFinite(value) && value >= 0 && value <= 100;
    const active = type === 'VIDEO' ? videoDonationActive : enabled?.[key];
    const inactive = active !== true;
    if (slider) {
      slider.disabled = inactive || !known;
      slider.title = !known || active == null ? '볼륨 상태 미확인' : inactive ? '기능이 꺼져 있습니다.' : '';
    }
    if (remoteVolumeTimers[type] && !inactive) continue;
    if (known && slider) slider.value = value;
    if (label) label.textContent = known ? value + '%' : '—';
  }
  document.getElementById('remote-video-off-badge')?.classList.toggle('hidden', videoDonationActive !== false);
}

function resetRemoteControls() {
  window.feverRemote?.close();
  remoteStateSeq++;
  pauseSaving = false;
  isRemoteAlertPaused = null;
  remoteCanSendCommands = false;
  remoteAdTimelineState = null;
  Object.values(remoteVolumeTimers).forEach(clearTimeout);
  remoteVolumeTimers = {};
  clearTimeout(missionDeadlineTimer);
  recentReplays.clear();
  ignoredVideos.clear();
  syncPauseAlertButtonUI();
  applyRemoteVolumesUI({});
}

async function loadRemoteState() {
  const seq = ++remoteStateSeq;
  const channel = userChannelId;
  if (!channel) return;
  let data;
  try {
    const res = await chzzkApi.getRemoteState(channel);
    if (res.ok) data = await res.json();
  } catch (_) { window.reportRemoteIssue?.('STATE_FAILED'); }
  if (seq !== remoteStateSeq || channel !== userChannelId) return;
  if (!pauseSaving) {
    isRemoteAlertPaused = typeof data?.paused === 'boolean' ? data.paused : null;
    remoteCanSendCommands = data?.canSendCommands === true;
  }
  syncPauseAlertButtonUI();
  applyRemoteVolumesUI(data?.volumes || {}, data?.videoDonationActive, data?.enabled);
  if (activeRemoteTab !== 'mission' && cachedNewsFeeds.length) renderRemoteFeed(cachedNewsFeeds);
}

function sendVolumeCommandDebounced(targetType, volumeVal) {
  const [id, labelId, , label] = remoteVolumeFields[targetType];
  const slider = document.getElementById(id);
  const channel = userChannelId;
  if (!channel || slider?.disabled) return;
  const value = Number(volumeVal);
  const text = document.getElementById(labelId);
  if (text) text.textContent = value + '%';
  clearTimeout(remoteVolumeTimers[targetType]);
  const timer = remoteVolumeTimers[targetType] = setTimeout(async () => {
    const key = channel + ':' + targetType;
    const pending = pendingVolumeWrites.get(key);
    if (pending) await pending;
    if (channel !== userChannelId || remoteVolumeTimers[targetType] !== timer) return;
    let write;
    try {
      if (slider?.disabled) return;
      write = chzzkApi.setRemoteVolume(targetType, value, channel).catch(() => null);
      pendingVolumeWrites.set(key, write);
      const res = await write;
      if (channel !== userChannelId || remoteVolumeTimers[targetType] !== timer) return;
      if (!res?.ok) throw new Error('볼륨 설정을 저장하지 못했습니다.');
      showToast('볼륨 저장 완료', 'info', label + ': ' + value + '%');
    } catch (e) {
      if (channel === userChannelId && remoteVolumeTimers[targetType] === timer) {
        window.reportRemoteIssue?.('ACTION_FAILED');
        showToast('볼륨 변경 실패', 'error', '현재 볼륨을 다시 확인해 주세요.');
        loadRemoteState();
      }
    } finally {
      if (pendingVolumeWrites.get(key) === write) pendingVolumeWrites.delete(key);
      if (remoteVolumeTimers[targetType] === timer) delete remoteVolumeTimers[targetType];
    }
  }, 350);
}

async function postponeMidrollAd() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('중간 광고 미루기')) return;
  try {
    const channel = userChannelId;
    if (!channel || remoteAdTimelineState?.canPostpone !== true) return;
    const res = await chzzkApi.postponeAd(channel);
    if (channel !== userChannelId) return;
    if (res.ok) {
      const data = await res.json().catch(() => null);
      if (channel !== userChannelId) return;
      if (data?.timeline) {
        remoteAdTimelineState = data.timeline;
        if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
      } else {
        refreshRemoteAdTimeline().then(() => {
          if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
        });
      }
      showToast('중간 광고 미루기 요청 완료', 'success');
      fetchNewsFeed(true);
    } else {
      const err = await res.json().catch(() => ({}));
      refreshRemoteAdTimeline().then(() => {
        if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
      });
      showToast('광고 미루기 실패', 'error', err.message || '중간 광고를 미룰 수 없습니다.');
    }
  } catch (e) {
    window.reportRemoteIssue?.('ACTION_FAILED');
    showToast('광고 미루기 오류', 'error', '광고 일정을 다시 확인해 주세요.');
  }
}

async function skipTTS() {
  if (pauseSaving || !remoteCanSendCommands) return window.reportRemoteIssue?.('CONTROL_BLOCKED');
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('TTS 넘기기')) return;
  const channel = userChannelId;
  if (!channel || pendingSkips.has(channel)) return;
  pendingSkips.add(channel);
  syncPauseAlertButtonUI();
  try {
    const res = await chzzkApi.sendRemoteCommand('SKIP', '', null, channel);
    if (channel !== userChannelId) return;
    if (res.ok) {
      showToast('TTS 넘기기 요청', 'success');
    } else {
      const err = await res.json().catch(() => ({}));
      if (channel !== userChannelId) return;
      showToast('TTS 넘기기 실패', 'error', err.message || '네이버 스튜디오 명령 전달 실패');
    }
  } catch (e) {
    if (channel !== userChannelId) return;
    window.reportRemoteIssue?.('ACTION_FAILED');
    showToast('TTS 넘기기 실패', 'error', '리모컨에 연결할 수 없습니다.');
  } finally {
    pendingSkips.delete(channel);
    if (channel === userChannelId) syncPauseAlertButtonUI();
  }
}

async function togglePauseAlert() {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('알림 일시정지/재개')) return;
  if (pauseSaving) return;
  if (isRemoteAlertPaused == null) return loadRemoteState();
  const channel = userChannelId;
  const nextPaused = !isRemoteAlertPaused;
  pauseSaving = true;
  syncPauseAlertButtonUI();
  try {
    const res = await chzzkApi.setRemotePause(nextPaused, channel);
    if (channel !== userChannelId) return;
    if (res.ok) {
      const data = await res.json();
      if (channel !== userChannelId) return;
      remoteStateSeq++;
      isRemoteAlertPaused = typeof data?.paused === 'boolean' ? data.paused : null;
      remoteCanSendCommands = data?.canSendCommands === true;
      showToast(nextPaused ? '알림 일시정지' : '알림 재개', 'info');
    } else {
      const err = await res.json().catch(() => ({}));
      showToast('알림 제어 실패', 'error', err.message || '알림 상태를 확인해 주세요.');
      loadRemoteState();
    }
  } catch (e) {
    if (channel === userChannelId) {
      window.reportRemoteIssue?.('ACTION_FAILED');
      showToast('알림 제어 실패', 'error', '알림 상태를 다시 확인해 주세요.');
      loadRemoteState();
    }
  } finally {
    if (channel === userChannelId) {
      pauseSaving = false;
      syncPauseAlertButtonUI();
      if (activeRemoteTab !== 'mission' && cachedNewsFeeds.length) renderRemoteFeed(cachedNewsFeeds);
    }
  }
}

async function sendFeedCommand(item, cmd) {
  if (pauseSaving || !remoteCanSendCommands) return window.reportRemoteIssue?.('CONTROL_BLOCKED');
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('리모컨')) return;
  const channel = userChannelId;
  const replay = cmd.endsWith('_TTS_REPLAY');
  const key = String(item.newsFeedNo ?? item.donationId);
  if (replay && recentReplays.has(key)) return;
  if (replay) recentReplays.add(key);
  try {
    const res = await chzzkApi.sendRemoteCommand(cmd, String(item.donationId || ''), item.newsFeedNo ?? null, channel);
    if (channel !== userChannelId) return;
    if (!res.ok) throw new Error((await res.json().catch(() => ({}))).message || '명령을 처리할 수 없습니다.');
    if (replay) {
      recentReplays.delete(key);
    } else {
      if (cmd === 'IGNORE') {
        ignoredVideos.add(key);
        if (ignoredVideos.size > 100) ignoredVideos.delete(ignoredVideos.values().next().value);
      }
      item.isPlaying = cmd === 'PLAY';
      item.isPlayed = true;
      fetchNewsFeed(true, true);
    }
    const labels = { PLAY: '영상 재생 요청', STOP: '영상 중지 요청', IGNORE: '영상 숨김 요청' };
    showToast(labels[cmd] || 'TTS 다시 듣기 요청', 'success');
  } catch (e) {
    if (channel !== userChannelId) return;
    if (replay) recentReplays.delete(key);
    window.reportRemoteIssue?.('ACTION_FAILED');
    showToast('리모컨 명령 실패', 'error', e.message || '공식 리모컨에서 처리 상태를 확인해 주세요.');
  }
  if (activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
}

function updateRemoteFilterSummary() {
  const el = document.getElementById('remote-filter-summary');
  if (!el) return;
  const count = REMOTE_FILTER_KEYS.filter(key => Boolean(remoteFilterChips[key])).length;
  el.textContent = `표시 중 ${count} / ${REMOTE_FILTER_KEYS.length}`;
}

function setRemoteFilterChip(key, enabled) {
  if (!(key in remoteFilterChips)) return;
  remoteFilterChips[key] = Boolean(enabled);
  updateRemoteFilterSummary();
}

function applyRemoteFilterChips(enabledMap) {
  REMOTE_FILTER_KEYS.forEach(key => {
    const enabled = (enabledMap && typeof enabledMap[key] === 'boolean') ? enabledMap[key] : true;
    remoteFilterChips[key] = enabled;
  });
  updateRemoteFilterSummary();
}

function applyRemoteFilterColors(colorsMap) {
  const next = {};
  if (colorsMap && typeof colorsMap === 'object') {
    REMOTE_FILTER_KEYS.forEach(k => {
      const hex = colorsMap[k];
      if (typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex)) {
        next[k] = hex.toUpperCase();
      }
    });
  }
  customFilterColors = next;
  applyRemoteFilterColorsToFeedCards();
}

function getFeedCategoryKey(fType) {
  const upper = String(fType || '').toUpperCase();
  if (upper === 'LIVE_AD' || upper === 'MIDROLL_AD' || upper.includes('AD')) return 'AD';
  if (upper === 'FOLLOW' || upper === 'FOLLOW_CHANNEL') return 'FOLLOW';
  if (upper === 'STREAMER_SHOP_PURCHASE') return 'SHOP';
  if (upper === 'GIFT' || upper === 'SUBSCRIPTION' || upper.startsWith('SUBSCRIPTION_')) return 'SUB';
  return 'DONATION';
}

function applyRemoteFilterColorsToFeedCards() {
  const cards = document.querySelectorAll('#remote-feed-list .remote-feed-card');
  cards.forEach(card => {
    const cat = card.dataset.feedCat;
    const hex = customFilterColors[cat];
    if (hex) card.style.setProperty('--msg-edge', hex.toUpperCase());
    else card.style.removeProperty('--msg-edge');
  });
}

function draftFilterColor(key) {
  return (remoteFilterDraft?.colors && remoteFilterDraft.colors[key]) || REMOTE_FILTER_DEFAULTS[key];
}

function buildRemoteFilterPreviewCard(key, colorHex) {
  const sample = REMOTE_FILTER_SAMPLES[key];
  const card = domEl('div', {
    className: 'remote-feed-card remote-filter-preview-card',
    dataset: { feedCat: key }
  },
    domEl('div', { className: 'remote-filter-preview-head' },
      domEl('strong', { text: sample.title }),
      domEl('time', { text: sample.time })
    ),
    domEl('p', { text: sample.body })
  );
  card.style.setProperty('--msg-edge', colorHex);
  return card;
}

function renderRemoteFilterEditor() {
  if (!remoteFilterDraft) return;
  const { enabled, selectedKey, saving, hasHexError } = remoteFilterDraft;
  const activeCount = REMOTE_FILTER_KEYS.filter(key => Boolean(enabled[key])).length;

  const countEl = document.getElementById('remote-filter-draft-count');
  if (countEl) countEl.textContent = `표시할 알림 ${activeCount} / ${REMOTE_FILTER_KEYS.length}`;

  const toggleAllBtn = document.getElementById('btn-remote-filter-toggle-all');
  if (toggleAllBtn) {
    toggleAllBtn.textContent = activeCount > 0 ? '전체 끄기' : '전체 켜기';
    toggleAllBtn.disabled = saving;
  }

  const rowsEl = document.getElementById('remote-filter-editor-rows');
  if (rowsEl) {
    rowsEl.replaceChildren(...REMOTE_FILTER_KEYS.map(key => {
      const label = REMOTE_FILTER_LABELS[key];
      const isSelected = key === selectedKey;
      const isOn = Boolean(enabled[key]);
      const dot = domEl('i', { className: 'remote-filter-dot', attrs: { 'aria-hidden': 'true' } });
      dot.style.setProperty('--c', draftFilterColor(key));
      const pickBtn = domEl('button', {
        type: 'button',
        className: 'remote-filter-entry-pick',
        attrs: { 'aria-pressed': String(isSelected), 'aria-label': `${label} 색상 편집` },
        on: { click: () => selectRemoteFilterDraft(key) }
      }, dot, domEl('span', { text: label }));
      pickBtn.disabled = saving;
      const switchBtn = domEl('button', {
        type: 'button',
        className: 'remote-filter-switch',
        attrs: { role: 'switch', 'aria-checked': String(isOn), 'aria-label': `${label} 표시` },
        on: { click: () => toggleRemoteFilterDraft(key) }
      });
      switchBtn.disabled = saving;
      return domEl('div', { className: `remote-filter-entry${isSelected ? ' is-selected' : ''}` }, pickBtn, switchBtn);
    }));
  }

  const currentHex = draftFilterColor(selectedKey);
  const headingEl = document.getElementById('remote-filter-color-heading');
  if (headingEl) headingEl.textContent = `${REMOTE_FILTER_LABELS[selectedKey]} 색상`;

  const hexInput = document.getElementById('remote-filter-hex-input');
  if (hexInput) {
    if (!hasHexError) hexInput.value = currentHex;
    hexInput.disabled = saving;
  }

  const picker = document.getElementById('remote-filter-color-picker');
  if (picker) {
    picker.value = currentHex;
    picker.disabled = saving;
  }

  const swatchesEl = document.getElementById('remote-filter-swatches');
  if (swatchesEl) {
    swatchesEl.replaceChildren(...REMOTE_FILTER_SWATCHES.map(([name, hex]) => {
      const btn = domEl('button', {
        type: 'button',
        className: 'remote-filter-swatch',
        attrs: {
          title: `${name} ${hex}`,
          'aria-label': `${name} ${hex}`,
          'aria-pressed': String(currentHex === hex)
        },
        on: { click: () => setRemoteFilterDraftColor(hex) }
      });
      btn.style.setProperty('--c', hex);
      btn.disabled = saving;
      return btn;
    }));
  }

  const hexErrEl = document.getElementById('remote-filter-hex-error');
  if (hexErrEl) {
    hexErrEl.hidden = !hasHexError;
    hexErrEl.textContent = hasHexError ? '6자리 색상 코드를 입력하세요.' : '';
  }

  const previewEl = document.getElementById('remote-filter-preview');
  if (previewEl) {
    previewEl.replaceChildren(buildRemoteFilterPreviewCard(selectedKey, currentHex));
  }

  const saveErrEl = document.getElementById('remote-filter-save-error');
  if (saveErrEl) {
    saveErrEl.hidden = !remoteFilterDraft.saveError;
    saveErrEl.textContent = remoteFilterDraft.saveError || '';
  }

  for (const id of ['btn-remote-filter-reset-one', 'btn-remote-filter-reset-all', 'btn-remote-filter-cancel', 'btn-remote-filter-close']) {
    const btn = document.getElementById(id);
    if (btn) btn.disabled = saving;
  }
  const applyBtn = document.getElementById('btn-remote-filter-apply');
  if (applyBtn) {
    applyBtn.disabled = saving || hasHexError;
    applyBtn.textContent = saving ? '저장 중…' : '적용';
  }
}

function openRemoteFilterEditor(triggerBtn = null, initialKey = 'DONATION') {
  const dialog = document.getElementById('remote-filter-editor');
  if (!dialog) return;
  const key = REMOTE_FILTER_KEYS.includes(initialKey) ? initialKey : 'DONATION';
  remoteFilterDraft = {
    enabled: Object.fromEntries(REMOTE_FILTER_KEYS.map(k => [k, Boolean(remoteFilterChips[k])])),
    colors: { ...customFilterColors },
    selectedKey: key,
    trigger: triggerBtn || document.getElementById('btn-remote-filter-edit'),
    saving: false,
    hasHexError: false,
    saveError: ''
  };
  renderRemoteFilterEditor();
  if (!dialog.open) {
    if (typeof dialog.showModal === 'function') dialog.showModal();
    else dialog.open = true;
  }
}

function closeRemoteFilterEditor(restoreFocus = true) {
  const dialog = document.getElementById('remote-filter-editor');
  const trigger = remoteFilterDraft?.trigger || document.getElementById('btn-remote-filter-edit');
  if (remoteFilterDraft?.saving) return;
  remoteFilterDraft = null;
  if (dialog?.open) {
    if (typeof dialog.close === 'function') dialog.close();
    else dialog.open = false;
  }
  if (restoreFocus) {
    trigger?.focus?.({ preventScroll: true });
  }
}

function selectRemoteFilterDraft(key) {
  if (!remoteFilterDraft || remoteFilterDraft.saving || !REMOTE_FILTER_KEYS.includes(key)) return;
  remoteFilterDraft.selectedKey = key;
  remoteFilterDraft.hasHexError = false;
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();
}

function toggleRemoteFilterDraft(key) {
  if (!remoteFilterDraft || remoteFilterDraft.saving || !REMOTE_FILTER_KEYS.includes(key)) return;
  remoteFilterDraft.enabled[key] = !remoteFilterDraft.enabled[key];
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();
}

function toggleAllRemoteFilterDraft() {
  if (!remoteFilterDraft || remoteFilterDraft.saving) return;
  const anyOn = REMOTE_FILTER_KEYS.some(k => Boolean(remoteFilterDraft.enabled[k]));
  REMOTE_FILTER_KEYS.forEach(k => { remoteFilterDraft.enabled[k] = !anyOn; });
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();
}

function setRemoteFilterDraftColor(hex) {
  if (!remoteFilterDraft || remoteFilterDraft.saving) return;
  if (typeof hex !== 'string' || !/^#[0-9a-fA-F]{6}$/.test(hex)) return;
  remoteFilterDraft.colors[remoteFilterDraft.selectedKey] = hex.toUpperCase();
  remoteFilterDraft.hasHexError = false;
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();
}

function onRemoteFilterHexInput(raw) {
  if (!remoteFilterDraft || remoteFilterDraft.saving) return;
  const val = String(raw || '').trim().replace(/^#/, '');
  if (/^[0-9a-fA-F]{6}$/.test(val)) {
    remoteFilterDraft.colors[remoteFilterDraft.selectedKey] = `#${val.toUpperCase()}`;
    remoteFilterDraft.hasHexError = false;
    remoteFilterDraft.saveError = '';
    renderRemoteFilterEditor();
    return;
  }
  remoteFilterDraft.hasHexError = true;
  const hexErrEl = document.getElementById('remote-filter-hex-error');
  if (hexErrEl) {
    hexErrEl.hidden = false;
    hexErrEl.textContent = '6자리 색상 코드를 입력하세요.';
  }
  const applyBtn = document.getElementById('btn-remote-filter-apply');
  if (applyBtn) applyBtn.disabled = true;
}

function resetRemoteFilterDraftColor(resetAll) {
  if (!remoteFilterDraft || remoteFilterDraft.saving) return;
  if (resetAll) {
    remoteFilterDraft.colors = {};
  } else {
    delete remoteFilterDraft.colors[remoteFilterDraft.selectedKey];
  }
  remoteFilterDraft.hasHexError = false;
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();
}

async function saveRemoteFilterSettings(payload, successMessage = '') {
  try {
    if (typeof apiFetch !== 'function') throw new Error('설정을 저장할 수 없습니다.');
    const res = await apiFetch('/app-settings', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
      skipSessionCheck: IS_STANDALONE_REMOTE_VIEW
    });
    const data = await res.json().catch(() => null);
    if (!res.ok || data?.code !== 200) {
      const message = data?.message || '설정을 저장하지 못했습니다. 잠시 후 다시 시도해 주세요.';
      showToast('설정 저장 실패', 'error', message);
      return { ok: false, message };
    }
    if (successMessage) showToast('설정 저장 완료', 'success', successMessage);
    return { ok: true, message: '' };
  } catch (_) {
    const message = '설정을 저장하지 못했습니다. 연결 상태를 확인한 뒤 다시 시도해 주세요.';
    showToast('설정 저장 실패', 'error', message);
    return { ok: false, message };
  }
}

async function applyRemoteFilterEditor() {
  if (!remoteFilterDraft || remoteFilterDraft.saving || remoteFilterDraft.hasHexError) return;
  const nextEnabled = Object.fromEntries(REMOTE_FILTER_KEYS.map(k => [k, Boolean(remoteFilterDraft.enabled[k])]));
  const nextColors = {};
  REMOTE_FILTER_KEYS.forEach(k => {
    const hex = remoteFilterDraft.colors[k];
    if (typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex)) {
      nextColors[k] = hex.toUpperCase();
    }
  });
  remoteFilterDraft.saving = true;
  remoteFilterDraft.saveError = '';
  renderRemoteFilterEditor();

  const result = await saveRemoteFilterSettings({
    remote_filter_enabled: nextEnabled,
    remote_filter_colors: nextColors
  });
  if (!remoteFilterDraft) return;
  remoteFilterDraft.saving = false;
  if (!result.ok) {
    remoteFilterDraft.saveError = result.message;
    renderRemoteFilterEditor();
    return;
  }
  const filtersChanged = REMOTE_FILTER_KEYS.some(k => Boolean(remoteFilterChips[k]) !== nextEnabled[k]);
  applyRemoteFilterChips(nextEnabled);
  applyRemoteFilterColors(nextColors);
  closeRemoteFilterEditor(true);
  if (filtersChanged) fetchNewsFeed();
}

async function restoreAllRemoteFilters() {
  const allOn = Object.fromEntries(REMOTE_FILTER_KEYS.map(k => [k, true]));
  const result = await saveRemoteFilterSettings({ remote_filter_enabled: allOn }, '모든 필터를 다시 켰습니다.');
  if (!result.ok) return;
  applyRemoteFilterChips(allOn);
  fetchNewsFeed();
}

function switchRemoteTab(tab) {
  if (activeRemoteTab !== tab) {
    clearTimeout(missionDeadlineTimer);
    cachedNewsFeeds = [];
    window.remoteLive?.resetHistory?.();
    document.getElementById('remote-feed-list')?.replaceChildren();
    missionLoadState = '';
  }
  activeRemoteTab = tab;
  if (tab !== 'all') closeRemoteFilterEditor(false);
  ['all', 'video', 'mission', 'party'].forEach(t => {
    const btn = document.getElementById(`remote-tab-btn-${t}`);
    btn?.classList.toggle('active', t === tab);
    btn?.setAttribute('aria-pressed', String(t === tab));
  });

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
  if (parts.length) parts.push('PARTY', 'LOG_POWER_PREDICTION', 'FEVERTIME');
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
    ex.missionDonation?.amount ??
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
    ex.subscriptionText ||
    ex.missionDonation?.missionText ||
    ex.missionText ||
    ex.message ||
    ''
  );
}

let isFetchingNewsFeed = false;
let newsFeedReqSeq = 0;
async function fetchNewsFeed(silent = false, fresh = false) {
  if (!userChannelId || (silent && isFetchingNewsFeed && !fresh)) return;
  const seq = ++newsFeedReqSeq;
  const channelAtRequest = userChannelId;
  const tabAtRequest = activeRemoteTab;
  const typeFilters = getActiveTypeFiltersForTab();
  if (tabAtRequest === 'all' && !typeFilters) {
    cachedNewsFeeds = [];
    window.remoteLive?.resetHistory?.();
    isFetchingNewsFeed = false;
    remoteEmpty('모든 필터가 꺼져 있습니다.', '전체 켜기', () => {
      void restoreAllRemoteFilters();
    });
    return;
  }
  const missionStatus = state => {
    if (tabAtRequest !== 'mission' || cachedNewsFeeds.length || activeRemoteTab !== tabAtRequest) return;
    missionLoadState = state;
    renderMissionList([]);
  };
  if (!silent) missionStatus('loading');
  isFetchingNewsFeed = true;
  try {
    const res = await chzzkApi.getRemoteFeeds(typeFilters, 20, channelAtRequest, fresh ? '' : window.remoteLive?.viewToken);
    if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
    if (res.ok) {
      const data = await res.json();
      if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
      if (activeRemoteTab !== tabAtRequest) return;
      if (!Array.isArray(data?.feeds)) throw new Error('피드 응답 형식 오류');
      applyRemoteHistory(typeFilters, data, true);
    } else if (!silent) {
      const err = await res.json().catch(() => ({}));
      if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
      if (activeRemoteTab !== 'mission' && !cachedNewsFeeds.length) remoteEmpty('내역을 불러오지 못했습니다.', '다시 시도', () => fetchNewsFeed());
      missionStatus('failed');
      showToast('피드 조회 실패', 'error', err.message || '피드 데이터를 불러오지 못했습니다.');
    }
  } catch (e) {
    if (seq !== newsFeedReqSeq || userChannelId !== channelAtRequest) return;
    window.reportRemoteIssue?.('FEED_FAILED');
    if (!silent && activeRemoteTab !== 'mission' && !cachedNewsFeeds.length) remoteEmpty('내역을 불러오지 못했습니다.', '다시 시도', () => fetchNewsFeed());
    if (!silent) missionStatus('failed');
    if (!silent) showToast('피드 통신 오류', 'error', '리모컨 내역을 불러오지 못했습니다.');
  } finally {
    if (seq === newsFeedReqSeq) {
      isFetchingNewsFeed = false;
    }
  }
}

let remoteHistoryNeedsPaint = false;
function renderCurrentRemoteHistory() {
  if (activeRemoteTab === 'mission') {
    renderMissionList(cachedNewsFeeds);
    window.remoteLive?.markCards();
  } else renderRemoteFeed(cachedNewsFeeds);
}

function applyRemoteHistory(typeFilters, data, recheckAds = false) {
  if (typeFilters !== getActiveTypeFiltersForTab() || !Array.isArray(data?.feeds)) return;
  const channel = userChannelId;
  if (Number.isSafeInteger(data.generation) && window.remoteLive && !window.remoteLive.observeGeneration(data.generation)) return;
  const adRows = rows => rows.filter(item => item?.newsFeedType?.includes('AD'));
  const lastAds = JSON.stringify(adRows(cachedNewsFeeds));
  const apply = !window.remoteLive || window.remoteLive.acceptHistory(typeFilters, data);
  if (apply && activeRemoteTab === 'mission') missionLoadState = '';
  if (apply) cachedNewsFeeds = window.remoteLive ? window.remoteLive.merge(data.feeds) : data.feeds;
  if (document.hidden) {
    if (apply) remoteHistoryNeedsPaint = true;
    return;
  }
  if (apply) {
    remoteHistoryNeedsPaint = false;
    renderCurrentRemoteHistory();
  }
  const ads = adRows(cachedNewsFeeds);
  if (ads.length && (recheckAds || (apply && (!remoteAdTimelineState || JSON.stringify(ads) !== lastAds)))) {
    refreshRemoteAdTimeline().then(() => {
      if (channel === userChannelId && typeFilters === getActiveTypeFiltersForTab() &&
          !document.hidden && activeRemoteTab !== 'mission') renderRemoteFeed(cachedNewsFeeds);
    });
  }
}

document.addEventListener('visibilitychange', () => {
  if (document.hidden || !document.getElementById('remote-panel')?.classList.contains('open')) return;
  if (remoteHistoryNeedsPaint) {
    remoteHistoryNeedsPaint = false;
    renderCurrentRemoteHistory();
  }
  loadRemoteState();
  fetchNewsFeed(true);
});

const remoteFeedCardState = new WeakMap();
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
    SUBSCRIPTION_ALERT: { icon: '⭐', label: '구독 알림', color: 'text-cyan-400' },
    SUBSCRIPTION_COMPLETION: { icon: '⭐', label: '구독', color: 'text-cyan-400' },
    GIFT: { icon: '🎁', label: '구독선물', color: 'text-cyan-400' },
    SUBSCRIPTION_GIFT: { icon: '🎁', label: '구독선물', color: 'text-cyan-400' },
    FOLLOW: { icon: '❤️', label: '팔로우', color: 'text-rose-400' },
    FOLLOW_CHANNEL: { icon: '❤️', label: '팔로우', color: 'text-rose-400' },
    STREAMER_SHOP_PURCHASE: { icon: '🛍️', label: '상품구매', color: 'text-emerald-300' }
  };

  const actionLayout = 'hover:border-[#1E2738] transition-colors text-xs space-y-1.5';
  const oldCards = new Map([...container.children].map(card => [card.dataset.feedKey, card]));
  const cards = list.map(item => {
    const ex = parseExtraJson(item);
    const fType = item.newsFeedType || '';
    const feedCat = getFeedCategoryKey(fType);
    const feedKey = window.remoteLive?.key(item);
    const itemTime = item.createdDate || item.createTime || item.donationTime || ex.createdDate;
    const timeStr = formatTimeAgo(itemTime);
    const actionId = String(item.newsFeedNo ?? item.donationId);
    const signature = JSON.stringify([item, timeStr, activeRemoteTab, pauseSaving, remoteCanSendCommands,
      recentReplays.has(actionId), ignoredVideos.has(actionId),
      fType.includes('AD') ? remoteAdTimelineState : null]);
    const old = oldCards.get(feedKey);
    oldCards.delete(feedKey);
    if (old && remoteFeedCardState.get(old) === signature) return old;
    const card = (padding, layout, ...children) => {
      const node = domEl('div', {
        className: `remote-feed-card ${padding} rounded-lg bg-[#090D13] border border-[#1A2333] ${layout}`,
        dataset: { feedCat, feedKey }
      }, ...children);
      remoteFeedCardState.set(node, signature);
      return node;
    };
    const command = cmd => sendFeedCommand(cachedNewsFeeds.find(row => window.remoteLive?.key(row) === feedKey) || item, cmd);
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
    const prediction = {
      PREDICTION_STARTED: '승부예측 시작', PREDICTION_EXPIRED: '승부예측 종료',
      PREDICTION_RESULT_SELECTION_REMINDER: '승부예측 결과 선택', PREDICTION_CANCEL: '승부예측 취소',
      PREDICTION_RESULT_SELECTED: '승부예측 결과 발표'
    }[fType];
    const bodyText = partyLabel || (prediction ? [prediction, ex.predictionTitle].filter(Boolean).join(' · ') : extractFeedText(item, ex));

    if (fType === 'LIVE_AD' || fType === 'MIDROLL_AD' || fType.includes('AD')) {
      const adTitle = bodyText || '5분 뒤 중간 광고가 시작됩니다.';
      const tl = remoteAdTimelineState;
      const maxCnt = (tl && tl.maxPostponeCount) ? tl.maxPostponeCount : 2;
      const remCnt = (tl && typeof tl.remainedPostponeCount === 'number') ? tl.remainedPostponeCount : null;
      const blocked = tl ? (tl.postponeBlockedReason || '') : '';
      const canPostpone = tl?.canPostpone === true;
      let statusText = '광고 일정 미확인';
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
      return card('p-2.5', actionLayout,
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
            text: '광고 미루기',
            on: canPostpone ? { click: () => postponeMidrollAd() } : {}
          })
        )
      );
    }

    const feverLabel = {FEVERTIME_ACTIVATED:'피버 타임 발동',FEVERTIME_NEW_RECORD:'피버 타임 최고 기록 갱신',FEVERTIME_ENDED:'피버 타임 종료'}[fType];
    if (feverLabel) {
      const metrics=[];
      for(const [key,label,unit] of [['currentLevel','레벨',''],['participantCount','참여','명'],['donationCheeseAmount','후원',' 치즈'],['newSubscriptionCount','신규 구독','']]){
        const value=item[key]??ex[key];if(typeof value==='number'&&Number.isFinite(value)&&value>=0)metrics.push(label+' '+value.toLocaleString()+unit);
      }
      const filled=item.nextLevelFilledPoints??ex.nextLevelFilledPoints,target=item.nextLevelTargetPoints??ex.nextLevelTargetPoints;
      if(typeof filled==='number'&&Number.isFinite(filled)&&filled>=0&&typeof target==='number'&&Number.isFinite(target)&&target>0)metrics.push('다음 레벨 '+filled.toLocaleString()+' / '+target.toLocaleString());
      const leader=item.leader?.nickname??ex.leader?.nickname;
      if(typeof leader==='string'&&leader.trim())metrics.push('리더 '+leader);
      return card('p-2','text-xs space-y-1',
        domEl('div',{className:'flex items-center justify-between gap-2'},domEl('strong',{className:'msg-tag-accent font-bold',text:feverLabel}),
          timeStr?domEl('span',{className:'text-[10px] text-slate-400 flex-shrink-0',text:timeStr}):null),
        metrics.length?domEl('div',{className:'text-[11px] text-slate-300 break-words',text:metrics.join(' · ')}):null
      );
    }

    if (fType === 'FOLLOW' || fType === 'FOLLOW_CHANNEL') {
      return card('p-2', 'text-xs flex items-center justify-between gap-2',
        domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
          domEl('span', { text: '❤️' }),
          domEl('span', { className: 'msg-tag-accent font-bold text-slate-200 truncate max-w-[140px]', text: nickname }),
          domEl('span', { className: 'text-slate-300 text-[11px] truncate', text: '님이 팔로우했습니다.' })
        ),
        timeStr ? domEl('span', { className: 'text-[10px] text-slate-400 font-medium flex-shrink-0', text: timeStr }) : null
      );
    }

    if (fType === 'STREAMER_SHOP_PURCHASE') {
      return card('p-2', 'text-xs space-y-1',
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
    const hasId = Boolean(item.donationId) || item.newsFeedNo != null;
    const isVideo = fType === 'DONATION_VIDEO_CURRENCY' && hasId;
    const isSub = fType === 'SUBSCRIPTION_ALERT';
    const isChatTTS = hasId && (fType === 'DONATION_CHAT_CURRENCY' || isSub);
    const blocked = pauseSaving || !remoteCanSendCommands;
    const actionKey = String(item.newsFeedNo ?? item.donationId);
    const replayBlocked = recentReplays.has(actionKey);
    return card('p-2', actionLayout,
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
      isChatTTS ? domEl('div', { className: 'remote-feed-body-row' },
        bodyText ? domEl('div', { className: 'remote-feed-body text-[11px] text-slate-300 break-words leading-snug bg-[#05080C]/70 p-1.5 rounded', text: bodyText }) : null,
        domEl('button', {
          type: 'button',
          className: 'px-2 py-0.5 rounded bg-[#161F2E] hover:bg-[#5C3BFF]/25 text-slate-200 hover:text-white border border-[#243044] text-[10px] font-medium cursor-pointer transition-all flex-shrink-0',
          text: '다시 듣기', disabled: blocked || replayBlocked,
          on: { click: () => command(isSub ? 'SUBSCRIPTION_TTS_REPLAY' : 'DONATION_TTS_REPLAY') }
        })
      ) : (bodyText ? domEl('div', { className: 'text-[11px] text-slate-300 break-words leading-snug bg-[#05080C]/70 p-1.5 rounded', text: bodyText }) : null),
      isVideo ? domEl('div', { className: 'flex justify-end gap-1.5' },
        domEl('button', {
          type: 'button', disabled: blocked,
          className: 'px-2 py-0.5 rounded bg-[#161F2E] hover:bg-[#00FFA3]/20 text-[#00FFA3] border border-[#00FFA3]/40 text-[10px] font-bold cursor-pointer transition-all',
          text: item.isPlaying ? '중지' : '방송 재생',
          on: { click: () => command(item.isPlaying ? 'STOP' : 'PLAY') }
        }),
        ex.isAutoPlayVideo === false ? domEl('button', {
          type: 'button', disabled: blocked || !!(item.isPlaying || item.isPlayed) || ignoredVideos.has(actionKey),
          className: 'px-2 py-0.5 rounded bg-[#121721] hover:bg-[#1E2738] text-slate-300 border border-[#1E2738] text-[10px] cursor-pointer transition-all',
          text: '노출 안 함',
          on: { click: () => command('IGNORE') }
        }) : null
      ) : null
    );
  });
  const keep = new Set(cards);
  for (const child of [...container.children]) if (!keep.has(child)) child.remove();
  cards.forEach((card, index) => {
    if (container.children[index] !== card) container.insertBefore(card, container.children[index] || null);
  });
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

function missionButtons(entry) {
  const state = entry.item.dockMissionActions;
  if (!entry.missionId || !state) return [];
  const actions = state.deadlineMs > 0 && Date.now() >= state.deadlineMs
    ? state.afterDeadline : state.actions;
  return Array.isArray(actions) ? actions : [];
}

const missionLabels = { approve:'수락', reject:'거절', succeed:'성공 판정', fail:'실패 판정' };

function renderMissionList(items) {
  const activeContainer = document.getElementById('remote-mission-active-list');
  const completedContainer = document.getElementById('remote-mission-completed-list');
  const activeCountBadge = document.getElementById('remote-mission-active-count');
  const completedCountBadge = document.getElementById('remote-mission-completed-count');
  if (!activeContainer || !completedContainer) return;

  if (!items?.length && missionLoadState) {
    const failed = missionLoadState === 'failed';
    const box = domEl('div', { className: 'remote-empty', text: failed ? '미션을 불러오지 못했습니다.' : '미션을 불러오는 중입니다.' });
    if (failed) box.append(domEl('button', { type: 'button', text: '다시 시도', on: { click: () => fetchNewsFeed() } }));
    activeContainer.replaceChildren(box);
    completedContainer.replaceChildren();
    if (activeCountBadge) activeCountBadge.textContent = '—';
    if (completedCountBadge) completedCountBadge.textContent = '—';
    return;
  }

  const missionItems = (items || [])
    .filter(i => i.newsFeedType?.includes('MISSION'))
    .map(item => {
      const ex = parseExtraJson(item);
      const md = item.missionDonation || ex.missionDonation || {};
      const missionId = md.missionDonationId;
      const payAmount = extractFeedAmount(item, ex);
      const missionText = md.missionText || extractFeedText(item, ex) || '미션 내용 없음';
      const rawStatus = String(md.status || '').toUpperCase();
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

  for (const entry of missionItems) {
    if (entry.rawStatus === 'COMPLETED' || entry.rawStatus === 'REJECTED') completedList.push(entry);
    else activeList.push(entry);
  }

  clearTimeout(missionDeadlineTimer);
  const now = Date.now();
  let next = Infinity;
  for (const { item } of activeList) {
    const deadline = item.dockMissionActions?.deadlineMs;
    if (deadline > now) next = Math.min(next, deadline);
  }
  if (next - now < 2147483647 && activeRemoteTab === 'mission') {
    missionDeadlineTimer = setTimeout(() => {
      if (activeRemoteTab === 'mission' && document.getElementById('remote-panel')?.classList.contains('open')) renderMissionList(cachedNewsFeeds);
    }, next - now);
  }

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
      const actions = missionButtons(entry);
      const status = entry.item.newsFeedType.includes('PARTICIPATION') ? '미션 참여' :
        entry.rawStatus === 'PENDING' ? (actions.length ? '수락 대기' : '수락 불가') :
        entry.rawStatus === 'EXPIRED' ? '기한 만료' :
        entry.rawStatus === 'APPROVED' ? '진행 중' : '상태 미확인';
      const nickname = entry.item.anonymous ? '익명의 후원자' : entry.item.user?.nickname || '후원자';
      const amount = entry.payAmount > 0 ? `${entry.payAmount.toLocaleString()} 치즈` : '';
      return domEl('div', { dataset: { feedKey: window.remoteLive?.key(entry.item) }, className: 'p-2 rounded-lg bg-[#090D13] border border-[#1A2333] space-y-1.5 text-xs' },
        domEl('div', { className: 'flex items-center justify-between gap-2' },
          domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
            domEl('span', { text: status }),
            domEl('span', { className: 'font-bold text-slate-200 truncate', text: nickname })
          ),
          domEl('span', { className: 'font-mono text-[#00FFA3] font-bold text-[11px] flex-shrink-0', text: amount })
        ),
        domEl('div', {
          className: 'text-[11px] text-slate-300 bg-[#05080C] p-2 rounded border border-[#1E2738]/50 break-words leading-normal',
          text: entry.missionText || ''
        }),
        actions.length ? domEl('div', { className: 'grid grid-cols-2 gap-1.5 pt-0.5' },
          ...actions.map(action => domEl('button', {
            type: 'button', disabled: pendingMissions.has(entry.missionId),
            className: action === 'approve' || action === 'succeed'
              ? 'py-1 rounded bg-emerald-950/80 hover:bg-emerald-900 border border-emerald-700/60 text-[#00FFA3] font-bold text-[10.5px] cursor-pointer transition-colors'
              : 'py-1 rounded bg-rose-950/80 hover:bg-rose-900 border border-rose-700/60 text-rose-300 font-bold text-[10.5px] cursor-pointer transition-colors',
            text: missionLabels[action],
            on: { click: () => settleMission(entry, action) }
          }))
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
      let badgeText = '완료';
      if (entry.rawStatus === 'REJECTED') {
        badgeText = '거절';
      } else if (entry.md.success === true) {
        badgeClass = 'text-[9.5px] px-1.5 py-0.2 rounded font-bold bg-emerald-950 text-emerald-400 border border-emerald-800/60';
        badgeText = '✅ 성공';
      } else if (entry.md.success === false) {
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

async function settleMission(entry, action) {
  if (typeof checkLoginGuard === 'function' && !checkLoginGuard('미션 후원')) return;
  const channel = userChannelId;
  const { missionId, missionText } = entry;
  if (!channel || pendingMissions.has(missionId)) return;
  const label = missionLabels[action];
  if (!await showConfirmModal({
    title: '미션 ' + label, message: missionText,
    submessage: '이 미션을 ' + label + ' 처리할까요? 처리 후에는 되돌릴 수 없습니다.',
    confirmText: label, danger: action === 'fail' || action === 'reject'
  })) return;
  if (channel !== userChannelId || !missionButtons(entry).includes(action)) {
    window.reportRemoteIssue?.('STALE_ACTION');
    showToast('미션 상태 변경', 'warn', '채널과 남은 시간을 확인해 주세요.');
    fetchNewsFeed();
    return;
  }
  pendingMissions.add(missionId);
  if (activeRemoteTab === 'mission') renderMissionList(cachedNewsFeeds);
  try {
    const res = await chzzkApi.settleMission(action, missionId, channel);
    const data = await res.json();
    if (channel !== userChannelId) return;
    if (!res.ok) {
      showToast('미션 처리 확인 필요', 'error', data.message || '공식 리모컨에서 상태를 확인해 주세요.');
      return;
    }
    const expected = { approve:'APPROVED', reject:'REJECTED', succeed:'COMPLETED', fail:'COMPLETED' }[action];
    if (data.status !== expected || (expected === 'COMPLETED' && typeof data.success !== 'boolean')) throw new Error();
    const { dockMissionActions, ...mission } = data;
    entry.item.missionDonation = { ...entry.md, ...mission };
    entry.item.dockMissionActions = dockMissionActions;
    const result = data.status === 'COMPLETED' ? (data.success ? '성공' : '실패') : label;
    showToast('미션 ' + result, 'success');
  } catch (_) {
    if (channel === userChannelId) {
      window.reportRemoteIssue?.('ACTION_FAILED');
      showToast('미션 결과 미확인', 'error', '다시 누르기 전에 공식 리모컨에서 확인해 주세요.');
    }
  } finally {
    pendingMissions.delete(missionId);
    if (channel === userChannelId) {
      if (activeRemoteTab === 'mission') renderMissionList(cachedNewsFeeds);
      fetchNewsFeed(false, true);
    }
  }
}

// ===== 치지직 합방 파티 관리 (메인 독 페이지) =====
function resetPartyInviteMask() {
  const input = document.getElementById('field-party-invite-url');
  const btn = document.getElementById('btn-party-invite-mask');
  if (input) input.type = 'password';
  if (btn) {
    (btn.querySelector?.('span') || btn).textContent = '보기';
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
    submessage: '후원금이 있을 때는 독의 종료·정산 기능이 아직 검증되지 않았어요.',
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
        document.getElementById('party-page-title')?.focus({ preventScroll: true });
      }
    }
  });
  partyStudioNoticeOpen = true;
  panel.inert = true;
  acknowledge = document.querySelector('#confirm-modal-buttons button');
  modal.addEventListener('keydown', keepFocus);
  acknowledge?.focus({ preventScroll: true });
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
  if (step !== 'active') {
    closePartyRoster();
    setPartyNameEditing(false, false);
    resetPartyInviteMask();
  }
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
  const chip = document.getElementById('channel-party-chip');
  const active = !!(data && data.participating);
  const members = Array.isArray(data?.members) ? data.members : [];
  const count = data ? (data.memberCount || members.length || 1) : 0;
  if (btn) {
    const status = partyStatusCode(data);
    const running = active && !!status && status !== 'WAITING';
    btn.classList.toggle('is-party-running', running);
    const state = running ? '파티 진행 중' : status === 'WAITING' ? '파티 대기 중' : '파티 참여 중';
    btn.title = active ? state + ' · ' + count + '명' : '파티 만들기 또는 참가';
  }
  if (chip) {
    chip.classList.toggle('hidden', !active);
    if (active && typeof chip.replaceChildren === 'function') {
      const visibleMembers = members.slice(0, 4);
      const nodes = visibleMembers.map(m => createPartyAvatarNode(m, 'party-avatar-stack-item'));
      const total = Math.max(members.length, count);
      if (total > 4) {
        nodes.push(domEl('span', { className: 'party-avatar-stack-extra', text: `+${total - 4}` }));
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
let partyEndInFlight = false;

function syncPartyExitButton() {
  const button = document.getElementById('btn-party-exit');
  if (!button) return;
  const party = currentPartyInfo;
  const status = partyStatusCode(party);
  let reason = '';
  if (partyHostForChannel(party, userChannelId) && status && status !== 'WAITING') {
    const native = typeof nativePartyDonation === 'undefined' ? null : nativePartyDonation;
    reason = native?.endBlockReason?.(party, userChannelId) ?? '파티 후원 상태를 확인한 뒤 종료할 수 있습니다.';
  }
  button.disabled = partyEndInFlight || !!reason;
  const note = document.getElementById('party-exit-lock-note');
  if (note) {
    note.textContent = reason;
    note.hidden = !reason;
  }
  if (reason) button.setAttribute?.('aria-describedby', 'party-exit-lock-note');
  else button.removeAttribute?.('aria-describedby');
}

function partyGuestCanRemove(member, channel) {
  return isPartyGuest(member, channel) && /^[a-zA-Z0-9_-]{16,64}$/.test(member.channelId) &&
    Number.isSafeInteger(member.partyMemberNo) && member.partyMemberNo > 0;
}

document.getElementById('party-panel')?.addEventListener('click', event => {
  const control = event.target.closest('button:enabled, .party-mode-choice span');
  if (!control?.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  control.animate([
    { boxShadow: 'inset 0 0 0 2px var(--ui-line)', filter: 'brightness(1.12)' },
    { boxShadow: 'inset 0 0 0 1px transparent', filter: 'brightness(1)' }
  ], { duration: 230 });
}, true);

function closePartyRoster(restoreFocus = false) {
  const button = document.getElementById('party-stack');
  if (button?.getAttribute('aria-expanded') !== 'true') return false;
  button.setAttribute('aria-expanded', 'false');
  document.getElementById('party-stack-action').textContent = '목록 보기';
  document.getElementById('party-roster-list').hidden = true;
  if (restoreFocus) button.focus({ preventScroll: true });
  return true;
}

function togglePartyRoster() {
  if (closePartyRoster()) return;
  const button = document.getElementById('party-stack');
  const list = document.getElementById('party-roster-list');
  if (!button || !list) return;
  list.hidden = false;
  button.setAttribute('aria-expanded', 'true');
  document.getElementById('party-stack-action').textContent = '접기';
  list.scrollTop = 0;
  list.scrollIntoView({ block: 'nearest' });
}

function updatePartyRoster(status, members, count, changed) {
  const stack = document.getElementById('party-stack');
  if (!stack) return;
  const phase = document.getElementById('party-phase');
  const compact = !!status && status !== 'WAITING';
  phase.hidden = !status;
  phase.textContent = compact ? '파티 진행 중' : '시작 대기';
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
  const title = document.getElementById('party-active-name');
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
  if (title) title.textContent = data.partyName || '이름 없는 파티';
  if (hostControls) {
    if (!isHost || hostControls.dataset.partyNo !== String(data.partyNo)) setPartyNameEditing(false, false);
    hostControls.dataset.partyNo = String(data.partyNo);
    hostControls.classList.toggle('hidden', !isHost);
    if (waiting) hostControls.hidden = false;
  }
  if (inviteInput) {
    const url = isHost ? data.inviteUrl || (data.inviteToken ? `https://studio.chzzk.naver.com/party-invite/${data.inviteToken}` : '') : '';
    if (inviteInput.value !== url) {
      resetPartyInviteMask();
      inviteInput.value = url;
    }
  }

  const showGuestRemoval = member => waiting && isPartyGuest(member, userChannelId);
  const removalNote = document.getElementById('party-remove-unavailable');
  if (removalNote) removalNote.hidden = !waiting || !members.some(member => showGuestRemoval(member) && !partyGuestCanRemove(member, userChannelId));
  const listKey = JSON.stringify([userChannelId, data.partyNo, isHost, status,
    members.map(({ live, liveLookup, ...profile }) => profile)]);
  updatePartyRoster(status, members, count, listEl?.dataset.partyListKey !== listKey);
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
      exitBtn.textContent = '파티 나가기';
      exitBtn.onclick = leavePartySubmit;
    }
    syncPartyExitButton();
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

if (!IS_STANDALONE_REMOTE_VIEW) document.addEventListener?.('visibilitychange', () => {
  if (document.hidden) stopPartyPolling();
  else if (partyPageVisible()) void refreshPartyStatus();
  else if (userChannelId) void refreshPartyStatus(false, false, true);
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
  return str.replace(/^["'<([]+|["'>)\]]+$/g, '');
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
  const channel = userChannelId;
  const generation = partyPollGeneration;
  const current = () => generation === partyPollGeneration && channel === userChannelId && partyNo === currentPartyInfo?.partyNo;
  if (!partyNo || !channel) return;
  const ok = await showConfirmModal({
    title: '파티 퇴장',
    message: '정말 현재 파티에서 퇴장하시겠습니까?',
    confirmText: '퇴장하기',
    cancelText: '취소',
    danger: true,
    icon: '🏃'
  });
  if (!ok || !current()) return;

  try {
    const res = await chzzkApi.leaveParty(partyNo, channel);
    if (!current()) return;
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
    if (!ok || !scope.current() || input.value !== link || document.getElementById('party-host-controls')?.hidden) return;
    input.type = 'text';
    if (button) {
      button.querySelector('span').textContent = '숨기기';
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

function setPartyNameEditing(editing, restoreFocus = true) {
  const editor = document.getElementById('party-name-editor');
  if (!editor) return;
  const input = document.getElementById('input-party-edit-name');
  if (editing) input.value = currentPartyInfo?.partyName || '';
  editor.hidden = !editing;
  document.getElementById('party-name-display').hidden = editing;
  if (restoreFocus) (editing ? input : document.getElementById('btn-party-name-edit')).focus({ preventScroll: true });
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
      setPartyNameEditing(false);
      showToast('파티명 변경 완료', 'success', `"${partyName}"`);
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
  syncPartyExitButton();
  if (!status || !button || button.disabled || !stillCurrent()) return;
  partyEndInFlight = true;
  syncPartyExitButton();
  try {
    const confirmed = await showConfirmModal({
      title: label,
      message: waiting ? '대기 중인 파티를 취소하시겠습니까?' : '현재 파티를 종료하시겠습니까?',
      submessage: '모든 참여자의 파티 연결이 종료됩니다.',
      confirmText: label,
      cancelText: '닫기',
      danger: true,
      icon: document.getElementById('notice-icon-party-exit')?.content.cloneNode(true) || '🛑'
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

    const res = await chzzkApi.endParty(channel, partyNo, status);
    if (!stillCurrent()) return;
    if (res.ok) {
      showToast(label + ' 완료', 'info');
      currentPartyInfo = null;
      showPartySubView('choose');
      await refreshPartyStatus(false, true);
    } else {
      const err = await res.json().catch(() => ({}));
      if (stillCurrent()) {
        showToast(label + ' 실패', 'error', waiting ? '파티 상태를 확인한 후 다시 시도해 주세요.' : err.message || '파티 종료 실패');
        if (!waiting && (res.status === 409 || res.status === 502) && typeof nativePartyDonation !== 'undefined') {
          nativePartyDonation.sync(currentPartyInfo, channel, true);
        }
      }
    }
  } catch (e) {
    if (stillCurrent()) showToast(label + ' 실패', 'error', e.message);
  } finally {
    partyEndInFlight = false;
    syncPartyExitButton();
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

let subscriptionUnsupported = false;
function setSubscriptionUnsupported(value) {
  subscriptionUnsupported = value === true;
  const toggle = donationToggle('sub');
  const row = toggle?.closest?.('.donation-list-row');
  if (row) row.hidden = subscriptionUnsupported;
  if (subscriptionUnsupported && toggle) { toggle.checked = false; toggle.disabled = true; }
}
function donationToggle(type) {
  return document.getElementById(type === 'sub' ? 'toggle-sub-alert' : `toggle-${type}-donation`);
}

function resetDonationAccountState() {
  setSubscriptionUnsupported(false);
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
    setDonationSummary(type);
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

// 목록 조회는 켜짐 여부만 반환한다. 같은 화면에서 확인한 세부 값이 있을 때만 수치를 쓴다.
function setDonationSummary(type, data) {
  const hint = document.getElementById('donation-summary-' + type);
  if (!hint) return;
  let text = '';
  if (data) {
    const min = data.minCurrencyPayAmount ?? data.chatMinCurrencyPayAmount;
    if (type === 'chat' && Number.isInteger(min)) text = min.toLocaleString('ko-KR') + '치즈부터';
    if (type === 'video' && Number.isInteger(data.maxDurationLength)) {
      const level = ['해제', '낮음', '중간', '높음'][data.spamFilterLevel];
      text = data.maxDurationLength + '초까지' + (level ? ' · 필터 ' + level : '');
    }
    if (type === 'mission' && Number.isInteger(data.failCheeringRate)) text = '실패 시 ' + data.failCheeringRate + '%';
    if (type === 'sub') {
      if (data.ttsActive && Number.isInteger(data.ttsVolume)) text = 'TTS ' + data.ttsVolume + '%';
      else if (data.ttsActive === false && Number.isInteger(data.alertVolume)) text = data.alertVolume ? '효과음만' : '소리 꺼짐';
    }
  }
  hint.dataset.summary = text;
}

function updateDonationDetailButtonsState() {
  for (const [type, config] of Object.entries(DONATION_TYPES)) {
    const toggle = donationToggle(type);
    const btn = document.getElementById('btn-dsetting-' + type);
    if (!btn) continue;
    btn.disabled = !toggle?.checked || toggle.disabled;
    const hint = document.getElementById('donation-summary-' + type);
    if (hint) hint.textContent = donationSwitches.has(type) ? '반영 중' : toggle?.disabled ? '상태 확인 필요'
      : !toggle?.checked ? '꺼짐 · 켜면 설정 가능' : hint.dataset.summary || hint.dataset.hint;
    btn.title = btn.disabled ? config.name + ' 활성화 시 설정 가능' : config.name + ' 세부 설정 열기';
  }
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
  if (!modal || !userChannelId || donationEditor || donationSwitches.size || (type === 'sub' && subscriptionUnsupported)) return;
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
      if (el.id === 'dsetting-mission-range' && editor.saved && !editor.busy) {
        modal.querySelector('[data-key="rate"]').value = el.value;
        changedDonationField(editor);
        return;
      }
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
    const res = await chzzkApi.getDonationDetails(channel);
    if (!res.ok) throw new Error('후원 설정 조회 실패');
    const details = await res.json();
    if (!donationEditorCurrent(editor)) return;
    donationRevision++;
    for (const [kind, config] of Object.entries(DONATION_TYPES)) {
      const data = details[config.target];
      const values = donationValues(kind, data);
      if (values) setDonationFields(kind, values);
      setDonationSummary(kind, data);
      if (kind === type) {
        editor.saved = values;
        editor.details = data;
      }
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
  fetchDonationSwitches(true);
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
    const slider = modal.querySelector('#dsetting-mission-range');
    slider.disabled = !!busy;
    slider.value = Number.isFinite(rate) ? rate : saved.rate;
    slider.style.setProperty('--p', ((Number(slider.value) - 10) / 80 * 100) + '%');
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
    setDonationSummary(type, Object.assign(editor.details, payload));
    updateDonationDetailButtonsState();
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

async function fetchDonationSwitches(silent = false) {
  const request = ++donationRevision;
  const channel = userChannelId;
  let d;
  try {
    const res = await chzzkApi.getDonations();
    if (res.ok) d = await res.json();
  } catch { /* 아래에서 실패 상태와 재시도를 표시한다. */ }
  if (channel !== userChannelId || request !== donationRevision || donationSwitches.size) return;
  const errors = document.getElementById('donation-menu-failures');
  if (!d || Object.values(DONATION_TYPES).some(({ target }) => typeof d[target] !== 'boolean')) {
    donationFailure(errors, 'load', '불러오기 실패', '후원 상태를 다시 확인해 주세요.', () => refreshDonationsAndRevenue());
    return;
  }
  donationFailure(errors, 'load');
  donationFailure(errors, 'refresh');
  for (const [type, { target }] of Object.entries(DONATION_TYPES)) {
    const el = donationToggle(type);
    if (type === 'sub') {
      setSubscriptionUnsupported(d.subscriptionUnsupported);
      if (subscriptionUnsupported) {
        donationFailure(errors, 'subscription');
        donationFailure(errors, 'sub');
        continue;
      }
    }
    if (type === 'sub' && d.subscriptionUnavailable) {
      el.disabled = true;
      donationFailure(errors, 'subscription', '구독 알림 확인 실패', '구독 알림 상태를 다시 확인해 주세요.', () => fetchDonationSwitches(true));
      continue;
    }
    if (type === 'sub') donationFailure(errors, 'subscription');
    el.checked = d[target];
    el.disabled = false;
    if (type !== 'sub') currentDonationState[type + 'DonationActive'] = d[target];
  }
  updateDonationDetailButtonsState();
  if (!silent && !d.subscriptionUnavailable) showToast('후원 설정 갱신 완료', 'success');
}

async function updateDonationSetting(type, silent = false, retryValue) {
  type = type.toLowerCase();
  const config = DONATION_TYPES[type];
  const el = donationToggle(type);
  if (!config || !el || donationSwitches.has(type) || (type === 'sub' && subscriptionUnsupported)) return false;
  const enabled = retryValue ?? el.checked;
  const channel = userChannelId;
  if (!channel) return false;
  const previous = type === 'sub' ? retryValue === undefined ? !enabled : el.checked : currentDonationState[type + 'DonationActive'];
  const errors = document.getElementById('donation-menu-failures');
  const switches = donationSwitches;
  const valid = () => channel === userChannelId && switches === donationSwitches;
  switches.add(type);
  donationRevision++;
  el.disabled = true;
  updateDonationDetailButtonsState();
  try {
    const res = await chzzkApi.toggleDonation(config.target, enabled, channel);
    if (!res.ok) throw new Error('후원 설정 저장 실패');
    const don = await res.json();
    if (!valid()) return false;
    const unconfirmed = don.refreshFailed || (type === 'sub' && don.subscriptionUnavailable);
    const active = unconfirmed ? enabled : don[config.target];
    if (typeof active !== 'boolean') throw new Error('후원 상태 확인 실패');
    el.checked = active;
    if (type !== 'sub') currentDonationState[type + 'DonationActive'] = active;
    donationFailure(errors, type);
    if (unconfirmed) {
      donationFailure(errors, 'refresh', '저장 완료 · 상태 확인 실패', '다시 시도하면 저장 없이 최신 상태만 조회합니다.', () => fetchDonationSwitches(true));
      return true;
    }
    if (!silent) showToast(config.name + (active ? ' 켜짐' : ' 꺼짐'), 'success');
    return true;
  } catch {
    if (!valid()) return false;
    el.checked = previous;
    if (!silent) donationFailure(errors, type, '저장 실패 · ' + config.name, '이전 상태로 되돌렸습니다.',
      () => valid() && updateDonationSetting(type, false, enabled));
    return false;
  } finally {
    if (valid()) {
      donationRevision++;
      switches.delete(type);
      el.disabled = false;
      updateDonationDetailButtonsState();
    }
  }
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
    for (const group of document.querySelectorAll('#tab-content-urls details')) group.open = group.classList.contains('source-key');
    fetchStreamingInfo();
  }
}

function toggleUrlsPanel(initialTab = null) {
  if (initialTab === 'urls' && !checkLoginGuard('방송 URL 및 스트림 키 확인')) return;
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

function setSourceChannelAvatar(url = '') {
  const image = document.getElementById('source-channel-avatar');
  image.hidden = true;
  document.getElementById('source-channel-avatar-fallback').hidden = false;
  if (url) image.src = url;
  else image.removeAttribute('src');
}

function initSourceUrlFields() {
  const avatar = document.getElementById('source-channel-avatar');
  avatar.addEventListener('load', () => {
    if (!sourceUrlCurrent(sourceUrlSession) || !avatar.src) return;
    avatar.hidden = false;
    document.getElementById('source-channel-avatar-fallback').hidden = true;
  });
  avatar.addEventListener('error', () => setSourceChannelAvatar());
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

function setSourceValue(input, value, placeholder = '제공되지 않음') {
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
  document.getElementById('source-channel-name').textContent = '';
  const feverSourceCard = document.getElementById('fever-source-card');
  if(feverSourceCard)feverSourceCard.hidden=true;
  const feverTest = document.getElementById('source-test-fever');
  if(feverTest)feverTest.hidden=true;
  setSourceChannelAvatar();
  for (const count of document.querySelectorAll('.source-count')) count.textContent = '';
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
  document.getElementById('source-channel-name').textContent = currentChannelName || '내';
  setSourceChannelAvatar(safeHttpUrl(currentChannelAvatarUrl));
  populateLocalDockUrlInputs();
  // 재발급 중 다시 열면 이전 키를 먼저 가져오지 않도록 요청 완료를 기다린다.
  if (pendingStreamKey) await pendingStreamKey;
  if (!sourceUrlCurrent(session)) return;
  try {
    const res = await chzzkApi.getStreamingUrls(session.channel);
    const data = res.ok ? await res.json() : null;
    if (!sourceUrlCurrent(session)) return;
    if (!data || typeof data.streamKey !== 'string') throw new Error('missing source data');
    for (const input of remoteFields) setSourceValue(input, data[input.dataset.sourceKey]);
    const feverSourceCard = document.getElementById('fever-source-card');
    if(feverSourceCard)feverSourceCard.hidden=!data.feverTimeUrl;
    const feverTest = document.getElementById('source-test-fever');
    if(feverTest)feverTest.hidden=!data.feverTimeUrl;
    for (const count of document.querySelectorAll('.source-count')) {
      const fields = Array.from(count.closest('details').querySelectorAll('.source-field input')).filter(field=>!field.closest?.('.source-card')?.hidden);
      const available = Array.from(fields).filter(field => field.value).length;
      count.textContent = available === fields.length ? `${available}개` : `${available}/${fields.length}개`;
    }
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
    const res = await chzzkApi.reissueStreamKey(session.channel);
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
    const res = await chzzkApi.sendDonationTest(type, session.channel);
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

function openRevenueNoticeModal(onClose) {
  showBetaNoticeModal('revenue', {
    variant: 'mypage-revenue',
    title: '후원 수익 요약 베타',
    message: '최종 정산액은 치지직 스튜디오의 정산 관리에서 확인하세요.',
    onClose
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

// 초기 로드 시 로컬 독 URL 사전 바인딩 및 물방울 탭 알약 초기화
function syncAllVisibleLiquidPills() {
  const active = document.querySelector('#mission-sort-group .liquid-tab-btn.active');
  if (active) moveLiquidPill('mission-sort-group', active, false);
}

function initModerationUI() {
  if (!IS_STANDALONE_REMOTE_VIEW) initSourceUrlFields();
  requestAnimationFrame(syncAllVisibleLiquidPills);
}
if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initModerationUI, { once: true });
} else {
  initModerationUI();
}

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
