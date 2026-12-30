
    const defaultFontScalePct = 120;
    let savedFontScalePct = defaultFontScalePct;
    let fontScalePreview = null;

    function setFontScale(scale) {
      savedFontScalePct = normalizeFontScalePct(scale * 100, defaultFontScalePct);
      if (!fontScalePreview) applyFontScalePct(savedFontScalePct);
      else if (!fontScalePreview.saving) updateFontScaleCountdown();
      else if (savedFontScalePct === fontScalePreview.pct) fontScalePreview.confirmedBySettings = true;
    }

    function normalizeFontScalePct(value, fallback) {
      const pct = Number(value);
      return Number.isFinite(pct) && pct > 0 ? Math.min(400, Math.max(50, Math.round(pct))) : fallback;
    }

    function applyFontScalePct(pct) {
      const num = pct / 100;
      if (document.body) {
        document.body.style.zoom = String(num);
        if (typeof layoutQuickMenu === 'function') layoutQuickMenu();
      }
      const pinScale = Math.max(0.5, 1 + (num - 1) * 0.5);
      if (document.documentElement) {
        document.documentElement.style.setProperty('--chzzk-zoom', String(num));
        document.documentElement.style.setProperty('--chzzk-pin-scale', String(Math.round(pinScale * 1000) / 1000));
      }
      if (typeof window.__updatePinScale === 'function') {
        window.__updatePinScale(num);
      }

      const inputEl = document.getElementById('input-font-scale-pct');
      const sliderEl = document.getElementById('slider-font-scale');
      if (inputEl) inputEl.value = String(pct);
      if (sliderEl) sliderEl.value = String(pct);
    }

    function onFontScaleSliderInput(rawPct) {
      const inputEl = document.getElementById('input-font-scale-pct');
      if (inputEl) inputEl.value = rawPct;
    }

    function previewFontScalePct(rawPct, trigger) {
      if (fontScalePreview) return;
      const pct = normalizeFontScalePct(rawPct, savedFontScalePct);
      applyFontScalePct(pct);
      if (pct === savedFontScalePct) return;

      const dialog = document.getElementById('font-scale-preview');
      fontScalePreview = { pct, trigger, dialog, deadline: performance.now() + 10_000 };
      document.getElementById('font-scale-preview-title').textContent = `화면 크기 ${pct}%를 유지할까요?`;
      updateFontScaleCountdown();
      dialog.showModal();
      fontScalePreview.timer = setInterval(updateFontScaleCountdown, 1000);
    }

    function updateFontScaleCountdown() {
      const seconds = Math.ceil((fontScalePreview.deadline - performance.now()) / 1000);
      if (seconds <= 0) {
        void finishFontScalePreview(false);
        return;
      }
      document.getElementById('font-scale-preview-status').textContent = `${seconds}초 뒤 ${savedFontScalePct}%로 돌아갑니다.`;
    }

    async function finishFontScalePreview(keep) {
      const preview = fontScalePreview;
      if (!preview || preview.saving) return;
      clearInterval(preview.timer);
      if (keep && performance.now() < preview.deadline && preview.pct !== savedFontScalePct) {
        preview.saving = true;
        const buttons = preview.dialog.querySelectorAll('button');
        buttons.forEach(button => { button.disabled = true; });
        document.getElementById('font-scale-preview-status').textContent = '저장 중…';
        const saved = await saveAppSettingField('font_scale', preview.pct / 100, `독 화면 크기 ${preview.pct}% 적용 완료`);
        // A settings event received after confirmation may already carry a newer value.
        if (saved && !preview.confirmedBySettings) savedFontScalePct = preview.pct;
        buttons.forEach(button => { button.disabled = false; });
      }
      fontScalePreview = null;
      applyFontScalePct(savedFontScalePct);
      preview.dialog.close();
      preview.trigger?.focus({ preventScroll: true });
    }

    var currentThemeMode = 'dark';
    let savedTheme = 'dark';
    let savedWatchdog = 0;
    const pendingSettings = new Set();

    function setThemeMode(mode, save = true) {
      const normalized = (mode === 'light') ? 'light' : 'dark';
      if (save && pendingSettings.has('theme_mode')) return;
      if (!save) savedTheme = normalized;
      currentThemeMode = normalized;
      if (document.documentElement) {
        document.documentElement.setAttribute('data-theme', normalized);
      }
      try {
        if (!save) localStorage.setItem('chzzk_theme_mode', normalized);
      } catch (_) {}

      document.querySelectorAll('[data-theme-choice]').forEach(button => {
        button.setAttribute('aria-pressed', String(button.dataset.themeChoice === normalized));
      });
      const hdrIcon = document.getElementById('header-theme-icon');
      const drawerIcon = document.getElementById('drawer-theme-icon');
      [hdrIcon, drawerIcon].forEach((wrap) => {
        if (!wrap) return;
        const moon = wrap.querySelector?.('.theme-icon-moon');
        const sun = wrap.querySelector?.('.theme-icon-sun');
        if (moon && sun) {
          moon.classList.toggle('hidden', normalized === 'light');
          sun.classList.toggle('hidden', normalized !== 'light');
        }
      });
      if (save && typeof saveAppSettingField === 'function') {
        saveAppSettingField('theme_mode', normalized, normalized === 'light' ? '라이트 모드가 적용되었습니다.' : '다크 모드가 적용되었습니다.');
      }
    }

    function toggleThemeMode() {
      setThemeMode(currentThemeMode === 'light' ? 'dark' : 'light', true);
    }

    try {
      setThemeMode(localStorage.getItem('chzzk_theme_mode') || 'dark', false);
    } catch (_) {
      setThemeMode('dark', false);
    }

    window.addEventListener('storage', (e) => {
      if (e.key === 'chzzk_theme_mode' && e.newValue) {
        setThemeMode(e.newValue, false);
      }
    });

    if (typeof connectDockEvents === 'function') {
      connectDockEvents(
        (mode) => setThemeMode(mode, false),
        (chat) => {
          window.chatSettings?.sync('mode', chat);
        },
        {
          onChatRule: data => window.chatSettings?.sync('rule', data),
          onChatPolicy: data => window.chatPolicy?.sync(data),
          onRemoteFeed: data => window.receiveRemoteFeed?.(data),
          onCategoryFavorites: (favorites) => {
            categoryFavoritesList = favorites;
            updateCategoryFavoriteToggleUI();
            const dropdown = document.getElementById('category-dropdown');
            if (dropdown && dropdown.style.display === 'block') {
              refreshCategoryPicker();
            }
          },
          onAppSettings: (s) => {
            if (s && typeof s === 'object') applySavedDockControls(s);
          },
          onBroadcastUpdated: (b) => {
            if (typeof syncBroadcastFromDock === 'function') syncBroadcastFromDock(b);
          },
          onSessionChanged: (cid) => {
            if (typeof refreshActiveSession === 'function' && (!cid || cid !== userChannelId)) {
              refreshActiveSession();
            }
          }
        }
      );
    }

    let savedBroadcastBaseline = null;

    async function onWatchdogTimeoutChange(val) {
      syncWatchdogTimeoutControls(val);
      const customInput = document.getElementById('input-custom-watchdog');
      if (val === 'custom') {
        if (customInput) {
          customInput.focus();
          if (!customInput.value) customInput.value = '45';
        }
      } else {
        const sec = parseInt(val, 10);
        if (!isNaN(sec)) {
          await saveWatchdogTimeout(sec);
        }
      }
    }

    async function saveCustomWatchdogTimeout() {
      const customInput = document.getElementById('input-custom-watchdog');
      if (!customInput) return;
      let sec = parseInt(customInput.value, 10);
      if (isNaN(sec) || sec < 5) {
        showToast('입력 오류', 'warn', '대기 시간은 최소 5초 이상이어야 합니다.');
        return;
      }
      if (sec > 86400) {
        showToast('입력 오류', 'warn', '대기 시간은 최대 24시간(86400초) 이하이어야 합니다.');
        return;
      }
      await saveWatchdogTimeout(sec);
    }

    async function saveWatchdogTimeout(sec) {
      let label = `${sec}초`;
      if (sec === 0) label = '즉시';
      else if (sec === -1) label = '사용 안 함';
      else if (sec === 60) label = '1분';
      else if (sec === 300) label = '5분';
      else if (sec === 600) label = '10분';
      else if (sec >= 60 && sec % 60 === 0) label = `${sec / 60}분`;

      const msg = sec === 0
        ? 'OBS 종료 시 지연 없이 즉시 함께 종료되도록 설정되었습니다.'
        : (sec === -1
          ? 'OBS 자동 종료가 비활성화되었습니다. (상시 실행 유지)'
          : `OBS 종료 시 ${label} 뒤 함께 종료되도록 설정되었습니다.`);

      await saveAppSettingField('watchdog_timeout_sec', sec, msg);
    }

    let currentActivePort = 8081;
    let currentConfiguredPort = 8081;
    let pendingPortToSave = null;

    function clearCustomPort() {
      const input = document.getElementById('input-custom-port');
      if (input) {
        input.value = '';
        const clearBtn = document.getElementById('port-clear');
        if (clearBtn) clearBtn.style.display = 'none';
        input.focus();
      }
    }

    function updatePortClearButton() {
      const input = document.getElementById('input-custom-port');
      const clearBtn = document.getElementById('port-clear');
      if (input && clearBtn) {
        clearBtn.style.display = input.value.length > 0 ? 'block' : 'none';
      }
    }

    function parseDockPort(value) {
      return /^[0-9]{4,5}$/.test(value) ? Number(value) : NaN;
    }

    async function checkCustomPort() {
      const input = document.getElementById('input-custom-port');
      const resultEl = document.getElementById('port-check-result');
      if (!input || !resultEl) return;

      const port = parseDockPort(input.value);
      if (isNaN(port) || port < 1024 || port > 65535) {
        resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
        resultEl.textContent = '❌ 포트 번호는 1024 ~ 65535 사이의 숫자여야 합니다.';
        return;
      }

      resultEl.className = 'text-[10px] leading-tight text-chzzk-muted font-medium';
      resultEl.textContent = `⏳ 포트 ${port}번 점유 여부 확인 중...`;

      try {
        const res = await apiFetch('/check-port', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ port })
        });
        const data = await res.json();

        if (parseDockPort(input.value) !== port) return;
        if (!res.ok || typeof data.available !== 'boolean') throw new Error(data.message || '점유 여부를 확인하지 못했어요.');
        if (data.available) {
          resultEl.className = 'text-[10px] leading-tight text-emerald-400 font-medium';
          resultEl.textContent = `✅ ${data.message || `포트 ${port}번은 사용 가능합니다.`}`;
        } else {
          resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
          const occupied = data.occupied_by ? ` ('${data.occupied_by}', PID ${data.pid})` : '';
          resultEl.textContent = `❌ 포트 ${port}번은 이미 다른 프로그램${occupied}에서 사용 중입니다.`;
        }
      } catch (e) {
        resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
        resultEl.textContent = '❌ 포트 점검 요청 실패: ' + e.message;
      }
    }

    function openPortApplyModal(port) {
      pendingPortToSave = port;
      showNoticeModal({
        icon: '🌐',
        title: '서버 포트 변경 적용',
        message: `기본 HTTP 서버 포트를 ${port}번으로 변경합니다.\n포트 설정을 지금 즉시 재시작하여 적용할지, 프로그램의 다음 실행 시 적용할지 선택해 주세요.`,
        submessage: '💡 지금 적용 선택 시 독 서버가 즉시 새 포트로 재시작되며 새 주소로 자동 이동합니다.',
        buttons: [
          {
            text: '취소',
            className: 'px-2.5 py-1 rounded bg-[#1B2535] hover:bg-[#253247] text-slate-300 text-xs font-medium cursor-pointer transition-colors',
            onClick: () => closePortApplyModal()
          },
          {
            text: '다음 실행시 적용',
            className: 'px-3 py-1 rounded bg-[#1E293B] hover:bg-[#2C3B52] border border-[#334155] text-slate-200 hover:text-white text-xs font-semibold cursor-pointer transition-colors',
            onClick: () => confirmSavePort(false)
          },
          {
            text: '지금 적용',
            className: 'px-3 py-1 rounded bg-[#00FFA3] hover:bg-[#00E591] text-black text-xs font-bold transition-all cursor-pointer',
            onClick: () => confirmSavePort(true)
          }
        ]
      });
    }

    function closePortApplyModal() {
      window.__resolveConfirmModal(false);
      pendingPortToSave = null;
    }

    function saveCustomPort() {
      const input = document.getElementById('input-custom-port');
      if (!input) return;

      const port = parseDockPort(input.value);
      if (isNaN(port) || port < 1024 || port > 65535) {
        showToast('포트 번호 오류', 'warn', '포트 번호는 1024 ~ 65535 사이여야 합니다.');
        return;
      }

      openPortApplyModal(port);
    }

    // The replacement starts after the old server exits. Probe a public asset
    // without sending API headers or a referrer.
    async function moveToRestartedDock(port) {
      const target = new URL(window.location.href);
      target.port = String(port);
      const probe = new URL('/app-icon.png', target);
      const deadline = Date.now() + 15000;
      while (Date.now() < deadline) {
        await new Promise(resolve => setTimeout(resolve, 400));
        const ready = await new Promise(resolve => {
          const image = new Image();
          const timeout = setTimeout(() => finish(false), 1200);
          function finish(ok) {
            clearTimeout(timeout);
            image.onload = image.onerror = null;
            resolve(ok);
          }
          image.referrerPolicy = 'no-referrer';
          image.onload = () => finish(true);
          image.onerror = () => finish(false);
          probe.search = '?restart=' + Date.now();
          image.src = probe.href;
        });
        if (ready) {
          window.location.replace(target.href);
          return true;
        }
      }
      return false;
    }

    async function confirmSavePort(applyNow) {
      const port = pendingPortToSave;
      if (!port) {
        closePortApplyModal();
        return;
      }

      const resultEl = document.getElementById('port-check-result');
      closePortApplyModal();

      if (resultEl) {
        resultEl.className = 'text-[10px] leading-tight text-chzzk-muted font-medium';
        resultEl.textContent = applyNow
          ? `🔄 포트 ${port}번으로 즉시 적용 및 재시작 중...`
          : `⏳ 포트 ${port}번 저장 중...`;
      }

      try {
        const res = await apiFetch('/save-port', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ port, restart: applyNow })
        });
        const data = await res.json();

        if (res.ok && data.code === 200) {
          currentConfiguredPort = port;
          if (data.restarting) {
            if (resultEl) resultEl.textContent = '새 포트에서 독 서버가 시작되기를 기다리고 있어요.';
            if (!await moveToRestartedDock(port)) {
              const message = '새 포트에 연결하지 못했습니다. 트레이에서 독 주소를 확인해 주세요.';
              if (resultEl) {
                resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
                resultEl.textContent = message;
              }
              showToast('포트 연결 확인 필요', 'warn', message);
            }
          } else if (!data.restart_required) {
            if (resultEl) resultEl.textContent = '현재 사용 중인 포트입니다.';
            showToast('포트 설정 저장됨', 'success', '현재 포트로 계속 실행합니다.');
          } else {
            if (resultEl) {
              resultEl.className = 'text-[10px] leading-tight text-emerald-400 font-medium';
              resultEl.textContent = `💾 기본 포트 ${port}번 저장 완료 (다음 실행 시 적용)`;
            }
            showToast('🌐 포트 설정 저장됨', 'success', `기본 포트가 ${port}번으로 설정되었습니다. 프로그램 재시작 시 적용됩니다.`);
          }
        } else {
          const msg = data.message || '포트 저장에 실패했습니다.';
          if (resultEl) {
            resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
            resultEl.textContent = `❌ ${msg}`;
          }
          showToast('포트 저장 실패', 'error', msg);
        }
      } catch (e) {
        if (resultEl) {
          resultEl.className = 'text-[10px] leading-tight text-rose-400 font-medium';
          resultEl.textContent = '❌ 포트 저장 요청 실패: ' + e.message;
        }
        showToast('통신 오류', 'error', e.message);
      }
    }

    let dockSettingsRead;
    function loadAllDockSettings(providedData = null) {
      if (providedData) {
        applyDockSettings(providedData);
        return Promise.resolve(providedData);
      }
      if (!dockSettingsRead) {
        dockSettingsRead = (async () => {
          try {
            const res = await apiFetch('/app-settings');
            if (!res.ok) return;
            const data = await res.json();
            if (data) applyDockSettings(data);
            return data;
          } catch (e) {
            console.warn('[Settings] Failed to fetch /app-settings:', e);
          }
        })().finally(() => { dockSettingsRead = undefined; });
      }
      return dockSettingsRead;
    }

    function applyDockSettings(data) {
      if (!data) return;

      const readError = document.getElementById('settings-read-error');
      if (readError) readError.hidden = !data.settings_read_failed;
      currentActivePort = data.active_port || data.http_port || 8081;
      currentConfiguredPort = data.configured_port || data.http_port || 8081;
      const badge = document.getElementById('badge-port-status');
      const banner = document.getElementById('port-fallback-banner');
      const reasonEl = document.getElementById('port-fallback-reason');
      const inputPort = document.getElementById('input-custom-port');
      if (badge) {
        if (data.is_fallback) {
          badge.className = 'px-2 py-0.5 rounded text-[10px] font-bold bg-amber-950/80 text-amber-400 border border-amber-500/30 font-mono';
          badge.textContent = `현재 포트: ${currentActivePort} (대체)`;
        } else {
          badge.className = 'px-2 py-0.5 rounded text-[10px] font-bold bg-emerald-950/80 text-emerald-400 border border-emerald-500/30 font-mono';
          badge.textContent = `현재 포트: ${currentActivePort}`;
        }
      }
      if (banner && reasonEl) {
        if (data.is_fallback) {
          banner.classList.remove('hidden');
          reasonEl.textContent = data.fallback_reason || '기본 포트 충돌로 인해 임시 포트로 실행 중입니다.';
        } else {
          banner.classList.add('hidden');
        }
      }
      if (inputPort && !inputPort.value) {
        inputPort.value = currentConfiguredPort;
      }
      updatePortClearButton();

      if (typeof data.theme_mode === 'string') {
        setThemeMode(data.theme_mode, false);
      }
      if (typeof applyRemoteFilterColors === 'function') {
        applyRemoteFilterColors(data.remote_filter_colors || {});
      }
      if (typeof applyRemoteFilterChips === 'function') {
        applyRemoteFilterChips(data.remote_filter_enabled || {});
      }
      if (typeof dismissedWatchPartyNotices !== 'undefined') {
        dismissedWatchPartyNotices = (data.dismissed_watch_party_notices && typeof data.dismissed_watch_party_notices === 'object')
          ? { ...data.dismissed_watch_party_notices }
          : {};
      }
      if (typeof dismissedBetaNotices !== 'undefined') {
        dismissedBetaNotices = (data.dismissed_beta_notices && typeof data.dismissed_beta_notices === 'object')
          ? { ...data.dismissed_beta_notices }
          : {};
      }
      collapsedCategorySections = (data.collapsed_category_sections && typeof data.collapsed_category_sections === 'object')
        ? { ...data.collapsed_category_sections }
        : {};

      const browser = document.getElementById('label-default-browser');
      if (browser) browser.textContent = data.default_browser || '';
      document.getElementById('wrap-default-browser')?.classList.toggle('hidden', !data.default_browser);
      applySavedDockControls(data);
    }

    function syncWatchdogTimeoutControls(value) {
      document.getElementById('custom-watchdog-container')?.classList.toggle('hidden', value !== 'custom');
    }

    const savedToggleIds = {
      show_category_stats: 'toggle-category-stats',
      show_viewer_count: 'toggle-show-viewer-count',
      popup_on_start: 'toggle-popup-on-start',
      notify_on_startup: 'toggle-startup-notify',
      notify_on_shutdown: 'toggle-shutdown-notify',
      enable_gpu: 'toggle-enable-gpu',
      external_browser_guard: 'toggle-external-browser',
      auto_check_update: 'toggle-auto-check-update'
    };

    const updateChannelControlId = 'select-update-channel';
    const updateChannelHelp = {
      stable: '정식 버전만 받습니다.',
      rc: 'RC와 정식 버전을 받습니다.',
      preview: '알파, 베타, RC, 정식 버전을 받습니다.'
    };

    function applySavedUpdateChannel(channel) {
      if (!Object.hasOwn(updateChannelHelp, channel)) return;
      const select = document.getElementById(updateChannelControlId);
      const previous = select?.dataset.savedValue ?? cachedUpdateInfo?.update_channel;
      if (select) {
        select.value = channel;
        select.dataset.savedValue = channel;
      }
      const help = document.getElementById('update-channel-help');
      if (help) help.textContent = updateChannelHelp[channel];
      if (previous && previous !== channel && !isUpdateInProgress) {
        void checkForUpdate(true, true);
      }
    }

    function applySavedDockControls(data) {
      if ('dismissed_chat_hints' in data) window.chatPolicy?.applyHints(data.dismissed_chat_hints);
      if (Object.hasOwn(data, 'remote_filter_colors') && typeof applyRemoteFilterColors === 'function') {
        applyRemoteFilterColors(data.remote_filter_colors || {});
      }
      if (Object.hasOwn(data, 'remote_filter_enabled') && typeof applyRemoteFilterChips === 'function') {
        const prevFilters = JSON.stringify(remoteFilterChips);
        applyRemoteFilterChips(data.remote_filter_enabled || {});
        if (prevFilters !== JSON.stringify(remoteFilterChips) &&
            document.getElementById('remote-panel')?.classList.contains('open') &&
            typeof fetchNewsFeed === 'function') {
          fetchNewsFeed();
        }
      }
      applySavedUpdateChannel(data.update_channel);
      const categoryStatsChanged = typeof data?.show_category_stats === 'boolean' && categoryStatsEnabled() !== data.show_category_stats;
      if (typeof data.font_scale === 'number') setFontScale(data.font_scale);
      for (const [field, id] of Object.entries({
        ...savedToggleIds,
        donation_banner: 'toggle-donation-banner',
        remote_card_pulse: 'toggle-remote-card-pulse',
        split_stream_options: 'toggle-split-stream-options'
      })) {
        const control = document.getElementById(id);
        if (control && typeof data[field] === 'boolean') {
          control.checked = data[field];
          if (savedToggleIds[field]) control.defaultChecked = data[field];
        }
      }
      if (data.donation_banner === false) document.getElementById('donation-banner')?.replaceChildren();
      if (categoryStatsChanged) {
        updateSelectedCategory();
        if (document.getElementById('category-dropdown')?.style.display === 'block') refreshCategoryPicker();
      }
      if (typeof data.split_stream_options === 'boolean') setStreamOptionsLayout(data.split_stream_options);
      if (typeof data.show_viewer_count === 'boolean') {
        showViewerCountState = data.show_viewer_count;
        if (typeof updateLiveStatusUI === 'function') updateLiveStatusUI(isCurrentlyLive, currentViewerCount);
      }
      const seconds = data.watchdog_timeout_sec ?? data.timeout_sec;
      const select = document.getElementById('select-watchdog-timeout');
      if (select && typeof seconds === 'number') {
        savedWatchdog = seconds;
        const value = String(seconds);
        select.value = Array.from(select.options).some(option => option.value === value) ? value : 'custom';
        if (select.value === 'custom') {
          const input = document.getElementById('input-custom-watchdog');
          if (input) input.value = value;
        }
        syncWatchdogTimeoutControls(select.value);
      }
    }

    async function saveAppSettingField(field, value, successMsg = '') {
      const toggle = savedToggleIds[field] && document.getElementById(savedToggleIds[field]);
      const select = field === 'update_channel' ? document.getElementById(updateChannelControlId) : null;
      const watchdog = field === 'watchdog_timeout_sec';
      const theme = field === 'theme_mode';
      const control = toggle || select || (watchdog && document.getElementById('select-watchdog-timeout'));
      const expectedType = watchdog ? 'number' : toggle ? 'boolean' : 'string';
      if (control?.disabled || pendingSettings.has(field)) return false;
      if (theme || watchdog) pendingSettings.add(field);
      if (control) control.disabled = true;
      try {
        let saved = value;
        try {
          const res = await apiFetch('/app-settings', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ [field]: value })
          });
          const data = await res.json().catch(() => null);
          if (!res.ok || (data?.code !== undefined && data.code !== 200)) {
            showToast('설정 저장 실패', 'error', data?.message || '설정 저장에 실패했습니다.');
            return false;
          }
          if (data?.code !== 200) throw new Error('설정 저장 응답을 확인하지 못했습니다.');
          if ((control || theme) && typeof data.settings?.[field] === expectedType) saved = data.settings[field];
        } catch (err) {
          if (!control && !theme) throw err;
          // 응답만 유실됐을 수 있어 이 항목의 저장값만 다시 확인한다.
          const res = await apiFetch('/app-settings', { cache: 'no-store' });
          const data = res.ok && await res.json();
          if (data?.settings_read_failed || data?.code !== 200 || typeof data[field] !== expectedType) throw err;
          saved = data[field];
        }
        if (theme) savedTheme = saved;
        if (control) applySavedDockControls({ [field]: saved });
        if (saved !== value) {
          showToast('설정 저장 실패', 'error', '변경 사항이 저장되지 않았습니다.');
          return false;
        }
        if (successMsg) showToast('설정 저장 완료', 'success', successMsg);
        return true;
      } catch (err) {
        showToast('통신 오류', 'error', control ? '저장 여부를 확인하지 못했습니다. 설정을 다시 열어 확인해 주세요.' : err.message);
        return false;
      } finally {
        pendingSettings.delete(field);
        if (theme) setThemeMode(savedTheme, false);
        if (watchdog) applySavedDockControls({ watchdog_timeout_sec: savedWatchdog });
        if (toggle) toggle.checked = toggle.defaultChecked;
        if (select) select.value = select.dataset.savedValue || 'stable';
        if (control) control.disabled = false;
      }
    }

    function setStreamOptionsLayout(split) {
      const view = document.getElementById('main-view');
      if (view.classList.contains('split-stream-options') === split) return;
      const tools = document.getElementById('stream-title-tools');
      const buttons = document.getElementById('stream-option-buttons');
      const replay = document.getElementById('replay-picker-wrap');
      const focused = document.activeElement;
      if (split) {
        tools.append(replay);
        document.getElementById('stream-title').append(buttons);
      } else {
        buttons.prepend(replay);
        tools.append(buttons);
      }
      view.classList.toggle('split-stream-options', split);
      if (buttons.contains(focused) || replay.contains(focused)) focused.focus({ preventScroll: true });
    }

    async function saveStreamOptionsLayout(input) {
      const split = input.checked;
      input.disabled = true;
      try {
        const saved = await saveAppSettingField('split_stream_options', split);
        if (saved && input.checked === split) setStreamOptionsLayout(split);
      } catch (err) {
        console.warn('[Settings] Failed to save stream options layout:', err);
      } finally {
        input.disabled = false;
        const view = document.getElementById('main-view');
        if (view) input.checked = view.classList.contains('split-stream-options');
      }
    }

    function saveShowViewerCountSetting(checked) {
      return saveAppSettingField('show_viewer_count', checked, checked ? '메인 UI에 시청자 수가 표시됩니다.' : '메인 UI에서 시청자 수가 숨겨집니다.');
    }

    async function saveUpdateChannelSetting(channel) {
      if (!Object.hasOwn(updateChannelHelp, channel)) return;
      await saveAppSettingField('update_channel', channel);
    }

    const MAX_PRESET_NAME_LEN = 10;
    let broadcastPresets = [];
    let activePresetId = null;

    function isPresetModified(preset) {
      if (!preset) return false;
      const curTitle = (document.getElementById('live-title')?.value || '').trim();
      const curCatId = (document.getElementById('category-id')?.value || '').trim();
      const curCatName = (document.getElementById('category-search')?.value || '').trim();
      const curTags = (typeof currentTags !== 'undefined' && Array.isArray(currentTags)) ? currentTags : [];
      const pTags = Array.isArray(preset.tags) ? preset.tags : [];

      if (curTitle !== (preset.title || '').trim()) return true;
      if ((preset.category_id || '').trim()) {
        if (curCatId !== (preset.category_id || '').trim()) return true;
      } else if (curCatName !== (preset.category_name || '').trim()) {
        return true;
      }
      if (curTags.length !== pTags.length) return true;
      return curTags.some((t, idx) => t !== pTags[idx]);
    }

    let presetRequest = 0;
    async function loadBroadcastPresets() {
      const request = ++presetRequest;
      try {
        const res = await apiFetch('/broadcast-presets');
        if (res.ok) {
          const data = await res.json();
          if (request === presetRequest && data.code === 200 && Array.isArray(data.presets)) {
            broadcastPresets = data.presets;
            updatePresetToolbarLabel();
            return true;
          }
        }
      } catch (err) {
        console.warn('[Presets] Failed to load broadcast presets:', err);
      }
    }

    function updatePresetToolbarLabel() {
      const nameEl = document.getElementById('preset-toolbar-name');
      const btnEl = document.getElementById('btn-preset-manage');
      const activePreset = activePresetId ? broadcastPresets.find(p => p.id === activePresetId) : null;
      const modified = activePreset ? isPresetModified(activePreset) : false;

      if (nameEl) {
        nameEl.textContent = activePreset ? `${activePreset.name}${modified ? ' *' : ''}` : '프리셋';
      }
      if (btnEl) {
        btnEl.classList.remove('border-[#243044]', 'border-[#00FFA3]', 'border-amber-400', 'text-[#00FFA3]', 'text-amber-300');
        if (activePreset) {
          btnEl.classList.add(modified ? 'border-amber-400' : 'border-[#00FFA3]', modified ? 'text-amber-300' : 'text-[#00FFA3]');
        } else {
          btnEl.classList.add('border-[#243044]');
        }
      }
    }

    let currentCropImage = null;
    let currentCropObjectUrl = null;
    let cropAspectRatio = '16:9'; // '16:9' | '1:1' | 'free'
    let cropBoxW = 320;
    let cropBoxH = 180;
    let cropZoom = 1.0; // 1.0x (Fill) ~ 3.0x
    let cropPanX = 0;
    let cropPanY = 0;
    let currentBaseScale = 1.0; // 자유 비율 리사이즈 시 이미지 크기 불변 고정용 기본 배율
    let activeCropDrag = null; // null | 'pan' | 'nw' | 'ne' | 'sw' | 'se' | 'n' | 's' | 'w' | 'e'
    let cropDragStart = { mouseX: 0, mouseY: 0, panX: 0, panY: 0, boxW: 0, boxH: 0 };

    let thumbnailRequest = 0;

    let obsThumbnail = null;

    function sendObsThumbnailDecision(id, decision, writer = '') {
      const previousTitle = document.title;
      const eventTitle = '__chzzk_thumbnail_' + decision + ':' + id + (writer ? ':' + writer : '');
      document.title = eventTitle;
      setTimeout(() => {
        if (document.title === eventTitle) document.title = previousTitle;
      }, 120);
    }

    function cancelObsThumbnailCountdown(id, reason) {
      const job = obsThumbnail;
      if (!job || (id !== undefined && id !== job.id)) return;
      obsThumbnail = null;
      clearTimeout(job.timer);
      job.panel.classList.add('hidden');
      document.removeEventListener('keydown', handleObsThumbnailKey, true);
      if (id === undefined) sendObsThumbnailDecision(job.id, 'cancel');
      if (reason) {
        const message = reason === 'scene' ? '장면을 바꿨어요. 다시 캡처해 주세요.' :
          '미리보기를 캡처하지 못했어요. 다시 시도해 주세요.';
        showToast('썸네일 캡처 취소됨', 'warn', message);
      }
    }

    function resetThumbnailAccountState() {
      cancelObsThumbnailCountdown();
      closeThumbnailModal();
    }

    function handleObsThumbnailKey(event) {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopPropagation();
      cancelObsThumbnailCountdown();
    }

    function obsThumbnailTransport(step, job, timeout) {
      const headers = {
        'X-ChzzkDock-Thumbnail-Job': job.id,
        'X-ChzzkDock-Channel': job.channel,
      };
      if (step === 'read') headers['X-ChzzkDock-Thumbnail-Key'] = job.reader;
      return apiFetch('/obs-plugin/thumbnail/' + step, {
        method: 'POST', credentials: 'same-origin', mode: 'same-origin',
        cache: 'no-store', skipSessionCheck: true, redirect: 'error', timeout, headers,
      });
    }

    async function signalObsThumbnailReady(job) {
      if (job.binary && job.channel) {
        try {
          const result = await obsThumbnailTransport('reserve', job, 900);
          if (result.ok) {
            const ticket = await result.json();
            if (/^[0-9a-f]{32}$/.test(ticket?.writer) && /^[0-9a-f]{32}$/.test(ticket?.reader)) {
              job.writer = ticket.writer;
              job.reader = ticket.reader;
            }
          }
        } catch (_) { /* Older or unavailable local transport: use the existing capture path. */ }
      }
      if (obsThumbnail !== job) return;
      if (job.channel !== userChannelId || job.request !== thumbnailRequest) {
        cancelObsThumbnailCountdown();
        return;
      }
      job.ready = true;
      const writer = job.writer;
      delete job.writer;
      sendObsThumbnailDecision(job.id, 'ready', writer);
    }

    function startObsThumbnailCountdown(id, target, seconds = 3, binary = false) {
      if (!/^[0-9a-f]{32}$/.test(id) || obsThumbnail) return;
      if (!Number.isInteger(seconds) || seconds < 0 || seconds > 30 || !['current', 'preview', 'program'].includes(target)) {
        sendObsThumbnailDecision(id, 'cancel');
        return;
      }
      const panel = document.getElementById('obs-thumbnail-countdown');
      const label = target === 'preview' ? '미리보기' : target === 'program' ? '프로그램(송출 화면)' : '현재 미리보기';
      if (!panel || !checkLoginGuard('썸네일 캡처')) {
        sendObsThumbnailDecision(id, 'cancel');
        return;
      }
      if (!document.getElementById('modal-thumbnail')?.classList.contains('hidden')) {
        showToast('썸네일 편집 중', 'info', '편집을 마친 뒤 다시 캡처해 주세요.');
        sendObsThumbnailDecision(id, 'cancel');
        return;
      }
      const job = { id, channel: userChannelId, request: thumbnailRequest, panel, binary: binary === true, ready: false, timer: 0 };
      obsThumbnail = job;
      if (seconds === 0) {
        void signalObsThumbnailReady(job);
        return;
      }
      const number = panel.querySelector('[data-countdown-number]');
      const finishAt = performance.now() + seconds * 1000;
      panel.querySelector('[data-countdown-target]').textContent = label;
      panel.classList.remove('hidden');
      panel.querySelector('button').focus({ preventScroll: true });
      document.addEventListener('keydown', handleObsThumbnailKey, true);
      const tick = () => {
        if (obsThumbnail !== job) return;
        if (job.channel !== userChannelId || job.request !== thumbnailRequest) {
          cancelObsThumbnailCountdown();
          return;
        }
        const remaining = finishAt - performance.now();
        const seconds = Math.max(0, Math.ceil(remaining / 1000));
        number.textContent = seconds ? String(seconds) : '캡처 중';
        if (remaining > 0) {
          sendObsThumbnailDecision(id, 'tick:' + seconds);
          job.timer = setTimeout(tick, remaining - (seconds - 1) * 1000);
        } else {
          void signalObsThumbnailReady(job);
        }
      };
      tick();
    }

    async function receiveObsThumbnailBinary(id) {
      const job = obsThumbnail;
      if (!job?.ready || job.id !== id || !job.reader || job.reading) return;
      job.reading = true;
      let image;
      try {
        const result = await obsThumbnailTransport('read', job, 3000);
        const size = Number(result.headers.get('Content-Length'));
        if (!result.ok || result.headers.get('Content-Type') !== 'image/jpeg' ||
            !Number.isInteger(size) || size < 1 || size > 5 * 1024 * 1024) {
          throw new Error('Invalid thumbnail response');
        }
        image = await result.blob();
        if (image.size !== size) throw new Error('Incomplete thumbnail response');
      } catch (_) {
        if (obsThumbnail === job) cancelObsThumbnailCountdown(id, 'capture');
        return;
      }
      if (obsThumbnail !== job) return;
      cancelObsThumbnailCountdown(id);
      if (job.channel === userChannelId && job.request === thumbnailRequest && checkLoginGuard('썸네일 캡처')) {
        loadThumbnailFile(image);
      }
    }

    function decodeLegacyObsThumbnail(encoded) {
      if (Uint8Array.fromBase64) return Uint8Array.fromBase64(encoded);
      const decoded = atob(encoded);
      const bytes = new Uint8Array(decoded.length);
      for (let i = 0; i < decoded.length; i++) bytes[i] = decoded.charCodeAt(i);
      return bytes;
    }

    function receiveObsThumbnail(id, encoded) {
      if (!obsThumbnail?.ready || id !== obsThumbnail.id) return;
      const { channel, request } = obsThumbnail;
      cancelObsThumbnailCountdown(id);
      if (channel !== userChannelId || request !== thumbnailRequest || !checkLoginGuard('썸네일 캡처')) return;
      if (!encoded || encoded.length > 4 * Math.ceil(5 * 1024 * 1024 / 3)) return;
      try {
        const bytes = decodeLegacyObsThumbnail(encoded);
        loadThumbnailFile(new Blob([bytes], { type: 'image/jpeg' }));
      } catch (_) {
        showToast('썸네일 오류', 'warn', '미리보기를 다시 캡처해 주세요.');
      }
    }

    function editThumbnail() {
      if (safeHttpUrl(currentLiveSetting.defaultThumbnailImageUrl || '')) openThumbnailModal();
      else triggerThumbnailFileInput();
    }

    async function openThumbnailModal() {
      if (!checkLoginGuard('방송 썸네일 관리')) return;

      const modal = document.getElementById('modal-thumbnail');
      if (!modal) return;

      const request = ++thumbnailRequest;
      const loadThumbToCrop = (url) => {
        const isCurrent = () => request === thumbnailRequest && initialChannel === userChannelId &&
          (url || '') === (currentLiveSetting.defaultThumbnailImageUrl || '');
        const safeUrl = safeHttpUrl(url);
        if (safeUrl) {
          const img = new Image();
          img.crossOrigin = 'anonymous';
          img.onload = () => {
            if (isCurrent()) startThumbnailCrop(img);
          };
          img.onerror = () => {
            if (isCurrent()) resetThumbnailModalToEmpty();
          };
          img.src = safeUrl;
        } else {
          resetThumbnailModalToEmpty();
        }
      };

      const initialThumb = currentLiveSetting.defaultThumbnailImageUrl || '';
      const initialChannel = userChannelId;
      loadThumbToCrop(initialThumb);
      modal.classList.remove('hidden');
      if (document.getElementById('btn-thumbnail')?.classList.contains('border-dirty')) return;

      try {
        const res = await chzzkApi.getBroadcast();
        if (res.ok) {
          const data = await res.json();
          const content = data ? (data.content || data) : null;
          if (content && request === thumbnailRequest && initialChannel === userChannelId && initialThumb === (currentLiveSetting.defaultThumbnailImageUrl || '') && !currentCropObjectUrl) {
            const latestThumb = content.defaultThumbnailImageUrl || null;
            if (latestThumb !== currentLiveSetting.defaultThumbnailImageUrl) {
              currentLiveSetting.defaultThumbnailImageUrl = latestThumb;
              if (savedBroadcastBaseline) savedBroadcastBaseline.thumbnail = latestThumb || '';
              updateThumbnailToolbarButton();
              if (!modal.classList.contains('hidden')) {
                loadThumbToCrop(latestThumb);
              }
            }
          }
        }
      } catch (_) {}
    }

    function releaseThumbnailCropResources() {
      if (currentCropObjectUrl) {
        URL.revokeObjectURL(currentCropObjectUrl);
        currentCropObjectUrl = null;
      }
      currentCropImage = null;
      activeCropDrag = null;
      unbindCropWindowListeners();
      const cropImg = document.getElementById('thumb-crop-img');
      if (cropImg) {
        cropImg.src = '';
        cropImg.classList.add('hidden');
      }
    }

    function resetThumbnailModalToEmpty() {
      releaseThumbnailCropResources();
      currentBaseScale = 1.0;
      const box = document.getElementById('thumb-crop-box');
      const emptyEl = document.getElementById('thumb-empty-placeholder');
      const controls = document.getElementById('thumb-crop-controls');

      if (box) box.style.display = 'none';
      if (emptyEl) emptyEl.classList.remove('hidden');
      if (controls) controls.classList.add('opacity-40', 'pointer-events-none');
    }

    function closeThumbnailModal() {
      thumbnailRequest++;
      const modal = document.getElementById('modal-thumbnail');
      if (modal) modal.classList.add('hidden');
      releaseThumbnailCropResources();
    }

    function triggerThumbnailFileInput() {
      if (!checkLoginGuard('썸네일 등록')) return;
      const input = document.getElementById('thumbnail-file-input');
      if (input) {
        input.value = '';
        input.click();
      }
    }

    function deleteCurrentThumbnail() {
      thumbnailRequest++;
      currentLiveSetting.defaultThumbnailImageUrl = null;
      resetThumbnailModalToEmpty();
      updateThumbnailToolbarButton();
      checkBroadcastStateDirty();
      showToast('썸네일 삭제', 'info', '썸네일이 제거되었습니다. 하단의 [적용]을 누르면 반영됩니다.');
    }

    function loadThumbnailFile(file, clearInputEl = null) {
      if (!file) return;

      if (file.size > 5 * 1024 * 1024) {
        showToast('용량 초과', 'warn', '이미지 파일 크기는 5MB 이하여야 합니다.');
        if (clearInputEl) clearInputEl.value = '';
        return;
      }

      const allowedExts = ['png', 'pjp', 'jfif', 'jpe', 'pjpeg', 'jpeg', 'jpg', 'gif', 'bmp', 'webp'];
      const ext = ((file.name || '').split('.').pop() || '').toLowerCase();
      const isMimeImage = typeof file.type === 'string' && file.type.startsWith('image/');
      if (!allowedExts.includes(ext) && !isMimeImage) {
        showToast('형식 오류', 'warn', '지원되지 않는 이미지 파일 형식입니다.');
        if (clearInputEl) clearInputEl.value = '';
        return;
      }

      releaseThumbnailCropResources();
      const request = ++thumbnailRequest;
      const channel = userChannelId;
      const objectUrl = URL.createObjectURL(file);
      currentCropObjectUrl = objectUrl;
      const img = new Image();
      img.onload = () => {
        if (request !== thumbnailRequest || channel !== userChannelId || currentCropObjectUrl !== objectUrl) {
          URL.revokeObjectURL(objectUrl);
          return;
        }
        document.getElementById('modal-thumbnail').classList.remove('hidden');
        startThumbnailCrop(img);
      };
      img.onerror = () => {
        showToast('이미지 오류', 'warn', '손상되었거나 읽을 수 없는 이미지 파일입니다.');
        if (currentCropObjectUrl === objectUrl) currentCropObjectUrl = null;
        URL.revokeObjectURL(objectUrl);
        if (clearInputEl) clearInputEl.value = '';
      };
      img.src = objectUrl;
    }

    function handleThumbnailFileSelect(e) {
      const file = e.target.files && e.target.files[0];
      loadThumbnailFile(file, e.target);
    }

    async function pasteThumbnailFromClipboard() {
      if (!checkLoginGuard('썸네일 붙여넣기')) return;
      const request = thumbnailRequest;
      const channel = userChannelId;
      const paste = blob => {
        if (!blob.type.startsWith('image/')) return;
        if (request === thumbnailRequest && channel === userChannelId) loadThumbnailFile(blob);
      };
      try {
        const res = await chzzkApi.getClipboardImage();
        if (res.ok) {
          const blob = await res.blob();
          if (blob?.size) {
            paste(blob);
            return;
          }
        }
      } catch (_) {}

      if (navigator.clipboard && typeof navigator.clipboard.read === 'function') {
        try {
          const items = await navigator.clipboard.read();
          for (const item of items) {
            const imgType = item.types.find(t => t.startsWith('image/'));
            if (imgType) {
              const blob = await item.getType(imgType);
              paste(blob);
              return;
            }
          }
          return;
        } catch (_) {}
      }
      showToast('붙여넣기 안내', 'info', 'Ctrl+V를 눌러 클립보드 이미지를 붙여넣어 주세요.');
    }

    document.addEventListener('paste', (e) => {
      const modal = document.getElementById('modal-thumbnail');
      if (!modal || e.defaultPrevented || e.target?.closest?.('input, textarea, [contenteditable="true"]')) return;
      if (modal.classList.contains('hidden')) {
        const button = document.getElementById('btn-thumbnail');
        if (!button?.getClientRects().length || button.closest('[inert]') ||
            document.querySelector('.settings-panel.open, [id^="modal-"]:not(.hidden), dialog[open]')) return;
      }
      const items = e.clipboardData?.items;
      if (!items) return;
      for (const item of items) {
        if (item.type && item.type.startsWith('image/')) {
          const file = item.getAsFile();
          if (file) {
            if (!checkLoginGuard('썸네일 붙여넣기')) return;
            e.preventDefault();
            loadThumbnailFile(file);
            return;
          }
        }
      }
    });

    function startThumbnailCrop(img) {
      currentCropImage = img;

      const emptyEl = document.getElementById('thumb-empty-placeholder');
      const cropImg = document.getElementById('thumb-crop-img');
      const box = document.getElementById('thumb-crop-box');
      const controls = document.getElementById('thumb-crop-controls');

      if (emptyEl) emptyEl.classList.add('hidden');
      if (controls) controls.classList.remove('opacity-40', 'pointer-events-none');

      if (cropImg && box) {
        cropImg.src = img.src;
        cropImg.classList.remove('hidden');
        box.style.display = 'block';

        setCropAspectRatio('16:9');
        initCropBoxInteractions();
      }
    }

    function getCropScaleInfo() {
      const natW = (currentCropImage && currentCropImage.naturalWidth) || 1;
      const natH = (currentCropImage && currentCropImage.naturalHeight) || 1;

      // 자유 비율에서 박스만 조절할 때 원본 이미지 배율을 유지한다.
      if (!currentBaseScale || currentBaseScale <= 0) {
        currentBaseScale = Math.max(cropBoxW / natW, cropBoxH / natH);
      }
      const baseScale = currentBaseScale;
      const currentScale = baseScale * cropZoom;
      const renderedW = Math.round(natW * currentScale);
      const renderedH = Math.round(natH * currentScale);

      return {
        natW,
        natH,
        currentScale,
        renderedW,
        renderedH,
        minPanX: cropBoxW - renderedW, // 음수 또는 0
        minPanY: cropBoxH - renderedH // 음수 또는 0
      };
    }

    function clampCropPan() {
      const info = getCropScaleInfo();
      cropPanX = Math.min(0, Math.max(info.minPanX, cropPanX));
      cropPanY = Math.min(0, Math.max(info.minPanY, cropPanY));
    }

    function applyCropTransform() {
      if (!currentCropImage) return;
      const info = getCropScaleInfo();
      const cropImg = document.getElementById('thumb-crop-img');
      const box = document.getElementById('thumb-crop-box');
      const stage = document.getElementById('thumb-stage-container');
      if (!box || !cropImg || !stage) return;

      const stageW = stage.clientWidth || 320;
      const stageH = stage.clientHeight || 220;

      cropBoxW = Math.min(cropBoxW, Math.max(60, stageW - 8));
      cropBoxH = Math.min(cropBoxH, Math.max(60, stageH - 8));

      const boxLeft = Math.round(Math.max(0, (stageW - cropBoxW) / 2));
      const boxTop = Math.round(Math.max(0, (stageH - cropBoxH) / 2));

      box.style.width = `${cropBoxW}px`;
      box.style.height = `${cropBoxH}px`;
      box.style.left = `${boxLeft}px`;
      box.style.top = `${boxTop}px`;

      cropImg.style.width = `${info.renderedW}px`;
      cropImg.style.height = `${info.renderedH}px`;
      cropImg.style.left = '0px';
      cropImg.style.top = '0px';
      cropImg.style.transform = `translate(${boxLeft + cropPanX}px, ${boxTop + cropPanY}px)`;
    }

    function resetCropFillPosition() {
      cropZoom = 1.0;
      const zoomSlider = document.getElementById('thumb-crop-zoom');
      const zoomLabel = document.getElementById('thumb-crop-zoom-label');
      if (zoomSlider) zoomSlider.value = 1;
      if (zoomLabel) zoomLabel.textContent = '1.0x';

      const info = getCropScaleInfo();
      cropPanX = Math.round((cropBoxW - info.renderedW) / 2);
      cropPanY = Math.round((cropBoxH - info.renderedH) / 2);
      clampCropPan();
      applyCropTransform();
    }

    function onCropZoomSliderChange(val) {
      const prevZoom = cropZoom;
      cropZoom = Math.max(1.0, Math.min(3.0, parseFloat(val) || 1.0));
      const zoomLabel = document.getElementById('thumb-crop-zoom-label');
      if (zoomLabel) zoomLabel.textContent = `${cropZoom.toFixed(1)}x`;

      // 줌 변경 시 박스 중심 기준으로 Pan 보정
      const zoomRatio = cropZoom / prevZoom;
      cropPanX = (cropPanX - cropBoxW / 2) * zoomRatio + cropBoxW / 2;
      cropPanY = (cropPanY - cropBoxH / 2) * zoomRatio + cropBoxH / 2;

      clampCropPan();
      applyCropTransform();
    }

    function setCropAspectRatio(ratio) {
      cropAspectRatio = ratio;
      const select = document.getElementById('thumb-crop-ratio');
      if (select) select.value = ratio;
      const box = document.getElementById('thumb-crop-box');
      const stage = document.getElementById('thumb-stage-container');

      const stageW = (stage && stage.clientWidth) ? stage.clientWidth : 320;
      const stageH = (stage && stage.clientHeight) ? stage.clientHeight : 220;

      const natW = currentCropImage?.naturalWidth || 16;
      const natH = currentCropImage?.naturalHeight || 9;
      if (ratio === '16:9') {
        let targetW = Math.min(320, stageW - 12);
        let targetH = Math.round(targetW * 9 / 16);
        if (targetH > stageH - 12) {
          targetH = stageH - 12;
          targetW = Math.round(targetH * 16 / 9);
        }
        cropBoxW = targetW;
        cropBoxH = targetH;
      } else if (ratio === '1:1') {
        const side = Math.min(200, Math.min(stageW - 12, stageH - 12));
        cropBoxW = side;
        cropBoxH = side;
      } else {
        // 네 가장자리에 조절 핸들이 보일 여백만 남긴다.
        const fit = Math.min(Math.max(1, stageW - 8) / natW, Math.max(1, stageH - 8) / natH);
        cropBoxW = natW * fit;
        cropBoxH = natH * fit;
      }
      currentBaseScale = Math.max(cropBoxW / natW, cropBoxH / natH);

      // 자유 모드에서만 리사이즈 핸들 노출
      if (box) {
        const sideHandles = box.querySelectorAll('.crop-handle');
        sideHandles.forEach(h => {
          h.style.display = (ratio === 'free') ? 'block' : 'none';
        });
      }

      resetCropFillPosition();
    }

    function handleCropWindowMouseMove(e) {
      if (!activeCropDrag) return;

      const dx = e.clientX - cropDragStart.mouseX;
      const dy = e.clientY - cropDragStart.mouseY;

      if (activeCropDrag === 'pan') {
        cropPanX = cropDragStart.panX + dx;
        cropPanY = cropDragStart.panY + dy;
        clampCropPan();
        applyCropTransform();
      } else if (cropAspectRatio === 'free') {
        // 자유 비율 핸들 리사이즈 (이미지 크기는 고정 유지하고 박스만 조절)
        const stage = document.getElementById('thumb-stage-container');
        const stageW = (stage && stage.clientWidth) ? stage.clientWidth : 320;
        const stageH = (stage && stage.clientHeight) ? stage.clientHeight : 220;
        const info = getCropScaleInfo();
        const minSize = 60;
        const maxW = Math.max(1, Math.min(info.renderedW, stageW - 8));
        const maxH = Math.max(1, Math.min(info.renderedH, stageH - 8));

        let newW = cropDragStart.boxW;
        let newH = cropDragStart.boxH;

        if (activeCropDrag.includes('e')) newW = Math.min(maxW, Math.max(minSize, cropDragStart.boxW + dx));
        if (activeCropDrag.includes('w')) newW = Math.min(maxW, Math.max(minSize, cropDragStart.boxW - dx));
        if (activeCropDrag.includes('s')) newH = Math.min(maxH, Math.max(minSize, cropDragStart.boxH + dy));
        if (activeCropDrag.includes('n')) newH = Math.min(maxH, Math.max(minSize, cropDragStart.boxH - dy));

        cropBoxW = Math.round(newW);
        cropBoxH = Math.round(newH);
        clampCropPan();
        applyCropTransform();
      }
    }

    function handleCropWindowMouseUp() {
      activeCropDrag = null;
    }

    let cropWindowListenersBound = false;
    function bindCropWindowListeners() {
      if (cropWindowListenersBound) return;
      window.addEventListener('mousemove', handleCropWindowMouseMove);
      window.addEventListener('mouseup', handleCropWindowMouseUp);
      cropWindowListenersBound = true;
    }

    function unbindCropWindowListeners() {
      if (!cropWindowListenersBound) return;
      window.removeEventListener('mousemove', handleCropWindowMouseMove);
      window.removeEventListener('mouseup', handleCropWindowMouseUp);
      cropWindowListenersBound = false;
    }

    function initCropBoxInteractions() {
      bindCropWindowListeners();
      const stage = document.getElementById('thumb-stage-container');
      const box = document.getElementById('thumb-crop-box');
      if (!stage || !box || box._hasInteractions) return;
      box._hasInteractions = true;
      box.addEventListener('keydown', e => {
        const delta = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
        if (!currentCropImage || !delta || e.ctrlKey || e.altKey || e.metaKey) return;
        e.preventDefault();
        const step = e.shiftKey ? 10 : 1;
        cropPanX += delta[0] * step;
        cropPanY += delta[1] * step;
        clampCropPan();
        applyCropTransform();
      });

      stage.addEventListener('mousedown', (e) => {
        if (e.target.closest('#thumb-crop-box')) return;
        e.preventDefault();
        activeCropDrag = 'pan';
        cropDragStart = {
          mouseX: e.clientX,
          mouseY: e.clientY,
          panX: cropPanX,
          panY: cropPanY,
          boxW: cropBoxW,
          boxH: cropBoxH
        };
      });

      stage.addEventListener('wheel', (e) => {
        e.preventDefault();
        const delta = e.deltaY < 0 ? 0.1 : -0.1;
        const nextZoom = Math.max(1.0, Math.min(3.0, cropZoom + delta));
        const slider = document.getElementById('thumb-crop-zoom');
        if (slider) slider.value = nextZoom;
        onCropZoomSliderChange(nextZoom);
      }, { passive: false });

      box.addEventListener('mousedown', (e) => {
        e.preventDefault();
        e.stopPropagation();
        const handle = e.target.getAttribute('data-handle');
        activeCropDrag = handle || 'pan';
        cropDragStart = {
          mouseX: e.clientX,
          mouseY: e.clientY,
          panX: cropPanX,
          panY: cropPanY,
          boxW: cropBoxW,
          boxH: cropBoxH
        };
      });
    }

    async function confirmThumbnailCrop() {
      if (!currentCropImage) {
        showToast('알림', 'warn', '등록된 이미지가 없습니다. 이미지를 먼저 선택해주세요.');
        return;
      }

      const info = getCropScaleInfo();
      const request = thumbnailRequest;
      const channel = userChannelId;
      const btnApply = document.getElementById('btn-apply-crop');
      const spinner = document.getElementById('thumb-upload-spinner');
      const textSpan = document.getElementById('thumb-apply-text');

      if (btnApply) btnApply.disabled = true;
      if (spinner) spinner.classList.remove('hidden');
      const prevText = textSpan ? textSpan.textContent : '';
      if (textSpan) textSpan.textContent = '업로드 중...';

      try {
        const natW = info.natW;
        const natH = info.natH;
        const scale = info.currentScale;

        // 화면에 보이는 박스 기준 원본 이미지 소스 사각형 계산
        const srcX = Math.max(0, Math.min(natW - 1, Math.round(-cropPanX / scale)));
        const srcY = Math.max(0, Math.min(natH - 1, Math.round(-cropPanY / scale)));
        const srcW = Math.max(1, Math.min(natW - srcX, Math.round(cropBoxW / scale)));
        const srcH = Math.max(1, Math.min(natH - srcY, Math.round(cropBoxH / scale)));

        let outW = 1280;
        let outH = 720;
        let outFileName = 'thumbnail_1280x720.jpg';

        if (cropAspectRatio === '1:1') {
          outW = 1080;
          outH = 1080;
          outFileName = 'thumbnail_1080x1080.jpg';
        } else if (cropAspectRatio === 'free') {
          const scaleToFit = Math.min(Math.max(1, 640 / srcW), 1920 / Math.max(srcW, srcH));
          outW = Math.max(1, Math.round(srcW * scaleToFit));
          outH = Math.max(1, Math.round(srcH * scaleToFit));
          outFileName = 'thumbnail_custom.jpg';
        }

        const offCanvas = document.createElement('canvas');
        offCanvas.width = outW;
        offCanvas.height = outH;
        const offCtx = offCanvas.getContext('2d');

        offCtx.drawImage(currentCropImage, srcX, srcY, srcW, srcH, 0, 0, outW, outH);

        const blob = await new Promise((resolve) => offCanvas.toBlob(resolve, 'image/jpeg', 0.92));
        offCanvas.width = 0;
        offCanvas.height = 0;
        if (!blob) throw new Error('이미지 변환에 실패했습니다.');

        const formData = new FormData();
        formData.append('file', blob, outFileName);

        if (request !== thumbnailRequest || channel !== userChannelId) return;
        const uploadRes = await apiFetch('/upload-thumbnail', {
          method: 'POST',
          body: formData
        });

        const uploadData = await uploadRes.json();
        if (request !== thumbnailRequest || channel !== userChannelId) return;
        if (!uploadRes.ok || uploadData.code !== 200 || !uploadData.imageUrl) {
          throw new Error(uploadData.message || '썸네일 업로드에 실패했습니다.');
        }

        currentLiveSetting.defaultThumbnailImageUrl = uploadData.imageUrl;
        updateThumbnailToolbarButton();
        checkBroadcastStateDirty();
        closeThumbnailModal();
        showToast('썸네일 준비 완료', 'success', '새 썸네일이 준비되었습니다. 하단의 [적용]을 누르면 치지직에 반영됩니다.');
      } catch (err) {
        console.error('[Thumbnail] Crop/Upload error:', err);
        showToast('썸네일 처리 실패', 'error', err.message || '오류가 발생했습니다.');
      } finally {
        if (btnApply) btnApply.disabled = false;
        if (spinner) spinner.classList.add('hidden');
        if (textSpan) textSpan.textContent = prevText || '편집 완료';
      }
    }

    let presetReturnFocus;
    function keepPresetFocus(event) {
      if (event.key !== 'Tab') return;
      const controls = [...event.currentTarget.querySelectorAll('button:enabled, input:enabled, [tabindex="0"]')]
        .filter(el => el.getClientRects().length);
      const first = controls[0], last = controls.at(-1);
      if (first && event.target === (event.shiftKey ? first : last)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      }
    }

    async function openPresetLoadModal() {
      const modal = document.getElementById('modal-preset-load');
      const slotEl = document.getElementById('load-modal-slot-count');
      if (!modal) return;

      const opener = document.activeElement;
      if (!await loadBroadcastPresets()) {
        showToast('프리셋 조회 실패', 'error', '목록을 다시 열어 주세요.');
        return;
      }
      presetReturnFocus = opener;

      if (slotEl) {
        slotEl.textContent = `${broadcastPresets.length}개`;
        slotEl.className = 'text-[9.5px] px-1.5 py-0.2 rounded bg-[#161F2E] text-slate-400 font-mono border border-[#243044]';
      }

      renderPresetLoadList();
      modal.classList.remove('hidden');
      modal.addEventListener('keydown', keepPresetFocus);
      document.getElementById('input-save-new-name')?.focus();
    }

    function closePresetLoadModal() {
      const modal = document.getElementById('modal-preset-load');
      modal?.classList.add('hidden');
      modal?.removeEventListener('keydown', keepPresetFocus);
      if (presetReturnFocus?.isConnected) presetReturnFocus.focus();
      presetReturnFocus = null;
    }

    function renderPresetLoadList() {
      const listEl = document.getElementById('preset-load-list');
      if (!listEl) return;

      listEl.replaceChildren();
      if (broadcastPresets.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'py-6 px-3 text-center rounded-lg bg-[#0E131A] border border-dashed border-[#1E2738] space-y-2';
        const icon = document.createElement('span');
        icon.className = 'text-2xl select-none';
        icon.textContent = '📋';
        const title = document.createElement('div');
        title.className = 'text-xs text-slate-300 font-medium';
        title.textContent = '저장된 방송 프리셋이 없습니다.';
        const hint = document.createElement('div');
        hint.className = 'text-[10.5px] text-slate-500';
        hint.textContent = '현재 방송 정보 설정을 [💾 저장] 버튼을 눌러 등록해 보세요.';
        empty.append(icon, title, hint);
        listEl.appendChild(empty);
        return;
      }

      broadcastPresets.forEach(preset => {
        const isActive = (preset.id === activePresetId);
        const modified = isActive ? isPresetModified(preset) : false;
        const card = document.createElement('div');
        const borderStyle = isActive
          ? (modified
            ? 'border-amber-400 border-l-[3.5px] shadow-[0_0_10px_rgba(251,191,36,0.12)]'
            : 'border-[#00FFA3] border-l-[3.5px] shadow-[0_0_10px_rgba(0,255,163,0.12)]')
          : 'border-[#1E2738] hover:border-[#2A374E]';
        card.className = `preset-card ${isActive ? "current" : ""} p-2.5 rounded-lg border transition-all space-y-1.5 bg-[#0E131A] ${borderStyle}`;

        const statusBadge = isActive
          ? (modified
            ? domEl('span', { className: 'text-[9px] px-1.5 py-0.2 rounded font-bold bg-amber-500/20 text-amber-300 border border-amber-400/50', text: '✏️ 수정됨' })
            : domEl('span', { className: 'text-[9px] px-1.5 py-0.2 rounded font-bold bg-[#00FFA3]/20 text-[#00FFA3] border border-[#00FFA3]/40', text: '✓ 적용 중' }))
          : null;

        const applyBtnEl = isActive && !modified
          ? domEl('button', {
              type: 'button',
              disabled: true,
              className: 'flex-1 py-1 rounded bg-[#00FFA3]/10 border border-[#00FFA3]/35 text-[#00FFA3] text-xs font-bold cursor-default flex items-center justify-center gap-1 opacity-80',
              text: '✓ 현재 적용됨'
            })
          : domEl('button', {
              type: 'button',
              className: 'flex-1 py-1 rounded preset-secondary hover:bg-[#00FFA3] hover:text-black border border-[#243044] hover:border-[#00FFA3] text-slate-200 text-xs font-semibold transition-all cursor-pointer flex items-center justify-center gap-1',
              on: { click: () => applyPresetFromModal(preset.id) }
            },
              domEl('span', { text: isActive ? '↺' : '📥' }),
              ' ',
              domEl('span', { text: isActive ? '원래대로' : '적용' })
            );

        const owBtnClass = (isActive && modified)
          ? 'px-2 py-1 rounded bg-amber-500/20 hover:bg-amber-500/30 border border-amber-400/60 text-amber-300 text-xs font-bold transition-colors cursor-pointer flex items-center gap-1'
          : 'px-2 py-1 rounded preset-secondary hover:bg-[#1E2738] border border-[#243044] text-slate-300 text-xs font-medium transition-colors cursor-pointer flex items-center gap-1';

        card.replaceChildren(
          domEl('div', { className: 'flex items-center justify-between' },
            domEl('div', { className: 'flex items-center gap-1.5 min-w-0' },
              domEl('span', { className: 'font-bold text-xs text-white truncate max-w-[140px]', text: preset.name }),
              statusBadge
            ),
            domEl('div', { className: 'flex items-center gap-1 shrink-0' },
              domEl('button', {
                type: 'button',
                className: 'px-1.5 py-0.5 rounded text-[10px] preset-secondary hover:bg-[#1E2738] text-slate-300 hover:text-white border border-[#243044] cursor-pointer',
                title: '프리셋 이름 변경',
                text: '✏️',
                on: { click: () => promptRenamePreset(preset.id) }
              }),
              domEl('button', {
                type: 'button',
                className: 'px-1.5 py-0.5 rounded text-[10px] preset-secondary hover:bg-rose-950/80 text-slate-400 hover:text-rose-300 border border-[#243044] hover:border-rose-800/50 cursor-pointer',
                title: '프리셋 삭제',
                text: '🗑️',
                on: { click: () => requestDeletePreset(preset.id) }
              })
            )
          ),
          domEl('div', { id: `rename-box-${preset.id}`, className: 'hidden flex items-center gap-1 pt-0.5' },
            domEl('input', {
              id: `rename-input-${preset.id}`,
              type: 'text',
              maxLength: 10,
              value: preset.name || '',
              className: 'chzzk-input text-xs !py-0.5 flex-1'
            }),
            domEl('button', {
              type: 'button',
              className: 'px-2 py-0.5 rounded bg-[#00FFA3] text-black text-[11px] font-bold cursor-pointer',
              text: '확인',
              on: { click: () => submitRenamePreset(preset.id) }
            }),
            domEl('button', {
              type: 'button',
              className: 'px-2 py-0.5 rounded preset-secondary text-slate-300 text-[11px] cursor-pointer',
              text: '취소',
              on: { click: () => cancelRenamePreset(preset.id) }
            })
          ),
          domEl('div', { className: 'text-[11px] text-slate-300 truncate font-medium', text: preset.title || '' }),
          domEl('div', { className: 'flex items-center gap-1.5 text-[10px] flex-wrap' },
            domEl('span', {
              className: 'text-[#00FFA3] bg-[#00FFA3]/10 px-1 py-0.2 rounded border border-[#00FFA3]/20 font-medium',
              text: preset.category_name || '카테고리 없음'
            }),
            ...(preset.tags || []).map(t => domEl('span', { className: 'text-slate-400 preset-secondary px-1 py-0.2 rounded', text: `#${t}` }))
          ),
          domEl('div', { className: 'pt-0.5 flex items-center gap-1' },
            applyBtnEl,
            domEl('button', {
              type: 'button',
              className: owBtnClass,
              title: '현재 설정을 이 프리셋에 덮어쓰기',
              on: { click: () => overwritePresetDirect(preset.id) }
            },
              domEl('span', { text: '🔄' }),
              ' ',
              domEl('span', { text: '덮어쓰기' })
            )
          )
        );
        listEl.appendChild(card);
      });
    }

    function promptRenamePreset(id) {
      const box = document.getElementById(`rename-box-${id}`);
      if (!box) return;
      const isHidden = box.classList.contains('hidden');
      box.classList.toggle('hidden', !isHidden);
      if (isHidden) {
        const input = document.getElementById(`rename-input-${id}`);
        if (input) setTimeout(() => input.focus(), 50);
      }
    }

    function cancelRenamePreset(id) {
      const box = document.getElementById(`rename-box-${id}`);
      if (box) box.classList.add('hidden');
    }

    function readCurrentPresetBroadcastFields() {
      const title = (document.getElementById('live-title')?.value || '').trim();
      const category_name = (document.getElementById('category-search')?.value || '').trim();
      const category_id = (document.getElementById('category-id')?.value || '').trim();
      const category_type = (document.getElementById('category-type')?.value || '').trim();
      if (!title) {
        showToast('저장 불가', 'warn', '방송 제목을 먼저 입력해 주세요.');
        return null;
      }
      if (currentTags.length > 5) {
        showToast('태그 초과', 'warn', '태그는 최대 5개까지만 등록할 수 있습니다.');
        return null;
      }
      return {
        title,
        category_id,
        category_type,
        category_name,
        tags: [...currentTags]
      };
    }

    async function persistBroadcastPresets(nextPresets, { nextActiveId, onSuccess, errorTitle = '저장 실패', errorFallback = '프리셋 저장 중 오류가 발생했습니다.', parseServerError = true } = {}) {
      try {
        const res = await apiFetch('/save-broadcast-presets', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ base: broadcastPresets, presets: nextPresets })
        });
        if (res.ok) {
          const saved = await res.json();
          broadcastPresets = saved.presets;
          document.getElementById('load-modal-slot-count').textContent = broadcastPresets.length + '개';
          if (nextActiveId !== undefined) activePresetId = nextActiveId;
          if (typeof onSuccess === 'function') onSuccess();
          updatePresetToolbarLabel();
          renderPresetLoadList();
          return true;
        }
        const data = parseServerError || res.status === 409 ? await res.json().catch(() => ({})) : {};
        showToast(errorTitle, 'error', data.message || errorFallback);
      } catch (err) {
        showToast(errorTitle, 'error', err.message);
      }
      return false;
    }

    async function submitRenamePreset(id) {
      const input = document.getElementById(`rename-input-${id}`);
      if (!input) return;
      const newName = input.value.trim();

      if (!newName) {
        showToast('수정 오류', 'warn', '프리셋 이름을 입력해 주세요.');
        return;
      }
      if (newName.length > MAX_PRESET_NAME_LEN) {
        showToast('수정 오류', 'warn', `프리셋 이름은 최대 ${MAX_PRESET_NAME_LEN}자까지 가능합니다.`);
        return;
      }
      if (broadcastPresets.some(p => p.id !== id && p.name === newName)) {
        showToast('수정 오류', 'warn', '이미 같은 이름의 프리셋이 존재합니다.');
        return;
      }

      const target = broadcastPresets.find(p => p.id === id);
      if (!target) return;
      const nextPresets = broadcastPresets.map(p => (p.id === id ? { ...p, name: newName } : p));
      await persistBroadcastPresets(nextPresets, {
        errorFallback: '프리셋 이름 저장에 실패했습니다.',
        parseServerError: false,
        onSuccess: () => showToast('프리셋 이름 변경', 'success', `'${newName}'(으)로 이름이 변경되었습니다.`)
      });
    }

    async function requestDeletePreset(id) {
      const target = broadcastPresets.find(p => p.id === id);
      if (!target) return;

      const ok = await showConfirmModal({
        title: '프리셋 삭제 확인',
        message: `'${target.name}' 프리셋을 정말 삭제하시겠습니까?`,
        submessage: '삭제된 프리셋은 복구할 수 없습니다.',
        confirmText: '삭제',
        cancelText: '취소',
        danger: true,
        icon: '🗑️'
      });
      if (!ok) return;

      const nextPresets = broadcastPresets.filter(p => p.id !== id);
      await persistBroadcastPresets(nextPresets, {
        nextActiveId: activePresetId === id ? null : undefined,
        errorTitle: '삭제 실패',
        parseServerError: false,
        onSuccess: () => showToast('프리셋 삭제 완료', 'info', `'${target.name}' 프리셋이 삭제되었습니다.`)
      });
    }

    function applyPresetFromModal(id) {
      applyPreset(id);
      closePresetLoadModal();
    }

    function applyPreset(id) {
      const target = broadcastPresets.find(p => p.id === id);
      if (!target) return;

      activePresetId = id;

      const elTitle = document.getElementById('live-title');
      const elCatSearch = document.getElementById('category-search');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      const elCatClear = document.getElementById('category-clear');
      const catEditable = !!(elCatSearch && !elCatSearch.disabled);
      const snapshotPresetFields = () => ({
        title: (elTitle ? elTitle.value : '').trim(),
        categoryId: catEditable ? (elCatId ? elCatId.value : '').trim() : '',
        categoryType: catEditable ? (elCatType ? elCatType.value : '').trim() : '',
        categoryName: catEditable ? elCatSearch.value.trim() : '',
        tags: (typeof currentTags !== 'undefined' && Array.isArray(currentTags) ? currentTags : []).slice().sort().join(',')
      });
      const beforePreset = snapshotPresetFields();

      if (elTitle) {
        elTitle.value = target.title || '';
        if (typeof syncLiveTitleUI === 'function') syncLiveTitleUI(elTitle.value.length);
        flashElement(elTitle);
      }

      // 같이보기가 고정한 카테고리와 태그는 프리셋으로 덮지 않는다.
      if (catEditable) {
        elCatSearch.value = target.category_name || '';
        elCatSearch.dataset.confirmedValue = target.category_name || '';
        elCatSearch.dataset.confirmedId = target.category_id || '';
        if (elCatId) elCatId.value = target.category_id || '';
        if (elCatType) elCatType.value = target.category_type || '';
        if (elCatClear) elCatClear.style.display = (target.category_id || target.category_name) ? 'block' : 'none';
        if (typeof updateCategoryFavoriteToggleUI === 'function') updateCategoryFavoriteToggleUI();
        if (typeof dropsSelectionRevision === 'number') dropsSelectionRevision++;
        if (typeof clearDropsSelection === 'function') {
          clearDropsSelection();
          if (typeof updateDropsBadgeUI === 'function') updateDropsBadgeUI();
        }
        if (typeof checkCategoryDropsSupport === 'function' && (target.category_id || target.category_name)) {
          checkCategoryDropsSupport(target.category_name || '', target.category_id || '');
        }
        flashElement(elCatSearch);
      }

      currentTags = Array.isArray(target.tags) ? [...target.tags] : [];
      renderTags();
      const tagContainer = document.getElementById('tag-container');
      if (tagContainer) flashElement(tagContainer);

      const afterPreset = snapshotPresetFields();
      const presetChanged = Object.keys(beforePreset).some(k => beforePreset[k] !== afterPreset[k]);
      const formDirty = checkBroadcastStateDirty();
      updatePresetToolbarLabel();
      const applyBtnLabel = (document.getElementById('save-text')?.textContent || '').trim() || '변경사항 적용';
      const detail = !presetChanged
        ? `'${target.name}' 프리셋은 현재 설정과 같습니다.`
        : formDirty
          ? `'${target.name}' 설정을 불러왔습니다. 내용을 확인한 뒤 하단의 '${applyBtnLabel}'을 누르세요.`
          : `'${target.name}' 설정을 불러왔습니다. 현재 저장된 방송 설정과 같습니다.`;
      showToast('프리셋 불러오기 완료', 'info', detail);
    }

    function flashElement(el) {
      if (!el) return;
      el.classList.add('pulse-feedback');
      setTimeout(() => el.classList.remove('pulse-feedback'), 400);
    }

    async function saveNewPresetQuick() {
      const nameInput = document.getElementById('input-save-new-name');
      const name = nameInput ? nameInput.value.trim() : '';

      if (!name) {
        showToast('이름 필요', 'warn', '프리셋 이름을 입력해 주세요 (최대 10자).');
        if (nameInput) nameInput.focus();
        return;
      }
      if (name.length > MAX_PRESET_NAME_LEN) {
        showToast('이름 길이 초과', 'warn', `프리셋 이름은 최대 ${MAX_PRESET_NAME_LEN}자까지 가능합니다.`);
        return;
      }
      if (broadcastPresets.some(p => p.name === name)) {
        showToast('중복 이름', 'warn', '이미 같은 이름의 프리셋이 존재합니다.');
        return;
      }

      const fields = readCurrentPresetBroadcastFields();
      if (!fields) return;

      const newPreset = {
        id: 'preset_' + Date.now(),
        name,
        ...fields
      };

      const nextPresets = [...broadcastPresets, newPreset];
      await persistBroadcastPresets(nextPresets, {
        nextActiveId: newPreset.id,
        onSuccess: () => {
          if (nameInput) nameInput.value = '';
          showToast('프리셋 등록 완료', 'success', `'${name}' 프리셋이 저장되었습니다!`);
        }
      });
    }

    async function overwritePresetDirect(targetId) {
      const target = broadcastPresets.find(p => p.id === targetId);
      if (!target) {
        showToast('덮어쓰기 오류', 'warn', '대상 프리셋을 찾을 수 없습니다.');
        return;
      }

      const fields = readCurrentPresetBroadcastFields();
      if (!fields) return;

      const ok = await showConfirmModal({
        title: '프리셋 덮어쓰기 확인',
        message: `'${target.name}' 프리셋을 현재 방송 설정으로 덮어쓰시겠습니까?`,
        submessage: '제목, 카테고리, 태그가 현재 입력값으로 즉시 갱신됩니다.',
        confirmText: '덮어쓰기',
        cancelText: '취소',
        danger: false,
        icon: '🔄'
      });
      if (!ok) return;

      const updatedPreset = {
        ...target,
        ...fields
      };
      const nextPresets = broadcastPresets.map(p => (p.id === targetId ? updatedPreset : p));

      await persistBroadcastPresets(nextPresets, {
        nextActiveId: target.id,
        onSuccess: () => showToast('프리셋 덮어쓰기 완료', 'success', `'${target.name}' 프리셋이 현재 설정으로 갱신되었습니다!`)
      });
    }

    let cachedUpdateInfo = null;
    let updatePollTimer = null;
    let isCheckingUpdate = false;
    let recheckUpdateChannel = false;
    let isUpdateInProgress = false;
    let isPollingUpdateStatus = false;
    let updateRestartWaitStart = 0;
    let updateStatusLostAt = 0;
    const UPDATE_RESTART_TIMEOUT_MS = 90000;

    function renderUpdateVersion(version) {
      const value = document.getElementById('label-update-status');
      const channel = document.getElementById('update-channel');
      if (!value || !channel) return;
      if (version) value.textContent = version;
      const prerelease = value.textContent.trim().split('+')[0].split('-')[1];
      channel.dataset.channel = prerelease ? 'beta' : 'stable';
      channel.textContent = !prerelease ? '안정' : /^rc/i.test(prerelease) ? 'RC' : /^alpha/i.test(prerelease) ? '알파' : '베타';
      channel.hidden = false;
    }

    renderUpdateVersion();

    function renderUpdateActions(info) {
      cachedUpdateInfo = info;
      renderUpdateVersion(info.current_version);
      const notice = document.getElementById('update-availability');
      if (notice) {
        notice.textContent = info.unavailable_reason || '';
        notice.classList.toggle('hidden', !notice.textContent);
      }
      document.getElementById('btn-check-update')?.classList.toggle('hidden', info.has_update);
      document.getElementById('btn-force-update')?.classList.toggle('hidden', info.has_update || !info.can_force_install);
      document.getElementById('btn-run-update')?.classList.toggle('hidden', !info.has_update);
      const label = document.getElementById('label-run-update');
      if (label && info.has_update) label.textContent = info.latest_version + ' 업데이트';
    }

    async function checkForUpdate(manual = false, channelChanged = false) {
      if (channelChanged) {
        if (!isUpdateInProgress && (cachedUpdateInfo?.has_update || cachedUpdateInfo?.can_force_install)) {
          closeUpdateModal();
          renderUpdateActions({ current_version: cachedUpdateInfo.current_version, has_update: false });
        }
        recheckUpdateChannel = isCheckingUpdate;
      }
      if (isCheckingUpdate) return;
      isCheckingUpdate = true;

      const btnCheck = document.getElementById('btn-check-update');
      if (btnCheck) {
        btnCheck.disabled = true;
        if (manual) {
          btnCheck.textContent = '확인 중…';
        }
      }

      try {
        if (!isUpdateInProgress) {
          const status = await apiFetch('/update-status', { timeout: 2000, skipSessionCheck: true }).catch(() => null);
          const data = status?.ok ? await status.json().catch(() => null) : null;
          const p = data?.progress;
          if (p?.active && p.target_version && !isUpdateInProgress) {
            renderUpdateActions({ current_version: data.version, latest_version: p.target_version,
              update_channel: p.update_channel, can_force_install: p.force, has_update: !p.force });
            isUpdateInProgress = true;
            openUpdateModal(true);
            renderDownloadProgress(p);
            updatePollTimer = setInterval(pollUpdateStatusOnce, 500);
            return;
          }
        }
        const res = await apiFetch(`/check-update?force=${manual ? 'true' : 'false'}`);
        if (recheckUpdateChannel) return;
        if (!res.ok) {
          if (manual) {
            showToast('업데이트 확인 실패', 'error', '서버 통신에 실패했습니다.');
          } else {
            console.warn('[Updater] Silent startup check failed with HTTP status:', res.status);
          }
          return;
        }
        const data = await res.json();
        if (recheckUpdateChannel) return;
        if (data.code === 200 && data.info) {
          if (isUpdateInProgress) return;
          renderUpdateActions(data.info);
          if (data.info.unavailable_reason) return;
          if (data.info.should_prompt) openUpdateModal();
          if (manual && !data.info.has_update) {
            showToast('✅ 최신 버전 사용 중', 'info', `현재 최신 버전(${data.info.current_version})을 사용하고 있습니다.`);
          }
        } else if (manual) {
          showToast('업데이트 확인 안내', 'warn', data.message || '최신 버전을 확인할 수 없습니다.');
        } else {
          console.warn('[Updater] Silent startup check returned non-200 code:', data.message);
        }
      } catch (err) {
        if (recheckUpdateChannel) return;
        if (manual) {
          showToast('업데이트 확인 오류', 'error', err.message);
        } else {
          console.warn('[Updater] Silent startup check network exception:', err.message);
        }
      } finally {
        isCheckingUpdate = false;
        if (btnCheck) {
          btnCheck.disabled = false;
          btnCheck.textContent = '업데이트 확인';
        }
        if (recheckUpdateChannel) {
          recheckUpdateChannel = false;
          void checkForUpdate(true);
        }
      }
    }

    async function skipCurrentUpdateVersion() {
      const version = cachedUpdateInfo?.latest_version;
      if (!version || !await saveAppSettingField('skip_update_version', version)) return;
      if (!isUpdateInProgress && version === cachedUpdateInfo?.latest_version) closeUpdateModal();
      showToast('업데이트 건너뛰기', 'info', version + ' 버전 알림을 건너뜁니다.');
    }

    async function disableAutoCheckUpdateFromModal() {
      if (!await saveAppSettingField('auto_check_update', false)) return;
      if (!isUpdateInProgress) closeUpdateModal();
      showToast('자동 업데이트 확인 정지', 'info', '앞으로 자동 확인을 건너뜁니다. 설정에서 언제든 다시 켤 수 있습니다.');
    }

    function resetUpdaterState() {
      if (updatePollTimer) {
        clearInterval(updatePollTimer);
        updatePollTimer = null;
      }
      isUpdateInProgress = false;
      isPollingUpdateStatus = false;
      updateRestartWaitStart = 0;
      updateStatusLostAt = 0;
    }

    function makeUpdateNoticeNodes(icon, boldText, bodyText) {
      const b = document.createElement('b');
      b.textContent = boldText;
      return [document.createTextNode(icon + ' '), b, document.createElement('br'), document.createTextNode(bodyText)];
    }

    function setUpdateProgressUI({ percent, status, pulse = true, tone = 'emerald', size, speed, cancelText, noticeContent, noticeTone = 'emerald' } = {}) {
      const progressBar = document.getElementById('update-progress-bar');
      const percentText = document.getElementById('update-percent-text');
      const statusText = document.getElementById('update-status-text');
      const sizeDetail = document.getElementById('update-size-detail');
      const speedDetail = document.getElementById('update-speed-detail');
      const cancelBtn = document.getElementById('btn-update-cancel');
      const noticeBox = document.getElementById('update-notice-box');
      const noticeMsg = document.getElementById('update-notice-msg');

      if (percent !== undefined) {
        if (progressBar) progressBar.style.width = `${percent}%`;
        if (percentText) percentText.textContent = `${percent}%`;
      }
      if (status !== undefined && statusText) {
        const dotColor = tone === 'amber' ? 'bg-amber-400' : 'bg-[#00FFA3]';
        const dotPulse = pulse ? ' animate-pulse' : '';
        const dot = document.createElement('span');
        dot.className = `w-1.5 h-1.5 rounded-full ${dotColor}${dotPulse}`;
        statusText.replaceChildren(dot, document.createTextNode(' ' + status));
      }
      if (size !== undefined && sizeDetail) sizeDetail.textContent = size;
      if (speed !== undefined && speedDetail) speedDetail.textContent = speed;
      if (cancelText !== undefined && cancelBtn) cancelBtn.textContent = cancelText;
      if (noticeBox && noticeMsg) {
        if (noticeContent === null) {
          noticeBox.classList.add('hidden');
        } else if (noticeContent !== undefined) {
          const boxTone = noticeTone === 'amber'
            ? 'bg-amber-500/10 border-amber-500/30'
            : 'bg-[#00FFA3]/10 border-[#00FFA3]/30';
          noticeBox.classList.remove('hidden');
          noticeBox.className = `p-2.5 rounded-lg ${boxTone} border text-[11px] text-slate-200 leading-relaxed`;
          if (Array.isArray(noticeContent)) {
            noticeMsg.replaceChildren(...noticeContent);
          } else if (typeof Node !== 'undefined' && noticeContent instanceof Node) {
            noticeMsg.replaceChildren(noticeContent);
          } else {
            noticeMsg.textContent = String(noticeContent);
          }
        }
      }
    }

    function resetUpdateProgressUI() {
      setUpdateProgressUI({
        percent: 0,
        status: '업데이트 파일 수신 중…',
        pulse: true,
        size: '0.0 MB / 0.0 MB',
        speed: '대기 중...',
        cancelText: '백그라운드에서 진행',
        noticeContent: null
      });
    }

    function resetUpdateModalToPrompt(errorMessage = '') {
      resetUpdaterState();
      resetUpdateProgressUI();
      const channel = document.getElementById(updateChannelControlId)?.dataset.savedValue;
      if (channel && cachedUpdateInfo?.update_channel && channel !== cachedUpdateInfo.update_channel) {
        void checkForUpdate(true, true);
        return;
      }
      if (cachedUpdateInfo) {
        cachedUpdateInfo.already_downloaded = false;
        cachedUpdateInfo.last_error = errorMessage || '';
      }
      if (typeof openUpdateModal === 'function') openUpdateModal(false);
    }

    function startUpdateDownload() {
      if (isUpdateInProgress) {
        if (typeof openUpdateModal === 'function') openUpdateModal(true);
        return;
      }
      openUpdateModal(true);
      executeInstall(cachedUpdateInfo?.can_force_install === true);
    }

    function completeUpdateAndReload(targetVersion) {
      resetUpdaterState();
      setUpdateProgressUI({
        percent: 100,
        status: '업데이트 완료! 화면 새로고침 중...',
        pulse: false,
        noticeContent: makeUpdateNoticeNodes('🎉', '새 버전으로 업데이트가 완료되었습니다.', '잠시 후 화면이 자동으로 새로고침됩니다.')
      });

      try {
        sessionStorage.setItem('chzzk_just_updated_version', targetVersion || cachedUpdateInfo?.latest_version || '');
      } catch (_) {}

      setTimeout(() => {
        window.location.reload();
      }, 250);
    }

    function handleUpdateRestartWait() {
      if (!updateRestartWaitStart) updateRestartWaitStart = Date.now();

      if (Date.now() - updateRestartWaitStart > UPDATE_RESTART_TIMEOUT_MS) {
        resetUpdaterState();
        setUpdateProgressUI({
          percent: 100,
          status: '재시작 대기 시간 초과 (수동 새로고침 필요)',
          pulse: false,
          tone: 'amber',
          speed: '확인 시간 초과',
          cancelText: '닫기',
          noticeTone: 'amber',
          noticeContent: makeUpdateNoticeNodes('⚠️', '새 버전 재시작 자동 확인 시간이 초과되었습니다.', '새 버전이 시작되었다면 페이지를 수동으로 새로고침해 주세요.')
        });
        showToast('새로고침 대기 시간 초과', 'warn', '새 버전이 시작된 후 페이지를 수동으로 새로고침해 주세요.');
        return;
      }

      setUpdateProgressUI({
        percent: 100,
        status: '새 버전 적용 및 재시작 대기 중…',
        pulse: true,
        speed: '업데이트 진행 중',
        noticeContent: makeUpdateNoticeNodes('✨', '다운로드가 완료되었습니다.', '새 버전이 시작되면 화면이 자동으로 새로고침됩니다.')
      });
    }

    function renderDownloadProgress(p) {
      const size = p.total > 0
        ? `${(p.received / (1024 * 1024)).toFixed(1)} MB / ${(p.total / (1024 * 1024)).toFixed(1)} MB`
        : undefined;
      const speed = p.speed_bps > 0
        ? `~ ${(p.speed_bps / (1024 * 1024)).toFixed(1)} MB/s`
        : '대기 중...';
      setUpdateProgressUI({
        percent: p.percent,
        status: p.percent >= 100 ? '무결성 검증 및 업데이트 준비 중…' : cachedUpdateInfo.latest_version + ' 다운로드 중…',
        pulse: true,
        size,
        speed,
        noticeContent: null
      });
    }

    function handleUpdateStatusUnavailable() {
      if (updateRestartWaitStart) return handleUpdateRestartWait();
      if (!updateStatusLostAt) updateStatusLostAt = Date.now();
      const expired = Date.now() - updateStatusLostAt > UPDATE_RESTART_TIMEOUT_MS;
      setUpdateProgressUI({
        status: expired ? '진행률 확인 시간 초과' : '진행률 연결 확인 중…',
        tone: 'amber',
        pulse: !expired,
        speed: expired ? '연결 확인 필요' : '다시 연결 중…',
        noticeTone: 'amber',
        noticeContent: expired ? '진행 상태를 확인하지 못했습니다. 독을 새로고침하고 앱 버전을 확인해 주세요.' : null,
        cancelText: expired ? '닫기' : undefined
      });
      if (expired) {
        resetUpdaterState();
        showToast('진행률 확인 시간 초과', 'warn', '독을 새로고침하고 앱 버전을 확인해 주세요.');
      }
    }

    async function pollUpdateStatusOnce() {
      if (isPollingUpdateStatus || !isUpdateInProgress) return;
      isPollingUpdateStatus = true;
      try {
        let res = await apiFetch('/update-status', { timeout: 2000, skipSessionCheck: true });
        if (res.status === 403) {
          // 재시작된 새 서버는 세션 쿠키가 새로 발급되므로 / 응답으로 쿠키를 갱신한 뒤 재확인한다.
          const refreshed = await fetch('/', { cache: 'no-store', signal: AbortSignal.timeout(2000) });
          void refreshed.body?.cancel?.();
          if (!refreshed.ok) return handleUpdateStatusUnavailable();
          res = await apiFetch('/update-status', { timeout: 2000, skipSessionCheck: true });
        }
        if (!res.ok) return handleUpdateStatusUnavailable();
        const data = await res.json();
        const p = data?.progress;
        if (!p || (data.code !== undefined && data.code !== 200)) return handleUpdateStatusUnavailable();
        if (p.error) {
          resetUpdateModalToPrompt(p.error);
          showToast('업데이트 실패', 'error', p.error);
          return;
        }

        if (p.done && p.force) {
          resetUpdaterState();
          closeUpdateModal();
          showToast('일반 설치 창을 열었어요.', 'info', '설치 창에서 계속 진행해 주세요.');
          return;
        }
        if (p.done === true) return handleUpdateRestartWait();
        if (p.active === true && Number.isFinite(p.percent) && p.percent >= 0 && p.percent <= 100) {
          updateRestartWaitStart = 0;
          updateStatusLostAt = 0;
          renderDownloadProgress(p);
          return;
        }

        // 재시작 중 done 응답을 놓쳐도 새 서버의 목표 버전이 확인되면 완료로 처리한다.
        const normVer = v => String(v || '').trim().replace(/^v/i, '');
        const target = normVer(cachedUpdateInfo?.latest_version);
        if (p.active === false && p.done === false && target && normVer(data.version) === target) {
          completeUpdateAndReload(data.version);
          return;
        }
        handleUpdateStatusUnavailable();
      } catch (err) {
        handleUpdateStatusUnavailable();
      } finally {
        isPollingUpdateStatus = false;
      }
    }

    async function executeInstall(force = false) {
      if (isUpdateInProgress) return openUpdateModal(true);
      if (!cachedUpdateInfo?.latest_version || !cachedUpdateInfo?.update_channel) return;
      resetUpdaterState();
      resetUpdateProgressUI();
      if (cachedUpdateInfo) cachedUpdateInfo.last_error = '';
      document.getElementById('update-error-box')?.classList.add('hidden');
      isUpdateInProgress = true;

      setUpdateProgressUI({ status: '최신 버전 확인 중…' });

      try {
        const headers = {
          'X-Update-Version': cachedUpdateInfo.latest_version,
          'X-Update-Channel': cachedUpdateInfo.update_channel
        };
        if (force) headers['X-Update-Force'] = '1';
        const res = await apiFetch('/execute-update', {
          method: 'POST',
          headers
        });
        const execData = await res.json().catch(() => ({}));
        if (res.status === 409 && (execData.info?.has_update || (force && execData.info?.can_force_install))) {
          resetUpdaterState();
          resetUpdateProgressUI();
          renderUpdateActions(execData.info);
          if (force) closeUpdateModal();
          else openUpdateModal(false);
          showToast('업데이트 대상 변경', 'warn', execData.message);
          return;
        }
        if (!res.ok) {
          throw new Error(execData.message || '업데이트 실행 요청 실패');
        }

        renderUpdateActions(execData.info);
        if (!execData.info.has_update && !(force && execData.info.can_force_install)) {
          resetUpdaterState();
          closeUpdateModal();
          if (execData.info.unavailable_reason) {
            showToast('업데이트 안내', 'warn', execData.info.unavailable_reason);
            return;
          }
          showToast('최신 버전을 사용 중입니다.', 'info');
          return;
        }
        openUpdateModal(true);
        setUpdateProgressUI({ status: execData.info.latest_version + ' 다운로드 중…' });
        updatePollTimer = setInterval(pollUpdateStatusOnce, 500);
      } catch (err) {
        resetUpdateModalToPrompt(err.message);
        showToast('업데이트 시작 실패', 'error', err.message);
      }
    }

    function canLinkObsPlugin(plugin) {
      return plugin?.supported === true && !plugin.install_blocked;
    }

    function obsConnectIntroMode(status) {
      if (status?.code !== 200 || status.error) return '';
      const plugin = status.plugin;
      if (status.detected === false && status.path === '' && plugin === null) return 'folder';
      if (status.detected !== true || !status.path || !canLinkObsPlugin(plugin) ||
          plugin.linked || plugin.installed || plugin.upgrade_required || plugin.warning) return '';
      return 'connect';
    }

    function showObsConnectIntro([settings, status]) {
      if (document.hidden || settings?.obs_connect_intro_hidden !== false ||
          settings.obs_connect_intro_snoozed || status !== currentObsStatus) return;
      const mode = obsConnectIntroMode(status);
      if (!mode) return;
      const intro = document.getElementById('obs-connect-intro');
      intro.dataset.action = mode;
      if (mode === 'folder') {
        document.getElementById('obs-connect-intro-message').textContent = 'OBS를 찾지 못했어요.';
        document.getElementById('obs-connect-intro-action').textContent = '폴더 선택';
      }
      intro.hidden = false;
    }

    async function dismissObsConnectIntro(button) {
      const optOut = document.getElementById('obs-connect-intro-opt-out');
      const field = optOut.checked ? 'obs_connect_intro_hidden' : 'obs_connect_intro_snoozed';
      button.disabled = optOut.disabled = true;
      if (await saveAppSettingField(field, true)) document.getElementById('obs-connect-intro').hidden = true;
      button.disabled = optOut.disabled = false;
    }

    function openObsConnectSettings() {
      const intro = document.getElementById('obs-connect-intro');
      intro.hidden = true;
      switchSettingsTab('general');
      toggleSettings();
      document.getElementById('settings-scroll').scrollTop = 0;
      document.getElementById('tab-btn-general').focus({ preventScroll: true });
      if (intro.dataset.action === 'folder') return linkObsPlugin(true);
    }

    const obsManualHelp = '메뉴 → 소스 URL에서 메인 독 주소를 복사해 OBS의 독 → 사용자 지정 브라우저 독에 추가하세요. 앱은 직접 실행해 주세요.';
    let obsPluginBusy = false;
    let obsStatusRequest = 0;
    let obsStatusRead;
    let obsLegacyWarningPath = '';

    function renderOBSLegacyWarning(path, collections) {
      if (!Array.isArray(collections) || !collections.length) return false;
      obsLegacyWarningPath = path;
      document.getElementById('obs-legacy-collections').replaceChildren(...collections.map(name => {
        const li = document.createElement('li');
        li.textContent = name;
        return li;
      }));
      updateObsPluginUI();
      document.getElementById('obs-legacy-heading').focus();
      return true;
    }

    function dismissOBSLegacyWarning() {
      obsLegacyWarningPath = '';
      updateObsPluginUI();
      document.getElementById('btn-obs-script-action').focus();
    }

    function updateObsPluginUI() {
      const btn = document.getElementById('btn-obs-script-action');
      const browse = document.getElementById('obs-folder-change');
      const status = document.getElementById('obs-script-status');
      const nextStep = document.getElementById('obs-script-next-step');
      const pathInfo = document.getElementById('obs-script-path-info');
      const warningBox = document.getElementById('obs-script-warning-box');
      if (!btn || !status || !nextStep) return;

      const { path, plugin, error, approval_cancelled: cancelled, obs_running: obsRunning } = currentObsStatus;
      const heading = document.getElementById('obs-script-heading');
      const supported = !!path && canLinkObsPlugin(plugin);
      const linked = supported && plugin.linked === true;
      const upgrading = supported && plugin.upgrade_required === true;
      const changing = supported && !upgrading && !linked && plugin.installed && !!plugin.linked_executable;
      const intro = document.getElementById('obs-connect-intro');
      if (!intro.hidden && intro.dataset.action !== obsConnectIntroMode(currentObsStatus)) intro.hidden = true;
      if (obsLegacyWarningPath && obsLegacyWarningPath !== path) obsLegacyWarningPath = '';
      const legacyWarning = supported && obsLegacyWarningPath === path;
      document.getElementById('obs-legacy-warning').hidden = !legacyWarning;
      document.getElementById('obs-legacy-retry').disabled = obsPluginBusy;
      document.getElementById('obs-legacy-later').disabled = obsPluginBusy;
      btn.hidden = !supported || (linked && !upgrading && !currentObsStatus.draft) || legacyWarning;
      btn.disabled = btn.hidden || obsPluginBusy;
      btn.textContent = linked && !upgrading && currentObsStatus.draft ? '선택한 폴더 저장' : changing ? '연결 변경' : upgrading ? 'OBS 플러그인 업데이트' : supported && !plugin.installed ? 'OBS 플러그인 설치' : '연결';
      document.getElementById('obs-link-paths').hidden = !changing;
      document.getElementById('obs-link-current').textContent = changing ? plugin.linked_executable : '';
      document.getElementById('obs-link-next').textContent = changing ? plugin.executable : '';
      if (browse) {
        browse.disabled = obsPluginBusy;
        browse.textContent = path ? '폴더 변경' : '폴더 선택';
      }
      status.hidden = !linked;
      status.textContent = linked ? (currentObsStatus.draft ? '폴더 저장 전' : '연결 설정 완료') : '';
      status.dataset.state = linked ? 'installed' : 'missing';
      const autoStart = document.getElementById('toggle-obs-auto-start');
      autoStart.checked = linked && plugin.auto_start === true;
      autoStart.disabled = !linked || obsPluginBusy || !!currentObsStatus.draft;
      let title = 'OBS와 함께 독 시작';
      let description = 'OBS를 켜면 치지직 독이 자동으로 열려요.';
      if (cancelled) {
        title = '관리자 승인을 취소했어요';
        description = '연결하려면 Windows 관리자 승인이 필요해요.';
      } else if (obsRunning) {
        title = 'OBS 종료 필요';
        description = 'OBS를 닫고 다시 연결해 주세요.';
      } else if (!path) {
        if (error) title = 'OBS 연결 확인 필요';
        description = error ? '' : 'OBS를 찾지 못했어요.';
      } else if (!supported) {
        title = 'OBS 연결 확인 필요';
        description = obsManualHelp;
      } else if (!plugin.installed && !upgrading) {
        description = '처음 연결할 때 OBS 플러그인을 설치해요. 설치 후 자동 시작을 켜거나 끌 수 있어요.';
      } else if (currentObsStatus.draft) {
        description = '선택한 폴더를 아직 저장하지 않았어요. 연결 또는 저장을 완료해 주세요.';
      } else if (linked && !plugin.auto_start) {
        description = '자동 시작이 꺼져 있어요. 앱을 직접 열면 OBS 독이 연결돼요.';
      } else if (linked && currentObsStatus.justLinked) {
        description = 'OBS를 다시 시작해 주세요.';
      } else if (!linked) {
        description = '연결하면 자동 시작을 켜거나 끌 수 있어요.';
      }
      heading.textContent = title;
      heading.dataset.warning = String((!supported && !!(path || error)) || !!cancelled || !!obsRunning);
      nextStep.textContent = description;
      nextStep.hidden = !description;
      if (pathInfo) {
        pathInfo.hidden = !path;
        pathInfo.textContent = path || '';
      }
      if (warningBox) {
        const warning = error || plugin?.warning || '';
        warningBox.textContent = warning;
        warningBox.classList.toggle('hidden', !warning);
      }
    }

    // broadcast.js에서 시작할 때와 설정을 열 때 호출합니다.
    function checkObsScriptStatus() {
      if (obsPluginBusy) return;
      if (obsStatusRead) return obsStatusRead;
      const request = ++obsStatusRequest;
      obsStatusRead = (async () => {
        try {
          const res = await apiFetch('/obs-plugin/status');
          const data = await res.json();
          if (request !== obsStatusRequest) return;
          if (!res.ok || data.code !== 200) throw new Error();
          currentObsStatus = data;
        } catch {
          if (request !== obsStatusRequest) return;
          currentObsStatus = { path: currentObsStatus.path, error: '연결 상태를 확인하지 못했습니다. 설정을 다시 열어 주세요.' };
        }
        updateObsPluginUI();
        return currentObsStatus;
      })().finally(() => { if (request === obsStatusRequest) obsStatusRead = undefined; });
      return obsStatusRead;
    }

    async function setObsAutoStart(enabled) {
      if (obsPluginBusy || !currentObsStatus.plugin?.linked) return;
      obsPluginBusy = true;
      ++obsStatusRequest;
      obsStatusRead = undefined;
      updateObsPluginUI();
      try {
        const res = await apiFetch('/obs-plugin/auto-start', {
          method: 'POST',
          body: JSON.stringify({ custom_dir: currentObsStatus.path, enabled }),
        });
        const data = await res.json();
        if (!res.ok || data.code !== 200) throw new Error(data.message);
        currentObsStatus = data;
      } catch (err) {
        showToast('자동 시작을 변경하지 못했어요', 'error', err.message);
      } finally {
        obsPluginBusy = false;
        updateObsPluginUI();
      }
    }

    async function linkObsPlugin(browse = false) {
      if (obsPluginBusy) return;
      obsPluginBusy = true;
      ++obsStatusRequest;
      obsStatusRead = undefined;
      updateObsPluginUI();
      try {
        if (browse) {
          const res = await apiFetch('/browse-obs-folder', { method: 'POST', timeout: 180000 });
          const selected = await res.json();
          if (!res.ok || selected.code !== 200) throw new Error(selected.message || 'OBS 폴더를 다시 선택해 주세요.');
          if (!selected.cancelled) {
            currentObsStatus = selected;
            obsLegacyWarningPath = '';
          }
          return;
        }
        const { path, plugin } = currentObsStatus;
        if (!path || !canLinkObsPlugin(plugin)) return;

        const upgrade = plugin.upgrade_required === true;
        if (plugin.linked && !upgrade && !currentObsStatus.draft) return;
        const install = !plugin.installed && !upgrade;
        const request = { custom_dir: path, install, upgrade, portable: plugin.portable };
        if (!install && !upgrade) request.expected_linked_executable = plugin.linked_executable || '';
        const precheck = await apiFetch('/obs-plugin/link', {
          method: 'POST', body: JSON.stringify({ ...request, check_only: true }),
        });
        const precheckData = await precheck.json();
        if (renderOBSLegacyWarning(path, precheckData.legacy_collections)) return;
        if (!precheck.ok || precheckData.code !== 200) throw new Error(precheckData.message || 'OBS 연결 상태를 다시 확인해 주세요.');
        obsLegacyWarningPath = '';
        updateObsPluginUI();
        if (install || upgrade) {
          const needsApproval = !plugin.portable;
          const details = document.createElement('details');
          const summary = document.createElement('summary');
          summary.textContent = '경로 확인';
          details.appendChild(summary);
          if (needsApproval) {
            const p = document.createElement('p');
            p.textContent = '개발 버전은 ‘알 수 없는 게시자’로 표시될 수 있어요.';
            details.appendChild(p);
          }
          const addPathRow = (label, value) => {
            details.appendChild(document.createTextNode(label));
            const code = document.createElement('code');
            code.textContent = value;
            details.appendChild(code);
          };
          addPathRow('앱 경로', plugin.executable);
          addPathRow('OBS 폴더', path);
          addPathRow('OBS 플러그인 파일', plugin.dll);
          const confirmed = await showConfirmModal({
            variant: 'obs-connect',
            title: upgrade ? 'OBS 플러그인을 업데이트할까요?' : 'OBS 플러그인을 설치할까요?',
            icon: '',
            message: upgrade
              ? '먼저 OBS를 닫아 주세요. 플러그인만 업데이트하며 연결된 앱과 자동 시작 설정은 그대로예요.'
              : '먼저 OBS를 닫아 주세요. 다음부터 OBS를 켜면 치지직 독이 함께 열려요.',
            submessage: needsApproval ? 'Windows 관리자 승인 전 앱 경로를 확인하세요. 다르거나 확실하지 않으면 취소하세요.' : '',
            content: details,
            confirmText: upgrade ? '업데이트' : '설치 및 연결',
            cancelText: '취소',
          });
          if (!confirmed) return;
        }
        currentObsStatus = { ...currentObsStatus, error: '', approval_cancelled: false, obs_running: false };
        updateObsPluginUI();
        const btn = document.getElementById('btn-obs-script-action');
        if (btn) btn.textContent = upgrade ? 'OBS 플러그인 업데이트 중…' : install ? 'OBS 플러그인 설치 중…' : '연결 중…';
        const res = await apiFetch('/obs-plugin/link', {
          method: 'POST',
          timeout: 180000,
          body: JSON.stringify(request)
        });
        const data = await res.json();
        if (renderOBSLegacyWarning(path, data.legacy_collections)) return;
        if (data.approval_cancelled) {
          currentObsStatus.approval_cancelled = true;
          return;
        }
        if (data.obs_running) {
          currentObsStatus.obs_running = true;
          showToast('OBS 종료 필요', 'error', data.message || 'OBS를 닫고 다시 연결해 주세요.');
          return;
        }
        const applied = upgrade ? data.plugin?.installed && data.plugin.upgrade_required === false : data.plugin?.linked;
        if (!res.ok || data.code !== 200 || !applied) throw new Error(data.message || 'OBS 연결 상태를 다시 확인해 주세요.');
        currentObsStatus = { ...data, justLinked: !upgrade };
        showToast(upgrade ? 'OBS 플러그인 업데이트 완료' : install ? 'OBS 플러그인 설치 완료' : '연결 설정 완료', 'success', 'OBS를 다시 시작해 주세요.');
      } catch (err) {
        currentObsStatus.error = err.message;
        showToast('OBS 연결 확인 필요', 'error', err.message);
      } finally {
        obsPluginBusy = false;
        updateObsPluginUI();
      }
    }

    async function loadCategoryFavorites() {
      fetchLivePopularCategories();
      try {
        const res = await apiFetch('/category-favorites');
        if (res.ok) {
          const data = await res.json();
          if (data && Array.isArray(data.favorites)) {
            categoryFavoritesList = data.favorites.map(f => {
              const norm = normalizeCategoryItem(f);
              if (norm.id === 'talk') {
                return {
                  ...f,
                  category_id: 'talk',
                  categoryId: 'talk',
                  id: 'talk',
                  category_name: 'talk',
                  categoryValue: 'talk',
                  category_type: 'ETC',
                  categoryType: 'ETC'
                };
              }
              return f;
            });
          }
        }
      } catch (err) {
        console.warn('카테고리 즐겨찾기 로드 실패:', err);
      }

      updateCategoryFavoriteToggleUI();
    }

    const TALK_POSTER_URL = 'https://ssl.pstatic.net/static/nng/glive/icon/category_poster_talk.png';

    function normalizeCategoryItem(raw) {
      if (!raw) return { id: '', name: '', type: 'GAME', poster: '' };
      let id = raw.category_id || raw.categoryId || raw.id || '';
      let name = raw.category_name || raw.categoryValue || id;
      let type = raw.category_type || raw.categoryType || 'GAME';
      let poster = raw.poster_image_url || raw.posterImageUrl || '';
      if (id.toLowerCase() === 'talk' || name.toLowerCase() === 'talk') {
        id = 'talk';
        name = 'talk';
        type = 'ETC';
        if (!poster) poster = TALK_POSTER_URL;
      }
      return { id, name, type, poster };
    }

    async function saveCategoryFavorites(list) {
      const favorites = list.slice(0, MAX_CATEGORY_FAVORITES);
      try {
        const res = await apiFetch('/save-category-favorites', {
          method: 'POST',
          body: JSON.stringify({ favorites })
        });
        if (!res.ok) throw new Error('즐겨찾기 저장 실패');
        categoryFavoritesList = favorites;
        updateCategoryFavoriteToggleUI();
        return true;
      } catch {
        showToast('즐겨찾기 저장 실패', 'error', '기존 목록을 유지했습니다. 다시 시도해 주세요.');
        return false;
      }
    }

    function isCategoryFavorite(catId) {
      if (!catId) return false;
      const target = catId.toLowerCase() === 'talk' ? 'talk' : catId;
      return (categoryFavoritesList || []).some(f => {
        const norm = normalizeCategoryItem(f);
        if (target === 'talk') return norm.id === 'talk';
        return norm.id === target || norm.name === target;
      });
    }

    async function toggleCategoryFavorite(catItem, event) {
      if (event) {
        event.preventDefault();
        event.stopPropagation();
      }
      if (!catItem) return;
      const { id: catId, name: catVal, type: catType, poster } = normalizeCategoryItem(catItem);
      if (!catId) return;

      let favs = [...(categoryFavoritesList || [])];
      const existingIdx = favs.findIndex(f => normalizeCategoryItem(f).id === catId);

      const isRemoving = existingIdx > -1;
      if (!isRemoving && favs.length >= MAX_CATEGORY_FAVORITES) {
        showToast(`즐겨찾기는 최대 ${MAX_CATEGORY_FAVORITES}개까지 등록 가능합니다.`, 'warn');
        return;
      }

      if (typeof showConfirmModal === 'function') {
        const confirmed = await showConfirmModal({
          title: isRemoving ? '즐겨찾기 해제' : '즐겨찾기 추가',
          message: isRemoving
            ? `'${catVal}' 카테고리를 즐겨찾기에서 해제하시겠습니까?`
            : `'${catVal}' 카테고리를 즐겨찾기에 추가하시겠습니까?`,
          confirmText: isRemoving ? '해제' : '추가',
          cancelText: '취소',
          danger: isRemoving,
          icon: isRemoving ? '☆' : '⭐'
        });
        if (!confirmed) return;
      }

      if (isRemoving) {
        favs.splice(existingIdx, 1);
        if (!await saveCategoryFavorites(favs)) return;
        showToast(`[${catVal}] 즐겨찾기 해제`, 'info');
      } else {
        favs.push({
          category_id: catId,
          category_name: catVal,
          category_type: catType,
          poster_image_url: poster
        });
        if (!await saveCategoryFavorites(favs)) return;
        showToast(`[${catVal}] 즐겨찾기 등록 완료`, 'success');
      }

      const dropdown = document.getElementById('category-dropdown');
      if (dropdown && dropdown.style.display !== 'none') {
        refreshCategoryPicker();
      }
    }

    function toggleCategoryFavoriteRow(catId, catType, catVal, poster, event) {
      if (event) {
        event.stopPropagation();
        event.preventDefault();
      }
      toggleCategoryFavorite({
        categoryId: catId,
        categoryValue: catVal,
        categoryType: catType,
        posterImageUrl: poster
      });
    }

    const CATEGORY_CACHE_TTL_MS = 5000;
    const CATEGORY_CACHE_LIMIT = 200;
    const categoryPosterCache = new Map();

    function cacheCategoryEntry(cache, key, entry, limit) {
      // Keep insertion order aligned with refresh time so pruning stops at the first fresh key.
      cache.delete(key);
      cache.set(key, entry);
      for (const [oldKey, old] of cache) {
        if (cache.size <= limit && entry.ts - old.ts < CATEGORY_CACHE_TTL_MS) break;
        cache.delete(oldKey);
      }
    }

    function rememberCategoryPoster(catId, catVal, poster) {
      const safe = safeHttpUrl(poster || '');
      if (!safe) return;
      const entry = { url: safe, ts: Date.now() };
      if (catId) cacheCategoryEntry(categoryPosterCache, String(catId).toLowerCase(), entry, CATEGORY_CACHE_LIMIT * 2);
      if (catVal) cacheCategoryEntry(categoryPosterCache, String(catVal).toLowerCase(), entry, CATEGORY_CACHE_LIMIT * 2);
    }

    function resolveCategoryPoster(catId, catVal, popList, dropsList) {
      const now = Date.now();
      const keys = [catId, catVal].filter(Boolean).map(k => String(k).toLowerCase());
      for (const k of keys) {
        const hit = categoryPosterCache.get(k);
        if (hit) {
          if (now - hit.ts < CATEGORY_CACHE_TTL_MS) return hit.url;
          categoryPosterCache.delete(k);
        }
      }
      const pools = [
        ...(Array.isArray(popList) ? popList : (typeof livePopularCategories !== 'undefined' && Array.isArray(livePopularCategories) ? livePopularCategories : [])),
        ...(Array.isArray(dropsList) ? dropsList : (typeof activeChannelDrops !== 'undefined' && Array.isArray(activeChannelDrops) ? activeChannelDrops : []))
      ];
      for (const item of pools) {
        if (!item) continue;
        const iId = String(item.categoryId || item.category_id || '').toLowerCase();
        const iVal = String(item.categoryValue || item.category_name || '').toLowerCase();
        const p = safeHttpUrl(item.posterImageUrl || item.poster_image_url || '');
        if (p && keys.some(k => k === iId || k === iVal)) {
          rememberCategoryPoster(item.categoryId || item.category_id, item.categoryValue || item.category_name, p);
          return p;
        }
      }
      return '';
    }

    function toggleCurrentCategoryFavorite(event) {
      if (event) {
        event.preventDefault();
        event.stopPropagation();
      }
      const elId = document.getElementById('category-id');
      const elType = document.getElementById('category-type');
      const elSearch = document.getElementById('category-search');
      const catId = elId ? elId.value : '';
      const catVal = elSearch ? elSearch.value : '';
      const catType = elType ? elType.value : 'ETC';
      if (!catId && !catVal) return;

      toggleCategoryFavorite({
        categoryId: catId || catVal,
        categoryValue: catVal || catId,
        categoryType: catType,
        posterImageUrl: resolveCategoryPoster(catId, catVal)
      });
    }

    let selectedCategoryKey = '';
    let selectedCategoryTimer;
    let selectedCategoryRevision = 0;

    function categoryStatsEnabled() {
      return document.getElementById('toggle-category-stats')?.defaultChecked === true;
    }

    function updateSelectedCategory(reset = false) {
      const image = document.getElementById('selected-category-poster');
      const stats = document.getElementById('selected-category-stats');
      const input = document.getElementById('category-search');
      if (!image || !stats || !input) return;
      const id = document.getElementById('category-id').value;
      const type = document.getElementById('category-type').value;
      const name = input.value.trim();
      const enabled = categoryStatsEnabled();
      const selected = !reset && id && name && (input.disabled || name === input.dataset.confirmedValue || name === id);
      const existingPoster = image.dataset.category === id && !image.hidden ? image.src : '';
      const key = selected ? JSON.stringify([userChannelId, type, id, name, enabled]) : '';
      if (key === selectedCategoryKey) return;
      selectedCategoryKey = key;
      const revision = ++selectedCategoryRevision;
      clearTimeout(selectedCategoryTimer);
      image.hidden = true;
      image.removeAttribute('src');
      applyCategoryRowStats(stats, null);
      if (!selected) return;

      const favorite = categoryFavoritesList.map(normalizeCategoryItem).find(item => item.id === id);
      const poster = resolveCategoryPoster(id, name) || existingPoster || favorite?.poster || (id === 'talk' ? TALK_POSTER_URL : '');
      function showPoster(url) {
        const src = safeHttpUrl(url || '');
        if (!src || revision !== selectedCategoryRevision) return;
        image.dataset.category = id;
        image.src = src;
        image.hidden = false;
      }
      showPoster(poster);

      async function refresh() {
        if (revision !== selectedCategoryRevision) return;
        if (!document.hidden) {
          let data = getCategoryStats(id);
          if (!data) {
            try {
              const response = await chzzkApi.getCategoryStats(type + ':' + id);
              if (response.ok) data = (await response.json()).stats?.[id];
            } catch (_) { /* 다음 주기에 재시도 */ }
            if (revision !== selectedCategoryRevision) return;
            if (data) rememberCategoryStats({ categoryId: id, ...data });
          }
          applyCategoryRowStats(stats, data);
        }
        selectedCategoryTimer = setTimeout(refresh, 30000);
      }
      // 프리셋이나 저장된 방송 설정에는 이미지가 없을 수 있다.
      if (!poster) {
        fetchCategoriesApi(name).then(items => {
          if (revision !== selectedCategoryRevision) return;
          const item = items.find(c => c.categoryId === id);
          if (item) {
            rememberCategoryPoster(id, name, item.posterImageUrl);
            showPoster(item.posterImageUrl);
            rememberCategoryStats(item);
          }
          if (enabled) refresh();
        });
      } else if (enabled) refresh();
    }

    function updateCategoryFavoriteToggleUI() {
      updateSelectedCategory();
      const elToggle = document.getElementById('category-favorite-toggle');
      const elId = document.getElementById('category-id');
      const elSearch = document.getElementById('category-search');
      if (!elToggle) return;

      const catId = elId ? elId.value : '';
      const catVal = elSearch ? elSearch.value : '';
      if (!catId && !catVal) {
        elToggle.style.display = 'none';
        elToggle.classList.remove('is-favorited');
        return;
      }
      elToggle.style.display = 'inline-flex';
      const fav = isCategoryFavorite(catId || catVal);
      elToggle.classList.toggle('is-favorited', fav);
      elToggle.title = fav ? '즐겨찾기 해제' : '즐겨찾기 등록';
    }

    const categoryStatsCache = new Map();

    function rememberCategoryStats(cat) {
      if (!cat || !cat.categoryId || typeof cat.openLiveCount !== 'number') return;
      cacheCategoryEntry(categoryStatsCache, cat.categoryId, {
        openLiveCount: cat.openLiveCount,
        concurrentUserCount: Number(cat.concurrentUserCount || 0),
        ts: Date.now()
      }, CATEGORY_CACHE_LIMIT);
    }

    function getCategoryStats(catId, popList = null) {
      if (!catId) return null;
      const now = Date.now();
      if (categoryStatsCache.has(catId)) {
        const cached = categoryStatsCache.get(catId);
        if (cached && (now - cached.ts < CATEGORY_CACHE_TTL_MS)) return cached;
        categoryStatsCache.delete(catId);
      }
      if (Array.isArray(popList)) {
        const hit = popList.find(c => c && c.categoryId === catId && typeof c.openLiveCount === 'number');
        if (hit) {
          rememberCategoryStats(hit);
          return categoryStatsCache.get(catId);
        }
      }
      return null;
    }

    function formatCompactCatCount(n) {
      const num = Number(n);
      if (!Number.isFinite(num) || num < 0) return '0';
      if (num >= 10000) {
        const man = Math.floor(num / 1000) / 10;
        return (Number.isInteger(man) ? man.toFixed(0) : man.toFixed(1)) + '만';
      }
      return num.toLocaleString('ko-KR');
    }

    function applyCategoryRowStats(subEl, stats) {
      if (!subEl) return;
      if (!categoryStatsEnabled() || typeof stats?.openLiveCount !== 'number') {
        subEl.textContent = '';
        subEl.classList.add('hidden');
        subEl.removeAttribute('title');
        return;
      }
      subEl.classList.remove('hidden');
      const viewers = Number(stats.concurrentUserCount || 0);
      const lives = Number(stats.openLiveCount || 0);
      subEl.setAttribute('title', `시청자 ${viewers.toLocaleString('ko-KR')}명 · 라이브 ${lives.toLocaleString('ko-KR')}개`);
      if (lives > 0) {
        subEl.replaceChildren(
          domEl('span', { className: 'text-slate-400', text: '시청 ' }),
          domEl('strong', { className: 'cat-stat-num', text: formatCompactCatCount(viewers) }),
          domEl('span', { className: 'px-1 text-slate-600', text: '·' }),
          domEl('span', { className: 'text-slate-400', text: '방송 ' }),
          domEl('strong', { className: 'cat-stat-num', text: lives.toLocaleString('ko-KR') })
        );
      } else {
        subEl.replaceChildren(
          domEl('span', { className: 'text-slate-400', text: '현재 방송 없음' })
        );
      }
    }

    function createCategoryRowEl(catType, catId, catVal, poster, dropsCampaignNo, isFav, stats = null) {
      catVal = categoryDisplayName(catVal);
      // 드롭스 실제 진행 여부 검증 (활성 캠페인에 매칭될 때만 🎁 표시)
      const activeDrop = (typeof findActiveDropsCampaign === 'function') ? findActiveDropsCampaign(catId, catVal) : null;
      const verifiedDropsNo = activeDrop ? (activeDrop.campaignNo || dropsCampaignNo) :
        (dropsCampaignNo && typeof activeChannelDrops !== 'undefined' && Array.isArray(activeChannelDrops) && activeChannelDrops.some(c => Number(c.campaignNo) === Number(dropsCampaignNo)) ? dropsCampaignNo : null);
      const safePoster = safeHttpUrl(poster || '');

      const subEl = domEl('div', {
        className: 'text-[9.5px] text-chzzk-muted tabular-nums truncate',
        attrs: {
          'data-cat-stat-row': catId || ''
        }
      });
      applyCategoryRowStats(subEl, stats);

      const row = domEl('div', {
        className: 'category-item flex items-center justify-between',
        attrs: {
          'data-type': catType || '',
          'data-id': catId || '',
          'data-value': catVal || '',
          'data-drops': verifiedDropsNo ? String(verifiedDropsNo) : ''
        },
        on: { click: () => selectCategoryItem(row) }
      },
        domEl('div', { className: 'flex items-center gap-2 min-w-0 flex-1' },
          safePoster
            ? domEl('img', {
                src: safePoster,
                alt: '',
                className: 'w-6 h-6 rounded object-cover flex-shrink-0',
                on: { error: (e) => { e.currentTarget.style.display = 'none'; } }
              })
            : domEl('div', {
                className: 'w-6 h-6 rounded bg-chzzk-border flex items-center justify-center text-[10px] text-chzzk-muted flex-shrink-0',
                text: '🎮'
              }),
          domEl('div', { className: 'min-w-0 flex-1' },
            domEl('div', { className: 'flex items-center gap-1.5' },
              domEl('span', { className: 'text-white text-xs font-medium truncate', text: catVal || '' }),
              verifiedDropsNo ? domEl('span', {
                className: 'text-xs leading-none flex-shrink-0 cursor-default',
                title: `드롭스 활성 (캠페인 #${String(verifiedDropsNo)})`,
                text: '🎁'
              }) : null
            ),
            subEl
          )
        ),
        domEl('button', {
          type: 'button',
          className: `fav-star-btn ${isFav ? 'active' : ''} shrink-0 text-xs`,
          title: isFav ? '즐겨찾기 해제' : '즐겨찾기 추가',
          text: '★',
          on: { click: (event) => toggleCategoryFavoriteRow(catId, catType, catVal, poster || '', event) }
        })
      );
      return row;
    }

    var collapsedCategorySections = {};

    function toggleCategorySection(sectionKey, event) {
      if (event) {
        event.preventDefault();
        event.stopPropagation();
      }
      const nextState = { ...(collapsedCategorySections || {}) };
      const collapsed = !nextState[sectionKey];
      if (collapsed) nextState[sectionKey] = true;
      else delete nextState[sectionKey];
      collapsedCategorySections = nextState;
      if (typeof saveAppSettingField === 'function') {
        saveAppSettingField('collapsed_category_sections', collapsedCategorySections);
      }
      const dropdown = document.getElementById('category-dropdown');
      const body = dropdown?.querySelector?.(`[data-cat-section-body="${sectionKey}"]`);
      const arrow = dropdown?.querySelector?.(`[data-cat-section-arrow="${sectionKey}"]`);
      const header = dropdown?.querySelector?.(`[data-cat-section-toggle="${sectionKey}"]`);
      if (body) body.classList.toggle('hidden', collapsed);
      if (arrow) arrow.textContent = collapsed ? '▸' : '▾';
      if (header) header.setAttribute('aria-expanded', String(!collapsed));
    }

    function createCategorySectionNodes(key, icon, title, colorClass, rowEls, countText = '') {
      const collapsed = !!(collapsedCategorySections || {})[key];
      const toggleBtn = domEl('button', {
        type: 'button',
        className: `w-full px-2.5 py-1 text-[10px] font-bold ${colorClass} bg-[#161F2E] hover:bg-[#1E2738] flex items-center justify-between border-b border-[#1E2738] cursor-pointer select-none transition-colors`,
        attrs: {
          'data-cat-section-toggle': key,
          'aria-expanded': String(!collapsed)
        },
        on: { click: (event) => toggleCategorySection(key, event) }
      },
        domEl('span', { className: 'flex items-center gap-1' }, icon, ' ', domEl('span', { text: title })),
        domEl('span', { className: 'flex items-center gap-1.5 text-slate-400 font-normal' },
          countText ? domEl('span', { text: countText }) : null,
          domEl('span', {
            className: 'text-[9.5px] leading-none',
            attrs: { 'data-cat-section-arrow': key },
            text: collapsed ? '▸' : '▾'
          })
        )
      );
      const bodyDiv = domEl('div', {
        className: collapsed ? 'hidden' : '',
        attrs: { 'data-cat-section-body': key }
      }, ...rowEls);
      return [toggleBtn, bodyDiv];
    }

    async function renderFavoritesDropdown() {
      const dropdown = document.getElementById('category-dropdown');
      if (!dropdown) return;
      const seq = ++categorySearchSeq;
      const favs = (categoryFavoritesList || []).map(normalizeCategoryItem);
      const currentId = document.getElementById('category-id')?.value;
      const currentName = document.getElementById('category-search')?.value.trim();
      const seenIds = new Set(favs.flatMap(f => [f.id, f.name]));
      if (currentId) {
        seenIds.add(currentId);
        if (currentName) seenIds.add(currentName);
      }
      const nodes = [];
      const missingStatTargets = [];

      const noneRow = domEl('button', {
        type: 'button',
        className: 'category-item category-clear-row',
        text: '없음',
        attrs: { 'data-type': '', 'data-id': '', 'data-value': '', 'data-drops': '' },
        on: { click: () => selectCategoryItem(noneRow) }
      });
      const favoriteRows = favs.filter(f => f.id !== currentId).map(({id, name, type, poster}) => {
        const src = poster || resolveCategoryPoster(id, name) || (id === 'talk' ? TALK_POSTER_URL : '');
        const stats = getCategoryStats(id, livePopularCategories);
        if (!stats && id && type) missingStatTargets.push(type + ':' + id);
        return createCategoryRowEl(type, id, name, src, null, true, stats);
      });
      if (favoriteRows.length) {
        nodes.push(domEl('div', {className: 'category-picker-heading', text: '즐겨찾기'}), ...favoriteRows);
      }
      nodes.push(noneRow);
      dropdown.replaceChildren(...nodes);
      dropdown.style.display = 'block';
      nodes.length = 0;

      const [popList, dropsList] = await Promise.all([
        livePopularCategories?.length ? livePopularCategories : fetchLivePopularCategories(),
        !activeChannelDrops.length && userChannelId ? fetchChannelDropsCampaigns() : activeChannelDrops,
      ]);
      if (seq !== categorySearchSeq || dropdown.style.display !== 'block' || categoryPickerQuery()) return;
      if (Array.isArray(popList)) popList.forEach(rememberCategoryStats);

      const recommendations = (popList || [])
        .filter(c => c && !seenIds.has(c.categoryId) && !seenIds.has(c.categoryValue))
        .slice(0, 5);
      if (recommendations.length > 0) {
        const recRows = recommendations.map(c => {
          rememberCategoryPoster(c.categoryId, c.categoryValue, c.posterImageUrl);
          rememberCategoryStats(c);
          return createCategoryRowEl(c.categoryType, c.categoryId, c.categoryValue, c.posterImageUrl, c.dropsCampaignNo, false, c);
        });
        nodes.push(...createCategorySectionNodes('recommended', '🔥', '추천 카테고리', 'text-slate-400', recRows));
      }

      // 드롭스 진행 중 목록 (백엔드 /chzzkdock/drops/campaigns에서 정제·중복 제거된 목록 직접 렌더링)
      const otherDrops = Array.isArray(dropsList) ? dropsList.filter(d => d.categoryId !== currentId) : [];
      if (otherDrops.length) {
        const dropRows = otherDrops.map(d => {
          const dropPoster = d.posterImageUrl || resolveCategoryPoster(d.categoryId, d.categoryValue, popList, dropsList);
          const stats = getCategoryStats(d.categoryId, popList);
          if (!stats && d.categoryId) {
            missingStatTargets.push(`${d.categoryType || 'GAME'}:${d.categoryId}`);
          }
          return createCategoryRowEl(d.categoryType || 'GAME', d.categoryId, d.categoryValue, dropPoster, d.campaignNo || null, isCategoryFavorite(d.categoryId || d.categoryValue), stats);
        });
        nodes.push(...createCategorySectionNodes('drops', '🎁', '드롭스 진행 중', 'text-emerald-400', dropRows, String(otherDrops.length)));
      }

      nodes.forEach(node => dropdown.appendChild(node));

      if (categoryStatsEnabled() && missingStatTargets.length) {
        const uniqueTargets = [...new Set(missingStatTargets)].slice(0, 10);
        chzzkApi.getCategoryStats(uniqueTargets.join(',')).then(async res => {
          if (!res.ok) return;
          const payload = await res.json().catch(() => null);
          if (seq !== categorySearchSeq || dropdown.style.display !== 'block') return;
          const statMap = payload?.stats || {};
          for (const [cid, st] of Object.entries(statMap)) rememberCategoryStats({ categoryId: cid, ...st });
          dropdown.querySelectorAll('[data-cat-stat-row]').forEach(el => {
            const id = el.getAttribute('data-cat-stat-row');
            if (Object.hasOwn(statMap, id)) applyCategoryRowStats(el, statMap[id]);
          });
        }).catch(() => {});
      }
    }

function bindGlobalShortcut(row, endpoint) {
  const edit = row.querySelector('[data-edit]');
  const keys = row.querySelector('[data-keys]');
  const capture = row.querySelector('[data-capture]');
  const clear = row.querySelector('[data-clear]');
  const status = row.closest('.shortcut-section').querySelector('.shortcut-status');
  const name = row.querySelector('strong').textContent;
  let label = '';
  let unregistered = null;
  const retry = domEl('button', { type: 'button', className: 'quiet-button', text: '등록 실패 · 재시도', on: { click: () => { if (unregistered) save(unregistered); } } });
  retry.setAttribute('aria-label', name + ' 단축키 등록 실패, 다시 등록');
  row.querySelector('.shortcut-value').append(retry);
  function reflectShortcut(data) {
    label = data.label || '';
    unregistered = data.key && data.registered === false ? { key: data.key, modifiers: data.modifiers, label } : null;
  }
  let pending = true;
  let capturing = false;
  const modifierKeys = { Control: 2, Alt: 1, Shift: 4, Meta: 8 };
  const heldKeys = new Set();
  let primaryKey = null;
  let modifiers = 0;
  let invalidChord = false;

  function resetChord() {
    heldKeys.clear();
    primaryKey = null;
    modifiers = 0;
    invalidChord = false;
  }

  function render() {
    keys.replaceChildren();
    if (label) {
      for (const key of label.split(' + ')) keys.append(domEl('kbd', { text: key }));
    } else {
      keys.textContent = '미지정';
    }
    retry.hidden = capturing || !unregistered;
    retry.disabled = pending;
    keys.hidden = capturing;
    capture.hidden = !capturing;
    edit.textContent = capturing ? '취소' : label ? '변경' : '지정';
    edit.setAttribute('aria-label', name + ' 단축키 ' + edit.textContent);
    edit.disabled = pending;
    clear.hidden = capturing || !label;
    clear.disabled = pending;
  }

  function stopCapture(restoreFocus) {
    if (!capturing) return;
    capturing = false;
    resetChord();
    render();
    if (restoreFocus) edit.focus();
  }

  async function save(shortcut) {
    if (pending) return;
    pending = true;
    render();
    try {
      const response = await apiFetch(endpoint, { method: 'PUT', body: JSON.stringify(shortcut) });
      const data = await response.json();
      if (!response.ok) throw new Error(data.message || data.error || '단축키를 저장하지 못했습니다.');
      reflectShortcut(data);
      status.textContent = unregistered ? '단축키를 등록하지 못했습니다. 다른 키로 변경하거나 다시 시도해 주세요.' : data.key ? '단축키를 저장했습니다.' : '바인딩을 제거했습니다.';
      pending = false;
      stopCapture(true);
    } catch (error) {
      status.textContent = error.message;
    } finally {
      pending = false;
      render();
    }
  }

  edit.addEventListener('click', () => {
    if (capturing) {
      stopCapture(true);
      status.textContent = '';
      return;
    }
    capturing = true;
    status.textContent = '';
    render();
    capture.focus();
  });
  clear.addEventListener('click', async () => {
    await save({ key: 0, modifiers: 0, label: '' });
    if (!label && (document.activeElement === clear || document.activeElement === document.body)) edit.focus();
  });
  row.addEventListener('focusout', event => {
    if (!pending && !row.contains(event.relatedTarget)) stopCapture(false);
  });
  capture.addEventListener('keydown', event => {
    if (!capturing) return;
    // Keep Tab and Shift+Tab available to reach the Cancel button by keyboard.
    if (event.key === 'Tab' && !primaryKey && !event.ctrlKey && !event.altKey && !event.metaKey) return;
    event.preventDefault();
    event.stopPropagation();
    if (pending || event.repeat || event.isComposing) return;
    if (modifierKeys[event.key]) {
      if (primaryKey) modifiers |= modifierKeys[event.key];
      return;
    }
    const key = event.key === 'Escape' ? 27 : event.key === 'Tab' ? 9 : event.keyCode;
    if (!key || key > 255) {
      status.textContent = '다른 키 조합을 눌러 주세요.';
      return;
    }
    const physicalKey = event.code || key;
    heldKeys.add(physicalKey);
    if (heldKeys.size > 1) {
      invalidChord = true;
      status.textContent = '일반 키는 하나만 누르세요.';
      return;
    }
    primaryKey = { physicalKey, key, name: event.key === ' ' ? 'Space' : event.key.toUpperCase() };
    modifiers = (event.altKey ? 1 : 0) | (event.ctrlKey ? 2 : 0) | (event.shiftKey ? 4 : 0) | (event.metaKey ? 8 : 0);
  });
  capture.addEventListener('keyup', event => {
    if (!capturing) return;
    event.preventDefault();
    event.stopPropagation();
    if (pending || !primaryKey) return;
    const physicalKey = event.code || (event.key === 'Escape' ? 27 : event.key === 'Tab' ? 9 : event.keyCode);
    heldKeys.delete(physicalKey);
    if (invalidChord) {
      if (!heldKeys.size) resetChord();
      return;
    }
    if (physicalKey !== primaryKey.physicalKey && !(modifiers & modifierKeys[event.key])) return;
    const pressed = [modifiers & 2 && 'Ctrl', modifiers & 1 && 'Alt', modifiers & 4 && 'Shift', modifiers & 8 && 'Win'].filter(Boolean);
    const shortcut = { key: primaryKey.key, modifiers, label: [...pressed, primaryKey.name].join(' + ') };
    resetChord();
    if (pressed.length > 3) {
      status.textContent = '조합 키는 세 개까지 누를 수 있습니다.';
      return;
    }
    save(shortcut);
  });
  render();
  apiFetch(endpoint).then(async response => {
    if (!response.ok) throw new Error('단축키를 불러오지 못했습니다.');
    reflectShortcut(await response.json());
  }).catch(error => { status.textContent = error.message; })
    .finally(() => { pending = false; render(); });
}
document.querySelectorAll('[data-shortcut]').forEach(row => {
  const endpoint = row.dataset.shortcut === 'overlay' ? '/overlay-shortcut' : '/ad-postpone-shortcut';
  bindGlobalShortcut(row, endpoint);
});

function bindShortcutHelp() {
  const button = document.getElementById('shortcut-help-toggle');
  const popup = document.getElementById('shortcut-help-popover');
  if (!button || !popup) return;
  const container = button.parentElement;
  let pinned = false;

  function show(visible) {
    popup.hidden = !visible;
    button.setAttribute('aria-expanded', String(visible));
  }

  container.addEventListener('pointerenter', event => {
    if (event.pointerType !== 'touch') show(true);
  });
  container.addEventListener('pointerleave', () => { if (!pinned) show(false); });
  button.addEventListener('click', () => {
    pinned = !pinned;
    show(pinned);
  });
  document.addEventListener('pointerdown', event => {
    if (pinned && !container.contains(event.target)) {
      pinned = false;
      show(false);
    }
  });
  document.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || event.target?.closest?.('[data-capture]') || popup.hidden || !button.closest('#settings-panel.open') || !button.closest('#tab-content-shortcuts:not(.hidden)')) return;
    event.preventDefault();
    event.stopPropagation();
    pinned = false;
    show(false);
  }, true);
}

bindShortcutHelp();
