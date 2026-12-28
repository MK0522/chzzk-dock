export const RECORD_AVG_WINDOW = 12;

export function lerpRGB(c1, c2, t) {
  const r = Math.round(c1[0] + (c2[0] - c1[0]) * t);
  const g = Math.round(c1[1] + (c2[1] - c1[1]) * t);
  const b = Math.round(c1[2] + (c2[2] - c1[2]) * t);
  return `rgb(${r}, ${g}, ${b})`;
}

// 0%(빨강) -> 50%(노랑) -> 100%(초록) 연속 그라데이션 (FPS / 비트레이트 공통)
export function getHealthGradientColor(ratio, doc = globalThis.document) {
  const safe = Number.isFinite(ratio) ? ratio : 1;
  const clamped = Math.max(0, Math.min(1, safe));
  const isLight = typeof doc !== 'undefined' && doc?.documentElement?.getAttribute?.('data-theme') === 'light';
  const cRed = isLight ? [190, 18, 60] : [244, 63, 94];
  const cYellow = isLight ? [180, 83, 9] : [251, 191, 36];
  const cGreen = isLight ? [0, 122, 78] : [0, 255, 163];
  return clamped <= 0.5
    ? lerpRGB(cRed, cYellow, clamped / 0.5)
    : lerpRGB(cYellow, cGreen, (clamped - 0.5) / 0.5);
}

// OBS 손실률 공식 기준 색상 적용 (< 1.0% 정상, 1.0% ~ 4.9% 경고 노랑, >= 5.0% 위험 빨강)
export function applyLossThreshold(dropEl, pctEl, dropCount, totalCount, badgeEl) {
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

export function applyFpsThreshold(fpsEl, activeFps, target = 60, doc = globalThis.document) {
  if (!fpsEl || activeFps === null || activeFps === undefined) return;
  fpsEl.textContent = activeFps.toFixed(2);
  const unitEl = doc?.getElementById('label-fps-unit');
  const ratio = target > 0 ? (activeFps / target) : 1;
  const color = getHealthGradientColor(ratio, doc);
  fpsEl.className = 'mono-num font-bold text-[14.5px] tracking-tight';
  fpsEl.style.color = color;
  if (unitEl) {
    unitEl.className = 'text-[11px] font-normal';
    unitEl.style.color = color;
  }
}

// CQP처럼 목표 비트레이트가 없는 모드에서는 데이터 크기와 같은 색을 쓴다.
export function applyBitrateColor(valEl, unitEl, kbps, isActive, targetCfg, doc = globalThis.document) {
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

  const color = getHealthGradientColor(kbps / targetCfg.targetKbps, doc);

  valEl.className = 'font-bold';
  valEl.style.color = color;
  if (unitEl) {
    unitEl.className = 'text-[11px] font-normal';
    unitEl.style.color = color;
  }
}

// 실시간 비트레이트 산출 (OBS v5 outputBytes 델타 연산 공통 헬퍼)
export function calcBitrateDelta(state, currentBytes, isActive, nowFn) {
  if (!isActive || currentBytes <= 0) {
    state.lastBytes = 0;
    state.lastTime = 0;
    state.kbps = 0;
    return 0;
  }
  const now = nowFn();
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

export function createRecordAverageSampler(nowFn) {
  const state = {
    lastSampleTime: 0,
    lastSampleBytes: 0,
    samples: [],
    avgKbps: 0,
    stagnantSince: 0
  };

  function reset() {
    state.lastSampleTime = 0;
    state.lastSampleBytes = 0;
    state.samples = [];
    state.avgKbps = 0;
    state.stagnantSince = 0;
  }

  function sample(currentBytes, isRecording) {
    if (!isRecording || currentBytes <= 0) {
      reset();
      return { ready: true, avgKbps: 0 };
    }
    const now = nowFn();
    if (state.lastSampleTime === 0 || currentBytes < state.lastSampleBytes) {
      state.lastSampleTime = now;
      state.lastSampleBytes = currentBytes;
      state.samples = [];
      state.avgKbps = 0;
      state.stagnantSince = 0;
      return { ready: true, avgKbps: 0 };
    }
    const elapsedMs = now - state.lastSampleTime;
    if (elapsedMs < 1000) {
      return { ready: false, avgKbps: state.avgKbps };
    }
    if (currentBytes > state.lastSampleBytes) {
      const dtSec = elapsedMs / 1000;
      const sampleKbps = Math.round(((currentBytes - state.lastSampleBytes) * 8) / (dtSec * 1000));
      state.lastSampleBytes = currentBytes;
      state.lastSampleTime = now;
      state.stagnantSince = 0;
      if (sampleKbps > 0) {
        state.samples.push(sampleKbps);
        if (state.samples.length > RECORD_AVG_WINDOW) {
          state.samples.shift();
        }
        const sum = state.samples.reduce((acc, v) => acc + v, 0);
        state.avgKbps = Math.round(sum / state.samples.length);
      }
      return { ready: true, avgKbps: state.avgKbps };
    }
    // 바이트 증가가 없는 상태(일시정지/정체): 2초 이상 정체 시 추정 시간 숨김
    if (state.stagnantSince === 0) {
      state.stagnantSince = now;
    }
    state.lastSampleTime = now;
    if ((now - state.stagnantSince) >= 2000) {
      state.samples = [];
      state.avgKbps = 0;
      return { ready: true, avgKbps: 0 };
    }
    return { ready: false, avgKbps: state.avgKbps };
  }

  return { reset, sample };
}
