// The standalone popup needs one account, its visual preferences, and the
// existing remote feed/controls. It does not use the main dock's draft sync.
var userChannelId = '';

function checkLoginGuard() {
  if (userChannelId) return true;
  showToast('네이버 로그인 필요', 'warn', '메인 치지직 독에서 로그인한 뒤 다시 확인해 주세요.');
  return false;
}

async function saveAppSettingField(field, value, successMessage = '') {
  if (field !== 'remote_filter_colors' && field !== 'remote_filter_enabled' && field !== 'dismissed_beta_notices') return false;
  try {
    const response = await apiFetch('/app-settings', {
      method: 'PUT', body: JSON.stringify({ [field]: value }), skipSessionCheck: true,
    });
    const data = await response.json();
    if (!response.ok || data?.code !== 200) throw new Error();
    if (successMessage) showToast('설정 저장 완료', 'success', successMessage);
    return true;
  } catch (_) {
    showToast('설정 저장 실패', 'error', '치지직 독에서 설정을 다시 확인해 주세요.');
    return false;
  }
}

(() => {
  const root = document.documentElement;
  const panel = document.getElementById('remote-panel');
  if (!panel) return;
  panel.classList.add('open');
  document.body.classList.add('panel-open');
  document.getElementById('btn-custom-remote-popout')?.classList.add('hidden');
  document.getElementById('btn-close-remote-panel')?.classList.add('hidden');

  let revision = 0;
  let accountRead = null;
  const recentPreferences = {};
  let noticeQueued = false;
  const applyTheme = mode => {
    if (mode !== 'light' && mode !== 'dark') return;
    if (root.getAttribute('data-theme') !== mode) root.setAttribute('data-theme', mode);
    try {
      if (localStorage.getItem('chzzk_theme_mode') !== mode) localStorage.setItem('chzzk_theme_mode', mode);
    } catch (_) {}
  };

  function applyPreferences(data) {
    if (!data || typeof data !== 'object') return;
    applyTheme(data.theme_mode);
    if (typeof data.font_scale === 'number') {
      const raw = data.font_scale;
      const scale = Number.isFinite(raw) && raw > 0
        ? Math.min(4, Math.max(.5, Math.round(raw * 100) / 100)) : 1.2;
      document.body.style.zoom = String(scale);
      root.style.setProperty('--chzzk-zoom', String(scale));
      window.__updatePinScale?.(scale);
    }
    if (typeof data.remote_card_pulse === 'boolean') root.dataset.remoteCardPulse = String(data.remote_card_pulse);
    if (Object.hasOwn(data, 'remote_filter_colors')) applyRemoteFilterColors(data.remote_filter_colors);
    if (Object.hasOwn(data, 'remote_filter_enabled')) {
      const prevFilters = JSON.stringify(remoteFilterChips);
      applyRemoteFilterChips(data.remote_filter_enabled);
      if (prevFilters !== JSON.stringify(remoteFilterChips) && userChannelId && typeof fetchNewsFeed === 'function') {
        fetchNewsFeed();
      }
    }
    if (data.dismissed_beta_notices && typeof data.dismissed_beta_notices === 'object') {
      dismissedBetaNotices = { ...data.dismissed_beta_notices };
    }
  }

  function unavailable() {
    if (userChannelId) return;
    remoteEmpty('메인 치지직 독에서 로그인한 뒤 다시 확인해 주세요.', '다시 확인', () => void refreshAccount());
  }

  function resetAccount() {
    stopRemotePolling();
    userChannelId = '';
    window.remoteLive.reset();
    closeRemoteVolumeDrawer();
    if (typeof closeRemoteFilterEditor === 'function') closeRemoteFilterEditor(false);
    const modal = document.getElementById('modal-custom-confirm');
    if (modal && !modal.classList.contains('hidden')) window.__resolveConfirmModal?.(false);
  }

  function refreshAccount(invalidate = false) {
    if (invalidate) {
      revision++;
      accountRead = null;
      resetAccount();
    }
    if (accountRead) return accountRead;
    const when = revision;
    accountRead = (async () => {
      const response = await apiFetch('/chzzkdock/user-status', { skipSessionCheck: true });
      if (!response.ok || when !== revision) return;
      const data = await response.json();
      if (when !== revision) return;
      const next = data?.loggedIn === true && typeof data?.channelId === 'string' ? data.channelId : '';
      if (next !== userChannelId) {
        resetAccount();
        userChannelId = next;
        if (next) {
          openRemotePanelData({ showNotice: false });
          if (!noticeQueued) {
            noticeQueued = true;
            preferences.then(() => {
              if (userChannelId) openRemoteNoticeModal();
              else noticeQueued = false;
            });
          }
        }
      }
    })().catch(() => {}).finally(() => {
      if (when === revision) {
        accountRead = null;
        unavailable();
      }
    });
    return accountRead;
  }

  window.handleSessionExpired = () => refreshAccount();
  const applyThemeEvent = mode => {
    if (mode !== 'light' && mode !== 'dark') return;
    recentPreferences.theme_mode = mode;
    applyTheme(mode);
  };
  window.addEventListener('storage', event => {
    if (event.key === 'chzzk_theme_mode') applyThemeEvent(event.newValue);
  });

  const preferences = apiFetch('/app-settings', { skipSessionCheck: true })
    .then(r => r.ok ? r.json() : null)
    .then(data => { if (data) applyPreferences({ ...data, ...recentPreferences }); })
    .catch(() => {});
  connectDockEvents(applyThemeEvent, null, {
    onRemoteFeed: data => window.receiveRemoteFeed?.(data),
    onAppSettings: data => {
      if (data && typeof data === 'object') Object.assign(recentPreferences, data);
      applyPreferences(data);
    },
    onSessionChanged: cid => {
      if (!cid || cid !== userChannelId) void refreshAccount(true);
    },
  });
  resetAccount();
  void refreshAccount();
})();
