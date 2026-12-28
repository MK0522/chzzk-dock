const vm = require('node:vm');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const requests = [], signals = [];
let now = 0, hidden, pointer, retry, fail = false;
class Source extends EventTarget {
  static CLOSED = 2;
  constructor(url) { super(); this.url = url; this.readyState = 1; }
  close() { this.readyState = Source.CLOSED; }
  fire(type, data) { this.dispatchEvent(new MessageEvent(type, { data })); }
}
const panel = { addEventListener(name, fn, capture) { assert.equal(name, 'pointerdown'); assert.equal(capture, true); pointer = fn; } };
const sandbox = vm.createContext({
  document: { getElementById(id) { return id === 'remote-panel' ? panel : null; } },
  window: { addEventListener(name, fn) { if (name === 'pagehide') hidden = fn; } },
  EventSource: Source, AbortSignal, Date: { now: () => now }, clearTimeout,
  setTimeout(cb, ms) { retry = {cb, ms}; return 1; },
  async fetch(url, opts) {
    requests.push({url, method:opts.method, code: JSON.parse(opts.body), headers:opts.headers});
    if (fail) throw Error('private-error');
    return {status: 403};
  },
  handleSessionExpired() { throw Error('diagnostics must not disrupt login'); }
});
for (const src of ['ui/shared/api.js','ui/main-dock/js/remote-feed.js']) {
  vm.runInContext(fs.readFileSync(path.join(__dirname, '..', src), 'utf8'), sandbox, {filename:src});
}
const report = sandbox.window.reportRemoteIssue;
report('private-input');
report('FEED_FAILED');
report('FEED_FAILED');
now = 1999; report('FEED_FAILED');
now = 2000; report('FEED_FAILED');
for (const [id, section] of [['btn-remote-skip',''],['private-volume','#remote-vol-drawer'],['private-mission','#remote-tab-content-mission'],['other','']]) {
  const el = {id, closest: selector => selector === section ? {} : null};
  pointer({target: {closest: selector => selector === 'button:disabled, input:disabled' ? el : null}});
}
pointer({target: {closest: () => null}});
const events = sandbox.connectDockEvents(null,null,{ onRemoteFeed(e) {
  if (e.kind === 'malformed') throw Error('private renderer');
  signals.push(e.kind);
}});
assert.equal(events.url, '/events/theme?remote=1');
events.fire('remote-feed', JSON.stringify({kind:'malformed', donationText:'private-donation'}));
events.fire('remote-feed', 'private-invalid');
events.fire('remote-feed', JSON.stringify({kind:'connected'}));
events.close();
events.fire('error');
assert.equal(retry.ms, 5000);
retry.cb();
now += 3000;
events.fire('error');
events.fire('remote-feed', 'private-invalid');
hidden();
fail = true;
report('ACTION_FAILED');
assert.deepEqual(signals, ['connected','disconnected']);
assert.deepEqual(requests.map(r=>r.code), ['FEED_FAILED','FEED_FAILED','SKIP_DISABLED','VOLUME_DISABLED','MISSION_DISABLED','CONTROL_BLOCKED','LIVE_RENDER_FAILED','SSE_LOST','ACTION_FAILED']);
assert.ok(!JSON.stringify(requests).includes('private'));
for (const req of requests) {
  assert.equal(req.url,'/chzzkdock/remote/diagnostic');
  assert.equal(req.method,'POST');
  assert.equal(req.headers['X-Requested-With'],'ChzzkDock');
}
console.log('PASS: remote diagnostics allowlist, debounce, blocked controls, SSE loss/render error, stale source, network failure');
