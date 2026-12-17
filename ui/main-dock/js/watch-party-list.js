(() => {
  const select = document.getElementById('select-watch-party');
  const trigger = document.getElementById('watch-party-trigger');
  const list = document.getElementById('watch-party-list');
  const viewerNotice = document.getElementById('watch-party-viewer-notice');
  if (!select || !trigger || !list) return;
  const descriptions = {
    live:'지금 방송 중인 실시간 콘텐츠입니다.',
    scheduled:'아직 시작하지 않은 실시간 콘텐츠입니다.',
    plus:'추가 기능과 콘텐츠별 방송 규정이 적용되는 같이보기입니다.',
    memberOnly:'네이버플러스 멤버십 또는 치지직 치트키 이용자는 영상 시청 가능, 그 외 시청자는 라디오 모드만 이용 가능',
    memberPreferred:'네이버 멤버십 이용자에게 혜택이 있는 콘텐츠입니다.',
    drm:'저작권 보호가 적용되어 녹화나 화면 캡처가 제한될 수 있습니다.',
    prime:'별도 구매나 이용권이 필요할 수 있는 콘텐츠입니다.'
  };
  function badge(parent, label, kind) {
    const span = document.createElement('span');
    span.className = 'watch-party-badge ' + kind;
    span.textContent = label;
    span.title = descriptions[kind];
    parent.append(span);
  }
  function updateViewerNotice() {
    if (!viewerNotice) return;
    const selectedNo = select.value;
    const selected = selectedNo && (availableWatchParties.find(party => String(party.watchPartyNo) === selectedNo) ||
      (String(activeWatchParty?.watchPartyNo ?? '') === selectedNo ? activeWatchParty : null));
    const limited = selected?.membershipBenefitType === 'MEMBER_ONLY';
    viewerNotice.hidden = !limited;
    if (limited) trigger.setAttribute('aria-describedby', viewerNotice.id);
    else trigger.removeAttribute('aria-describedby');
  }
  window.updateWatchPartyViewerNotice = updateViewerNotice;

  let renderedValue;
  function render(force = true) {
    updateViewerNotice();
    trigger.textContent = select.selectedOptions[0]?.textContent || '사용 안 함 (일반 방송)';
    trigger.disabled = select.disabled;
    if (list.classList.contains('hidden') || (!force && renderedValue === select.value)) return;
    renderedValue = select.value;
    const fragment = document.createDocumentFragment();
    const scrollTop = document.getElementById('watch-party-programs')?.scrollTop || 0;
    const programs = document.createElement('div');
    programs.id = 'watch-party-programs';
    programs.className = 'watch-party-programs';
    programs.setAttribute('role','group');
    programs.setAttribute('aria-label','같이보기 콘텐츠');
    for (const option of select.options) {
      const party = availableWatchParties.find(item => String(item.watchPartyNo) === option.value);
      const row = document.createElement('button');
      row.type = 'button'; row.className = 'watch-party-option'; row.dataset.value = option.value;
      row.setAttribute('role','option'); row.setAttribute('aria-selected',String(option.selected));
      row.disabled = option.disabled;
      const title = document.createElement('span'); title.className = 'watch-party-title';
      title.textContent = party?.watchPartyTitle || option.textContent; row.append(title);
      if (option.value === '') {
        row.classList.add('watch-party-normal');
        const hint = document.createElement('span');
        hint.className = 'watch-party-normal-hint';
        hint.textContent = option.selected ? '선택됨' : '같이보기 끄기';
        row.append(hint);
        fragment.append(row);
      } else {
        const badges = document.createElement('span'); badges.className = 'watch-party-badges';
        if (party?.contentType === 'LIVE') badge(badges,party.selectable ? '라이브' : '라이브 예정',party.selectable ? 'live' : 'scheduled');
        if (party?.watchPartyType === 'RS') badge(badges,'같이보기+','plus');
        if (party?.membershipBenefitType === 'MEMBER_ONLY') badge(badges,'네이버 멤버십','memberOnly');
        if (party?.membershipBenefitType === 'MEMBER_PREFERRED') badge(badges,'네이버 멤버십','memberPreferred');
        if (party?.drm) badge(badges,'DRM','drm');
        if (party?.paidProductInfo) badge(badges,'프라임','prime');
        row.append(badges);
        programs.append(row);
      }
      row.addEventListener('pointerenter',() => window.setWatchPartyListHover(option.value));
      row.addEventListener('focus',() => window.setWatchPartyListHover(option.value));
      row.addEventListener('click',() => { select.value = option.value; select.dispatchEvent(new Event('change',{bubbles:true})); window.setWatchPartyListOpen(false); trigger.focus(); });
    }
    if (programs.childElementCount) fragment.append(programs);
    list.replaceChildren(fragment);
    if (scrollTop) programs.scrollTop = scrollTop;
    window.setWatchPartyListHover(list.dataset.hover || '');
  }
  window.setWatchPartyListHover = value => {
    list.dataset.hover = value;
    if (list.classList.contains('hidden')) return;
    for (const row of list.querySelectorAll('.watch-party-option')) row.classList.toggle('is-hover', row.dataset.value === value && value !== '');
  };
  window.setWatchPartyListOpen = open => {
    open = open && !select.disabled;
    const wasClosed = list.classList.contains('hidden');
    list.classList.toggle('hidden',!open);
    trigger.setAttribute('aria-expanded',String(open));
    render(wasClosed);
  };
  trigger.addEventListener('click',() => { if (select.disabled) return; select.dispatchEvent(new Event('focus')); window.setWatchPartyListOpen(list.classList.contains('hidden')); });
  trigger.addEventListener('keydown',event => { if (event.key === 'ArrowDown') { event.preventDefault(); window.setWatchPartyListOpen(true); list.querySelector('button:not(:disabled)')?.focus(); } });
  list.addEventListener('keydown',event => {
    const rows = Array.from(list.querySelectorAll('button:not(:disabled)'));
    const index = rows.indexOf(document.activeElement);
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); rows[Math.max(0,Math.min(rows.length-1,index+(event.key === 'ArrowDown' ? 1 : -1)))]?.focus(); }
    if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); window.setWatchPartyListOpen(false); trigger.focus(); }
  });
  list.addEventListener('pointerleave',() => window.setWatchPartyListHover(''));
  document.addEventListener('click',event => { if (!list.classList.contains('hidden') && !list.contains(event.target) && event.target !== trigger) window.setWatchPartyListOpen(false); });
  select.addEventListener('change', () => render());
  new MutationObserver(() => render()).observe(select,{childList:true,subtree:true,attributes:true,attributeFilter:['disabled']});
  render();
})();
