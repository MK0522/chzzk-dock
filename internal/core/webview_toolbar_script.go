//go:build windows

package core

import "fmt"

func makeFloatingToolbarScript(storageKey string, alignRight bool, enableReload bool) string {
	return fmt.Sprintf(`
(function() {
  if (window.top !== window.self) return;

  function initToolbar() {
    if (document.getElementById('chzzk-floating-toolbar')) return;

    var container = document.documentElement || document.body;
    if (!container) {
      setTimeout(initToolbar, 50);
      return;
    }

    if (!document.getElementById('chzzk-floating-toolbar-style')) {
      var style = document.createElement('style');
      style.id = 'chzzk-floating-toolbar-style';
      style.textContent = [
        '#chzzk-floating-toolbar {',
        '  position: fixed !important;',
        '  display: flex !important;',
        '  gap: calc(5px * var(--chzzk-pin-scale, 1)) !important;',
        '  align-items: center !important;',
        '  z-index: 9999999 !important;',
        '  user-select: none !important;',
        '  -webkit-user-select: none !important;',
        '  touch-action: none !important;',
        '}',
        '#chzzk-floating-toolbar button {',
        '  width: calc(28px * var(--chzzk-pin-scale, 1)) !important;',
        '  height: calc(28px * var(--chzzk-pin-scale, 1)) !important;',
        '  border-radius: calc(7px * var(--chzzk-pin-scale, 1)) !important;',
        '  background: #161F2E !important;',
        '  border: 1.5px solid #334155 !important;',
        '  color: #94A3B8 !important;',
        '  font-size: calc(13px * var(--chzzk-pin-scale, 1)) !important;',
        '  cursor: grab !important;',
        '  display: flex !important;',
        '  align-items: center !important;',
        '  justify-content: center !important;',
        '  box-shadow: 0 4px 10px rgba(0, 0, 0, 0.35) !important;',
        '  transition: background 0.15s, border-color 0.15s, color 0.15s, box-shadow 0.15s !important;',
        '  outline: none !important;',
        '  padding: 0 !important;',
        '  margin: 0 !important;',
        '  line-height: 1 !important;',
        '}',
        '#chzzk-floating-toolbar button:hover {',
        '  background: #1E293B !important;',
        '  border-color: #475569 !important;',
        '  color: #F8FAFC !important;',
        '}',
        '#chzzk-floating-toolbar button.is-active {',
        '  background: #00FFA3 !important;',
        '  border-color: #00C77F !important;',
        '  color: #000000 !important;',
        '  box-shadow: 0 0 14px rgba(0, 255, 163, 0.7), 0 3px 8px rgba(0, 0, 0, 0.3) !important;',
        '}',
        'html[data-theme="light"] #chzzk-floating-toolbar button:not(.is-active) {',
        '  background: #FFFFFF !important;',
        '  border-color: #CBD5E1 !important;',
        '  color: #334155 !important;',
        '  box-shadow: 0 4px 10px rgba(15, 23, 42, 0.14) !important;',
        '}',
        'html[data-theme="light"] #chzzk-floating-toolbar button.is-active {',
        '  background: #059669 !important;',
        '  border-color: #047857 !important;',
        '  color: #FFFFFF !important;',
        '  box-shadow: 0 4px 12px rgba(5, 150, 105, 0.28) !important;',
        '}'
      ].join('\n');
      (document.head || container).appendChild(style);
    }

    var bar = document.createElement('div');
    bar.id = 'chzzk-floating-toolbar';

    var savedPos = null;
    try {
      var raw = localStorage.getItem('%s');
      if (raw) savedPos = JSON.parse(raw);
    } catch(e) {}

    var pinBtn = document.createElement('button');
    pinBtn.id = 'chzzk-floating-pin-btn';
    pinBtn.title = '항상 위에 고정 (드래그하여 위치 이동)';
    pinBtn.innerHTML = '&#x1F4CC;';
    bar.appendChild(pinBtn);

    var enableReload = %t;
    var reloadBtn = null;
    if (enableReload) {
      reloadBtn = document.createElement('button');
      reloadBtn.id = 'chzzk-floating-reload-btn';
      reloadBtn.title = '화면 새로고침 (드래그하여 위치 이동)';
      reloadBtn.innerHTML = '&#x1F504;';
      bar.appendChild(reloadBtn);
    }

    var isDragging = false;
    var desiredPos = savedPos && typeof savedPos.top === 'number' && typeof savedPos.left === 'number'
      ? { left: savedPos.left, top: savedPos.top } : null;
    var startX = 0, startY = 0;
    var offsetX = 0, offsetY = 0;
    var hasMoved = false;

    bar.addEventListener('mousedown', function(e) {
      if (e.button !== 0) return;
      isDragging = true;
      hasMoved = false;
      startX = e.clientX;
      startY = e.clientY;
      var rect = bar.getBoundingClientRect();

      // [UI 배율(zoom) 좌표 독립성 보장 - 0.6.3-alpha2 긴급패치]
      // 플로팅 툴바(#chzzk-floating-toolbar)는 document.documentElement(<html>) 직속으로 마운트됩니다.
      // 설정에서 독 화면 크기(document.body.style.zoom: 1.0, 1.2, 1.35)를 변경하더라도,
      // <body> 바깥의 <html> 직속 fixed 요소이므로 body zoom의 CSS 상속을 받지 않고
      // 항상 순수 뷰포트 절대 좌표계(1.0x)에서 렌더링됩니다.
      // 과거(0.6.3-alpha1)에 body zoom을 고려한다는 의도로 clientX, rect.left, window.innerWidth를
      // zoom으로 나누면서 마우스 포인터와 툴바 좌표 사이에 역보정 오차가 발생하여
      // 드래그 시작 즉시 버튼이 좌측으로 튕기거나 밀려나는(offset jump) 결함이 있었습니다.
      // 따라서 뷰포트 기준 좌표(e.clientX, rect.left, window.innerWidth)를 1:1 그대로 사용하여
      // 어떤 UI 배율 설정에서도 마우스 커서와 버튼 위치가 완벽히 밀착되도록 유지합니다.
      offsetX = e.clientX - rect.left;
      offsetY = e.clientY - rect.top;
      if (reloadBtn) reloadBtn.style.cursor = 'grabbing';
      pinBtn.style.cursor = 'grabbing';
      e.preventDefault();

      function onMouseMove(moveEvent) {
        if (!isDragging) return;
        var dx = moveEvent.clientX - startX;
        var dy = moveEvent.clientY - startY;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
          hasMoved = true;
        }
        if (!hasMoved) return;
        var maxW = window.innerWidth - bar.offsetWidth;
        var maxH = window.innerHeight - bar.offsetHeight;
        var newLeft = Math.max(0, Math.min(maxW, moveEvent.clientX - offsetX));
        var newTop = Math.max(0, Math.min(maxH, moveEvent.clientY - offsetY));
        bar.style.left = newLeft + 'px';
        bar.style.top = newTop + 'px';
        bar.style.right = 'auto';
      }

      function onMouseUp() {
        if (!isDragging) return;
        isDragging = false;
        if (reloadBtn) reloadBtn.style.cursor = 'grab';
        pinBtn.style.cursor = 'grab';
        document.removeEventListener('mousemove', onMouseMove);
        document.removeEventListener('mouseup', onMouseUp);
        if (hasMoved) {
          try {
            var rect = bar.getBoundingClientRect();
            desiredPos = { left: rect.left, top: rect.top };
            localStorage.setItem('%s', JSON.stringify({ left: rect.left, top: rect.top }));
          } catch(err) {}
          setTimeout(function() { hasMoved = false; }, 50);
        }
      }

      document.addEventListener('mousemove', onMouseMove);
      document.addEventListener('mouseup', onMouseUp);
    });

    if (reloadBtn) {
      reloadBtn.addEventListener('click', function(e) {
        e.stopPropagation();
        e.preventDefault();
        if (hasMoved) { hasMoved = false; return; }
        location.reload();
      });
    }

    pinBtn.addEventListener('click', function(e) {
      e.stopPropagation();
      e.preventDefault();
      if (hasMoved) { hasMoved = false; return; }
      if (window.chrome && window.chrome.webview) {
        window.chrome.webview.postMessage('toggle-topmost');
      }
    });

    container.appendChild(bar);

    function fitToolbar() {
      var left = desiredPos ? desiredPos.left : (%t ? window.innerWidth - bar.offsetWidth - 14 : 14);
      var top = desiredPos ? desiredPos.top : window.innerHeight - bar.offsetHeight - 14;
      bar.style.left = Math.max(0, Math.min(left, window.innerWidth - bar.offsetWidth)) + 'px';
      bar.style.top = Math.max(0, Math.min(top, window.innerHeight - bar.offsetHeight)) + 'px';
      bar.style.right = 'auto';
    }
    window.addEventListener('resize', fitToolbar);
    fitToolbar();

    window.__updatePinScale = function(scale) {
      var s = parseFloat(scale);
      if (!isFinite(s) || s <= 0) {
        s = parseFloat(document.body && document.body.style.zoom) || 1.0;
      }
      var pinScale = Math.max(0.5, 1 + (s - 1) * 0.5);
      document.documentElement.style.setProperty('--chzzk-pin-scale', String(Math.round(pinScale * 1000) / 1000));
      fitToolbar();
    };
    window.__updatePinScale();

    window.__updateTopmostUI = function(isTopmost) {
      var b = document.getElementById('chzzk-floating-pin-btn');
      if (!b) return;
      if (isTopmost) {
        b.classList.add('is-active');
        b.title = '항상 위 고정 활성화됨 (클릭 시 해제, 드래그 이동 가능)';
      } else {
        b.classList.remove('is-active');
        b.title = '항상 위에 고정 (드래그하여 위치 이동)';
      }
    };

    if (window.chrome && window.chrome.webview) {
      window.chrome.webview.postMessage('get-topmost-state');
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initToolbar);
  } else {
    initToolbar();
  }
  window.addEventListener('load', initToolbar);
  setTimeout(initToolbar, 300);
  setTimeout(initToolbar, 1000);
})();
`, storageKey, enableReload, storageKey, alignRight)
}
