(function () {
  const main = document.getElementById('stats-main');
  if (!main || window.parent === window) return;
  let lastHeight = 0;
  function report() {
    const bottom = document.body.getBoundingClientRect().bottom;
    const height = Math.ceil(bottom + window.scrollY) + 1;
    if (!height || height === lastHeight) return;
    lastHeight = height;
    window.parent.postMessage({ type: 'chzzk-demo-stats-height', height }, '*');
  }
  const observer = new ResizeObserver(report);
  observer.observe(document.body);
  observer.observe(main);
  window.addEventListener('resize', report);
  report();
})();