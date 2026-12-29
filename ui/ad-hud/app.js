(() => {
  const root = document.documentElement;
  const pill = document.getElementById('hud-pill');
  const announcement = document.getElementById('hud-announcement');
  const titleEl = document.getElementById('hud-title');
  const timerEl = document.getElementById('hud-timer');
  const countEl = document.getElementById('hud-count');
  const progressEl = document.getElementById('hud-progress');

  const THEMES = {
    WARN_10M: { hex: '#fbbf24', rgb: '251, 191, 36' },
    URGENT_10S: { hex: '#f87171', rgb: '248, 113, 113' },
    POSTPONED: { hex: '#00ffa3', rgb: '0, 255, 163' },
    PLAYING: { hex: '#c084fc', rgb: '192, 132, 252' },
    BLOCKED: { hex: '#f87171', rgb: '248, 113, 113' },
  };

  const forcePreviewPass = new URLSearchParams(location.search).get('preview') === '1';
  let overlayMode = 0;
  let bgOpacity = 80;
  let crispAccent = true;
  let currentGen = 0;
  let lastShownGen = 0;
  let activeUntil = 0;
  let tickTimer = null;
  let fadeTimer = null;
  let hideTimer = null;
  let announceTimer = null;

  function postWebMessage(msg) {
    window.chrome?.webview?.postMessage(msg);
  }

  function applyAppearance(nextOpacity, nextCrisp) {
    if (typeof nextOpacity === 'number' && !Number.isNaN(nextOpacity)) {
      bgOpacity = Math.min(100, Math.max(0, nextOpacity));
    }
    if (typeof nextCrisp === 'boolean') {
      crispAccent = nextCrisp;
    }
    const bgAlpha = bgOpacity / 100;
    const labelAlpha = Math.max(0.35, bgAlpha);
    const accentAlpha = crispAccent ? 1 : labelAlpha;
    root.style.setProperty('--hud-bg-alpha', String(bgAlpha));
    root.style.setProperty('--hud-label-alpha', String(labelAlpha));
    root.style.setProperty('--hud-accent-alpha', String(accentAlpha));
  }

  function applyTheme(state) {
    const theme = THEMES[state] || THEMES.WARN_10M;
    root.style.setProperty('--hud-accent', theme.hex);
    root.style.setProperty('--hud-border-rgb', theme.rgb);
  }

  function formatMMSS(sec) {
    const s = Math.max(0, Math.floor(sec));
    const m = Math.floor(s / 60);
    const r = s % 60;
    return String(m).padStart(2, '0') + ':' + String(r).padStart(2, '0');
  }

  function clearTimers() {
    if (tickTimer) { clearInterval(tickTimer); tickTimer = null; }
    if (fadeTimer) { clearTimeout(fadeTimer); fadeTimer = null; }
    if (hideTimer) { clearTimeout(hideTimer); hideTimer = null; }
    if (announceTimer) { clearTimeout(announceTimer); announceTimer = null; }
    progressEl.classList.remove('indeterminate');
  }

  function buildHudAnnouncement(ev, state, isPersistentPlaying, remaining) {
    const title = (ev.title || '중간광고').trim();
    const reasonText = {
      EXHAUSTED: '연기 횟수 소진',
      UNDER_1MIN: '1분 미만 연기 불가',
      RECHARGING: '미루기 대기 중',
      PLAYING: '광고 재생 중',
      NOT_ALLOWED: '연기 불가 방송',
      OFFLINE: '방송 오프라인',
      API_ERROR: '광고 상태 확인 실패',
      POSTPONE_FAILED: '미루기 요청 실패',
    }[ev.reason] || '';
    const parts = [];
    if (ev.shake || state === 'BLOCKED') {
      parts.push('미루기 불가');
      parts.push(reasonText && !title.includes(reasonText) ? `${title}, ${reasonText}` : title);
    } else if (state === 'WARN_10M') {
      parts.push(`${title} 예고`);
    } else if (state === 'URGENT_10S') {
      parts.push(`${title} 임박`);
    } else {
      parts.push(title);
    }
    if (!isPersistentPlaying && remaining !== null && remaining >= 0) {
      parts.push(`남은 시간 ${formatMMSS(remaining)}`);
    }
    if (typeof ev.postponeCount === 'number' && (ev.maxPostpone || 2) > 0) {
      parts.push(`미루기 ${ev.postponeCount}/${ev.maxPostpone || 2}`);
    }
    return parts.join(', ');
  }

  function announceState(message, myGen) {
    if (!announcement) return;
    announcement.textContent = '';
    if (!message) return;
    announceTimer = setTimeout(() => {
      announceTimer = null;
      if (currentGen === myGen) announcement.textContent = message;
    }, 20);
  }

  function triggerShake() {
    pill.classList.remove('shake');
    void pill.offsetWidth;
    pill.classList.add('shake');
  }

  function renderSampleForArrange() {
    clearTimers();
    applyTheme('WARN_10M');
    titleEl.textContent = '중간광고';
    timerEl.textContent = '04:58';
    timerEl.hidden = false;
    countEl.textContent = '2/2';
    countEl.hidden = false;
    progressEl.style.transition = 'none';
    progressEl.style.transform = 'scaleX(0.72)';
    pill.classList.add('visible');
  }

  function showHudEvent(ev) {
    if (ev.gen && ev.gen <= lastShownGen) return;
    const myGen = ev.gen || (currentGen + 1);
    if (ev.gen) lastShownGen = ev.gen;
    currentGen = myGen;
    clearTimers();
    if (ev.preview || forcePreviewPass) {
      root.dataset.hudPreview = 'true';
    } else {
      delete root.dataset.hudPreview;
    }

    if (typeof ev.bgOpacity === 'number') {
      applyAppearance(ev.bgOpacity, typeof ev.crispAccent === 'boolean' ? ev.crispAccent : crispAccent);
    } else if (typeof ev.crispAccent === 'boolean') {
      applyAppearance(bgOpacity, ev.crispAccent);
    }

    const state = ev.state || 'WARN_10M';
    applyTheme(state);
    titleEl.textContent = ev.title || '중간광고';

    const isPersistentPlaying = state === 'PLAYING' && !ev.preview && Number(ev.durationSec) === 0;

    let remaining = typeof ev.remainingSec === 'number' ? ev.remainingSec : null;
    if (isPersistentPlaying) {
      timerEl.textContent = formatMMSS(0);
      timerEl.hidden = false;
    } else if (remaining !== null && remaining >= 0) {
      timerEl.textContent = formatMMSS(remaining);
      timerEl.hidden = false;
    } else {
      timerEl.hidden = true;
    }

    if (typeof ev.postponeCount === 'number' && (ev.maxPostpone || 2) > 0) {
      countEl.textContent = `${ev.postponeCount}/${ev.maxPostpone || 2}`;
      countEl.hidden = false;
    } else {
      countEl.hidden = true;
    }

    announceState(buildHudAnnouncement(ev, state, isPersistentPlaying, remaining), myGen);

    const durSec = isPersistentPlaying ? 120 : Math.min(10, Math.max(3, Number(ev.durationSec) || 7));
    const durMs = durSec * 1000;
    activeUntil = Date.now() + durMs;

    pill.classList.add('visible');
    postWebMessage('ad-hud:show');
    if (ev.shake) {
      triggerShake();
    } else {
      pill.classList.remove('shake');
    }

    progressEl.style.transition = 'none';
    if (isPersistentPlaying) {
      progressEl.style.transform = '';
      progressEl.classList.add('indeterminate');
      let elapsed = 0;
      tickTimer = setInterval(() => {
        if (currentGen !== myGen) return;
        elapsed += 1;
        timerEl.textContent = formatMMSS(elapsed);
      }, 1000);
    } else {
      progressEl.style.transform = 'scaleX(1)';
      void progressEl.offsetWidth;
      progressEl.style.transition = `transform ${durMs}ms linear`;
      progressEl.style.transform = 'scaleX(0)';

      if (remaining !== null && remaining > 0) {
        tickTimer = setInterval(() => {
          if (currentGen !== myGen) return;
          remaining = Math.max(0, remaining - 1);
          timerEl.textContent = formatMMSS(remaining);
          if (remaining <= 0 && tickTimer) {
            clearInterval(tickTimer);
            tickTimer = null;
          }
        }, 1000);
      }

      fadeTimer = setTimeout(() => {
        if (currentGen !== myGen || (!ev.preview && !forcePreviewPass && overlayMode === 1)) return;
        pill.classList.remove('visible');
      }, Math.max(300, durMs - 220));
    }

    hideTimer = setTimeout(() => {
      if (currentGen !== myGen) return;
      clearTimers();
      activeUntil = 0;
      delete root.dataset.hudPreview;
      pill.classList.remove('visible');
      if (announcement) announcement.textContent = '';
      if (overlayMode !== 1 || forcePreviewPass) {
        postWebMessage('ad-hud:hide');
      } else {
        renderSampleForArrange();
      }
    }, durMs);
  }

  function hideHudNow() {
    currentGen++;
    activeUntil = 0;
    clearTimers();
    delete root.dataset.hudPreview;
    if (announcement) announcement.textContent = '';
    if (overlayMode === 1 && !forcePreviewPass) {
      renderSampleForArrange();
      return;
    }
    pill.classList.remove('visible');
    postWebMessage('ad-hud:hide');
  }

  document.body.addEventListener('pointerdown', event => {
    if (overlayMode !== 1 || forcePreviewPass || event.button !== 0) return;
    event.preventDefault();
    postWebMessage('chat-overlay:drag');
  });

  window.chzzkDockOverlay = {
    update(mode, nextBgOpacity) {
      overlayMode = forcePreviewPass ? 0 : (Number(mode) || 0);
      root.dataset.overlayMode = String(overlayMode);
      if (!forcePreviewPass && typeof nextBgOpacity === 'number') {
        applyAppearance(nextBgOpacity, crispAccent);
      }
      if (overlayMode === 1) {
        if (Date.now() > activeUntil) {
          renderSampleForArrange();
        } else {
          pill.classList.add('visible');
        }
      } else if (Date.now() > activeUntil) {
        pill.classList.remove('visible');
        if (!forcePreviewPass) {
          postWebMessage('ad-hud:hide');
        }
      }
    },
  };

  // Read appearance only; the native window supplies this source's effective mode.
  if (!forcePreviewPass) {
    fetch('/overlay-layers', { headers: { 'X-Requested-With': 'ChzzkDock' } })
      .then(r => (r.ok ? r.json() : null))
      .then(data => {
        if (!data || !Array.isArray(data.layers)) return;
        const hud = data.layers.find(l => l.id === 'ad-hud');
        if (hud) {
          const op = typeof hud.backgroundOpacity === 'number' ? hud.backgroundOpacity : 80;
          const crisp = typeof hud.crispAccent === 'boolean' ? hud.crispAccent : true;
          applyAppearance(op, crisp);
        }
      })
      .catch(() => {});
  }

  if (forcePreviewPass) {
    fetch('/chzzkdock/ad-hud/pending-preview', { headers: { 'X-Requested-With': 'ChzzkDock' } })
      .then(r => (r.ok ? r.json() : null))
      .then(data => {
        if (data && data.type === 'show') {
          showHudEvent(data);
        }
      })
      .catch(() => {});
  }

  const es = new EventSource('/events/theme');
  window.addEventListener('pagehide', () => { try { es.close(); } catch (_) {} }, { once: true });
  es.addEventListener('ad-hud', event => {
    let payload;
    try {
      payload = JSON.parse(event.data);
    } catch (_) {
      return;
    }
    if (!payload || typeof payload !== 'object') return;
    if (payload.type === 'config') {
      applyAppearance(payload.bgOpacity, payload.crispAccent);
      return;
    }
    if (forcePreviewPass && !payload.preview) return;
    if (payload.type === 'hide') {
      hideHudNow();
      return;
    }
    if (payload.type === 'show') {
      showHudEvent(payload);
    }
  });

  let notified = false;
  const surfaceReady = () => {
    if (notified) return;
    notified = true;
    postWebMessage('chat-overlay:surface-ready');
  };
  requestAnimationFrame(() => requestAnimationFrame(surfaceReady));
  setTimeout(surfaceReady, 150);
})();
