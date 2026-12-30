import {
  applyBitrateColor,
  applyFpsThreshold,
  applyLossThreshold,
  calcBitrateDelta,
  createRecordAverageSampler
} from './metrics.js';
import { createDiagnosisController } from './diagnosis.js';
import { createStorageController } from './storage.js';
import { createObsSocketClient, MAX_LOADING_RETRIES } from './obs-socket.js';

export function createStatsDock(env = globalThis) {
  const doc = env.document;
  const win = env.window;
  const consoleObj = env.console || console;
  const perfNow = () => (env.performance ? env.performance.now() : performance.now());
  const setTimeoutFn = (fn, ms) => (env.setTimeout ? env.setTimeout(fn, ms) : setTimeout(fn, ms));
  const clearTimeoutFn = (id) => (env.clearTimeout ? env.clearTimeout(id) : clearTimeout(id));
  const api = env.chzzkApi;
  const storageStore = env.localStorage;
  const webSocketCtor = env.WebSocket;
  const BroadcastChannelCtor = env.BroadcastChannel;

  let currentUnit = 'MB'; // 'MB' or 'GB' (윈도우 탐색기 기준 1024 단위)
  let rawStreamBytes = 0;
  let rawRecordBytes = 0;
  let hasReceivedStats = false;
  let obsConnState = 'connecting';
  let targetFps = 60;
  let lastActiveFps = null;
  let lastStreamActive = false;
  let lastRecordActive = false;
  let lastLiveTimecode = '';
  let lastStreamKbps = 0;
  let lastRecordKbps = 0;
  let lastRenderedStreamBadgeActive = null;
  let lastRenderedRecordBadgeActive = null;

  let obsBitrateTarget = {
    stream: { targetKbps: 0, fixed: false },
    record: { targetKbps: 0, fixed: false }
  };

  const outputDetailVisible = { stream: false, record: false };
  const statsOffset = {
    encSkipped: 0,
    encTotal: 0,
    rndSkipped: 0,
    rndTotal: 0,
    netSkipped: 0,
    netTotal: 0
  };
  const rawCounters = { ...statsOffset };
  const streamBitrateState = { lastBytes: 0, lastTime: 0, kbps: 0 };
  const recordBitrateState = { lastBytes: 0, lastTime: 0, kbps: 0 };
  const recordAvg = createRecordAverageSampler(perfNow);

  const obsTelemetryChannel = (typeof BroadcastChannelCtor === 'function')
    ? new BroadcastChannelCtor('chzzk_obs_telemetry')
    : null;
  function publishObsTelemetry(sample) {
    try { obsTelemetryChannel?.postMessage(sample); } catch (_) {}
  }

  function applyOutputDetailVisibility() {
    const box = doc.getElementById('box-output-details-table');
    for (const type of ['stream', 'record']) {
      const visible = outputDetailVisible[type];
      const row = doc.getElementById('row-' + type + '-detail');
      const button = doc.getElementById('btn-toggle-' + type + '-detail');
      const table = doc.getElementById('table-' + type + '-detail');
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
      storageStore.setItem('chzzk_stats_detail_' + type, outputDetailVisible[type] ? '1' : '0');
    } catch (_) {}
    applyOutputDetailVisibility();
  }

  try {
    outputDetailVisible.stream = storageStore.getItem('chzzk_stats_detail_stream') === '1';
    outputDetailVisible.record = storageStore.getItem('chzzk_stats_detail_record') === '1';
  } catch (_) {}
  applyOutputDetailVisibility();

  function updateStreamState(active) {
    const nextActive = active == null ? null : Boolean(active);
    if (lastRenderedStreamBadgeActive === nextActive) return;
    const badge = doc.getElementById('badge-stream-status');
    if (!badge) return;
    lastRenderedStreamBadgeActive = nextActive;
    badge.className = nextActive ? 'stats-output-badge is-live' : 'stats-output-badge';
    const dot = doc.createElement('span');
    dot.setAttribute('aria-hidden', 'true');
    if (nextActive) dot.className = 'dot-pulse';
    const text = doc.createElement('span');
    text.textContent = nextActive === null ? '방송 미확인' : nextActive ? '방송 중' : '방송';
    badge.replaceChildren(dot, text);
  }

  function updateRecordState(active) {
    const nextActive = active == null ? null : Boolean(active);
    if (lastRenderedRecordBadgeActive === nextActive) return;
    const badge = doc.getElementById('badge-record-status');
    if (!badge) return;
    lastRenderedRecordBadgeActive = nextActive;
    badge.className = nextActive ? 'stats-output-badge is-live' : 'stats-output-badge';
    const dot = doc.createElement('span');
    dot.setAttribute('aria-hidden', 'true');
    if (nextActive) dot.className = 'dot-pulse';
    const text = doc.createElement('span');
    text.textContent = nextActive === null ? '녹화 미확인' : nextActive ? '녹화 중' : '녹화';
    badge.replaceChildren(dot, text);
  }

  let socketClient;
  const storage = createStorageController({
    doc,
    api,
    perfNow,
    setTimeoutFn,
    clearTimeoutFn,
    consoleObj,
    isSocketOpen: () => socketClient.isOpen(),
    sendReq: (type, data) => socketClient.sendReq(type, data)
  });

  const diagnosis = createDiagnosisController({
    doc,
    api,
    perfNow,
    getConnState: () => obsConnState,
    getLastHandshakeFailure: () => socketClient.getLastHandshakeFailure()
  });

  function setStatsConnectionUI(state, attempt = 0) {
    if (state !== 'connected' && obsConnState === 'connected') {
      updateStreamState(null);
      updateRecordState(null);
      storage.clearFreeDisk();
      publishObsTelemetry({ connected: false });
    }
    obsConnState = state;
    const connEl = doc.getElementById('stats-connection');
    const mainEl = doc.getElementById('stats-main');
    const makeSpinnerSvg = () => {
      const svg = doc.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.setAttribute('class', 'w-3 h-3 animate-spin shrink-0');
      svg.setAttribute('viewBox', '0 0 24 24');
      svg.setAttribute('fill', 'none');
      svg.setAttribute('stroke', 'currentColor');
      svg.setAttribute('stroke-width', '2.4');
      const path = doc.createElementNS('http://www.w3.org/2000/svg', 'path');
      path.setAttribute('d', 'M21 12a9 9 0 1 1-6.219-8.56');
      svg.appendChild(path);
      return svg;
    };
    if (state === 'connected') {
      diagnosis.clear();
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
      diagnosis.resetPin();
      if (connEl) {
        connEl.className = 'text-[10px] text-amber-400 inline-flex items-center gap-1 font-medium';
        const label = state === 'retrying'
          ? `OBS 재연결 중... (${attempt}/${MAX_LOADING_RETRIES})`
          : 'OBS 연결 중...';
        const labelSpan = doc.createElement('span');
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
        const labelSpan = doc.createElement('span');
        labelSpan.textContent = label;
        const qSpan = doc.createElement('span');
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
      storage.clearFreeDisk();
      if (mainEl) mainEl.classList.add('opacity-65');
      diagnosis.fetchObsWsDiagnosis(false);
    }
  }

  function renderFrameLoss(kind) {
    const skippedKey = kind + 'Skipped';
    const totalKey = kind + 'Total';
    const dropped = Math.max(0, rawCounters[skippedKey] - statsOffset[skippedKey]);
    const total = Math.max(0, rawCounters[totalKey] - statsOffset[totalKey]);
    doc.getElementById('val-' + kind + '-total').textContent = total.toLocaleString();
    applyLossThreshold(
      doc.getElementById('val-' + kind + '-drop'),
      doc.getElementById('val-' + kind + '-pct'),
      dropped,
      total,
      doc.getElementById('badge-' + kind + '-loss')
    );
  }

  function updateBytesDisplay() {
    const isGb = currentUnit === 'GB';
    const divisor = isGb ? (1024 * 1024 * 1024) : (1024 * 1024);
    const digits = isGb ? 2 : 1;

    const sVal = (rawStreamBytes / divisor).toFixed(digits);
    const rVal = (rawRecordBytes / divisor).toFixed(digits);

    doc.getElementById('stream-data').textContent = sVal;
    doc.getElementById('stream-unit').textContent = currentUnit;
    doc.getElementById('rec-data').textContent = rVal;
    doc.getElementById('rec-unit').textContent = currentUnit;
  }

  function setUnitMode(unit) {
    currentUnit = unit;
    const activeCls = 'px-1.5 py-0.5 rounded font-semibold text-obsBg bg-obsAccent transition-all shadow-sm cursor-pointer';
    const inactiveCls = 'px-1.5 py-0.5 rounded text-obsMuted hover:text-obsText transition-all cursor-pointer';
    doc.getElementById('btn-mb').className = unit === 'MB' ? activeCls : inactiveCls;
    doc.getElementById('btn-gb').className = unit === 'GB' ? activeCls : inactiveCls;
    if (hasReceivedStats) updateBytesDisplay();
  }

  function renderStats(d) {
    doc.getElementById('val-cpu').textContent = (d.cpuUsage || 0).toFixed(2);
    doc.getElementById('val-mem').textContent = (d.memoryUsage || 0).toFixed(1);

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
    applyFpsThreshold(doc.getElementById('val-fps'), lastActiveFps, targetFps, doc);
    doc.getElementById('val-render-time').textContent = (d.averageFrameRenderTime || 0).toFixed(1);
    renderFrameLoss('rnd');

    storage.applyAvailableDiskSpace(d.availableDiskSpace);
  }

  function renderStream(d) {
    updateStreamState(d.outputActive);

    const kbps = d.outputKbitsPerSec > 0 ? d.outputKbitsPerSec : calcBitrateDelta(streamBitrateState, d.outputBytes, d.outputActive, perfNow);
    lastStreamActive = !!d.outputActive;
    lastStreamKbps = kbps;
    const streamBitrateEl = doc.getElementById('val-stream-bitrate');
    const streamBitrateUnitEl = doc.getElementById('label-stream-bitrate-unit');
    if (streamBitrateEl) streamBitrateEl.textContent = kbps.toLocaleString();
    applyBitrateColor(streamBitrateEl, streamBitrateUnitEl, kbps, lastStreamActive, obsBitrateTarget.stream, doc);

    const rawStreamTime = d.outputTimecode || '00:00:00';
    const cleanStreamTime = rawStreamTime.split('.')[0] || '00:00:00';
    const streamTimeEl = doc.getElementById('stream-time');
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

  function renderRecord(d) {
    updateRecordState(d.outputActive);
    const rawRecTime = d.outputTimecode || '00:00:00';
    const cleanRecTime = rawRecTime.split('.')[0] || '00:00:00';
    hasReceivedStats = true;
    doc.getElementById('val-record-time').textContent = cleanRecTime;
    rawRecordBytes = d.outputBytes || 0;
    updateBytesDisplay();

    const recBitrateEl = doc.getElementById('val-record-bitrate');
    const recBitrateUnitEl = doc.getElementById('label-rec-bitrate-unit');
    const kbps = calcBitrateDelta(recordBitrateState, d.outputBytes, d.outputActive, perfNow);
    lastRecordActive = !!d.outputActive;
    lastRecordKbps = kbps;
    if (d.outputActive && kbps > 0) {
      if (recBitrateEl) recBitrateEl.textContent = kbps.toLocaleString();
      if (recBitrateUnitEl) recBitrateUnitEl.style.display = 'inline';
    } else {
      if (recBitrateEl) recBitrateEl.textContent = '-';
      if (recBitrateUnitEl) recBitrateUnitEl.style.display = 'none';
    }
    applyBitrateColor(recBitrateEl, recBitrateUnitEl, kbps, lastRecordActive && kbps > 0, obsBitrateTarget.record, doc);

    // 녹화 시에만 1초 간격 이동 평균 비트레이트 기반 남은 녹화 가능 시간(추정) 갱신
    const avgSample = recordAvg.sample(d.outputBytes || 0, d.outputActive);
    const timeEl = doc.getElementById('val-disk-time');
    const needsInitialText = Boolean(d.outputActive && avgSample.avgKbps > 0 && timeEl && !timeEl.textContent && storage.getCurrentFreeDiskBytes() > 0);
    if (avgSample.ready || needsInitialText) {
      storage.updateEstimatedRecordTime(d.outputActive, avgSample.avgKbps);
    }
  }

  function refreshBitrateColors() {
    applyBitrateColor(
      doc.getElementById('val-stream-bitrate'),
      doc.getElementById('label-stream-bitrate-unit'),
      lastStreamKbps,
      lastStreamActive,
      obsBitrateTarget.stream,
      doc
    );
    applyBitrateColor(
      doc.getElementById('val-record-bitrate'),
      doc.getElementById('label-rec-bitrate-unit'),
      lastRecordKbps,
      lastRecordActive && lastRecordKbps > 0,
      obsBitrateTarget.record,
      doc
    );
  }

  function applyStatsDockThemeColors() {
    if (lastActiveFps !== null) {
      applyFpsThreshold(doc.getElementById('val-fps'), lastActiveFps, targetFps, doc);
    }
    refreshBitrateColors();
  }

  async function fetchObsBitrateTarget(profileName) {
    if (!profileName || typeof api?.getObsBitrateTarget !== 'function') return;
    try {
      const res = await api.getObsBitrateTarget(profileName);
      if (!res.ok) return;
      const data = await res.json();
      if (data && data.stream && data.record) {
        obsBitrateTarget = data;
        refreshBitrateColors();
      }
    } catch (_) {}
  }

  function resetStatsAction() {
    socketClient.sendReq('GetRecordDirectory');
    socketClient.sendReq('GetStats');
    storage.retryIfDirKnown();

    statsOffset.encSkipped = rawCounters.encSkipped;
    statsOffset.encTotal = rawCounters.encTotal;
    statsOffset.rndSkipped = rawCounters.rndSkipped;
    statsOffset.rndTotal = rawCounters.rndTotal;
    statsOffset.netSkipped = rawCounters.netSkipped;
    statsOffset.netTotal = rawCounters.netTotal;

    doc.getElementById('val-enc-total').textContent = '0';
    applyLossThreshold(doc.getElementById('val-enc-drop'), doc.getElementById('val-enc-pct'), 0, 0, doc.getElementById('badge-enc-loss'));

    doc.getElementById('val-rnd-total').textContent = '0';
    applyLossThreshold(doc.getElementById('val-rnd-drop'), doc.getElementById('val-rnd-pct'), 0, 0, doc.getElementById('badge-rnd-loss'));

    doc.getElementById('val-net-total').textContent = '0';
    applyLossThreshold(doc.getElementById('val-net-drop'), doc.getElementById('val-net-pct'), 0, 0, doc.getElementById('badge-net-loss'));

    const btn = doc.getElementById('btn-reset-stats');
    if (btn) {
      btn.classList.add('bg-rose-500/30', 'border-rose-400', 'text-rose-200');
      setTimeoutFn(() => {
        btn.classList.remove('bg-rose-500/30', 'border-rose-400', 'text-rose-200');
      }, 350);
    }
  }

  const dock = {
    renderStats,
    renderStream,
    renderRecord,
    applyFpsThreshold: (el, fps, target) => applyFpsThreshold(el, fps, target, doc),
    applyBitrateColor: (valEl, unitEl, kbps, active, targetCfg) => applyBitrateColor(valEl, unitEl, kbps, active, targetCfg, doc),
    fetchObsBitrateTarget,
    fetchTotalDiskSpace: storage.fetchTotalDiskSpace,
    updateRecordDirectoryUI: storage.updateRecordDirectoryUI,
    resetStatsAction,
    toggleOutputDetailRow,
    getTargetFps: () => targetFps,
    getCachedTotalDiskBytes: storage.getCachedTotalDiskBytes,
    handleMessage: null
  };

  function handleRequestResult(result) {
    const data = result.responseData;
    if (!data || result.requestStatus?.result === false) return;
    const type = result.requestType || result.requestId?.split('-')[0];

    if (type === 'GetStats') {
      dock.renderStats(data);
    } else if (type === 'GetStreamStatus') {
      if (result.requestStatus?.result !== true || typeof data.outputActive !== 'boolean') return;
      if (data.outputActive && !/^\d+:[0-5]\d:[0-5]\d(?:\.\d+)?$/.test(data.outputTimecode)) return;
      dock.renderStream(data);
    } else if (type === 'GetRecordStatus') {
      dock.renderRecord(data);
    } else if (type === 'GetRecordDirectory') {
      storage.updateRecordDirectoryUI(data.recordDirectory);
    } else if (type === 'GetVideoSettings') {
      if (data.fpsNumerator && data.fpsDenominator) {
        targetFps = (data.fpsNumerator / data.fpsDenominator) || 60;
        if (lastActiveFps !== null) {
          applyFpsThreshold(doc.getElementById('val-fps'), lastActiveFps, targetFps, doc);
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
        socketClient.sendReq('GetRecordDirectory');
      } else if (msg.d.eventType === 'CurrentProfileChanged') {
        socketClient.sendReq('GetRecordDirectory');
        socketClient.sendReq('GetVideoSettings');
        socketClient.sendReq('GetProfileList');
      }
    }
  }

  dock.handleMessage = handleMessage;

  socketClient = createObsSocketClient({
    api,
    webSocketCtor,
    perfNow,
    setTimeoutFn,
    clearTimeoutFn,
    consoleObj,
    onConnectionState: setStatsConnectionUI,
    onMessage: handleMessage
  });

  diagnosis.initListeners();

  win.addEventListener('pagehide', () => {
    socketClient.dispose();
    try { if (obsTelemetryChannel) obsTelemetryChannel.close(); } catch (_) {}
  }, { once: true });

  if (typeof env.initDockThemeSync === 'function') {
    env.initDockThemeSync({ onApply: applyStatsDockThemeColors });
  }

  socketClient.connectOBS();
  win.addEventListener('DOMContentLoaded', () => {
    doc.getElementById('btn-mb')?.addEventListener('click', () => setUnitMode('MB'));
    doc.getElementById('btn-gb')?.addEventListener('click', () => setUnitMode('GB'));
    doc.getElementById('btn-reset-stats')?.addEventListener('click', () => resetStatsAction());
    doc.getElementById('btn-toggle-stream-detail')?.addEventListener('click', () => toggleOutputDetailRow('stream'));
    doc.getElementById('btn-toggle-record-detail')?.addEventListener('click', () => toggleOutputDetailRow('record'));
    doc.getElementById('box-disk-bar')?.addEventListener('click', () => storage.openRecordDirectory());
  });

  return dock;
}

if (typeof window !== 'undefined' && typeof document !== 'undefined' && !globalThis.__CHZZK_STATS_MANUAL_INIT__) {
  createStatsDock(globalThis);
}
