function formatPathForTooltip(fullPath) {
  if (!fullPath) return '폴더 경로 없음';
  const slashNorm = fullPath.replace(/\//g, '\\');
  let end = slashNorm.length;
  while (end > 0 && slashNorm[end - 1] === '\\') end--;
  const norm = slashNorm.slice(0, end);
  if (norm.length <= 30) return norm;
  const parts = norm.split('\\');
  const folder = parts[parts.length - 1];
  return `${parts[0]}\\...\\${folder.length > 10 ? folder.slice(0, 10) + '...' : folder}`;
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

export function createStorageController({ doc, api, perfNow, setTimeoutFn, clearTimeoutFn, consoleObj, isSocketOpen, sendReq }) {
  let currentRecordDir = '';
  let lastFetchedDrive = '';
  let diskRequest = null;
  let cachedTotalDiskBytes = 0;
  let diskRetryAfter = 0;
  let currentFreeDiskBytes = null;
  let pendingOpenRecordDirResolve = null;

  function renderDiskSpace(usedBytes, totalBytes) {
    const validTotal = Number.isFinite(totalBytes) && totalBytes > 0;
    const known = validTotal && Number.isFinite(usedBytes) && usedBytes >= 0 && usedBytes <= totalBytes;
    const usedPct = known ? (usedBytes / totalBytes) * 100 : 0;
    const capacity = !known ? 'unknown' : usedPct >= 90 ? 'critical' : usedPct >= 80 ? 'warning' : 'healthy';
    const storage = doc.getElementById('stats-storage');
    if (storage?.dataset) storage.dataset.capacity = capacity;
    doc.getElementById('label-disk-state').textContent =
      { healthy: '여유', warning: '주의', critical: '부족', unknown: '확인 불가' }[capacity];
    doc.getElementById('bar-disk-used').style.width = usedPct + '%';

    const meter = doc.getElementById('disk-usage-meter');
    meter?.setAttribute?.('role', known ? 'meter' : 'img');
    meter?.setAttribute?.('aria-label', known ? '디스크 사용량' : '디스크 사용량 확인 불가');
    const meterAttrs = { 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(usedPct) };
    for (const [key, value] of Object.entries(meterAttrs)) {
      if (known) meter?.setAttribute?.(key, value);
      else meter?.removeAttribute?.(key);
    }
    doc.getElementById('label-disk-total').textContent = validTotal ? formatTotalDiskSize(totalBytes) : '—';
    const labelPct = doc.getElementById('label-disk-pct');
    const labelFree = doc.getElementById('label-disk-free');
    if (!known) {
      labelPct.textContent = '—';
      labelFree.textContent = currentFreeDiskBytes == null ? '—' : formatFreeDisk(currentFreeDiskBytes);
      doc.getElementById('val-disk-time').textContent = '';
      return;
    }

    currentFreeDiskBytes = totalBytes - usedBytes;
    labelPct.textContent = usedPct.toFixed(1) + '% 사용 중';
    labelFree.textContent = formatFreeDisk(currentFreeDiskBytes);
  }

  function formatFreeDisk(free) {
    const MB = 1024 * 1024;
    const GB = MB * 1024;
    const freeStr = free >= GB ? (free / GB).toFixed(1) + ' GB' :
      (free >= MB ? Math.round(free / MB) : +(free / MB).toFixed(2)) + ' MB';
    return freeStr + ' 여유';
  }

  // 같은 드라이브라도 전체 용량을 아직 받지 못했으면 다시 조회한다.
  function fetchTotalDiskSpace(path) {
    if (!path) return;
    const drive = /^[a-z]:[\\/]/i.test(path) ? path.charAt(0).toUpperCase() : '';
    const driveEl = doc.getElementById('label-disk-drive');
    if (!drive) {
      if (driveEl) driveEl.textContent = '공유';
      if (lastFetchedDrive) currentFreeDiskBytes = null;
      lastFetchedDrive = '';
      diskRequest = null;
      cachedTotalDiskBytes = 0;
      doc.getElementById('label-disk-total').title = '';
      renderDiskSpace(null, null);
      return;
    }
    if (driveEl) driveEl.textContent = `${drive}:`;
    if (drive === lastFetchedDrive && (cachedTotalDiskBytes > 0 || diskRequest)) return;
    const driveChanged = drive !== lastFetchedDrive;
    lastFetchedDrive = drive;
    diskRetryAfter = perfNow() + 10000;
    const request = {};
    diskRequest = request;
    cachedTotalDiskBytes = 0;
    if (driveChanged) currentFreeDiskBytes = null;
    renderDiskSpace(null, null);

    api.getDiskTotal(drive)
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
          const labelTotal = doc.getElementById('label-disk-total');
          if (labelTotal) {
            labelTotal.textContent = displaySpec;
            labelTotal.title = `윈도우 탐색기 인식: ${explorerSize}\n(총 ${data.totalBytes.toLocaleString()} 바이트)`;
          }
          if (currentFreeDiskBytes !== null) {
            renderDiskSpace(Math.max(0, cachedTotalDiskBytes - currentFreeDiskBytes), cachedTotalDiskBytes);
          }
        }
      })
      .catch(() => {})
      .finally(() => { if (diskRequest === request) diskRequest = null; });
  }

  function updateRecordDirectoryUI(fullPath) {
    if (!fullPath) return;
    currentRecordDir = fullPath;
    const box = doc.getElementById('box-disk-bar');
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
    if (isSocketOpen()) {
      try {
        targetDir = await new Promise((resolve) => {
          const timer = setTimeoutFn(() => {
            if (pendingOpenRecordDirResolve === done) pendingOpenRecordDirResolve = null;
            resolve(currentRecordDir);
          }, 300);
          const done = (dir) => {
            clearTimeoutFn(timer);
            resolve(dir || currentRecordDir);
          };
          pendingOpenRecordDirResolve = done;
          sendReq('GetRecordDirectory');
        });
      } catch (_) {}
    }
    if (!targetDir) return;
    api.openFolder(targetDir).catch(() => {
      consoleObj.log('[Stats] 파일 탐색기 열기 요청:', targetDir);
    });
  }

  // 녹화 진행 시에만 실시간 비트레이트 기반 남은 녹화 가능 시간 계산 (바 아래 표시)
  function updateEstimatedRecordTime(isRecording, bitrateKbps) {
    const timeEl = doc.getElementById('val-disk-time');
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

  function applyAvailableDiskSpace(availableDiskSpaceMb) {
    if (!Number.isFinite(availableDiskSpaceMb) || availableDiskSpaceMb < 0) return;
    const freeBytes = availableDiskSpaceMb * 1024 * 1024;
    currentFreeDiskBytes = freeBytes;
    if (!lastFetchedDrive && currentRecordDir) {
      doc.getElementById('label-disk-free').textContent = formatFreeDisk(freeBytes);
    } else if (cachedTotalDiskBytes > 0) {
      renderDiskSpace(Math.max(0, cachedTotalDiskBytes - freeBytes), cachedTotalDiskBytes);
    } else if (currentRecordDir && !diskRequest && perfNow() >= diskRetryAfter) {
      fetchTotalDiskSpace(currentRecordDir);
    }
  }

  return {
    fetchTotalDiskSpace,
    updateRecordDirectoryUI,
    openRecordDirectory,
    updateEstimatedRecordTime,
    applyAvailableDiskSpace,
    clearFreeDisk() {
      currentFreeDiskBytes = null;
      renderDiskSpace(null, cachedTotalDiskBytes);
    },
    retryIfDirKnown() {
      if (currentRecordDir) fetchTotalDiskSpace(currentRecordDir);
    },
    getCachedTotalDiskBytes: () => cachedTotalDiskBytes,
    getCurrentFreeDiskBytes: () => currentFreeDiskBytes
  };
}
