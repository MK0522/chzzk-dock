var serverConfig = {};

async function handleSessionExpired() {
  // 백엔드에 저장된 NID_AUT가 있는지 확인 (백엔드 자동 갱신 중일 수 있으므로 즉시 파기 방지)
  try {
    const cRes = await apiFetch('/config');
    if (cRes.ok) {
      const cfg = await cRes.json();
      if (cfg && cfg.nid_aut) {
        const userRes = await apiFetch('/chzzkdock/user-status');
        if (userRes.ok) {
          const uContent = await userRes.json();
          if (uContent && (uContent.loggedIn === true || uContent.channelId)) {
            return;
          }
        }
      }
    }
  } catch (e) {}

  userChannelId = "";
  window.resetThumbnailAccountState?.();
  window.chatSettings?.reset();
  if (typeof resetDonationAccountState === 'function') resetDonationAccountState();
  currentChannelName = "";
  currentChannelAvatarUrl = "";
  const elChannelName = document.getElementById('header-channel-name');
  const elLoginBox = document.getElementById('header-login-required-btn');
  const headerAvatarImg = document.getElementById('header-avatar-img');
  const headerLiveSvg = document.getElementById('header-live-svg');
  const headerLiveIcon = document.getElementById('header-live-icon');
  const popoverMenu = document.getElementById('channel-popover-menu');

  if (elChannelName) elChannelName.style.display = 'none';
  if (elLoginBox) elLoginBox.style.display = 'inline-flex';
  if (headerAvatarImg) { headerAvatarImg.src = ''; headerAvatarImg.classList.add('hidden'); }
  if (headerLiveSvg) headerLiveSvg.classList.remove('hidden');
  if (headerLiveIcon) {
    headerLiveIcon.classList.remove('is-live');
    headerLiveIcon.style?.removeProperty?.('border');
  }
  if (popoverMenu) {
    popoverMenu.classList.add('hidden');
    if (typeof stopChannelPopoverPolling === 'function') stopChannelPopoverPolling();
  }
  if (typeof liveCheckTimeout !== 'undefined') clearTimeout(liveCheckTimeout);

  if (typeof closeAccountSourceUrls === 'function') closeAccountSourceUrls();
  if (typeof closeMyPageModal === 'function') closeMyPageModal();
  if (typeof setBroadcastFormLocked === 'function') setBroadcastFormLocked(true);
}

async function loadServerConfig() {
  try {
    const res = await apiFetch('/config');
    if (res.ok) {
      serverConfig = await res.json();
      const offlineBanner = document.getElementById('dock-server-offline-banner');
      if (offlineBanner) offlineBanner.classList.add('hidden');
      return;
    }
  } catch (e) {
    const offlineBanner = document.getElementById('dock-server-offline-banner');
    if (offlineBanner) offlineBanner.classList.remove('hidden');
    if (typeof showToast === 'function') {
      showToast('⚠️ 로컬 서버 연결 실패', 'warn', 'chzzk-dock.exe 로컬 서버가 실행 중인지 확인하세요.');
    }
  }
}

async function resolveChannelId() {
  if (userChannelId) return userChannelId;
  try {
    const res = await apiFetch('/chzzkdock/user-status');
    if (res.ok) {
      const content = await res.json();
      if (content && (content.loggedIn === true || content.channelId)) {
        userChannelId = content.channelId || "";
        return userChannelId;
      }
    }
  } catch (e) {
    console.warn('resolveChannelId 실패:', e);
  }
  return "";
}

var confirmModalResolver = null;
var confirmModalDismissHandler = null;
var confirmModalCloseHandler = null;

function escapeHtml(str) {
  if (str == null) return '';
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function safeHttpUrl(raw) {
  if (!raw || typeof raw !== 'string') return '';
  let trimmed = raw.trim();
  if (!trimmed || /[\r\n\x00]/.test(trimmed)) return '';
  if (trimmed.startsWith('//')) trimmed = 'https:' + trimmed;
  if (typeof URL === 'function') {
    try {
      const u = new URL(trimmed);
      if ((u.protocol === 'https:' || u.protocol === 'http:') && !u.username && !u.password) {
        return u.href;
      }
    } catch (_) {}
    return '';
  }
  return /^https?:\/\/[^/\s?#]+/i.test(trimmed) && !/^https?:\/\/[^/]*@/i.test(trimmed) ? trimmed : '';
}

function domEl(tag, opts = {}, ...children) {
  const el = document.createElement(tag);
  if (opts && typeof opts === 'object') {
    if (opts.id) el.id = opts.id;
    if (opts.className) el.className = opts.className;
    if (opts.type !== undefined) el.type = opts.type;
    if (opts.text !== undefined && opts.text !== null) el.textContent = String(opts.text);
    if (opts.title !== undefined && opts.title !== null) el.title = String(opts.title);
    if (opts.value !== undefined && opts.value !== null) el.value = String(opts.value);
    if (opts.disabled !== undefined) el.disabled = Boolean(opts.disabled);
    if (opts.maxLength !== undefined) el.maxLength = opts.maxLength;
    if (opts.alt !== undefined) el.alt = String(opts.alt);
    if (opts.href) el.href = opts.href;
    if (opts.target) el.target = opts.target;
    if (opts.src) el.src = opts.src;
    if (opts.dataset) {
      for (const [k, v] of Object.entries(opts.dataset)) {
        if (v !== undefined && v !== null) el.dataset[k] = String(v);
      }
    }
    if (opts.attrs) {
      for (const [k, v] of Object.entries(opts.attrs)) {
        if (v !== undefined && v !== null) el.setAttribute(k, String(v));
      }
    }
    if (opts.style) {
      if (typeof opts.style === 'string' && el.style) {
        el.style.cssText = opts.style;
      } else if (el.style) {
        for (const [k, v] of Object.entries(opts.style)) {
          el.style[k] = v;
        }
      }
    }
    if (opts.on) {
      for (const [ev, fn] of Object.entries(opts.on)) {
        if (typeof fn === 'function') el.addEventListener(ev, fn);
      }
    }
  }
  const appendItem = (item) => {
    if (item === null || item === undefined || item === false) return;
    if (Array.isArray(item)) {
      item.forEach(appendItem);
      return;
    }
    if (typeof item === 'string' || typeof item === 'number') {
      el.appendChild(document.createTextNode(String(item)));
      return;
    }
    el.appendChild(item);
  };
  children.forEach(appendItem);
  return el;
}

var activeToastCooldowns = new Set();

/**
 * 플로팅 토스트 알림 표시 (최상단 노출, 3초 후 자동 제거 및 클릭 시 즉시 제거)
 * @param {string} title - 제목
 * @param {'success'|'error'|'warn'|'info'} type - 알림 종류
 * @param {string} [detail=''] - 세부 메시지
 */
function showToast(title, type = 'info', detail = '') {
  const container = document.getElementById('toast-container');
  if (!container) return;

  const toastKey = `${type}:${title}:${detail}`;
  if (activeToastCooldowns.has(toastKey)) {
    return;
  }

  const cooldown = (type === 'warn' || type === 'error') ? 2000 : 1000;
  activeToastCooldowns.add(toastKey);
  setTimeout(() => activeToastCooldowns.delete(toastKey), cooldown);

  const toast = document.createElement('div');
  toast.className = `toast ${type}`;

  const svgNS = 'http://www.w3.org/2000/svg';
  const makeIcon = (children) => {
    const svg = document.createElementNS(svgNS, 'svg');
    svg.setAttribute('width', '13');
    svg.setAttribute('height', '13');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', '2.5');
    svg.setAttribute('stroke-linecap', 'round');
    children.forEach(([tag, attrs]) => {
      const node = document.createElementNS(svgNS, tag);
      Object.entries(attrs).forEach(([k, v]) => node.setAttribute(k, v));
      svg.appendChild(node);
    });
    return svg;
  };
  const iconSpecs = {
    success: [['polyline', { points: '20 6 9 17 4 12' }]],
    error: [['circle', { cx: '12', cy: '12', r: '10' }], ['line', { x1: '15', y1: '9', x2: '9', y2: '15' }], ['line', { x1: '9', y1: '9', x2: '15', y2: '15' }]],
    warn: [['path', { d: 'M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z' }], ['line', { x1: '12', y1: '9', x2: '12', y2: '13' }], ['line', { x1: '12', y1: '17', x2: '12.01', y2: '17' }]],
    info: [['circle', { cx: '12', cy: '12', r: '10' }], ['line', { x1: '12', y1: '16', x2: '12', y2: '12' }], ['line', { x1: '12', y1: '8', x2: '12.01', y2: '8' }]]
  };

  let message = title;
  if (!message && detail) {
    message = detail;
    detail = '';
  }

  const headerRow = document.createElement('div');
  headerRow.className = 'flex items-center gap-1.5 font-bold';
  headerRow.appendChild(makeIcon(iconSpecs[type] || iconSpecs.info));
  const msgSpan = document.createElement('span');
  msgSpan.textContent = message;
  headerRow.appendChild(msgSpan);
  toast.appendChild(headerRow);
  if (detail) {
    const detailDiv = document.createElement('div');
    detailDiv.className = 'text-[10px] opacity-80 pl-4 font-normal';
    detailDiv.textContent = detail;
    toast.appendChild(detailDiv);
  }

  function dismiss(delay) {
    toast.classList.add('removing');
    setTimeout(() => {
      if (toast.parentNode) toast.remove();
    }, delay);
  }
  toast.onclick = () => dismiss(150);

  // 독에는 가장 최근 토스트만 남긴다.
  while (container.children && container.children.length > 0) {
    const beforeLen = container.children.length;
    const oldest = container.firstElementChild || container.children[0];
    if (!oldest) break;
    if (typeof oldest.remove === 'function') oldest.remove();
    else if (typeof container.removeChild === 'function') container.removeChild(oldest);
    else break;
    if (container.children.length >= beforeLen) break;
  }
  container.appendChild(toast);

  setTimeout(() => dismiss(260), 3000);
}

const noticePrimaryButtonClass = 'notice-primary px-3.5 py-1.5 rounded-lg bg-[#00FFA3] hover:bg-[#00E591] text-black text-xs font-bold transition-all cursor-pointer';

function showNoticeModal({
  title = '안내',
  message = '',
  submessage = '',
  content = null,
  checkboxLabel = '',
  checkboxChecked = false,
  icon = 'ℹ️',
  buttons = null,
  onConfirm = null,
  onDismiss = null,
  onClose = null,
  variant = ''
} = {}) {
  const modal = document.getElementById('modal-custom-confirm');
  if (confirmModalResolver) {
    const prevResolver = confirmModalResolver;
    confirmModalResolver = null;
    prevResolver(false);
  }
  const previousClose = confirmModalCloseHandler;
  confirmModalCloseHandler = typeof onClose === 'function' ? onClose : null;
  if (previousClose) previousClose();
  confirmModalDismissHandler = typeof onDismiss === 'function' ? onDismiss : null;
  if (modal) modal.dataset.noticeVariant = variant;
  const elTitle = document.getElementById('confirm-modal-title');
  const elMsg = document.getElementById('confirm-modal-message');
  const elSub = document.getElementById('confirm-modal-submessage');
  const elCustom = document.getElementById('confirm-modal-custom-content');
  const elIcon = document.getElementById('confirm-modal-icon');
  const btnContainer = document.getElementById('confirm-modal-buttons');

  if (elTitle) elTitle.textContent = title;
  if (elIcon) {
    if (typeof DocumentFragment !== 'undefined' && icon instanceof DocumentFragment) elIcon.replaceChildren(icon);
    else elIcon.textContent = icon;
  }
  if (elMsg) { elMsg.textContent = message; elMsg.classList.toggle('hidden', !message); }
  if (elSub) { elSub.textContent = submessage; elSub.classList.toggle('hidden', !submessage); }
  if (elCustom) {
    const nodes = [];
    if (content) {
      if (Array.isArray(content)) nodes.push(...content.filter(Boolean));
      else if (typeof Node !== 'undefined' && content instanceof Node) nodes.push(content);
      else nodes.push(document.createTextNode(String(content)));
    }
    if (checkboxLabel) {
      const labelEl = document.createElement('label');
      labelEl.className = 'unified-notice-check mt-2 pt-2 border-t border-[#1E2738]/70 flex items-center gap-2 text-[10.5px] text-slate-300 cursor-pointer select-none';
      const inputEl = document.createElement('input');
      inputEl.id = 'confirm-modal-checkbox';
      inputEl.type = 'checkbox';
      inputEl.className = 'chzzk-checkbox-input';
      inputEl.checked = Boolean(checkboxChecked);
      const spanEl = document.createElement('span');
      spanEl.textContent = checkboxLabel;
      labelEl.append(inputEl, spanEl);
      nodes.push(labelEl);
    }
    elCustom.replaceChildren(...nodes);
    elCustom.classList.toggle('hidden', nodes.length === 0);
  }

  if (btnContainer) {
    btnContainer.replaceChildren();
    const list = buttons && buttons.length > 0 ? buttons : [
      {
        text: '확인',
        className: noticePrimaryButtonClass,
        onClick: () => {
          const checked = Boolean(document.getElementById('confirm-modal-checkbox')?.checked);
          window.__resolveConfirmModal(true);
          if (typeof onConfirm === 'function') onConfirm(checked);
        }
      }
    ];
    list.forEach(b => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = b.className || 'px-3.5 py-1.5 rounded-lg bg-[#161F2E] hover:bg-[#1E2738] text-[#00FFA3] text-xs font-bold cursor-pointer transition-colors';
      btn.textContent = b.text;
      btn.onclick = (e) => {
        if (b.onClick) b.onClick(e);
        else window.__resolveConfirmModal(true);
      };
      btnContainer.appendChild(btn);
    });
  }

  if (modal) {
    modal.classList.remove('hidden');
  }
}

var dismissedBetaNotices = (typeof dismissedBetaNotices !== 'undefined' && dismissedBetaNotices) ? dismissedBetaNotices : {};

// 베타 안내를 다시 보지 않는 설정은 /app-settings에 저장한다.
function showBetaNoticeModal(betaKey, options = {}) {
  if (!betaKey) return;
  if (dismissedBetaNotices && dismissedBetaNotices[betaKey]) return;
  let handled = false;
  const persistDismiss = (checked, triggerCallback) => {
    if (handled) return;
    handled = true;
    if (checked) {
      dismissedBetaNotices[betaKey] = true;
      if (typeof saveAppSettingField === 'function') {
        saveAppSettingField('dismissed_beta_notices', dismissedBetaNotices);
      }
    }
    if (triggerCallback && typeof options.onConfirm === 'function') options.onConfirm(checked);
  };
  showNoticeModal({
    icon: '🚧',
    title: '베타 기능 안내',
    checkboxLabel: '다시 보지 않음',
    ...options,
    onConfirm: (checked) => persistDismiss(checked, true),
    onDismiss: () => {
      const checked = Boolean(document.getElementById('confirm-modal-checkbox')?.checked);
      persistDismiss(checked, false);
      if (typeof options.onDismiss === 'function') options.onDismiss();
    }
  });
}

function showConfirmModal({ title = '확인', message = '', submessage = '', content = null, variant = '', confirmText = '확인', cancelText = '취소', danger = false, icon = '⚠️' } = {}) {
  return new Promise((resolve) => {
    showNoticeModal({
      title,
      message,
      submessage,
      content,
      variant,
      icon,
      buttons: [
        {
          text: cancelText,
          className: 'unified-notice-cancel-btn px-3 py-1.5 rounded-lg bg-[#1C1C26] hover:bg-[#282837] text-zinc-300 text-xs font-medium transition-colors cursor-pointer',
          onClick: () => window.__resolveConfirmModal(false)
        },
        {
          text: confirmText,
          className: danger
            ? 'px-3.5 py-1.5 rounded-lg bg-red-500/90 hover:bg-red-500 text-white text-xs font-bold shadow-lg shadow-red-500/20 transition-all cursor-pointer'
            : noticePrimaryButtonClass,
          onClick: () => window.__resolveConfirmModal(true)
        }
      ]
    });
    confirmModalResolver = resolve;
    const cancelBtn = document.getElementById('confirm-modal-buttons')?.firstElementChild;
    if (cancelBtn && typeof cancelBtn.focus === 'function') cancelBtn.focus();
  });
}

window.__resolveConfirmModal = function(val) {
  const modal = document.getElementById('modal-custom-confirm');
  const dismissFn = confirmModalDismissHandler;
  const closeFn = confirmModalCloseHandler;
  confirmModalDismissHandler = null;
  confirmModalCloseHandler = null;
  if (!val && dismissFn) {
    try { dismissFn(); } catch (_) {}
  }
  if (modal) modal.classList.add('hidden');
  if (closeFn) closeFn();
  if (confirmModalResolver) {
    const r = confirmModalResolver;
    confirmModalResolver = null;
    r(val);
  }
};

function closeTopmostOverlayOnEsc() {
  const isShown = (id) => {
    const el = document.getElementById(id);
    return el && !el.classList.contains('hidden');
  };

  if (isShown('modal-custom-confirm')) {
    if (typeof window.__resolveConfirmModal === 'function') window.__resolveConfirmModal(false);
    return true;
  }
  if (isShown('modal-updater')) {
    if (typeof closeUpdateModal === 'function') closeUpdateModal();
    return true;
  }
  if (isShown('modal-donation-board')) {
    if (typeof closeDonationBoardModal === 'function') closeDonationBoardModal();
    return true;
  }

  const dsettingTypes = ['chat', 'video', 'mission', 'sub'];
  for (const t of dsettingTypes) {
    if (isShown(`modal-dsetting-${t}`)) {
      if (typeof closeDonationModal === 'function') closeDonationModal(t);
      return true;
    }
  }

  if (isShown('modal-mypage')) {
    if (typeof closeMyPageModal === 'function') closeMyPageModal({ escape: true });
    return true;
  }
  if (isShown('modal-thumbnail')) {
    if (typeof closeThumbnailModal === 'function') closeThumbnailModal();
    return true;
  }
  if (isShown('modal-preset-load')) {
    if (typeof closePresetLoadModal === 'function') closePresetLoadModal();
    return true;
  }
  if (typeof window.setWatchPartyListOpen === 'function' && isShown('watch-party-list')) {
    window.setWatchPartyListOpen?.(false);
    return true;
  }

  const filterEditor = document.getElementById('remote-filter-editor');
  if (filterEditor?.open && typeof closeRemoteFilterEditor === 'function') {
    closeRemoteFilterEditor(true);
    return true;
  }

  const volDrawer = document.getElementById('remote-vol-drawer');
  if (volDrawer && volDrawer.classList.contains('open')) {
    if (typeof closeRemoteVolumeDrawer === 'function') closeRemoteVolumeDrawer();
    return true;
  }

  if (isShown('popover-chatmode') && window.chatSettings) {
    window.chatSettings.close(true);
    return true;
  }
  if (isShown('popover-donations') && typeof closeQuickDonation === 'function') {
    closeQuickDonation();
    return true;
  }
  const popoverIds = ['channel-popover-menu', 'popover-chatmode', 'popover-donations', 'popover-replay-menu'];
  if (popoverIds.some(isShown)) {
    if (typeof closeAllPopovers === 'function') {
      closeAllPopovers();
    } else {
      popoverIds.forEach(id => document.getElementById(id)?.classList.add('hidden'));
    }
    return true;
  }

  const catDropdown = document.getElementById('category-dropdown');
  if (catDropdown && catDropdown.style.display && catDropdown.style.display !== 'none') {
    catDropdown.style.display = 'none';
    return true;
  }

  const tagInlineBox = document.getElementById('tag-inline-box');
  if (tagInlineBox && tagInlineBox.style.display && tagInlineBox.style.display !== 'none') {
    if (typeof closeTagInput === 'function') closeTagInput();
    return true;
  }

  const menuDrawer = document.getElementById('menu-drawer');
  if (menuDrawer && menuDrawer.classList.contains('open')) {
    if (typeof closeMenuDrawer === 'function') closeMenuDrawer();
    return true;
  }

  const settingsPanel = document.getElementById('settings-panel');
  if (settingsPanel && settingsPanel.classList.contains('open')) {
    if (typeof closeToolPanel === 'function') closeToolPanel('settings-panel', toggleSettings);
    else if (typeof toggleSettings === 'function') toggleSettings();
    return true;
  }

  const urlsPanel = document.getElementById('urls-panel');
  if (urlsPanel && urlsPanel.classList.contains('open')) {
    if (typeof closeToolPanel === 'function') closeToolPanel('urls-panel', toggleUrlsPanel);
    else if (typeof toggleUrlsPanel === 'function') toggleUrlsPanel();
    return true;
  }

  if (typeof closePartyRoster === 'function' && closePartyRoster(true)) return true;
  const partyPanel = document.getElementById('party-panel');
  if (partyPanel?.classList.contains('open')) {
    if (typeof closeToolPanel === 'function') closeToolPanel('party-panel', togglePartyPanel);
    else if (typeof togglePartyPanel === 'function') togglePartyPanel();
    return true;
  }

  const remotePanel = document.getElementById('remote-panel');
  if (remotePanel && remotePanel.classList.contains('open')) {
    if (typeof closeToolPanel === 'function') closeToolPanel('remote-panel', toggleRemotePanel);
    else if (typeof toggleRemotePanel === 'function') toggleRemotePanel();
    return true;
  }

  const thumbView = document.getElementById('broadcast-card-thumbnail');
  if (thumbView && !thumbView.classList.contains('hidden')) {
    if (typeof toggleBroadcastThumbView === 'function') toggleBroadcastThumbView(false);
    return true;
  }

  return false;
}

function toggleSidePanel(panelId, { onOpen, onClose } = {}) {
  if (typeof closeAllPopovers === 'function') closeAllPopovers();
  if (typeof closeMenuDrawer === 'function') closeMenuDrawer();
  ['settings-panel', 'urls-panel', 'remote-panel', 'party-panel'].forEach(id => {
    if (id === panelId) return;
    const other = document.getElementById(id);
    if (other && other.classList.contains('open')) {
      other.classList.remove('open');
      if (id === 'urls-panel' && typeof resetSourceUrls === 'function') resetSourceUrls();
      if (id === 'party-panel' && typeof closePartyPanel === 'function') closePartyPanel(other);
      if (id === 'remote-panel') {
        if (typeof closeRemoteVolumeDrawer === 'function') closeRemoteVolumeDrawer();
        if (typeof stopRemotePolling === 'function') stopRemotePolling();
      }
    }
  });
  const panel = document.getElementById(panelId);
  if (panel) {
    if (panel.dataset) delete panel.dataset.menuOrigin;
    const isOpen = panel.classList.toggle('open');
    if (isOpen && typeof onOpen === 'function') onOpen(panel);
    if (!isOpen && typeof onClose === 'function') onClose(panel);
  }
  if (typeof updatePanelScrollLock === 'function') updatePanelScrollLock();
}

document.addEventListener('keydown', (e) => {
  if (e.ctrlKey && !e.altKey && (e.key === '+' || e.key === '=' || e.key === '-' || e.key === '_' || e.key === '0')) {
    e.preventDefault();
    return;
  }
  if (e.key === 'Escape' && !e.isComposing) {
    if (document.getElementById('overlay-editor')?.matches?.(':modal') ||
        document.getElementById('party-donation-draft')?.matches?.(':modal')) return;
    if (closeTopmostOverlayOnEsc()) {
      e.preventDefault();
    }
  }
});

// 네이티브 브라우저 Ctrl+휠 배율 변경 차단 (UI 설정의 공식 화면 크기만 사용)
document.addEventListener('wheel', (e) => {
  if (e.ctrlKey) e.preventDefault();
}, { passive: false });

// Keep floating surfaces within the current dock viewport, including body zoom.
if (typeof MutationObserver !== 'undefined' && typeof requestAnimationFrame === 'function') {
  const floatingOffsets = new WeakMap();
  const floatingWidths = new WeakMap();
  let floatingFrame = null;
  function fitBroadcastSurface(surface, zoom) {
    const anchor = document.getElementById(surface.dataset.dockAnchor);
    const scroller = document.getElementById('broadcast-body');
    if (!anchor || !scroller) return;
    const rect = anchor.getBoundingClientRect();
    const body = scroller.getBoundingClientRect();
    const top = Math.max(8, body.top);
    const bottom = Math.min(window.innerHeight - 8, body.bottom);
    const visible = rect.height > 0 && rect.bottom > top && rect.top < bottom;
    const visibility = visible ? '' : 'hidden';
    if (surface.style.visibility !== visibility) surface.style.visibility = visibility;
    if (!visible) return;

    const gap = surface.id === 'drops-reward-tooltip' ? 0 : 4 * zoom;
    const above = Math.max(0, rect.top - top - gap);
    const below = Math.max(0, bottom - rect.bottom - gap);
    const opensAbove = surface.dataset.dockPlacement === 'above'
      ? above >= Math.min(54 * zoom, below)
      : below < Math.min(160 * zoom, above);
    const maxHeight = `${Math.min(280, (opensAbove ? above : below) / zoom)}px`;
    const maxWidth = `${Math.max(0, window.innerWidth - 16) / zoom}px`;
    if (surface.style.getPropertyValue('--dock-popover-height') !== maxHeight) surface.style.setProperty('--dock-popover-height', maxHeight);
    if (surface.style.getPropertyValue('--dock-popover-width') !== maxWidth) surface.style.setProperty('--dock-popover-width', maxWidth);

    const bounds = surface.getBoundingClientRect();
    const previous = floatingOffsets.get(surface) || {x:0,y:0};
    const left = surface.dataset.dockAlign === 'end' ? rect.right - bounds.width : rect.left;
    const targetLeft = Math.max(8, Math.min(left, window.innerWidth - bounds.width - 8));
    const preferredTop = opensAbove ? rect.top - bounds.height - gap : rect.bottom + gap;
    const targetTop = Math.max(top, Math.min(preferredTop, bottom - bounds.height));
    const x = previous.x + (targetLeft - bounds.left) / zoom;
    const y = previous.y + (targetTop - bounds.top) / zoom;
    if (Math.abs(x-previous.x) > 0.5 || Math.abs(y-previous.y) > 0.5) {
      surface.style.translate = x + 'px ' + y + 'px';
      floatingOffsets.set(surface, {x,y});
    }
  }

  function fitFloatingSurfaces() {
    floatingFrame = null;
    const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;
    const selector = '[data-dock-anchor],#channel-popover-menu';
    for (const surface of document.querySelectorAll(selector)) {
      if (!surface.getClientRects().length) continue;
      if (surface.dataset.dockAnchor) {
        fitBroadcastSurface(surface, zoom);
        continue;
      }
      const maxHeight = Math.max(24, window.innerHeight / zoom - 16) + 'px';
      if (!floatingWidths.has(surface)) floatingWidths.set(surface, parseFloat(getComputedStyle(surface).maxWidth) || Infinity);
      const maxWidth = Math.min(floatingWidths.get(surface), Math.max(24, window.innerWidth / zoom - 16)) + 'px';
      if (surface.style.maxWidth !== maxWidth) surface.style.maxWidth = maxWidth;
      if (!surface.style.maxHeight || parseFloat(surface.style.maxHeight) > parseFloat(maxHeight)) surface.style.maxHeight = maxHeight;
      if (surface.style.overflowY !== 'auto') surface.style.overflowY = 'auto';
      if (surface.style.minWidth !== '0px') surface.style.minWidth = '0px';
      const previous = floatingOffsets.get(surface) || {x:0,y:0};
      const rect = surface.getBoundingClientRect();
      const left = rect.left - previous.x * zoom;
      const top = rect.top - previous.y * zoom;
      const x = (Math.max(8, Math.min(left, window.innerWidth - rect.width - 8)) - left) / zoom;
      const y = (Math.max(8, Math.min(top, window.innerHeight - rect.height - 8)) - top) / zoom;
      if (Math.abs(x-previous.x) > 0.5 || Math.abs(y-previous.y) > 0.5) {
        surface.style.translate = x + 'px ' + y + 'px';
        floatingOffsets.set(surface, {x,y});
      }
    }
  }
  function queueFloatingFit() {
    if (floatingFrame === null) floatingFrame = requestAnimationFrame(fitFloatingSurfaces);
  }
  new MutationObserver(queueFloatingFit).observe(document.body, {subtree:true, childList:true, attributes:true, attributeFilter:['class','style','hidden','open']});
  window.addEventListener('resize', queueFloatingFit);
  document.addEventListener('pointerover', queueFloatingFit);
  document.addEventListener('scroll', queueFloatingFit, true);
}
