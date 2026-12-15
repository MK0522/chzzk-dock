(() => {
  const output = document.querySelector('pre');
  const status = document.querySelector('[role="status"]');
  const actions = document.querySelector('.log-actions');
  const copy = actions.querySelector('[data-action="copy"]');
  const save = actions.querySelector('[data-action="save"]');
  const frame = document.querySelector('.window-bar');
  const maximize = frame.querySelector('[data-window="maximize"]');
  const [maxIcon, restoreIcon] = maximize.querySelectorAll('svg');
  const bridge = window.chrome?.webview;
  let shown = '';
  let polling, feedback, missed;
  let notice = status.textContent;

  function report(message) {
    notice = message;
    if (!feedback && status.textContent !== message) status.textContent = message;
  }

  function notify(message) {
    clearTimeout(feedback);
    status.textContent = message;
    feedback = setTimeout(() => {
      feedback = null;
      report(notice);
    }, 2500);
  }

  function post(message) {
    try {
      if (!bridge) throw new Error();
      bridge.postMessage('diagnostic-log:' + message);
      return true;
    } catch {
      report('독 앱과 연결하지 못했습니다.');
      return false;
    }
  }

  function read() {
    if (!document.hidden && post('read') && ++missed > 3) report('응답을 기다리고 있습니다.');
  }

  function syncPolling() {
    clearInterval(polling);
    if (document.hidden || !bridge) return;
    missed = 0;
    polling = setInterval(read, 1000);
    read();
  }

  window.applyDiagnosticLogTheme = mode => {
    if (mode === 'light' || mode === 'dark') document.documentElement.dataset.theme = mode;
  };

  window.updateDiagnosticLogWindowState = maximized => {
    const label = maximized ? '이전 크기로 복원' : '최대화';
    maximize.title = label;
    maximize.setAttribute('aria-label', label);
    maxIcon.toggleAttribute('hidden', maximized);
    restoreIcon.toggleAttribute('hidden', !maximized);
  };

  window.updateDiagnosticLog = (text, revision) => {
    if (document.hidden) return;
    missed = 0;
    if (typeof text !== 'string' || typeof revision !== 'string' || !revision) {
      report('로그를 읽지 못했습니다. 다시 시도 중…');
      return;
    }
    const previous = output.textContent;
    const atEnd = output.scrollHeight - output.scrollTop - output.clientHeight <= 2;
    // 최근 목록에서 첫 줄이 빠져도 읽던 로그를 지우지 않는다.
    if (!atEnd && !text.startsWith(previous)) {
      report('맨 아래로 이동하면 최신 로그가 표시됩니다.');
      return;
    }
    report(text ? '최근 500건까지 표시' : '아직 기록된 로그가 없습니다.');
    if (previous !== text) {
      if (previous && text.startsWith(previous)) output.firstChild.appendData(text.slice(previous.length));
      else output.textContent = text;
      if (atEnd) output.scrollTop = output.scrollHeight;
    }
    if (shown !== revision && post('shown:' + revision)) shown = revision;
    copy.disabled = save.disabled = !text || shown !== revision;
  };

  window.diagnosticLogActionResult = (action, result) => {
    if (result === 'cancel') return;
    if (action === 'save' && result === 'exists') {
      notify('같은 이름의 파일이 있습니다. 다른 이름으로 저장해 주세요.');
      return;
    }
    const messages = {
      copy: ['복사했습니다.', '복사하지 못했습니다.'],
      save: ['저장했습니다.', '저장하지 못했습니다.'],
      folder: ['', '로그 폴더를 열지 못했습니다.']
    };
    const message = messages[action]?.[result === 'ok' ? 0 : 1];
    if (message) notify(message);
  };

  actions.addEventListener('click', event => {
    const action = event.target.closest('button')?.dataset.action;
    if (action === 'folder') post(action);
    else if ((action === 'copy' || action === 'save') && shown) post(action + ':' + shown);
  });

  frame.addEventListener('click', event => {
    const action = event.target.closest('button')?.dataset.window;
    if (action) post(action);
  });
  frame.addEventListener('pointerdown', event => {
    if (event.button === 0 && !event.target.closest('button')) post('drag');
  });
  frame.addEventListener('dblclick', event => {
    if (!event.target.closest('button')) post('maximize');
  });
  document.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || event.isComposing || event.repeat) return;
    event.preventDefault();
    post('close');
  });

  document.addEventListener('visibilitychange', syncPolling);
  if (post('ready')) syncPolling();
})();
