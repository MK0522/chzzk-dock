export function createDiagnosisController({ doc, api, perfNow, getConnState, getLastHandshakeFailure }) {
  let obsDiagData = null;
  let obsDiagLastFetchedAt = 0;
  let obsDiagInFlight = false;
  let obsDiagPinned = false;

  function renderObsDiagnosisPopover(d) {
    const titleEl = doc.getElementById('stats-diag-title');
    const obsEl = doc.getElementById('stats-diag-obs');
    const portEl = doc.getElementById('stats-diag-port');
    const stateEl = doc.getElementById('stats-diag-state');
    const summaryEl = doc.getElementById('stats-diag-summary');
    const hintEl = doc.getElementById('stats-diag-hint');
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

    const lastFailure = getLastHandshakeFailure();
    if (d.status === 'ws_listening' && lastFailure) {
      titleEl.textContent = 'OBS 포트는 열려 있으나 연결에 실패했습니다';
      summaryEl.textContent = lastFailure;
      hintEl.textContent = 'IPv4와 IPv6 로컬 주소에 번갈아 다시 연결합니다.';
    } else {
      summaryEl.textContent = d.summary || '';
      hintEl.textContent = d.hint || '';
    }
  }

  async function fetchObsWsDiagnosis(force = false) {
    if (typeof api?.getObsWsDiagnosis !== 'function') return;
    const now = perfNow();
    if (obsDiagInFlight) return;
    if (!force && obsDiagLastFetchedAt > 0 && (now - obsDiagLastFetchedAt) < 3000) return;

    obsDiagInFlight = true;
    try {
      const res = await api.getObsWsDiagnosis();
      if (res && res.ok) {
        obsDiagData = await res.json();
        obsDiagLastFetchedAt = perfNow();
        renderObsDiagnosisPopover(obsDiagData);
      }
    } catch (_) {
      // 백엔드 일시 응답 지연 시 기본 안내 유지
    } finally {
      obsDiagInFlight = false;
    }
  }

  function setObsDiagnosisPopoverVisible(show) {
    const pop = doc.getElementById('stats-conn-help-popover');
    if (!pop || !pop.classList) return;
    if (show && getConnState() === 'disconnected') {
      pop.classList.remove('hidden');
      renderObsDiagnosisPopover(obsDiagData);
      fetchObsWsDiagnosis(false);
    } else {
      pop.classList.add('hidden');
    }
  }

  function initListeners() {
    const wrap = doc.getElementById('stats-connection-wrap');
    const connEl = doc.getElementById('stats-connection');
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
        if (getConnState() !== 'disconnected') return;
        e.stopPropagation();
        obsDiagPinned = !obsDiagPinned;
        setObsDiagnosisPopoverVisible(obsDiagPinned);
      });
    }
    if (typeof doc.addEventListener === 'function') {
      doc.addEventListener('click', (e) => {
        if (!obsDiagPinned) return;
        if (!wrap.contains(e.target)) {
          obsDiagPinned = false;
          setObsDiagnosisPopoverVisible(false);
        }
      });
    }
  }

  return {
    renderObsDiagnosisPopover,
    fetchObsWsDiagnosis,
    setObsDiagnosisPopoverVisible,
    initListeners,
    clear() {
      obsDiagPinned = false;
      obsDiagData = null;
      obsDiagLastFetchedAt = 0;
      setObsDiagnosisPopoverVisible(false);
    },
    resetPin() {
      obsDiagPinned = false;
      setObsDiagnosisPopoverVisible(false);
    }
  };
}
