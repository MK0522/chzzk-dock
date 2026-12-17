// 규칙·금칙어는 저장 후 재조회한다. SSE에는 변경된 영역만 전달된다.
window.chatPolicy = (() => {
  const byId = id => document.getElementById(id);
  const el = name => byId('policy-' + name);
  const panel = byId('popover-chatmode');
  const tabs = [...panel.querySelectorAll('[role=tab]')];
  const kinds = ['mode', 'rules', 'words'];
  const rule = el('rule'), term = el('word'), search = el('search');
  const message = el('message'), refresh = byId('chat-settings-refresh');
  const selected = new Set();
  let active, tab, editing, retained;
  const pending = new Map();
  const current = s => s && s === active && s.channel === userChannelId;
  const display = w => w.prohibitWord + (w.matchType === 'LIKE' ? '*' : '');
  const same = (w, v) => w.prohibitWord === v.prohibitWord && w.matchType === v.matchType;
  const dirtyRule = () => active?.rules.value != null && rule.value !== active.rules.value;
  const dirtyWord = () => term.value !== (editing ? display(editing) : '');
  const dirty = () => !!active && (dirtyRule() || dirtyWord());

  function open(channel) {
    const draft = retained?.channel === channel ? retained : null;
    reset();
    active = {channel, rules: {}, words: {}};
    if (draft) {
      if (draft.rule != null) {
        active.rules.value = draft.previous;
        rule.value = draft.rule;
      }
      editing = draft.editing;
      term.value = draft.term;
    }
    choose('mode');
  }

  function close() {
    // 다른 메뉴로 이동하면 같은 채널에서만 초안을 복원한다.
    if (dirty()) retained = {
      channel: active.channel, rule: dirtyRule() ? rule.value : null,
      previous: active.rules.value, term: term.value, editing
    };
    active = null;
  }

  function reset() {
    active = null;
    editing = retained = null;
    rule.value = term.value = search.value = '';
    selected.clear();
    el('list').replaceChildren();
    message.textContent = '';
  }

  async function confirmDiscard() {
    const s = active;
    if (!await showConfirmModal({title:'편집을 끝낼까요?', message:'저장하지 않은 입력 내용이 사라집니다.', confirmText:'버리기', danger:true}) || !current(s)) return false;
    rule.value = s.rules.value ?? '';
    clearWord();
    return true;
  }

  function choose(kind) {
    tab = kind;
    tabs.forEach((button, i) => {
      const on = kinds[i] === kind;
      button.setAttribute('aria-selected', String(on));
      button.tabIndex = on ? 0 : -1;
      byId(button.getAttribute('aria-controls')).hidden = !on;
    });
    panel.scrollTop = 0;
    byId('chat-settings-status').hidden = kind !== 'mode';
    message.hidden = true;
    if (kind === 'mode') {
      refresh.disabled = panel.getAttribute('aria-busy') === 'true';
      return;
    }
    if (!active[kind].busy) load(kind);
    else render();
  }

  tabs.forEach((button, i) => {
    button.onclick = () => { if (active && tab !== kinds[i]) choose(kinds[i]); };
    button.onkeydown = e => {
      if (!['ArrowLeft','ArrowRight','Home','End'].includes(e.key)) return;
      e.preventDefault();
      const next = e.key === 'Home' ? 0 : e.key === 'End' ? 2 : (i + (e.key === 'ArrowLeft' ? 2 : 1)) % 3;
      tabs[next].focus();
      tabs[next].click();
    };
  });

  async function read(s, kind) {
    const response = await chzzkApi.chatPolicy(kind, s.channel);
    if (!response.ok) throw new Error();
    const data = await response.json();
    if (kind === 'rules' && typeof data?.rule === 'string') return data.rule.replace(/\r\n?/g, '\n');
    if (kind === 'words' && Array.isArray(data) && data.every(w =>
      Number.isSafeInteger(w?.prohibitWordNo) && typeof w.prohibitWord === 'string' &&
      ['LIKE','EXACT'].includes(w.matchType))) return data;
    throw new Error();
  }

  async function load(kind, change) {
    const s = active;
    if (!current(s)) return;
    const state = s[kind], key = s.channel + '/' + kind;
    if (state.busy) {
      if (!state.writing) state.again = true;
      return;
    }
    state.busy = true;
    state.error = '';
    if (change) state.check = change;
    render();
    try {
      if (pending.has(key)) await pending.get(key);
      if (!current(s)) return;
      if (change) {
        state.writing = true;
        const request = chzzkApi.chatPolicy(kind, s.channel, change.method, change.body, change.id)
          .catch(() => null);
        pending.set(key, request);
        await request;
        pending.delete(key);
        state.writing = false;
        if (!current(s)) return;
      }
      const value = await read(s, kind);
      if (!current(s)) return;
      const check = state.check;
      const done = check?.matches(value);
      if (kind === 'rules') {
        if (done || !dirtyRule()) rule.value = value;
        else if (value !== state.value && rule.value !== value) {
          state.conflict = true;
        }
        if (rule.value === value) state.conflict = false;
      } else {
        if (done && (check.word || check.removed?.has(editing?.prohibitWordNo))) clearWord();
        if (editing && !value.some(w => w.prohibitWordNo === editing.prohibitWordNo && same(w,editing))) {
          editing = null;
          state.error = '수정 중인 금칙어가 바뀌어 입력만 유지했습니다.';
        }
        selected.clear();
      }
      state.value = value;
      state.failed = false;
      state.check = null;
      if (check && !done) state.error = '변경이 확인되지 않았습니다. 최신 내용을 확인해 주세요.';
      if (done && tab === kind) showToast('변경을 확인했습니다.', 'success');
    } catch {
      if (!current(s)) return;
      state.failed = true;
      state.error = state.check ? '반영 여부를 확인하지 못했습니다. 새로고침으로 다시 확인해 주세요.' : '불러오지 못했습니다. 새로고침해 주세요.';
    } finally {
      if (current(s)) {
        state.busy = false;
        if (state.again) { state.again = false; load(kind); }
        else render();
      }
    }
  }

  function sync(data) {
    if (!current(active) || data?.channelId !== active.channel) return;
    const kind = data.kind === 'chat-rules' ? 'rules' : data.kind === 'chats/prohibit-words' ? 'words' : null;
    if (kind && tab === kind) load(kind);
  }

  function render() {
    if (!active || tab === 'mode') return;
    const state = active[tab];
    refresh.disabled = !!state.busy;
    const locked = !!(state.busy || state.failed || state.value == null);
    message.textContent = state.busy ? (state.check ? '변경 확인 중…' : '불러오는 중…') : state.error || '';
    if (tab === 'rules') {
      rule.disabled = locked;
      el('clear').disabled = locked || !rule.value;
      if (!locked && state.conflict) message.textContent = '다른 곳에서 규칙을 변경했습니다. 초안을 유지했습니다.';
      el('undo').disabled = locked || !dirtyRule();
      el('undo').textContent = state.conflict ? '최신 내용 사용' : '되돌리기';
      el('save').disabled = locked || !dirtyRule() || (!!rule.value && !rule.value.trim());
      el('save').textContent = rule.value || !state.value ? '규칙 저장' : '규칙 삭제';
      el('counter').textContent = state.value == null ? '—' : rule.value.length + ' / 500';
      rule.style.height = 'auto';
      rule.style.height = Math.min(215, rule.scrollHeight + 2) + 'px';
    } else {
      term.disabled = el('abort').disabled = locked;
      search.disabled = state.value == null;
      updateEditor();
      list();
    }
    message.hidden = !message.textContent;
  }

  rule.oninput = () => {
    active.rules.error = '';
    if (!dirtyRule()) active.rules.conflict = false;
    render();
  };
  el('clear').onclick = () => {
    rule.value = '';
    rule.oninput();
    rule.focus();
  };
  el('undo').onclick = async () => {
    const s = active;
    if (s.rules.conflict && !await showConfirmModal({title:'최신 규칙을 불러올까요?', message:'현재 초안을 버리고 최신 규칙을 표시합니다.', confirmText:'불러오기'})) return;
    if (!current(s)) return;
    rule.value = s.rules.value;
    rule.oninput();
  };
  el('save').onclick = async () => {
    const s = active, previous = s.rules.value, text = rule.value;
    const ok = await showConfirmModal({
      title: text ? '규칙을 저장할까요?' : '규칙을 삭제할까요?',
      message: text ? '기존 시청자도 채팅 전에 새 규칙에 다시 동의해야 합니다.' : '저장된 규칙을 비웁니다. 이전 내용은 복구할 수 없습니다.',
      submessage: s.rules.conflict ? '다른 곳에서 변경한 최신 규칙을 덮어씁니다.' : '',
      confirmText: text ? '저장' : '삭제', danger: !text
    });
    if (!ok || !current(s) || s.rules.busy || s.rules.value !== previous || text !== rule.value) return;
    load('rules', {method:'PUT', body:{rule:text,previous}, matches: value => value === text});
  };

  function updateEditor() {
    const raw = term.value.trim(), full = !editing && active.words.value?.length >= 1000;
    el('label').textContent = editing ? '금칙어 수정' : '새 금칙어';
    el('length').textContent = term.value.length + '/100';
    el('match').textContent = full ? '최대 1,000개' : !raw ? '' : raw.endsWith('*') ? '포함' : '정확히 일치';
    el('abort').hidden = !editing;
    el('add').textContent = editing ? '저장' : '추가';
    el('add').disabled = term.disabled || full || !raw || raw === '*' || (editing && raw === display(editing));
  }
  function clearWord() {
    editing = null;
    term.value = '';
    updateEditor();
  }
  term.oninput = updateEditor;
  term.onkeydown = e => {
    if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); el('add').click(); }
  };
  el('abort').onclick = clearWord;
  el('add').onclick = () => {
    const raw = term.value.trim();
    // 마지막 별표 한 개만 매칭 방식으로 변환한다. 내부 공백은 보존한다.
    const like = raw.endsWith('*');
    const body = {prohibitWord: like ? raw.slice(0,-1) : raw, matchType: like ? 'LIKE' : 'EXACT'};
    const id = editing?.prohibitWordNo;
    if (active.words.value.some(w => w.prohibitWordNo !== id && same(w,body))) {
      message.hidden = false;
      message.textContent = '이미 등록된 금칙어입니다.';
      return;
    }
    search.value = '';
    load('words', {method: id ? 'PUT' : 'POST', id, body, word:true,
      matches: rows => rows.some(w => (!id || id === w.prohibitWordNo) && same(w,body))});
  };

  const visible = () => {
    const filter = search.value.trim().toLowerCase();
    return (active.words.value || []).filter(w => display(w).toLowerCase().includes(filter));
  };
  function selection(rows) {
    el('pick').disabled = term.disabled || !rows.length;
    el('pick').checked = !!rows.length && selected.size === rows.length;
    el('pick').indeterminate = selected.size > 0 && selected.size < rows.length;
    el('remove').disabled = term.disabled || !selected.size;
    el('remove').textContent = selected.size ? selected.size + '개 삭제' : '선택 삭제';
  }
  function list() {
    const rows = visible(), total = active.words.value?.length, box = el('list');
    el('total').textContent = total == null ? '—' : total.toLocaleString() + ' / 1,000';
    el('hits').textContent = total == null ? '—' : (search.value ? '검색 결과 ' : '전체 ') + rows.length + '개';
    selection(rows);
    box.innerHTML = rows.map(w => {
      const id = w.prohibitWordNo, disabled = term.disabled ? 'disabled' : '';
      return `<div class="policy-item" data-word-id="${id}">
        <label><input type="checkbox" ${selected.has(id)?'checked':''} ${disabled}>
        <span><strong>${escapeHtml(display(w))}</strong><small>${w.matchType === 'LIKE' ? '포함' : '정확히 일치'}</small></span></label>
        <button data-action="edit" aria-label="수정" title="수정" ${disabled}><svg width="15" height="15" viewBox="0 0 24 24"><path d="M4 20l4-1L20 7l-3-3L5 16z M14 7l3 3"/></svg></button>
        <button data-action="delete" aria-label="삭제" title="삭제" ${disabled}><svg width="15" height="15" viewBox="0 0 24 24"><path d="M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7M14 10v7"/></svg></button>
      </div>`;
    }).join('');
    if (!rows.length && total != null) box.textContent = search.value ? '일치하는 금칙어가 없습니다.' : '등록된 금칙어가 없습니다.';
  }
  search.oninput = () => { selected.clear(); list(); };
  el('pick').onchange = e => {
    selected.clear();
    if (e.target.checked) visible().forEach(w => selected.add(w.prohibitWordNo));
    list();
  };
  el('list').onchange = e => {
    const id = Number(e.target.closest('[data-word-id]').dataset.wordId);
    if (e.target.checked) selected.add(id);
    else selected.delete(id);
    selection(visible());
  };
  el('list').onclick = e => {
    const action = e.target.closest('button')?.dataset.action;
    if (!action) return;
    const id = Number(e.target.closest('[data-word-id]').dataset.wordId);
    const word = active.words.value.find(w => w.prohibitWordNo === id);
    if (action === 'delete') return remove([id], word);
    editing = word;
    term.value = display(word);
    updateEditor();
    term.focus();
  };
  el('remove').onclick = () => remove([...selected]);
  async function remove(ids, single) {
    const s = active, before = s.words.value;
    if (!ids.length || !await showConfirmModal({
      title:'금칙어 ' + ids.length + '개를 삭제할까요?',
      message: single ? '‘' + display(single) + '’ 차단을 해제합니다.' : '선택한 금칙어를 삭제합니다. 되돌릴 수 없습니다.',
      danger:true, confirmText:'삭제'
    })) return;
    if (!current(s) || s.words.busy || s.words.value !== before) return;
    const removed = new Set(ids);
    load('words', {method:'DELETE', id: single?.prohibitWordNo, removed,
      body: single ? undefined : {prohibitWordNoList:ids},
      matches: rows => !rows.some(w => removed.has(w.prohibitWordNo))});
  }
  return {open, close, reset, sync, dirty, confirmDiscard, reload: () => load(tab)};
})();
