'use strict';

const nativePartyDonation = (() => {
  const node = id => document.getElementById('party-donation-live' + (id ? '-' + id : ''));
  const area = node('');
  if (!area) return { sync() {}, markUncertain() {}, canStart: () => false };
  const statusTTL = 15000;
  let scope = null;
  let pending = null;
  let review = null;
  const reviewArea = node('review');

  function visible() {
    return !document.hidden && document.getElementById('party-panel')?.classList.contains('open');
  }

  function current(s) {
    return s && scope === s && visible() && s.channel === userChannelId && s.generation === broadcastLoadSequence;
  }

  function fresh(s) {
    return current(s) && s.status && Date.now() - s.checkedAt < statusTTL * 2;
  }

  function isRunning(status) {
    return status?.donationDisplayStatus === 'IN_PROGRESS' || status?.donationDisplayStatus === 'IN_PROGRESS_EMPTY_DONATION';
  }

  function readStatus(s, value) {
    if (!value || !['OFF', 'IN_PROGRESS', 'IN_PROGRESS_EMPTY_DONATION',
      'DISTRIBUTION_REQUIRED', 'DISTRIBUTION_CONFIRMED'].includes(value.donationDisplayStatus) ||
      (value.donationDisplayStatus !== 'OFF' && (!Number.isSafeInteger(value.partyDonationSettingNo) || value.partyDonationSettingNo <= 0))) {
      return false;
    }
    s.status = value;
    s.checkedAt = Date.now();
    s.error = '';
    return true;
  }

  function canStart(draft) {
    return !!(draft && fresh(scope) && !scope.busy && scope.channel === draft.channel &&
      scope.partyNo === draft.partyNo && scope.status.donationDisplayStatus === 'OFF' && !scope.status.startLocked);
  }

  function paint() {
    const s = scope;
    const trigger = document.getElementById('party-draft-trigger');
    const actions = document.getElementById('party-donation-actions');
    if (!current(s)) {
      area.hidden = true;
      if (trigger) trigger.disabled = true;
      syncReview(null, null);
      document.dispatchEvent(new Event('native-party-donation-state'));
      return;
    }
    const value = fresh(s) ? s.status : null;
    const state = value?.donationDisplayStatus;
    if (trigger) trigger.disabled = !!s.busy || state !== 'OFF' || !!value?.startLocked;
    actions?.classList.toggle('hidden', !!state && state !== 'OFF');
    area.hidden = state === 'OFF' && !s.error && !s.busy && !value.startLocked;
    const stateText = s.busy ? '치지직 응답 확인 중' : s.error ||
      (value?.startLocked && state === 'OFF' ? '이미 시작을 요청했습니다. 치지직 상태를 먼저 확인해 주세요.' :
        value?.finishLocked && isRunning(value) ? '이미 종료를 요청했습니다. 치지직 상태를 먼저 확인해 주세요.' :
        isRunning(value) ? '후원 중' :
        state === 'DISTRIBUTION_REQUIRED' ? '후원 분배 확인 필요' :
        state === 'DISTRIBUTION_CONFIRMED' ? '후원 분배 확정됨' :
        state === 'OFF' ? '' : '후원 확인 중');
    const statusLabel = node('state');
    if (statusLabel.textContent !== stateText) {
      statusLabel.textContent = stateText;
      if (stateText && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
        statusLabel.getAnimations().forEach(animation => animation.cancel());
        statusLabel.animate([{ transform: 'translateX(6px)', opacity: .65 }, { transform: 'none', opacity: 1 }],
          { duration: 180, easing: 'ease-out' });
      }
    }
    area.classList.toggle('is-live', isRunning(value) && !s.busy && !s.error && !value.finishLocked);
    const running = isRunning(value);
    node('total').hidden = !running;
    const total = value?.totalDonationAmount;
    const knownTotal = Number.isSafeInteger(total) && total >= 0;
    const amountText = knownTotal ? total.toLocaleString('ko-KR') : '금액 미확인';
    if (node('value').textContent !== amountText) node('value').textContent = amountText;
    node('value').classList.toggle('is-unavailable', !knownTotal);
    node('unit').hidden = !knownTotal;
    node('finish').hidden = !isRunning(value);
    node('finish').disabled = !!s.busy || !!value?.finishLocked;
    syncReview(s, value);
    document.dispatchEvent(new Event('native-party-donation-state'));
  }

  const cheese = value => Number.isSafeInteger(value) && value >= 0
    ? value.toLocaleString('ko-KR') + '치즈' : '확인되지 않음';

  function sameReview(r) {
    return review === r && fresh(r.scope) && r.scope.status.partyDonationSettingNo === r.setting &&
      r.scope.status.donationDisplayStatus === r.state;
  }

  function action(label, callback, disabled = false) {
    return domEl('button', { type: 'button', className: 'quiet-button', text: label, disabled, on: { click: callback } });
  }

  function rowsSummary(rows) {
    return domEl('ul', { className: 'party-distribution-rows' }, ...rows.map(row =>
      domEl('li', {}, domEl('strong', { text: row.label }),
        ...(Array.isArray(row.details) && row.details.length
          ? [domEl('ul', {}, ...row.details.map(text => domEl('li', { text })))] : []))));
  }

  function renderReview() {
    const r = review;
    reviewArea.replaceChildren();
    if (!r || !sameReview(r)) {
      reviewArea.hidden = true;
      return;
    }
    reviewArea.hidden = false;
    if (r.error) reviewArea.appendChild(domEl('p', { text: r.error, attrs: { role: 'status' } }));
    if (r.state === 'DISTRIBUTION_CONFIRMED') {
      if (!r.result) {
        reviewArea.appendChild(action(r.busy ? '결과 확인 중' : '분배 결과 보기', () => void getResult(r), r.busy));
        return;
      }
      const result = r.result;
      reviewArea.appendChild(domEl('p', { text: '총 후원금 ' + cheese(result.totalAmount) + ' · 수고비 ' + cheese(result.hostRewardAmount) }));
      const solo = result.soloPlayResult?.participantList ?? [];
      const teams = result.teamPlayResult?.teamResultList ?? [];
      reviewArea.appendChild(rowsSummary([
        ...solo.map(person => ({ label: (person.channelName || '참여자') + ' · ' + cheese(person.distributedAmount) })),
        ...teams.map(team => ({
          label: team.teamName || (team.rank ? team.rank + '등 팀' : '팀'),
          details: (team.participantList ?? []).map(person => (person.channelName || '참여자') + ' · ' + cheese(person.distributedAmount))
        }))
      ]));
      return;
    }
    const quote = r.quote;
    if (r.scope.status.confirmLocked || quote?.confirmationLocked) {
      reviewArea.appendChild(domEl('p', {
        text: '이 후원 건에는 이미 분배 확정을 요청했습니다. 확정 요청을 다시 보내지 않고 결과만 확인할 수 있어요.',
        attrs: { role: 'status' }
      }));
      return;
    }
    if (r.preview) {
      const preview = r.preview;
      reviewArea.appendChild(domEl('p', {
        text: '총 후원금 ' + cheese(preview.totalDonationAmount) + ' · 수고비 ' + cheese(preview.hostRewardAmount)
      }));
      reviewArea.appendChild(rowsSummary(preview.rows.map(row => ({
        label: row.rank + '등 · ' + row.name + ' · ' + cheese(row.amount),
        details: row.participants?.map(person => (person.channelName || '참여자') + ' · ' + cheese(person.distributedAmount))
      }))));
      reviewArea.appendChild(action('배정 수정', () => {
        r.preview = null;
        renderReview();
        reviewArea.querySelector('select')?.focus();
      }, r.busy || !!r.scope.busy));
      reviewArea.appendChild(action('분배 확정', () => void confirmDistribution(r), r.busy || !!r.scope.busy));
      return;
    }
    if (!quote) {
      if (!r.error) reviewArea.appendChild(domEl('p', { text: '분배 정보 확인 중' }));
      return;
    }
    reviewArea.appendChild(domEl('p', { text: '총 후원금 ' + cheese(quote.totalDonationAmount) + ' · 수고비 ' + cheese(quote.hostRewardAmount) }));
    const solo = quote.mode === 'SOLO_PLAY';
    const candidates = solo ? quote.participantList : quote.teamList;
    const getID = p => solo ? p.partyDonationParticipantNo : p.partyDonationTeamNo;
    const getName = p => (solo ? p.channelName : p.name) || (solo ? '참여자' : '팀');
    for (const slot of quote.distributionInfoList) {
      const selected = r.choices.get(slot.rank);
      const used = new Set([...r.choices.entries()].filter(([rank]) => rank !== slot.rank).map(([, no]) => no));
      const select = domEl('select', { id: 'party-native-rank-' + slot.rank, disabled: r.busy || !!r.scope.busy,
        attrs: { 'aria-label': slot.rank + '등 수령자' } },
        domEl('option', { value: '', text: solo ? '참여자 선택' : '팀 선택' }),
        ...candidates.filter(candidate => !used.has(getID(candidate))).map(candidate =>
          domEl('option', { value: getID(candidate), text: getName(candidate) })));
      select.value = selected ? String(selected) : '';
      select.addEventListener('change', () => {
        if (!sameReview(r) || r.busy || r.scope.busy) return;
        if (select.value) r.choices.set(slot.rank, Number(select.value));
        else r.choices.delete(slot.rank);
        r.preview = null;
        r.error = '';
        renderReview();
        document.getElementById(select.id)?.focus({ preventScroll: true });
      });
      reviewArea.appendChild(domEl('label', { className: 'party-distribution-slot' },
        domEl('span', { text: (slot.rankName || slot.rank + '등') + ' · ' + cheese(slot.distributionAmount) }), select));
    }
    reviewArea.appendChild(action(r.busy ? '분배 금액 확인 중' : '분배 미리보기', () => void getPreview(r),
      r.busy || !!r.scope.busy || r.choices.size !== quote.distributionInfoList.length));
  }

  function choicesFor(r) {
    return [...r.choices.entries()].sort(([a], [b]) => a - b).map(([rank, recipientNo]) => ({ rank, recipientNo }));
  }

  async function getQuote(r) {
    if (!sameReview(r) || r.busy || r.scope.busy) return;
    const s = r.scope;
    r.busy = true;
    r.error = '';
    renderReview();
    try {
      const response = await chzzkApi.getNativePartyDonationQuote(s.channel, s.partyNo, r.setting);
      const quote = await response.json();
      if (!sameReview(r)) return;
      if (!response.ok || quote.partyDonationSettingNo !== r.setting || !Array.isArray(quote.distributionInfoList)) {
        throw new Error(quote.message || '분배 견적을 확인하지 못했습니다.');
      }
      r.quote = quote;
      if (quote.mode === 'SOLO_PLAY' && quote.distributionMode === 'SAME_FOR_ALL') {
        const participants = (quote.participantList ?? []).slice().sort((a, b) =>
          Number(b.channelId === s.channel) - Number(a.channelId === s.channel) ||
          (a.channelName || '').localeCompare(b.channelName || '', 'ko', { numeric: true }));
        quote.distributionInfoList.forEach((slot, index) => {
          if (participants[index]) r.choices.set(slot.rank, participants[index].partyDonationParticipantNo);
        });
      }
    } catch (error) {
      if (sameReview(r)) r.error = error.message;
    } finally {
      r.busy = false;
      if (sameReview(r)) renderReview();
    }
  }

  async function getPreview(r) {
    if (!sameReview(r) || r.busy || r.scope.busy || r.choices.size !== r.quote?.distributionInfoList.length) return;
    const s = r.scope;
    r.busy = true;
    r.error = '';
    renderReview();
    try {
      const response = await chzzkApi.previewNativePartyDonation(s.channel, s.partyNo, r.setting, choicesFor(r));
      const preview = await response.json();
      if (!sameReview(r)) return;
      if (!response.ok || !Array.isArray(preview.rows) || typeof preview.digest !== 'string') {
        throw new Error(preview.message || '분배 금액을 확인하지 못했습니다.');
      }
      r.preview = preview;
    } catch (error) {
      if (sameReview(r)) r.error = error.message;
    } finally {
      r.busy = false;
      if (sameReview(r)) renderReview();
    }
  }

  async function getResult(r) {
    if (!sameReview(r) || r.busy || r.scope.busy) return;
    const s = r.scope;
    r.busy = true;
    r.error = '';
    renderReview();
    try {
      const response = await chzzkApi.getNativePartyDonationResult(s.channel, s.partyNo, r.setting);
      const value = await response.json();
      if (!sameReview(r)) return;
      if (!response.ok) throw new Error(value.message || '분배 결과를 확인하지 못했습니다.');
      r.result = value;
    } catch (error) {
      if (sameReview(r)) r.error = error.message;
    } finally {
      r.busy = false;
      if (sameReview(r)) renderReview();
    }
  }

  async function confirmDistribution(r) {
    if (!sameReview(r) || r.busy || r.scope.busy || r.scope.status.confirmLocked || r.quote?.confirmationLocked || !r.preview) return;
    const s = r.scope;
    const draft = r.preview;
    const choices = choicesFor(r);
    r.busy = true;
    renderReview();
    try {
      const accepted = await showConfirmModal({
        title: '파티 후원 분배 확정',
        message: '표시된 수령자와 치즈 금액대로 분배를 확정할까요?',
        submessage: '총 후원금 ' + cheese(draft.totalDonationAmount) + ' · 수고비 ' + cheese(draft.hostRewardAmount) + '. 확정하면 되돌릴 수 없습니다.',
        confirmText: '분배 확정', cancelText: '취소', danger: true
      });
      if (!accepted || !sameReview(r) || r.preview !== draft || s.busy || s.status.confirmLocked) return;
      let result = null;
      const done = await commit(s, async () => {
        const response = await chzzkApi.confirmNativePartyDonation(s.channel, s.partyNo, r.setting, choices, draft.digest);
        return { ok: response.ok, json: async () => {
          const envelope = await response.json();
          if (!response.ok) return envelope;
          result = envelope.result;
          return envelope.status;
        } };
      }, value => value?.donationDisplayStatus === 'DISTRIBUTION_CONFIRMED' && value.partyDonationSettingNo === r.setting,
      () => '파티 후원 분배를 확정했습니다.');
      if (done && current(s) && review?.scope === s && review.state === 'DISTRIBUTION_CONFIRMED') {
        review.result = result;
      } else r.preview = null;
    } finally {
      r.busy = false;
      if (current(s)) renderReview();
    }
  }

  function syncReview(s, value) {
    const state = value?.donationDisplayStatus;
    if (!s || (state !== 'DISTRIBUTION_REQUIRED' && state !== 'DISTRIBUTION_CONFIRMED')) {
      if (review) {
        review = null;
        renderReview();
      }
      return;
    }
    const setting = value.partyDonationSettingNo;
    if (review?.scope === s && review.setting === setting && review.state === state) {
      if (value.confirmLocked && !review.lockShown) {
        review.lockShown = true;
        renderReview();
      }
      return;
    }
    review = { scope: s, setting, state, choices: new Map(), quote: null, preview: null, result: null, error: '', busy: false };
    renderReview();
    if (state === 'DISTRIBUTION_REQUIRED' && !s.busy) void getQuote(review);
  }

  function cancelRead() {
    pending?.controller.abort();
    pending = null;
  }

  async function load(force = false) {
    const s = scope;
    if (!current(s) || s.busy) return;
    if (pending) {
      if (force && pending.s === s) pending.manual = true;
      return;
    }
    if (!force && Date.now() - s.attemptAt < statusTTL) return;
    s.attemptAt = Date.now();
    const controller = new AbortController();
    const token = { s, controller, manual: force };
    pending = token;
    paint();
    try {
      const response = await chzzkApi.getNativePartyDonation(s.channel, s.partyNo, controller.signal);
      if (pending !== token || !current(s)) return;
      const data = await response.json();
      if (pending !== token || !current(s)) return;
      if (!response.ok || !readStatus(s, data)) throw new Error('후원 상태를 확인하지 못했습니다.');
    } catch (_) {
      if (pending !== token || !current(s)) return;
      s.status = null;
      s.error = '후원 상태를 확인하지 못했습니다.';
    } finally {
      if (pending === token) {
        pending = null;
        paint();
        if (token.manual && review?.scope === s && sameReview(review)) {
          if (review.state === 'DISTRIBUTION_CONFIRMED') void getResult(review);
          else if (!review.quote && !s.status.confirmLocked) void getQuote(review);
        }
      }
    }
  }

  async function commit(s, call, accepted, successMessage) {
    if (!current(s) || s.busy) return false;
    cancelRead();
    s.busy = true;
    paint();
    let done = false;
    try {
      const response = await call();
      if (!current(s)) return false;
      const value = await response.json();
      if (!current(s)) return false;
      if (!response.ok || !accepted(value) || !readStatus(s, value)) {
        throw new Error(response.ok ? '치지직 상태 전환이 확인되지 않았습니다.' : value.message || '결과를 확인하지 못했습니다.');
      }
      done = true;
      showToast(successMessage(value), 'info');
    } catch (error) {
      if (current(s)) {
        s.status = null;
        s.error = '요청 결과를 확인하지 못했습니다.';
        showToast('파티 후원 결과 미확인', 'warn', error.message + ' 다시 요청하기 전에 상태를 확인해 주세요.');
      }
    } finally {
      if (scope === s) {
        s.busy = false;
        paint();
        if (!done) void load(true);
      }
    }
    return done;
  }

  async function start(draft, settings) {
    if (!canStart(draft)) return false;
    const s = scope;
    return commit(s, () => chzzkApi.startNativePartyDonation(s.channel, s.partyNo, settings),
      value => isRunning(value), () => '파티 후원을 시작했습니다.');
  }

  let finishConfirming = false;
  node('finish').addEventListener('click', async () => {
    const s = scope;
    if (!fresh(s) || !isRunning(s.status) || s.status.finishLocked || s.busy || finishConfirming) return;
    const no = s.status.partyDonationSettingNo;
    finishConfirming = true;
    try {
      const accepted = await showConfirmModal({
        title: '파티 후원 종료', message: '파티 후원을 종료할까요?',
        submessage: '후원금이 있으면 별도의 분배 확인이 필요합니다. 파티는 계속됩니다.',
        confirmText: '후원 종료', cancelText: '취소', danger: true
      });
      if (!accepted || !fresh(s) || !isRunning(s.status) || s.status.partyDonationSettingNo !== no || s.status.finishLocked || s.busy) return;
      await commit(s, () => chzzkApi.finishNativePartyDonation(s.channel, s.partyNo, no),
        value => value?.donationDisplayStatus === 'OFF' ||
          (value?.donationDisplayStatus === 'DISTRIBUTION_REQUIRED' && value.partyDonationSettingNo === no),
        value => value.donationDisplayStatus === 'OFF' ? '파티 후원을 종료했습니다.' : '파티 후원을 종료했습니다. 이제 분배를 확인해 주세요.');
    } finally {
      finishConfirming = false;
    }
  });

  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      cancelRead();
      if (scope) scope.checkedAt = 0;
      paint();
    }
  });

  function markUncertain() {
    if (!scope || scope.busy) return;
    cancelRead();
    scope.status = null;
    scope.error = '파티 상태를 확인하지 못했습니다.';
    paint();
  }

  function sync(party, channel, manual = false) {
    if (!party || !channel || !visible()) {
      cancelRead();
      scope = null;
      paint();
      return;
    }
    if (!scope || scope.channel !== channel || scope.partyNo !== party.partyNo || scope.generation !== broadcastLoadSequence) {
      cancelRead();
      scope = { channel, partyNo: party.partyNo, generation: broadcastLoadSequence, checkedAt: 0,
        attemptAt: 0, status: null, busy: false, error: '' };
    }
    paint();
    void load(manual);
  }

  return { sync, markUncertain, canStart, start };
})();