(() => {
  const manager = document.querySelector('.overlay-manager');
  if (!manager) return;
  const urlsPanel = manager.closest('#urls-panel');
  const dialog = manager.querySelector('#overlay-editor');
  const list = manager.querySelector('#layers');
  const editor = document.querySelector('#editor');
  const status = document.querySelector('#status');
  const editorStatus = document.querySelector('#editor-status');
  const editorTitle = document.querySelector('#editor-title');
  const globalCaptureToggle = manager.querySelector('#global-capture-exclude');
  const globalCaptureIcon = manager.querySelector('#global-capture-icon');
  const globalCaptureLabel = manager.querySelector('#global-capture-label');
  const addBtn = manager.querySelector('#add');
  const collabChatEntry = manager.querySelector('#collab-chat-entry');
  const collabQuery = manager.querySelector('#collab-query');
  const collabClear = manager.querySelector('#collab-clear');
  const collabStatus = manager.querySelector('#collab-status');
  const collabResults = manager.querySelector('#collab-results');
  const collabSaved = manager.querySelector('#collab-saved');
  const collabWindow = manager.querySelector('#collab-window');
  const collabSubmit = manager.querySelector('#collab-submit');
  let collabSettings = null, collabOriginal = null, collabLoading = false;
  let collabSearchVersion = 0, collabReadVersion = 0;
  let collabMatches = [];
  const collabID = 'collab-chat';
  const collabAuto = manager.querySelector('#collab-auto');
  const collabSearch = manager.querySelector('#collab-search');
  const collabSearchToggle = manager.querySelector('#collab-search-toggle');
  const collabSearchStatus = manager.querySelector('#collab-search-status');
  const collabParty = manager.querySelector('#collab-party');
  const collabPartyList = manager.querySelector('#collab-party-list');
  const collabPartyPages = manager.querySelector('#collab-party-pages');
  const collabPartyPrev = manager.querySelector('#collab-party-previous');
  const collabPartyNext = manager.querySelector('#collab-party-next');
  let collabPlanVersion = 0;
  let collabPartyPage = 0;
  const collabAdd = manager.querySelector('[data-add-type="collab-chat"]');
  const collabTextColor = manager.querySelector('#collab-text-color');
  const collabTextOutlineColor = manager.querySelector('#collab-text-outline-color');
  const collabRange = key => manager.querySelector('#collab-' + key);
  const collabLayouts = manager.querySelectorAll('#collab-display [data-layout]');
  const collabPlacement = manager.querySelector('#collab-label-placement');
  const collabLifetime = manager.querySelector('#collab-lifetime');
  const collabBadges = manager.querySelector('#collab-show-badges');
  const collabGlow = manager.querySelector('#collab-glow');
  let collabRoster = null;

  function collabSearchNote(text, error = false) {
    collabSearchStatus.textContent = text;
    collabSearchStatus.dataset.error = String(error);
  }

  function resetCollabSearch() {
    collabClear.hidden = !collabQuery.value;
    ++collabSearchVersion;
    collabMatches = [];
    collabSubmit.disabled = false;
    collabSearchNote('');
    renderCollabResults();
  }

  function showCollabSearch(open) {
    collabSearch.hidden = !open;
    collabSearchToggle.setAttribute('aria-expanded', String(open));
    collabSearchToggle.textContent = open ? '검색 닫기' : '＋ 채널 추가';
    if (open) collabQuery.focus();
    else {
      collabQuery.value = '';
      resetCollabSearch();
    }
  }

  collabQuery.addEventListener('input', resetCollabSearch);
  collabClear.addEventListener('click', () => {
    collabQuery.value = '';
    resetCollabSearch();
    collabQuery.focus();
  });
  collabSearchToggle.addEventListener('click', () => showCollabSearch(collabSearch.hidden));
  collabSearch.addEventListener('keydown', event => {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    showCollabSearch(false);
    collabSearchToggle.focus();
  });
  for (const [control, offset] of [[collabPartyPrev,-1],[collabPartyNext,1]]) {
    control.addEventListener('click', () => {
      collabPartyPage += offset;
      void refreshCollabPlan().then(() => {
        if (control.disabled) (offset > 0 ? collabPartyPrev : collabPartyNext).focus();
      });
    });
  }

  let collabNoteTimer = 0;
  function collabNote(text, error = false) {
    clearTimeout(collabNoteTimer);
    collabNoteTimer = 0;
    delete collabStatus.dataset.retry;
    collabStatus.textContent = text;
    collabStatus.dataset.error = String(error);
    collabStatus.hidden = !text || editing !== collabID;
    if (text && !error) collabNoteTimer = setTimeout(() => collabNote(''), 3000);
  }

  async function collabRequest(path, method = 'GET', data) {
    const response = await apiFetch(path, {
      method, body: data === undefined ? undefined : JSON.stringify(data), skipSessionCheck:true,
    });
    const result = await response.json();
    if (!response.ok) throw new Error(result.message || result.error || '요청을 완료하지 못했어요.');
    return result;
  }

  const collabPalette = ['#60edbf', '#cca6ff', '#7ccaff', '#ffc189'];
  function collabColorControl(channel, slot) {
    const { id, name } = channel;
    const value = collabSettings?.colors?.[id];
    const group = document.createElement('span');
    group.className = 'collab-color';
    const picker = document.createElement('input');
    picker.type = 'color';
    picker.value = value || collabPalette[slot % collabPalette.length] || '#7d8795';
    picker.disabled = !collabSettings || busy;
    picker.dataset.colorId = id;
    picker.title = (name || id) + ' 채널 색상' + (value ? ' 변경' : ' · 기본색');
    picker.setAttribute('aria-label', picker.title);
    const focusPicker = () => Array.from(collabChatEntry.querySelectorAll('input[data-color-id]'))
      .find(input => input.dataset.colorId === id);
    function saveColor(nextColor) {
      void mutateCollab(current => {
        const colors = { ...current.colors };
        if (nextColor) colors[id] = nextColor;
        else delete colors[id];
        return { ...current, colors };
      }, '', focusPicker);
    }
    picker.addEventListener('input', () => {
      if (collabSettings) sendCollabPreview({...collabSettings, colors:{...collabSettings.colors, [id]:picker.value}});
    });
    picker.addEventListener('change', () => saveColor(picker.value));
    group.append(picker);
    if (value) {
      const reset = button('↶', () => saveColor(null));
      reset.className = 'collab-color-reset';
      reset.disabled = picker.disabled;
      reset.title = (name || id) + ' 기본 채널 색으로 되돌리기';
      reset.setAttribute('aria-label', reset.title);
      group.append(reset);
    }
    return group;
  }

  function collabChannelRow(channel, action, label, kind = '', slot) {
    const row = document.createElement('li');
    const initials = document.createElement('span');
    initials.className = 'collab-avatar';
    initials.setAttribute('aria-hidden', 'true');
    initials.textContent = Array.from(channel.name || '?')[0];
    let image = initials;
    try {
      const source = new URL(channel.avatar);
      if (source.protocol === 'https:' && !source.username && !source.password && !source.port &&
          (source.hostname.endsWith('.pstatic.net') || source.hostname.endsWith('.naver.net'))) {
        image = document.createElement('img');
        image.className = 'collab-avatar';
        image.alt = '';
        image.referrerPolicy = 'no-referrer';
        image.loading = 'lazy';
        image.decoding = 'async';
        image.addEventListener('error', () => image.replaceWith(initials), { once: true });
        image.src = source.href;
      }
    } catch (_) {}
    const meta = document.createElement('span');
    meta.className = 'collab-channel-meta';
    const title = document.createElement('strong');
    title.textContent = channel.name || channel.id;
    meta.append(title);
    const detail = document.createElement('small');
    if (kind) {
      detail.textContent = kind;
      if (kind.endsWith('· 대기')) row.className = 'collab-waiting';
    } else if (Number.isSafeInteger(channel.followers) && channel.followers >= 0) {
      detail.textContent = '팔로워 ' + channel.followers.toLocaleString('ko-KR') + '명';
    }
    if (detail.textContent) meta.append(detail);
    row.append(image, meta);
    if (kind && channel.id && slot >= 0) row.append(collabColorControl(channel, slot));
    if (!label) return row;
    const control = button(label, action ?? (() => {}));
    control.disabled = !action || busy;
    control.setAttribute('aria-label', title.textContent + ' ' + label);
    row.append(control);
    return row;
  }

  function setPartyExcluded(id, excluded) {
    const party = collabRoster.partyKey;
    mutateCollab(current => {
      const ids = new Set(current.exclusion?.party === party ? current.exclusion.ids : []);
      if (excluded) ids.add(id);
      else ids.delete(id);
      return { ...current, exclusion: ids.size ? {party, ids:[...ids]} : null };
    }, '');
  }

  async function refreshCollabPlan() {
    if (!collabSettings) return;
    const version = ++collabPlanVersion;
    const { manual, auto, exclusion } = collabSettings;
    try {
      const plan = await collabRequest('/collab-chat/roster?page=' + collabPartyPage, 'POST', {manual, auto, exclusion});
      if (version !== collabPlanVersion) return;
      if (JSON.stringify(plan) !== JSON.stringify(collabRoster)) {
        collabRoster = plan;
        renderCollabSample(collabSettings);
        renderCollabChannels();
      }
      collabPartyPage = plan.page;
      if (collabStatus.dataset.retry === 'true') collabNote('');
    } catch {
      if (version === collabPlanVersion) {
        collabNote('채널 목록을 다시 불러오는 중이에요.', true);
        collabStatus.dataset.retry = 'true';
      }
    }
  }

  function renderCollabChannels() {
    const plan = collabRoster;
    const saved = [], party = [], excluded = [];
    const own = plan?.rows[0]?.kind === 'own';
    const focusedId = document.activeElement?.dataset.colorId;
    if (!own) saved.push(collabChannelRow({id:'',name:'내 채널'}, null, '',
      plan ? '치지직 계정을 연결해 주세요.' : '내 채널 확인 중'));
    for (const row of plan?.rows || []) {
      const {id, kind, slot} = row;
      const wait = slot < 0 ? ' · 대기' : '';
      if (kind === 'own') saved.push(collabChannelRow(row, null, '', '내 채널 · 고정', slot));
      if (kind === 'manual') {
        saved.push(collabChannelRow(row, () => mutateCollab(current => ({
          ...current, manual: current.manual.filter(item => item.id !== id)
        }), ''), row.inParty ? '자동으로 전환' : '빼기', '직접 추가' + wait, slot));
      }
      if (kind === 'party') party.push(collabChannelRow(row, () => setPartyExcluded(id,true), '제외하기', '자동 추가' + wait, slot));
      if (kind === 'excluded') excluded.push(collabChannelRow(row, () => setPartyExcluded(id,false), '복원', '제외됨', slot));
    }
    collabRange('active-count').textContent = own ? '수신 대상 ' + plan.active + ' / ' + plan.limit : plan ? '계정 연결 필요' : '채널 확인 중';
    collabRange('wait-count').hidden = !plan?.waiting;
    collabRange('wait-count').textContent = '대기 ' + (plan?.waiting || 0);
    collabSaved.replaceChildren(...saved);
    collabParty.hidden = !collabSettings?.auto;
    collabRange('party-count').textContent = plan?.partyCount ? plan.partyCount + '개' : '';
    collabRange('party-note').textContent = party.length ? '' : !plan ? '파티 채널 확인 중' :
      !plan.partyKnown ? '파티 채널 정보를 아직 확인하지 못했어요.' : excluded.length ? '모든 자동 추가 채널을 제외했어요.' : '추가할 파티 채널이 없어요.';
    collabPartyList.replaceChildren(...party);
    collabRange('excluded').hidden = !excluded.length;
    collabRange('excluded-list').replaceChildren(...excluded);
    collabPartyPages.hidden = !plan || plan.pages <= 1;
    if (plan) {
      collabRange('party-page').textContent = (plan.page + 1) + ' / ' + plan.pages;
      collabPartyPrev.disabled = plan.page === 0;
      collabPartyNext.disabled = plan.page === plan.pages - 1;
    }
    if (focusedId) Array.from(collabChatEntry.querySelectorAll('input[data-color-id]')).find(input => input.dataset.colorId === focusedId)?.focus();
    renderCollabResults();
  }

  function renderCollabResults() {
    const manual = collabSettings?.manual ?? [];
    const ownId = collabRoster?.rows.find(row => row.kind === 'own')?.id;
    const collabLiveLimit = collabRoster?.limit;
    collabResults.hidden = !collabMatches.length;
    manager.querySelector('#collab-results-label').hidden = collabResults.hidden;
    collabResults.replaceChildren(...collabMatches.map(channel => {
      const already = manual.some(item => item.id === channel.id);
      const own = channel.id === ownId;
      const add = already || own || !collabRoster ? null : () => {
        void mutateCollab(current => {
          if (current.manual.some(item => item.id === channel.id)) return null;
          const guests = current.manual.filter(item => item.id !== ownId);
          if (guests.length >= collabLiveLimit - 1) {
            throw new Error(`내 채널을 포함해 최대 ${collabLiveLimit}개예요. 다른 채널을 빼면 추가할 수 있어요.`);
          }
          const ids = current.exclusion?.ids.filter(id => id !== channel.id);
          return { ...current, manual: [...guests, channel],
            exclusion: ids?.length ? {...current.exclusion, ids} : null };
        }, '채널을 추가했어요.', collabQuery, collabSearchNote);
      };
      const row = collabChannelRow(channel, add, own ? '내 채널' : already ? '추가됨' : collabRoster?.liveParty[channel.id] ? '직접 추가로 유지' : '＋ 추가');
      if (add && collabRoster.displaced && !collabRoster.liveParty[channel.id]) {
        const hint = document.createElement('small');
        hint.className = 'collab-warn';
        hint.textContent = '추가 시 ' + collabRoster.displaced + ' 채널이 대기로 이동해요.';
        row.querySelector('.collab-channel-meta').append(hint);
      }
      return row;
    }));
  }

  for (const control of collabLayouts) {
    control.addEventListener('click', () => mutateCollab(current => ({
      ...current, layout: control.dataset.layout
    }), '', control));
  }

  function collabDirty() {
    return editing === collabID && (
      editor.elements.name.value.trim() !== collabName ||
      (!editor.elements.excludeFromCapture.disabled && editor.elements.excludeFromCapture.checked !== editingLayerExclude) ||
      JSON.stringify(collabSettings) !== JSON.stringify(collabOriginal));
  }
  let collabName = '';
  function updateCollabDirty() {
    collabRange('dirty').hidden = !collabDirty();
  }
  editor.elements.name.addEventListener('input', updateCollabDirty);
  editor.elements.excludeFromCapture.addEventListener('change', updateCollabDirty);

  const collabSamples = [
    { nick:'하늘', color:'#ffcb80', bg:'transparent', message:'준비 완료!' },
    { nick:'달빛', color:'#ffffff', bg:'#000000', message:'같이 가요!' },
  ];

  function renderCollabSample(next) {
    if (!next) { collabRange('sample').firstElementChild.replaceChildren(); return; }
    const board = collabRange('sample').firstElementChild;
    const alpha = (hex, transparency) => hex + Math.round(255 * (100 - transparency) / 100).toString(16).padStart(2,'0');
    board.dataset.layoutMode = next.layout;
    board.style.backgroundColor = alpha('#0d1013', next.whole);
    board.style.fontSize = 14 * next.scale / 100 + 'px';
    board.style.setProperty('--sample-box', (100 - next.box) + '%');
    board.style.setProperty('--sample-ink', (100 - next.textOpacity) + '%');
    const rows = collabSamples.map(({nick, color, bg, message}, index) => {
      const pane = document.createElement('div');
      const channel = collabRoster?.rows.find(row => row.slot === index);
      const custom = next.colors?.[channel?.id];
      const tint = custom || collabPalette[index];
      const title = index ? '파티원' : '내 채널';
      const pinned = next.layout === 'B' && index === 0;
      const separate = pinned || next.layout === 'C';
      pane.style.setProperty('--sample-tint', tint);
      if (separate) {
        const heading = document.createElement('div');
        heading.className = 'sample-heading';
        heading.textContent = title;
        if (pinned) {
          const pin = document.createElement('small');
          pin.textContent = '상단 고정';
          heading.append(pin);
        }
        pane.append(heading);
      }
      const line = document.createElement('div');
      line.className = 'sample-row';
      line.style.setProperty('--sample-mix', custom ? '78%' : '28%');
      line.style.borderLeftColor = alpha(tint,next.outlineOpacity);
      if (next.glow && !index) line.style.boxShadow = 'inset 0 0 0 2px ' + alpha(tint,next.glowOpacity);
      if (!separate && next.labelPlacement !== 'hidden') {
        const name = document.createElement('strong');
        name.textContent = title;
        name.style.color = alpha(tint, next.textOpacity);
        if (next.labelPlacement === 'above') name.style.display = 'block';
        line.append(name);
      }
      if(next.showBadges!==false && !index){
        const icon=document.createElement('img');icon.src='https://ssl.pstatic.net/static/nng/glive/icon/streamer.png';
        icon.alt='스트리머';icon.referrerPolicy='no-referrer';icon.className='sample-badge';
        line.append(icon);
      }
      const who = document.createElement('span');
      who.className = 'sample-who';
      who.textContent = nick;
      who.style.setProperty('--sample-nick', color);
      who.style.setProperty('--sample-chip', bg);
      const text = document.createElement('span');
      text.textContent = message;
      text.style.color = alpha(next.textColor,next.textOpacity);
      text.style.webkitTextStroke = next.textOutlineWidth + 'px ' + alpha(next.textOutlineColor,next.textOutlineOpacity);
      text.style.textShadow = '0 0 2px ' + alpha('#000000',20 + next.textShadowOpacity * .8);
      line.append(who, text);
      pane.append(line);
      return pane;
    });
    board.replaceChildren(...rows);
    collabRange('invisible').hidden = next.textOpacity !== 100;
    collabRange('glowOpacity').parentElement.hidden = !next.glow;
    collabRange('glow-hint').hidden = !next.glow;
    collabRange('textOutlineOpacity').parentElement.hidden = !next.textOutlineWidth;
    collabTextOutlineColor.parentElement.hidden = !next.textOutlineWidth;
    collabPlacement.parentElement.hidden = next.layout === 'C';
  }
  collabRange('invisible').querySelector('button').addEventListener('click', () =>
    mutateCollab(current => ({...current, textOpacity:0}), '', collabRange('textOpacity')));

  function renderCollabQuick() {
    updateCollabDirty();
    renderCollabSample(collabSettings);
    const layout = collabSettings?.layout || 'A';
    for (const control of collabLayouts) {
      control.disabled = !collabSettings || busy;
      control.setAttribute('aria-pressed', String(layout === control.dataset.layout));
    }
    manager.querySelector('#collab-layout-hint').textContent = {
      A: '모든 채널의 채팅을 시간순으로 모아 봐요.',
      B: '내 채널은 위에 고정하고 상대 채팅은 아래에 모아요.',
      C: '채널별로 나눠 봐요. 채널 이름을 누르면 확대돼요.'
    }[layout];
    collabAuto.checked = !!collabSettings?.auto;
    collabAuto.disabled = !collabSettings || busy;
    for (const input of [collabPlacement, collabLifetime, collabBadges, collabGlow, collabTextColor, collabTextOutlineColor]) {
      if (input) input.disabled = !collabSettings || busy;
    }
    if (collabTextColor && collabSettings && document.activeElement !== collabTextColor) {
      collabTextColor.value = /^#[a-f0-9]{6}$/i.test(collabSettings.textColor) ? collabSettings.textColor : '#edf2f4';
    }
    if (collabTextOutlineColor && collabSettings && document.activeElement !== collabTextOutlineColor) {
      collabTextOutlineColor.value = /^#[a-f0-9]{6}$/i.test(collabSettings.textOutlineColor) ? collabSettings.textOutlineColor : '#05080a';
    }
    collabPlacement.disabled ||= layout === 'C';
    collabPlacement.value = collabSettings?.labelPlacement ?? 'inline';
    const lifetime = String(collabSettings?.lifetime ?? 0);
    collabLifetime.querySelector('[data-custom]')?.remove();
    if (!Array.from(collabLifetime.options).some(option => option.value === lifetime)) {
      const option = new Option(lifetime + '초', lifetime);
      option.dataset.custom = '';
      collabLifetime.add(option);
    }
    collabLifetime.value = lifetime;
    collabBadges.checked = collabSettings?.showBadges !== false;
    collabGlow.checked = collabSettings?.glow === true;
    for (const key of ['scale', 'textOutlineWidth', 'box', 'whole', 'textOpacity', 'textOutlineOpacity', 'textShadowOpacity', 'outlineOpacity', 'glowOpacity']) {
      const input = collabRange(key);
      if (!input) continue;
      input.disabled = !collabSettings || busy;
      if (!collabSettings || document.activeElement === input) continue;
      const def = key === 'scale' ? 100 : key === 'textOutlineWidth' ? 2 : 0;
      const unit = key === 'textOutlineWidth' ? 'px' : '%';
      input.value = collabSettings[key] ?? def;
      collabRange(key + '-value').textContent = input.value + unit;
    }
  }

  async function loadCollabQuick() {
    if (collabLoading || busy || !dialog.open || editing !== collabID) return;
    collabLoading = true;
    const version = collabReadVersion;
    try {
      if (!collabOriginal) {
        const settings = await collabRequest('/collab-chat/settings');
        if (version !== collabReadVersion) return;
        collabOriginal = collabSettings = settings;
        renderCollabQuick();
        renderCollabChannels();
      }
      await refreshCollabPlan();
    } catch (_) {
      if (version === collabReadVersion) {
        collabNote('채널 설정을 다시 불러오는 중이에요.', true);
        collabStatus.dataset.retry = 'true';
      }
    } finally { if (version === collabReadVersion) collabLoading = false; }
  }

  let collabPreviewQueue = Promise.resolve();
  let collabPreviewTimer = 0;
  let collabPreviewActive = false;
  function sendCollabPreview(next, renderSample = true) {
    if (!next || editing !== collabID) return;
    clearTimeout(collabPreviewTimer);
    collabPreviewActive = true;
    if (renderSample) renderCollabSample(next);
    const {manual, auto, exclusion, enabled, ...payload} = next;
    collabPreviewTimer = setTimeout(() => {
      collabPreviewTimer = 0;
      if (editing !== collabID) return;
      collabPreviewQueue = collabPreviewQueue.then(() => collabRequest('/collab-chat/preview', 'PUT', payload))
        .catch(() => { if (collabPreviewActive) collabNote('미리보기를 적용하지 못했어요.', true); });
    }, 60);
  }
  function clearCollabPreview() {
    clearTimeout(collabPreviewTimer);
    collabPreviewTimer = 0;
    if (!collabPreviewActive) return;
    collabPreviewActive = false;
    collabPreviewQueue = collabPreviewQueue.then(() => collabRequest('/collab-chat/preview', 'DELETE')).catch(() => {});
  }

  function resetCollabDraft() {
    clearCollabPreview();
    ++collabReadVersion;
    ++collabPlanVersion;
    collabLoading = false;
    collabOriginal = collabSettings = collabRoster = null;
    collabPartyPage = 0;
    showCollabSearch(false);
    collabNote('');
  }

  function mutateCollab(updateSettings, message, restoreFocus = null, note = collabNote) {
    if (busy || !collabSettings) return;
    try {
      const next = updateSettings(collabSettings);
      if (!next) return;
      const rosterChanged = next.auto !== collabSettings.auto || next.manual !== collabSettings.manual ||
        next.exclusion !== collabSettings.exclusion;
      const colorsChanged = next.colors !== collabSettings.colors;
      collabSettings = next;
      renderCollabQuick();
      if (rosterChanged) {
        collabParty.hidden = !next.auto;
        void refreshCollabPlan();
      } else {
        if (colorsChanged) renderCollabChannels();
        sendCollabPreview(next, false);
      }
      note(message);
      const target = typeof restoreFocus === 'function' ? restoreFocus() : restoreFocus;
      target?.focus();
    } catch (error) { note(error.message, true); }
  }

  async function saveCollabDraft() {
    if (!collabOriginal) return false;
    const changed = Object.keys(collabSettings).filter(key =>
      JSON.stringify(collabSettings[key]) !== JSON.stringify(collabOriginal[key]));
    if (!changed.length) return false;
    const current = await collabRequest('/collab-chat/settings');
    for (const key of changed) {
      if (JSON.stringify(current[key]) !== JSON.stringify(collabOriginal[key])
          && JSON.stringify(current[key]) !== JSON.stringify(collabSettings[key])) {
        throw new Error('다른 창에서 같은 설정을 바꿨어요. 취소하고 다시 열어 주세요.');
      }
      current[key] = collabSettings[key];
    }
    clearTimeout(collabPreviewTimer);
    collabPreviewTimer = 0;
    await collabPreviewQueue;
    collabOriginal = collabSettings = await collabRequest('/collab-chat/settings', 'PUT', current);
    collabPreviewActive = false;
    updateCollabDirty();
    return true;
  }

  for (const [input, field, read] of [
    [collabPlacement, 'labelPlacement', input => input.value],
    [collabLifetime, 'lifetime', input => Number(input.value)],
    [collabBadges, 'showBadges', input => input.checked],
    [collabGlow, 'glow', input => input.checked],
    [collabTextColor, 'textColor', input => input.value.toLowerCase()],
    [collabTextOutlineColor, 'textOutlineColor', input => input.value.toLowerCase()],
  ]) {
    if (!input) continue;
    input.addEventListener('change', () => {
      const value = read(input);
      void mutateCollab(current => ({ ...current, [field]:value }), '', input);
    });
  }
  for (const [input, field] of [[collabTextColor, 'textColor'], [collabTextOutlineColor, 'textOutlineColor']]) {
    input?.addEventListener('input', () => {
      if (collabSettings && /^#[a-f0-9]{6}$/i.test(input.value)) {
        sendCollabPreview({ ...collabSettings, [field]: input.value.toLowerCase() });
      }
    });
  }
  collabAuto.addEventListener('change', () => {
    const auto = collabAuto.checked;
    void mutateCollab(current => ({ ...current, auto, exclusion:null }), '', collabAuto);
  });
  for (const key of ['scale', 'textOutlineWidth', 'box', 'whole', 'textOpacity', 'textOutlineOpacity', 'textShadowOpacity', 'outlineOpacity', 'glowOpacity']) {
    const input = collabRange(key);
    if (!input) continue;
    const unit = key === 'textOutlineWidth' ? 'px' : '%';
    input.addEventListener('input', () => {
      collabRange(key + '-value').textContent = input.value + unit;
      if (collabSettings) sendCollabPreview({ ...collabSettings, [key]: Number(input.value) });
    });
    input.addEventListener('change', () => {
      const value = Number(input.value);
      void mutateCollab(current => ({ ...current, [key]:value }), '', input);
    });
  }
  async function searchCollabChannel() {
    const query = collabQuery.value.trim();
    if (!query || collabSearch.hidden) return;
    const version = ++collabSearchVersion;
    collabSubmit.disabled = true;
    collabMatches = [];
    renderCollabResults();
    collabSearchNote('채널을 찾고 있어요.');
    try {
      const result = await collabRequest('/collab-chat/search?' + new URLSearchParams({q:query}));
      if (version !== collabSearchVersion) return;
      collabMatches = Array.isArray(result.channels) ? result.channels.slice(0,12) : [];
      collabSearchNote(collabMatches.length ? '' : '채널을 찾지 못했어요. 치지직 링크나 채널 ID를 입력해 보세요.');
    } catch (error) {
      if (version === collabSearchVersion) collabSearchNote(error.message || '채널을 찾지 못했어요.', true);
    } finally {
      if (version === collabSearchVersion) {
        collabSubmit.disabled = false;
        renderCollabResults();
      }
    }
  }
  collabSubmit.addEventListener('click', searchCollabChannel);
  collabQuery.addEventListener('keydown', event => {
    if (event.key !== 'Enter' || event.isComposing) return;
    event.preventDefault();
    void searchCollabChannel();
  });
  collabWindow.addEventListener('click', async () => {
    collabWindow.disabled = true;
    try {
      const result = await collabRequest('/collab-chat-webview?view=window', 'POST');
      collabNote(result.message || '합방 채팅을 새 창으로 열었어요.');
    } catch (error) {
      collabNote(error.message || '새 창을 열지 못했어요.', true);
    } finally { collabWindow.disabled = false; }
  });
  const reloadBtn = manager.querySelector('#overlay-reload');
  const addMenu = manager.querySelector('#overlay-add-menu');
  const addChzzkBtn = addMenu?.querySelector('[data-add-type="chzzk"]');
  const addChzzkPill = addMenu?.querySelector('#add-chzzk-pill');
  const addAdHudBtn = addMenu?.querySelector('[data-add-type="ad-hud"]');
  const addAdHudPill = addMenu?.querySelector('#add-ad-hud-pill');
  const addBrowserBtn = addMenu?.querySelector('[data-add-type="browser"]');
  const layerCaptureHelp = manager.querySelector('#layer-capture-help');
  const urlField = manager.querySelector('#url-field');
  const nonAdHudFields = Array.from(manager.querySelectorAll('.non-ad-hud-field'));
  const adHudFields = manager.querySelector('#ad-hud-fields');
  const hudPosButtons = Array.from(manager.querySelectorAll('[data-hud-pos]'));
  const hudDurationInput = manager.querySelector('#hud-duration');
  const hudDurationValue = manager.querySelector('#hud-duration-value');
  const hudBgOpacityInput = manager.querySelector('#hud-bg-opacity');
  const hudBgOpacityValue = manager.querySelector('#hud-bg-opacity-value');
  const hudCrispInput = manager.querySelector('#hud-crisp-accent');
  const hudWarn10mInput = manager.querySelector('#hud-alert-warn10m');
  const hudUrgent10sInput = manager.querySelector('#hud-alert-urgent10s');
  const hudPostponedInput = manager.querySelector('#hud-alert-postponed');
  const hudPlayingInput = manager.querySelector('#hud-alert-playing');
  const hudAutoDelayInput = manager.querySelector('#hud-auto-delay-first');
  const hudPreviewButtons = Array.from(manager.querySelectorAll('[data-hud-preview]'));
  let selectedHudPos = 'top-center';
  let editorTrigger = null;
  const modeTabs = Array.from(document.querySelectorAll('.mode-tabs [data-mode]'));
  let layers = [];
  let layersRevision = '';
  let overlayReadID = 0;
  let overlayPollBusy = false;
  let globalMode = 0;
  let modeSaveGeneration = 0;
  let running = {};
  let captureApplied = {};
  let hudPositionChanged = false;
  let globalCaptureExclude = true;
  let captureExcludeSupported = true;
  let editing = null;
  let pendingNewId = null;
  let editingLayerExclude = true;
  let selected = null;
  let busy = false;
  let previewInFlight = null;
  let previewPending = null;
  let previewRollback = null;
  let previewThrottleTimer = null;
  let previewSession = null;
  let draggedId = null;

  function announce(message, error = false) {
    status.textContent = message;
    status.dataset.error = String(error);
  }

  async function request(path = '', method = 'GET', data) {
    const response = await apiFetch('/overlay-layers' + path, {
      method, body: data === undefined ? undefined : JSON.stringify(data),
    });
    const result = await response.json();
    if (method === 'PUT' && response.status === 409) await refresh();
    if (!response.ok) throw new Error(result.message || result.error || '요청이 실패했습니다.');
    return result;
  }

  function button(label, action) {
    const element = document.createElement('button');
    element.type = 'button';
    element.textContent = label;
    element.addEventListener('click', action);
    return element;
  }

  function render() {
    closeSourceModeMenu();
    if (!layers.some(layer => layer.id === selected)) selected = layers[0]?.id ?? null;
    list.replaceChildren(...layers.map(layer => {
      const row = document.createElement('div');
      row.className = 'source-row';
      row.dataset.selected = String(layer.id === selected);
      const isVisible = Boolean(running[layer.id]);
      row.dataset.visible = String(isVisible);
      row.draggable = true;
      row.addEventListener('dragstart', event => {
        if (busy || event.target.closest('.row-meta button')) { event.preventDefault(); return; }
        draggedId = layer.id;
        event.dataTransfer.effectAllowed = 'move';
        event.dataTransfer.setData('text/plain', layer.id);
        row.classList.add('dragging');
      });
      row.addEventListener('dragover', event => {
        if (!draggedId || draggedId === layer.id) return;
        event.preventDefault();
        event.dataTransfer.dropEffect = 'move';
        list.querySelectorAll('.drop-before, .drop-after').forEach(item => item.classList.remove('drop-before', 'drop-after'));
        row.classList.add(event.clientY < row.getBoundingClientRect().top + row.offsetHeight / 2 ? 'drop-before' : 'drop-after');
      });
      row.addEventListener('drop', event => {
        if (!draggedId || draggedId === layer.id) return;
        event.preventDefault();
        const source = draggedId;
        const after = row.classList.contains('drop-after');
        clearDrag();
        perform(async () => {
          const next = [...layers];
          const index = next.findIndex(item => item.id === source);
          const target = next.findIndex(item => item.id === layer.id);
          if (index < 0 || target < 0) return;
          const [moved] = next.splice(index, 1);
          const destination = next.findIndex(item => item.id === layer.id) + (after ? 1 : 0);
          next.splice(destination, 0, moved);
          selected = source;
          await save(next);
        });
      });
      row.addEventListener('dragend', clearDrag);
      const typeKey = layer.id === collabID ? 'collab-chat' : layer.id === 'chzzk' ? 'chzzk' : (layer.id === 'ad-hud' ? 'ad-hud' : 'browser');
      const typeBadge = document.createElement('span');
      typeBadge.className = 'source-type-badge';
      typeBadge.dataset.type = typeKey;
      typeBadge.setAttribute('aria-hidden', 'true');
      typeBadge.innerHTML = typeKey === 'collab-chat' ? '<svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor"><path d="M3 3h14v11H7l-4 4V3zm16 5h3v14l-5-4H9v-2h10z"/></svg>' : typeKey === 'chzzk'
        ? '<svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor"><path d="M20 2H4c-1.1 0-2 .9-2 2v18l4-4h14c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2Z"/></svg>'
        : typeKey === 'ad-hud'
          ? '<svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor"><path d="M12 22c1.1 0 2-.9 2-2h-4c0 1.1.9 2 2 2Zm6-6v-5c0-3.07-1.64-5.64-4.5-6.32V4c0-.83-.67-1.5-1.5-1.5s-1.5.67-1.5 1.5v.68C7.63 5.36 6 7.92 6 11v5l-2 2v1h16v-1l-2-2Z"/></svg>'
          : '<svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor"><path d="M12 2a10 10 0 1 0 10 10A10 10 0 0 0 12 2Zm-1 17.9A8 8 0 0 1 4.1 13H9v2c0 1.1.9 2 2 2v2.9Zm6.9-2.5A2 2 0 0 0 16 16h-1v-3a1 1 0 0 0-1-1H8v-2h2a1 1 0 0 0 1-1V7h2a2 2 0 0 0 2-2v-.4A8 8 0 0 1 17.9 17.4Z"/></svg>';

      const name = button(layer.name, () => select(layer.id));
      name.className = 'source-name';
      name.setAttribute('aria-pressed', String(layer.id === selected));
      name.addEventListener('dblclick', () => openEditor(name, layer));
      name.title = layer.id === collabID ? '합방 채팅 채널 관리' : layer.id === 'chzzk' ? '기본 치지직 채팅' : layer.id === 'ad-hud' ? '중간 광고 알림 (HUD)' : '브라우저 소스';

      const mainWrap = document.createElement('div');
      mainWrap.className = 'source-main';
      mainWrap.append(typeBadge, name);

      const toggle = button('', () => perform(async () => {
        const visible = Boolean(running[layer.id]);
        await request('/action', 'POST', { id: layer.id, action: visible ? 'hide' : 'show' });
        await refreshUntilChanged(layer.id, !visible);
      }));
      toggle.className = 'visibility';
      toggle.setAttribute('aria-pressed', String(isVisible));
      toggle.setAttribute('aria-label', layer.name + (isVisible ? ' 숨기기' : ' 표시'));
      toggle.title = isVisible ? '화면 표시 중 (클릭해 숨기기)' : '숨김 상태 (클릭해 표시)';
      toggle.innerHTML = isVisible
        ? '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 5c-7 0-10 7-10 7s3 7 10 7 10-7 10-7-3-7-10-7Zm0 11.5A4.5 4.5 0 1 1 12 7.5a4.5 4.5 0 0 1 0 9Zm0-7a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5Z"/></svg>'
        : '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19m-6.72-1.07a3 3 0 1 1-4.24-4.24"/><line x1="2" y1="2" x2="22" y2="22"/></svg>';

      row.append(mainWrap);
      const meta = document.createElement('span');
      meta.className = 'row-meta';
      const modeButton = button('', () => openSourceModeMenu(modeButton));
      modeButton.className = 'source-mode';
      modeButton.dataset.sourceId = layer.id;
      modeButton.setAttribute('aria-haspopup', 'menu');
      modeButton.setAttribute('aria-controls', 'source-mode-menu');
      modeButton.setAttribute('aria-expanded', 'false');
      modeButton.addEventListener('keydown', event => {
        if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
        event.preventDefault();
        openSourceModeMenu(modeButton, event.key === 'ArrowUp');
      });
      meta.append(modeButton);
      const preset = layer.id === 'chzzk' ? '내 채널' : layer.id === 'ad-hud' ? '광고 HUD' : '';
      if (preset) typeBadge.title = preset;
      const isLayerExcluded = layer.excludeFromCapture ?? true;
      const effectiveExcluded = globalCaptureExclude || isLayerExcluded;
      if (captureExcludeSupported) {
        const capBtn = button('', () => {
          if (globalCaptureExclude) return;
          perform(async () => {
            await request('/action', 'POST', { id: layer.id, action: 'layerCapture', excludeFromCapture: !isLayerExcluded });
            await refresh();
          });
        });
        capBtn.className = 'capture-toggle';
        capBtn.setAttribute('aria-pressed', String(effectiveExcluded));
        capBtn.disabled = globalCaptureExclude;
        capBtn.title = globalCaptureExclude
          ? '전체 숨김 설정 · 상단에서 개별 설정으로 전환하세요.'
          : (effectiveExcluded ? '캡처 제외 설정 (클릭해 해제)' : '캡처 제외 해제 (클릭해 설정)');
        capBtn.setAttribute('aria-label', layer.name + ' ' + capBtn.title);
        capBtn.innerHTML = effectiveExcluded
          ? '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M10.66 6H14a2 2 0 0 1 2 2v2.5l5.248-3.062A.5.5 0 0 1 22 7.87v8.196"/><path d="M16 16a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h2"/><line x1="2" y1="2" x2="22" y2="22"/></svg>'
          : '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5"/><rect x="2" y="6" width="14" height="12" rx="2"/></svg>';
        meta.append(capBtn);
      }
      const edit = button('', () => {
        if (busy) return;
        select(layer.id);
        openEditor(edit, layer);
      });
      edit.className = 'source-edit';
      edit.title = '수정';
      edit.setAttribute('aria-label', layer.name + ' 수정');
      edit.setAttribute('aria-haspopup', 'dialog');
      edit.setAttribute('aria-controls', 'overlay-editor');
      edit.innerHTML = '<svg aria-hidden="true" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24"><path d="M4 20l4-1L20 7l-3-3L5 16z M14 7l3 3"/></svg>';
      meta.append(toggle, edit);

      const state = document.createElement('div');
      state.className = 'source-state';
      const screenState = document.createElement('span');
      screenState.textContent = isVisible ? '화면 표시' : '창 숨김';
      const captureState = document.createElement('span');
      const applied = captureApplied[layer.id];
      captureState.textContent = !captureExcludeSupported ? '캡처 제외 미지원'
        : !isVisible ? (effectiveExcluded ? '캡처 제외 설정' : '캡처 허용 설정')
        : applied == null ? '캡처 확인 불가'
        : applied !== effectiveExcluded ? (effectiveExcluded ? '캡처 제외 실패' : '제외 해제 실패')
        : applied ? '캡처 제외' : '캡처 제외 해제';
      if (captureExcludeSupported && isVisible && applied !== effectiveExcluded) {
        captureState.setAttribute('role', 'alert');
        captureState.title = layer.name + ' · ' + captureState.textContent + ' · 화면 표시 스위치로 이 창을 끌 수 있습니다.';
      }
      const modeScope = document.createElement('span');
      modeScope.className = 'source-mode-scope';
      state.append(screenState, captureState, modeScope);
      row.append(meta, state);
      updateSourceModeButton(modeButton, layer);
      return row;
    }));
    syncSelection();
  }

  function clearDrag() {
    draggedId = null;
    list.querySelectorAll('.dragging, .drop-before, .drop-after').forEach(row => row.classList.remove('dragging', 'drop-before', 'drop-after'));
  }
  list.addEventListener('dragleave', event => {
    if (!list.contains(event.relatedTarget)) list.querySelectorAll('.drop-before, .drop-after').forEach(row => row.classList.remove('drop-before', 'drop-after'));
  });

  function select(id) {
    selected = id;
    for (const [index, row] of Array.from(list.children).entries()) {
      const active = layers[index].id === id;
      row.dataset.selected = String(active);
      row.querySelector('.source-name').setAttribute('aria-pressed', String(active));
    }
    syncSelection();
  }

  const controls = {
    donationBackgroundOpacity: document.querySelector("#donation-opacity"),
    windowOpacity: document.querySelector('#window-opacity'),
    backgroundOpacity: document.querySelector('#background-opacity'),
    chatScale: document.querySelector('#chat-scale'),
  };

  function syncSelection() {
    const index = layers.findIndex(layer => layer.id === selected);
    const layer = layers[index];
    reloadBtn.disabled = !layer || layer.id === 'ad-hud' || !running[layer.id];
    document.querySelector('#remove').disabled = !layer;
    document.querySelector('#up').disabled = index < 1;
    document.querySelector('#down').disabled = !layer || index >= layers.length - 1;
  }

  for (const input of [...Object.values(controls), document.querySelector("#background-color")]) {
    input.addEventListener('input', () => {
      if (input.type === 'range') document.querySelector('#' + input.id + '-value').textContent = input.value + '%';
      if (editing && running[editing]) {
        queuePreview({
          donationBackgroundOpacity: Number(controls.donationBackgroundOpacity.value),
          backgroundColor: editor.elements.backgroundColor.value,
          id: editing,
          windowOpacity: Number(controls.windowOpacity.value),
          backgroundOpacity: Number(controls.backgroundOpacity.value),
          chatScale: Number(controls.chatScale.value),
        });
      }
    });
  }
  function startPreview() {
    if (previewInFlight) return previewInFlight;
    const job = previewRollback || previewPending;
    if (!job) return null;
    if (previewRollback) previewRollback = null;
    else previewPending = null;
    if (job.session) job.session.sent = true;
    previewInFlight = request('/action', 'POST', { action: 'preview', ...job.values })
      .catch(error => {
        if (job.session && job.session === previewSession) {
          editorStatus.textContent = error.message;
          editorStatus.hidden = false;
        }
      }).finally(() => { previewInFlight = null; schedulePreview(); });
    return previewInFlight;
  }

  function schedulePreview() {
    if (previewInFlight || previewThrottleTimer || (!previewRollback && !previewPending)) return;
    previewThrottleTimer = setTimeout(() => { previewThrottleTimer = null; startPreview(); }, 60);
  }

  async function flushPreview() {
    // The saved settings are authoritative. No old preview or rollback may arrive after PUT.
    for (;;) {
      clearTimeout(previewThrottleTimer);
      previewThrottleTimer = null;
      const active = startPreview();
      if (!active) return;
      await active;
    }
  }

  function queuePreview(values, immediate = false) {
    if (!previewSession || busy) return;
    previewPending = { session: previewSession, values };
    if (immediate) {
      clearTimeout(previewThrottleTimer);
      previewThrottleTimer = null;
      startPreview();
    } else schedulePreview();
  }

  function restorePreview() {
    const session = previewSession;
    previewSession = null;
    if (previewPending?.session === session) previewPending = null;
    // A later edit may coalesce its own inputs, but cannot replace this restore.
    if (session?.sent && session.original) {
      const original = session.original;
      const values = original.id === 'ad-hud' ? hudAppearance(original) : original;
      previewRollback = { values };
      startPreview();
    }
  }
  document.querySelector('#remove').addEventListener('click', async () => {
    const id = selected;
    if (!id || busy) return;
    const layer = layers.find(item => item.id === id);
    const label = layer?.name || '선택한 소스';
    const confirmed = (typeof window.showConfirmModal === 'function')
      ? await window.showConfirmModal({
          title: '소스 삭제',
          message: `'${label}' 소스를 삭제하시겠습니까?`,
          confirmText: '삭제',
          cancelText: '취소',
          danger: true,
        })
      : window.confirm(`'${label}' 소스를 삭제하시겠습니까?`);
    if (!confirmed) return;
    perform(async () => {
      await save(layers.filter(layer => layer.id !== id));
      if (editing === id) closeEditor();
    });
  });
  reloadBtn.addEventListener('click', () => perform(async () => {
    await request('/action', 'POST', { id: selected, action: 'reload' });
    announce('소스 새로고침을 요청했습니다.');
  }));
  for (const [selector, offset] of [['#up', -1], ['#down', 1]]) {
    document.querySelector(selector).addEventListener('click', () => move(layers.findIndex(layer => layer.id === selected), offset));
  }

  const MODE_TITLES = {
    1: '수정 모드',
    2: '상호작용 모드',
    0: '고정 모드',
  };
  const MODE_DESCRIPTIONS = {
    1: '위치와 크기를 조절해요 · 투명',
    2: '채팅을 입력하거나 클릭해요 · 불투명',
    0: '클릭이 아래 창으로 전달돼요 · 투명',
  };
  const modeBanner = document.querySelector('#overlay-mode-banner');
  const modeTitle = document.querySelector('#overlay-mode-title');
  const modeDesc = document.querySelector('#overlay-mode-desc');
  const layoutButtons = Array.from(document.querySelectorAll('.layout-toggle [data-layout]'));

  function applySourceColumns(cols, persist = false) {
    const normalized = Number(cols) === 2 ? 2 : 1;
    list.dataset.columns = String(normalized);
    for (const btn of layoutButtons) {
      btn.setAttribute('aria-pressed', String(Number(btn.dataset.layout) === normalized));
    }
    if (persist) {
      apiFetch('/app-settings', {
        method: 'PUT',
        body: JSON.stringify({ overlay_source_columns: normalized }),
      }).catch(() => {});
    }
  }
  for (const btn of layoutButtons) {
    btn.addEventListener('click', () => applySourceColumns(btn.dataset.layout, true));
  }
  apiFetch('/app-settings').then(r => r.ok ? r.json() : null).then(data => {
    if (data && (data.overlay_source_columns === 1 || data.overlay_source_columns === 2)) {
      applySourceColumns(data.overlay_source_columns, false);
    }
  }).catch(() => {});

  const sourceModeMenu = manager.querySelector('#source-mode-menu');
  let modeMenuTrigger = null;

  function setSourceModeContent(button, mode) {
    const globalButton = modeTabs.find(tab => Number(tab.dataset.mode) === mode);
    const icon = globalButton?.querySelector('svg');
    if (!icon) return;
    const label = globalButton.textContent.trim();
    if (button.dataset.mode === String(mode) && button.textContent === label) return;
    button.dataset.mode = String(mode);
    button.replaceChildren(icon.cloneNode(true), label);
  }

  function updateSourceModeButton(trigger, layer) {
    const inherited = layer.modeOverride == null;
    const mode = layer.modeOverride ?? globalMode;
    const label = MODE_TITLES[mode];
    const scope = inherited ? '전체 모드를 따르는 중' : '이 소스에만 적용 중';
    setSourceModeContent(trigger, mode);
    trigger.dataset.inherited = String(inherited);
    trigger.title = label + ' · ' + scope;
    trigger.setAttribute('aria-label', layer.name + ': ' + trigger.title + ' · 모드 선택');
    trigger.closest('.source-row').querySelector('.source-mode-scope').textContent = inherited ? '전체 모드 따름' : '개별 모드';
  }

  function closeSourceModeMenu(restoreFocus = false) {
    const trigger = modeMenuTrigger;
    modeMenuTrigger = null;
    if (sourceModeMenu.matches(':popover-open')) sourceModeMenu.hidePopover();
    trigger?.setAttribute('aria-expanded', 'false');
    if (restoreFocus && trigger?.isConnected) trigger.focus({ preventScroll: true });
  }

  sourceModeMenu.addEventListener('beforetoggle', event => {
    if (event.newState === 'closed') {
      modeMenuTrigger?.setAttribute('aria-expanded', 'false');
      modeMenuTrigger = null;
    }
  });

  function openSourceModeMenu(trigger, focusLast = false) {
    if (busy) return;
    if (modeMenuTrigger === trigger) { closeSourceModeMenu(true); return; }
    closeSourceModeMenu();
    const layer = layers.find(item => item.id === trigger.dataset.sourceId);
    if (!layer) return;
    const selectedMode = layer.modeOverride ?? null;
    sourceModeMenu.setAttribute('aria-label', layer.name + ' 모드 선택');
    sourceModeMenu.replaceChildren(...[1, 2, 0, null].map(mode => {
      const entry = button(mode == null ? '전체 모드 따르기' : MODE_TITLES[mode], () => {
        closeSourceModeMenu(true);
        if (selectedMode === mode) return;
        perform(async () => {
          ++modeSaveGeneration;
          const result = await request('/action', 'POST', { action: 'layerMode', id: layer.id, mode, followGlobal: mode == null });
          layers = layers.map(item => {
            if (item.id !== layer.id) return item;
            const { modeOverride: previous, ...rest } = item;
            return result.modeOverride == null ? rest : { ...rest, modeOverride: result.modeOverride };
          });
          highlightMode(result.mode);
          announce('소스 모드를 저장했어요.');
        });
      });
      entry.setAttribute('role', 'menuitemradio');
      entry.setAttribute('aria-checked', String(mode === selectedMode));
      entry.tabIndex = -1;
      if (mode == null) entry.classList.add('source-mode-follow');
      else setSourceModeContent(entry, mode);
      if (layer.id === 'ad-hud' && mode === 2) {
        entry.title = '광고 알림은 상호작용 모드에서도 클릭이 통과해요.';
      }
      return entry;
    }));
    sourceModeMenu.style.left = '0';
    sourceModeMenu.style.top = '0';
    modeMenuTrigger = trigger;
    sourceModeMenu.showPopover({ source: trigger });
    trigger.setAttribute('aria-expanded', 'true');
    const menu = sourceModeMenu.getBoundingClientRect();
    const rect = trigger.getBoundingClientRect();
    const zoom = sourceModeMenu.currentCSSZoom || 1;
    const viewport = document.documentElement;
    const x = Math.max(4, Math.min(rect.right - menu.width, viewport.clientWidth - menu.width - 4));
    const candidate = rect.bottom + 4 + menu.height <= viewport.clientHeight - 4 ? rect.bottom + 4 : rect.top - menu.height - 4;
    const y = Math.max(4, Math.min(candidate, viewport.clientHeight - menu.height - 4));
    sourceModeMenu.style.left = ((x - menu.left) / zoom) + 'px';
    sourceModeMenu.style.top = ((y - menu.top) / zoom) + 'px';
    (focusLast ? sourceModeMenu.lastElementChild : sourceModeMenu.firstElementChild).focus({ preventScroll: true });
  }

  sourceModeMenu.addEventListener('keydown', event => {
    const entries = [...sourceModeMenu.children];
    const index = entries.indexOf(document.activeElement);
    switch (event.key) {
      case 'ArrowDown': entries[(index + 1) % entries.length]?.focus(); break;
      case 'ArrowUp': entries[(index - 1 + entries.length) % entries.length]?.focus(); break;
      case 'Home': entries[0]?.focus(); break;
      case 'End': entries.at(-1)?.focus(); break;
      case 'Escape': closeSourceModeMenu(true); break;
      case 'Tab': closeSourceModeMenu(true); return;
      default: return;
    }
    event.preventDefault();
  });
  window.addEventListener('resize', () => closeSourceModeMenu(true));
  manager.addEventListener('scroll', event => {
    if (event.target !== sourceModeMenu) closeSourceModeMenu();
  }, true);

  function highlightMode(mode) {
    globalMode = MODE_TITLES[mode] ? mode : 0;
    for (const trigger of list.querySelectorAll('.source-mode')) {
      const layer = layers.find(item => item.id === trigger.dataset.sourceId);
      if (layer) updateSourceModeButton(trigger, layer);
    }
    for (const tab of modeTabs) tab.setAttribute('aria-pressed', String(Number(tab.dataset.mode) === mode));
    if (modeBanner) modeBanner.dataset.activeMode = String(mode);
    if (modeTitle) modeTitle.textContent = '전체: ' + (MODE_TITLES[mode] || MODE_TITLES[1]);
    if (modeDesc) {
      modeDesc.textContent = MODE_DESCRIPTIONS[mode] || MODE_DESCRIPTIONS[1];
      modeDesc.dataset.activeMode = String(mode);
    }
  }

  function syncGlobalCaptureUI() {
    if (!globalCaptureToggle) return;
    const hideAll = captureExcludeSupported && globalCaptureExclude;
    const unverified = layers.filter(layer => running[layer.id] && captureApplied[layer.id] !== (globalCaptureExclude || (layer.excludeFromCapture ?? true)));
    globalCaptureToggle.setAttribute('aria-pressed', String(hideAll));
    globalCaptureToggle.disabled = !captureExcludeSupported;
    if (globalCaptureLabel) {
      globalCaptureLabel.textContent = !captureExcludeSupported ? '캡처 제외 미지원' : unverified.length ? '캡처 확인 필요' : (hideAll ? '전체 숨김' : '개별 설정');
    }
    if (globalCaptureIcon) {
      globalCaptureIcon.innerHTML = hideAll
        ? '<path d="M10.66 6H14a2 2 0 0 1 2 2v2.5l5.248-3.062A.5.5 0 0 1 22 7.87v8.196"/><path d="M16 16a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h2"/><line x1="2" y1="2" x2="22" y2="22"/>'
        : '<path d="m16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5"/><rect x="2" y="6" width="14" height="12" rx="2"/>';
    }
    globalCaptureToggle.title = !captureExcludeSupported
      ? 'Windows 10 2004 이상에서만 지원됩니다.'
      : unverified.length ? '캡처 설정을 확인할 수 없는 창 · ' + unverified.map(layer => layer.name).join(', ')
      : (globalCaptureExclude
        ? '화면 캡처 숨김: 전체 숨김 중 (클릭해 개별 설정으로 전환)'
        : '화면 캡처 숨김: 개별 설정 중 (클릭해 전체 숨김으로 전환)');
    globalCaptureToggle.setAttribute('aria-label', globalCaptureToggle.title);
  }

  function update(data) {
    const first = !layersRevision;
    const newLayers = Array.isArray(data.layers) && (first || data.revision !== layersRevision);
    const nextRunning = data.running ?? {};
    const runtimeChanged = Object.keys(nextRunning).length !== Object.keys(running).length
      || Object.keys(nextRunning).some(id => nextRunning[id] !== running[id]);
    const nextApplied = data.captureApplied ?? {};
    const nextGlobal = data.excludeFromCapture ?? true;
    const nextSupported = data.captureExcludeSupported ?? true;
    const captureChanged = nextGlobal !== globalCaptureExclude || nextSupported !== captureExcludeSupported
      || Object.keys(nextRunning).some(id => nextApplied[id] !== captureApplied[id]);
    if (newLayers) {
      layers = data.layers;
      layersRevision = data.revision || '';
    }
    running = nextRunning;
    captureApplied = nextApplied;
    globalCaptureExclude = nextGlobal;
    captureExcludeSupported = nextSupported;
    if (first || data.mode !== globalMode) highlightMode(data.mode);
    if (first || captureChanged || newLayers || runtimeChanged) syncGlobalCaptureUI();
    if (newLayers || runtimeChanged || captureChanged) render();
  }

  async function refresh(delta = false) {
    const generation = modeSaveGeneration;
    const read = ++overlayReadID;
    const data = await request(delta && layersRevision ? '?revision=' + encodeURIComponent(layersRevision) : '');
    if (generation === modeSaveGeneration && read === overlayReadID) update(data);
  }
  async function refreshUntilChanged(id, expected) {
    const previous = running[id];
    for (let attempt = 0; attempt < 12; attempt++) {
      await refresh(true);
      if (Boolean(running[id]) === expected) return;
      await new Promise(resolve => setTimeout(resolve, 250));
    }
    if (Boolean(previous) !== expected) announce('창의 상태가 아직 바뀌지 않았습니다. 잠시 뒤 다시 확인해 주세요.');
  }

  async function save(next, captureId = '') {
    if (!layersRevision) throw new Error('소스 목록을 먼저 불러와 주세요.');
    const query = new URLSearchParams({ preserveRuntime: '1', captureId, revision: layersRevision });
    update(await request('?' + query, 'PUT', next));
  }

  async function perform(action, reportError = message => announce(message, true)) {
    if (busy) return;
    busy = true;
    if (addBtn) addBtn.disabled = true;
    ++modeSaveGeneration;
    announce('');
    try { await action(); }
    catch (error) { reportError(error.message); }
    finally {
      ++modeSaveGeneration;
      busy = false;
      if (addBtn) addBtn.disabled = false;
    }
  }

  function move(index, direction) {
    return perform(async () => {
      const next = [...layers];
      const other = index + direction;
      [next[index], next[other]] = [next[other], next[index]];
      await save(next);
    });
  }

  const cssTabs = Array.from(document.querySelectorAll('.css-mode-tabs [data-css-tab]'));
  const cssHelps = Array.from(document.querySelectorAll('#custom-css [data-css-help]'));
  const cssPanes = Array.from(document.querySelectorAll('#custom-css [data-css-pane]'));
  function selectCssTab(tabName) {
    for (const tab of cssTabs) tab.setAttribute('aria-selected', String(tab.dataset.cssTab === tabName));
    for (const help of cssHelps) help.hidden = help.dataset.cssHelp !== tabName;
    for (const pane of cssPanes) pane.hidden = pane.dataset.cssPane !== tabName;
  }
  for (const tab of cssTabs) {
    tab.addEventListener('click', () => selectCssTab(tab.dataset.cssTab));
  }

  function closeAddMenu() {
    if (!addMenu || addMenu.hidden) return;
    addMenu.hidden = true;
    addBtn?.setAttribute('aria-expanded', 'false');
  }

  function setHudPositionUI(pos) {
    selectedHudPos = ['top-left', 'top-center', 'top-right'].includes(pos) ? pos : 'top-center';
    for (const btn of hudPosButtons) {
      btn.setAttribute('aria-pressed', String(btn.dataset.hudPos === selectedHudPos));
    }
  }

  for (const btn of hudPosButtons) {
    btn.addEventListener('click', () => {
      const pos = btn.dataset.hudPos;
      setHudPositionUI(pos);
      hudPositionChanged = true;
    });
  }

  hudDurationInput?.addEventListener('input', () => {
    if (hudDurationValue) hudDurationValue.textContent = hudDurationInput.value + '초';
  });

  function hudAppearance(source = {}) {
    return {
      id: 'ad-hud', action: running['ad-hud'] ? 'preview' : 'adHudConfig',
      donationBackgroundOpacity: source.donationBackgroundOpacity ?? 100,
      backgroundColor: source.backgroundColor ?? '#141517', windowOpacity: source.windowOpacity ?? 100,
      chatScale: source.chatScale ?? 100,
      backgroundOpacity: source.backgroundOpacity ?? Number(hudBgOpacityInput?.value ?? 80),
      crispAccent: source.crispAccent ?? Boolean(hudCrispInput?.checked ?? true),
    };
  }

  hudBgOpacityInput?.addEventListener('input', () => {
    if (hudBgOpacityValue) hudBgOpacityValue.textContent = hudBgOpacityInput.value + '%';
    queuePreview(hudAppearance());
  });

  hudCrispInput?.addEventListener('change', () => {
    queuePreview(hudAppearance(), true);
  });

  for (const btn of hudPreviewButtons) {
    btn.addEventListener('click', () => {
      editorStatus.hidden = true;
      request('/action', 'POST', {
        id: 'ad-hud',
        action: 'adHudPreview',
        previewState: btn.dataset.hudPreview,
        backgroundOpacity: Number(hudBgOpacityInput?.value ?? 80),
        hudDurationSec: Number(hudDurationInput?.value ?? 7),
        crispAccent: Boolean(hudCrispInput?.checked ?? true),
      }).catch(error => {
        editorStatus.textContent = error.message;
        editorStatus.hidden = false;
      });
    });
  }

  function openAddMenu() {
    if (!addMenu || busy) return;
    const hasChzzk = layers.some(layer => layer.id === 'chzzk');
    if (addChzzkBtn) addChzzkBtn.disabled = hasChzzk;
    if (addChzzkPill) addChzzkPill.hidden = !hasChzzk;
    collabAdd.disabled = layers.some(layer => layer.id === collabID);
    manager.querySelector('#add-collab-pill').hidden = !collabAdd.disabled;
    const hasAdHud = layers.some(layer => layer.id === 'ad-hud');
    if (addAdHudBtn) addAdHudBtn.disabled = hasAdHud;
    if (addAdHudPill) addAdHudPill.hidden = !hasAdHud;
    addMenu.hidden = false;
    addBtn?.setAttribute('aria-expanded', 'true');
  }

  const editorNav = editor.querySelector('.editor-nav');
  const sections = editorNav.querySelectorAll('[data-section]');
  function selectSection(id) {
    for (const button of sections) {
      const pane = document.getElementById(button.dataset.section);
      const active = pane.id === id;
      button.setAttribute('aria-pressed', String(active));
      pane.hidden = !active;
      if (pane.tagName === 'DETAILS') pane.open = active;
    }
    hideLoginTip();
    dialog.scrollTop = 0;
  }
  for (const button of sections) {
    button.addEventListener('click', () => selectSection(button.dataset.section));
  }
  editor.querySelector('#editor-basic').addEventListener('invalid', () => selectSection('editor-basic'), true);

  const loginRow = manager.querySelector('#login-link-row');
  const loginHelp = manager.querySelector('#login-help');
  const loginTip = manager.querySelector('#login-tip');
  let hideLoginTimer;
  function hideLoginTip() {
    clearTimeout(hideLoginTimer);
    loginTip.hidden = true;
  }
  function showLoginTip() {
    clearTimeout(hideLoginTimer);
    loginTip.hidden = false;
  }
  function leaveLoginTip() {
    if (!loginHelp.matches(':focus-visible')) hideLoginTimer = setTimeout(hideLoginTip, 140);
  }
  loginHelp.addEventListener('mouseenter', showLoginTip);
  loginHelp.addEventListener('mouseleave', leaveLoginTip);
  loginTip.addEventListener('mouseenter', showLoginTip);
  loginTip.addEventListener('mouseleave', leaveLoginTip);
  loginHelp.addEventListener('focus', showLoginTip);
  loginHelp.addEventListener('blur', hideLoginTip);
  loginHelp.addEventListener('click', showLoginTip);
  dialog.addEventListener('keydown', event => {
    if (event.key === 'Escape' && !loginTip.hidden) {
      event.preventDefault();
      event.stopPropagation();
      hideLoginTip();
    }
  });
  dialog.addEventListener('close', hideLoginTip);

  function isChatSource(raw) {
    // Match core.isChzzkChatURL before URL parsing drops an explicit default port.
    const match = /^https:\/\/chzzk\.naver\.com(\/[^?#]*)/i.exec(raw.trim());
    if (!match) return false;
    let path;
    try { path = decodeURIComponent(match[1]); } catch { return false; }
    const parts = [];
    for (const part of path.split('/')) {
      if (part === '..') parts.pop();
      else if (part && part !== '.') parts.push(part);
    }
    return parts.length === 3 && parts[0] === 'live' && parts[2] === 'chat';
  }

  function updateLoginRow() {
    const id = editing ?? pendingNewId;
    loginRow.hidden = id === 'ad-hud' || (id !== 'chzzk' && !isChatSource(editor.elements.url.value));
    hideLoginTip();
  }
  editor.elements.url.addEventListener('input', updateLoginRow);

  function openEditor(trigger, layer, addType = null) {
    if (busy || (dialog.open && collabDirty())) return;
    resetCollabDraft();
    closeAddMenu();
    closeEditor();
    resetEditor(); // The close event may run after the next editor has opened.
    editing = layer?.id ?? null;
    pendingNewId = (!layer && (addType === 'chzzk' || addType === 'ad-hud')) ? addType : null;
    editingLayerExclude = layer?.excludeFromCapture ?? true;
    const targetId = layer?.id ?? pendingNewId;
    const isChzzk = targetId === 'chzzk';
    const isAdHud = targetId === 'ad-hud';
    const isCollab = targetId === collabID;
    dialog.classList.toggle('collab-editor', isCollab);
    collabRange('dirty').hidden = true;
    collabRange('effects').open = false;
    collabStatus.hidden = !isCollab || !collabStatus.textContent;
    for (const tab of sections) {
      const id = tab.dataset.section;
      tab.hidden = id !== 'editor-basic' && id.startsWith('collab-') !== isCollab;
    }
    for (const el of nonAdHudFields) el.hidden = isAdHud;
    if (urlField) urlField.hidden = isChzzk || isAdHud || isCollab;
    if (adHudFields) adHudFields.hidden = !isAdHud;
    editor.elements.backgroundColor.value = layer?.backgroundColor ?? "#141517";
    previewSession = !isCollab && (layer || isAdHud) ? { original: {
      donationBackgroundOpacity: layer?.donationBackgroundOpacity ?? 100,
      backgroundColor: layer?.backgroundColor ?? "#141517",
      id: targetId,
      windowOpacity: layer?.windowOpacity ?? 100,
      backgroundOpacity: layer?.backgroundOpacity ?? (isAdHud ? 80 : 0),
      chatScale: layer?.chatScale ?? 100,
      crispAccent: layer?.crispAccent ?? true,
    }, sent: false } : null;
    editorTitle.textContent = isCollab ? '합방 채팅 설정' : layer ? '소스 수정' : '소스 추가';
    editorStatus.hidden = true;
    editor.elements.name.value = layer?.name ?? (pendingNewId === 'chzzk' ? '치지직 채팅' : pendingNewId === 'ad-hud' ? '중간 광고 알림' : '');
    editor.elements.url.required = !isChzzk && !isAdHud && !isCollab;
    editor.elements.url.value = (isChzzk || isAdHud || isCollab) ? '' : (layer?.url ?? '');
    editor.elements.url.placeholder = 'https://example.com/widget';
    if (isAdHud) {
      hudPositionChanged = false;
      setHudPositionUI(layer?.hudPosition ?? 'top-center');
      if (hudDurationInput) {
        hudDurationInput.value = String(layer?.hudDurationSec ?? 7);
        if (hudDurationValue) hudDurationValue.textContent = hudDurationInput.value + '초';
      }
      if (hudBgOpacityInput) {
        hudBgOpacityInput.value = String(layer?.backgroundOpacity ?? 80);
        if (hudBgOpacityValue) hudBgOpacityValue.textContent = hudBgOpacityInput.value + '%';
      }
      if (hudCrispInput) hudCrispInput.checked = layer?.crispAccent ?? true;
      if (hudWarn10mInput) hudWarn10mInput.checked = layer?.alerts?.warn10m ?? true;
      if (hudUrgent10sInput) hudUrgent10sInput.checked = layer?.alerts?.urgent10s ?? true;
      if (hudPostponedInput) hudPostponedInput.checked = layer?.alerts?.postponed ?? true;
      if (hudPlayingInput) hudPlayingInput.checked = layer?.alerts?.playing ?? true;
      if (hudAutoDelayInput) hudAutoDelayInput.checked = Boolean(layer?.autoDelayFirst);
    }
    const hasPerModeCss = Boolean(layer?.cssArrange || layer?.cssInteract || layer?.cssPass);
    const legacyCss = hasPerModeCss ? '' : (layer?.css ?? '');
    editor.elements.cssArrange.value = layer?.cssArrange ?? legacyCss;
    editor.elements.cssInteract.value = layer?.cssInteract ?? '';
    editor.elements.cssPass.value = layer?.cssPass ?? legacyCss;
    selectCssTab('arrange');
    editorNav.hidden = isAdHud;
    collabName = editor.elements.name.value;
    selectSection('editor-basic');
    updateLoginRow();
    editor.elements.linkLogin.checked = layer?.linkLogin ?? true;
    const excludeInput = editor.elements.excludeFromCapture;
    if (excludeInput) {
      if (!captureExcludeSupported) {
        excludeInput.checked = false;
        excludeInput.disabled = true;
        if (layerCaptureHelp) {
          layerCaptureHelp.textContent = 'Windows 10 2004 이상에서만 지원됩니다.';
          layerCaptureHelp.hidden = false;
        }
      } else if (globalCaptureExclude) {
        excludeInput.checked = true;
        excludeInput.disabled = true;
        if (layerCaptureHelp) {
          layerCaptureHelp.textContent = '캡처에서 전체 숨김 설정 중';
          layerCaptureHelp.hidden = false;
        }
      } else {
        excludeInput.checked = editingLayerExclude;
        excludeInput.disabled = false;
        if (layerCaptureHelp) layerCaptureHelp.hidden = true;
      }
    }
    for (const [key, input] of Object.entries(controls)) {
      input.value = layer?.[key] ?? (key === 'backgroundOpacity' ? 0 : 100);
      document.querySelector('#' + input.id + '-value').textContent = input.value + '%';
    }
    editorTrigger?.setAttribute('aria-expanded', 'false');
    editorTrigger = trigger;
    trigger.setAttribute('aria-expanded', 'true');
    dialog.removeAttribute('style');
    dialog.showModal();
    if (isCollab) {
      renderCollabQuick();
      renderCollabChannels();
      void loadCollabQuick();
      sections[0].focus({ preventScroll:true });
    } else editor.elements.name.focus({ preventScroll:true });
  }

  const discardDialog = collabRange('discard');
  discardDialog.addEventListener('close', () => {
    if (discardDialog.returnValue === 'discard' && dialog.open && editing === collabID) dialog.close();
  });
  function closeEditor() {
    if (busy || !dialog.open || discardDialog.open) return;
    if (collabDirty()) {
      discardDialog.returnValue = 'keep';
      discardDialog.showModal();
    } else dialog.close();
  }

  function resetEditor() {
    if (dialog.open) return;
    if (editing === collabID) {
      resetCollabDraft();
      collabChatEntry.hidden = collabStatus.hidden = true;
    }
    restorePreview();
    editorTrigger?.setAttribute('aria-expanded', 'false');
    editorTrigger = null;
    editing = null;
    pendingNewId = null;
  }

  let backdropDownOutside = false;
  dialog.addEventListener('pointerdown', event => {
    if (!dialog.open || busy) {
      backdropDownOutside = false;
      return;
    }
    const rect = dialog.getBoundingClientRect();
    backdropDownOutside = event.clientX < rect.left || event.clientX > rect.right
      || event.clientY < rect.top || event.clientY > rect.bottom;
  });
  dialog.addEventListener('click', event => {
    if (!dialog.open || busy || !backdropDownOutside) return;
    backdropDownOutside = false;
    const rect = dialog.getBoundingClientRect();
    if (event.clientX < rect.left || event.clientX > rect.right
      || event.clientY < rect.top || event.clientY > rect.bottom) {
      closeEditor();
    }
  });
  dialog.addEventListener('close', resetEditor);
  dialog.addEventListener('cancel', event => {
    if (event.target !== dialog) return;
    event.preventDefault();
    closeEditor();
  });
  addBtn?.addEventListener('click', event => {
    event.stopPropagation();
    if (!addMenu) return;
    if (addMenu.hidden) openAddMenu();
    else closeAddMenu();
  });
  collabAdd.addEventListener('click', () => perform(async () => {
    closeAddMenu();
    if (!layers.some(layer => layer.id === collabID)) {
      await save([...layers, {id:collabID, name:'합방 채팅', url:'', windowOpacity:100, backgroundOpacity:0, chatScale:100, excludeFromCapture:true}]);
    }
    select(collabID);
    await request('/action', 'POST', {id:collabID, action:'show'});
    await refreshUntilChanged(collabID, true);
    if (running[collabID]) announce('합방 채팅을 열었어요.');
  }));
  addChzzkBtn?.addEventListener('click', () => openEditor(addBtn, null, 'chzzk'));
  addAdHudBtn?.addEventListener('click', () => openEditor(addBtn, null, 'ad-hud'));
  addBrowserBtn?.addEventListener('click', () => openEditor(addBtn, null, 'browser'));
  document.addEventListener('click', event => {
    if (addMenu && !addMenu.hidden && !addMenu.contains(event.target) && event.target !== addBtn) {
      closeAddMenu();
    }
  });
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape' && addMenu && !addMenu.hidden) closeAddMenu();
  });
  globalCaptureToggle?.addEventListener('click', () => {
    if (!captureExcludeSupported) return;
    const next = !globalCaptureExclude;
    perform(async () => {
      await request('/action', 'POST', { action: 'captureExclude', excludeFromCapture: next });
      await refresh();
    }, message => {
      syncGlobalCaptureUI();
      announce(message, true);
    });
  });
  document.querySelector('#cancel').addEventListener('click', closeEditor);

  for (const tab of modeTabs) {
    tab.addEventListener('click', () => perform(async () => {
      const mode = Number(tab.dataset.mode);
      ++modeSaveGeneration;
      const result = await request('/action', 'POST', { action: 'mode', mode })
        .finally(() => { ++modeSaveGeneration; });
      if (!Number.isInteger(result.mode) || !MODE_TITLES[result.mode]) {
        throw new Error('모드 변경을 확인하지 못했어요.');
      }
      highlightMode(result.mode);
    }));
  }
  editor.addEventListener('submit', event => {
    event.preventDefault();
    editorStatus.hidden = true;
    perform(async () => {
      if (editing === collabID) {
        const before = layers.find(layer => layer.id === collabID);
        if (!before) throw new Error('합방 채팅 소스를 찾지 못했어요.');
        const name = editor.elements.name.value.trim();
        if (!name) { selectSection('editor-basic'); throw new Error('이름을 입력해 주세요.'); }
        const excludeFromCapture = editor.elements.excludeFromCapture.disabled
          ? editingLayerExclude : editor.elements.excludeFromCapture.checked;
        const updatedChat = await saveCollabDraft();
        if (name !== before.name || excludeFromCapture !== editingLayerExclude) {
          try {
            await save(layers.map(layer => layer.id === collabID ? { ...layer, name, excludeFromCapture } : layer),
              excludeFromCapture !== editingLayerExclude ? collabID : '');
          } catch (error) {
            if (!updatedChat) throw error;
            throw new Error('채팅 설정은 저장했지만 소스 설정을 저장하지 못했어요. 다시 저장해 주세요.');
          }
        }
        dialog.close();
        announce('합방 채팅 설정을 저장했어요.');
        return;
      }
      const values = Object.fromEntries(new FormData(editor));
      const targetId = editing ?? pendingNewId;
      const isChzzk = targetId === 'chzzk';
      const isAdHud = targetId === 'ad-hud';
      values.linkLogin = !loginRow.hidden && editor.elements.linkLogin.checked;
      values.excludeFromCapture = (!captureExcludeSupported || globalCaptureExclude)
        ? editingLayerExclude
        : Boolean(editor.elements.excludeFromCapture?.checked);
      values.donationBackgroundOpacity = Number(values.donationBackgroundOpacity);
      values.windowOpacity = Number(values.windowOpacity);
      values.backgroundOpacity = isAdHud
        ? Number(hudBgOpacityInput?.value ?? 80)
        : Number(values.backgroundOpacity);
      values.chatScale = Number(values.chatScale);
      const before = layers.find(layer => layer.id === editing);
      const hudExtra = isAdHud ? {
        url: '',
        hudPosition: selectedHudPos,
        hudDurationSec: Number(hudDurationInput?.value ?? 7),
        crispAccent: Boolean(hudCrispInput?.checked ?? true),
        autoDelayFirst: Boolean(hudAutoDelayInput?.checked),
        alerts: {
          warn10m: Boolean(hudWarn10mInput?.checked ?? true),
          urgent10s: Boolean(hudUrgent10sInput?.checked ?? true),
          postponed: Boolean(hudPostponedInput?.checked ?? true),
          playing: Boolean(hudPlayingInput?.checked ?? true),
        },
      } : {};
      const resolvedUrl = (isChzzk || isAdHud) ? '' : (values.url ?? '');
      const layer = { ...before, ...values, ...hudExtra, css: '', url: resolvedUrl, id: targetId ?? crypto.randomUUID() };
      const next = editing ? layers.map(item => item.id === editing ? layer : item) : [...layers, layer];
      await flushPreview();
      await save(next, editing && values.excludeFromCapture !== editingLayerExclude ? editing : '');
      let snapFailed = false;
      if (isAdHud && (hudPositionChanged || !before || (before.hudPosition || 'top-center') !== selectedHudPos)) {
        try {
          await request('/action', 'POST', { id: 'ad-hud', action: 'adHudSnap', hudPosition: selectedHudPos });
        } catch (_) {
          snapFailed = true;
        }
      }
      previewSession = null;
      select(layer.id);
      if (dialog.open) dialog.close();
      announce(snapFailed ? '레이어는 저장했지만 화면 위치는 바로 옮기지 못했어요. 다시 저장하거나 창을 열어 보세요.' : '레이어를 저장했습니다.', snapFailed);
    }, message => {
      if (!dialog.open) return announce(message, true);
      editorStatus.textContent = message;
      editorStatus.hidden = false;
    });
  });
  if (urlsPanel) manager.addEventListener('overlay-activated', () => perform(refresh));

  window.captureOverlayEditorView = () => ({open:dialog.open, editing, addType:pendingNewId, selected, section:editorNav.querySelector('[aria-pressed=true]').dataset.section, hudPosition:selectedHudPos, addMenu:!!addMenu && !addMenu.hidden, cssTab:cssTabs.find(tab => tab.getAttribute('aria-selected') === 'true')?.dataset.cssTab || 'arrange'});
  window.applyOverlayEditorView = async view => {
    if (view.selected !== selected) select(view.selected);
    if (view.open && (!dialog.open || editing !== view.editing || pendingNewId !== view.addType)) {
      await refresh();
      const layer = layers.find(item => item.id === view.editing);
      openEditor(addBtn, layer || null, view.addType || (view.editing ? null : 'browser'));
    } else if (!view.open && dialog.open) closeEditor();
    if (view.open && !editorNav.hidden && [...sections].some(button =>
      !button.hidden && button.dataset.section === view.section && button.getAttribute('aria-pressed') !== 'true')) {
      selectSection(view.section);
    }
    selectCssTab(view.cssTab);
    setHudPositionUI(view.hudPosition);
    if (addMenu) addMenu.hidden = !view.addMenu;
    addBtn?.setAttribute('aria-expanded', String(!!view.addMenu));
    if (hudDurationValue) hudDurationValue.textContent = hudDurationInput.value + '초';
  };

  setInterval(() => {
    if (!document.hidden && !busy && !overlayPollBusy && !draggedId && (!urlsPanel || urlsPanel.classList.contains('open')) && manager.getClientRects().length) {
      overlayPollBusy = true;
      refresh(true).catch(() => {
        if (busy || !Object.keys(captureApplied).length) return;
        captureApplied = {};
        syncGlobalCaptureUI();
        render();
      }).finally(() => { overlayPollBusy = false; });
    }
  }, 1200);
  setInterval(() => {
    if (!document.hidden && (!urlsPanel || urlsPanel.classList.contains('open')) && manager.getClientRects().length) void loadCollabQuick();
  }, 6000);
})();

