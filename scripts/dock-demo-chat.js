
(function () {
  const buttonSelector = 'button[onclick="openChatWebview()"]';
  const messages = [
    ['새벽별', '오늘 방송도 잘 볼게요!'],
    ['밤하늘', '게임 소리 잘 들려요.'],
    ['달빛고래', '안녕하세요!']
  ];
  const make = (tag, text) => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    return node;
  };
  function openDemoChat(button) {
    let dialog = document.getElementById('demo-chat-preview');
    if (!dialog) {
      dialog = make('dialog');
      dialog.id = 'demo-chat-preview';
      dialog.setAttribute('aria-label', '예시 채팅창');
      dialog.style.cssText = 'box-sizing:border-box;width:min(340px,calc(100% - 20px));max-height:calc(100% - 16px);margin:auto;padding:12px;border:1px solid;border-radius:10px;font-size:13px;overflow:auto;';
      const bar = make('header');
      bar.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:8px;';
      const close = make('button', '닫기');
      close.type = 'button';
      close.style.cssText = 'padding:4px 8px;border:1px solid currentColor;border-radius:5px;flex:none;';
      close.addEventListener('click', () => dialog.close());
      bar.append(make('strong', '예시 채팅'), close);
      dialog.append(bar);
      const list = make('ul');
      list.style.cssText = 'display:grid;gap:4px;list-style:none;padding:0;margin:0;';
      for (const [name, line] of messages) {
        const item = make('li');
        const nickname = make('b', name);
        item.append(nickname, document.createTextNode('  ' + line));
        list.append(item);
      }
      dialog.append(list);
      dialog.addEventListener('close', () => {
        button.setAttribute('aria-expanded', 'false');
        button.focus({ preventScroll: true });
      });
      document.body.append(dialog);
    }
    const light = document.documentElement.dataset.theme === 'light';
    dialog.style.background = light ? '#f8fafc' : '#141a24';
    dialog.style.color = light ? '#162131' : '#e7eef7';
    dialog.style.borderColor = light ? '#a9b8ca' : '#41516a';
    if (!dialog.open) dialog.showModal();
    button.setAttribute('aria-expanded', 'true');
  }
  document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll(buttonSelector).forEach(button => {
      button.removeAttribute('aria-pressed');
      button.setAttribute('aria-haspopup', 'dialog');
      button.setAttribute('aria-expanded', 'false');
      button.setAttribute('aria-label', '예시 채팅창 열기');
      button.title = '예시 채팅창 열기';
    });
  });
  document.addEventListener('click', event => {
    const button = event.target.closest?.(buttonSelector);
    if (!button) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    openDemoChat(button);
  }, true);
})();
