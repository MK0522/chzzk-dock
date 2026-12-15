const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const version = 'v0.7.14';
const sourceRef = 'e7ef8d2df887ac787fa2a5eeca1e223806375422';
const repo = process.argv[2];
if (!repo) throw new Error('Usage: node scripts/generate-dock-demos.cjs <app repository>');
const root = __dirname;
const productVersion = JSON.parse(source('versioninfo.json')).StringFileInfo.ProductVersion;
if (version !== 'v' + productVersion) throw new Error('Demo source version does not match ' + version);
function source(name) {
  return execFileSync('git', ['-C', repo, 'show', sourceRef + ':' + name], { encoding: 'utf8' }).replace(/^\uFEFF/, '');
}
const shim = fs.readFileSync(path.join(root, 'dock-demo-fixture.js'), 'utf8');
const chat = fs.readFileSync(path.join(root, 'dock-demo-chat.js'), 'utf8');
const policy = "default-src 'none'; connect-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; form-action 'none'; base-uri 'none'; object-src 'none'";
function demoAsset(name, mime) {
  return 'data:' + mime + ';base64,' + fs.readFileSync(path.join(root, '../images', name)).toString('base64');
}
const images = { profile: demoAsset('demo-channel-profile.jpg', 'image/jpeg'), talk: demoAsset('demo-category-talk.png', 'image/png') };
function script(js) { return '<script>' + js.replace(/<\/script/gi, '<\\/script') + '</script>'; }
function build(kind) {
  let html = source('ui/' + kind + '-dock/index.html');
  html = html.replace('{{APP_VERSION}}', version);
  if (kind === 'main') html = html.replace('{{OVERLAY_MANAGER}}', () => source('ui/overlay-settings/manager.html'));
  html = html.replace(/<link\b[^>]*>/gi, (tag) => {
    const addr = /\bhref="([^"]+)"/i.exec(tag)?.[1];
    if (!addr?.startsWith('/ui/')) return '';
    return '<style>\n' + source(addr.slice(1)).replace(/<\/style/gi, '<\\/style') + '\n</style>';
  }).replace(/<script\b[^>]*\bsrc="([^"]+)"[^>]*>\s*<\/script>/gi, (_, src) => {
    if (!src.startsWith('/ui/')) throw new Error('Unexpected script: ' + src);
    let js = source(src.slice(1));
    if (src === '/ui/shared/core.js' && kind === 'main') {
      js = js.replace('function safeHttpUrl(raw) {', 'function safeHttpUrl(raw) {\n  const localPreview = window.__demoImageUrl?.(raw);\n  if (localPreview) return localPreview;');
    }
    if (src === '/ui/main-dock/js/settings.js') {
      js = js.replace(/showToast\([^\r\n]*치지직에 반영[^\r\n]*\);/, "showToast('썸네일 준비 완료', 'success', '상단 [적용]을 누르면 현재 체험 계정에 저장돼요. 외부 전송은 하지 않아요.');");
    }
    return script(js);
  }).replace('<head>', () => '<head>\n<meta http-equiv="Content-Security-Policy" content="' + policy + '">\n' + script('const DEMO_APP_VERSION = ' + JSON.stringify(version) + ';\nconst DEMO_IMAGES = ' + JSON.stringify(kind === 'main' ? images : {}) + ';\n' + shim) + (kind === 'stats' ? '' : script(chat)));
  if (/\{\{(?:OVERLAY_MANAGER|APP_VERSION)\}\}/.test(html)) throw new Error('Unresolved template in ' + kind);
  // Mini cannot set 5 minutes, but must display that valid main-dock choice.
  if (kind === 'mini') html = html.replace(/(<select id="select-slow"[\s\S]*?)(<\/select>)/, '$1<option value="300" disabled hidden>5분</option>$2');
  if (kind === 'mini') {
    html = html.replace('</head>', '<style>.mini-layout{display:none!important}</style></head>');
    html = html.replace('</body>', () => script(`
      (() => {
        const fit = () => {
          const width = window.innerWidth, height = window.innerHeight;
          if (width > 0 && height > 0) setMiniLayout(width >= 470 && width / height >= 1.25 ? 'wide' : 'compact');
        };
        window.addEventListener('resize', fit);
        fit();
      })();
    `) + '</body>');
  }
  return html;
}
function bundle(pages, version) {
  // Store identical inline scripts, styles and markup once without changing the srcdocs.
  const blockIds = new Map();
  const demos = Object.fromEntries(Object.entries(pages).map(([kind, html]) => [kind,
    html.split(/(<script>[\s\S]*?<\/script>|<style>[\s\S]*?<\/style>)/gi).filter(Boolean).map(block => {
      if (!blockIds.has(block)) blockIds.set(block, blockIds.size);
      return blockIds.get(block);
    })
  ]));
  return [
    '/* Generated from CHZZK Dock ' + version + '. See generate-dock-demos.cjs. */',
    '(function () {', '  const blocks = ' + JSON.stringify([...blockIds.keys()], null, 2) + ';',
    '  const demos = ' + JSON.stringify(demos) + ';',
    "  window.decodeDockDemo = name => demos[name].map(id => blocks[id]).join('');",
    '})();', ''
  ].join('\n');
}
const pages = Object.fromEntries(['main', 'mini', 'stats'].map(kind => [kind, build(kind)]));
fs.writeFileSync(path.join(root, 'dock-demos.js'), bundle(pages, version));
