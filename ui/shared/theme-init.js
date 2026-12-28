(function () {
  try {
    if (new URLSearchParams(location.search).get('view') === 'remote') {
      document.documentElement.dataset.dockView = 'remote';
    }
  } catch (_) {}

  try {
    document.documentElement.setAttribute(
      'data-theme',
      localStorage.getItem('chzzk_theme_mode') === 'light' ? 'light' : 'dark'
    );
  } catch (_) {}

  const current = document.currentScript;
  if (
    current &&
    current.dataset &&
    current.dataset.loadOverlayStyle === '1' &&
    document.documentElement.dataset.dockView !== 'remote'
  ) {
    const overlayStyles = document.createElement('link');
    overlayStyles.rel = 'stylesheet';
    overlayStyles.href = '/ui/overlay-settings/style.css';
    document.head.appendChild(overlayStyles);
  }
})();
