const OBS_LOOPBACK_HOSTS = ['127.0.0.1', '[::1]'];
let obsConnectionAttempt = 0;
let obsLoopbackIndex = 0;
const POLL_INTERVAL = 500;

let ws = null;
let isConnected = false;
let pollTimer = null;
let reqSeq = 0;
let currentUnit = 'MB'; // 'MB' or 'GB' (윈도우 탐색기 기준 1024 단위)

let rawStreamBytes = 0;
let rawRecordBytes = 0;

let outputDetailVisible = { stream: false, record: false };

function applyOutputDetailVisibility() {
  const box = document.getElementById('box-output-details-table');
  for (const type of ['stream', 'record']) {
    const visible = outputDetailVisible[type];
    const row = document.getElementById('row-' + type + '-detail');
    const button = document.getElementById('btn-toggle-' + type + '-detail');
    const table = document.getElementById('table-' + type + '-detail');
    for (const element of [row, table]) {
      if (!element) continue;
      if (visible) element.classList.remove('hidden');
      else element.classList.add('hidden');
    }
    if (button) {
      if (visible) button.classList.add('is-active-' + type);
      else button.classList.remove('is-active-' + type);
      button.setAttribute?.('aria-pressed', String(visible));
    }
  }
  if (box) {
    if (outputDetailVisible.stream || outputDetailVisible.record) box.classList.remove('hidden');
    else box.classList.add('hidden');
  }
}

function toggleOutputDetailRow(type) {
  if (type !== 'stream' && type !== 'record') return;
  outputDetailVisible[type] = !outputDetailVisible[type];
  try {
    localStorage.setItem('chzzk_stats_detail_' + type, outputDetailVisible[type] ? '1' : '0');
  } catch (_) {}
  applyOutputDetailVisibility();
}

(function initOutputDetailVisibility() {
  try {
    outputDetailVisible.stream = localStorage.getItem('chzzk_stats_detail_stream') === '1';
    outputDetailVisible.record = localStorage.getItem('chzzk_stats_detail_record') === '1';
  } catch (_) {}
  applyOutputDetailVisibility();
})();

async function handleHello(d) {
  const identifyData = {
    rpcVersion: 1,
    eventSubscriptions: 1023
  };

  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({
      op: 1,
      d: identifyData
    }));
  }
}

let expectedNextPoll = 0;
let reconnectAttempts = 0;
const MAX_LOADING_RETRIES = 3;
let hasEverConnected = false;
let hasReceivedStats = false;
let wsReconnectTimer = null;
let obsDiagData = null;
let obsDiagLastFetchedAt = 0;
let obsDiagInFlight = false;
let obsDiagPinned = false;
let obsConnState = 'connecting';
let lastObsHandshakeFailure = '';

function renderObsDiagnosisPopover(d) {
  const titleEl = document.getElementById('stats-diag-title');
  const obsEl = document.getElementById('stats-diag-obs');
  const portEl = document.getElementById('stats-diag-port');
  const stateEl = document.getElementById('stats-diag-state');
  const summaryEl = document.getElementById('stats-diag-summary');
  const hintEl = document.getElementById('stats-diag-hint');
  if (!titleEl || !obsEl || !portEl || !stateEl || !summaryEl || !hintEl) return;

  if (!d) {
    titleEl.textContent = 'OBS 연결 진단 중...';
    obsEl.textContent = '확인 중...';
    portEl.textContent = '—';
    stateEl.textContent = '—';
    summaryEl.textContent = '로컬 서버에서 OBS 상태와 웹소켓 포트를 확인하고 있습니다.';
    hintEl.textContent = '';
    return;
  }

  titleEl.textContent = d.title || 'OBS 연결 진단';
  if (!d.obsDetected) {
    obsEl.textContent = '감지 안 됨';
  } else if (d.obsRunning) {
    obsEl.textContent = d.obsInstallDir ? `실행 중 (${d.obsInstallDir})` : '실행 중';
  } else {
    obsEl.textContent = d.obsInstallDir ? `미실행 (${d.obsInstallDir})` : '미실행';
  }

  if (!d.obsDetected) {
    portEl.textContent = 'OBS 미감지';
  } else if (!d.configFound) {
    portEl.textContent = `설정 없음 (기본 ${d.configuredPort || 4455})`;
  } else {
    const enabledTxt = d.serverEnabled ? '켜짐' : '꺼짐';
    const authTxt = d.authRequired ? ' · 인증 ON' : '';
    portEl.textContent = `포트 ${d.configuredPort || 4455} · ${enabledTxt}${authTxt}`;
  }

  if (!d.obsDetected || !d.obsRunning) {
    stateEl.textContent = '확인 대기';
  } else if (d.status === 'port_occupied') {
    const owner = d.portOwnerName || '다른 프로세스';
    stateEl.textContent = `${owner} (PID ${d.portOwnerPid || '?'}) 점유 중`;
  } else if (d.portListening) {
    stateEl.textContent = '작동 중 (리스닝)';
  } else {
    stateEl.textContent = '열리지 않음';
  }

  if (d.status === 'ws_listening' && lastObsHandshakeFailure) {
    titleEl.textContent = 'OBS 포트는 열려 있으나 연결에 실패했습니다';
    summaryEl.textContent = lastObsHandshakeFailure;
    hintEl.textContent = 'IPv4와 IPv6 로컬 주소에 번갈아 다시 연결합니다.';
  } else {
    summaryEl.textContent = d.summary || '';
    hintEl.textContent = d.hint || '';
  }
}

async function fetchObsWsDiagnosis(force = false) {
  if (typeof chzzkApi?.getObsWsDiagnosis !== 'function') return;
  const now = performance.now();
  if (obsDiagInFlight) return;
  if (!force && obsDiagLastFetchedAt > 0 && (now - obsDiagLastFetchedAt) < 3000) return;

  obsDiagInFlight = true;
  try {
    const res = await chzzkApi.getObsWsDiagnosis();
    if (res && res.ok) {
      obsDiagData = await res.json();
      obsDiagLastFetchedAt = performance.now();
      renderObsDiagnosisPopover(obsDiagData);
    }
  } catch (_) {
    // 백엔드 일시 응답 지연 시 기본 안내 유지
  } finally {
    obsDiagInFlight = false;
  }
}

function setObsDiagnosisPopoverVisible(show) {
  const pop = document.getElementById('stats-conn-help-popover');
  if (!pop || !pop.classList) return;
  if (show && obsConnState === 'disconnected') {
    pop.classList.remove('hidden');
    renderObsDiagnosisPopover(obsDiagData);
    fetchObsWsDiagnosis(false);
  } else {
    pop.classList.add('hidden');
  }
}

(function initStatsConnectionHelpListeners() {
  const wrap = document.getElementById('stats-connection-wrap');
  const connEl = document.getElementById('stats-connection');
  if (!wrap || typeof wrap.addEventListener !== 'function') return;
  wrap.addEventListener('mouseenter', () => setObsDiagnosisPopoverVisible(true));
  wrap.addEventListener('mouseleave', () => {
    if (!obsDiagPinned) setObsDiagnosisPopoverVisible(false);
  });
  wrap.addEventListener('focusin', () => setObsDiagnosisPopoverVisible(true));
  wrap.addEventListener('focusout', (e) => {
    if (!obsDiagPinned && (!e.relatedTarget || !wrap.contains(e.relatedTarget))) {
      setObsDiagnosisPopoverVisible(false);
    }
  });
  if (connEl && typeof connEl.addEventListener === 'function') {
    connEl.addEventListener('click', (e) => {
      if (obsConnState !== 'disconnected') return;
      e.stopPropagation();
      obsDiagPinned = !obsDiagPinned;
      setObsDiagnosisPopoverVisible(obsDiagPinned);
    });
  }
  if (typeof document.addEventListener === 'function') {
    document.addEventListener('click', (e) => {
      if (!obsDiagPinned) return;
      if (!wrap.contains(e.target)) {
        obsDiagPinned = false;
        setObsDiagnosisPopoverVisible(false);
      }
    });
  }
})();

function scheduleObsReconnect() {
  if (wsReconnectTimer) {
    clearTimeout(wsReconnectTimer);
    wsReconnectTimer = null;
  }
  const delayMs = Math.min(10000, 2000 * Math.pow(2, Math.max(0, Math.min(reconnectAttempts - 1, 3))));
  wsReconnectTimer = setTimeout(() => {
    wsReconnectTimer = null;
    connectOBS();
  }, delayMs);
}

function setStatsConnectionUI(state, attempt = 0) {
  obsConnState = state;
  const connEl = document.getElementById('stats-connection');
  const mainEl = document.getElementById('stats-main');
  const makeSpinnerSvg = () => {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('class', 'w-3 h-3 animate-spin shrink-0');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.4');
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    path.setAttribute('d', 'M21 12a9 9 0 1 1-6.219-8.56');
    svg.appendChild(path);
    return svg;
  };
  if (state === 'connected') {
    obsDiagPinned = false;
    obsDiagData = null;
    obsDiagLastFetchedAt = 0;
    setObsDiagnosisPopoverVisible(false);
    if (connEl) {
      connEl.className = 'text-[10px] text-obsMuted inline-flex items-center gap-1';
      connEl.textContent = 'OBS 연결됨';
      if (typeof connEl.removeAttribute === 'function') {
        connEl.removeAttribute('title');
        connEl.removeAttribute('tabindex');
      }
    }
    if (mainEl) mainEl.classList.remove('opacity-65');
  } else if (state === 'connecting' || state === 'retrying') {
    obsDiagPinned = false;
    setObsDiagnosisPopoverVisible(false);
    if (connEl) {
      connEl.className = 'text-[10px] text-amber-400 inline-flex items-center gap-1 font-medium';
      const label = state === 'retrying'
        ? `OBS 재연결 중... (${attempt}/${MAX_LOADING_RETRIES})`
        : 'OBS 연결 중...';
      const labelSpan = document.createElement('span');
      labelSpan.textContent = label;
      connEl.replaceChildren(makeSpinnerSvg(), labelSpan);
      if (typeof connEl.removeAttribute === 'function') {
        connEl.removeAttribute('title');
        connEl.removeAttribute('tabindex');
      }
    }
    if (mainEl) mainEl.classList.remove('opacity-65');
  } else {
    if (connEl) {
      connEl.className = 'text-[10px] text-rose-400 inline-flex items-center gap-1 font-medium cursor-help underline decoration-dotted underline-offset-2';
      const label = hasReceivedStats ? 'OBS 연결 끊김 (마지막 수신)' : 'OBS 연결 끊김';
      const labelSpan = document.createElement('span');
      labelSpan.textContent = label;
      const qSpan = document.createElement('span');
      qSpan.className = 'inline-flex items-center justify-center w-3.5 h-3.5 rounded-full border border-rose-400/70 text-[9px] font-bold leading-none';
      qSpan.textContent = '?';
      connEl.replaceChildren(labelSpan, qSpan);
      if (typeof connEl.setAttribute === 'function') {
        connEl.setAttribute('tabindex', '0');
      }
      if (typeof connEl.removeAttribute === 'function') {
        connEl.removeAttribute('title');
      }
    }
    updateStreamState(false);
    updateRecordState(false);
    currentFreeDiskBytes = null;
    renderDiskSpace(null, cachedTotalDiskBytes);
    if (mainEl) mainEl.classList.add('opacity-65');
    fetchObsWsDiagnosis(false);
    publishObsTelemetry({ connected: false });
  }
}

async function connectOBS() {
  const attempt = ++obsConnectionAttempt;
  if (wsReconnectTimer) {
    clearTimeout(wsReconnectTimer);
    wsReconnectTimer = null;
  }
  if (ws) {
    try { ws.onclose = null; ws.onerror = null; ws.close(); } catch (_) {}
  }
  isConnected = false;
  expectedNextPoll = 0;
  if (!hasEverConnected && reconnectAttempts === 0) {
    setStatsConnectionUI('connecting');
  }
  let port = 4455;
  try {
    const response = await Promise.race([
      chzzkApi.getObsWsDiagnosis(),
      new Promise((_, reject) => setTimeout(() => reject(new Error('OBS 설정 조회 시간 초과')), 2000))
    ]);
    if (response.ok) {
      const diagnosis = await response.json();
      if (diagnosis.configFound && Number.isInteger(diagnosis.configuredPort) && diagnosis.configuredPort >= 1 && diagnosis.configuredPort <= 65535) {
        port = diagnosis.configuredPort;
      }
    }
  } catch (_) { /* 기본 포트로 연결 후 재시도 시 다시 조회 */ }
  if (attempt !== obsConnectionAttempt) return;
  let phase = 'WebSocket 접속';
  const url = `ws://${OBS_LOOPBACK_HOSTS[obsLoopbackIndex]}:${port}`;
  function tryOtherAddress() {
    obsLoopbackIndex = (obsLoopbackIndex + 1) % OBS_LOOPBACK_HOSTS.length;
  }
  try {
    const socket = new WebSocket(url);
    ws = socket;
    const handshakeTimer = setTimeout(() => {
      if (ws === socket && !isConnected) socket.close();
    }, 4000);

    socket.onopen = () => { phase = 'OBS Hello 대기'; };

    ws.onmessage = async (e) => {
      if (ws !== socket) return;
      try {
        const msg = JSON.parse(e.data);
        if (msg.op === 0) {
          phase = msg.d?.authentication ? 'OBS 인증 응답 대기' : 'OBS 연결 확인 대기';
          await handleHello(msg.d);
        } else if (msg.op === 2) {
          clearTimeout(handshakeTimer);
          lastObsHandshakeFailure = '';
          isConnected = true;
          hasEverConnected = true;
          reconnectAttempts = 0;
          setStatsConnectionUI('connected');
          expectedNextPoll = performance.now() + POLL_INTERVAL;
          sendReq('GetVideoSettings');
          sendReq('GetRecordDirectory');
          sendReq('GetProfileList');
          schedulePoll();
        } else {
          handleMessage(msg);
        }
      } catch (err) {
        console.warn('[Stats] Message error:', err);
      }
    };

    ws.onclose = event => {
      clearTimeout(handshakeTimer);
      if (ws !== socket) return;
      if (!isConnected) {
        lastObsHandshakeFailure = `${url} · ${phase} 실패 (종료 코드 ${event.code})`;
        tryOtherAddress();
      }
      isConnected = false;
      expectedNextPoll = 0;
      clearTimeout(pollTimer);
      reconnectAttempts++;
      if (reconnectAttempts <= MAX_LOADING_RETRIES) {
        setStatsConnectionUI('retrying', reconnectAttempts);
      } else {
        setStatsConnectionUI('disconnected');
      }
      scheduleObsReconnect();
    };

    ws.onerror = () => {
      if (ws && ws.readyState !== WebSocket.CLOSED && ws.readyState !== WebSocket.CLOSING) {
        try { ws.close(); } catch (_) {}
      }
    };
  } catch (err) {
    lastObsHandshakeFailure = `${url} · ${phase} 실패`;
    tryOtherAddress();
    reconnectAttempts++;
    if (reconnectAttempts <= MAX_LOADING_RETRIES) {
      setStatsConnectionUI('retrying', reconnectAttempts);
    } else {
      setStatsConnectionUI('disconnected');
    }
    scheduleObsReconnect();
  }
}

function schedulePoll() {
  clearTimeout(pollTimer);
  if (!isConnected) return;

  if (ws?.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({
      op: 8,
      d: {
        requestId: `StatsPoll-${++reqSeq}`,
        haltOnFailure: false,
        requests: [
          { requestType: 'GetStats' },
          { requestType: 'GetStreamStatus' },
          { requestType: 'GetRecordStatus' }
        ]
      }
    }));
  }

  const now = performance.now();
  if (!expectedNextPoll) {
    expectedNextPoll = now + POLL_INTERVAL;
  }
  const drift = now - expectedNextPoll;
  expectedNextPoll += POLL_INTERVAL;

  const nextDelay = Math.max(0, POLL_INTERVAL - drift);

  // 백그라운드 탭 절전 등으로 오차가 심하게 누적된 경우 기준점 재설정
  if (drift > POLL_INTERVAL * 2) {
    expectedNextPoll = now + POLL_INTERVAL;
  }

  pollTimer = setTimeout(schedulePoll, nextDelay);
}

function sendReq(requestType, requestData = {}) {
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  reqSeq++;
  ws.send(JSON.stringify({
    op: 6,
    d: {
      requestType,
      requestId: `${requestType}-${reqSeq}`,
      requestData
    }
  }));
}

let currentRecordDir = '';

function formatPathForTooltip(fullPath) {
  if (!fullPath) return '폴더 경로 없음';
  const norm = fullPath.replace(/\//g, '\\').replace(/\\+$/, '');
  if (norm.length <= 30) return norm;
  const parts = norm.split('\\');
  const folder = parts[parts.length - 1];
  return `${parts[0]}\\...\\${folder.length > 10 ? folder.slice(0, 10) + '...' : folder}`;
}

let lastFetchedDrive = '';
let diskRequest = null;
let cachedTotalDiskBytes = 0;
let diskRetryAfter = 0;

// 같은 드라이브라도 전체 용량을 아직 받지 못했으면 다시 조회한다.
function fetchTotalDiskSpace(path) {
  if (!path) return;
  const drive = path.charAt(0).toUpperCase();
  const driveEl = document.getElementById('label-disk-drive');
  if (driveEl && /^[A-Z]$/.test(drive)) driveEl.textContent = `${drive}:`;
  if (drive === lastFetchedDrive && (cachedTotalDiskBytes > 0 || diskRequest)) return;
  const driveChanged = drive !== lastFetchedDrive;
  lastFetchedDrive = drive;
  diskRetryAfter = performance.now() + 10000;
  const request = {};
  diskRequest = request;
  cachedTotalDiskBytes = 0;
  if (driveChanged) currentFreeDiskBytes = null;
  renderDiskSpace(null, null);

  chzzkApi.getDiskTotal(drive)
    .then(res => {
      if (!res.ok) throw new Error('디스크 용량 조회 실패');
      return res.json();
    })
    .then(data => {
      if (diskRequest !== request) return;
      if (data && data.totalBytes > 0) {
        cachedTotalDiskBytes = data.totalBytes;
        const displaySpec = formatTotalDiskSize(data.totalBytes);
        const explorerSize = formatExplorerDiskSize(data.totalBytes);
        const labelTotal = document.getElementById('label-disk-total');
        if (labelTotal) {
          labelTotal.textContent = displaySpec;
          labelTotal.title = `윈도우 탐색기 인식: ${explorerSize}\n(총 ${data.totalBytes.toLocaleString()} 바이트)`;
        }
        if (currentFreeDiskBytes !== null) renderDiskSpace(Math.max(0, cachedTotalDiskBytes - currentFreeDiskBytes), cachedTotalDiskBytes);
      }
    })
    .catch(() => {})
    .finally(() => { if (diskRequest === request) diskRequest = null; });
}

let pendingOpenRecordDirResolve = null;

function updateRecordDirectoryUI(fullPath) {
  if (!fullPath) return;
  currentRecordDir = fullPath;
  const box = document.getElementById('box-disk-bar');
  if (box) box.title = `${formatPathForTooltip(fullPath)}\n(폴더 열기(클릭))`;
  fetchTotalDiskSpace(fullPath);
  if (pendingOpenRecordDirResolve) {
    const resolve = pendingOpenRecordDirResolve;
    pendingOpenRecordDirResolve = null;
    resolve(fullPath);
  }
}

// 파일 탐색기로 해당 폴더 열기 (클릭 시 OBS WebSocket에서 최신 저장 경로 우선 조회)
async function openRecordDirectory() {
  let targetDir = currentRecordDir;
  if (ws && ws.readyState === WebSocket.OPEN && isConnected) {
    try {
      targetDir = await new Promise((resolve) => {
        const timer = setTimeout(() => {
          if (pendingOpenRecordDirResolve === done) pendingOpenRecordDirResolve = null;
          resolve(currentRecordDir);
        }, 300);
        const done = (dir) => {
          clearTimeout(timer);
          resolve(dir || currentRecordDir);
        };
        pendingOpenRecordDirResolve = done;
        sendReq('GetRecordDirectory');
      });
    } catch (_) {}
  }
  if (!targetDir) return;
  chzzkApi.openFolder(targetDir).catch(err => {
    console.log('[Stats] 파일 탐색기 열기 요청:', targetDir);
  });
}

// OBS 손실률 공식 기준 색상 적용 (< 1.0% 정상, 1.0% ~ 4.9% 경고 노랑, >= 5.0% 위험 빨강)
function applyLossThreshold(dropEl, pctEl, dropCount, totalCount, badgeEl) {
  const pct = totalCount > 0 ? (dropCount / totalCount) * 100 : 0;
  const pctStr = `(${pct.toFixed(1)}%)`;
  if (dropEl) dropEl.textContent = dropCount.toLocaleString();
  if (pctEl) pctEl.textContent = pctStr;

  if (pct >= 5.0) {
    if (dropEl) dropEl.className = 'text-rose-500 font-bold';
    if (pctEl) pctEl.className = 'text-rose-500 font-bold ml-0.5';
    if (badgeEl) {
      badgeEl.textContent = '위험';
      badgeEl.className = 'inline-block px-1 py-0 mr-1 rounded text-[10px] font-bold bg-rose-950/80 text-rose-300 border border-rose-500/50 align-middle';
    }
  } else if (pct >= 1.0) {
    if (dropEl) dropEl.className = 'text-amber-400 font-semibold';
    if (pctEl) pctEl.className = 'text-amber-400 font-semibold ml-0.5';
    if (badgeEl) {
      badgeEl.textContent = '경고';
      badgeEl.className = 'inline-block px-1 py-0 mr-1 rounded text-[10px] font-bold bg-amber-950/80 text-amber-300 border border-amber-500/50 align-middle';
    }
  } else {
    if (dropEl) dropEl.className = 'text-obsText font-semibold';
    if (pctEl) pctEl.className = 'text-obsMuted font-normal ml-0.5';
    if (badgeEl) {
      badgeEl.textContent = '';
      badgeEl.className = 'hidden';
    }
  }
}

let targetFps = 60;
let lastActiveFps = null;

// 0%(빨강) -> 50%(노랑) -> 100%(초록) 연속 그라데이션 (FPS / 비트레이트 공통)
function getHealthGradientColor(ratio) {
  const safe = Number.isFinite(ratio) ? ratio : 1;
  const clamped = Math.max(0, Math.min(1, safe));
  const isLight = typeof document !== 'undefined' && document.documentElement?.getAttribute?.('data-theme') === 'light';
  const cRed = isLight ? [190, 18, 60] : [244, 63, 94];
  const cYellow = isLight ? [180, 83, 9] : [251, 191, 36];
  const cGreen = isLight ? [0, 122, 78] : [0, 255, 163];
  return clamped <= 0.5
    ? lerpRGB(cRed, cYellow, clamped / 0.5)
    : lerpRGB(cYellow, cGreen, (clamped - 0.5) / 0.5);
}

function applyFpsThreshold(fpsEl, activeFps, target = 60) {
  if (!fpsEl || activeFps === null || activeFps === undefined) return;
  fpsEl.textContent = activeFps.toFixed(2);
  const unitEl = document.getElementById('label-fps-unit');
  const ratio = target > 0 ? (activeFps / target) : 1;
  const color = getHealthGradientColor(ratio);
  fpsEl.className = 'mono-num font-bold text-[14.5px] tracking-tight';
  fpsEl.style.color = color;
  if (unitEl) {
    unitEl.className = 'text-[11px] font-normal';
    unitEl.style.color = color;
  }
}

// 전체 디스크 용량 표기 (제조사 마케팅 스펙 기준 반올림: 1TB, 500GB 등)
function formatTotalDiskSize(totalBytes) {
  if (!totalBytes || totalBytes <= 0) return '???';
  const GB = 1024 * 1024 * 1024;
  const tbRatio = totalBytes / (GB * 1024);
  if (tbRatio >= 0.88) return Math.round(tbRatio) + 'TB';
  if (totalBytes >= GB) return Math.round(totalBytes / GB) + 'GB';
  return Math.round(totalBytes / (1024 * 1024)) + 'MB';
}

// 윈도우 탐색기 기준 용량 포맷팅 (1024 GiB 단위: 931 GB, 1.82 TB 등)
function formatExplorerDiskSize(totalBytes) {
  if (!totalBytes || totalBytes <= 0) return '0 GB';
  const GB = 1024 * 1024 * 1024;
  const TB = GB * 1024;
  if (totalBytes >= TB) {
    return (totalBytes / TB).toFixed(2) + ' TB';
  }
  return Math.round(totalBytes / GB) + ' GB';
}

function renderDiskSpace(usedBytes, totalBytes) {
  const validTotal = Number.isFinite(totalBytes) && totalBytes > 0;
  const known = validTotal && Number.isFinite(usedBytes) && usedBytes >= 0 && usedBytes <= totalBytes;
  const usedPct = known ? (usedBytes / totalBytes) * 100 : 0;
  const capacity = !known ? "unknown" : usedPct >= 90 ? "critical" : usedPct >= 80 ? "warning" : "healthy";
  const storage = document.getElementById("stats-storage");
  if (storage?.dataset) storage.dataset.capacity = capacity;
  document.getElementById("label-disk-state").textContent =
    { healthy: "여유", warning: "주의", critical: "부족", unknown: "확인 불가" }[capacity];
  document.getElementById("bar-disk-used").style.width = usedPct + "%";

  const meter = document.getElementById("disk-usage-meter");
  meter?.setAttribute?.("role", known ? "meter" : "img");
  meter?.setAttribute?.("aria-label", known ? "디스크 사용량" : "디스크 사용량 확인 불가");
  const meterAttrs = { "aria-valuemin": "0", "aria-valuemax": "100", "aria-valuenow": String(usedPct) };
  for (const [key, value] of Object.entries(meterAttrs)) {
    if (known) meter?.setAttribute?.(key, value);
    else meter?.removeAttribute?.(key);
  }
  document.getElementById("label-disk-total").textContent = validTotal ? formatTotalDiskSize(totalBytes) : "—";
  const labelPct = document.getElementById("label-disk-pct");
  const labelFree = document.getElementById("label-disk-free");
  if (!known) {
    labelPct.textContent = "—";
    labelFree.textContent = "—";
    document.getElementById("val-disk-time").textContent = "";
    return;
  }

  currentFreeDiskBytes = totalBytes - usedBytes;
  const MB = 1024 * 1024, GB = MB * 1024;
  const free = currentFreeDiskBytes;
  const freeStr = free >= GB ? (free / GB).toFixed(1) + " GB" :
    (free >= MB ? Math.round(free / MB) : +(free / MB).toFixed(2)) + " MB";
  labelPct.textContent = usedPct.toFixed(1) + "% 사용 중";
  labelFree.textContent = freeStr + " 여유";
}

let currentFreeDiskBytes = null;

// 녹화 진행 시에만 실시간 비트레이트 기반 남은 녹화 가능 시간 계산 (바 아래 표시)
function updateEstimatedRecordTime(isRecording, bitrateKbps) {
  const timeEl = document.getElementById('val-disk-time');
  if (!timeEl) return;
  if (!isRecording || !bitrateKbps || bitrateKbps <= 0 || !currentFreeDiskBytes || currentFreeDiskBytes <= 0) {
    timeEl.textContent = '';
    return;
  }
  const bytesPerSec = (bitrateKbps * 1000) / 8;
  const remSec = Math.floor(currentFreeDiskBytes / bytesPerSec);
  const hours = Math.floor(remSec / 3600);
  const mins = Math.floor((remSec % 3600) / 60);

  if (hours > 0) {
    timeEl.textContent = `${hours}시간 ${mins}분 (추정)`;
  } else {
    timeEl.textContent = `${mins}분 (추정)`;
  }
}

function handleRequestResult(result) {
  const data = result.responseData;
  if (!data || result.requestStatus?.result === false) return;
  const type = result.requestType || result.requestId?.split('-')[0];

  if (type === 'GetStats') {
    renderStats(data);
  } else if (type === 'GetStreamStatus') {
    if (result.requestStatus?.result !== true || typeof data.outputActive !== 'boolean') return;
    if (data.outputActive && !/^\d+:[0-5]\d:[0-5]\d(?:\.\d+)?$/.test(data.outputTimecode)) return;
    renderStream(data);
  } else if (type === 'GetRecordStatus') {
    renderRecord(data);
  } else if (type === 'GetRecordDirectory') {
    updateRecordDirectoryUI(data.recordDirectory);
  } else if (type === 'GetVideoSettings') {
    if (data.fpsNumerator && data.fpsDenominator) {
      targetFps = (data.fpsNumerator / data.fpsDenominator) || 60;
      if (lastActiveFps !== null) {
        applyFpsThreshold(document.getElementById('val-fps'), lastActiveFps, targetFps);
      }
    }
  } else if (type === 'GetProfileList') {
    fetchObsBitrateTarget(data.currentProfileName);
  }
}

function handleMessage(msg) {
  if (msg.op === 7 && msg.d) {
    handleRequestResult(msg.d);
  } else if (msg.op === 9 && Array.isArray(msg.d?.results)) {
    msg.d.results.forEach(handleRequestResult);
  } else if (msg.op === 5 && msg.d?.eventType) {
    if (msg.d.eventType === 'StreamStateChanged') {
      updateStreamState(msg.d.eventData?.outputActive);
    } else if (msg.d.eventType === 'RecordStateChanged') {
      updateRecordState(msg.d.eventData?.outputActive);
      sendReq('GetRecordDirectory');
    } else if (msg.d.eventType === 'CurrentProfileChanged') {
      sendReq('GetRecordDirectory');
      sendReq('GetVideoSettings');
      sendReq('GetProfileList');
    }
  }
}

let obsBitrateTarget = {
  stream: { targetKbps: 0, fixed: false },
  record: { targetKbps: 0, fixed: false }
};
let lastStreamActive = false;
let lastRecordActive = false;
let lastLiveTimecode = '';
const obsTelemetryChannel = (typeof BroadcastChannel === 'function') ? new BroadcastChannel('chzzk_obs_telemetry') : null;
function publishObsTelemetry(sample) {
  try { obsTelemetryChannel?.postMessage(sample); } catch (_) {}
}
let lastStreamKbps = 0;
let lastRecordKbps = 0;

window.addEventListener('pagehide', () => {
  // Invalidate a connection still waiting for the OBS port lookup.
  obsConnectionAttempt++;
  isConnected = false;
  clearTimeout(wsReconnectTimer);
  clearTimeout(pollTimer);
  wsReconnectTimer = pollTimer = null;
  const socket = ws;
  ws = null;
  try { socket?.close(); } catch (_) {}
  try { if (obsTelemetryChannel) obsTelemetryChannel.close(); } catch (_) {}
}, { once: true });

async function fetchObsBitrateTarget(profileName) {
  if (!profileName || typeof chzzkApi?.getObsBitrateTarget !== 'function') return;
  try {
    const res = await chzzkApi.getObsBitrateTarget(profileName);
    if (!res.ok) return;
    const data = await res.json();
    if (data && data.stream && data.record) {
      obsBitrateTarget = data;
      refreshBitrateColors();
    }
  } catch (_) {}
}

function lerpRGB(c1, c2, t) {
  const r = Math.round(c1[0] + (c2[0] - c1[0]) * t);
  const g = Math.round(c1[1] + (c2[1] - c1[1]) * t);
  const b = Math.round(c1[2] + (c2[2] - c1[2]) * t);
  return `rgb(${r}, ${g}, ${b})`;
}

// CQP처럼 목표 비트레이트가 없는 모드에서는 데이터 크기와 같은 색을 쓴다.
function applyBitrateColor(valEl, unitEl, kbps, isActive, targetCfg) {
  if (!valEl) return;
  if (!isActive || !targetCfg || !targetCfg.fixed || targetCfg.targetKbps <= 0) {
    valEl.style.color = '';
    valEl.className = 'text-white font-bold';
    if (unitEl) {
      unitEl.style.color = '';
      unitEl.className = 'text-[11px] font-normal text-obsMuted';
    }
    return;
  }

  const color = getHealthGradientColor(kbps / targetCfg.targetKbps);

  valEl.className = 'font-bold';
  valEl.style.color = color;
  if (unitEl) {
    unitEl.className = 'text-[11px] font-normal';
    unitEl.style.color = color;
  }
}

// OBS의 누적 카운터에서 마지막 초기화 시점의 값을 뺀다.
const statsOffset = {
  encSkipped: 0,
  encTotal: 0,
  rndSkipped: 0,
  rndTotal: 0,
  netSkipped: 0,
  netTotal: 0
};

const rawCounters = { ...statsOffset };

function renderFrameLoss(kind) {
  const skippedKey = kind + 'Skipped';
  const totalKey = kind + 'Total';
  const dropped = Math.max(0, rawCounters[skippedKey] - statsOffset[skippedKey]);
  const total = Math.max(0, rawCounters[totalKey] - statsOffset[totalKey]);
  document.getElementById('val-' + kind + '-total').textContent = total.toLocaleString();
  applyLossThreshold(
    document.getElementById('val-' + kind + '-drop'),
    document.getElementById('val-' + kind + '-pct'),
    dropped,
    total,
    document.getElementById('badge-' + kind + '-loss')
  );
}

function renderStats(d) {
  document.getElementById('val-cpu').textContent = (d.cpuUsage || 0).toFixed(2);
  document.getElementById('val-mem').textContent = (d.memoryUsage || 0).toFixed(1);

  rawCounters.encSkipped = d.outputSkippedFrames || 0;
  rawCounters.encTotal = d.outputTotalFrames || 0;
  rawCounters.rndSkipped = d.renderSkippedFrames || 0;
  rawCounters.rndTotal = d.renderTotalFrames || 0;

  // OBS 재부팅/초기화 등으로 원시 카운터가 오프셋보다 작아지면 오프셋 리셋
  if (rawCounters.encTotal < statsOffset.encTotal) {
    statsOffset.encSkipped = 0;
    statsOffset.encTotal = 0;
  }
  if (rawCounters.rndTotal < statsOffset.rndTotal) {
    statsOffset.rndSkipped = 0;
    statsOffset.rndTotal = 0;
  }

  renderFrameLoss('enc');

  lastActiveFps = d.activeFps || 0;
  applyFpsThreshold(document.getElementById('val-fps'), lastActiveFps, targetFps);
  document.getElementById('val-render-time').textContent = (d.averageFrameRenderTime || 0).toFixed(1);
  renderFrameLoss('rnd');

  // OBS 제공 남은 디스크 용량 (MB 단위 -> Bytes 변환 및 게이지 렌더링)
  if (Number.isFinite(d.availableDiskSpace) && d.availableDiskSpace >= 0) {
    const freeBytes = d.availableDiskSpace * 1024 * 1024;
    currentFreeDiskBytes = freeBytes;
    if (cachedTotalDiskBytes > 0) renderDiskSpace(Math.max(0, cachedTotalDiskBytes - freeBytes), cachedTotalDiskBytes);
    else if (currentRecordDir && !diskRequest && performance.now() >= diskRetryAfter) fetchTotalDiskSpace(currentRecordDir);
  }
}

const streamBitrateState = { lastBytes: 0, lastTime: 0, kbps: 0 };
const recordBitrateState = { lastBytes: 0, lastTime: 0, kbps: 0 };

// 실시간 비트레이트 산출 (OBS v5 outputBytes 델타 연산 공통 헬퍼)
function calcBitrateDelta(state, currentBytes, isActive) {
  if (!isActive || currentBytes <= 0) {
    state.lastBytes = 0;
    state.lastTime = 0;
    state.kbps = 0;
    return 0;
  }
  const now = performance.now();
  if (state.lastTime === 0 || currentBytes < state.lastBytes) {
    state.lastBytes = currentBytes;
    state.lastTime = now;
    state.kbps = 0;
    return 0;
  }
  const deltaSec = (now - state.lastTime) / 1000;
  if (deltaSec >= 0.4) {
    if (currentBytes === state.lastBytes) {
      state.kbps = 0;
    } else {
      state.kbps = Math.round(((currentBytes - state.lastBytes) * 8) / (deltaSec * 1000));
      state.lastBytes = currentBytes;
    }
    state.lastTime = now;
  }
  return state.kbps;
}

function renderStream(d) {
  updateStreamState(d.outputActive);

  const kbps = d.outputKbitsPerSec > 0 ? d.outputKbitsPerSec : calcBitrateDelta(streamBitrateState, d.outputBytes, d.outputActive);
  lastStreamActive = !!d.outputActive;
  lastStreamKbps = kbps;
  const streamBitrateEl = document.getElementById('val-stream-bitrate');
  const streamBitrateUnitEl = document.getElementById('label-stream-bitrate-unit');
  if (streamBitrateEl) streamBitrateEl.textContent = kbps.toLocaleString();
  applyBitrateColor(streamBitrateEl, streamBitrateUnitEl, kbps, lastStreamActive, obsBitrateTarget.stream);

  const rawStreamTime = d.outputTimecode || '00:00:00';
  const cleanStreamTime = rawStreamTime.split('.')[0] || '00:00:00';
  const streamTimeEl = document.getElementById('stream-time');
  if (streamTimeEl) streamTimeEl.textContent = cleanStreamTime;
  // 재연결 중 멈춘 시간은 새 표본이 아니다. 같은 초 안에서 전진한 시간은 구분한다.
  if (!lastStreamActive || rawStreamTime !== lastLiveTimecode) {
    lastLiveTimecode = lastStreamActive ? rawStreamTime : '';
    publishObsTelemetry({
      connected: true,
      streaming: lastStreamActive,
      kbps: lastStreamKbps || 0,
      fps: lastActiveFps,
      time: cleanStreamTime
    });
  }

  rawCounters.netSkipped = d.outputSkippedFrames || 0;
  rawCounters.netTotal = d.outputTotalFrames || 0;

  if (rawCounters.netTotal < statsOffset.netTotal) {
    statsOffset.netSkipped = 0;
    statsOffset.netTotal = 0;
  }

  renderFrameLoss('net');

  hasReceivedStats = true;
  rawStreamBytes = d.outputBytes || 0;
  updateBytesDisplay();
}

const RECORD_AVG_WINDOW = 12;
const recordAvgState = {
  lastSampleTime: 0,
  lastSampleBytes: 0,
  samples: [],
  avgKbps: 0,
  stagnantSince: 0
};

function resetRecordAvgState() {
  recordAvgState.lastSampleTime = 0;
  recordAvgState.lastSampleBytes = 0;
  recordAvgState.samples = [];
  recordAvgState.avgKbps = 0;
  recordAvgState.stagnantSince = 0;
}

function sampleRecordAverageKbps(currentBytes, isRecording) {
  if (!isRecording || currentBytes <= 0) {
    resetRecordAvgState();
    return { ready: true, avgKbps: 0 };
  }
  const now = performance.now();
  if (recordAvgState.lastSampleTime === 0 || currentBytes < recordAvgState.lastSampleBytes) {
    recordAvgState.lastSampleTime = now;
    recordAvgState.lastSampleBytes = currentBytes;
    recordAvgState.samples = [];
    recordAvgState.avgKbps = 0;
    recordAvgState.stagnantSince = 0;
    return { ready: true, avgKbps: 0 };
  }
  const elapsedMs = now - recordAvgState.lastSampleTime;
  if (elapsedMs < 1000) {
    return { ready: false, avgKbps: recordAvgState.avgKbps };
  }
  if (currentBytes > recordAvgState.lastSampleBytes) {
    const dtSec = elapsedMs / 1000;
    const sampleKbps = Math.round(((currentBytes - recordAvgState.lastSampleBytes) * 8) / (dtSec * 1000));
    recordAvgState.lastSampleBytes = currentBytes;
    recordAvgState.lastSampleTime = now;
    recordAvgState.stagnantSince = 0;
    if (sampleKbps > 0) {
      recordAvgState.samples.push(sampleKbps);
      if (recordAvgState.samples.length > RECORD_AVG_WINDOW) {
        recordAvgState.samples.shift();
      }
      const sum = recordAvgState.samples.reduce((acc, v) => acc + v, 0);
      recordAvgState.avgKbps = Math.round(sum / recordAvgState.samples.length);
    }
    return { ready: true, avgKbps: recordAvgState.avgKbps };
  }
  // 바이트 증가가 없는 상태(일시정지/정체): 2초 이상 정체 시 추정 시간 숨김
  if (recordAvgState.stagnantSince === 0) {
    recordAvgState.stagnantSince = now;
  }
  recordAvgState.lastSampleTime = now;
  if ((now - recordAvgState.stagnantSince) >= 2000) {
    recordAvgState.samples = [];
    recordAvgState.avgKbps = 0;
    return { ready: true, avgKbps: 0 };
  }
  return { ready: false, avgKbps: recordAvgState.avgKbps };
}

function renderRecord(d) {
  updateRecordState(d.outputActive);
  const rawRecTime = d.outputTimecode || '00:00:00';
  const cleanRecTime = rawRecTime.split('.')[0] || '00:00:00';
  hasReceivedStats = true;
  document.getElementById('val-record-time').textContent = cleanRecTime;
  rawRecordBytes = d.outputBytes || 0;
  updateBytesDisplay();

  const recBitrateEl = document.getElementById('val-record-bitrate');
  const recBitrateUnitEl = document.getElementById('label-rec-bitrate-unit');
  const kbps = calcBitrateDelta(recordBitrateState, d.outputBytes, d.outputActive);
  lastRecordActive = !!d.outputActive;
  lastRecordKbps = kbps;
  if (d.outputActive && kbps > 0) {
    if (recBitrateEl) recBitrateEl.textContent = kbps.toLocaleString();
    if (recBitrateUnitEl) recBitrateUnitEl.style.display = 'inline';
  } else {
    if (recBitrateEl) recBitrateEl.textContent = '-';
    if (recBitrateUnitEl) recBitrateUnitEl.style.display = 'none';
  }
  applyBitrateColor(recBitrateEl, recBitrateUnitEl, kbps, lastRecordActive && kbps > 0, obsBitrateTarget.record);

  // 녹화 시에만 1초 간격 이동 평균 비트레이트 기반 남은 녹화 가능 시간(추정) 갱신
  const avgSample = sampleRecordAverageKbps(d.outputBytes || 0, d.outputActive);
  const timeEl = document.getElementById('val-disk-time');
  const needsInitialText = Boolean(d.outputActive && avgSample.avgKbps > 0 && timeEl && !timeEl.textContent && currentFreeDiskBytes > 0);
  if (avgSample.ready || needsInitialText) {
    updateEstimatedRecordTime(d.outputActive, avgSample.avgKbps);
  }
}

let lastRenderedStreamBadgeActive = null;
let lastRenderedRecordBadgeActive = null;

function updateStreamState(active) {
  const nextActive = Boolean(active);
  if (lastRenderedStreamBadgeActive === nextActive) return;
  const badge = document.getElementById('badge-stream-status');
  if (!badge) return;
  lastRenderedStreamBadgeActive = nextActive;
  badge.className = nextActive ? "stats-output-badge is-live" : "stats-output-badge";
  const dot = document.createElement('span');
  dot.setAttribute('aria-hidden', 'true');
  if (nextActive) dot.className = 'dot-pulse';
  const text = document.createElement('span');
  text.textContent = nextActive ? '방송 중' : '방송';
  badge.replaceChildren(dot, text);
}

function updateRecordState(active) {
  const nextActive = Boolean(active);
  if (lastRenderedRecordBadgeActive === nextActive) return;
  const badge = document.getElementById('badge-record-status');
  if (!badge) return;
  lastRenderedRecordBadgeActive = nextActive;
  badge.className = nextActive ? "stats-output-badge is-live" : "stats-output-badge";
  const dot = document.createElement('span');
  dot.setAttribute('aria-hidden', 'true');
  if (nextActive) dot.className = 'dot-pulse';
  const text = document.createElement('span');
  text.textContent = nextActive ? '녹화 중' : '녹화';
  badge.replaceChildren(dot, text);
}

// 데이터 단위 토글 [MB vs GB] (윈도우 탐색기 기준)
function setUnitMode(unit) {
  currentUnit = unit;
  const activeCls = 'px-1.5 py-0.5 rounded font-semibold text-obsBg bg-obsAccent transition-all shadow-sm cursor-pointer';
  const inactiveCls = 'px-1.5 py-0.5 rounded text-obsMuted hover:text-obsText transition-all cursor-pointer';
  document.getElementById('btn-mb').className = unit === 'MB' ? activeCls : inactiveCls;
  document.getElementById('btn-gb').className = unit === 'GB' ? activeCls : inactiveCls;
  if (hasReceivedStats) updateBytesDisplay();
}

function updateBytesDisplay() {
  const isGb = currentUnit === 'GB';
  const divisor = isGb ? (1024 * 1024 * 1024) : (1024 * 1024);
  const digits = isGb ? 2 : 1;

  const sVal = (rawStreamBytes / divisor).toFixed(digits);
  const rVal = (rawRecordBytes / divisor).toFixed(digits);

  document.getElementById('stream-data').textContent = sVal;
  document.getElementById('stream-unit').textContent = currentUnit;
  document.getElementById('rec-data').textContent = rVal;
  document.getElementById('rec-unit').textContent = currentUnit;
}

// 누적 손실만 초기화한다. CPU, 메모리, FPS와 저장 공간은 실시간 값을 유지한다.
function resetStatsAction() {
  sendReq('GetRecordDirectory');
  sendReq('GetStats');
  if (currentRecordDir) fetchTotalDiskSpace(currentRecordDir);

  statsOffset.encSkipped = rawCounters.encSkipped;
  statsOffset.encTotal = rawCounters.encTotal;
  statsOffset.rndSkipped = rawCounters.rndSkipped;
  statsOffset.rndTotal = rawCounters.rndTotal;
  statsOffset.netSkipped = rawCounters.netSkipped;
  statsOffset.netTotal = rawCounters.netTotal;

  document.getElementById('val-enc-total').textContent = '0';
  applyLossThreshold(document.getElementById('val-enc-drop'), document.getElementById('val-enc-pct'), 0, 0, document.getElementById('badge-enc-loss'));

  document.getElementById('val-rnd-total').textContent = '0';
  applyLossThreshold(document.getElementById('val-rnd-drop'), document.getElementById('val-rnd-pct'), 0, 0, document.getElementById('badge-rnd-loss'));

  document.getElementById('val-net-total').textContent = '0';
  applyLossThreshold(document.getElementById('val-net-drop'), document.getElementById('val-net-pct'), 0, 0, document.getElementById('badge-net-loss'));

  const btn = document.getElementById('btn-reset-stats');
  if (btn) {
    btn.classList.add('bg-rose-500/30', 'border-rose-400', 'text-rose-200');
    setTimeout(() => {
      btn.classList.remove('bg-rose-500/30', 'border-rose-400', 'text-rose-200');
    }, 350);
  }
}

function applyStatsDockThemeColors() {
  if (lastActiveFps !== null) {
    applyFpsThreshold(document.getElementById('val-fps'), lastActiveFps, targetFps);
  }
  refreshBitrateColors();
}

function refreshBitrateColors() {
  applyBitrateColor(
    document.getElementById('val-stream-bitrate'),
    document.getElementById('label-stream-bitrate-unit'),
    lastStreamKbps,
    lastStreamActive,
    obsBitrateTarget.stream
  );
  applyBitrateColor(
    document.getElementById('val-record-bitrate'),
    document.getElementById('label-rec-bitrate-unit'),
    lastRecordKbps,
    lastRecordActive && lastRecordKbps > 0,
    obsBitrateTarget.record
  );
}
if (typeof initDockThemeSync === 'function') {
  initDockThemeSync({ onApply: applyStatsDockThemeColors });
}

connectOBS();
window.addEventListener('DOMContentLoaded', () => {
  document.getElementById('btn-mb')?.addEventListener('click', () => setUnitMode('MB'));
  document.getElementById('btn-gb')?.addEventListener('click', () => setUnitMode('GB'));
  document.getElementById('btn-reset-stats')?.addEventListener('click', () => resetStatsAction());
  document.getElementById('btn-toggle-stream-detail')?.addEventListener('click', () => toggleOutputDetailRow('stream'));
  document.getElementById('btn-toggle-record-detail')?.addEventListener('click', () => toggleOutputDetailRow('record'));
  document.getElementById('box-disk-bar')?.addEventListener('click', () => openRecordDirectory());
});