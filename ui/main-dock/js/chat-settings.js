// 채팅 설정은 임시 입력값과 분리한다. 확정된 채널별 값만 다른 독과 공유한다.
window.chatSettings = (() => {
  const panel = document.getElementById('popover-chatmode');
  const fields = panel.querySelector('fieldset');
  const status = document.getElementById('chat-settings-status');
  const summary = panel.querySelector('.chat-summary');
  const message = document.getElementById('chat-settings-error');
  const retry = message.querySelector('button');
  const reload = document.getElementById('chat-settings-refresh');
  const closeButton = document.getElementById('chat-settings-close');
  const period = document.getElementById('min-follower-minute');
  const exception = document.getElementById('toggle-sub-exception');
  const emoji = document.getElementById('toggle-emoji-mode');
  const groups = [...panel.querySelectorAll('[name="chatAvailableGroup"]')];
  const intervals = [...panel.querySelectorAll('[name="chatSlowSec"]')];
  let active = null;
  let saving = null;
  let noticeTimer;

  function current(session) {
    return session === active && session.channel === userChannelId;
  }

  function valid(kind, value) {
    if (kind === 'mode') {
      return typeof value?.emojiOnly === 'boolean' && Number.isInteger(value.slowSec)
        && intervals.some(input => Number(input.value) === value.slowSec);
    }
    return groups.some(input => input.value === value?.chatAvailableGroup)
      && typeof value.allowSubscriberInFollowerMode === 'boolean'
      && Number.isInteger(value.minFollowerMinute)
      && [...period.options].some(option => Number(option.value) === value.minFollowerMinute);
  }

  function render({rule, mode}) {
    for (const input of groups) input.checked = input.value === rule?.chatAvailableGroup;
    document.getElementById('follower-options').hidden = rule?.chatAvailableGroup !== 'FOLLOWER';
    period.value = String(rule?.minFollowerMinute ?? 0);
    exception.checked = !!rule?.allowSubscriberInFollowerMode;
    emoji.checked = !!mode?.emojiOnly;
    document.getElementById('chat-emoji-status').textContent = !mode ? '―' : emoji.checked ? 'ON' : 'OFF';
    for (const input of intervals) input.checked = Number(input.value) === mode?.slowSec;
    summary.hidden = !rule || !mode;
    if (summary.hidden) return;
    const follower = rule.chatAvailableGroup === 'FOLLOWER' && rule.minFollowerMinute > 0;
    summary.querySelector('strong').textContent = follower
      ? '팔로우 ' + period.selectedOptions[0].textContent
      : groups.find(input => input.checked).nextElementSibling.textContent;
    summary.querySelector('small').textContent = mode.slowSec
      ? intervals.find(input => input.checked).nextElementSibling.textContent + ' 간격' : '속도 제한 없음';
    summary.querySelector('p').textContent = (follower && exception.checked ? '구독자 예외 · ' : '') +
      (emoji.checked ? '이모티콘만 보낼 수 있어요.' : '문자와 이모티콘을 보낼 수 있어요.');
  }

  function feedback(text, detail = '', action = null) {
    clearTimeout(noticeTimer);
    status.textContent = text;
    message.hidden = !detail;
    message.querySelector('span').textContent = detail;
    retry.onclick = action;
    if (detail && !document.getElementById('chat-mode-pane').hidden) {
      panel.scrollTop = 0;
      retry.focus({preventScroll: true});
    }
    if (text === '새로고침 완료') {
      noticeTimer = setTimeout(() => { status.textContent = ''; }, 1600);
    }
  }

  function lock(session, busy) {
    session.busy = busy;
    fields.disabled = busy || !session.ready;
    if (!document.getElementById('chat-mode-pane').hidden) reload.disabled = busy;
    panel.setAttribute('aria-busy', String(busy));
  }

  async function read(kind, request) {
    const res = await request;
    if (!res.ok) throw new Error('채팅 설정 요청 실패');
    const data = await res.json();
    const value = data?.content || data;
    if (!valid(kind, value)) throw new Error('채팅 설정 응답 확인 필요');
    return value;
  }

  async function refresh() {
    const session = active;
    if (!session || session.busy || !current(session)) return;
    const initial = !session.ready;
    session.retry = null;
    lock(session, true);
    feedback('불러오는 중');
    try {
      // 닫았다 다시 열 때 직전 저장보다 조회가 먼저 끝나는 것을 막는다.
      if (saving?.channel === session.channel) await saving.request.catch(() => {});
      if (!current(session)) return;
      const before = { rule: session.rule, mode: session.mode };
      const [rule, mode] = await Promise.all([
        read('rule', chzzkApi.getChatRule(session.channel)),
        read('mode', chzzkApi.getChatMode(session.channel))
      ]);
      if (!current(session)) return;
      if (session.rule === before.rule) session.rule = rule;
      if (session.mode === before.mode) session.mode = mode;
      session.ready = true;
      render(session);
      feedback(initial ? '' : '새로고침 완료');
    } catch {
      if (!current(session)) return;
      session.ready = false;
      feedback('확인 필요', '채팅 설정을 불러오지 못했어요.', refresh);
    } finally {
      if (current(session)) lock(session, false);
    }
  }

  async function save(kind, patch, focus) {
    const session = active;
    if (!session || !current(session)) return;
    if (session.busy || !session.ready) return render(session);
    const { channel } = session;
    const before = session[kind];
    const matches = value => Object.keys(patch).every(key => value[key] === patch[key]);
    if (matches(before)) return render(session);
    window.chatPolicy.dismissHint('mode');
    session.retry = null;
    render(session);
    lock(session, true);
    feedback('반영 중');
    try {
      const request = kind === 'rule' ? chzzkApi.saveChatRule(patch, channel)
        : 'emojiOnly' in patch ? chzzkApi.setEmojiMode(patch.emojiOnly, channel)
        : chzzkApi.setSlowMode(patch.slowSec, channel);
      const result = read(kind, request);
      saving = { channel, request: result };
      const value = await result;
      if (!current(session)) return;
      if (session[kind] === before) session[kind] = value;
    } catch {
      if (!current(session)) return;
      // 응답이 끊겨도 서버에는 반영됐을 수 있다. 바로 재전송하지 않는다.
      try {
        const previous = session[kind];
        const value = await read(kind, kind === 'rule' ? chzzkApi.getChatRule(channel) : chzzkApi.getChatMode(channel));
        if (!current(session)) return;
        if (session[kind] === previous) session[kind] = value;
      } catch {
        if (!current(session)) return;
        session.ready = false;
      }
    } finally {
      if (current(session)) {
        saving = null;
        render(session);
        lock(session, false);
        if (!session.ready) {
          feedback('확인 필요', '반영 여부를 확인하지 못했어요.\n마지막으로 확인한 설정입니다.', refresh);
        } else if (matches(session[kind])) {
          feedback('');
          showToast('채팅 모드를 변경했습니다.', 'success');
        } else {
          const name = kind === 'rule' ? '권한' : 'emojiOnly' in patch ? '이모티콘 전용' : '저속 모드';
          session.retry = { kind, matches };
          feedback('변경 실패', name + ' 변경 실패\n현재 설정으로 돌아왔어요.', () => save(kind, patch, focus));
        }
        if (document.activeElement === document.body || document.activeElement === panel) {
          (session.ready ? focus : retry).focus({preventScroll: true});
        }
      }
    }
  }

  fields.addEventListener('click', ({target}) => {
    if (target.type === 'radio' && !fields.disabled) window.chatPolicy.dismissHint('mode');
  });

  fields.addEventListener('change', ({target}) => {
    if (target.name === 'chatAvailableGroup') {
      save('rule', {chatAvailableGroup: target.value, minFollowerMinute: target.value === 'FOLLOWER' ? Number(period.value) : 0}, target);
    } else if (target === period) {
      save('rule', {minFollowerMinute: Number(period.value)}, target);
    } else if (target === exception) {
      save('rule', {allowSubscriberInFollowerMode: target.checked}, target);
    } else if (target === emoji) {
      save('mode', {emojiOnly: target.checked}, target);
    } else if (target.name === 'chatSlowSec') {
      save('mode', {slowSec: Number(target.value)}, target);
    }
  });

  function sync(kind, value) {
    if (!active || !current(active) || value?.channelId !== active.channel || !valid(kind, value)) return;
    active[kind] = value;
    if (!active.busy && active.ready) {
      render(active);
      if (active.retry && (active.retry.kind !== kind || !active.retry.matches(value))) return;
      active.retry = null;
      feedback('');
    }
  }

  function open() {
    if (!checkLoginGuard('실시간 채팅 모드')) return;
    if (!userChannelId) {
      showToast('채널 확인 필요', 'warn', '연동 후 다시 열어 주세요.');
      return;
    }
    if (active) return;
    panel.classList.toggle('quick-switch', !document.getElementById('popover-donations')?.classList.contains('hidden'));
    closeAllPopovers(panel.id);
    active = { channel: userChannelId, ready: false };
    window.chatPolicy.open(active.channel);
    render(active);
    panel.classList.remove('hidden');
    document.getElementById('menu-item-chatmode')?.classList.add('is-popover-active');
    panel.show();
    layoutQuickMenu();
    closeButton.focus({preventScroll:true});
    panel.scrollTop = 0;
    refresh();
  }

  function close(restoreFocus = false) {
    if (!active) return;
    if (restoreFocus && window.chatPolicy.dirty()) {
      const session = active;
      window.chatPolicy.confirmDiscard().then(ok => {
        if (ok && current(session)) close(true);
      });
      return;
    }
    window.chatPolicy.close();
    active = null;
    clearTimeout(noticeTimer);
    retry.onclick = null;
    panel.close();
    panel.classList.add('hidden');
    document.getElementById('menu-item-chatmode')?.classList.remove('is-popover-active');
    layoutQuickMenu();
    if (restoreFocus) document.getElementById('menu-item-chatmode')?.focus({preventScroll: true});
  }

  function reset() {
    close();
    window.chatPolicy.reset();
    saving = null;
    render({});
  }

  closeButton.onclick = () => close(true);
  panel.oncancel = event => { event.preventDefault(); close(true); };
  reload.onclick = () => {
    if (document.getElementById('chat-mode-pane').hidden) window.chatPolicy.reload();
    else refresh();
  };
  return {open, close, reset, sync};
})();
