// 마이페이지 안에서만 채널·이력 응답을 공유한다. 수익과 표시 권한은 월을 바꿀 때도 버린다.
(() => {
  const modal = document.getElementById('modal-mypage');
  if (!modal) return;
  const card = document.getElementById('mypage-modal-card');
  const panel = document.getElementById('mypage-modal-body');
  const avatar = document.getElementById('mypage-avatar');
  const tabs = [...card.querySelectorAll('[role=tab]')];
  const refresh = card.querySelector('[data-act=refresh]');
  const grades = { ROOKIE: '루키', PRO: '프로', CHALLENGER: '챌린저', PARTNER: '파트너' };
  const statuses = { NONE: '미정산', WAITING: '정산 대기 중', IN_PROGRESS: '정산 진행 중', SETTLED: '정산 완료' };
  const fields = [
    ['total', '총 후원액', 'totalRevenue', '원'],
    ['settlement', '정산 예정액', 'totalSettlement', '원'],
    ['count', '후원 건수', 'donationCount', '건']
  ];
  const paths = {
    refresh: 'M20 5v6h-6M19.2 10a7.5 7.5 0 1 0-.6 5.6',
    out: 'M7 17 17 7M7 7h10v10',
    help: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M9.6 9a2.5 2.5 0 1 1 3.6 2.2 2.3 2.3 0 0 0-1.2 2.1M12 16.9h.01',
    eye: 'M2 12s3.8-7 10-7 10 7 10 7-3.8 7-10 7S2 12 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
    eyeoff: 'M3 3l18 18M9 5.4A9.4 9.4 0 0 1 12 5c6 0 10 7 10 7a21 21 0 0 1-3.4 4.3m-3 2A9.4 9.4 0 0 1 12 19C6 19 2 12 2 12a24 24 0 0 1 3.7-4.5M9.8 9.8a3.1 3.1 0 0 0 4.4 4.4',
    left: 'm15 6-6 6 6 6', right: 'm9 6 6 6-6 6',
    ok: 'm5 12 5 5 9-10', wait: 'M20 12a8 8 0 1 1-16 0 8 8 0 1 1 16 0M12 8v4l3 2',
    error: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 7v6m0 3h.01',
    loader: 'M12 3a9 9 0 1 1-9 9'
  };
  let view;

  function icon(name, size = 14) {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    const path = document.createElementNS(svg.namespaceURI, 'path');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', size);
    svg.setAttribute('height', size);
    svg.setAttribute('aria-hidden', 'true');
    if (name === 'loader') svg.classList.add('mp-spin');
    path.setAttribute('d', paths[name]);
    svg.append(path);
    return svg;
  }

  const button = (act, className, ...children) =>
    domEl('button', { type: 'button', className, dataset: { act } }, ...children);
  const block = (className, ...children) => domEl('div', { className }, ...children);
  const text = (tag, value) => domEl(tag, { text: value });
  const currentMonth = () => {
    const now = new Date();
    return now.getFullYear() * 12 + now.getMonth();
  };
  const monthLabel = month => `${Math.floor(month / 12)}년 ${month % 12 + 1}월`;
  const monthKey = month => String(Math.floor(month / 12)) + String(month % 12 + 1).padStart(2, '0');
  const dateLabel = value => String(value || '').slice(0, 10).replaceAll('-', '.');
  const current = owner => owner === view && owner.channel === userChannelId;
  const activeTab = () => tabs.find(tab => tab.dataset.tab === view.tab);

  function notice(label, type = 'error', note = '') {
    const retry = type === 'error';
    return domEl('div', { className: 'mp-empty' + (retry ? ' mp-iserror' : ''), attrs: { role: 'status' } },
      icon(type, 21), text('b', label), note && text('span', note),
      retry && button('retry', 'mp-retry', icon('refresh'), '다시 시도'));
  }

  function renderHeader() {
    const grade = document.getElementById('mypage-grade');
    const date = document.getElementById('mypage-joined');
    const key = view?.profile?.grade;
    grade.hidden = !Object.hasOwn(grades, key);
    grade.className = grade.hidden ? '' : 'mp-grade mp-' + key.toLowerCase();
    grade.textContent = grade.hidden ? '' : grades[key];
    date.hidden = !view?.profile?.joinedDate;
    date.textContent = date.hidden ? '' : '스튜디오 가입 ' + dateLabel(view.profile.joinedDate);
  }

  function channelContent(data) {
    if (!data) return [notice('채널 정보를 불러오지 못했어요.')];
    const stats = data.summary;
    const hours = value => Number.isFinite(value) ? Math.floor(value / 3600) : null;
    const metrics = [
      ['구독자', stats?.subscriberCount, '명'],
      ['팔로워', stats?.followerCount, '명'],
      ['총 방송', hours(stats?.totalLiveDurationSeconds), '시간']
    ];
    const wide = metrics.some(([,value]) => value >= 10000);
    const chart = domEl('dl', { className: 'mp-metrics' + (wide ? ' mp-wide' : '') },
      metrics.map(([name, value, unit]) => block('', text('dt', name),
        domEl('dd', {}, Number.isFinite(value) ? [value.toLocaleString('ko-KR'), text('small', unit)] : '—'))));
    const parts = [chart];
    let error = '';
    if (!Object.hasOwn(grades, data.grade)) {
      error = '등급 정보를 불러오지 못했어요.';
    } else if (data.grade !== 'ROOKIE') {
      parts.push(button('studio', 'mp-direction',
        data.grade === 'PRO' ? '챌린저 전환 조건 확인' : '등급별 전환 조건 확인', icon('out', 16)));
    } else {
      const q = data.proQualification;
      const goals = [
        ['팔로워', q?.numberOfFollowers, 150, '명'],
        ['총 시청자', q?.numberOfViewers, 500, '명'],
        ['라이브 시간', q?.minutesOfLiveStreamingTime, 1200, '시간']
      ];
      const check = (flag, yes, no, missing) => block('mp-checkrow' + (flag ? '' : ' mp-wait'),
        icon(flag ? 'ok' : 'wait'), flag == null ? missing : flag ? yes : no);
      if (q) {
        parts.push(block('mp-proof',
          block('mp-section-head', '프로 전환 조건', text('small', q.isQualified ? '전환 가능' : q.isQualified == null ? '자격 미확인' : '누적 기준')),
          goals.map(([label, value, max, unit]) => {
            const known = Number.isFinite(value);
            const show = n => unit === '시간' ? Math.floor(n / 60) : n;
            return block('mp-goal', block('mp-row', text('span', label),
              text('b', (known ? show(value) : '—') + ' / ' + show(max) + unit)),
              known && domEl('progress', { attrs: { max, value, 'aria-label': label } }));
          }),
          block('mp-proof',
            check(q.isTwoFactorAuthenticationEnabled, '2단계 인증 완료', '2단계 인증 필요', '2단계 인증 미확인'),
            check(q.isCpAvailable, '수익 창출 가능', '수익 창출 조건 확인', '수익 창출 상태 미확인'))));
      }
      if (!q || goals.some(([,value]) => !Number.isFinite(value)) ||
          [q?.isQualified, q?.isTwoFactorAuthenticationEnabled, q?.isCpAvailable].some(v => typeof v !== 'boolean')) {
        error = '전환 조건을 모두 불러오지 못했어요.';
      }
    }
    if (metrics.some(([,value]) => !Number.isFinite(value))) {
      error = error ? '채널 정보를 모두 불러오지 못했어요.' : '채널 통계를 모두 불러오지 못했어요.';
    }
    if (error) parts.push(notice(error));
    return parts;
  }

  function historyContent(data) {
    const rows = data?.history;
    if (!Array.isArray(rows)) return [notice('등급 이력을 불러오지 못했어요.')];
    if (!rows.length) return [notice('등급 변경 내역이 없습니다.', 'help')];
    const parts = [
      block('mp-section-head', '등급 변경 내역', text('small', '전체 ' + rows.length + '건')),
      domEl('ol', { className: 'mp-hlist' }, rows.map(row => {
        const earn = row?.isAvailableToEarnProfit;
        return domEl('li', {}, domEl('i', { attrs: { 'aria-hidden': true } }),
          block('', text('b', row?.gradeName || grades[row?.grade] || '등급 미확인'),
            text('small', earn == null ? '수익 창출 여부 미확인' : earn ? '수익 창출 가능' : '수익 창출 불가')),
          text('time', dateLabel(row?.createdDate) || '날짜 미확인'));
      }))
    ];
    if (rows.some(row => !row?.createdDate || (!row.gradeName && !grades[row.grade]) || typeof row.isAvailableToEarnProfit !== 'boolean')) {
      parts.push(notice('이력 일부를 확인하지 못했어요.'));
    }
    return parts;
  }

  function paidDate(value) {
    if (Array.isArray(value)) {
      const [year, month] = value;
      return Number.isInteger(year) && month >= 1 && month <= 12 ? year + '년 ' + month + '월' : '';
    }
    return typeof value === 'string' ? value.trim() : '';
  }

  function revenueContent() {
    const { month, revenue, shown } = view;
    const prev = button('prev', 'mp-square', icon('left', 16));
    const next = button('next', 'mp-square', icon('right', 16));
    prev.setAttribute('aria-label', '이전 달');
    next.setAttribute('aria-label', '다음 달');
    next.disabled = month >= currentMonth();
    const bar = block('mp-month', prev, domEl('b', { text: monthLabel(month), attrs: { 'aria-live': 'polite' } }), next);
    if (revenue === undefined) return [bar, notice('수익을 불러오는 중', 'loader')];
    if (revenue === 'denied') return [bar, notice('수익 조회 권한이 없어요.', 'help', '스튜디오에서 수익 창출 계약을 확인하세요.')];
    if (!revenue) return [bar, notice((month % 12 + 1) + '월 수익을 불러오지 못했어요.')];

    if (revenue === 'empty') return [bar, notice('이달 후원 내역 없음', 'help')];
    const status = Object.hasOwn(statuses, revenue.settlementStatus) ? statuses[revenue.settlementStatus] : '';
    const date = paidDate(revenue.paidSettlementDate);
    const help = button('help', 'mp-how', '후원 수익', text('small', '베타'), icon('help'));
    help.setAttribute('aria-expanded', String(view.help));
    help.setAttribute('aria-controls', 'mypage-help');
    const note = domEl('div', { id: 'mypage-help', className: 'mp-explain',
      text: '금액을 누르면 그 항목만 보여요. 최종 정산액은 스튜디오의 정산 관리에서 확인하세요.' });
    note.hidden = !view.help;
    const available = fields.filter(([, , name]) => Number.isFinite(revenue[name]));
    const allOpen = available.length && shown.size === available.length;
    const all = button('all', 'mp-flat mp-mask-switch', icon(allOpen ? 'eyeoff' : 'eye'), allOpen ? '모두 가리기' : '모두 표시');
    all.disabled = !available.length;
    const rows = fields.map(([key, label, name, unit]) => {
      const value = revenue[name];
      const known = Number.isFinite(value);
      const open = known && shown.has(key);
      const amount = open ? value.toLocaleString('ko-KR') + unit : known ? '••••••' : '미확인';
      const row = button(key, 'mp-cash-row', domEl('span', { className: 'mp-label', text: label }),
        domEl('b', { className: known && !open ? 'mp-mask' : key === 'settlement' && open ? 'mp-open' : '', text: amount }));
      row.disabled = !known;
      row.setAttribute('aria-pressed', String(open));
      row.setAttribute('aria-label', label + (!known ? ' 미확인' : open ? ' ' + amount + ' 가리기' : ' 표시'));
      return row;
    });
    const settled = revenue.settlementStatus === 'SETTLED';
    const parts = [bar, block('mp-row mp-spread', help, all), note, block('mp-cash-list', rows),
      block('mp-assurance', icon(settled ? 'ok' : 'wait'), text('b', status || '정산 상태 미확인'),
        settled && text('time', date ? date + ' 지급' : '지급일 미확인'))];
    if (available.length < fields.length || !status || (settled && !date)) {
      parts.push(notice('일부 수익 내역을 확인하지 못했어요.'));
    }
    return parts;
  }

  function render() {
    const { channel, tab, profile, month, revenue } = view;
    const action = panel.contains(document.activeElement) && document.activeElement.dataset.act;
    const money = tab === 'revenue';
    const waiting = !channel || (money ? revenue === undefined : profile === undefined);
    const label = money ? (month % 12 + 1) + '월 수익' : tab === 'history' ? '이력' : '채널';
    refresh.querySelector('span').textContent = label + ' 새로고침';
    refresh.setAttribute('aria-label', (money ? monthLabel(month) + ' 수익' : label) + ' 새로고침');
    refresh.setAttribute('aria-disabled', String(waiting));
    tabs.forEach(el => {
      const selected = el.dataset.tab === tab;
      el.setAttribute('aria-selected', String(selected));
      el.tabIndex = selected ? 0 : -1;
      el.disabled = !channel;
    });
    card.querySelector('.mp-foot [data-act=studio]').disabled = !channel;
    panel.setAttribute('aria-labelledby', activeTab().id);
    panel.setAttribute('aria-busy', String(waiting));
    if (!channel) panel.replaceChildren(notice('채널을 전환하는 중', 'loader'));
    else if (money) panel.replaceChildren(...revenueContent());
    else if (waiting) panel.replaceChildren(notice(tab === 'history' ? '등급 이력을 불러오는 중' : '채널 정보를 불러오는 중', 'loader'));
    else panel.replaceChildren(...(tab === 'history' ? historyContent(profile) : channelContent(profile)));
    if (action) {
      const replacement = panel.querySelector(`[data-act="${action}"]:not(:disabled)`);
      (replacement || (action === 'next' ? panel.querySelector('[data-act=prev]') : null) || refresh).focus({ preventScroll: true });
    }
  }

  function reportRefresh(owner) {
    if (panel.querySelector('.mp-iserror') || (!owner.profile && owner.tab !== 'revenue')) return;
    const label = owner.tab === 'revenue' ? monthLabel(owner.month) + ' 수익' : owner.tab === 'history' ? '등급 이력' : '채널 정보';
    showToast(label + ' 갱신 완료', 'success');
  }

  async function loadProfile(owner, feedback = false) {
    const tab = owner.tab;
    owner.profile = undefined;
    renderHeader();
    render();
    try {
      const res = await chzzkApi.getMyPage(owner.channel);
      const channel = res.headers?.get('X-ChzzkDock-Channel');
      if (!res.ok || (channel && channel !== owner.channel)) throw new Error();
      const data = await res.json();
      if (data?.channelId !== owner.channel) throw new Error();
      owner.profile = data;
    } catch {
      owner.profile = null;
    }
    if (!current(owner)) return;
    renderHeader();
    if (owner.tab === 'revenue') return;
    render();
    if (feedback && tab === owner.tab && owner.profile && !owner.profile.partial) reportRefresh(owner);
  }

  async function loadMonth(owner, feedback = false) {
    const ym = monthKey(owner.month);
    const request = {};
    owner.request = request;
    owner.revenue = undefined;
    owner.shown.clear();
    owner.help = false;
    render();
    let result;
    try {
      const res = await chzzkApi.getRevenueSummary(ym, owner.channel);
      const channel = res.headers?.get('X-ChzzkDock-Channel');
      const month = res.headers?.get('X-ChzzkDock-YearMonth');
      if ((channel && channel !== owner.channel) || (month && month !== ym)) throw new Error();
      if (res.status === 403) result = 'denied';
      else {
        if (!res.ok) throw new Error();
        const data = await res.json();
        const rows = data?.summaryList;
        if (!Array.isArray(rows) || rows.length > 1 || (rows.length && !rows[0])) throw new Error();
        const item = rows[0];
        if (item && (typeof item !== 'object' || Array.isArray(item))) throw new Error();
        if (item?.yearMonth != null) {
          const stamp = Array.isArray(item.yearMonth) ? item.yearMonth[0] + String(item.yearMonth[1]).padStart(2, '0') : String(item.yearMonth).replace('-', '');
          if (stamp !== ym) throw new Error();
        }
        result = item || 'empty';
      }
    } catch {
      result = null;
    }
    if (!current(owner) || owner.request !== request || owner.tab !== 'revenue') return;
    owner.revenue = result;
    render();
    if (feedback && result && result !== 'denied') reportRefresh(owner);
  }

  function selectTab(tab) {
    if (!view?.channel || view.tab === tab) return;
    view.tab = tab;
    view.request = null;
    view.revenue = undefined;
    view.shown.clear();
    panel.scrollTop = 0;
    if (tab === 'revenue') loadMonth(view);
    else render();
    activeTab().focus({ preventScroll: true });
    if (tab === 'revenue' && !view.notified) {
      view.notified = true;
      openRevenueNoticeModal(() => { if (view) activeTab().focus({ preventScroll: true }); });
      document.querySelector('#modal-custom-confirm:not(.hidden)[data-notice-variant="mypage-revenue"] #confirm-modal-buttons button')?.focus({ preventScroll: true });
    }
  }

  function start(channel) {
    view = { channel, tab: 'channel', month: currentMonth(), shown: new Set() };
    const src = channel && safeHttpUrl(currentChannelAvatarUrl);
    avatar.hidden = !src;
    if (src) avatar.src = src;
    else avatar.removeAttribute('src');
    document.getElementById('mypage-name').textContent = channel ? currentChannelName || '내 채널' : '마이페이지';
    panel.scrollTop = 0;
    if (channel) loadProfile(view);
    else {
      renderHeader();
      render();
    }
    card.querySelector('[data-act=close]').focus({ preventScroll: true });
  }

  window.openMyPageModal = (fromMenu = false) => {
    if (view || !checkLoginGuard('내 채널 마이페이지')) return;
    if (!userChannelId) {
      showToast('채널을 확인한 후 다시 열어 주세요.', 'warn');
      return;
    }
    modal.classList.remove('hidden');
    start(userChannelId);
    view.fromMenu = fromMenu;
  };

  window.myPageAccountChanged = channel => {
    if (view && view.channel !== channel) start(channel);
  };

  window.closeMyPageModal = ({ escape = false, back = false } = {}) => {
    if (!view) return;
    if (escape && view.tab === 'revenue' && view.help) {
      view.help = false;
      render();
      panel.querySelector('[data-act=help]')?.focus({ preventScroll: true });
      return;
    }
    const restoreMenu = view.fromMenu && (escape || back);
    view = null;
    modal.classList.add('hidden');
    panel.replaceChildren();
    avatar.removeAttribute('src');
    document.getElementById('mypage-name').textContent = '';
    renderHeader();
    if (restoreMenu) {
      openMenuDrawer('menu-item-mypage');
    } else {
      document.getElementById('header-live-icon')?.focus({ preventScroll: true });
    }
  };

  card.addEventListener('click', event => {
    const el = event.target.closest('button');
    if (!el || !view || el.disabled) return;
    const action = el.dataset.act;
    if (action === 'close') return closeMyPageModal({ back: true });
    if (!view.channel || !current(view)) return;
    if (el.dataset.tab) return selectTab(el.dataset.tab);
    if (action === 'studio') {
      openExternalUrl('https://studio.chzzk.naver.com/' + encodeURIComponent(view.channel) + '/my', '스튜디오 마이페이지');
      return;
    }
    if (action === 'refresh' || action === 'retry') {
      if (refresh.getAttribute('aria-disabled') === 'true') return;
      if (view.tab === 'revenue') loadMonth(view, true);
      else loadProfile(view, true);
      return;
    }
    if (view.tab !== 'revenue') return;
    if (action === 'prev' || action === 'next') {
      view.month += action === 'prev' ? -1 : 1;
      loadMonth(view);
      return;
    }
    if (action === 'help') view.help = !view.help;
    else if (action === 'all') {
      const rows = panel.querySelectorAll('.mp-cash-row:enabled');
      if (view.shown.size === rows.length) view.shown.clear();
      else rows.forEach(row => view.shown.add(row.dataset.act));
    } else if (fields.some(([key]) => key === action)) {
      if (!view.shown.delete(action)) view.shown.add(action);
    } else return;
    render();
  });

  function loopTab(event, first, last) {
    if (event.target !== (event.shiftKey ? first : last)) return;
    event.preventDefault();
    (event.shiftKey ? last : first).focus();
  }

  document.getElementById('modal-custom-confirm')?.addEventListener('keydown', event => {
    const dialog = event.currentTarget;
    if (event.key !== 'Tab' || dialog.dataset.noticeVariant !== 'mypage-revenue') return;
    loopTab(event, dialog.querySelector('.unified-notice-close'), dialog.querySelector('#confirm-modal-buttons button'));
  });

  card.addEventListener('keydown', event => {
    if (event.key === 'Tab') {
      return loopTab(event, card.querySelector('[data-act=close]'), card.querySelector('.mp-foot [data-act=studio]:enabled') || refresh);
    }
    const index = tabs.indexOf(event.target);
    if (index < 0) return;
    const next = { ArrowRight: index + 1, ArrowLeft: index - 1, Home: 0, End: tabs.length - 1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    selectTab(tabs[(next + tabs.length) % tabs.length].dataset.tab);
  });

  function mask() {
    if (!view?.shown.size) return;
    view.shown.clear();
    render();
  }

  avatar.addEventListener('error', () => { avatar.hidden = true; });
  document.addEventListener('visibilitychange', () => { if (document.hidden) mask(); });
  window.addEventListener('pagehide', mask);
})();
