const { test, afterEach } = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const assert = require('node:assert/strict');

const root = process.argv[2] || '.';
const read = (rel) => fs.readFileSync(path.join(root, rel), 'utf8');
const flush = () => new Promise((resolve) => setImmediate(resolve));

// Clear UI timers only after the test has finished awaiting its work.
const timers = new Set();
function schedule(fn, ms, ...args) {
  const timer = setTimeout(fn, ms, ...args);
  timers.add(timer);
  return timer;
}
afterEach(() => {
  for (const timer of timers) clearTimeout(timer);
  timers.clear();
});

function createClassList(initial = []) {
  const set = new Set(initial);
  return {
    add: (...cls) => cls.forEach((c) => set.add(c)),
    remove: (...cls) => cls.forEach((c) => set.delete(c)),
    contains: (c) => set.has(c),
    toggle: (c, force) => {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (force) { set.add(c); return true; }
      set.delete(c); return false;
    },
    _set: set,
  };
}

function createEl(id, initialClasses = [], tagName = 'div') {
  const props = {};
  const classList = createClassList(initialClasses);
  const escAttr = (v) => String(v).replace(/&/g, '&amp;').replace(/"/g, '&quot;');
  const escText = (v) => String(v).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  const el = {
    id,
    tagName: String(tagName || 'div').toUpperCase(),
    value: '',
    checked: false,
    disabled: false,
    classList,
    dataset: {},
    attributes: {},
    listeners: {},
    closest() { return null; },
    childNodes: [],
    _text: '',
    _explicitInnerHTML: null,
    style: {
      setProperty(k, v) { props[k] = v; },
      removeProperty(k) { delete props[k]; },
      getPropertyValue(k) { return props[k] || ''; },
    },
    get className() {
      return [...classList._set].join(' ');
    },
    set className(v) {
      classList._set.clear();
      String(v || '').split(/\s+/).filter(Boolean).forEach((c) => classList._set.add(c));
    },
    get textContent() {
      return this._text;
    },
    set textContent(v) {
      this._text = v == null ? '' : String(v);
      this.childNodes = [];
      this._explicitInnerHTML = null;
    },
    get innerHTML() {
      if (this._explicitInnerHTML !== null) return this._explicitInnerHTML;
      if (this.childNodes.length > 0) {
        return this.childNodes.map((c) => c._toHtml ? c._toHtml() : escText(c.textContent || '')).join('');
      }
      return escText(this._text);
    },
    set innerHTML(v) {
      this._explicitInnerHTML = v == null ? '' : String(v);
      this.childNodes = [];
    },
    _toHtml() {
      const tag = this.tagName.toLowerCase();
      const parts = [tag];
      for (const [k, v] of Object.entries(this.attributes)) {
        if (k !== 'class' && k !== 'id') parts.push(`${k}="${escAttr(v)}"`);
      }
      for (const [k, v] of Object.entries(this.dataset)) {
        const attrName = 'data-' + k.replace(/[A-Z]/g, (m) => '-' + m.toLowerCase());
        if (!(attrName in this.attributes)) parts.push(`${attrName}="${escAttr(v)}"`);
      }
      if (this.id) parts.push(`id="${escAttr(this.id)}"`);
      if (this.className) parts.push(`class="${escAttr(this.className)}"`);
      if (this.src) parts.push(`src="${escAttr(this.src)}"`);
      if (this.href) parts.push(`href="${escAttr(this.href)}"`);
      if (this.title) parts.push(`title="${escAttr(this.title)}"`);
      return `<${parts.join(' ')}>${this.innerHTML}</${tag}>`;
    },
    setAttribute(k, v) {
      const val = String(v);
      this.attributes[k] = val;
      if (k === 'class') this.className = val;
      if (k === 'id') this.id = val;
    },
    getAttribute(k) {
      if (k === 'class') return this.className;
      if (k === 'id') return this.id;
      return this.attributes[k] ?? null;
    },
    removeAttribute(k) { delete this.attributes[k]; },
    addEventListener(ev, fn) {
      this.listeners[ev] = this.listeners[ev] || [];
      this.listeners[ev].push(fn);
    },
    get children() {
      return this.childNodes.filter((c) => c && c.nodeType !== 3);
    },
    get firstElementChild() {
      return this.children[0] || null;
    },
    remove() {
      if (this._parent && Array.isArray(this._parent.childNodes)) {
        const idx = this._parent.childNodes.indexOf(this);
        if (idx !== -1) this._parent.childNodes.splice(idx, 1);
      }
    },
    contains(target) {
      if (target === this) return true;
      return (this.childNodes || []).some((c) => c && typeof c.contains === 'function' && c.contains(target));
    },
    insertBefore(child, ref) {
      if (child === ref) return child;
      if (child._parent) {
        const siblings = child._parent.childNodes;
        const index = siblings.indexOf(child);
        if (index >= 0) siblings.splice(index, 1);
      }
      if (ref == null) return this.appendChild(child);
      const index = this.childNodes.indexOf(ref);
      assert(index >= 0, 'insertBefore reference must be a child');
      this._explicitInnerHTML = null;
      child._parent = this;
      this.childNodes.splice(index, 0, child);
      return child;
    },
    appendChild(child) {
      this._explicitInnerHTML = null;
      if (child && typeof child === 'object') child._parent = this;
      this.childNodes.push(child);
      return child;
    },
    append(...items) { items.forEach(item => this.appendChild(item)); },
    replaceChildren(...items) {
      this._explicitInnerHTML = null;
      this._text = '';
      this.childNodes = [];
      for (const item of items) {
        if (item == null || item === false) continue;
        const node = typeof item === 'string' ? { nodeType: 3, textContent: item } : item;
        if (node && typeof node === 'object') node._parent = this;
        this.childNodes.push(node);
      }
    },
    querySelector(sel) {
      const attrMatch = sel.match(/^\[([^=\]]+)="([^"]*)"\]$/);
      const visit = (node) => {
        for (const ch of (node.childNodes || [])) {
          if (attrMatch && ch.getAttribute && ch.getAttribute(attrMatch[1]) === attrMatch[2]) return ch;
          const found = visit(ch);
          if (found) return found;
        }
        return null;
      };
      return visit(this);
    },
    _props: props,
  };
  return el;
}

function createDockTestEnv(opts = {}) {
  const nodes = opts.nodes || new Map();
  const docListeners = {};
  const winListeners = {};
  const noop = () => {};
  const getTheme = opts.getTheme || (() => 'dark');
  const getHasFocus = opts.hasFocus || (() => true);
  const getActiveElement = opts.getActiveElement || (() => null);

  const document = {
    documentElement: { getAttribute: (k) => (k === 'data-theme' ? getTheme() : null), setAttribute: noop },
    body: createEl('body', []),
    hasFocus: getHasFocus,
    get activeElement() { return getActiveElement(); },
    createElementNS: (_, tag) => createEl('', [], tag),
    createElement: (tag) => createEl('', [], tag),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
    addEventListener(ev, fn) {
      docListeners[ev] = docListeners[ev] || [];
      docListeners[ev].push(fn);
    },
    getElementById(id) {
      if (!nodes.has(id) && opts.autoCreate !== false) {
        const el = createEl(id, []);
        el.parentElement = document.body;
        nodes.set(id, el);
      }
      return nodes.get(id) || null;
    },
    querySelectorAll: opts.querySelectorAll || (() => []),
    querySelector: () => null,
  };

  const storage = new Map();
  const localStorage = {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
    clear: () => storage.clear(),
  };

  const ctx = {
    document,
    window: {
      addEventListener(ev, fn) {
        winListeners[ev] = winListeners[ev] || [];
        winListeners[ev].push(fn);
      },
      location: { origin: 'http://localhost:8081' },
    },
    navigator: {},
    console,
    URL,
    setTimeout: opts.setTimeout || schedule,
    requestAnimationFrame: fn => schedule(() => fn(performance.now()), 0),
    cancelAnimationFrame: clearTimeout,
    clearTimeout,
    localStorage,
    sessionStorage: { getItem: () => null, removeItem() {} },
    chzzkApi: opts.chzzkApi || {},
    apiFetch: opts.apiFetch || (async () => ({ ok: false, status: 500, json: async () => ({}) })),
    showToast: noop,
    ...(opts.globals || {}),
  };
  vm.createContext(ctx);
  return { ctx, nodes, document, docListeners, winListeners };
}

// 1. Static Tailwind CSS compilation & CDN removal checks
function testStaticTailwindParity() {
  const docks = [
    'ui/main-dock/index.html',
    'ui/mini-dock/index.html',
    'ui/stats-dock/index.html',
  ];
  for (const dock of docks) {
    const html = read(dock);
    assert(!html.includes('cdn.tailwindcss.com'), `${dock} must not reference cdn.tailwindcss.com`);
    const twIdx = html.indexOf('/ui/shared/tailwind.css');
    const themeIdx = html.indexOf('/ui/shared/theme.css');
    assert(twIdx !== -1, `${dock} must load /ui/shared/tailwind.css`);
    assert(themeIdx !== -1, `${dock} must load /ui/shared/theme.css`);
    assert(twIdx < themeIdx, `${dock} must load tailwind.css before theme.css`);
  }

  assert(read('ui/shared/tailwind.css').includes('.hidden'));
}

// 2. Remote B filter editor modal: draft isolation, atomic save, error handling, restore-all, and card stripe only.
async function testRemoteFilterStripe() {
  const editor = createEl('remote-filter-editor');
  editor.open = false;
  editor.showModal = function () { this.open = true; };
  editor.close = function () { this.open = false; };
  const editBtn = createEl('btn-remote-filter-edit');
  let focused = null;
  editBtn.focus = () => { focused = editBtn; };

  const cards = ['FOLLOW', 'SUB', 'DONATION', 'AD', 'SHOP'].map(cat => {
    const card = createEl(cat, ['remote-feed-card']);
    card.dataset.feedCat = cat;
    return card;
  });
  const nodes = new Map([
    ['remote-filter-editor', editor],
    ['btn-remote-filter-edit', editBtn],
    ['remote-filter-summary', createEl('remote-filter-summary')],
    ['remote-filter-draft-count', createEl('remote-filter-draft-count')],
    ['btn-remote-filter-toggle-all', createEl('btn-remote-filter-toggle-all')],
    ['remote-filter-editor-rows', createEl('remote-filter-editor-rows')],
    ['remote-filter-color-heading', createEl('remote-filter-color-heading')],
    ['remote-filter-hex-input', createEl('remote-filter-hex-input')],
    ['remote-filter-color-picker', createEl('remote-filter-color-picker')],
    ['remote-filter-swatches', createEl('remote-filter-swatches')],
    ['remote-filter-hex-error', createEl('remote-filter-hex-error')],
    ['remote-filter-preview', createEl('remote-filter-preview')],
    ['remote-filter-save-error', createEl('remote-filter-save-error')],
    ['btn-remote-filter-reset-one', createEl('btn-remote-filter-reset-one')],
    ['btn-remote-filter-reset-all', createEl('btn-remote-filter-reset-all')],
    ['btn-remote-filter-cancel', createEl('btn-remote-filter-cancel')],
    ['btn-remote-filter-close', createEl('btn-remote-filter-close')],
    ['btn-remote-filter-apply', createEl('btn-remote-filter-apply')],
  ]);
  const calls = [];
  let nextSaveOk = true;
  let feedRefreshes = 0;
  const toasts = [];
  const { ctx } = createDockTestEnv({
    nodes,
    querySelectorAll: (sel) => (sel === '#remote-feed-list .remote-feed-card' ? cards : []),
    globals: {
      showToast: (t, type, msg) => toasts.push({ t, type, msg }),
      apiFetch: async (url, opts) => {
        calls.push({ url, body: JSON.parse(opts.body) });
        if (!nextSaveOk) return { ok: false, status: 500, json: async () => ({ code: 500, message: '서버 오류' }) };
        return { ok: true, status: 200, json: async () => ({ code: 200 }) };
      },
    },
  });
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  ctx.fetchNewsFeed = () => { feedRefreshes++; };

  ctx.applyRemoteFilterColors({ FOLLOW: '#fb7185', SUB: 'invalid' });
  assert.equal(cards[0].style.getPropertyValue('--msg-edge'), '#FB7185');
  assert(!cards[1].style.getPropertyValue('--msg-edge'));
  ctx.applyRemoteFilterChips({ FOLLOW: true, SUB: true, DONATION: true, AD: true, SHOP: true });
  assert.equal(nodes.get('remote-filter-summary').textContent, '표시 중 5 / 5');

  // Open modal, edit draft (toggle AD off, donation purple), verify live state untouched until Apply
  ctx.openRemoteFilterEditor(editBtn);
  assert.equal(editor.open, true);
  ctx.toggleRemoteFilterDraft('AD');
  ctx.selectRemoteFilterDraft('DONATION');
  ctx.setRemoteFilterDraftColor('#a78bfa');
  assert.equal(nodes.get('remote-filter-draft-count').textContent, '표시할 알림 4 / 5');
  assert.equal(nodes.get('remote-filter-summary').textContent, '표시 중 5 / 5', 'summary must not change before apply');
  assert(!cards[2].style.getPropertyValue('--msg-edge'), 'live feed stripe must not change before apply');
  assert.equal(calls.length, 0, 'draft edits must not call API');
  const previewCard = nodes.get('remote-filter-preview').children[0];
  assert.equal(previewCard.style.getPropertyValue('--msg-edge'), '#A78BFA');
  const collectText = (n) => !n ? '' : (n.textContent || '') + (n.children || []).map(collectText).join('');
  assert(!collectText(nodes.get('remote-filter-preview')).includes('숨김 선택'));

  // Invalid HEX blocks Apply
  ctx.onRemoteFilterHexInput('#12ZZ');
  assert.equal(nodes.get('btn-remote-filter-apply').disabled, true);
  assert.equal(nodes.get('remote-filter-hex-error').hidden, false);
  ctx.onRemoteFilterHexInput('a78bfa');
  assert.equal(nodes.get('btn-remote-filter-apply').disabled, false);
  assert.equal(nodes.get('remote-filter-hex-error').hidden, true);

  // Cancel discards draft and returns focus
  ctx.closeRemoteFilterEditor(true);
  assert.equal(editor.open, false);
  assert.equal(focused, editBtn);
  assert.equal(ctx.remoteFilterChips.AD, true);
  assert(!ctx.customFilterColors.DONATION);

  // Save failure keeps dialog open and preserves committed state
  ctx.openRemoteFilterEditor(editBtn);
  ctx.toggleRemoteFilterDraft('AD');
  ctx.selectRemoteFilterDraft('DONATION');
  ctx.setRemoteFilterDraftColor('#a78bfa');
  nextSaveOk = false;
  await ctx.applyRemoteFilterEditor();
  assert.equal(editor.open, true, 'dialog must stay open on save failure');
  assert.equal(nodes.get('remote-filter-save-error').textContent, '서버 오류');
  assert.equal(ctx.remoteFilterChips.AD, true, 'failed save must not mutate committed filters');
  assert(!ctx.customFilterColors.DONATION, 'failed save must not mutate committed colors');

  // Save success commits atomically in one PUT /app-settings
  nextSaveOk = true;
  await ctx.applyRemoteFilterEditor();
  assert.equal(editor.open, false);
  assert.equal(calls.length, 2);
  assert.equal(calls[1].url, '/app-settings');
  assert.equal(calls[1].body.remote_filter_enabled.AD, false);
  assert.equal(calls[1].body.remote_filter_colors.DONATION, '#A78BFA');
  assert.equal(nodes.get('remote-filter-summary').textContent, '표시 중 4 / 5');
  assert.equal(cards[2].style.getPropertyValue('--msg-edge'), '#A78BFA');
  assert.equal(feedRefreshes, 1);
  for (const prop of ['--msg-bg', '--msg-fg', '--msg-badge-bg', '--msg-border']) {
    assert(!cards[2].style.getPropertyValue(prop), prop + ' must not be applied');
  }

  // All off check: no '숨김 선택' text anywhere in preview
  ctx.openRemoteFilterEditor(editBtn);
  ctx.toggleAllRemoteFilterDraft();
  assert.equal(nodes.get('remote-filter-draft-count').textContent, '표시할 알림 0 / 5');
  assert.equal(nodes.get('btn-remote-filter-toggle-all').textContent, '전체 켜기');
  assert(!collectText(nodes.get('remote-filter-preview')).includes('숨김 선택'), '숨김 선택 must be omitted');
  await ctx.applyRemoteFilterEditor();
  assert.equal(nodes.get('remote-filter-summary').textContent, '표시 중 0 / 5');

  // Empty-state restoreAllRemoteFilters persists and restores 5 / 5
  await ctx.restoreAllRemoteFilters();
  assert.equal(nodes.get('remote-filter-summary').textContent, '표시 중 5 / 5');
  assert.equal(calls.at(-1).body.remote_filter_enabled.AD, true);

  // Reset one and reset all inside draft
  ctx.openRemoteFilterEditor(editBtn);
  ctx.resetRemoteFilterDraftColor(false);
  assert(!ctx.remoteFilterDraft.colors.DONATION);
  assert.equal(ctx.customFilterColors.DONATION, '#A78BFA', 'draft reset must not mutate live state');
  ctx.resetRemoteFilterDraftColor(true);
  assert.equal(Object.keys(ctx.remoteFilterDraft.colors).length, 0);
  await ctx.applyRemoteFilterEditor();
  assert(!cards[2].style.getPropertyValue('--msg-edge'), 'reset must restore default CSS stripe');
  assert.equal(Object.keys(calls.at(-1).body.remote_filter_colors).length, 0);

  assert(read('ui/main-dock/js/boot.js').includes("'remote-filter-editor'"), 'standalone remote boot must preserve #remote-filter-editor');
}
// 3. Stats Dock: Target FPS gradient, bitrate gradient vs CQP, separate stream/record toggles, 3-retry disconnect
async function testStatsDockBehaviors() {
  const { pathToFileURL } = require('node:url');
  globalThis.__CHZZK_STATS_MANUAL_INIT__ = true;
  const { createStatsDock } = await import(pathToFileURL(path.resolve(root, 'ui/stats-dock/js/main.js')).href);

  let theme = 'dark';
  let now = 1000;
  const nodes = new Map();
  const timers = new Map();
  let seq = 0;
  class MockSocket {
    static OPEN = 1;
    constructor() { this.readyState = 1; }
    close() {}
    send() {}
  }

  const document = {
    createElement: tag => createEl('', [], tag),
    createElementNS: (_, tag) => createEl('', [], tag),
    documentElement: {
      getAttribute: (k) => (k === 'data-theme' ? theme : null),
      setAttribute: (k, v) => { if (k === 'data-theme') theme = v; },
    },
    getElementById(id) {
      if (!nodes.has(id)) {
        const init = (id === 'box-output-details-table' || id === 'row-stream-detail' || id === 'row-record-detail') ? ['hidden'] : [];
        nodes.set(id, createEl(id, init));
      }
      return nodes.get(id);
    },
  };

  const store = {};
  const ctx = {
    document,
    console,
    performance: { now: () => now },
    WebSocket: MockSocket,
    window: { addEventListener() {} },
    localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => { store[k] = v; } },
    chzzkApi: {},
    apiFetch: async () => ({ ok: false, status: 500, json: async () => ({}) }),
    setTimeout(fn, ms) { timers.set(++seq, { fn, ms }); return seq; },
    clearTimeout(id) { timers.delete(id); },
  };
  vm.createContext(ctx);
  let applyTheme;
  const mockFetch = ctx.apiFetch;
  vm.runInContext(read('ui/shared/api.js'), ctx);
  ctx.apiFetch = mockFetch;
  ctx.chzzkApi = vm.runInContext('chzzkApi', ctx);
  ctx.connectDockEvents = apply => { applyTheme = apply; };
  const dock = createStatsDock(ctx);

  // Target FPS from GetVideoSettings (59.94) + Red/Yellow/Green gradient
  dock.handleMessage({ op: 7, d: { requestId: 'GetVideoSettings-1', responseData: { fpsNumerator: 60000, fpsDenominator: 1001 } } });
  const targetFps = dock.getTargetFps();
  assert(Math.abs(targetFps - (60000 / 1001)) < 0.01, `expected fractional targetFps ~59.94, got ${targetFps}`);
  const fpsVal = document.getElementById('val-fps');
  dock.applyFpsThreshold(fpsVal, 0, targetFps);
  assert.equal(fpsVal.style.color, 'rgb(244, 63, 94)');
  dock.applyFpsThreshold(fpsVal, targetFps / 2, targetFps);
  assert.equal(fpsVal.style.color, 'rgb(251, 191, 36)');
  dock.applyFpsThreshold(fpsVal, targetFps, targetFps);
  assert.equal(fpsVal.style.color, 'rgb(0, 255, 163)');

  // Light theme FPS gradient switch
  applyTheme('light');
  dock.applyFpsThreshold(fpsVal, targetFps, targetFps);
  assert.equal(fpsVal.style.color, 'rgb(0, 122, 78)');
  applyTheme('dark');

  // CQP clears inline color while fixed target uses gradient
  const brVal = document.getElementById('val-record-bitrate');
  const brUnit = document.getElementById('label-rec-bitrate-unit');
  dock.applyBitrateColor(brVal, brUnit, 3000, true, { fixed: true, targetKbps: 6000 });
  assert.equal(brVal.style.color, 'rgb(251, 191, 36)');
  dock.applyBitrateColor(brVal, brUnit, 3000, true, { fixed: false, targetKbps: 0 });
  assert.equal(brVal.style.color, '');
  assert(brVal.className.includes('text-white'));

  const fixed = { fixed: true, targetKbps: 6000 };
  ctx.apiFetch = async () => ({ok:true, json:async()=>({stream:fixed, record:fixed})});
  dock.renderStream({ outputActive: true, outputKbitsPerSec: 0, outputBytes: 0, outputTimecode: '00:00:01' });
  dock.renderRecord({ outputActive: true, outputBytes: 1, outputTimecode: '00:00:01' });
  await dock.fetchObsBitrateTarget('test');
  assert.equal(brVal.style.color, '', 'record placeholder stays neutral after profile load');
  assert.equal(document.getElementById('val-stream-bitrate').style.color, 'rgb(244, 63, 94)');
  now += 1000;
  dock.renderRecord({ outputActive: true, outputBytes: 1 + 375000, outputTimecode: '00:00:02' });
  await dock.fetchObsBitrateTarget('test');
  assert.equal(brVal.style.color, 'rgb(251, 191, 36)');

  // Independent stream & record toggles
  dock.toggleOutputDetailRow('stream');
  assert(!document.getElementById('row-stream-detail').classList.contains('hidden'));
  assert(document.getElementById('row-record-detail').classList.contains('hidden'));
  assert(!document.getElementById('box-output-details-table').classList.contains('hidden'));
  assert(document.getElementById('btn-toggle-stream-detail').classList.contains('is-active-stream'));

  dock.toggleOutputDetailRow('record');
  assert(!document.getElementById('row-record-detail').classList.contains('hidden'));
  assert(document.getElementById('btn-toggle-record-detail').classList.contains('is-active-record'));

  dock.toggleOutputDetailRow('stream');
  assert(document.getElementById('row-stream-detail').classList.contains('hidden'));
  assert(!document.getElementById('row-record-detail').classList.contains('hidden'));
  assert(!document.getElementById('box-output-details-table').classList.contains('hidden'));

  dock.toggleOutputDetailRow('record');
  assert(document.getElementById('box-output-details-table').classList.contains('hidden'));
}

// 4. Contextmenu blocking vs editable/selection + unified topmost Esc closing
function testContextMenuAndEscStack() {
  const apiListeners = {};
  let selectedText = '';
  const apiCtx = {
    window: { getSelection: () => ({ toString: () => selectedText }) },
    document: { addEventListener: (ev, fn) => { apiListeners[ev] = fn; } },
    fetch: async () => ({ ok: true, status: 200, json: async () => ({}) }),
    AbortSignal: { timeout: () => undefined },
    console,
  };
  vm.createContext(apiCtx);
  vm.runInContext(read('ui/shared/api.js'), apiCtx);

  const fireCtxMenu = (isEditable, selText) => {
    selectedText = selText;
    let prevented = false;
    apiListeners.contextmenu({
      target: { closest: () => (isEditable ? {} : null) },
      preventDefault: () => { prevented = true; },
    });
    return prevented;
  };
  assert.equal(fireCtxMenu(false, ''), true, 'empty space right-click must be prevented');
  assert.equal(fireCtxMenu(true, ''), false, 'input/textarea right-click must be allowed');
  assert.equal(fireCtxMenu(false, 'copied text'), false, 'selected text right-click must be allowed');

  const coreNodes = new Map();
  const makeCoreEl = (id, cls = []) => {
    const el = createEl(id, cls);
    el.style.display = id === 'category-dropdown' ? 'block' : '';
    return el;
  };
  for (const id of ['modal-custom-confirm', 'modal-thumbnail', 'popover-chatmode']) {
    coreNodes.set(id, makeCoreEl(id, []));
  }
  coreNodes.set('settings-panel', makeCoreEl('settings-panel', ['open']));

  const coreListeners = {};
  const coreCtx = {
    document: {
      addEventListener: (ev, fn) => { coreListeners[ev] = fn; },
      createElement: () => ({ textContent: '', innerHTML: '' }),
      getElementById: (id) => coreNodes.get(id) || null,
    },
    window: {},
    console,
    setTimeout,
    clearTimeout,
    closeUpdateModal() {},
    closeDonationBoardModal() {},
    closeDonationModal() {},
    closeThumbnailModal() { coreNodes.get('modal-thumbnail').classList.add('hidden'); },
    closePresetLoadModal() {},
    closeRemoteFilterEditor() {},
    closeRemoteVolumeDrawer() {},
    closeAllPopovers() { coreNodes.get('popover-chatmode').classList.add('hidden'); },
    toggleSettings() { coreNodes.get('settings-panel').classList.remove('open'); },
  };
  vm.createContext(coreCtx);
  vm.runInContext(read('ui/shared/core.js'), coreCtx);

  const sendEsc = () => coreListeners.keydown({ key: 'Escape', isComposing: false, preventDefault() {} });
  sendEsc();
  assert(coreNodes.get('modal-custom-confirm').classList.contains('hidden'));
  assert(!coreNodes.get('modal-thumbnail').classList.contains('hidden'));
  sendEsc();
  assert(coreNodes.get('modal-thumbnail').classList.contains('hidden'));
  assert(!coreNodes.get('popover-chatmode').classList.contains('hidden'));
  sendEsc();
  assert(coreNodes.get('popover-chatmode').classList.contains('hidden'));
  assert(coreNodes.get('settings-panel').classList.contains('open'));
  sendEsc();
  assert(!coreNodes.get('settings-panel').classList.contains('open'));
}

// 5. Modal live API fetch on open (openDonationModal syncs stale frontend state from live API)
async function testModalLiveApiSyncOnOpen() {
  const nodes = new Map([['modal-dsetting-chat', createEl('modal-dsetting-chat', ['hidden'])]]);
  let detailCalls = 0;
  const mockApiFetch = async (url) => {
    if (url === '/chzzkdock/donations/details') {
      detailCalls++;
      return {
        ok: true,
        status: 200,
        json: async () => ({
          chat: { donationActive: false, minCurrencyPayAmount: 3000, exposureDonationAmount: 1000, useLargeDonationEnvelope: false },
          video: { donationActive: true, minCurrencyPayAmount: 2000, payAmountPerSecond: 50, maxDuration: 60 },
          mission: { donationActive: false, minCurrencyPayAmount: 5000, failSupportRatio: 20, exposureDonationAmount: 1000 },
          subscription: { alertActive: false, alertVolume: 35, ttsActive: true, ttsVolume: 80 },
        }),
      };
    }
    return { ok: false, status: 404, json: async () => ({}) };
  };
  const { ctx, document } = createDockTestEnv({
    nodes,
    globals: {
      userChannelId: 'chan-1',
      currentDonationState: { chatDonationActive: true, videoDonationActive: true, missionDonationActive: true, subAlertActive: true },
      checkLoginGuard: () => true,
    },
  });
  vm.runInContext(read('ui/shared/api.js'), ctx);
  ctx.apiFetch = mockApiFetch;
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);

  document.getElementById('toggle-chat-donation').checked = true;
  document.getElementById('toggle-sub-alert').checked = true;
  await ctx.openDonationModal('chat');
  await flush();

  assert.equal(detailCalls, 1, 'openDonationModal must call live /chzzkdock/donations/details');
  assert.equal(document.getElementById('toggle-chat-donation').checked, false, 'stale toggle must sync to live false');
  assert.equal(document.getElementById('dsetting-chat-min-amount').value, '3,000');
  assert.equal(document.getElementById('toggle-sub-alert').checked, false);
  assert.equal(document.getElementById('dsetting-sub-alert-vol').value, 35);
}

// Party page close and reopen reset the subview and re-mask the invite URL.
async function testPartyPanelResetOnClose() {
  const nodes = new Map();
  for (const id of ['party-panel', 'party-page-content', 'party-page-title', 'main-view', 'settings-panel',
    'party-step-choose', 'party-step-create', 'party-step-join', 'party-step-active', 'field-party-invite-url',
    'btn-party-invite-mask', 'source-channel-avatar']) nodes.set(id, createEl(id));
  nodes.get('party-page-title').focus = () => {};
  const { ctx, docListeners } = createDockTestEnv({
    nodes, autoCreate: false,
    globals: { userChannelId: 'chan-party-1', broadcastLoadSequence: 0, checkLoginGuard: () => true },
    chzzkApi: { getParty: async () => ({ ok: true, status: 200, json: async () => ({ participating: false, myChannelId: 'chan-party-1' }) }) },
  });
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  ctx.togglePartyPanel();
  await flush();
  assert(nodes.get('party-panel').classList.contains('open'));
  assert(nodes.get('main-view').inert, 'Party page must cover main dock');
  ctx.showPartySubView('create');
  assert(!nodes.get('party-step-create').classList.contains('hidden'));
  nodes.get('field-party-invite-url').type = 'text';
  nodes.get('btn-party-invite-mask').textContent = 'Hide';
  ctx.togglePartyPanel();
  assert(!nodes.get('party-panel').classList.contains('open'));
  assert(nodes.get('party-step-create').classList.contains('hidden'));
  assert(!nodes.get('party-step-choose').classList.contains('hidden'));
  assert(!nodes.get('main-view').inert, 'Closing Party must restore main dock');
  assert.equal(nodes.get('field-party-invite-url').type, 'password', 'Closing Party must mask the link');

  ctx.togglePartyPanel();
  await flush();
  ctx.showPartySubView('join');
  docListeners.keydown.forEach(fn => fn({ key: 'Escape', isComposing: false, preventDefault() {} }));
  assert(!nodes.get('party-panel').classList.contains('open'), 'Escape must close Party page');
  assert(nodes.get('party-step-join').classList.contains('hidden'));

  ctx.togglePartyPanel();
  await flush();
  assert(!nodes.get('party-step-choose').classList.contains('hidden'), 'Reopening Party must show choose');
  ctx.toggleSidePanel('settings-panel');
  assert(!nodes.get('party-panel').classList.contains('open'), 'Opening Settings must close Party');
  assert(!nodes.get('main-view').inert);
}

// 8. Category dropdown: drops ongoing section (allows overlap) + persists across outside-webview blur
async function testCategoryDropdownDropsAndFocusPersistence() {
  const nodes = new Map();
  let focusedEl = null;
  let winHasFocus = true;
  const makeCatEl = (id) => {
    const el = createEl(id, []);
    el.listeners = {};
    el.addEventListener = (ev, fn) => { (el.listeners[ev] = el.listeners[ev] || []).push(fn); };
    el.focus = () => { focusedEl = el; (el.listeners.focus || []).forEach(fn => fn()); };
    el.blur = () => { if (focusedEl === el) focusedEl = null; (el.listeners.blur || []).forEach(fn => fn()); };
    el.contains = (target) => target === el || (id === 'category-wrapper' && (target === nodes.get('category-search') || target === nodes.get('category-dropdown')));
    return el;
  };
  for (const id of ['category-wrapper', 'category-search', 'category-dropdown', 'category-id', 'category-type', 'category-clear', 'category-favorite-toggle', 'category-error-msg', 'live-title', 'source-channel-avatar']) {
    const el = makeCatEl(id);
    if (id === 'category-dropdown') el.style.display = 'none';
    nodes.set(id, el);
  }
  const catSearch = nodes.get('category-search');
  const dropdown = nodes.get('category-dropdown');

  const savedPatches = [];
  const noop = () => {};
  let favoriteSaveOK = true;
  const mockCatApiFetch = async (url, reqOpts = {}) => {
    if (url === '/save-category-favorites') return { ok: favoriteSaveOK, status: favoriteSaveOK ? 200 : 500 };
    if (url === '/app-settings' && reqOpts.method === 'PUT') {
      savedPatches.push(JSON.parse(reqOpts.body));
      return { ok: true, status: 200, json: async () => ({ code: 200 }) };
    }
    if (url === '/chzzkdock/categories/recommended') {
      return {
        ok: true, status: 200,
        json: async () => ({
          categories: [
            { categoryType: 'GAME', categoryId: 'League_of_Legends', categoryValue: '리그 오브 레전드', posterImageUrl: 'https://img/lol.png', dropsCampaignNo: 2097 },
            { categoryType: 'ETC', categoryId: 'talk', categoryValue: 'talk', posterImageUrl: 'https://img/talk.png', dropsCampaignNo: null },
          ],
        }),
      };
    }
    if (url === '/chzzkdock/drops/campaigns') {
      return {
        ok: true, status: 200,
        json: async () => ([
          { campaignNo: 2097, campaignName: '롤 드롭스', categoryType: 'GAME', categoryId: 'League_of_Legends', categoryValue: '리그 오브 레전드', posterImageUrl: 'https://img/lol.png' },
          { campaignNo: 2128, campaignName: '도깨비의세계 드롭스', categoryType: 'GAME', categoryId: 'dokkaebi', categoryValue: '도깨비의세계', posterImageUrl: 'https://img/dokkaebi.png' },
        ]),
      };
    }
    return { ok: false, status: 404, json: async () => ({}) };
  };
  const { ctx, docListeners, winListeners } = createDockTestEnv({
    nodes,
    autoCreate: false,
    hasFocus: () => winHasFocus,
    getActiveElement: () => focusedEl,
    setTimeout: (fn, ms) => schedule(fn, ms > 50 ? 25 : ms),
    globals: {
      userChannelId: 'chan-cat-1',
      setBroadcastFormLocked: noop,
      initConnection: noop,
      checkObsScriptStatus: noop,
      loadBroadcastPresets: noop,
      loadCategoryFavorites: noop,
      checkForUpdate: noop,
      loadAllDockSettings: noop,
    },
  });
  vm.runInContext(read('ui/shared/api.js'), ctx);
  ctx.apiFetch = mockCatApiFetch;
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), ctx);

  // Distinct searches must not leave expired aliases or statistics indefinitely.
  vm.runInContext(`(() => {
    const realNow = Date.now;
    let now = 10000;
    Date.now = () => now;
    try {
      const add = i => {
        rememberCategoryPoster('id'+i, 'name'+i, 'https://img/'+i);
        rememberCategoryStats({categoryId:'id'+i, openLiveCount:i});
      };
      for (let i=0; i<1000; i++) add(i);
      if (categoryPosterCache.size !== 400 || categoryStatsCache.size !== 200) throw Error('cache limit');
      now += 4000;
      add(800);
      now += 1000;
      add(1000);
      if (categoryPosterCache.size !== 4 || categoryStatsCache.size !== 2) throw Error('expired keys');
      if (!resolveCategoryPoster('', 'NAME800') || getCategoryStats('id800')?.openLiveCount !== 800) throw Error('refreshed keys');
    } finally {
      categoryPosterCache.clear();
      categoryStatsCache.clear();
      Date.now = realNow;
    }
  })()`, ctx);

  // Set LoL as favorite to confirm Drops section allows overlap with Favorites & Recommendations
  await flush();
  vm.runInContext(`userChannelId = 'chan-cat-1'; categoryFavoritesList = [{ category_id: 'League_of_Legends', category_name: '리그 오브 레전드', category_type: 'GAME', poster_image_url: 'https://img/lol.png' }];`, ctx);
  await vm.runInContext(`renderFavoritesDropdown()`, ctx);
  assert.equal(dropdown.style.display, 'block');
  assert(dropdown.innerHTML.includes('category-picker-heading') && !dropdown.innerHTML.includes('data-cat-section-toggle="favorites"'), 'favorites must be visible without a collapse toggle');
  assert(dropdown.innerHTML.includes('data-cat-section-toggle="recommended"'), 'recommended section toggle missing');
  assert(dropdown.innerHTML.includes('data-cat-section-toggle="drops"'), 'ongoing drops section toggle missing');
  const lolMatches = dropdown.innerHTML.match(/data-id="League_of_Legends"/g) || [];
  assert.equal(lolMatches.length, 2, 'overlap between favorites and ongoing drops must be allowed');
  assert(dropdown.innerHTML.includes('data-id="dokkaebi"'), 'non-favorite active drop must appear in ongoing drops section');

  // Collapsible category section persists via backend settings map and restores across applyDockSettings
  await vm.runInContext(`toggleCategorySection('recommended')`, ctx);
  await flush();
  assert.equal(savedPatches[savedPatches.length - 1].collapsed_category_sections.recommended, true);
  await vm.runInContext(`renderFavoritesDropdown()`, ctx);
  assert(dropdown.innerHTML.includes('data-cat-section-body="recommended" class="hidden"'), 'collapsed section body must render hidden');
  assert(dropdown.innerHTML.includes('data-cat-section-arrow="recommended" class="text-[9.5px] leading-none">▸</span>'), 'collapsed section arrow must show ▸');
  await vm.runInContext(`applyDockSettings({ collapsed_category_sections: { drops: true } }); renderFavoritesDropdown()`, ctx);
  assert(dropdown.innerHTML.includes('data-cat-section-body="drops" class="hidden"'), 'applyDockSettings must restore collapsed section from backend');
  await vm.runInContext(`toggleCategorySection('drops')`, ctx);

  // Favorite add/remove requires confirmation modal; cancel leaves list unchanged, confirm updates it
  let confirmCalls = 0;
  let confirmNext = false;
  ctx.showConfirmModal = async () => { confirmCalls++; return confirmNext; };
  await vm.runInContext(`toggleCategoryFavorite({ categoryId: 'dokkaebi', categoryValue: '도깨비의세계', categoryType: 'GAME', posterImageUrl: 'https://img/dokkaebi.png' })`, ctx);
  assert.equal(confirmCalls, 1, 'toggleCategoryFavorite must prompt confirmation modal');
  assert.equal(vm.runInContext(`categoryFavoritesList.length`, ctx), 1, 'cancelled confirmation must not add favorite');
  confirmNext = true;
  await vm.runInContext(`toggleCategoryFavorite({ categoryId: 'dokkaebi', categoryValue: '도깨비의세계', categoryType: 'GAME', posterImageUrl: 'https://img/dokkaebi.png' })`, ctx);
  assert.equal(confirmCalls, 2, 'second toggle must prompt confirmation modal');
  assert.equal(vm.runInContext(`categoryFavoritesList.length`, ctx), 2, 'approved confirmation must add favorite');

  favoriteSaveOK = false;
  await vm.runInContext(`toggleCategoryFavorite({ categoryId: 'dokkaebi', categoryValue: '도깨비의세계', categoryType: 'GAME' })`, ctx);
  assert.equal(vm.runInContext(`categoryFavoritesList.length`, ctx), 2, 'failed removal must retain favorite');
  favoriteSaveOK = true;

  // Clicking #modal-custom-confirm must NOT close #category-dropdown
  const modalConfirmTarget = { closest: (sel) => sel === '#modal-custom-confirm' ? {} : null };
  (docListeners.click || []).forEach(fn => fn({ target: modalConfirmTarget }));
  await flush();
  assert.equal(dropdown.style.display, 'block', 'clicking #modal-custom-confirm must keep dropdown open');

  // Focusing category-search blurs away due to outside webview click -> dropdown must stay open
  focusedEl = catSearch;
  winHasFocus = false;
  catSearch.blur();
  (winListeners.blur || []).forEach(fn => fn());
  await new Promise(r => setTimeout(r, 40));
  assert.equal(dropdown.style.display, 'block', 'dropdown must remain open after clicking outside webview');

  // Re-activating webview triggers focus on catSearch while dropdown is already open -> DOM must not reset
  dropdown.innerHTML = 'SENTINEL';
  winHasFocus = true;
  catSearch.focus();
  await flush();
  assert.equal(dropdown.innerHTML, 'SENTINEL', 're-focusing webview must not rebuild already-open dropdown');

  // Clicking outside #category-wrapper inside webview closes dropdown
  const outsideNode = { id: 'live-title' };
  (docListeners.click || []).forEach(fn => fn({ target: outsideNode }));
  await flush();
  assert.equal(dropdown.style.display, 'none', 'inside-webview outside click must close dropdown');

  // With dropdown closed, window blur drops stale focus on catSearch so returning to empty space never re-opens dropdown
  focusedEl = catSearch;
  winHasFocus = false;
  (winListeners.blur || []).forEach(fn => fn());
  assert.equal(focusedEl, null, 'window blur with closed dropdown must clear stale focus on category-search');

  // Both alias searches must use the saved toggle and keep rich lookups separate in flight.
  nodes.set('toggle-category-stats', makeCatEl('toggle-category-stats'));
  const categoryLookups = [];
  ctx.apiFetch = (url, options) => {
    if (!url.startsWith('/chzzkdock/categories/search?')) return mockCatApiFetch(url, options);
    return new Promise(resolve => categoryLookups.push({
      url: new URL(url, 'http://localhost'),
      respond: items => resolve({ ok: true, json: async () => items }),
    }));
  };
  catSearch.value = '롤';
  nodes.get('category-id').value = '';
  const hiddenSearch = ctx.refreshCategoryPicker();
  const sameMode = ctx.fetchCategoriesApi('롤', true, false);
  assert.equal(categoryLookups.length, 2, 'same query and statistics mode coalesce');
  assert.deepEqual(categoryLookups.map(req => req.url.searchParams.get('keyword')), ['롤', '리그 오브 레전드']);
  assert(categoryLookups.every(req => req.url.searchParams.get('stats') === '0'));
  ctx.applySavedDockControls({ show_category_stats: true });
  assert.equal(categoryLookups.length, 4, 'enabling statistics must refresh even with a pending hidden search');
  assert(categoryLookups.slice(2).every(req => !req.url.searchParams.has('stats')));
  categoryLookups[2].respond([{ categoryId: 'other', categoryValue: 'Other', categoryType: 'GAME', openLiveCount: 1 }]);
  categoryLookups[3].respond([{ categoryId: 'League_of_Legends', categoryValue: '리그 오브 레전드', categoryType: 'GAME', openLiveCount: 3, concurrentUserCount: 12, posterImageUrl: 'https://img/lol.png', dropsCampaignNo: 2097 }]);
  await flush();
  const richRows = dropdown.innerHTML;
  assert(richRows.includes('시청') && richRows.includes('방송') && richRows.includes('data-drops="2097"') && richRows.includes('https://img/lol.png'));
  assert(richRows.indexOf('data-id="League_of_Legends"') < richRows.indexOf('data-id="other"'), 'alias and favorites ordering unchanged');
  categoryLookups[0].respond([{ categoryId: 'stale', categoryValue: 'Old' }]);
  categoryLookups[1].respond([]);
  await Promise.all([hiddenSearch, sameMode]);
  assert.equal(dropdown.innerHTML, richRows, 'a late hidden result cannot overwrite visible statistics');
  const defaultLookup = ctx.fetchCategoriesApi('기본');
  assert(!categoryLookups[4].url.searchParams.has('stats'), 'other consumers retain rich results by default');
  categoryLookups[4].respond([]);
  await defaultLookup;

}

function testBetaNoticePersistence() {
  const savedBeta = [];
  const { ctx } = createDockTestEnv({
    autoCreate: true,
    globals: {
      saveAppSettingField: async (field, value) => {
        savedBeta.push({ field, value: JSON.parse(JSON.stringify(value)) });
        return true;
      },
    },
  });
  vm.runInContext(read('ui/shared/core.js'), ctx);
  let shownCount = 0;
  let lastOpts = null;
  ctx.showNoticeModal = (opts) => { shownCount++; lastOpts = opts; };

  vm.runInContext(`showBetaNoticeModal('revenue', { title: '테스트 안내' })`, ctx);
  assert.equal(shownCount, 1, 'beta notice must show when not dismissed');
  assert.equal(lastOpts.checkboxLabel, '다시 보지 않음', 'beta notice must include dismiss checkbox');
  lastOpts.onConfirm(false);
  vm.runInContext(`showBetaNoticeModal('revenue', { title: '테스트 안내' })`, ctx);
  assert.equal(shownCount, 2, 'unchecked confirm must not suppress future beta notice');
  lastOpts.onConfirm(true);
  assert.equal(savedBeta.length, 1, 'checked confirm must save to backend settings');
  assert.equal(savedBeta[0].field, 'dismissed_beta_notices');
  assert.equal(savedBeta[0].value.revenue, true);
  vm.runInContext(`showBetaNoticeModal('revenue', { title: '테스트 안내' })`, ctx);
  assert.equal(shownCount, 2, 'dismissed betaKey must stay suppressed');
  vm.runInContext(`showBetaNoticeModal('remote', { title: '리모컨 안내' })`, ctx);
  assert.equal(shownCount, 3, 'different betaKey must remain independent');
}

// 10. DOM XSS hardening: safeHttpUrl and inert DOM rendering
function testDomXssHardening() {
  const { ctx, document } = createDockTestEnv({
    autoCreate: true,
    globals: {
      userChannelId: 'chan-xss-1',
      AbortSignal: { timeout: () => undefined },
      fetch: async () => ({ ok: false, status: 500, json: async () => ({}) }),
      openPartyMemberLive() {},
      openExternalUrl() {},
      saveAppSettingField() {},
      setBroadcastFormLocked() {},
      initConnection() {},
      checkObsScriptStatus() {},
      loadBroadcastPresets() {},
      loadCategoryFavorites() {},
      checkForUpdate() {},
      loadAllDockSettings() {},
    },
  });
  vm.runInContext(read('ui/shared/api.js'), ctx);
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), ctx);

  assert.equal(ctx.safeHttpUrl('https://chzzk.naver.com/live/123'), 'https://chzzk.naver.com/live/123');
  assert.equal(ctx.safeHttpUrl('javascript:alert(1)'), '');
  assert.equal(ctx.safeHttpUrl('file:///C:/Windows/win.ini'), '');
  assert.equal(ctx.safeHttpUrl('https://user:pass@evil.example/'), '');

  const hasTag = (node, tag) => Boolean(node && (node.tagName === tag || (node.childNodes || []).some((ch) => hasTag(ch, tag))));
  const xssName = `x" onclick="alert(1)" '<img src=x onerror=alert(1)>`;
  const row = ctx.createCategoryRowEl('GAME', 'id1', xssName, 'javascript:alert(1)', null, false);
  const rowHtml = row._toHtml();
  assert.equal(row.attributes.onclick, undefined, 'category row must not set inline onclick attribute');
  assert.equal((row.listeners.click || []).length, 1, 'category row must attach click listener via addEventListener');
  assert(!hasTag(row, 'IMG'), 'category row must not create img element for javascript: poster or XSS payload');
  assert(!rowHtml.includes('javascript:'), 'category row must reject javascript: poster');
  assert(rowHtml.includes('data-value="x&quot; onclick=&quot;alert(1)&quot;'), 'XSS payload in attribute must be escaped');
  assert(rowHtml.includes('&lt;img src=x onerror=alert(1)&gt;'), 'XSS payload in text node must be escaped');

  ctx.renderSessionItems([{ index: 0, active: true, expired: false, channel_id: 'cid-1', channel_name: xssName, profile_image_url: 'javascript:alert(2)' }]);
  const sessList = document.getElementById('channel-list-items');
  const sessHtml = sessList.innerHTML;
  assert.equal(sessList.childNodes[0].attributes.onclick, undefined, 'session card must not set inline onclick attribute');
  assert(!hasTag(sessList, 'IMG'), 'session list must not create img element for javascript: avatar or XSS payload');
  assert(!sessHtml.includes('javascript:'), 'session list must reject javascript: avatar');
}

// 11. Midroll Ad HUD UI & shortcut wiring parity
function testAdHudUiAndShortcuts() {
  const managerHtml = read('ui/overlay-settings/manager.html');
  assert(managerHtml.includes('data-add-type="ad-hud"'), 'overlay add menu must offer ad-hud');
  assert(managerHtml.includes('id="ad-hud-fields"'), 'overlay editor must include #ad-hud-fields');
  assert(managerHtml.includes('id="url-field"'), 'overlay editor must tag #url-field');
  assert(managerHtml.includes('id="login-link-row"') && managerHtml.includes('class="toggle-switch toggle-switch--sm"'), 'single On/Off settings must use toggle switches');
  assert(managerHtml.includes('id="global-capture-exclude"'));
  for (const mode of ['arrange', 'interact', 'pass']) {
    assert(managerHtml.includes(`data-css-tab="${mode}"`));
  }
  for (const pos of ['top-left', 'top-center', 'top-right']) {
    assert(managerHtml.includes(`data-hud-pos="${pos}"`), `missing preset position ${pos}`);
  }
  for (const prev of ['warn10m', 'urgent10s', 'postponed', 'playing', 'shake']) {
    assert(managerHtml.includes(`data-hud-preview="${prev}"`), `missing preview button ${prev}`);
  }
  for (const toggleId of ['hud-alert-warn10m', 'hud-alert-urgent10s', 'hud-alert-postponed', 'hud-alert-playing', 'hud-auto-delay-first', 'hud-crisp-accent']) {
    assert(managerHtml.includes(`id="${toggleId}"`), `missing toggle #${toggleId}`);
  }

  const dockHtml = read('ui/main-dock/index.html');
  assert(dockHtml.includes('data-shortcut="ad"'));
  assert.equal((dockHtml.match(/\bdata-capture\b/g) || []).length, 2);

  const hudHtml = read('ui/ad-hud/index.html') + read('ui/ad-hud/app.js');
  assert(hudHtml.includes("new EventSource('/events/theme')"), 'ad-hud must subscribe to /events/theme SSE');
  assert(hudHtml.includes('/chzzkdock/ad-hud/pending-preview'), 'ad-hud must bootstrap pending preview state');
  assert(hudHtml.includes('id="hud-announcement" role="status" aria-live="polite"'), 'ad-hud must separate live announcement region');
  assert(hudHtml.includes('@media (prefers-reduced-motion: reduce)'), 'ad-hud must honor prefers-reduced-motion');
  assert(hudHtml.includes('ad-hud:hide'));
  assert(hudHtml.includes('chat-overlay:drag'));

}

// 12. Refactored main-dock helpers, MyPage modal, popover registry, toast cap, category stats & thumbnail modal
async function testMainToolbarPopoversMyPageToastAndCleanup() {
  const indexHtml = read('ui/main-dock/index.html');
  assert(indexHtml.includes('id="header-login-required-btn"'), 'header login-required box must exist');

  const { ctx, nodes, docListeners } = createDockTestEnv({
    autoCreate: true,
    setTimeout: (fn, ms) => schedule(fn, ms > 50 ? 15 : ms),
    globals: {
      AbortSignal: { timeout: () => undefined },
      fetch: async () => ({ ok: false, status: 500, json: async () => ({}) }),
      Event: class { constructor(type) { this.type = type; } },
      checkLoginGuard: () => true,
      openExternalUrl() {},
      saveAppSettingField() {},
      setBroadcastFormLocked() {},
      initConnection() {},
      checkObsScriptStatus() {},
      loadBroadcastPresets() {},
      loadCategoryFavorites() {},
      checkForUpdate() {},
      loadAllDockSettings() {},
      requestAnimationFrame: (fn) => fn(),
      Image: class {},
    },
  });
  vm.runInContext(read('ui/shared/api.js'), ctx);
  ctx.apiFetch = async (url) => {
    if (url === '/chzzkdock/broadcast') {
      return { ok: true, status: 200, json: async () => ({ content: { defaultThumbnailImageUrl: 'https://img.example/new.png' } }) };
    }
    if (url === '/chzzkdock/mypage') {
      return {
        ok: true,
        status: 200,
        json: async () => ({
          channelId: 'cid-1',
          grade: 'PRO',
          joinedDate: '2024.05.06.',
          summary: { subscriberCount: 12, followerCount: 250, totalLiveDurationSeconds: 72000 },
          history: [{ grade: 'PRO', gradeName: '프로', isAvailableToEarnProfit: true, createdDate: '2026-01-01' }],
        }),
      };
    }
    return { ok: false, status: 404, json: async () => ({}) };
  };
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), ctx);

  vm.runInContext(`userChannelId = 'cid-1';`, ctx);
  ctx.checkLoginGuard = () => true;

  // Hide overlay modals/popovers initially (matching index.html default hidden class)
  for (const hiddenId of [
    'modal-custom-confirm', 'modal-updater', 'modal-donation-board',
    'modal-dsetting-chat', 'modal-dsetting-video', 'modal-dsetting-mission', 'modal-dsetting-sub',
    'modal-mypage', 'modal-thumbnail', 'modal-preset-load',
    'channel-popover-menu', 'popover-chatmode', 'popover-donations', 'popover-replay-menu'
  ]) {
    ctx.document.getElementById(hiddenId).classList.add('hidden');
  }

  // A. showToast 1-item cap + replace option (using core.js implementation, not noop)
  const toastBox = ctx.document.getElementById('toast-container');
  ctx.showToast('알림 1', 'info', '하나');
  ctx.showToast('알림 2', 'success', '둘');
  ctx.showToast('알림 3', 'warn', '셋');
  assert.equal(toastBox.children.length, 1, 'showToast must cap visible toasts at 1');
  assert(toastBox.innerHTML.includes('알림 3') && !toastBox.innerHTML.includes('알림 1') && !toastBox.innerHTML.includes('알림 2'), 'previous toasts must be replaced by the latest toast');
  ctx.showToast('단독 알림', 'info', '', { replace: true });
  assert.equal(toastBox.children.length, 1, 'showToast({ replace: true }) must keep 1 visible toast');

  // B. POPOVER_REGISTRY & Esc closing replay menu & MyPage modal
  const replayMenu = ctx.document.getElementById('popover-replay-menu');
  const replayBtn = ctx.document.getElementById('btn-opt-replay');
  replayMenu.classList.add('hidden');
  ctx.toggleReplayMenu();
  assert(!replayMenu.classList.contains('hidden'), 'toggleReplayMenu must open replay menu');
  assert.equal(replayBtn.getAttribute('aria-expanded'), 'true');
  // Clicking outside closes via unified click listener
  const outsideTarget = createEl('outside');
  docListeners.click.forEach((fn) => fn({ target: outsideTarget }));
  assert(replayMenu.classList.contains('hidden'), 'unified outside click listener must close replay menu');
  // Reopen & press Escape
  ctx.toggleReplayMenu();
  assert(!replayMenu.classList.contains('hidden'));
  docListeners.keydown.forEach((fn) => fn({ key: 'Escape', isComposing: false, preventDefault() {} }));
  assert(replayMenu.classList.contains('hidden'), 'Escape must close popover-replay-menu via closeAllPopovers');

  // B2. Clicking menu-drawer / theme toggle (even via composedPath when child icon mutates) must keep menu-left-popover open
  const drawerEl = ctx.document.getElementById('menu-drawer');
  const drawerThemeIcon = ctx.document.getElementById('drawer-theme-icon');
  const detachedSvg = createEl('detached-svg');
  drawerEl.contains = (t) => t === drawerEl || t === drawerThemeIcon;
  ctx.openMenuLeftPopover('popover-donations');
  assert(!ctx.document.getElementById('popover-donations').classList.contains('hidden'), 'popover-donations must open');
  ctx.toggleThemeMode();
  docListeners.click.forEach((fn) => fn({
    target: detachedSvg,
    composedPath: () => [detachedSvg, drawerThemeIcon, drawerEl],
  }));
  assert(!ctx.document.getElementById('popover-donations').classList.contains('hidden'), 'clicking theme toggle inside menu-drawer must not close popover-donations');
  ctx.closeMenuDrawer();

  // C. The shipped entry point binds to the card, not to broadcast.js.
  assert(indexHtml.includes('src="/ui/main-dock/js/boot.js"'));
  assert(read('ui/main-dock/js/boot.js').includes("'mypage'"), 'boot must load MyPage');
  const byId = (id) => ctx.document.getElementById(id);
  const mpModal = byId('modal-mypage');
  const card = byId('mypage-modal-card');
  const mpBody = byId('mypage-modal-body');
  const grade = byId('mypage-grade');
  const controls = {};
  const tabs = [];
  let focused;
  // Only the static controls queried by the real module need a fixture.
  const markup = indexHtml.split('id="mypage-modal-card"')[1].split('</footer>')[0];
  for (const [, attrs, kind, name] of markup.matchAll(/<button\b([^>]*\bdata-(act|tab)="(\w+)"[^>]*)>/g)) {
    const control = createEl(attrs.match(/\bid="([^"]+)"/)?.[1] || '', [], 'button');
    control.dataset[kind] = name;
    control.focus = () => { focused = control; };
    controls[name] = control;
    if (kind === 'tab' && attrs.includes('role="tab"')) tabs.push(control);
  }
  assert.deepEqual(tabs.map(tab => tab.dataset.tab), ['channel', 'revenue', 'history']);
  const label = createEl('', [], 'span');
  controls.refresh.querySelector = sel => sel === 'span' ? label : null;
  card.querySelectorAll = sel => sel === '[role=tab]' ? tabs : [];
  card.querySelector = sel => controls[sel.match(/\[data-act=(\w+)\]/)?.[1]] || null;
  byId('header-live-icon').focus = () => { focused = byId('header-live-icon'); };
  const walk = node => node.children.flatMap(child => [child, ...walk(child)]);
  mpBody.querySelector = sel => {
    const act = sel.match(/\[data-act=(\w+)\]/)?.[1];
    const el = walk(mpBody).find(node => sel === '.mp-iserror'
      ? node.classList.contains('mp-iserror') : act && node.dataset.act === act);
    if (el) el.focus = () => { focused = el; };
    return el || null;
  };
  mpBody.querySelectorAll = sel => sel === '.mp-cash-row:enabled'
    ? walk(mpBody).filter(el => el.classList.contains('mp-cash-row') && !el.disabled) : [];
  const click = async name => {
    const button = controls[name] || walk(mpBody).find(el => el.dataset.act === name);
    assert(button && !button.disabled, name + ' must be available');
    button.closest = sel => sel === 'button' ? button : null;
    card.listeners.click.forEach(fn => fn({ target: button }));
    await flush();
  };
  const esc = () => docListeners.keydown.forEach(fn => fn({ key: 'Escape', isComposing: false, preventDefault() {} }));
  vm.runInContext(read('ui/main-dock/js/mypage.js'), ctx);
  // The VM's window and global are distinct; browser inline and Esc handlers see both.
  ctx.closeMyPageModal = ctx.window.closeMyPageModal;
  ctx.dismissedBetaNotices.revenue = true;
  const previousFetch = ctx.apiFetch;
  const requests = [];
  let revenue = [{ totalRevenue: 43210, totalSettlement: 29100, donationCount: 5, settlementStatus: 'SETTLED', paidSettlementDate: [2026, 3] }];
  let finish;
  ctx.apiFetch = async (url, options) => {
    if (url === '/chzzkdock/mypage' || url.startsWith('/chzzkdock/revenue/summary?')) requests.push({ url, options });
    if (!url.startsWith('/chzzkdock/revenue/summary?')) return previousFetch(url, options);
    const yearMonth = new URL(url, 'http://localhost').searchParams.get('yearMonth');
    if (revenue === 'pending') return new Promise(resolve => { finish = resolve; });
    return { ok: !!revenue, status: revenue ? 200 : 502, json: async () => ({ summaryList: revenue.map(row => ({ yearMonth, ...row })) }) };
  };
  ctx.window.openMyPageModal();
  await flush();
  assert(!mpModal.classList.contains('hidden'), 'MyPage modal must open cleanly');
  assert(!grade.hidden && grade.textContent === '프로' && grade.classList.contains('mp-pro'));
  assert.match(mpBody.innerHTML, /구독자.*12<small>명<\/small>.*팔로워.*250<small>명<\/small>.*20<small>시간<\/small>/);
  await click('history');
  assert.equal(controls.history.getAttribute('aria-selected'), 'true');
  assert.match(mpBody.innerHTML, /프로.*2026\.01\.01/);
  assert.equal(requests.length, 1, 'channel and history share one response');
  await click('revenue');
  assert(!mpBody.innerHTML.includes('43,210'), 'amounts are private by default');
  await click('all');
  assert.match(mpBody.innerHTML, /43,210원.*29,100원.*5건/);
  await click('refresh');
  assert(!mpBody.innerHTML.includes('43,210'), 'refresh masks amounts again');
  assert.equal(requests[1].url, requests[2].url, 'same month is refreshed, not the profile');
  await click('total');
  assert(mpBody.innerHTML.includes('43,210원') && !mpBody.innerHTML.includes('29,100원'));
  await click('help');
  esc();
  assert(!mpModal.classList.contains('hidden') && mpBody.querySelector('[data-act=help]').getAttribute('aria-expanded') === 'false');
  revenue = 'pending';
  await click('prev');
  assert(!mpBody.innerHTML.includes('43,210') && !mpBody.innerHTML.includes('지급'));
  revenue = null;
  await click('prev');
  finish({ ok: true, status: 200, json: async () => ({ summaryList: [] }) });
  await flush();
  assert(mpBody.querySelector('.mp-iserror') && !mpBody.innerHTML.includes('지급'), 'late month response cannot replace a newer error');
  revenue = [];
  await click('retry');
  assert(mpBody.innerHTML.includes('이달 후원 내역 없음') && !mpBody.innerHTML.includes('0원'));
  revenue = [{ totalRevenue: 0, totalSettlement: 0, donationCount: 0, settlementStatus: 'NONE' }];
  await click('refresh');
  await click('all');
  assert.match(mpBody.innerHTML, /0원.*0건/);
  assert(requests.every(({ options }) => options.headers['X-ChzzkDock-Channel'] === 'cid-1' && options.cache === 'no-store'));
  ctx.apiFetch = previousFetch;
  esc();
  assert(mpModal.classList.contains('hidden'), 'Escape must close modal-mypage');
  assert.equal(focused, byId('header-live-icon'));
  assert.equal(mpBody.innerHTML, '', 'closing clears all displayed values');

  // D. Thumbnail modal syncs newer server thumbnail via updateThumbnailToolbarButton without ReferenceError
  ctx.currentLiveSetting.defaultThumbnailImageUrl = null;
  await ctx.openThumbnailModal();
  await flush();
  assert.equal(ctx.currentLiveSetting.defaultThumbnailImageUrl, 'https://img.example/new.png');
  assert(ctx.document.getElementById('btn-thumbnail').classList.contains('text-[#00FFA3]'), 'thumbnail button must reflect newly fetched thumbnail');

  // E. Category normalization & stats suppression of GAME/ETC + remote AD card + auth/url helpers
  const talkNorm = ctx.normalizeCategoryItem({ categoryId: 'Talk', categoryValue: 'Talk', categoryType: 'ETC' });
  assert.equal(talkNorm.id, 'talk');
  assert(talkNorm.poster.includes('category_poster_talk.png'));

  const statRow = createEl('stat-row');
  const categoryStats = { openLiveCount: 14, concurrentUserCount: 2500 };
  ctx.applyCategoryRowStats(statRow, categoryStats);
  assert(statRow.classList.contains('hidden'), 'category statistics must be hidden by default');
  ctx.applySavedDockControls({ show_category_stats: true });
  ctx.applyCategoryRowStats(statRow, categoryStats);
  assert(statRow.innerHTML.includes('시청') && statRow.innerHTML.includes('방송') && !statRow.innerHTML.includes('GAME'), 'category stats must omit GAME label');

  vm.runInContext(`remoteAdTimelineState = { isLive: true, canPostpone: true, remainedPostponeCount: 2, maxPostponeCount: 2, postponeBlockedReason: '' };`, ctx);
  ctx.renderRemoteFeed([{ newsFeedType: 'MIDROLL_AD', body: '5분 뒤 중간 광고가 시작됩니다.', createdDate: '2026-12-06T00:00:00Z' }]);
  const feedHtml = ctx.document.getElementById('remote-feed-list').innerHTML;
  assert(feedHtml.includes('남은 횟수 2/2') && feedHtml.includes('remote-ad-btn-on'), 'remote AD feed card must render remaining count and active postpone button');

  ctx.populateLocalDockUrlInputs();
  assert.equal(ctx.document.getElementById('field-mini-dock-url').value, 'http://localhost:8081/mini');
  ctx.setAuthConnectedUI();
  assert.equal(ctx.document.getElementById('header-login-required-btn').style.display, 'none');
  await ctx.handleSessionExpired();
  assert.equal(ctx.document.getElementById('header-login-required-btn').style.display, 'inline-flex');
  assert.equal(ctx.document.getElementById('header-channel-name').style.display, 'none');

}

async function testBroadcastEditsDuringSaveAndSync() {
  let resolveSave, sentRequestId, sentRevision, sentPayload, saveCalls = 0;
  const { ctx, document } = createDockTestEnv({
    setTimeout: () => 0,
    globals: { checkLoginGuard: () => true, requestAnimationFrame: () => 0 },
    chzzkApi: { saveBroadcast: (payload, requestId, revision) => new Promise(resolve => { saveCalls++; sentPayload = payload; sentRequestId = requestId; sentRevision = revision; resolveSave = resolve; }) },
  });
  document.readyState = 'loading';
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), ctx);
  ctx.showToast = () => {};
  ctx.syncStreamOptionIconButtons = () => {};
  ctx.updateCategoryFavoriteToggleUI = () => {};
  ctx.renderTags = () => {};
  vm.runInContext("userChannelId = 'test'; broadcastRevision = 'epoch:0'; broadcastSettingsLoaded = true; currentDonationState = {chatDonationActive: false, videoDonationActive: false, missionDonationActive: false};", ctx);
  document.getElementById('live-title').value = '원래 제목';
  ctx.updateSavedBroadcastBaseline();
  document.getElementById('live-title').value = '보낸 제목';
  const pending = ctx.saveAll();
  await flush();
  assert(resolveSave, 'save request must be pending');
  assert.deepEqual(Object.keys(sentPayload.changes), ['defaultLiveTitle'], 'title edit must not send stale adult or promotion flags');
  document.getElementById('live-title').value = '원래 제목';
  ctx.syncBroadcastFromDock({ defaultLiveTitle: '보낸 제목', _dockRequestId: sentRequestId });
  assert.equal(document.getElementById('live-title').value, '원래 제목', 'own event must not overwrite a reversion made during save');
  resolveSave({ ok: true, json: async () => ({}) });
  await pending;
  assert.equal(document.getElementById('live-title').value, '원래 제목');
  assert.equal(ctx.checkBroadcastStateDirty(), true, 'edits made after sending must remain dirty');

  document.getElementById('live-title').value = '로컬 편집';
  document.getElementById('toggle-clip').checked = false;
  ctx.updateSavedBroadcastBaseline();
  document.getElementById('live-title').value = '저장 안 한 제목';
  ctx.syncBroadcastFromDock({ defaultLiveTitle: '다른 독 제목', clipActive: true });
  assert.equal(document.getElementById('live-title').value, '저장 안 한 제목');
  assert.equal(document.getElementById('toggle-clip').checked, true);
  assert.equal(ctx.checkBroadcastStateDirty(), true, 'local edits must stay dirty after another dock saves');

  document.getElementById('live-title').value = '실패 전 제목';
  const failed = ctx.saveAll();
  await flush();
  document.getElementById('live-title').value = '실패 후 수정';
  resolveSave({ ok: false, json: async () => ({ message: '실패' }) });
  await failed;
  assert.equal(document.getElementById('live-title').value, '실패 후 수정');
  assert.equal(ctx.checkBroadcastStateDirty(), true, 'failed saves must preserve edits');

  document.getElementById('category-search').value = '게임';
  document.getElementById('category-search').dataset.confirmedValue = '게임';
  document.getElementById('category-id').value = 'game';
  document.getElementById('category-type').value = 'GAME';
  vm.runInContext("isDropsSupported = true; isDropsActive = true; currentDropsCampaignNo = 42;", ctx);
  const fallback = ctx.saveAll();
  await flush();
  resolveSave({ ok: true, headers: { get: () => 'drops_disabled' }, json: async () => ({}) });
  await fallback;
  assert.equal(vm.runInContext('isDropsActive', ctx), false, 'server drops fallback must update the visible state');
  assert.equal(vm.runInContext('savedBroadcastBaseline.dropsCampaignNo', ctx), null);

  document.getElementById('category-search').value = '이전 게임';
  document.getElementById('category-id').value = 'old';
  document.getElementById('category-type').value = 'GAME';
  vm.runInContext("isDropsSupported = true; isDropsActive = true; currentDropsCampaignNo = 42;", ctx);
  ctx.updateSavedBroadcastBaseline();
  ctx.checkCategoryDropsSupport = () => {};
  ctx.syncBroadcastFromDock({ category: { categoryId: 'new', categoryType: 'GAME', categoryValue: '새 게임' }, dropsCampaignNo: null });
  assert.equal(vm.runInContext('isDropsSupported', ctx), false, 'old category campaign must not remain available after peer category change');
  assert.equal(vm.runInContext('currentDropsCampaignNo', ctx), null);

  let resolveSearch;
  ctx.fetchCategoriesApi = () => new Promise(resolve => { resolveSearch = resolve; });
  document.getElementById('category-search').value = '이전 검색';
  document.getElementById('category-id').value = '';
  document.getElementById('category-dropdown').querySelectorAll = () => [];
  const categorySearch = ctx.autoConfirmOrValidateCategory();
  assert.equal(ctx.autoConfirmOrValidateCategory(), categorySearch, 'blur and apply share the pending confirmation');
  document.getElementById('category-search').value = '새 검색';
  resolveSearch([{ categoryId: 'old', categoryValue: '이전 검색', categoryType: 'GAME' }]);
  await categorySearch;
  assert.equal(document.getElementById('category-search').value, '새 검색', 'late category lookup must preserve later typing');

  vm.runInContext("currentDonationBoardMessage = '편집한 전광판'; availableWatchParties = [{watchPartyNo: 7, donationBoardInfo: {channelDonationBoardMessage: '이전 전광판'}}];", ctx);
  document.getElementById('select-watch-party').value = '7';
  ctx.fetchAndRenderWatchParties = async () => ({ok: true});
  await ctx.reloadWatchPartiesOnly(true);
  assert.equal(vm.runInContext('currentDonationBoardMessage', ctx), '편집한 전광판', 'refresh must preserve the edited board message');

  const originalSaveAll = ctx.saveAll;
  let fullBoardSaveCalls = 0, boardOnlyPayload;
  ctx.saveAll = () => { fullBoardSaveCalls++; };
  ctx.chzzkApi.saveDonationBoard = async payload => { boardOnlyPayload = payload; return {ok:true, headers:{get:()=>null}}; };
  const titleBeforeBoardSave = document.getElementById('live-title').value;
  await ctx.saveDonationBoardNow();
  assert.equal(fullBoardSaveCalls,0,'board Save must never call the full broadcast save');
  assert.equal(boardOnlyPayload.message,'편집한 전광판');
  assert.equal(boardOnlyPayload.watchPartyNo,7);
  assert.equal(document.getElementById('live-title').value,titleBeforeBoardSave,'board save must preserve the local title draft');
  vm.runInContext("currentDonationBoardMessage = '임시 보관한 문구';",ctx);
  ctx.chzzkApi.getBroadcast = async () => ({ok:true,json:async()=>({content:{watchParty:{watchPartyNo:7,donationBoardInfo:{channelDonationBoardMessage:'서버 문구'}}}})});
  await ctx.openDonationBoardModal();
  assert.equal(vm.runInContext('currentDonationBoardMessage',ctx),'임시 보관한 문구','reopening must not discard a temporary board draft');
  ctx.closeDonationBoardModal();
  let resolveBoardRead;
  ctx.chzzkApi.getBroadcast = () => new Promise(resolve=>{resolveBoardRead=resolve});
  const staleBoardOpen = ctx.openDonationBoardModal();
  vm.runInContext('activeWatchParty = {watchPartyNo:8,donationBoardInfo:{}}',ctx);
  resolveBoardRead({ok:true,json:async()=>({content:{watchParty:{watchPartyNo:7,donationBoardInfo:{}}}})});
  await staleBoardOpen;
  assert.equal(vm.runInContext('activeWatchParty.watchPartyNo',ctx),8,'an old board read must not restore a previous watch party');
  vm.runInContext('activeWatchParty = availableWatchParties[0]',ctx);
  ctx.saveAll = originalSaveAll;

  document.getElementById('select-watch-party').value = '';
  document.getElementById('category-search').value = '';
  document.getElementById('category-id').value = '';
  document.getElementById('category-type').value = '';
  ctx.updateSavedBroadcastBaseline();
  vm.runInContext("broadcastRevision = 'rev-1';", ctx);
  document.getElementById('live-title').value = '충돌 중 편집';
  ctx.chzzkApi.getBroadcast = async () => ({ok: true, headers: {get: () => 'rev-2'}, json: async () => ({defaultLiveTitle: '다른 독 제목', paidPromotion: true})});
  const conflict = ctx.saveAll();
  await flush();
  resolveSave({ok: false, status: 409, json: async () => ({message: '다른 독에서 변경'})});
  await conflict;
  assert.equal(document.getElementById('live-title').value, '충돌 중 편집');
  assert.equal(document.getElementById('toggle-paid-promotion').checked, true);
  assert.equal(vm.runInContext('broadcastRevision', ctx), 'rev-2');
  assert.equal(ctx.checkBroadcastStateDirty(), true, 'conflict must preserve edits for retry');

  vm.runInContext("broadcastRevision = 'epoch:2';", ctx);
  document.getElementById('live-title').value = '최신 제목';
  ctx.updateSavedBroadcastBaseline();
  ctx.syncBroadcastFromDock({defaultLiveTitle: '늦은 이전 제목', _dockRevision: 'epoch:1'});
  assert.equal(document.getElementById('live-title').value, '최신 제목');
  assert.equal(vm.runInContext('broadcastRevision', ctx), 'epoch:2');

  let resolveChat;
  ctx.fetchAndRenderWatchParties = async () => ({ok: false});
  ctx.fetchChannelDropsCampaigns = async () => [];
  ctx.chzzkApi.getBroadcast = async () => ({ok: true, headers: {get: () => 'epoch:2'}, json: async () => ({defaultLiveTitle: '오래된 조회'})});
  ctx.chzzkApi.getChatRule = () => new Promise(resolve => { resolveChat = resolve; });
  const load = ctx.loadCurrentSettings(true);
  await flush();
  ctx.syncBroadcastFromDock({defaultLiveTitle: '최신 동기화', _dockRevision: 'epoch:3'});
  resolveChat({ok: true, json: async () => ({})});
  await load;
  assert.equal(document.getElementById('live-title').value, '최신 동기화', 'older load must not overwrite a newer event');

  let finishDonation;
  ctx.updateDonationSetting = () => new Promise(resolve => { finishDonation = resolve; });
  const wpSelSync = document.getElementById('select-watch-party');
  const wpOptSync = document.createElement('option');
  wpOptSync.value = '7';
  wpOptSync.textContent = 'RS 같이보기';
  wpSelSync.appendChild(wpOptSync);
  wpSelSync.value = '7';
  const rsParty = { watchPartyNo: 7, watchPartyType: 'RS', selectable: true };
  ctx.reloadWatchPartiesOnly = async () => [rsParty];
  vm.runInContext("broadcastRevision = 'epoch:4'; currentDonationState = {chatDonationActive: false, videoDonationActive: false, missionDonationActive: false}; activeWatchParty = { watchPartyNo: 7, watchPartyType: 'RS', selectable: true };", ctx);
  const slowSave = ctx.saveAll();
  await flush();
  assert(finishDonation, 'RS watch-party save must wait for required chat donation enable');
  ctx.syncBroadcastFromDock({clipActive: true, _dockRevision: 'epoch:5'});
  finishDonation(true);
  await flush();
  assert.equal(sentRevision, 'epoch:4', 'save must use the revision captured with its form values');
  resolveSave({ok: false, status: 409, json: async () => ({message: '다른 독에서 변경'})});
  await slowSave;
  wpSelSync.value = '';
  vm.runInContext("activeWatchParty = null;", ctx);

  document.getElementById('toggle-chat-donation').checked = false;
  document.getElementById('category-id').value = 'old-id';
  document.getElementById('category-search').value = '검색 결과 없음';
  document.getElementById('category-search').dataset.confirmedValue = '이전 카테고리';
  ctx.fetchCategoriesApi = async () => [];
  const callsBeforeInvalidCategory = saveCalls;
  await ctx.saveAll();
  assert.equal(saveCalls, callsBeforeInvalidCategory, 'an unconfirmed category must not submit the old category ID');
  assert.equal(document.getElementById('category-search').value, '검색 결과 없음');
}

async function testPartyAndMainScreenFixes() {
  let getPartyFn = async () => ({
    ok: true,
    json: async () => ({
      participating: true,
      myChannelId: 'cid-party',
      partyNo: 10,
      status: 'PLAYING',
      memberCount: 6,
      members: Array.from({ length: 6 }, (_, i) => ({
        channelId: `m-${i}`,
        channelName: `멤버${i}`,
        channelImageUrl: '',
        partyMemberNo: i + 1,
      })),
    }),
  });
  let saveBroadcastFn = async () => ({ ok: false, status: 500, json: async () => ({ message: '서버 오류' }) });
  const { ctx, document } = createDockTestEnv({
    setTimeout: () => 0,
    globals: {
      checkLoginGuard: () => true,
      requestAnimationFrame: () => 0,
      EventSource: function () { return { addEventListener() {}, close() {} }; },
      MutationObserver: function () { return { observe() {}, disconnect() {} }; },
    },
    chzzkApi: {
      getLiveStatus: async () => ({ ok: true, json: async () => ({ isLive: false }) }),
      getParty: (...args) => getPartyFn(...args),
      getWatchParties: async () => ({ ok: false, json: async () => ({}) }),
      getBroadcast: async () => ({
        ok: true,
        headers: { get: () => 'epoch:1' },
        json: async () => ({
          content: {
            defaultLiveTitle: '서버 제목',
            tags: [],
            adult: false,
            clipActive: true,
            krOnlyViewing: true,
            paidPromotion: false,
            replayPublishType: 'MANUAL',
          },
        }),
      }),
      getChatRule: async () => ({ ok: true, json: async () => ({}) }),
      saveBroadcast: (...args) => saveBroadcastFn(...args),
      toggleDonation: async (target, active) => ({ ok: true, json: async () => ({ [target]: active }) }),
    },
  });
  document.readyState = 'loading';
  vm.runInContext(read('ui/shared/core.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/moderation.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), ctx);
  vm.runInContext(read('ui/main-dock/js/sync.js'), ctx);
  ctx.syncStreamOptionIconButtons = () => {};
  ctx.updateCategoryFavoriteToggleUI = () => {};
  ctx.renderTags = () => {};

  // 1. [FIX-PARTY-AVATAR]: closed party panel updates #channel-party-chip on checkLiveStatus()
  vm.runInContext(`userChannelId = 'cid-party'; broadcastLoadSequence = 1;`, ctx);
  document.getElementById('party-panel').classList.remove('open');
  await ctx.checkLiveStatus();
  await flush();
  const chip = document.getElementById('channel-party-chip');
  assert(!chip.classList.contains('hidden'), 'channel-party-chip must be visible when participating');
  assert.equal(chip.children.length, 5, '4 avatars + 1 extra badge for 6 members');
  assert.equal(chip.children[4].textContent, '+2');

  ctx.chzzkApi.getLiveStatus = async () => ({ok: true, json: async () => ({isLive: true, concurrentUserCount: 84})});
  await ctx.checkLiveStatus();
  await flush();
  ctx.chzzkApi.getLiveStatus = async () => ({ok: false, status: 502});
  await ctx.checkLiveStatus();
  assert.equal(vm.runInContext('isCurrentlyLive && currentViewerCount', ctx), 84);
  assert.equal(document.getElementById('header-live-badge').textContent, '지연');
  ctx.chzzkApi.getLiveStatus = async () => ({ok: true, json: async () => ({isLive: false})});
  await ctx.checkLiveStatus();
  await flush();
  assert.equal(vm.runInContext('isCurrentlyLive', ctx), false);

  // Stale getParty response after account switch must be ignored
  let resolveSlowParty;
  getPartyFn = () => new Promise(r => { resolveSlowParty = r; });
  const staleReq = ctx.refreshPartyStatus(false, false, true);
  await flush();
  vm.runInContext(`userChannelId = 'cid-other'; broadcastLoadSequence = 2;`, ctx);
  resolveSlowParty({
    ok: true,
    json: async () => ({ participating: true, myChannelId: 'cid-party', partyNo: 99, memberCount: 2, members: [] }),
  });
  await staleReq;
  assert.notEqual(vm.runInContext('currentPartyInfo?.partyNo', ctx), 99);

  // 2. Multi-dock sync: confirm modal not mirrored, and showNoticeModal cancels pending confirm
  const pendingConfirm = ctx.showConfirmModal({ title: '확인', message: '진행?' });
  ctx.showNoticeModal({ title: '새 알림', message: '덮어쓰기' });
  assert.equal(await pendingConfirm, false, 'opening a new notice must resolve pending confirm to false');

  // 3. Initial load fills server values cleanly
  vm.runInContext(`userChannelId = 'cid-main'; broadcastSettingsLoaded = false; broadcastRevision = null;`, ctx);
  const titleEl = document.getElementById('live-title');
  titleEl.value = '';
  ctx.fetchAndRenderWatchParties = async () => ({ ok: true, list: [] });
  ctx.fetchChannelDropsCampaigns = async () => [];
  await ctx.loadCurrentSettings(true);
  assert.equal(titleEl.value, '서버 제목', 'initial load must populate server title');
  assert.equal(vm.runInContext('savedBroadcastBaseline.title', ctx), '서버 제목');

  // 4. Watch-party fetch failure stops saveAll() and preserves selection
  const wpSel = document.getElementById('select-watch-party');
  const wpOpt = document.createElement('option');
  wpOpt.value = '555';
  wpOpt.textContent = '같이보기';
  wpSel.appendChild(wpOpt);
  wpSel.value = '555';
  ctx.reloadWatchPartiesOnly = async () => null;
  let saveCalled = 0;
  saveBroadcastFn = async () => { saveCalled++; return { ok: true, headers: { get: () => 'epoch:2' }, json: async () => ({}) }; };
  await ctx.saveAll();
  assert.equal(saveCalled, 0, 'saveAll must abort when watch-party refresh fails');
  assert.equal(wpSel.value, '555', 'watch-party selection must be preserved');

  // 5. Normal saveAll() must not bulk-send video/mission/chat donation toggles; RS watch-party auto-enables chat only
  wpSel.value = '';
  let donationToggleCalls = 0;
  ctx.chzzkApi.toggleDonation = async (target, active) => { donationToggleCalls++; return { ok: true, json: async () => ({ [target]: active }) }; };
  vm.runInContext(`currentDonationState = { chatDonationActive: false, videoDonationActive: false, missionDonationActive: false };`, ctx);
  document.getElementById('toggle-video-donation').checked = true;
  document.getElementById('toggle-mission-donation').checked = true;
  saveBroadcastFn = async () => ({ ok: true, headers: { get: () => 'epoch:2' }, json: async () => ({}) });
  await ctx.saveAll();
  assert.equal(donationToggleCalls, 0, 'normal saveAll must not bulk-send donation toggles');

  // RS watch-party auto-enables chat donation and reports partial apply if saveBroadcast fails
  let lastToastTitle = '';
  ctx.showToast = (t) => { lastToastTitle = t; };
  wpSel.value = '555';
  const rsParty = { watchPartyNo: 555, watchPartyType: 'RS', selectable: true };
  ctx.reloadWatchPartiesOnly = async () => [rsParty];
  vm.runInContext(`activeWatchParty = { watchPartyNo: 555, watchPartyType: 'RS', selectable: true };`, ctx);
  saveBroadcastFn = async () => ({ ok: false, status: 500, json: async () => ({ message: '실패' }) });
  await ctx.saveAll();
  assert.equal(donationToggleCalls, 1, 'RS watch-party saveAll must auto-enable chat donation');
  assert.equal(lastToastTitle, '일부 설정만 적용됨', 'RS partial save must report partial apply warning');

  wpSel.value = '';
  vm.runInContext('isDropsSupported = isDropsActive = true; currentDropsCampaignNo = 42;', ctx);
  saveBroadcastFn = async () => ({ok: true, headers: {get: key => key === 'X-ChzzkDock-Fallback' ? 'drops_disabled' : 'epoch:3'}, json: async () => ({})});
  lastToastTitle = '';
  await ctx.saveAll();
  assert.equal(lastToastTitle, '일부 설정만 적용됨', 'drops fallback must not report full success');
  assert.equal(vm.runInContext('isDropsActive', ctx), false);

}

async function testRemoteParity() {
  const calls = [], tasks = [];
  let confirm = false, reads = 0;
  const state = {paused:true, videoDonationActive:false, volumes:{video:70,tts:16,videoAlert:55},enabled:{videoAlert:false}};
  const ok = data => ({ok:true,json:async()=>data});
  const {ctx,document} = createDockTestEnv({
    setTimeout: (fn,ms) => { tasks.push({fn,ms}); return tasks.length; },
    globals: { userChannelId:'channel', checkLoginGuard:()=>true, requestAnimationFrame:()=>{} },
    chzzkApi: {
      getRemoteState:async()=>{reads++;return ok(state)},
      getRemoteFeeds:async()=>ok({feeds:[]}),
      settleMission:async(...args)=>{calls.push(args);return ok({status:'COMPLETED',success:true})},
      sendRemoteCommand:async(...args)=>{calls.push(args);return ok({})}
    }
  });
  document.readyState='loading';
  for (const file of ['ui/shared/core.js','ui/main-dock/js/moderation.js','ui/main-dock/js/remote-feed.js']) vm.runInContext(read(file),ctx);
  ctx.showConfirmModal=async()=>confirm;
  ctx.showToast=()=>{};
  const el = document.getElementById;
  const buttons = node => node?.tagName==='BUTTON' ? [node] : (node.children||[]).flatMap(buttons);
  const click = btn => btn.listeners.click[0]();
  const mission = (status, s, delta=60000) => ({
    newsFeedType:'DONATION_MISSION_SUGGESTION',newsFeedNo:555,
    missionDonation:{status,success:s,missionText:'test',missionDonationId:'abc',missionEndTime:Date.now()+delta}
  });
  const active = el('remote-mission-active-list'), done = el('remote-mission-completed-list');
  // Go supplies the action window. Exercise both sides of its deadline.
  const pending = {actions:['approve','reject']};
  const approved = {actions:['succeed','fail'], afterDeadline:['fail']};
  for(const [status,delta,window,labels] of [
    ['PENDING',60000,{...pending,deadlineMs:Date.now()+60000},['수락','거절']],
    ['PENDING',-1,{...pending,deadlineMs:Date.now()-1},[]],
    ['APPROVED',-32000,{...approved,deadlineMs:Date.now()-2000},['실패 판정']],
    ['EXPIRED',100,{actions:['fail']},['실패 판정']],
    ['INVALID',500,{},[]],
    ['APPROVED',0,{...approved,deadlineMs:Date.now()+30000},['성공 판정','실패 판정']]
  ]) {
    ctx.renderMissionList([{...mission(status,null,delta),dockMissionActions:window}]);
    assert.deepEqual(buttons(active).map(b=>b.textContent),labels,status);
  }
  await click(buttons(active)[0]);
  assert.equal(calls.length,0,'cancelled settlement');
  confirm=true;
  await click(buttons(active)[0]);
  assert.deepEqual(calls.shift(),['succeed','abc','channel']);
  for(const [status,s,label] of [['COMPLETED',true,'성공'],['COMPLETED',false,'실패'],['REJECTED',false,'거절']]) {
    ctx.renderMissionList([mission(status,s)]);
    assert(done.innerHTML.includes(label));assert.equal(buttons(active).length,0);
  }
  const participation = {...mission('APPROVED'),newsFeedType:'DONATION_MISSION_PARTICIPATION'};
  ctx.renderMissionList([participation]);assert.equal(buttons(active).length,0);
  el('remote-panel').classList.add('open');
  await ctx.loadRemoteState();
  assert.equal(el('remote-video-volume').disabled,true);
  assert.equal(el('remote-alert-video-vol').disabled,true);
  assert.equal(el('remote-tts-volume').value,16);
  assert.equal(el('remote-tts-volume').disabled,true,'unknown flag');
  state.enabled.tts = true;
  await ctx.skipTTS();assert.equal(calls.length,0);
  ctx.window.remoteLive.receive({channelId:'channel',kind:'refresh'});
  ctx.window.remoteLive.receive({channelId:'channel',kind:'state'});
  state.paused=false;
  state.canSendCommands=true;
  for(const t of tasks.filter(x=>x.ms===450)) t.fn();
  await flush();
  assert.equal(reads,2,'coalesced state refresh after feed event');
  assert.equal(el('btn-remote-skip').disabled,false);
  assert.equal(el('remote-tts-volume').disabled,false,'explicit true');
  await Promise.all([ctx.skipTTS(),ctx.skipTTS()]);
  assert.equal(calls.length,1,'in-flight TTS skip must not be duplicated');
  calls.length=0;
  const writes=[];
  let release;
  ctx.chzzkApi.setRemoteVolume=async(type,volume)=>{
    writes.push(volume);
    if(volume===15) await new Promise(resolve=>{release=resolve});
    return ok({});
  };
  const send=volume=>{ctx.sendVolumeCommandDebounced('TTS',volume);return tasks.at(-1).fn()};
  const jobs=[send(15),send(45),send(80)];
  assert.deepEqual(writes,[15]);
  release();
  await Promise.all(jobs);
  assert.deepEqual(writes,[15,80]);
  const feed=el('remote-feed-list');
  const sub={newsFeedType:'SUBSCRIPTION_ALERT',newsFeedNo:89,extraJson:'{"subscriptionText":"hello"}'};
  ctx.renderRemoteFeed([sub]);
  assert(feed.innerHTML.includes('hello'));
  await click(buttons(feed)[0]);
  assert.deepEqual(calls.shift().slice(0,3),['SUBSCRIPTION_TTS_REPLAY','',89]);
  ctx.renderRemoteFeed([sub]);
  assert.equal(buttons(feed)[0].disabled,false,'replay button re-enables immediately after request finishes');
  for(const f of [{isPlaying:false,isPlayed:false},{isPlaying:true},{isPlayed:true}]) {
    ctx.renderRemoteFeed([{...f,newsFeedType:'DONATION_VIDEO_CURRENCY',newsFeedNo:10,extraJson:'{"isAutoPlayVideo":false}'}]);
    const btn=buttons(feed);
    assert.equal(btn.length,2);
    assert(btn[0].textContent.includes(f.isPlaying?'중지':'재생'));
    assert.equal(btn[1].disabled,!!(f.isPlaying||f.isPlayed));
  }
  ctx.chzzkApi.getRemoteFeeds = async()=>({ok:false,status:503,json:async()=>({})});
  ctx.switchRemoteTab('mission');
  await flush();
  assert.equal(active.children[0].textContent,'미션을 불러오지 못했습니다.');
  assert.equal(el('remote-mission-active-count').textContent,'—');
  ctx.chzzkApi.getRemoteFeeds = async()=>ok({feeds:[]});
  await click(buttons(active)[0]);
  assert(active.innerHTML.includes('현재 진행 중인 미션이 없습니다'));
}

function testCollabEmoteFallback() {
  // Exercise the shipped renderer without a WebView session or a live image server.
  const source = read('internal/core/collab_chat_public.js').replace(/\r\n/g, '\n');
  const token = source.match(/const emoteToken=[^;]+;/)?.[0];
  const render = source.match(/    function renderMessage\([\s\S]*?\n    }\n/)?.[0];
  assert.ok(token && render, 'locate the actual collaboration message renderer');
  const images = [], output = [];
  const document = {
    createTextNode: text => ({nodeType:3, textContent:text}),
    createDocumentFragment: () => ({append: x => output.push(x)})
  };
  const make = (tag, cls) => {
    assert.equal(tag, 'img'); assert.equal(cls, 'emote');
    const img = {addEventListener(type, fn) { this[type] = fn; },
      replaceWith(node) { output[output.indexOf(this)] = node; }};
    images.push(img); return img;
  };
  const renderMessage = vm.runInNewContext(token + '\n' + render + '\nrenderMessage', {document, make});
  const urls = {one:'https://test.invalid/one.png',two:'https://test.invalid/two.png',
    ok:'https://test.invalid/ok.png',untrusted:'http://test.invalid/plain.png'};
  const message = '<b> {:one:} {:ok:} {:two:} {:untrusted:}';
  renderMessage({replaceChildren() {}}, message, urls);
  assert.deepEqual(images.map(i => [i.alt,i.src]), [
    ['{:one:}',urls.one], ['{:ok:}',urls.ok], ['{:two:}',urls.two]]);
  // Deliver errors after scanning completed, in reverse order; the middle image succeeds.
  images[2].error(); images[0].error();
  assert.equal(output.filter(n => n === images[1]).length, 1);
  assert.ok(output.every(n => n === images[1] || n.nodeType === 3));
  assert.equal(output.map(n => n === images[1] ? n.alt : n.textContent).join(''), message);
}

function testRemotePulseBudget() {
  let now = 5000;
  const cards = [];
  const {ctx, document} = createDockTestEnv({
    setTimeout: () => 1,
    querySelectorAll: s => s === '#remote-panel [data-feed-key]' ? cards : [],
    globals: { Date: {now: () => now}, userChannelId:'ch', activeRemoteTab:'all',
      remoteFilterChips:{DONATION:true}, getFeedCategoryKey:()=> 'DONATION',
      cachedNewsFeeds:[], IS_STANDALONE_REMOTE_VIEW:false }
  });
  vm.runInContext(read('ui/main-dock/js/remote-feed.js'),ctx);
  document.getElementById('remote-panel').classList.add('open');
  document.getElementById('toggle-remote-card-pulse').checked = true;
  document.hidden = true;
  const live = ctx.window.remoteLive;
  const send = n => {
    const card = createEl(''); card.dataset.feedKey = 'feed:' + n; cards.push(card);
    live.receive({kind:'donation',channelId:'ch',item:{newsFeedNo:n,newsFeedType:'DONATION_CHAT'}});
  };
  const marked = () => cards.filter(card => card.classList.contains('remote-fresh')).map(card => card.dataset.feedKey);
  for (let i=1;i<=20;i++) send(i);
  document.hidden = false; live.markCards();
  assert.deepEqual(marked(), ['feed:17','feed:18','feed:19','feed:20'], 'hidden burst keeps only four latest highlights');
  assert.equal(ctx.cachedNewsFeeds.length,20,'full feed history is independent of highlights');
  document.hidden = true; now += 100; send(21);
  document.hidden = false; live.markCards();
  assert.deepEqual(marked(), ['feed:18','feed:19','feed:20','feed:21'], 'eviction also clears a displayed highlight');
  assert.equal(ctx.cachedNewsFeeds.length,20,'new event preserves feed window size');
  now += 2120; live.markCards();
  assert.deepEqual(marked(), ['feed:21'], 'expire at 2220 ms without expiring the newer highlight');
  now += 100; live.markCards();
  assert.deepEqual(marked(), [], 'all highlights expire');
}

function testRemoteHistoryReset() {
  const { ctx } = createDockTestEnv();
  vm.runInContext(read('ui/main-dock/js/remote-feed.js'), ctx);
  const first = ctx.window.remoteLive.acceptHistory('CHAT,VIDEO', { generation: 1, revision: 5 });
  const dup = ctx.window.remoteLive.acceptHistory('CHAT,VIDEO', { generation: 1, revision: 5 });
  ctx.window.remoteLive.resetHistory();
  const afterReset = ctx.window.remoteLive.acceptHistory('CHAT,VIDEO', { generation: 1, revision: 5 });
  assert.strictEqual(first, true, 'first history should be accepted');
  assert.strictEqual(dup, false, 'duplicate revision should be rejected before reset');
  assert.strictEqual(afterReset, true, 'same revision should be accepted after resetHistory()');
}

function testPresetComparison() {
  // Verify applyPreset compares preset-controlled fields against before-apply state (not unrelated dirty fields)
  const nodes = new Map();
  for (const id of ['live-title', 'category-search', 'category-id', 'category-type', 'category-clear', 'tag-container', 'save-text', 'btn-save', 'preset-toolbar-name', 'btn-preset-manage']) {
    nodes.set(id, createEl(id));
  }
  const toasts = [];
  const dropsCalls = [];
  let clearedDrops = 0;
  let formDirty = false;
  const { ctx } = createDockTestEnv({
    nodes,
    globals: {
      activePresetId: null,
      dropsSelectionRevision: 0,
      renderTags() {},
      updateCategoryFavoriteToggleUI() {},
      clearDropsSelection() { clearedDrops++; },
      updateDropsBadgeUI() {},
      checkCategoryDropsSupport(...args) { dropsCalls.push(args); },
      syncLiveTitleUI() {},
      showToast: (t, type, msg) => toasts.push(msg),
    },
  });
  nodes.get('live-title').value = '오늘 방송';
  nodes.get('category-search').value = '롤';
  nodes.get('category-id').value = 'c1';
  nodes.get('category-type').value = 'GAME';
  nodes.get('save-text').textContent = '변경사항 적용';
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  ctx.updateCategoryFavoriteToggleUI = () => {};
  ctx.currentTags = ['게임'];
  vm.runInContext(`broadcastPresets = [
    { id: 'p1', name: '기본', title: '오늘 방송', category_id: 'c1', category_type: 'GAME', category_name: '롤', tags: ['게임'] },
    { id: 'p2', name: '저챗', title: '토크 방송', category_id: 'c2', category_type: 'ETC', category_name: '저스트 채팅', tags: ['잡담'] },
  ];`, ctx);
  ctx.checkBroadcastStateDirty = () => formDirty;

  // Unrelated dirty field (formDirty=true), but preset fields are identical to current form
  formDirty = true;
  ctx.applyPreset('p1');
  assert.equal(toasts.at(-1), "'기본' 프리셋은 현재 설정과 같습니다.");
  assert.ok(clearedDrops >= 1);
  assert.deepEqual(dropsCalls.at(-1), ['롤', 'c1']);

  // Preset changes fields AND form is dirty -> points to actual apply button label
  ctx.applyPreset('p2');
  assert.equal(toasts.at(-1), "'저챗' 설정을 불러왔습니다. 내용을 확인한 뒤 하단의 '변경사항 적용'을 누르세요.");
  assert.deepEqual(dropsCalls.at(-1), ['저스트 채팅', 'c2']);

  // Preset changes fields AND reverts back to saved state (formDirty=false)
  formDirty = false;
  ctx.applyPreset('p1');
  assert.equal(toasts.at(-1), "'기본' 설정을 불러왔습니다. 현재 저장된 방송 설정과 같습니다.");

}

async function testAuditBugRegressions() {
  // 1. party-donation-draft.js custom split review never shows NaN% for last rank
  const draftSrc = read('ui/main-dock/js/party-donation-draft.js');
  assert.ok(draftSrc.includes('(rank.rate ?? lastShare(draft)) / 10'), 'custom split review must fall back to lastShare');

  // 2. removeAccountSession(1) preserves active account caches/draft
  let clearedAccount = false;
  let renderedList = false;
  let loadedSettings = false;
  const { ctx: bCtx } = createDockTestEnv({
    globals: {
      cachedSessions: [{ index: 0 }, { index: 1 }],
      async showConfirmModal() { return true; },
      async apiFetch() { return { ok: true }; },
      clearAccountCaches() { clearedAccount = true; },
      async updateConnectionStatus() { loadedSettings = true; },
      async loadCurrentSettings() { loadedSettings = true; },
      renderChannelPopoverList() { renderedList = true; },
      showToast() {},
      refreshChangedSessionList() { return false; },
    },
  });
  bCtx.document.readyState = 'loading';
  vm.runInContext(read('ui/main-dock/js/broadcast.js'), bCtx);
  bCtx.clearAccountCaches = () => { clearedAccount = true; };
  bCtx.updateConnectionStatus = async () => { loadedSettings = true; };
  bCtx.loadCurrentSettings = async () => { loadedSettings = true; };
  bCtx.renderChannelPopoverList = () => { renderedList = true; };
  await bCtx.removeAccountSession(1, 'rev-1');
  assert.equal(clearedAccount, false, 'removing inactive account must not clear active caches');
  assert.equal(loadedSettings, false, 'removing inactive account must not reload active settings');
  assert.equal(renderedList, true, 'removing inactive account must refresh popover list');

  // 3. Escape inside #party-donation-distribute-modal does not fall through to closeTopmostOverlayOnEsc
  const keyListeners = [];
  const distModal = createEl('party-donation-distribute-modal');
  distModal.matches = sel => sel === ':modal';
  const escCtx = vm.createContext({
    document: {
      addEventListener(type, fn) { if (type === 'keydown') keyListeners.push(fn); },
      getElementById(id) { return id === 'party-donation-distribute-modal' ? distModal : null; },
      querySelector() { return null; },
      querySelectorAll() { return []; },
    },
    window: { addEventListener() {} },
    closeTopmostOverlayOnEsc() { throw new Error('Escape leaked out of distribute modal'); },
  });
  vm.runInContext(read('ui/shared/core.js'), escCtx);
  keyListeners.forEach(fn => fn({ key: 'Escape', isComposing: false, ctrlKey: false, preventDefault() {} }));
}

for (const check of [
  testStaticTailwindParity,
  testRemoteFilterStripe,
  testRemoteHistoryReset,
  testRemotePulseBudget,
  testCollabEmoteFallback,
  testRemoteParity,
  testStatsDockBehaviors,
  testContextMenuAndEscStack,
  testModalLiveApiSyncOnOpen,
  testPartyPanelResetOnClose,
  testCategoryDropdownDropsAndFocusPersistence,
  testBetaNoticePersistence,
  testDomXssHardening,
  testAdHudUiAndShortcuts,
  testPresetComparison,
  testMainToolbarPopoversMyPageToastAndCleanup,
  testBroadcastEditsDuringSaveAndSync,
  testPartyAndMainScreenFixes,
  testAuditBugRegressions,
]) test(check.name, check);


test('dock sync coalesces unsent snapshots, keeps undo and stops stalled scrolling', async () => {
  const source = read('ui/main-dock/js/sync.js');
  const requests = [], frames = [];
  let release;
  const area = {scrollHeight:200,clientHeight:100,get scrollTop(){return 99},set scrollTop(value){}};
  const ctx = {
    source:'fixture',userChannelId:'fixture',remoteScrolls:new Map(),el:()=>area,rememberScroll:()=>{},
    requestAnimationFrame:fn=>frames.push(fn), matchMedia:()=>({matches:false}),
    apiFetch:async(path,{body})=>{
      requests.push(JSON.parse(body).state.value);
      if(requests.length===1) await new Promise(resolve=>{release=resolve});
    }
  };
  vm.runInNewContext([
    source.slice(source.indexOf('let sending ='),source.indexOf('let localInteraction')),
    source.slice(source.indexOf('const post ='),source.indexOf('function sendScrollFrame')),
    source.slice(source.indexOf('function applyScroll'),source.indexOf('function capture()')),
    'globalThis.post = post;'
  ].join('\n'),ctx);
  const send=(value,undo)=>ctx.post({state:{channel:'fixture',value,draft:{changes:{title:undo?{undo}: {value}}}}});
  send('a');
  await flush();
  send('ab'); send('abc'); send('abcd'); send('', 'abcd'); send('z');
  release();
  await flush();
  assert.deepEqual(requests,['a','abcd','','z']);
  ctx.applyScroll({channel:'fixture',id:'scroll',ratio:1});
  for(let i=0;i<6 && frames.length;i++) frames.shift()();
  assert.equal(frames.length,0);
  assert.equal(ctx.remoteScrolls.size,0);
});

test('OBS connection banner offers only a verified plugin upgrade and reuses guarded confirmation', async () => {
  const requests = [], confirmations = [], settingsWrites = [], toasts = [];
  let accept = false, opened = 0;
  const {ctx, document} = createDockTestEnv({
    globals: {
      currentObsStatus: {}, switchSettingsTab: tab => assert.equal(tab, 'general'),
      toggleSettings: () => opened++,
      showConfirmModal: async options => { confirmations.push(options); return accept; },
      showToast: (...args) => toasts.push(args),
      apiFetch: async (url, options) => {
        assert.equal(url, '/obs-plugin/link');
        const body = JSON.parse(options.body);
        requests.push(body);
        return body.check_only
          ? {ok:true,json:async()=>({code:200})}
          : {ok:false,json:async()=>({code:409,obs_running:true,message:'fixture OBS running'})};
      },
    },
  });
  vm.runInContext(read('ui/main-dock/js/settings.js'), ctx);
  ctx.saveAppSettingField = async (field,value) => {settingsWrites.push([field,value]);return true;};
  const el = id => document.getElementById(id);
  el('tab-btn-general').focus = () => {};
  const base = {supported:true,install_blocked:false,installed:false,linked:false,upgrade_required:false,
    portable:false,executable:'C:/fixture/chzzk-dock.exe',dll:'C:/fixture/chzzk-dock.dll'};
  const state = plugin => ({code:200,detected:true,path:'C:/fixture/obs-studio',plugin:{...base,...plugin}});
  const old = state({upgrade_required:true,linked:true});
  const missing = state({});
  const equal = state({installed:true,linked:true});
  const newer = state({installed:true,linked:false});
  const pref = {obs_connect_intro_hidden:false,obs_connect_intro_snoozed:false};
  for(const [value,mode] of [
    [old,'upgrade'],[state({upgrade_required:true}),'upgrade'],[missing,'connect'],
    [equal,''],[newer,''],[state({supported:false,upgrade_required:true}),''],
    [state({install_blocked:true,upgrade_required:true}),''],[state({warning:'unknown',upgrade_required:true}),''],
    [{...old,draft:true},''],[{...old,error:'unknown error'},''],
    [{...old,plugin:{supported:true}},''],[{...old,plugin:{...base,upgrade_required:undefined}},''],
    [{code:200,detected:false,path:'',plugin:null},'folder'],
  ]) assert.equal(ctx.obsConnectIntroMode(value),mode);
  function show(value, preferences=pref) {
    el('obs-connect-intro').hidden=true;
    ctx.currentObsStatus=value;
    ctx.showObsConnectIntro([preferences,value]);
  }
  show(old,{...pref,obs_connect_intro_hidden:true});assert.equal(el('obs-connect-intro').hidden,true);
  show(old,{...pref,obs_connect_intro_snoozed:true});assert.equal(el('obs-connect-intro').hidden,true);
  show(old);
  assert.equal(el('obs-connect-intro').hidden,false);
  assert.equal(el('obs-connect-intro').dataset.action,'upgrade');
  assert.equal(el('obs-connect-intro-message').textContent,'OBS 플러그인을 업데이트하시겠습니까?');
  assert.equal(el('obs-connect-intro-action').textContent,'업데이트');
  assert.equal(requests.length,0,'banner display makes no request');
  await ctx.openObsConnectSettings();
  assert.equal(opened,1);
  assert.equal(confirmations.length,1);
  assert.match(confirmations[0].title,/업데이트/);
  assert.equal(confirmations[0].confirmText,'업데이트');
  assert.equal(requests.length,1,'cancelled confirmation may only precheck');
  assert.deepEqual(requests[0],{custom_dir:old.path,install:false,upgrade:true,portable:false,check_only:true});
  assert.equal(el('obs-connect-intro').hidden,true);
  show(old);accept=true;await ctx.openObsConnectSettings();
  assert.equal(requests.length,3);
  assert.deepEqual(requests[2],{custom_dir:old.path,install:false,upgrade:true,portable:false});
  assert.equal(ctx.currentObsStatus.obs_running,true);
  assert.equal(toasts.at(-1)[2],'fixture OBS running');
  show(old);ctx.currentObsStatus=equal;ctx.updateObsPluginUI();
  assert.equal(el('obs-connect-intro').hidden,true);
  await ctx.openObsConnectSettings();assert.equal(requests.length,3,'stale banner cannot update current plugin');
  show(missing);assert.equal(el('obs-connect-intro').dataset.action,'connect');
  assert.equal(el('obs-connect-intro-action').textContent,'연결 설정');
  assert.notEqual(el('obs-connect-intro-message').textContent,'OBS 플러그인을 업데이트하시겠습니까?');
  await ctx.openObsConnectSettings();assert.equal(requests.length,3,'install setup still opens settings only');
  show(old);await ctx.dismissObsConnectIntro({disabled:false});
  assert.deepEqual(settingsWrites,[['obs_connect_intro_snoozed',true]]);
  assert.equal(el('obs-connect-intro').hidden,true);
});
