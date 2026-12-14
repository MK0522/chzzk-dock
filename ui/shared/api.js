// ============================================================
//  CHZZK OBS Dock - Unified Backend API Client
//  ui/shared/api.js
// ============================================================

// 빈 공간 우클릭 시 기본 브라우저 컨텍스트 메뉴 차단 (드래그 선택 텍스트 복사 및 입력창 복사/붙여넣기 우클릭은 허용)
if (typeof window !== 'undefined' && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
  document.addEventListener('contextmenu', (e) => {
    const target = e.target;
    const isEditable = target && typeof target.closest === 'function' && target.closest('input, textarea, [contenteditable="true"]');
    const hasSelection = typeof window.getSelection === 'function' && window.getSelection().toString().trim().length > 0;
    if (isEditable || hasSelection) {
      return;
    }
    e.preventDefault();
  });
}

/**
 * Core Unified API Fetch
 * - 'X-Requested-With': 'ChzzkDock' 보안 헤더 기본 주입
 * - JSON body 전달 시 'Content-Type': 'application/json' 자동 설정
 * - 401/403 세션 만료 시 handleSessionExpired() 자동 위임
 * - AbortSignal 기반 타임아웃 가드 (기본 15초)
 */
async function apiFetch(url, options = {}) {
  const defaultHeaders = {
    'X-Requested-With': 'ChzzkDock'
  };
  if (options.body && typeof options.body === 'string' && !options.headers?.['Content-Type']) {
    defaultHeaders['Content-Type'] = 'application/json';
  }
  const mergedHeaders = Object.assign({}, defaultHeaders, options.headers || {});
  const mergedOptions = Object.assign({}, options, { headers: mergedHeaders });

  // 무한 대기 방지 네이티브 타임아웃 (기본 15초, /login-wait는 예외)
  if (!mergedOptions.signal && !url.includes('/login-wait')) {
    mergedOptions.signal = AbortSignal.timeout(options.timeout || 15000);
  }

  try {
    const res = await fetch(url, mergedOptions);
    if (!options.skipSessionCheck && (res.status === 401 || res.status === 403) && typeof handleSessionExpired === 'function') {
      handleSessionExpired();
    }
    return res;
  } catch (err) {
    if (err.name === 'TimeoutError' || err.name === 'AbortError') {
      console.warn(`[API] 요청 시간 초과 중단: ${url}`);
      throw new Error('서버 응답 시간 초과 (네트워크 지연)');
    }
    throw err;
  }
}

function donationHeaders(channelId) {
  return channelId ? { 'X-ChzzkDock-Channel': channelId } : {};
}

/**
 * 치지직 독 전용 백엔드 BFF API 클라이언트
 * 각 버튼/토글마다 개별 엔드포인트로 1:1 매핑되어 경량화된 단일 요청을 전송합니다.
 */
const chzzkApi = {
  // --- [1. 실시간 채팅 모드] (단일 토글 / 셀렉트 분리) ---
  getChatMode: (channelId) => apiFetch('/chzzkdock/chat-mode', { headers: donationHeaders(channelId) }),
  setEmojiMode: (enabled, channelId) => apiFetch('/chzzkdock/chat-mode/emoji', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify({ enabled: !!enabled })
  }),
  setSlowMode: (slowSec, channelId) => apiFetch('/chzzkdock/chat-mode/slow', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify({ slowSec: Number(slowSec) || 0 })
  }),

  // --- [2. 후원 제어 4종] (각 스위치마다 독립 엔드포인트 전송) ---
  getDonations: () => apiFetch('/chzzkdock/donations'),
  getDonationDetails: (channelId) => apiFetch('/chzzkdock/donations/details', { headers: donationHeaders(channelId) }),
  saveDonationDetailChat: (payload, channelId) => apiFetch('/chzzkdock/donations/details/chat', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify(payload)
  }),
  saveDonationDetailVideo: (payload, channelId) => apiFetch('/chzzkdock/donations/details/video', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify(payload)
  }),
  saveDonationDetailMission: (payload, channelId) => apiFetch('/chzzkdock/donations/details/mission', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify(payload)
  }),
  saveDonationDetailSubscription: (payload, channelId) => apiFetch('/chzzkdock/donations/details/subscription', {
    headers: donationHeaders(channelId),
    method: 'PATCH',
    body: JSON.stringify(payload)
  }),
  // 범용 후원 토글 디스패처
  toggleDonation: (target, enabled, channelId) => {
    const t = target === 'sub' ? 'subscription' : target.toLowerCase();
    return apiFetch(`/chzzkdock/donations/${t}`, {
      method: 'PUT',
      headers: donationHeaders(channelId),
      body: JSON.stringify({ enabled: !!enabled })
    });
  },

  // --- [3. 윈도우 웹뷰 제어 & 시스템 기능] ---
  openChatWebview: (channelId = '', opts = {}) => {
    const params = new URLSearchParams({ channelId: channelId || '' });
    if (opts.toggle) params.set('toggle', '1');
    if (opts.status) params.set('status', '1');
    return apiFetch(`/chat-webview?${params.toString()}`);
  },
  openRemoteWebview: (channelId = '') => apiFetch(`/remote-webview?channelId=${encodeURIComponent(channelId || '')}`),
  openCustomRemoteWebview: () => apiFetch('/custom-remote-webview'),
  openFolder: (path) => apiFetch(`/api/open-folder?path=${encodeURIComponent(path)}`),
  getDiskTotal: (drive = 'C') => apiFetch(`/api/disk-total?drive=${encodeURIComponent(drive)}`),
  getObsBitrateTarget: (profile = '') => apiFetch(`/api/obs-bitrate-target?profile=${encodeURIComponent(profile)}`),
  getObsWsDiagnosis: () => apiFetch('/api/obs-ws-diagnosis'),
  getClipboardImage: () => apiFetch('/api/clipboard-image'),

  // --- [4. 방송 설정 & 치지직 상태] ---
  getSessionBootstrap: () => apiFetch('/chzzkdock/session/bootstrap'),
  getProfile: () => apiFetch('/chzzkdock/profile'),
  getLiveStatus: (channelId = '') => apiFetch(`/chzzkdock/live-status${channelId ? '?channelId=' + encodeURIComponent(channelId) : ''}`),
  getBroadcast: () => apiFetch('/chzzkdock/broadcast'),
  saveDonationBoard: (payload,channelId) => apiFetch('/chzzkdock/donation-board', {method:'PUT',headers:{...(channelId?{'X-ChzzkDock-Channel':channelId}:{})},body:JSON.stringify(payload)}),
  saveBroadcast: (payload, requestId, revision, channelId) => apiFetch('/chzzkdock/broadcast', {
    method: 'PUT',
    headers: {
      ...(requestId ? { 'X-ChzzkDock-Request-ID': requestId } : {}),
      ...(revision ? { 'X-ChzzkDock-Revision': revision } : {}),
      ...(channelId ? { 'X-ChzzkDock-Channel': channelId } : {})
    },
    body: JSON.stringify(payload)
  }),
  getChatRule: (channelId) => apiFetch('/chzzkdock/chat-rule', { headers: donationHeaders(channelId) }),
  saveChatRule: (payload, channelId) => apiFetch('/chzzkdock/chat-rule', {
    headers: donationHeaders(channelId),
    method: 'PUT',
    body: JSON.stringify(payload)
  }),
  chatPolicy: (kind, channelId, method = 'GET', payload, id) => {
    const path = kind === 'rules' ? 'chat-rules' : 'prohibit-words';
    return apiFetch('/chzzkdock/' + path + (id == null ? '' : '/' + encodeURIComponent(id)), {
      method, headers: donationHeaders(channelId), cache: 'no-store', body: JSON.stringify(payload)
    });
  },
  reissueStreamKey: () => apiFetch('/chzzkdock/streamkey', { method: 'PUT' }),
  getStreamingUrls: () => apiFetch('/chzzkdock/streaming-urls'),
  sendDonationTest: (type) => apiFetch('/chzzkdock/donations/test', {
    method: 'POST',
    body: JSON.stringify({ type })
  }),
  getRevenueSummary: (yearMonth, channelId) => apiFetch(`/chzzkdock/revenue/summary?yearMonth=${encodeURIComponent(yearMonth)}`, { headers: donationHeaders(channelId), cache: 'no-store', skipSessionCheck: true }),
  getDropsCampaigns: () => apiFetch('/chzzkdock/drops/campaigns'),
  matchDropsCampaign: (campaignNo) => apiFetch(`/chzzkdock/drops/match?campaignNo=${encodeURIComponent(campaignNo)}`),
  getWatchParties: () => apiFetch('/chzzkdock/watch-parties'),
  getRecommendedCategories: () => apiFetch('/chzzkdock/categories/recommended'),
  getCategoryStats: (items) => apiFetch(`/chzzkdock/categories/stats?items=${encodeURIComponent(items)}`),
  searchCategories: (keyword, size = 50) => apiFetch(`/chzzkdock/categories/search?keyword=${encodeURIComponent(keyword)}&size=${encodeURIComponent(size)}`),
  getAdTimeline: () => apiFetch('/chzzkdock/ad-timeline'),
  getMyPage: (channelId) => apiFetch('/chzzkdock/mypage', { headers: donationHeaders(channelId), cache: 'no-store' }),

  // --- [5. 리모컨 & 파티 관리] ---
  getRemoteState: () => apiFetch('/chzzkdock/remote/state'),
  getRemoteFeeds: (typeFilters = '', size = 20) => apiFetch(
    `/chzzkdock/remote/feeds?size=${encodeURIComponent(size)}${typeFilters ? '&typeFilters=' + encodeURIComponent(typeFilters) : ''}`
  ),
  setRemotePause: (active) => apiFetch('/chzzkdock/remote/pause', {
    method: 'PUT',
    body: JSON.stringify({ active: !!active })
  }),
  setRemoteVolume: (target, volume) => apiFetch('/chzzkdock/remote/volume', {
    method: 'PATCH',
    body: JSON.stringify({ target, volume: Number(volume) })
  }),
  sendRemoteCommand: (command, donationId = '', newsFeedNo = null) => apiFetch('/chzzkdock/remote/command', {
    method: 'POST',
    body: JSON.stringify({ command, donationId, newsFeedNo })
  }),
  postponeAd: () => apiFetch('/chzzkdock/remote/ad/postpone', {
    method: 'POST',
    body: JSON.stringify({})
  }),
  settleMission: (outcome, missionDonationId) => apiFetch(
    `/chzzkdock/remote/mission/${encodeURIComponent(outcome)}?missionDonationId=${encodeURIComponent(missionDonationId)}`,
    { method: 'PUT' }
  ),
  getParty: (includeLive = false) => apiFetch('/chzzkdock/remote/party' + (includeLive ? '?includeLive=1' : '')),
  getPartyDonationEligible: (channelId, partyNo, signal) => apiFetch(
    `/chzzkdock/remote/party/donation-eligible?${new URLSearchParams({ channelId, partyNo })}`, { signal }
  ),
  getNativePartyDonation: (channelId, partyNo, signal) => apiFetch(
    `/chzzkdock/remote/party/donation?${new URLSearchParams({ channelId, partyNo })}`, { signal }
  ),
  startNativePartyDonation: (channelId, partyNo, settings) => apiFetch('/chzzkdock/remote/party/donation/start', {
    method: 'POST', timeout: 25000, body: JSON.stringify({ channelId, partyNo, settings })
  }),
  finishNativePartyDonation: (channelId, partyNo, partyDonationSettingNo) => apiFetch('/chzzkdock/remote/party/donation/finish', {
    method: 'POST', timeout: 25000, body: JSON.stringify({ channelId, partyNo, partyDonationSettingNo })
  }),
  getNativePartyDonationQuote: (channelId, partyNo, partyDonationSettingNo) => apiFetch(
    `/chzzkdock/remote/party/donation/quote?${new URLSearchParams({ channelId, partyNo, partyDonationSettingNo })}`,
    { timeout: 25000 }
  ),
  getNativePartyDonationResult: (channelId, partyNo, partyDonationSettingNo) => apiFetch(
    `/chzzkdock/remote/party/donation/result?${new URLSearchParams({ channelId, partyNo, partyDonationSettingNo })}`,
    { timeout: 25000 }
  ),
  previewNativePartyDonation: (channelId, partyNo, partyDonationSettingNo, choices) => apiFetch(
    '/chzzkdock/remote/party/donation/preview',
    { method: 'POST', timeout: 25000, body: JSON.stringify({ channelId, partyNo, partyDonationSettingNo, choices }) }
  ),
  confirmNativePartyDonation: (channelId, partyNo, partyDonationSettingNo, choices, digest) => apiFetch(
    '/chzzkdock/remote/party/donation/confirm',
    { method: 'POST', timeout: 25000, body: JSON.stringify({ channelId, partyNo, partyDonationSettingNo, choices, digest }) }
  ),
  startParty: (channelId, partyNo) => apiFetch('/chzzkdock/remote/party/start', {
    method: 'PUT',
    body: JSON.stringify({ channelId, partyNo })
  }),
  excludePartyGuest: (channelId, partyNo, guestChannelId, memberNo, status) => apiFetch('/chzzkdock/remote/party/exclude', {
    method: 'POST',
    body: JSON.stringify({ channelId, partyNo, guestChannelId, memberNo, status })
  }),
  createParty: (partyName) => apiFetch('/chzzkdock/remote/party', {
    method: 'POST',
    body: JSON.stringify({ partyName })
  }),
  renameParty: (partyName) => apiFetch('/chzzkdock/remote/party/name', {
    method: 'PUT',
    body: JSON.stringify({ partyName })
  }),
  reissuePartyToken: (partyNo) => apiFetch(`/chzzkdock/remote/party/token?partyNo=${encodeURIComponent(partyNo)}`, {
    method: 'PATCH'
  }),
  joinParty: (token) => apiFetch('/chzzkdock/remote/party/join', {
    method: 'POST',
    body: JSON.stringify({ token })
  }),
  leaveParty: (partyNo) => apiFetch('/chzzkdock/remote/party/leave', {
    method: 'POST',
    body: JSON.stringify({ partyNo })
  }),
  endParty: (channelId = '', partyNo = 0, status = '') => apiFetch('/chzzkdock/remote/party/end', {
    method: 'POST',
    body: JSON.stringify({ channelId, partyNo, status })
  }),
  openChannelLive: (channelId) => apiFetch('/chzzkdock/open-channel', {
    method: 'POST',
    body: JSON.stringify({ channelId })
  })
};

/**
 * 독 간 설정 동기화 및 서버 재시작 감지에 사용하는 SSE 연결
 */
function connectDockEvents(onTheme, onChatMode, extraHandlers = {}) {
  if (typeof EventSource === 'undefined') return null;
  const pageInstance = document.documentElement?.dataset?.dockInstance;
  let initialInstanceId = /^\d+$/.test(pageInstance) ? pageInstance : null;
  let current, retry, stopped = false;
  function stop() {
    stopped = true;
    clearTimeout(retry);
    current?.close();
  }
  function connect() {
    if (stopped) return null;
    const es = new EventSource(extraHandlers.onRemoteFeed ? '/events/theme?remote=1' : '/events/theme');
    if (extraHandlers.onRemoteFeed) {
      es.addEventListener('remote-feed', e => {
        if (current !== es || stopped) return;
        let data;
        try { data = JSON.parse(e.data); } catch (_) { return; }
        extraHandlers.onRemoteFeed(data);
      });
      es.addEventListener('error', () => {
        if (current === es) extraHandlers.onRemoteFeed({ kind: 'disconnected' });
      });
    }
    current = es;
    es.addEventListener('error', () => {
      // CONNECTING은 브라우저가 재접속한다. CLOSED이면 설치 중 연결이 영구 종료된 경우다.
      if (stopped || es !== current || es.readyState !== EventSource.CLOSED || retry != null) return;
      retry = setTimeout(() => { retry = null; connect(); }, 5000);
    });
    es.addEventListener('theme', (e) => {
      if (stopped || es !== current) return;
      if (e && e.lastEventId) {
        if (initialInstanceId === null) {
          initialInstanceId = e.lastEventId;
        } else if (e.lastEventId !== initialInstanceId) {
          stop();
          window.location.reload();
          return;
        }
      }
      if (typeof onTheme === 'function' && e && e.data) onTheme(e.data);
    });
    if (typeof onChatMode === 'function') {
      es.addEventListener('chat-mode', (e) => {
        if (stopped || es !== current) return;
        let mode;
        try { mode = JSON.parse(e.data); } catch (_) { return; }
        if (typeof mode?.emojiOnly === 'boolean' && Number.isInteger(mode.slowSec)) onChatMode(mode);
      });
    }
    if (typeof extraHandlers?.onChatPolicy === 'function') {
      es.addEventListener('chat-policy', e => {
        if (stopped || es !== current) return;
        let data;
        try { data = JSON.parse(e.data); } catch { return; }
        extraHandlers.onChatPolicy(data);
      });
    }
    if (typeof extraHandlers?.onChatRule === 'function') {
      es.addEventListener('chat-rule', (e) => {
        if (stopped || es !== current) return;
        let rule;
        try { rule = JSON.parse(e.data); } catch { return; }
        extraHandlers.onChatRule(rule);
      });
    }
    if (typeof extraHandlers?.onAppSettings === 'function') {
      es.addEventListener('app-settings', (e) => {
        let data;
        try { data = JSON.parse(e.data); } catch (_) { return; }
        extraHandlers.onAppSettings(data);
      });
    }
    if (typeof extraHandlers?.onBroadcastUpdated === 'function') {
      es.addEventListener('broadcast-updated', (e) => {
        let data;
        try { data = JSON.parse(e.data); } catch (_) { return; }
        extraHandlers.onBroadcastUpdated(data);
      });
    }
    es.addEventListener('category-favorites', (e) => {
      let favorites;
      try { favorites = JSON.parse(e.data); } catch (_) { return; }
      if (Array.isArray(favorites)) extraHandlers.onCategoryFavorites?.(favorites);
    });
    es.addEventListener('party-member-live', (e) => {
      if (typeof window.applyPartyMemberLive !== 'function') return;
      let update;
      try { update = JSON.parse(e.data); } catch (_) { return; }
      window.applyPartyMemberLive(update);
    });
    es.addEventListener('dock-ui', (e) => {
      let message;
      try { message = JSON.parse(e.data); } catch (_) { return; }
      if (typeof window.applyDockUI === 'function') window.applyDockUI(message);
    });
    es.addEventListener('session-changed', (e) => {
      const cid = (e && typeof e.data === 'string') ? e.data : '';
      if (typeof extraHandlers?.onSessionChanged === 'function') {
        extraHandlers.onSessionChanged(cid);
      } else {
        window.location.reload();
      }
    });
    return es;
  }
  window.addEventListener('pagehide', stop, { once: true });
  try {
    return connect();
  } catch (_) {
    return null;
  }
}

/**
 * 미니·통계 독 공통 테마 동기화 (SSE + storage 이벤트 + 초기 /app-settings 조회)
 */
function initDockThemeSync(options = {}) {
  const { onApply, onChatMode } = options;
  const applyTheme = (mode) => {
    const m = (mode === 'light') ? 'light' : 'dark';
    document.documentElement.setAttribute('data-theme', m);
    try { localStorage.setItem('chzzk_theme_mode', m); } catch (_) {}
    if (typeof onApply === 'function') onApply(m);
  };
  window.addEventListener('storage', (e) => {
    if (e.key === 'chzzk_theme_mode' && e.newValue) applyTheme(e.newValue);
  });
  connectDockEvents(applyTheme, onChatMode);
  apiFetch('/app-settings')
    .then(r => r.ok ? r.json() : null)
    .then(d => { if (d && d.theme_mode) applyTheme(d.theme_mode); })
    .catch(() => {});
  return applyTheme;
}
