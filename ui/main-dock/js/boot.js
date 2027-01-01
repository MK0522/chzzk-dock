(() => {
  const isRemote = document.documentElement.dataset.dockView === 'remote';
  if (isRemote) {
    // The remote panel and its shared modal stay in the main template; discard
    // the inactive dock tree before attaching any page-specific listeners.
    const keep = new Set(['remote-panel', 'remote-filter-editor', 'modal-custom-confirm', 'toast-container']);
    for (const child of Array.from(document.getElementById('dock-wrapper').children)) {
      if (child.tagName !== 'SCRIPT' && !keep.has(child.id)) child.remove();
    }
  }

  const scripts = isRemote ? [
    'moderation', 'remote-feed', 'fever-remote', 'standalone-remote'
  ] : [
    'settings', 'party-donation-native', 'party-donation-draft', 'chat-policy', 'chat-settings',
    'moderation', 'remote-feed', 'fever-remote', 'mypage', 'broadcast', 'fever-time', 'watch-party-list',
    '/ui/overlay-settings/settings.js', 'sync'
  ];
  // Ordered classic scripts retain the existing global handlers in the shared
  // markup while allowing downloads to start in parallel.
  for (const name of scripts) {
    const script = document.createElement('script');
    script.async = false;
    script.src = name.startsWith('/') ? name : '/ui/main-dock/js/' + name + '.js';
    document.head.appendChild(script);
  }
})();
