'use strict';

const syncPartyDonationDraft = (() => {
  const editor = document.getElementById('party-donation-draft');
  if (!editor) return () => {};
  const node = id => document.getElementById('party-draft-' + id);
  const stages = Array.from(editor.querySelectorAll('[data-party-page]'));
  const indicators = Array.from(editor.querySelectorAll('[data-party-step]'));
  const tabs = Array.from(editor.querySelectorAll('[data-party-mode]'));
  const fee = node('fee');
  const countLabel = node('count');
  const countTip = node('count-tip');
  const kindOptions = Array.from(editor.querySelectorAll('[data-party-kind]'));
  const drafts = new Map();
  let current = null;
  let step = 1;
  let starting = false;
  const attempted = new Set();
  const labels = ['', '참여자', '분배', '후원 금액', '확인'];
  let eligibilityRequest = null;
  let glowExpiry = null;
  const eligibilityTTL = 60000;
  let moveMemberId = null;
  let dragMemberId = null;
  let activeDropZone = null;

  function teamCount(draft) {
    return draft.kind === 'team' ? draft.names.length : 0;
  }

  function teamLimit(draft) {
    return draft.eligibility === 'ready' ? Math.min(10, draft.members.length) : 0;
  }

  function recipientCount(draft) {
    return draft.kind === 'team' ? teamCount(draft) : draft.members.length;
  }

  function amount(raw) {
    return /^\d+$/.test(raw) && Number.isSafeInteger(Number(raw)) ? Number(raw) : null;
  }

  function tenths(raw) {
    if (!/^\d{1,3}(?:\.\d)?$/.test(raw)) return null;
    const value = Math.round(Number(raw) * 10);
    return value <= 1000 ? value : null;
  }

  function lastShare(draft) {
    const count = recipientCount(draft);
    if (count < 2) return null;
    let remainder = 1000;
    for (let index = 0; index < count - 1; index++) {
      const share = tenths(draft.rates[index]);
      if (share === null) return null;
      remainder -= share;
    }
    return remainder >= 0 ? remainder : null;
  }

  function issue(draft, stage, invalid = null) {
    if (!draft) return '';
    const problems = new Set();
    function mark(selector, message) {
      problems.add(message);
      if (invalid) invalid.push(...editor.querySelectorAll(selector));
    }
    if (stage === 1 && draft.eligibility === 'error') return '참여 가능 여부를 다시 확인해 주세요.';
    if (stage === 1 && draft.eligibility !== 'ready') return '참여 가능 목록을 확인해 주세요.';
    if (stage === 1 && !draft.members.length) return '참여 가능한 인원이 없습니다.';
    if (stage === 1 && (!draft.members.some(member => member.host) || draft.members.length < 2)) {
      return '참여 가능한 호스트와 게스트가 최소 1명씩 필요합니다.';
    }
    if (stage === 1 && draft.kind === 'team') {
      const count = teamCount(draft);
      if (count < 2 || count > teamLimit(draft)) return '참여자 수에 맞게 팀을 나눠 주세요.';
      const names = draft.names.map(name => name.trim());
      const groups = draft.members.map(member => teamOf(draft, member));
      if (groups.some(i => !Number.isInteger(i) || i < 0 || i >= count)) mark('#party-draft-members', '미배정 멤버를 팀으로 옮겨 주세요.');
      names.forEach((name, i) => {
        if (!name || names.indexOf(name) !== names.lastIndexOf(name)) mark('#party-draft-team-name-' + i, '팀마다 서로 다른 이름을 입력해 주세요.');
        if (!groups.includes(i)) mark('#party-draft-teams > :nth-child(' + (i + 1) + ') .party-team-lane', '빈 팀에 한 명 이상 배정해 주세요.');
      });
    }
    if (stage === 2 && draft.split === 'winner' && !draft.winnerTitle.trim()) mark('#party-draft-winner-title', '1등 칭호를 입력해 주세요.');
    if (stage === 2 && draft.split === 'custom') {
      const total = recipientCount(draft);
      if (total < 2) return '참여자 구성을 다시 확인해 주세요.';
      const excess = lastShare(draft) === null && Array.from({ length: total - 1 }, (_, i) => tenths(draft.rates[i])).every(v => v !== null);
      for (let i = 0; i < total; i++) {
        const row = '#party-draft-rates > :nth-child(' + (i + 1) + ') ';
        if (!draft.titles[i]?.trim()) mark(row + '.party-rank-title-field input', '빈칸에 순위별 칭호를 입력해 주세요.');
        if (i < total - 1 && (excess || tenths(draft.rates[i]) === null)) {
          mark(row + '.party-rank-share input', excess ? '입력한 비율의 합이 100%를 넘어요.' : '0~100% 사이로 소수 첫째 자리까지 입력해 주세요.');
        }
      }
    }
    if (stage === 3) {
      const minimum = amount(draft.minimum);
      const message = amount(draft.message);
      if (minimum === null || minimum < 1000 || minimum > 3000000) mark('#party-draft-minimum', '최소 후원 금액은 1,000~3,000,000치즈로 입력해 주세요.');
      if (!draft.linked && (message === null || message < 1000 || message < minimum || message > 3000000)) {
        mark('#party-draft-message', '메시지 금액은 최소 후원 금액 이상, 3,000,000치즈 이하로 입력해 주세요.');
      }
    }
    return [...problems].join(' ');
  }

  function updateNavigation(notice = '') {
    const invalid = [];
    let warning = '';
    let previousWarning = '';
    for (const indicator of indicators) {
      const stage = Number(indicator.dataset.partyStep);
      const problem = issue(current, stage, stage === step && attempted.has(stage) ? invalid : null);
      const pending = stage === 1 && current?.eligibility === 'loading';
      if (!problem) attempted.delete(stage);
      const marked = attempted.has(stage) && !!problem && !pending;
      const message = node('error-' + stage);
      message.textContent = marked ? '수정 필요: ' + problem : '';
      indicator.classList.toggle('needs-correction', marked);
      indicator.classList.toggle('is-complete', stage < step && !problem);
      indicator.querySelector('.party-stage-warning').hidden = !marked;
      if (marked) {
        if (stage === step) warning = problem;
        indicator.title = problem;
        indicator.setAttribute('aria-describedby', message.id);
        if (!previousWarning && stage !== step) previousWarning = labels[stage] + ': ' + problem;
      } else {
        indicator.removeAttribute('title');
        indicator.removeAttribute('aria-describedby');
      }
    }
    for (const el of editor.querySelectorAll('[aria-invalid="true"]')) {
      el.removeAttribute('aria-invalid');
      el.removeAttribute('aria-errormessage');
    }
    for (const el of invalid) {
      el.setAttribute('aria-invalid', 'true');
      if (el.tagName === 'UL') el.tabIndex = -1;
      el.setAttribute('aria-errormessage', node('feedback').id);
    }
    node('feedback').classList.toggle('is-error', Boolean(warning));
    node('feedback').textContent = notice || warning || previousWarning;
    const confirming = false;
    node('back').hidden = false;
    node('back').disabled = starting;
    node('back').textContent = step === 1 ? '닫기' : '이전';
    node('next').hidden = step === 4;
    node('submit').hidden = step !== 4 || confirming;
    node('submit').disabled = !canSubmit();
    node('submit').textContent = starting ? '시작 중...' : '파티 후원 시작하기';
  }

  function navigate(target) {
    if (!editor.open || !current || starting) return;
    for (let stage = 1; stage < target; stage++) {
      if (!issue(current, stage)) continue;
      attempted.add(stage);
      if (stage === step) updateNavigation();
      else showStep(stage, false);
      const first = editor.querySelector('[aria-invalid="true"]') || node('feedback');
      first.focus({ preventScroll: true });
      first.scrollIntoView({ block: 'nearest' });
      return;
    }
    showStep(target);
  }

  function showStep(value, focus = true, notice = '') {
    step = value;
    node('fee-help').setAttribute('aria-expanded', 'false');
    stages.forEach(stage => { stage.hidden = Number(stage.dataset.partyPage) !== step; });
    editor.querySelector('.party-donation-draft-body').scrollTop = 0;
    indicators.forEach(indicator => {
      if (Number(indicator.dataset.partyStep) === step) indicator.setAttribute('aria-current', 'step');
      else indicator.removeAttribute('aria-current');
    });
    if (step === 2 && current) showMode(current.split);
    if (step === 4 && current) drawReview(current);
    updateNavigation(notice);
    if (focus) node('step-' + step)?.focus({ preventScroll: true });
  }

  function teamName(draft, lane) {
    return lane < 0 ? '참여자 목록' : (draft.names[lane] || '').trim() || (lane + 1) + '팀';
  }

  function teamOf(draft, member) {
    const lane = draft.assignments.get(member.id);
    return Number.isInteger(lane) && lane >= 0 && lane < teamCount(draft) ? lane : -1;
  }

  function clearDropZone() {
    activeDropZone?.classList.remove('is-drop-target');
    activeDropZone = null;
  }

  function redrawRoster(draft) {
    moveMemberId = null;
    dragMemberId = null;
    clearDropZone();
    drawMembers(draft);
    drawTeams(draft);
  }

  function moveMember(draft, memberId, lane, focus) {
    if (!draft || current !== draft || draft.eligibility !== 'ready' || draft.kind !== 'team' ||
        !Number.isInteger(lane) || lane < -1 || lane >= teamCount(draft)) return;
    const member = draft.members.find(item => item.id === memberId);
    if (!member) return;
    if (lane === -1) draft.assignments.delete(memberId);
    else draft.assignments.set(memberId, lane);
    redrawRoster(draft);
    updateNavigation();
    node('move-status').textContent = member.name + ': ' + teamName(draft, lane);
    if (focus) {
      for (const button of editor.querySelectorAll('button[data-party-member]')) {
        if (button.dataset.partyMember === memberId) {
          button.focus();
          break;
        }
      }
    }
  }

  function renderMoveChoices(draft) {
    const region = node('member-move');
    const member = draft.kind === 'team' ? draft.members.find(item => item.id === moveMemberId) : null;
    region.hidden = !member;
    if (!member) {
      region.replaceChildren();
      return;
    }
    const currentLane = teamOf(draft, member);
    const destinations = [-1, ...Array.from({ length: teamCount(draft) }, (_, i) => i)].filter(lane => lane !== currentLane);
    region.replaceChildren(
      domEl('span', { text: member.name + ' 이동', className: 'party-move-label' }),
      ...destinations.map(lane => domEl('button', {
        type: 'button', className: 'party-secondary-button', text: teamName(draft, lane),
        on: { click: () => moveMember(draft, member.id, lane, true) }
      })),
      domEl('button', { type: 'button', className: 'party-secondary-button', text: '닫기', on: { click: () => {
        moveMemberId = null;
        renderMoveChoices(draft);
        for (const button of editor.querySelectorAll('button[data-party-member]')) {
          button.setAttribute('aria-expanded', 'false');
          if (button.dataset.partyMember === member.id) button.focus();
        }
      } } })
    );
  }

  function memberAvatar(draft, member) {
    const rosterMember = draft.rosterById.get(member.id);
    const matching = rosterMember && rosterMember.partyMemberNo === member.memberNo;
    const photo = matching && typeof safeHttpUrl === 'function' ? safeHttpUrl(rosterMember.channelImageUrl || '') : '';
    const fallback = () => domEl('span', {
      className: 'party-pill-avatar party-pill-fallback', text: Array.from(member.name)[0] || '?',
      attrs: { 'aria-hidden': 'true' }
    });
    const avatar = photo && photo.startsWith('https://') ? domEl('img', {
      className: 'party-pill-avatar', alt: '', src: photo,
      attrs: { referrerpolicy: 'no-referrer', draggable: 'false', 'data-party-avatar': member.id, 'data-party-member-no': member.memberNo },
      on: { error: event => event.currentTarget.replaceWith(fallback()) }
    }) : fallback();
    const live = matching && rosterMember.live === true && avatar.tagName === 'IMG';
    if (live) avatar.classList.add('party-avatar-live');
    return avatar;
  }

  function drawPill(draft, member, readOnly = false) {
    const avatar = memberAvatar(draft, member);
    const live = draft.rosterById.get(member.id)?.live === true;
    const liveLabel = domEl('span', { className: 'party-draft-visually-hidden', dataset: { partyAvatarStatus: member.id }, text: '방송 중' });
    liveLabel.hidden = !live;
    const children = [avatar, liveLabel, domEl('span', { className: 'party-pill-name', text: member.name }),
      member.id === draft.channel ? domEl('span', { className: 'party-pill-me', text: '나' }) : null];
    if (readOnly || draft.kind !== 'team') return domEl('span', { className: 'party-member-pill' }, ...children);

    const button = domEl('button', {
      type: 'button', className: 'party-member-pill', dataset: { partyMember: member.id },
      attrs: { draggable: 'true', 'aria-expanded': String(moveMemberId === member.id),
        'aria-description': live ? '방송 중' : null,
        'aria-controls': 'party-draft-member-move', 'aria-label': member.name + (member.id === draft.channel ? ', 나' : '') + ', ' + teamName(draft, teamOf(draft, member)) + ', 이동' },
      on: {
        click: () => {
          if (current !== draft || draft.eligibility !== 'ready') return;
          moveMemberId = moveMemberId === member.id ? null : member.id;
          renderMoveChoices(draft);
          for (const pill of editor.querySelectorAll('button[data-party-member]')) {
            pill.setAttribute('aria-expanded', String(pill.dataset.partyMember === moveMemberId));
          }
          if (moveMemberId) {
            const first = node('member-move').querySelector('button');
            first?.focus();
          }
        },
        dragstart: event => {
          if (current !== draft || draft.eligibility !== 'ready' || !event.dataTransfer) {
            event.preventDefault();
            return;
          }
          dragMemberId = member.id;
          event.dataTransfer.effectAllowed = 'move';
          event.dataTransfer.setData('text/plain', 'party-member');
          event.currentTarget.classList.add('is-dragging');
        },
        dragend: event => {
          dragMemberId = null;
          event.currentTarget.classList.remove('is-dragging');
          clearDropZone();
        }
      }
    }, ...children);
    return button;
  }

  function bindLane(zone, getDraft, lane) {
    zone.addEventListener('click', event => {
      if (moveMemberId && !event.target.closest('button')) moveMember(getDraft(), moveMemberId, lane, true);
    });
    zone.addEventListener('dragover', event => {
      const draft = getDraft();
      if (!draft || current !== draft || !dragMemberId || draft.kind !== 'team' ||
          !draft.members.some(member => member.id === dragMemberId)) return;
      event.preventDefault();
      if (event.dataTransfer) event.dataTransfer.dropEffect = 'move';
      if (activeDropZone !== zone) {
        clearDropZone();
        activeDropZone = zone;
        zone.classList.add('is-drop-target');
      }
    });
    zone.addEventListener('dragleave', event => {
      if (zone === activeDropZone && !(event.relatedTarget instanceof Node && zone.contains(event.relatedTarget))) clearDropZone();
    });
    zone.addEventListener('drop', event => {
      const draft = getDraft();
      if (!draft || current !== draft || !dragMemberId) return;
      event.preventDefault();
      moveMember(draft, dragMemberId, lane, false);
    });
  }
  bindLane(node('members'), () => current, -1);

  function drawMembers(draft) {
    const teamMode = draft.kind === 'team';
    const participants = teamMode ? draft.members.filter(member => teamOf(draft, member) === -1) : draft.members;
    const list = node('members');
    node('pool').hidden = !teamMode;
    node('pool').textContent = '미배정 ' + participants.length + '명';
    list.classList.toggle('party-drop-zone', teamMode);
    list.setAttribute('aria-label', '후원 참여자 목록');
    list.replaceChildren(...participants.map(member => domEl('li', {}, drawPill(draft, member),
      teamMode ? null : domEl('span', { className: 'party-member-live-label', dataset: { partyLiveText: member.id },
        text: draft.rosterById.get(member.id)?.live ? '방송 중' : '' }))));

    if (teamMode && draft.eligibility === 'ready' && !participants.length) {
      list.appendChild(domEl('li', { className: 'party-drop-hint', text: '여기에 놓으면 팀에서 뺄 수 있어요.' }));
    }
    node('team-hint').hidden = !teamMode || draft.eligibility !== 'ready';
    const note = node('eligible-note');
    const retry = node('eligible-retry');
    const count = draft.members.length;
    if (draft.eligibility === 'error') {
      note.textContent = '현재 표시할 참여 가능 인원이 없습니다.';
    } else if (draft.eligibility === 'ready' && !count) {
      note.textContent = '참여 가능한 인원이 없습니다.';
    } else if (eligibilityFresh(draft) && draft.rosterSize !== null && draft.rosterSize >= count) {
      const countText = eligibleCountText(draft);
      note.replaceChildren(...[
        domEl('span', { text: '후원 참여 가능 ' }),
        domEl('strong', { className: 'party-roster-highlight party-roster-count', text: countText,
          attrs: { 'aria-label': count < draft.rosterSize ? '전체 ' + draft.rosterSize + '명 중 ' + count + '명' : countText } })
      ].filter(Boolean));
    } else note.textContent = draft.eligibility === 'loading' ? '치지직에서 참여 가능 여부 확인 중' :
      '참여 가능 인원을 확인하는 중이에요.';
    retry.title = draft.eligibility === 'error' ? '목록 조회에 실패했습니다. 다시 확인해 주세요.' : '';
    retry.hidden = draft.eligibility === 'loading';
  }

  function announce(message) {
    node('move-status').textContent = message;
  }

  function syncTeamControls(draft) {
    const count = teamCount(draft);
    const limit = teamLimit(draft);
    const ready = draft.eligibility === 'ready';
    node('team-add-row').hidden = !ready || count === 0;
    for (const option of kindOptions) {
      option.checked = option.value === draft.kind;
      option.disabled = option.value === 'team' && limit < 2;
    }
    const add = node('team-add');
    const note = node('team-limit');
    add.disabled = count >= limit;
    note.hidden = count === 0 || count < limit;
    note.textContent = '최대 ' + limit + '팀';
  }

  function refreshTeams(draft) {
    redrawRoster(draft);
    if (draft.split === 'custom') drawRates(draft);
    else {
      if (draft.split === 'equal') drawEqualShares(draft);
      updateNavigation();
    }
  }

  function removeTeam(draft, removed) {
    if (current !== draft || draft.eligibility !== 'ready' || !Number.isInteger(removed) ||
        removed < 0 || removed >= teamCount(draft)) return;
    if (teamCount(draft) <= 2) return;
    const name = teamName(draft, removed);
    draft.names.splice(removed, 1);
    for (const [id, lane] of draft.assignments) {
      if (lane === removed) draft.assignments.delete(id);
      else if (lane > removed) draft.assignments.set(id, lane - 1);
    }
    refreshTeams(draft);
    announce(name + '을 삭제했습니다. 이 팀의 참여자는 목록으로 돌아갔습니다.');
    node('team-name-' + Math.min(removed, draft.names.length - 1))?.focus();
  }

  function drawTeams(draft) {
    const count = teamCount(draft);
    const slots = draft.eligibility === 'ready' ? Array.from({ length: count }, (_, index) => index) : [];
    syncTeamControls(draft);
    node('teams').replaceChildren(...slots.map(index => {
      const laneMembers = draft.members.filter(member => teamOf(draft, member) === index);
      const lane = domEl('ul', { className: 'party-drop-zone party-team-lane', attrs: { 'aria-label': teamName(draft, index) } },
        ...laneMembers.map(member => domEl('li', {}, drawPill(draft, member))),
        laneMembers.length ? null : domEl('li', { className: 'party-drop-hint', text: '참여자를 여기에 놓으세요' })
      );
      bindLane(lane, () => draft, index);
      const placeholder = (index + 1) + '팀 이름';
      const fieldId = 'party-draft-team-name-' + index;
      const counter = domEl('span', { id: fieldId + '-count', className: 'party-team-count', text: laneMembers.length + '명' });
      const input = domEl('input', {
        id: fieldId, type: 'text', maxLength: 10, value: draft.names[index],
        attrs: { placeholder, 'aria-label': placeholder, 'aria-describedby': fieldId + '-count' },
        on: { input: () => {
          if (current !== draft) return;
          draft.names[index] = input.value.slice(0, 10);
          clear.hidden = !input.value;
          lane.setAttribute('aria-label', teamName(draft, index));
          renderMoveChoices(draft);
          updateNavigation();
        } }
      });
      const clear = domEl('button', {
        type: 'button', className: 'party-team-name-clear', text: '×',
        attrs: { 'aria-label': placeholder + ' 지우기', title: '팀 이름 지우기' },
        on: { click: () => {
          if (current !== draft) return;
          input.value = '';
          input.focus();
          input.dispatchEvent(new Event('input'));
        } }
      });
      clear.hidden = !draft.names[index];
      return domEl('div', { className: 'party-team-row' },
        domEl('div', { className: 'party-team-name-field' }, input, counter, clear),
        lane,
        count <= 2 ? null : domEl('button', {
          id: 'party-draft-team-remove-' + index, type: 'button', className: 'party-team-remove', text: '팀 삭제',
          attrs: { 'aria-label': (index + 1) + '팀 삭제', title: '팀 삭제' },
          on: { click: () => removeTeam(draft, index) }
        })
      );
    }));
    renderMoveChoices(draft);
  }

  for (const option of kindOptions) {
    const kind = option.value;
    option.addEventListener('change', () => {
      const draft = current;
      if (!editor.open || !draft || !option.checked || draft.kind === kind) return;
      if (kind === 'team' && (!eligibilityFresh(draft) || teamLimit(draft) < 2)) {
        syncTeamControls(draft);
        void loadEligibility(true);
        updateNavigation('후원 가능 인원을 확인한 뒤 팀 파티를 선택해 주세요.');
        return;
      }
      draft.kind = kind;
      if (kind === 'team' && draft.names.length < 2) draft.names = ['민트팀', '퍼플팀'];
      refreshTeams(draft);
      announce(kind === 'team' ? '팀 파티로 변경했어요.' : '개인 파티로 변경했어요.');
    });
  }

  node('team-add').addEventListener('click', () => {
    const draft = current;
    if (!editor.open || !draft || !teamCount(draft) || teamCount(draft) >= teamLimit(draft)) return;
    draft.names.push((draft.names.length + 1) + '팀');
    refreshTeams(draft);
    announce('팀을 추가했습니다.');
    node('team-name-' + (draft.names.length - 1))?.focus();
  });
  function updateLastShare(draft) {
    const remaining = lastShare(draft);
    const last = node('last-share');
    if (last) last.value = remaining === null ? '' : String(remaining / 10);
    drawBand(draft, node('band'));
    updateNavigation();
  }

  function drawRates(draft) {
    const count = recipientCount(draft);
    node('random').disabled = count < 2 || count > 1000;
    node('rates').replaceChildren(...Array.from({ length: count }, (_, index) => {
      const last = index === count - 1;
      const value = draft.titles[index] ?? '';
      const countLabel = domEl('span', { className: 'party-rank-title-count', text: value.length + '/10', attrs: { 'aria-hidden': 'true' } });
      const title = domEl('input', { type: 'text', maxLength: 10, value,
        attrs: { required: '', placeholder: '칭호 입력 (필수)', 'aria-label': (index + 1) + '등 칭호' },
        on: { input: () => {
          if (current !== draft) return;
          draft.titles[index] = title.value;
          countLabel.textContent = title.value.length + '/10';
          updateNavigation();
        } }
      });
      const rate = domEl('input', { type: 'number', id: last ? 'party-draft-last-share' : undefined,
        value: last ? '' : draft.rates[index] ?? '',
        attrs: { min: 0, max: 100, step: 0.1, readonly: last ? '' : null,
          'aria-label': (index + 1) + '등 획득 비율' + (last ? ' (자동 계산)' : '') },
        on: { input: () => {
          if (current !== draft || last) return;
          draft.rates[index] = rate.value;
          updateLastShare(draft);
        } }
      });
      return domEl('div', { className: 'party-rank-row' },
        domEl('span', { className: 'party-rank-order', text: (index + 1) + '등' }),
        domEl('div', { className: 'party-rank-title-field' }, title, countLabel),
        domEl('div', { className: 'party-rank-share' }, rate, domEl('span', { text: '%', attrs: { 'aria-hidden': 'true' } })));
    }));
    updateLastShare(draft);
  }

  function equalPercent(draft) {
    const count = recipientCount(draft);
    if (!count) return '';
    return (1000 % count ? '약 ' : '') + (100 / count).toLocaleString('ko-KR', { maximumFractionDigits: 1 }) + '%';
  }

  function drawBand(draft, band) {
    const count = recipientCount(draft);
    const remaining = draft.split === 'custom' ? lastShare(draft) : null;
    const weights = draft.split === 'winner' ? [1000] : draft.split === 'equal' ?
      Array(count).fill(1) : remaining === null ? [] :
        Array.from({ length: count }, (_, i) => i === count - 1 ? remaining : tenths(draft.rates[i]));
    band.replaceChildren(...weights.map(weight => {
      const segment = domEl('span');
      segment.style.flexGrow = String(weight);
      return segment;
    }));
    band.hidden = !weights.length;
  }

  function avatarStack(draft, members) {
    const faces = members.slice(0, 5).map(member => memberAvatar(draft, member));
    if (members.length > 5) faces.push(domEl('span', { text: '+' + (members.length - 5) }));
    return domEl('span', { className: 'party-preview-stack', attrs: { 'aria-hidden': 'true' } }, ...faces);
  }

  function drawEqualShares(draft) {
    const note = node('equal-note');
    const list = node('equal-shares');
    const teams = draft.kind === 'team';
    if (!eligibilityFresh(draft) || !recipientCount(draft)) {
      note.textContent = '치지직에서 확인한 참여자만 표시합니다.';
      list.replaceChildren();
      return;
    }
    const percentage = equalPercent(draft);
    note.textContent = (draft.fee === '10' ? '수고비를 제외한 금액을 ' : '전체 후원금을 ') +
      (teams ? '팀별로 똑같이 나눠요. 아래는 팀별 비율이에요.' : '참여자에게 똑같이 나눠요.');
    list.setAttribute('aria-label', teams ? '팀별 분배 비율' : '참여자별 분배 비율');
    const entries = teams ? draft.names.map((_, index) => {
      const members = draft.members.filter(member => teamOf(draft, member) === index);
      return domEl('span', { className: 'party-share-team' },
        domEl('span', { className: 'party-share-team-label' },
          domEl('b', { text: teamName(draft, index) }),
          members.some(m => m.id === draft.channel) ? domEl('span', { className: 'party-pill-me', text: '내 팀' }) : null),
        avatarStack(draft, members));
    }) : draft.members.map(member => drawPill(draft, member, true));
    list.replaceChildren(...entries.map(entry => domEl('li', {}, entry,
      domEl('strong', { className: 'party-draft-equal-percent', text: percentage }))));
  }

  function showMode(mode, focus = false) {
    if (!current) return;
    current.split = mode;
    for (const tab of tabs) {
      const selected = tab.dataset.partyMode === mode;
      tab.setAttribute('aria-selected', String(selected));
      tab.tabIndex = selected ? 0 : -1;
      node('mode-' + tab.dataset.partyMode).hidden = !selected;
      if (selected && focus) tab.focus();
    }
    if (mode === 'custom') drawRates(current);
    else {
      if (mode === 'equal') drawEqualShares(current);
      drawBand(current, node('band'));
      updateNavigation();
    }
  }

  function drawFee(draft) {
    const on = draft.fee === '10';
    fee.checked = on;
    node('fee-state').hidden = on;
    node('fee-rate').hidden = !on;
  }

  const digits = text => String(text).normalize('NFKC').replace(/[^0-9]/g, '');
  const grouped = number => String(number).replace(/\B(?=(?:\d{3})+(?!\d))/g, ',');
  function placeAmount(input, raw, left) {
    input.value = grouped(raw);
    if (left === 0) {
      input.setSelectionRange(0, 0);
      return;
    }
    let encountered = 0;
    for (let pos = 0; pos < input.value.length; pos++) {
      if (input.value[pos] !== ',' && ++encountered === left) {
        input.setSelectionRange(pos + 1, pos + 1);
        return;
      }
    }
    input.setSelectionRange(input.value.length, input.value.length);
  }

  function syncAmounts(draft) {
    node('linked').checked = draft.linked;
    node('message').disabled = draft.linked;
    if (draft.linked) {
      draft.message = draft.minimum;
      node('message').value = grouped(draft.message);
    }
    node('link-note').textContent = draft.linked ? '최소 후원 금액을 바꾸면 메시지 금액도 함께 바뀌어요.' : '메시지 금액은 최소 후원 금액 이상으로 설정해 주세요.';
  }

  node('linked').addEventListener('change', () => {
    if (!editor.open || !current) return;
    current.linked = node('linked').checked;
    syncAmounts(current);
    updateNavigation();
  });

  function drawReview(draft) {
    const count = teamCount(draft);
    node('review-members').replaceChildren(avatarStack(draft, draft.members), draft.members.length + '명 · ' + (count ? count + '팀' : '개인'));
    drawBand(draft, node('review-band'));
    const labels = draft.split === 'equal' ? (count ? draft.names : draft.members.map(m => m.name))
      .map(name => name + ' ' + equalPercent(draft)) : donationSettings(draft).partyDonationDistributionInfoList
      .map(rank => rank.rankName + ' ' + rank.rate / 10 + '%');
    node('review-ranks').textContent = labels.join(' · ');
    node('review-split').textContent = tabs.find(tab => tab.dataset.partyMode === draft.split)?.textContent.trim() || '';
    node('review-fee').textContent = draft.fee + '%';
    node('review-minimum').textContent = grouped(draft.minimum) + '치즈 이상';
    node('review-message').textContent = grouped(draft.message) + '치즈 이상';
  }

  function draw(draft) {
    for (const field of ['minimum', 'message', 'winner-title']) {
      const key = { 'winner-title': 'winnerTitle' }[field] || field;
      node(field).value = field === 'minimum' || field === 'message' ? grouped(draft[key]) : draft[key];
    }
    syncAmounts(draft);
    drawFee(draft);
    node('winner-title-count').textContent = draft.winnerTitle.length + '/10';
    node('step-4').textContent = draft.partyName.trim() || '이름 없는 파티';
    drawMembers(draft);
    drawTeams(draft);
    showMode(draft.split);
    if (step === 4) drawReview(draft);
  }

  for (const field of ['minimum', 'message', 'winner-title']) {
    const input = node(field);
    const key = { 'winner-title': 'winnerTitle' }[field] || field;
    input.addEventListener('input', () => {
      if (!editor.open || !current) return;
      if (field === 'minimum' || field === 'message') {
        const left = digits(input.value.slice(0, input.selectionStart ?? input.value.length)).length;
        current[key] = digits(input.value);
        placeAmount(input, current[key], left);
        if (current.linked) syncAmounts(current);
      } else {
        current[key] = input.value;
        node('winner-title-count').textContent = input.value.length + '/10';
      }
      updateNavigation();
    });
  }
  for (const field of ['minimum', 'message']) {
    const input = node(field);
    input.addEventListener('beforeinput', event => {
      if (!editor.open || !current || !event.cancelable || input.selectionStart !== input.selectionEnd) return;
      const at = input.selectionStart;
      const back = event.inputType === 'deleteContentBackward';
      const forward = event.inputType === 'deleteContentForward';
      if (!(back && input.value[at - 1] === ',' || forward && input.value[at] === ',')) return;
      const raw = digits(input.value);
      const left = digits(input.value.slice(0, at)).length;
      const remove = back ? left - 1 : left;
      if (remove < 0 || remove >= raw.length) return;
      event.preventDefault();
      current[field] = raw.slice(0, remove) + raw.slice(remove + 1);
      placeAmount(input, current[field], back ? left - 1 : left);
      if (current.linked) syncAmounts(current);
      updateNavigation();
    });
  }

  fee.addEventListener('change', () => {
    if (!editor.open || !current) return;
    current.fee = fee.checked ? '10' : '0';
    drawFee(current);
    if (current.split === 'equal') drawEqualShares(current);
  });

  function eligibilityFresh(draft) {
    return draft?.eligibility === 'ready' && partyAccountCurrent(draft.channel, draft.generation) &&
      Date.now() - draft.checkedAt < eligibilityTTL;
  }

  function eligibleCountText(draft) {
    const count = draft.members.length;
    return count < draft.rosterSize ? count + '/' + draft.rosterSize + '명' : count + '명';
  }

  function positionCountTip() {
    const label = countLabel.getBoundingClientRect();
    const panel = countLabel.closest('.party-page-content').getBoundingClientRect();
    const above = label.top - panel.top;
    countTip.classList.toggle('above', above >= countTip.getBoundingClientRect().height || above > panel.bottom - label.bottom);
  }
  countLabel.addEventListener('mouseenter', positionCountTip);
  countLabel.addEventListener('focus', positionCountTip);

  function paintTrigger() {
    clearTimeout(glowExpiry);
    glowExpiry = null;
    const draft = current;
    const trigger = node('trigger');
    const fresh = draft && partyPageVisible() && eligibilityFresh(draft);
    const known = fresh && draft.rosterSize !== null && draft.rosterSize >= draft.members.length;
    countLabel.textContent = known ? eligibleCountText(draft) + ' 가능' : draft?.eligibility === 'loading' ? '확인 중' : '';
    countLabel.tabIndex = known ? 0 : -1;
    if (known) {
      const eligible = new Set(draft.members.map(member => member.id));
      const excluded = [...draft.rosterById.values()].filter(member => !eligible.has(member.channelId));
      countTip.replaceChildren(
        domEl('strong', { text: excluded.length ? '후원 참여 불가' : '파티원 모두 후원 참여 가능' }),
        ...excluded.map(member => domEl('span', {
          className: 'party-excluded-name', text: member.channelName || '이름 미확인'
        }))
      );
    } else {
      countTip.textContent = '';
    }
    const valid = fresh && !trigger.disabled &&
      draft.members.some(member => member.host) && new Set(draft.members.map(member => member.id)).size >= 2;
    trigger.classList.toggle('is-eligible', Boolean(valid));
    if (valid) trigger.setAttribute('aria-describedby', 'party-draft-ready');
    else trigger.removeAttribute('aria-describedby');
    if (fresh) glowExpiry = setTimeout(paintTrigger, Math.max(1, draft.checkedAt + eligibilityTTL - Date.now()));
  }

  function cancelEligibility() {
    eligibilityRequest?.controller.abort();
    eligibilityRequest = null;
  }

  function invalidateEligibility() {
    cancelEligibility();
    if (current) {
      current.checkedAt = 0;
      current.eligibility = 'unknown';
    }
    paintTrigger();
  }

  function memberFingerprint(members) {
    return (Array.isArray(members) ? members : [])
      .map(member => `${member.id}:${member.memberNo}:${member.host ? 1 : 0}`)
      .sort()
      .join('|');
  }

  async function loadEligibility(keepSnapshot = false) {
    if (!current || !partyPageVisible()) return;
    const draft = current;
    const generation = broadcastLoadSequence;
    const rosterKey = draft.rosterKey;
    if (eligibilityRequest?.draft === draft && eligibilityRequest.generation === generation &&
        eligibilityRequest.rosterKey === rosterKey) return;
    cancelEligibility();
    const controller = new AbortController();
    const request = { controller, draft, generation, rosterKey };
    const active = () => eligibilityRequest === request && current === draft &&
      partyViewCurrent(draft.channel, generation) && draft.rosterKey === rosterKey;
    eligibilityRequest = request;
    const preserve = keepSnapshot === true && draft.eligibility === 'ready';
    const before = preserve ? memberFingerprint(draft.members) : '';
    if (!preserve) draft.eligibility = 'loading';
    draft.generation = generation;
    draft.lastAttemptAt = Date.now();
    if (!preserve) { draft.checkedAt = 0; draft.members = []; }
    paintTrigger();
    if (editor.open && !preserve) {
      redrawRoster(draft);
      updateNavigation();
    }
    try {
      const answer = await chzzkApi.getPartyDonationEligible(draft.channel, draft.partyNo, controller.signal);
      if (!active()) return;
      if (!answer.ok) throw new Error('Eligibility unavailable');
      const data = await answer.json();
      if (!active()) return;
      if (data.channelId !== draft.channel || data.partyNo !== draft.partyNo || !Array.isArray(data.members)) {
        throw new Error('Eligibility scope changed');
      }
      draft.members = data.members.map(member => ({
        id: member.channelId, memberNo: member.partyMemberNo, name: member.channelName || '참여자', host: member.isHost === true
      }));
      const allowed = new Set(draft.members.map(member => member.id));
      for (const id of draft.assignments.keys()) if (!allowed.has(id)) draft.assignments.delete(id);
      draft.eligibility = 'ready';
      draft.checkedAt = Date.now();
      const limit = teamLimit(draft);
      if (draft.names.length > limit) {
        if (limit < 2) {
          draft.kind = 'individual';
          draft.names = [];
          draft.assignments.clear();
        } else {
          draft.names.length = limit;
          for (const [id, lane] of draft.assignments) if (lane >= limit) draft.assignments.delete(id);
        }
        if (editor.open) announce('참여자 수가 바뀌어 팀 구성을 조정했습니다.');
      }
    } catch (_) {
      if (!active()) return;
      draft.eligibility = 'error';
      draft.members = [];
    } finally {
      if (active()) {
        paintTrigger();
        if (editor.open && (draft.eligibility === 'ready' || draft.eligibility === 'error')) {
          if (preserve && draft.eligibility === 'ready' && before === memberFingerprint(draft.members)) {
            syncTeamControls(draft);
            if (draft.split === 'equal') drawEqualShares(draft);
            updateNavigation();
          } else {
            if (step !== 1) showStep(1, false, '후원 가능 참여자가 바뀌어 참여자 단계로 돌아갔습니다.');
            draw(draft);
          }
        }
      }
      if (eligibilityRequest === request) eligibilityRequest = null;
    }
  }

  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      invalidateEligibility();
      if (editor.open && current) {
        current.members = [];
        showStep(1, false);
        draw(current);
      }
    }
  });
  node('eligible-retry').addEventListener('click', () => void loadEligibility(true));

  tabs.forEach((tab, index) => {
    tab.addEventListener('click', () => showMode(tab.dataset.partyMode));
    tab.addEventListener('keydown', event => {
      const target = { ArrowLeft: (index + tabs.length - 1) % tabs.length,
        ArrowRight: (index + 1) % tabs.length, Home: 0, End: tabs.length - 1 }[event.key];
      if (target === undefined) return;
      event.preventDefault();
      showMode(tabs[target].dataset.partyMode, true);
    });
  });

  node('random').addEventListener('click', () => {
    if (!editor.open || !current) return;
    const count = recipientCount(current);
    if (count < 2 || count > 1000) return;
    const choices = Array.from({ length: 999 }, (_, i) => i + 1);
    for (let i = 0; i < count - 1; i++) {
      const index = i + Math.floor(Math.random() * (choices.length - i));
      [choices[i], choices[index]] = [choices[index], choices[i]];
    }
    const breaks = choices.slice(0, count - 1).sort((a, b) => a - b);
    current.rates = breaks.map((point, index) => String((point - (breaks[index - 1] || 0)) / 10));
    drawRates(current);
  });

  node('trigger').addEventListener('click', () => {
    if (!current || editor.open) return;
    attempted.clear();
    showStep(1, false);
    draw(current);
    editor.showModal();
    node('step-1').focus({ preventScroll: true });
    void loadEligibility(true);
  });
  node('close').addEventListener('click', () => editor.close());
  editor.addEventListener('close', () => {
    if (editor.open) return;
    if (document.getElementById('party-panel')?.classList.contains('open') && current) node('trigger').focus();
  });
  const feeHelp = node('fee-help');
  feeHelp.addEventListener('click', () => {
    feeHelp.setAttribute('aria-expanded', String(feeHelp.getAttribute('aria-expanded') !== 'true'));
  });
  editor.addEventListener('click', event => {
    if (!feeHelp.parentElement.contains(event.target)) feeHelp.setAttribute('aria-expanded', 'false');
  });
  for (const indicator of indicators) {
    indicator.addEventListener('click', () => navigate(Number(indicator.dataset.partyStep)));
  }
  node('back').addEventListener('click', () => {
    if (step === 1) editor.close();
    else showStep(step - 1);
  });
  node('next').addEventListener('click', () => { if (step < 4) navigate(step + 1); });

  function canSubmit() {
    return !starting && step === 4 && current && ![1, 2, 3].some(stage => issue(current, stage)) &&
      typeof nativePartyDonation !== 'undefined' && nativePartyDonation.canStart(current);
  }

  function donationSettings(draft) {
    const rankCount = recipientCount(draft);
    const teams = draft.kind === 'team' ? draft.names.map((name, index) => ({
      name: name.trim(),
      partyMemberNos: draft.members.filter(member => draft.assignments.get(member.id) === index).map(member => member.memberNo)
    })) : [];
    const ranks = draft.split === 'winner'
      ? [{ rank: 1, rankName: draft.winnerTitle.trim(), rate: 1000 }]
      : draft.split === 'custom' ? Array.from({ length: rankCount }, (_, index) => ({
        rank: index + 1, rankName: (draft.titles[index] || '').trim(),
        ...(index === rankCount - 1 ? {} : { rate: tenths(draft.rates[index]) })
      })) : [];
    return {
      mode: draft.kind === 'team' ? 'TEAM_PLAY' : 'SOLO_PLAY',
      distributionMode: { winner: 'ALL_IN', equal: 'SAME_FOR_ALL', custom: 'FREE' }[draft.split],
      minAmount: Number(draft.minimum), minMessageAmount: Number(draft.message), hostRewardRate: Number(draft.fee),
      partyMemberNoList: draft.members.map(member => member.memberNo),
      partyDonationTeamInfoList: teams,
      partyDonationDistributionInfoList: ranks,
      autoRemainder: draft.split === 'custom'
    };
  }

  document.addEventListener('native-party-donation-state', () => {
    paintTrigger();
    if (editor.open) updateNavigation();
  });

  node('submit').addEventListener('click', async () => {
    if (!editor.open || !canSubmit()) return;
    const draft = current;
    const settings = donationSettings(draft);
    starting = true;
    updateNavigation();
    try {
      const success = await nativePartyDonation.start(draft, settings);
      if (current !== draft || !editor.open) return;
      if (success) editor.close();
      else updateNavigation('요청 결과를 확인하지 못했습니다. 파티 후원 상태부터 확인해 주세요.');
    } finally {
      starting = false;
      if (editor.open && current === draft) updateNavigation('후원 상태를 확인한 뒤 다시 시도해 주세요.');
    }
  });

  function sync(party, channel, manual = false) {
    if (!channel || party?.participating !== true || party.isHost !== true || party.myChannelId !== channel ||
        !Number.isSafeInteger(party.partyNo) || party.partyNo <= 0 || !String(party.status || '').trim() ||
        String(party.status).trim().toUpperCase() === 'WAITING') {
      invalidateEligibility();
      current = null;
      if (editor.open) editor.close();
      return;
    }
    const key = channel + ':' + party.partyNo;
    const newScope = current?.key !== key;
    if (newScope) {
      invalidateEligibility();
      if (editor.open) editor.close();
    }
    const roster = (Array.isArray(party.members) ? party.members : []).filter(member => member?.channelId);
    const rosterKey = JSON.stringify(roster.map(member => member.channelId + ':' + (member.partyMemberNo || 0)).sort());
    const rosterSize = roster.length > 0 && roster.some(member => member.channelId === channel) &&
      roster.length === party.members.length && new Set(roster.map(member => member.channelId)).size === roster.length &&
      (party.memberCount == null || party.memberCount === roster.length) ? roster.length : null;
    const title = typeof party.partyName === 'string' ? party.partyName : '';
    let draft = drafts.get(key);
    let reset = newScope;
    if (!draft) {
      if (drafts.size >= 8) drafts.delete(drafts.keys().next().value);
      draft = {
        key, channel, partyNo: party.partyNo, rosterKey, rosterById: new Map(), rosterSize,
        members: [], eligibility: 'unknown', generation: broadcastLoadSequence, checkedAt: 0, lastAttemptAt: 0, partyName: title, kind: 'individual',
        names: [], assignments: new Map(),
        fee: '0', split: 'equal', winnerTitle: '1등', linked: true, titles: [], rates: [], minimum: '1000', message: '1000'
      };
      drafts.set(key, draft);
    } else {
      const changed = draft.rosterKey !== rosterKey;
      const countChanged = draft.rosterSize !== rosterSize;
      draft.rosterSize = rosterSize;
      const titleChanged = draft.partyName !== title;
      draft.partyName = title;
      if (changed || draft.generation !== broadcastLoadSequence) reset = true;
      if ((titleChanged || countChanged) && editor.open && !reset) {
        node('step-4').textContent = title.trim() || '이름 없는 파티';
        drawMembers(draft);
      }
    }
    draft.rosterById = new Map(roster.map(member => [member.channelId, member]));
    current = draft;
    if (reset) {
      invalidateEligibility();
      draft.rosterKey = rosterKey;
      draft.generation = broadcastLoadSequence;
      draft.lastAttemptAt = 0;
      draft.members = [];
      if (editor.open) {
        showStep(1, true);
      }
    }
    // 다음 파티 폴링 전에 만료되지 않도록 기존 목록을 유지한 채 미리 갱신한다.
    const age = Date.now() - draft.lastAttemptAt;
    if (reset || draft.eligibility === 'unknown') void loadEligibility();
    else if (draft.eligibility === 'ready' && (age >= eligibilityTTL - 15000 || (manual && !editor.open))) void loadEligibility(true);
    else if (!editor.open && (manual || age >= eligibilityTTL)) void loadEligibility();
    else paintTrigger();
  }
  sync.markUncertain = () => {
    invalidateEligibility();
    if (editor.open && current) {
      current.eligibility = 'error';
      current.members = [];
      showStep(1, true);
      draw(current);
    }
  };
  return sync;
})();
