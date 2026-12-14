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

  const modal = document.getElementById('party-donation-distribute-modal');
  const modalTitle = document.getElementById('party-dist-title');
  const modalSummary = document.getElementById('party-dist-summary-bar');
  const modalBody = document.getElementById('party-dist-body');
  const modalFooter = document.getElementById('party-dist-footer');
  const modalClose = document.getElementById('party-dist-close');

  const confirmOverlay = document.getElementById('party-dist-confirm-overlay');
  const confirmSub = document.getElementById('party-dist-confirm-sub');
  const confirmOk = document.getElementById('party-dist-confirm-ok');
  const confirmCancel = document.getElementById('party-dist-confirm-cancel');
  const confirmCloseX = document.getElementById('party-dist-confirm-x');

  let pickedId = null;
  let draggedId = null;
  let previewSeq = 0;

  function current(s) {
    return s && scope === s && partyViewCurrent(s.channel, s.generation);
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
    const st = scope?.status?.donationDisplayStatus;
    return !!(draft && fresh(scope) && !scope.busy && scope.channel === draft.channel &&
      scope.partyNo === draft.partyNo && (st === 'OFF' || st === 'DISTRIBUTION_CONFIRMED') && !scope.status.startLocked);
  }

  const cheese = value => Number.isSafeInteger(value) && value >= 0
    ? value.toLocaleString('ko-KR') + '치즈' : '확인되지 않음';

  function sameReview(r) {
    return review === r && fresh(r.scope) && r.scope.status.partyDonationSettingNo === r.setting &&
      r.scope.status.donationDisplayStatus === r.state;
  }

  function closeDistConfirm() {
    confirmOverlay?.classList.add('hidden');
  }

  function closeDistModal() {
    closeDistConfirm();
    if (modal?.open) modal.close();
  }

  function paint() {
    const s = scope;
    const trigger = document.getElementById('party-draft-trigger');
    const actions = document.getElementById('party-donation-actions');
    if (!current(s)) {
      area.hidden = true;
      closeDistModal();
      if (trigger) trigger.disabled = true;
      syncReview(null, null);
      document.dispatchEvent(new Event('native-party-donation-state'));
      return;
    }
    const value = fresh(s) ? s.status : null;
    const state = value?.donationDisplayStatus;
    const canCreateNew = state === 'OFF' || state === 'DISTRIBUTION_CONFIRMED';
    if (trigger) trigger.disabled = !!s.busy || !canCreateNew || !!value?.startLocked;
    actions?.classList.toggle('hidden', !!state && !canCreateNew);

    const running = isRunning(value);
    const distNeeded = state === 'DISTRIBUTION_REQUIRED';
    const lockHostControls = running || distNeeded;
    const hostControls = document.getElementById('party-host-controls');
    const titleBox = document.getElementById('party-donation-title-box');
    const titleText = document.getElementById('party-donation-title-text');
    const titleLabel = titleBox?.querySelector('.party-donation-title-label');
    if (titleLabel) titleLabel.textContent = distNeeded ? '분배 대기 중인 파티' : '후원 진행 중인 파티';
    if (hostControls) hostControls.hidden = lockHostControls;
    if (titleBox) titleBox.hidden = !lockHostControls;
    if (titleText) titleText.textContent = (typeof currentPartyInfo !== 'undefined' && currentPartyInfo?.partyName) ? currentPartyInfo.partyName : '이름 없는 파티';

    const hasBannerError = !!s.error || (value?.startLocked && state === 'OFF') || (value?.finishLocked && running);
    area.hidden = !running && !distNeeded && !s.busy && !hasBannerError;
    area.classList.toggle('is-live', running && !s.busy && !s.error && !value?.finishLocked);

    const total = value?.totalDonationAmount;
    const knownTotal = Number.isSafeInteger(total) && total >= 0;
    const amountText = knownTotal ? total.toLocaleString('ko-KR') : '금액 미확인';

    // Hidden legacy strip elements kept in sync for compatibility
    const statusLabel = node('state');
    if (statusLabel) {
      statusLabel.textContent = s.busy ? '치지직 응답 확인 중' : s.error ||
        (value?.startLocked && state === 'OFF' ? '이미 시작을 요청했습니다. 치지직 상태를 먼저 확인해 주세요.' :
          value?.finishLocked && running ? '이미 종료를 요청했습니다. 치지직 상태를 먼저 확인해 주세요.' :
          running ? '후원 중' : distNeeded ? '후원 분배 필요' : '');
    }
    if (node('value')) node('value').textContent = amountText;
    if (node('finish')) node('finish').disabled = !!s.busy || !!value?.finishLocked;

    renderCard(s, value, running, distNeeded, knownTotal, amountText);
    syncReview(s, value);
    document.dispatchEvent(new Event('native-party-donation-state'));
  }

  function renderCard(s, value, running, distNeeded, knownTotal, amountText) {
    reviewArea.replaceChildren();
    if (s.error) {
      reviewArea.hidden = false;
      reviewArea.appendChild(domEl('p', { className: 'party-dist-error', text: s.error, attrs: { role: 'status' } }));
      return;
    }
    if (value?.startLocked && value.donationDisplayStatus === 'OFF') {
      reviewArea.hidden = false;
      reviewArea.appendChild(domEl('p', { text: '이미 시작을 요청했습니다. 치지직 상태를 먼저 확인해 주세요.', attrs: { role: 'status' } }));
      return;
    }
    if (running) {
      reviewArea.hidden = false;
      const locked = !!value?.finishLocked;
      const card = domEl('div', { className: 'party-live-card' },
        domEl('div', { className: 'party-live-card-info' },
          domEl('span', { className: 'party-live-card-status' },
            domEl('span', { className: 'party-live-dot' }),
            s.busy ? '처리 중...' : locked ? '종료 확인 중' : '후원 중'
          ),
          domEl('span', { className: 'party-live-card-amount' },
            amountText,
            knownTotal ? domEl('small', { text: ' 치즈' }) : null
          )
        ),
        domEl('button', {
          type: 'button',
          className: 'party-live-card-btn is-end',
          text: '후원 종료',
          disabled: !!s.busy || locked,
          on: { click: () => void triggerFinishDonation() }
        })
      );
      reviewArea.appendChild(card);
      return;
    }
    if (distNeeded) {
      reviewArea.hidden = false;
      const locked = !!value?.confirmLocked;
      const card = domEl('div', { className: 'party-live-card is-dist' },
        domEl('div', { className: 'party-live-card-info' },
          domEl('span', { className: 'party-live-card-status' },
            domEl('span', { className: 'party-live-dot' }),
            locked ? '분배 확정 확인 중' : '후원 분배 필요'
          ),
          domEl('span', { className: 'party-live-card-amount' },
            knownTotal ? amountText : '금액 확인 중',
            knownTotal ? domEl('small', { text: ' 치즈' }) : null
          )
        ),
        domEl('button', {
          type: 'button',
          className: 'party-live-card-btn is-primary',
          text: '분배 설정 열기',
          disabled: !!s.busy,
          on: { click: () => openDistModal() }
        })
      );
      reviewArea.appendChild(card);
      return;
    }
    if (s.busy) {
      reviewArea.hidden = false;
      reviewArea.appendChild(domEl('p', { text: '치지직 응답 확인 중', attrs: { role: 'status' } }));
      return;
    }
    reviewArea.hidden = true;
  }

  function choicesFor(r) {
    return [...r.choices.entries()].sort(([a], [b]) => a - b).map(([rank, recipientNo]) => ({ rank, recipientNo }));
  }

  function candidateId(quote, item) {
    return quote.mode === 'SOLO_PLAY' ? item.partyDonationParticipantNo : item.partyDonationTeamNo;
  }

  function candidatesOf(quote) {
    return quote.mode === 'SOLO_PLAY' ? (quote.participantList ?? []) : (quote.teamList ?? []);
  }

  function firstEmptyRank(r) {
    const slot = r.quote?.distributionInfoList?.find(s => !r.choices.has(s.rank));
    return slot ? slot.rank : null;
  }

  function assignCandidate(r, rank, id) {
    if (!sameReview(r) || r.busy || r.scope.busy) return;
    let prevRank = null;
    for (const [rk, val] of r.choices.entries()) {
      if (val === id) prevRank = rk;
    }
    const existing = r.choices.get(rank);
    if (prevRank !== null && prevRank !== rank) {
      if (existing !== undefined) r.choices.set(prevRank, existing);
      else r.choices.delete(prevRank);
    }
    r.choices.set(rank, id);
    r.preview = null;
    r.error = '';
    pickedId = null;
    renderModal();
    if (r.quote?.mode === 'TEAM_PLAY' && r.choices.size === r.quote.distributionInfoList.length) {
      void fetchPreviewSilent(r);
    }
  }

  function unassignCandidate(r, id) {
    if (!sameReview(r) || r.busy || r.scope.busy) return;
    for (const [rk, val] of r.choices.entries()) {
      if (val === id) r.choices.delete(rk);
    }
    if (pickedId === id) pickedId = null;
    r.preview = null;
    r.error = '';
    renderModal();
  }

  async function fetchPreviewSilent(r) {
    if (!sameReview(r) || !r.quote || r.choices.size !== r.quote.distributionInfoList.length) return null;
    const seq = ++previewSeq;
    try {
      const response = await chzzkApi.previewNativePartyDonation(r.scope.channel, r.scope.partyNo, r.setting, choicesFor(r));
      const data = await response.json();
      if (!sameReview(r) || seq !== previewSeq) return null;
      if (!response.ok || !Array.isArray(data.rows) || typeof data.digest !== 'string') {
        throw new Error(data.message || '분배 금액을 확인하지 못했습니다.');
      }
      r.preview = data;
      r.error = '';
      renderModal();
      return data;
    } catch (error) {
      if (sameReview(r) && seq === previewSeq) {
        r.error = error.message;
        renderModal();
      }
      return null;
    }
  }

  function renderChip(r, quote, cand, inSlotRank = null) {
    const id = candidateId(quote, cand);
    const solo = quote.mode === 'SOLO_PLAY';
    const name = (solo ? cand.channelName : cand.name) || (solo ? '참여자' : '팀');
    const chip = document.createElement('div');
    chip.className = 'party-dist-chip' + (pickedId === id ? ' is-picked' : '');
    chip.draggable = !r.busy && !r.scope.busy;
    chip.tabIndex = 0;

    if (solo) {
      const imgUrl = typeof safeHttpUrl === 'function' ? safeHttpUrl(cand.channelImageUrl || '') : '';
      if (imgUrl) {
        chip.appendChild(domEl('img', { src: imgUrl, alt: name, className: 'party-dist-chip-avatar' }));
      } else {
        chip.appendChild(domEl('span', { className: 'party-dist-chip-avatar', text: name.slice(0, 1) }));
      }
      chip.appendChild(domEl('span', { text: name }));
      if (cand.channelId === r.scope.channel) {
        chip.appendChild(domEl('span', { className: 'party-dist-chip-sub', text: '방장' }));
      }
    } else {
      chip.appendChild(domEl('span', { text: name }));
    }

    if (inSlotRank !== null) {
      chip.appendChild(domEl('button', {
        type: 'button',
        className: 'party-dist-chip-remove',
        text: '×',
        title: '배정 해제',
        on: { click: e => { e.stopPropagation(); unassignCandidate(r, id); } }
      }));
    }

    chip.addEventListener('dragstart', e => {
      draggedId = id;
      pickedId = id;
      e.dataTransfer?.setData('text/plain', String(id));
    });
    chip.addEventListener('dragend', () => {
      draggedId = null;
      modal?.querySelectorAll('.is-drop-target').forEach(el => el.classList.remove('is-drop-target'));
    });
    chip.addEventListener('click', e => {
      e.stopPropagation();
      if (inSlotRank !== null) {
        if (pickedId !== null && pickedId !== id) {
          assignCandidate(r, inSlotRank, pickedId);
        } else {
          pickedId = pickedId === id ? null : id;
          renderModal();
        }
        return;
      }
      const emptyRank = firstEmptyRank(r);
      if (emptyRank !== null && pickedId === null) {
        assignCandidate(r, emptyRank, id);
      } else {
        pickedId = pickedId === id ? null : id;
        renderModal();
      }
    });
    return chip;
  }

  function renderModal() {
    if (!modal || !modalBody || !modalFooter) return;
    const r = review;
    modalBody.replaceChildren();
    modalFooter.replaceChildren();
    if (!r || !sameReview(r)) {
      closeDistModal();
      return;
    }

    if (r.state === 'DISTRIBUTION_CONFIRMED') {
      modalTitle.textContent = '파티 후원 분배 완료';
      const result = r.result;
      if (!result) {
        modalSummary.replaceChildren();
        modalBody.appendChild(domEl('p', { className: 'party-dist-hint', text: r.busy ? '확정된 분배 결과를 불러오는 중...' : '분배 결과를 불러오지 못했습니다.' }));
        modalFooter.append(
          domEl('button', { type: 'button', className: 'party-secondary-button', text: '다시 불러오기', disabled: r.busy, on: { click: () => void getResult(r) } }),
          domEl('button', { type: 'button', className: 'party-primary-button', text: '확인', on: { click: () => closeDistModal() } })
        );
        return;
      }
      const distributable = Number.isSafeInteger(result.totalAmount) && Number.isSafeInteger(result.hostRewardAmount)
        ? Math.max(0, result.totalAmount - result.hostRewardAmount) : null;
      modalSummary.replaceChildren(
        domEl('span', { className: 'party-dist-summary-main' }, '총 ', domEl('strong', { text: cheese(result.totalAmount) })),
        domEl('span', { className: 'party-dist-summary-sub', text: '수고비 ' + cheese(result.hostRewardAmount) + (distributable !== null ? ' · 분배 ' + cheese(distributable) : '') })
      );
      modalBody.appendChild(domEl('div', { className: 'party-dist-done-hero' },
        domEl('strong', { text: '✅ 치즈 분배가 확정되었습니다' }),
        domEl('span', { text: '아래 최종 내역대로 각 참여자에게 분배됩니다.' })
      ));

      const receipt = domEl('div', { className: 'party-dist-receipt' });
      const solo = result.soloPlayResult?.participantList ?? [];
      const teams = result.teamPlayResult?.teamResultList ?? [];
      solo.forEach(person => {
        const label = (person.rank ? person.rank + '등 · ' : '') + (person.channelName || '참여자');
        receipt.appendChild(domEl('div', { className: 'party-dist-receipt-row' },
          domEl('div', { className: 'party-dist-receipt-head' },
            domEl('span', { text: label }),
            domEl('span', { className: 'party-dist-slot-amount', text: cheese(person.distributedAmount) })
          )
        ));
      });
      teams.forEach(team => {
        const members = team.participantList ?? [];
        const teamSum = members.reduce((acc, p) => acc + (Number.isSafeInteger(p.distributedAmount) ? p.distributedAmount : 0), 0);
        const breakdown = domEl('div', { className: 'party-dist-team-breakdown' },
          ...members.map(p => domEl('div', { className: 'party-dist-team-member' },
            domEl('span', { text: '• ' + (p.channelName || '참여자') }),
            domEl('strong', { text: cheese(p.distributedAmount) })
          ))
        );
        receipt.appendChild(domEl('div', { className: 'party-dist-receipt-row' },
          domEl('div', { className: 'party-dist-receipt-head' },
            domEl('span', { text: (team.rank ? team.rank + '등 · ' : '') + (team.teamName || '팀') }),
            domEl('span', { className: 'party-dist-slot-amount', text: cheese(teamSum) })
          ),
          breakdown
        ));
      });
      modalBody.appendChild(receipt);
      modalFooter.appendChild(domEl('button', {
        type: 'button', className: 'party-primary-button', text: '확인',
        on: { click: () => closeDistModal() }
      }));
      return;
    }

    // DISTRIBUTION_REQUIRED
    modalTitle.textContent = '파티 후원 분배';
    if (r.error) modalBody.appendChild(domEl('p', { className: 'party-dist-error', text: r.error, attrs: { role: 'status' } }));

    const quote = r.quote;
    if (r.scope.status.confirmLocked || quote?.confirmationLocked) {
      modalSummary.replaceChildren();
      modalBody.appendChild(domEl('p', {
        className: 'party-dist-hint',
        text: '이 후원 건에는 이미 분배 확정을 요청했습니다. 확정 요청을 다시 보내지 않고 결과만 확인할 수 있어요.',
        attrs: { role: 'status' }
      }));
      modalFooter.appendChild(domEl('button', { type: 'button', className: 'party-secondary-button', text: '닫기', on: { click: () => closeDistModal() } }));
      return;
    }

    if (!quote) {
      modalSummary.replaceChildren();
      modalBody.appendChild(domEl('p', { className: 'party-dist-hint', text: r.busy ? '분배 정보를 불러오는 중...' : '분배 정보를 불러오지 못했습니다.' }));
      modalFooter.append(
        domEl('button', { type: 'button', className: 'party-secondary-button', text: '닫기', on: { click: () => closeDistModal() } }),
        !r.busy ? domEl('button', { type: 'button', className: 'party-primary-button', text: '다시 불러오기', on: { click: () => void getQuote(r) } }) : null
      );
      return;
    }

    const solo = quote.mode === 'SOLO_PLAY';
    const distributable = Number.isSafeInteger(quote.totalDonationAmount) && Number.isSafeInteger(quote.hostRewardAmount)
      ? Math.max(0, quote.totalDonationAmount - quote.hostRewardAmount) : null;
    modalSummary.replaceChildren(
      domEl('span', { className: 'party-dist-summary-main' }, '총 ', domEl('strong', { text: cheese(quote.totalDonationAmount) })),
      domEl('span', { className: 'party-dist-summary-sub', text: '수고비 ' + cheese(quote.hostRewardAmount) + (distributable !== null ? ' · 분배 ' + cheese(distributable) : '') })
    );

    modalBody.appendChild(domEl('p', {
      className: 'party-dist-hint',
      text: solo
        ? '참여자를 순위 칸으로 끌어다 놓거나 클릭해서 배정해 주세요.'
        : '팀을 순위 칸으로 끌어다 놓거나 클릭하면 팀원별 예상 치즈가 표시됩니다.'
    }));

    const allCandidates = candidatesOf(quote);
    const assignedIds = new Set(r.choices.values());
    const unassigned = allCandidates.filter(c => !assignedIds.has(candidateId(quote, c)));

    const pool = domEl('div', { className: 'party-dist-pool' },
      domEl('div', { className: 'party-dist-pool-head' },
        domEl('span', { text: (solo ? '미배정 참여자' : '미배정 팀') + ' (' + unassigned.length + ')' }),
        domEl('span', { text: pickedId !== null ? '순위 칸을 눌러 배치' : '클릭 또는 드래그' })
      )
    );
    const chipWrap = domEl('div', { className: 'party-dist-chip-list' });
    if (unassigned.length === 0) {
      chipWrap.appendChild(domEl('span', { className: 'party-dist-empty', text: '모든 후보가 배정되었습니다.' }));
    } else {
      unassigned.forEach(c => chipWrap.appendChild(renderChip(r, quote, c, null)));
    }
    pool.appendChild(chipWrap);
    pool.addEventListener('dragover', e => { e.preventDefault(); pool.classList.add('is-drop-target'); });
    pool.addEventListener('dragleave', () => pool.classList.remove('is-drop-target'));
    pool.addEventListener('drop', e => {
      e.preventDefault();
      pool.classList.remove('is-drop-target');
      const id = draggedId ?? Number(e.dataTransfer?.getData('text/plain'));
      if (id) unassignCandidate(r, id);
    });
    modalBody.appendChild(pool);

    const previewByRank = new Map((r.preview?.rows ?? []).map(row => [row.rank, row]));
    const slotsWrap = domEl('div', { className: 'party-dist-slots' });
    quote.distributionInfoList.forEach((slot, idx) => {
      const card = domEl('div', { className: 'party-dist-slot-card' + (idx === 0 ? ' is-first' : '') });
      card.appendChild(domEl('div', { className: 'party-dist-slot-top' },
        domEl('span', { className: 'party-dist-slot-rank' },
          domEl('span', { className: 'party-dist-rank-pill', text: slot.rank + '등' }),
          domEl('span', { text: slot.rankName || (slot.rank + '등') })
        ),
        domEl('span', { className: 'party-dist-slot-amount', text: cheese(slot.distributionAmount) })
      ));

      const assignedId = r.choices.get(slot.rank);
      const assignedCand = allCandidates.find(c => candidateId(quote, c) === assignedId);
      const dropZone = domEl('div', { className: 'party-dist-slot-drop' + (assignedCand ? ' is-filled' : '') });
      if (assignedCand) {
        dropZone.appendChild(renderChip(r, quote, assignedCand, slot.rank));
      } else {
        dropZone.appendChild(domEl('span', {
          className: 'party-dist-slot-placeholder',
          text: pickedId !== null ? '여기를 눌러 배정' : (solo ? '참여자를 끌어다 놓거나 클릭' : '팀을 끌어다 놓거나 클릭')
        }));
      }
      card.appendChild(dropZone);

      if (!solo && assignedCand) {
        const pRow = previewByRank.get(slot.rank);
        if (pRow?.participants?.length) {
          card.appendChild(domEl('div', { className: 'party-dist-team-breakdown' },
            ...pRow.participants.map(p => domEl('div', { className: 'party-dist-team-member' },
              domEl('span', { text: '• ' + (p.channelName || '참여자') }),
              domEl('strong', { text: cheese(p.distributedAmount) })
            ))
          ));
        }
      }

      card.addEventListener('dragover', e => { e.preventDefault(); card.classList.add('is-drop-target'); });
      card.addEventListener('dragleave', () => card.classList.remove('is-drop-target'));
      card.addEventListener('drop', e => {
        e.preventDefault();
        card.classList.remove('is-drop-target');
        const id = draggedId ?? Number(e.dataTransfer?.getData('text/plain'));
        if (id) assignCandidate(r, slot.rank, id);
      });
      card.addEventListener('click', () => {
        if (pickedId !== null) assignCandidate(r, slot.rank, pickedId);
      });
      slotsWrap.appendChild(card);
    });
    modalBody.appendChild(slotsWrap);

    const ready = r.choices.size === quote.distributionInfoList.length;
    modalFooter.append(
      domEl('button', { type: 'button', className: 'party-secondary-button', text: '닫기', disabled: r.busy, on: { click: () => closeDistModal() } }),
      domEl('button', {
        type: 'button',
        className: 'party-primary-button',
        text: r.busy ? '확인 중...' : '분배 확정하기',
        disabled: r.busy || !!r.scope.busy || !ready,
        on: { click: () => void requestConfirmDistribution(r) }
      })
    );
  }

  function openDistModal() {
    if (!modal || !review || !sameReview(review)) return;
    pickedId = null;
    closeDistConfirm();
    renderModal();
    if (!modal.open) modal.showModal();
    if (review.state === 'DISTRIBUTION_REQUIRED' && !review.quote && !review.busy && !review.scope.status.confirmLocked) {
      void getQuote(review);
    }
  }

  async function loadReview(r, request, apply) {
    if (!sameReview(r) || r.busy || r.scope.busy) return;
    r.busy = true;
    r.error = '';
    if (modal?.open) renderModal();
    try {
      const response = await request(r.scope);
      const data = await response.json();
      if (sameReview(r)) apply(data, response.ok);
    } catch (error) {
      if (sameReview(r)) r.error = error.message;
    } finally {
      r.busy = false;
      if (sameReview(r) && modal?.open) renderModal();
    }
  }

  function getQuote(r) {
    return loadReview(r, s => chzzkApi.getNativePartyDonationQuote(s.channel, s.partyNo, r.setting), (quote, ok) => {
      if (!ok || quote.partyDonationSettingNo !== r.setting || !Array.isArray(quote.distributionInfoList)) {
        throw new Error(quote.message || '분배 견적을 확인하지 못했습니다.');
      }
      r.quote = quote;
      if (quote.distributionMode === 'SAME_FOR_ALL') {
        if (quote.mode === 'SOLO_PLAY') {
          const participants = (quote.participantList ?? []).slice().sort((a, b) =>
            Number(b.channelId === r.scope.channel) - Number(a.channelId === r.scope.channel) ||
            (a.channelName || '').localeCompare(b.channelName || '', 'ko', { numeric: true }));
          quote.distributionInfoList.forEach((slot, index) => {
            if (participants[index]) r.choices.set(slot.rank, participants[index].partyDonationParticipantNo);
          });
        } else {
          const teams = quote.teamList ?? [];
          quote.distributionInfoList.forEach((slot, index) => {
            if (teams[index]) r.choices.set(slot.rank, teams[index].partyDonationTeamNo);
          });
          if (r.choices.size === quote.distributionInfoList.length) void fetchPreviewSilent(r);
        }
      }
    });
  }

  function getResult(r) {
    return loadReview(r, s => chzzkApi.getNativePartyDonationResult(s.channel, s.partyNo, r.setting), (value, ok) => {
      if (!ok) throw new Error(value.message || '분배 결과를 확인하지 못했습니다.');
      r.result = value;
    });
  }

  async function requestConfirmDistribution(r) {
    if (!sameReview(r) || r.busy || r.scope.busy || r.scope.status.confirmLocked || r.quote?.confirmationLocked) return;
    if (r.choices.size !== r.quote?.distributionInfoList?.length) return;
    let draft = r.preview;
    if (!draft) {
      r.busy = true;
      r.error = '';
      renderModal();
      draft = await fetchPreviewSilent(r);
      r.busy = false;
      if (!sameReview(r)) return;
      renderModal();
      if (!draft) return;
    }
    if (!confirmOverlay || !confirmOk || !confirmCancel) return;
    confirmSub.textContent = '총 ' + cheese(draft.totalDonationAmount) + ' (수고비 ' + cheese(draft.hostRewardAmount) + ') · 확정 후 되돌릴 수 없습니다.';
    confirmOverlay.classList.remove('hidden');
    confirmCancel.focus();

    confirmOk.onclick = async () => {
      closeDistConfirm();
      if (!sameReview(r) || r.preview !== draft || r.scope.busy || r.scope.status.confirmLocked) return;
      const s = r.scope;
      const choices = choicesFor(r);
      r.busy = true;
      renderModal();
      try {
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
          openDistModal();
        } else {
          r.preview = null;
        }
      } finally {
        r.busy = false;
        if (current(s) && modal?.open) renderModal();
      }
    };
  }

  modalClose?.addEventListener('click', closeDistModal);
  confirmCancel?.addEventListener('click', closeDistConfirm);
  confirmCloseX?.addEventListener('click', closeDistConfirm);
  confirmOverlay?.addEventListener('click', e => { if (e.target === confirmOverlay) closeDistConfirm(); });

  function syncReview(s, value) {
    const state = value?.donationDisplayStatus;
    if (!s || (state !== 'DISTRIBUTION_REQUIRED' && state !== 'DISTRIBUTION_CONFIRMED')) {
      if (review) {
        review = null;
        closeDistModal();
      }
      return;
    }
    const setting = value.partyDonationSettingNo;
    if (review?.scope === s && review.setting === setting && review.state === state) {
      if (value.confirmLocked && !review.lockShown) {
        review.lockShown = true;
        if (modal?.open) renderModal();
      }
      return;
    }
    review = { scope: s, setting, state, choices: new Map(), quote: null, preview: null, result: null, error: '', busy: false };
    if (modal?.open) renderModal();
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
          if (review.state === 'DISTRIBUTION_CONFIRMED' && modal?.open) void getResult(review);
          else if (review.state === 'DISTRIBUTION_REQUIRED' && !review.quote && !s.status.confirmLocked) void getQuote(review);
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
  async function triggerFinishDonation() {
    const s = scope;
    if (!fresh(s) || !isRunning(s.status) || s.status.finishLocked || s.busy || finishConfirming) return;
    const no = s.status.partyDonationSettingNo;
    finishConfirming = true;
    try {
      const accepted = await showConfirmModal({
        title: '파티 후원 종료', message: '후원만 종료할까요? 파티는 계속됩니다.',
        submessage: s.status.totalDonationAmount > 0
          ? '종료 후 모인 ' + cheese(s.status.totalDonationAmount) + '의 수령자를 배정하는 화면이 열립니다.'
          : '모인 후원금이 없어 분배 없이 바로 종료됩니다.',
        confirmText: '후원 종료', cancelText: '취소', danger: true
      });
      if (!accepted || !fresh(s) || !isRunning(s.status) || s.status.partyDonationSettingNo !== no || s.status.finishLocked || s.busy) return;
      const done = await commit(s, () => chzzkApi.finishNativePartyDonation(s.channel, s.partyNo, no),
        value => value?.donationDisplayStatus === 'OFF' ||
          (value?.donationDisplayStatus === 'DISTRIBUTION_REQUIRED' && value.partyDonationSettingNo === no),
        value => value.donationDisplayStatus === 'OFF' ? '파티 후원을 종료했습니다.' : '파티 후원을 종료했습니다. 이제 분배를 확인해 주세요.');
      if (done && current(s) && s.status?.donationDisplayStatus === 'DISTRIBUTION_REQUIRED') {
        openDistModal();
      }
    } finally {
      finishConfirming = false;
    }
  }
  node('finish')?.addEventListener('click', () => void triggerFinishDonation());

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
    if (!party || !channel || !partyPageVisible()) {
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
