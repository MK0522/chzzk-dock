/* chzzk-dock interactive demo shim: in-memory fake backend. Nothing leaves the page. */
(function () {
  // Opaque sandbox origins block Web Storage; the released UI still expects it.
  function mem() { var s = {}; return {
    getItem: function (k) { return Object.prototype.hasOwnProperty.call(s, k) ? s[k] : null; },
    setItem: function (k, v) { s[k] = String(v); }, removeItem: function (k) { delete s[k]; },
    clear: function () { s = {}; }, key: function (i) { return Object.keys(s)[i] || null; },
    get length() { return Object.keys(s).length; } }; }
  ['localStorage', 'sessionStorage'].forEach(function (n) {
    try { window[n].getItem('x'); } catch (e) {
      try { Object.defineProperty(window, n, { value: mem(), configurable: true }); } catch (e2) {}
    }
  });

  // Keep native-window actions and outbound links inside the demo.
  window.open = function () { demoNotice(); return null; };
  document.addEventListener('click', function (event) {
    var link = event.target.closest?.('a[href]');
    if (link && !link.getAttribute('href').startsWith('#')) { event.preventDefault(); demoNotice(); }
  }, true);

  var live = false, liveSince = 0, recording = false, recordSince = 0;
  window.addEventListener?.('message', function (e) {
    if (e.source !== window.parent) return;
    if (e.data?.type === 'chzzk-demo-record' && typeof e.data.recording === 'boolean') {
      if (e.data.recording !== recording) {
        recording = e.data.recording; recordSince = performance.now();
      }
      return;
    }
    if (e.data?.type !== 'chzzk-demo-live' || typeof e.data.live !== 'boolean' || e.data.live === live) return;
    live = e.data.live; liveSince = performance.now(); nextAd = Date.now() + 300000; postponeCount = 2;
    if (typeof updateLiveStatusUI === 'function' && typeof isCurrentlyLive !== 'undefined') {
      isCurrentlyLive = live; currentViewerCount = live ? 24 : 0;
      updateLiveStatusUI(isCurrentlyLive, currentViewerCount);
    }
  });
  document.addEventListener?.('click', function (e) {
    if (e.target.closest?.('button[id^="tab-btn-"]:not(.active)')) {
      var scroller = document.getElementById('settings-scroll');
      if (scroller) scroller.scrollTop = 0;
    }
  }, true);
  var images = typeof DEMO_IMAGES === 'undefined' ? {} : DEMO_IMAGES;
  var CH = 'dummy0000channel';
  var CATS = [
    { categoryId: 'talk', categoryType: 'ETC', categoryValue: 'talk', posterImageUrl: images.talk || '' },
    { categoryId: 'sample_game_a', categoryType: 'GAME', categoryValue: '샘플 게임 A', posterImageUrl: '' },
    { categoryId: 'sample_game_b', categoryType: 'GAME', categoryValue: '샘플 게임 B', posterImageUrl: '' },
    { categoryId: 'sample_music', categoryType: 'ETC', categoryValue: '샘플 음악', posterImageUrl: '' }
  ];
  var S = {
    sessions: [
      { index: 0, channelId: CH, channel_id: CH, nickname: '띵판', channel_name: '띵판', active: true, expired: false, profile_image_url: images.profile || '' },
      { index: 1, channelId: 'dummy0001channel', channel_id: 'dummy0001channel', nickname: '띵판B', channel_name: '띵판B', active: false, expired: false, profile_image_url: '' }
    ],
    broadcast: {
      defaultLiveTitle: '금요일 합방 · 협동 게임 한 판',
      category: CATS[0],
      tags: ['합방', '협동게임'], adult: false, clipActive: true, paidPromotion: false,
      replayPublishType: 'ALL', krOnlyViewing: false
    },
    chat: { emojiOnly: false, slowSec: 5 },
    don: { chat: true, video: false, mission: true, subscription: true },
    presets: [
      { id: 'demo-coop', name: '금요 합방', title: '금요일 합방 · 협동 게임 한 판', category_id: 'talk', category_type: 'ETC', category_name: 'talk', tags: ['합방', '협동게임'] },
      { id: 'demo-talk', name: '일요일 소통', title: '한 주 마무리 · 시청자와 근황 토크', category_id: 'talk', category_type: 'ETC', category_name: 'talk', tags: ['소통', '일상'] }
    ], favorites: [], appSettings: { auto_check_update: false, watchdog_timeout_sec: 0, font_scale: 1, theme_mode: "dark" }
  };
  var perAccount = S.sessions.map(function (session, index) {
    return { broadcast: JSON.parse(JSON.stringify(S.broadcast)), presets: JSON.parse(JSON.stringify(S.presets)),
      chat: { ...S.chat }, don: { ...S.don }, favorites: [], revision: 1, pendingImage: '', chatRule: null };
  });
  perAccount[1].broadcast.defaultLiveTitle = '일요일 소통 · 이번 주 이야기';
  perAccount[1].broadcast.tags = ['소통', '일상'];
  var sharedDefaults = { ...S.chat, ...S.don }, accountEpoch = 0;
  function publishSetting(key, value) {
    window.parent.postMessage({ type: 'chzzk-demo-settings-edit', account: cur().index, epoch: accountEpoch, key, value }, '*');
  }
  function selectAccount(index) {
    S.sessions.forEach(s => { s.active = s.index === index; });
    useAccount();
  }
  function syncDonationFlags() {
    for (var key of Object.keys(S.don)) {
      donationDetails[key][key === 'subscription' ? 'alertActive' : 'donationActive'] = S.don[key];
    }
  }
  window.addEventListener('message', function (e) {
    var d = e.data;
    if (e.source !== window.parent || d?.type !== 'chzzk-demo-settings-state' ||
        ![0, 1].includes(d.account) || !Number.isSafeInteger(d.epoch) || d.epoch < accountEpoch || !d.edits) return;
    // The main dock owns account selection. Ignore echoes predating its latest switch.
    var changedAccount = d.account !== cur().index;
    if (changedAccount && !d.initial && typeof refreshActiveSession === 'function') return;
    accountEpoch = d.epoch;
    if (changedAccount) selectAccount(d.account);
    for (var key of Object.keys(sharedDefaults)) {
      var v = d.edits[key] ?? sharedDefaults[key];
      if (key === 'slowSec' ? ![0, 3, 5, 10, 30, 60, 120, 300].includes(v) : typeof v !== 'boolean') continue;
      (Object.hasOwn(S.chat, key) ? S.chat : S.don)[key] = v;
    }
    syncDonationFlags();
    if (typeof syncMiniChatMode === 'function') { syncMiniChatMode(S.chat); syncDonationUI(S.don); }
    if (changedAccount && typeof refreshActiveSession === 'function') refreshActiveSession();
    else if (typeof fetchDonationsAndChatMode === 'function') fetchDonationsAndChatMode(true);
  });
  function account() { return perAccount[cur().index]; }
  function useAccount() {
    var a = account();
    S.broadcast = a.broadcast; S.presets = a.presets; S.chat = a.chat; S.don = a.don; S.favorites = a.favorites;
    if (!a.chatRule) a.chatRule = { chatAvailableGroup: 'FOLLOWER', minFollowerMinute: 10, allowSubscriberInFollowerMode: true };
    chatRule = a.chatRule;
  }
  window.__demoImageUrl = function (value) {
    if (!value) return '';
    if (value === images.profile || value === images.talk) return value;
    var a = account();
    return (value === a.pendingImage || value === a.broadcast.defaultThumbnailImageUrl) && /^data:image\/jpeg;base64,/.test(value) ? value : '';
  };
  function cur() { return S.sessions.find(function (s) { return s.active; }) || S.sessions[0]; }
  function boot() {
    var c = cur();
    return { loggedIn: true, channelId: c.channelId, nickname: c.nickname, profileImageUrl: c.profile_image_url,
      config: { nid_aut: 'demo', nid_ses: 'demo', port: 8081 }, sessions: S.sessions };
  }

  var remote = { paused: false, volumes: { tts: 55, video: 40 } };
  var postponeCount = 2, nextAd = Date.now() + 300000;
  function timeline() {
    return { isLive: live, state: live ? 'WAITING' : 'OFFLINE', remainedSecond: Math.max(0, Math.floor((nextAd - Date.now()) / 1000)),
      remainedPostponeCount: postponeCount, maxPostponeCount: 2, fetchedAt: Date.now(), adList: [],
      postponeBlockedReason: !live ? 'OFFLINE' : postponeCount ? '' : 'EXHAUSTED' };
  }
  var donationDetails = {
    chat: { donationActive: true, minCurrencyPayAmount: 1000, exposureDonationAmount: 1000, useLargeDonationEnvelope: true },
    video: { donationActive: false, minCurrencyPayAmount: 1000 },
    mission: { donationActive: true }, subscription: { donationActive: true }
  };
  var watchParties = [{ watchPartyNo: 101, watchPartyTitle: '주말 같이보기 (예시)', selectable: true,
    category: CATS[0], clipActive: true, allowReplayVideo: true, krOnlyViewing: false }];
  var party = { participating: false };
  var chatPolicies = new Map(), nextWordNo = 2;
  function demoPolicy() {
    var id = cur().channelId;
    if (!chatPolicies.has(id)) chatPolicies.set(id, { rule: '서로 존중하면서 채팅해 주세요.', words: [
      { prohibitWordNo: 1, prohibitWord: '도배', matchType: 'LIKE' }
    ] });
    return chatPolicies.get(id);
  }
  var chatRule;
  useAccount();
  function makeParty(name, isHost) {
    var me = cur();
    var other = S.sessions.find(function (session) { return session !== me; });
    return { participating: true, partyNo: 1, partyName: name, isHost: isHost, channelId: isHost ? me.channelId : other.channelId, status: isHost ? 'WAITING' : 'STARTED', memberCount: 2, inviteToken: 'demo-party',
      members: [
        { channelId: me.channelId, channelName: me.nickname, partyMemberNo: 1, isMe: true, isHost: isHost },
        { channelId: other.channelId, channelName: other.nickname, partyMemberNo: 2, isMe: false, isHost: !isHost }
      ].sort(function (a, b) { return Number(b.isHost) - Number(a.isHost); }) };
  }

  var feedSamples = [
    ['FOLLOW', '달빛고래', ''],
    ['SUBSCRIPTION', '새벽별', '3개월째 구독 중이에요!'],
    ['DONATION', '우당탕감자', '오늘 합방 기대했어요!', 3000],
    ['LIVE_AD', '', '중간 광고 예정 (체험)']
  ].map(function (sample, index) {
    return { newsFeedType: sample[0], user: { nickname: sample[1] }, message: sample[2],
      payAmount: sample[3] || 0, newsFeedNo: index + 1, createdDate: Date.now() - index * 60000 };
  });

  var NEW_WINDOW = ['/chat-webview', '/remote-webview', '/custom-remote-webview', '/open-browser', '/login-webview',
    '/api/open-folder', '/browse-obs-folder', '/execute-update', '/install-obs-script'];

  var overlay = { layers: [], running: {}, mode: 0, hotkey: false, excludeFromCapture: false, captureExcludeSupported: false };
  var hudSamples = {
    warn10m: ['광고 예고', '10분 뒤 중간 광고가 시작됩니다.'],
    urgent10s: ['광고 임박', '10초 뒤 중간 광고가 시작됩니다.'],
    postponed: ['광고 미루기', '중간 광고를 10분 미뤘습니다.'],
    playing: ['광고 재생 중', '중간 광고가 재생 중입니다.'],
    shake: ['광고 미루기 불가', '남은 미루기 횟수가 없습니다.']
  };
  var hudTimer;
  function showHudSample(body) {
    var sample = hudSamples[body.previewState];
    if (!sample) return;
    var host = document.querySelector?.('.overlay-manager dialog[open]') || document.body;
    if (!host) return;
    document.getElementById('__demo_overlay_preview')?.remove();
    var node = document.createElement('div');
    node.id = '__demo_overlay_preview';
    node.setAttribute('role', 'status');
    var heading = document.createElement('strong');
    var detail = document.createElement('div');
    heading.textContent = '[체험] ' + sample[0]; detail.textContent = sample[1];
    var opacity = Math.min(1, Math.max(0.18, (Number(body.backgroundOpacity ?? 80) || 0) / 100));
    node.style.cssText = 'position:fixed;z-index:2147483647;right:12px;left:12px;bottom:12px;max-width:340px;margin:auto;padding:10px 14px;border-radius:8px;color:white;pointer-events:none;font:13px system-ui,sans-serif;border:1px solid ' +
      (body.crispAccent === false ? '#64748b' : '#00ffa3') + ';background:rgba(15,23,42,' + opacity + ')';
    node.append(heading, detail); host.appendChild(node);
    if (body.previewState === 'shake') node.animate?.([{transform:'translateX(-8px)'},{transform:'translateX(8px)'},{transform:'none'}], { duration: 300 });
    clearTimeout(hudTimer); hudTimer = setTimeout(() => node.remove(), Math.max(3, Math.min(12, Number(body.hudDurationSec) || 7)) * 1000);
  }

  function route(path, method, body, q) {
    if (path === '/overlay-layers') {
      if (method === 'PUT' && Array.isArray(body)) {
        overlay.layers = body;
        overlay.running = Object.fromEntries(body.map(item => [item.id, !!overlay.running[item.id]]));
      }
      return overlay;
    }
    if (path === '/overlay-layers/action' && method === 'POST' && body) {
      if (body.action === 'mode') overlay.mode = Number(body.mode);
      else if (body.action === 'adHudPreview' && Object.hasOwn(hudSamples, body.previewState)) showHudSample(body);
      else if (['show','hide'].includes(body.action) && overlay.layers.some(item => item.id === body.id)) overlay.running[body.id] = body.action === 'show';
      else if (!['preview','adHudSnap','adHudConfig'].includes(body.action)) return { code: 400, message: '체험판에서 지원하지 않는 동작입니다.' };
      return { ok: true };
    }
    if (path === '/chat-webview' && method === 'GET' && q.get('status') === '1') return { open: false };
    if (path === '/save-port') { demoNotice(); return { code: 403, message: '체험판에서는 포트를 바꿀 수 없어요.' }; }
    if (NEW_WINDOW.indexOf(path) >= 0) { demoNotice(); return { code: 403, message: '이 기능은 설치 후 사용할 수 있어요.' }; }
    switch (path) {
      case '/chzzkdock/session/bootstrap': return boot();
      case '/config': return boot().config;
      case '/sessions': return { sessions: S.sessions };
      case '/chzzkdock/user-status': return { loggedIn: true, channelId: cur().channelId, nickname: cur().nickname };
      case '/chzzkdock/live-status': return { isLive: live, status: live ? 'OPEN' : 'CLOSE', concurrentUserCount: live ? 24 : 0 };
      case '/chzzkdock/profile': return { channelId: cur().channelId, channelName: cur().nickname, subscriptionAvailable: true };
      case '/chzzkdock/broadcast':
        if (method === 'PUT' && body) {
          Object.assign(S.broadcast, body);
          if (Object.prototype.hasOwnProperty.call(body, 'liveCategory')) {
            S.broadcast.category = CATS.find(function (c) { return c.categoryId === body.liveCategory; }) || null;
          }
          if (Object.prototype.hasOwnProperty.call(body, 'watchPartyNo')) {
            S.broadcast.watchParty = watchParties.find(function (p) { return p.watchPartyNo === body.watchPartyNo; }) || null;
          }
          account().revision++;
          return { code: 200, content: S.broadcast };
        }
        return Object.assign({}, S.broadcast, { content: S.broadcast });
      case '/chzzkdock/chat-mode': return S.chat;
      case '/chzzkdock/chat-mode/emoji':
        if (method !== 'PUT' || typeof body?.enabled !== 'boolean') return { code: 400 };
        publishSetting('emojiOnly', S.chat.emojiOnly = body.enabled); return { ...S.chat };
      case '/chzzkdock/chat-mode/slow':
        if (method !== 'PUT' || ![0, 3, 5, 10, 30, 60, 120, 300].includes(body?.slowSec)) return { code: 400 };
        publishSetting('slowSec', S.chat.slowSec = body.slowSec); return { ...S.chat };
      case '/chzzkdock/donations': return S.don;
      case '/chzzkdock/chat-rule':
        if (method !== 'GET' && body) Object.assign(chatRule, body);
        return chatRule;
      case '/chzzkdock/donations/details':
        return donationDetails;
      case '/chzzkdock/ad-timeline': return timeline();
      case '/chzzkdock/remote/ad/postpone':
        if (method !== 'POST' || !live || !postponeCount) return { code: 409, message: '남은 미루기 횟수가 없어요.' };
        postponeCount--; nextAd += 600000;
        return { status: 'ok', timeline: timeline() };
      case '/chzzkdock/remote/state': return Object.assign({ videoDonationActive: S.don.video }, remote);
      case '/chzzkdock/remote/pause':
        if (method !== 'PUT' || typeof body?.active !== 'boolean') return { code: 400 };
        remote.paused = body.active; return { status: 'ok', code: 200 };
      case '/chzzkdock/remote/volume':
        if (method !== 'PATCH' || !['tts', 'video'].includes(body?.target) || !Number.isFinite(body.volume)) return { code: 400 };
        remote.volumes[body.target] = Math.min(100, Math.max(0, body.volume)); return { status: 'ok', code: 200 };
      case '/chzzkdock/remote/feeds':
        var included = (q.get('typeFilters') || '').split(',').map(function (type) { return type.trim(); });
        return { feeds: feedSamples.filter(function (item) {
          return !included[0] || included.includes(item.newsFeedType) ||
            (included.includes('PARTY') && item.newsFeedType === 'PARTY_DONATION') ||
            (included.includes('GIFT') && item.newsFeedType === 'SUBSCRIPTION_GIFT');
        }) };
      case '/chzzkdock/remote/party':
        if (method === 'POST' && body && body.partyName) party = makeParty(body.partyName, true);
        return { ...party, myChannelId: cur().channelId };
      case '/chzzkdock/remote/party/join':
        party = makeParty('금요일 합방', false);
        return party;
      case '/chzzkdock/remote/party/name':
        if (party.participating && party.isHost && body && body.partyName) party.partyName = body.partyName;
        return party;
      case '/chzzkdock/remote/party/start':
        if (method !== 'POST' || !party.isHost || party.status !== 'WAITING') return { code: 409 };
        party.status = 'STARTED';
        return party;
      case '/chzzkdock/remote/party/token': return party;
      case '/chzzkdock/remote/party/leave':
      case '/chzzkdock/remote/party/end':
        party = { participating: false };
        return party;
      case '/chzzkdock/categories/search':
        var kw = (q.get('keyword') || '').toLowerCase();
        return CATS.filter(function (c) { return !kw || c.categoryValue.toLowerCase().indexOf(kw) >= 0; });
      case '/chzzkdock/categories/recommended': return { categories: CATS };
      case '/chzzkdock/categories/stats':
        return { stats: Object.fromEntries(CATS.map((category, index) => [category.categoryId,
          { openLiveCount: 21 + index, concurrentUserCount: 381 + index * 56 }])) };
      case '/chzzkdock/watch-parties': return { watchParties: watchParties };
      case '/chzzkdock/drops/campaigns': return [];
      case '/broadcast-presets': return { code: 200, presets: S.presets };
      case '/save-broadcast-presets': if (body && Array.isArray(body.presets)) account().presets = S.presets = body.presets; else if (Array.isArray(body)) account().presets = S.presets = body; return { code: 200 };
      case '/category-favorites': return { favorites: S.favorites };
      case '/save-category-favorites': if (body && Array.isArray(body.favorites)) account().favorites = S.favorites = body.favorites; return { code: 200 };
      case '/app-settings': if (method === 'PUT' && body) { Object.assign(S.appSettings, body); return { code: 200 }; } return S.appSettings;
      case '/switch-session':
        var idx = body?.index;
        if (method !== 'POST' || !Number.isInteger(idx) || !S.sessions.some(s => s.index === idx)) return { code: 400 };
        selectAccount(idx); syncDonationFlags(); publishSetting('account', idx);
        return Object.assign({ code: 200 }, boot());
      case '/check-update': return { code: 200, info: { has_update: false, current_version: DEMO_APP_VERSION } };
      case '/update-status': return { current_version: DEMO_APP_VERSION };
      case '/obs-script-status': return { installed: true, should_prompt: false, latest_version: 2, installed_version: 2 };
      case '/api/disk-total': return { totalBytes: 512 * 1024 * 1024 * 1024 };
      case '/chzzkdock/mypage':
        return { channelId: cur().channelId, grade: 'PRO', joinedDate: '2025-07-04',
          summary: { followerCount: 240, subscriberCount: 12, totalLiveDurationSeconds: 270000 },
          history: [{ grade: 'PRO', createdDate: '2025-09-01', isAvailableToEarnProfit: true }] };
      case '/chzzkdock/revenue/summary':
        return { summaryList: [{ yearMonth: q.get('yearMonth'), totalRevenue: 24000,
          totalSettlement: 16800, donationCount: 8, settlementStatus: 'WAITING' }] };
      case '/chzzkdock/chat-rules':
        if (method === 'GET') return { rule: demoPolicy().rule };
        if (method !== 'PUT' || typeof body?.rule !== 'string') return { code: 400 };
        demoPolicy().rule = body.rule;
        return { code: 200 };
      case '/chzzkdock/streaming-urls':
        return { streamKey: 'demo-key-not-for-broadcast',
          chatUrl: 'https://example.invalid/chat', donationUrl: 'https://example.invalid/donation',
          videoUrl: 'https://example.invalid/video', missionUrl: 'https://example.invalid/mission',
          partyAmountUrl: 'https://example.invalid/party/amount', partyTickerUrl: 'https://example.invalid/party/ticker',
          giftUrl: 'https://example.invalid/gift', shopUrl: 'https://example.invalid/shop' };
      case '/chzzkdock/streamkey': return { streamKey: 'demo-xxxx-xxxx-xxxx' };
    }
    var words = path.match(new RegExp("^/chzzkdock/prohibit-words(?:/([0-9]+))?$"));
    if (words) {
      var policy = demoPolicy(), no = Number(words[1]);
      if (method === 'GET') return policy.words;
      if (method === 'DELETE') {
        var ids = no ? [no] : body?.prohibitWordNoList;
        if (!Array.isArray(ids)) return { code: 400 };
        policy.words = policy.words.filter(word => !ids.includes(word.prohibitWordNo));
        return { code: 200 };
      }
      if (!['POST', 'PUT'].includes(method) || typeof body?.prohibitWord !== 'string' ||
          !['EXACT','LIKE'].includes(body?.matchType)) return { code: 400 };
      if (method === 'PUT' && !policy.words.some(word => word.prohibitWordNo === no)) return { code: 404 };
      var entry = { prohibitWordNo: no || nextWordNo++, prohibitWord: body.prohibitWord, matchType: body.matchType };
      policy.words = method === 'POST' ? policy.words.concat(entry) :
        policy.words.map(word => word.prohibitWordNo === no ? entry : word);
      return { code: 200 };
    }
    var detail = path.match(/^\/chzzkdock\/donations\/details\/(chat|video|mission|subscription)$/);
    if (detail && method === (detail[1] === 'subscription' ? 'PATCH' : 'PUT') && body) {
      Object.assign(donationDetails[detail[1]], body);
      var flag = body[detail[1] === 'subscription' ? 'alertActive' : 'donationActive'];
      if (typeof flag === 'boolean') publishSetting(detail[1], S.don[detail[1]] = flag);
      return { code: 200 };
    }
    var m = path.match(/^\/chzzkdock\/donations\/(chat|video|mission|subscription)$/);
    if (m && method === 'PUT' && typeof body?.enabled === 'boolean') {
      publishSetting(m[1], S.don[m[1]] = body.enabled); syncDonationFlags(); return { ...S.don };
    }
    return { code: 404, message: '이 항목은 체험에 포함되지 않아요.' };
  }

  window.fetch = function (input, init) {
    init = init || {};
    var url = typeof input === 'string' ? input : (input && input.url) || '';
    var u = new URL(url, 'http://localhost:8081');
    var method = (init.method || 'GET').toUpperCase();
    var body = null;
    try { body = typeof init.body === 'string' ? JSON.parse(init.body) : null; } catch (e) {}
    var isDemoOrigin = u.origin === 'http://localhost:8081';
    if (isDemoOrigin && u.pathname === '/upload-thumbnail' && method === 'POST') {
      var blob = init.body?.get?.('file');
      var target = account();
      var result = (data, status) => new Response(JSON.stringify(data), { status, headers: { 'Content-Type': 'application/json' } });
      if (!blob || blob.type !== 'image/jpeg' || blob.size > 8 * 1024 * 1024) {
        return Promise.resolve(result({ code: 400, message: '8MB 이하의 JPEG 이미지만 체험할 수 있어요.' }, 400));
      }
      return new Promise(function (resolve) {
        var reader = new FileReader();
        reader.onload = function () {
          if (target !== account()) return resolve(result({ code: 409, message: '계정을 전환한 뒤 다시 등록해 주세요.' }, 409));
          target.pendingImage = reader.result;
          resolve(result({ code: 200, imageUrl: target.pendingImage }, 200));
        };
        reader.onerror = () => resolve(result({ code: 400, message: '이미지 파일을 읽을 수 없어요.' }, 400));
        reader.readAsDataURL(blob);
      });
    }
    var writeAccount = cur().index, writeEpoch = accountEpoch;
    var moderationWrite = method !== 'GET' && /^\/chzzkdock\/(?:chat-mode\/|donations\/|chat-rules(?:\/|$)|prohibit-words(?:\/|$))/.test(u.pathname);
    return new Promise(function (res) {
      setTimeout(function () {
        var staleWrite = moderationWrite && (writeAccount !== cur().index || writeEpoch !== accountEpoch);
        var data = staleWrite ? { code: 409, message: '계정이 변경되었습니다.' } : isDemoOrigin ? route(u.pathname, method, body, u.searchParams) : { code: 403, message: '외부 연결은 체험판에서 사용할 수 없어요.' };
        var headers = { 'Content-Type': 'application/json' };
        if (isDemoOrigin && u.pathname === '/chzzkdock/broadcast') headers['X-ChzzkDock-Revision'] = 'demo-' + cur().index + '-' + account().revision;
        res(new Response(JSON.stringify(data), { status: data.code >= 400 ? data.code : 200, headers: headers }));
      }, 70);
    });
  };

  var noticeTimer = null;
  function demoNotice() {
    var el = document.getElementById('__demo_notice');
    if (!el) {
      el = document.createElement('div'); el.id = '__demo_notice';
      el.textContent = '이 기능은 설치 후 사용할 수 있어요';
      el.style.cssText = 'position:fixed;left:50%;bottom:14px;transform:translateX(-50%);z-index:2147483647;' +
        'background:#141921;color:#00FFA3;border:1px solid #1E2636;padding:6px 12px;border-radius:8px;' +
        'font:600 12px Pretendard,system-ui,sans-serif;pointer-events:none;transition:opacity .2s;opacity:0';
      (document.body || document.documentElement).appendChild(el);
    }
    el.style.opacity = '1';
    clearTimeout(noticeTimer); noticeTimer = setTimeout(function () { el.style.opacity = '0'; }, 1600);
  }

  function FakeWS(url) {
    var self = this; this.url = url; this.readyState = 0; this.t0 = performance.now();
    setTimeout(function () { self.readyState = 1; self.onopen && self.onopen({}); self._emit({ op: 0, d: { rpcVersion: 1 } }); }, 60);
  }
  FakeWS.prototype._emit = function (m) { this.onmessage && this.onmessage({ data: JSON.stringify(m) }); };
  FakeWS.prototype.send = function (raw) {
    var self = this, m = JSON.parse(raw);
    if (m.op === 1) { setTimeout(function () { self._emit({ op: 2, d: { negotiatedRpcVersion: 1 } }); }, 20); return; }
    if (m.op === 8) {
      var results = m.d.requests.map(function (request) {
        return { requestType: request.requestType, requestStatus: { result: true, code: 100 },
          responseData: self.sampleResult(request.requestType) };
      });
      setTimeout(function () { self._emit({ op: 9, d: { requestId: m.d.requestId, results: results } }); }, 10);
      return;
    }
    if (m.op !== 6) return;
    var response = self.sampleResult(m.d.requestType);
    setTimeout(function () { self._emit({ op: 7, d: { requestType: m.d.requestType, requestId: m.d.requestId,
      requestStatus: { result: true, code: 100 }, responseData: response } }); }, 10);
  };
  FakeWS.prototype.sampleResult = function (t) {
    var r = {};
    var sec = 900 + (performance.now() - this.t0) / 1000, frames = Math.round(sec * 60);
    function tc(s) { s = Math.floor(s); var h = Math.floor(s / 3600), mi = Math.floor(s / 60) % 60, se = s % 60;
      return [h, mi, se].map(function (x) { return String(x).padStart(2, '0'); }).join(':') + '.000'; }
    if (t === 'GetStats') r = { cpuUsage: 6 + Math.random() * 3, memoryUsage: 610 + Math.random() * 6, availableDiskSpace: 210000,
      activeFps: 59.9 + Math.random() * 0.1, averageFrameRenderTime: 1.6 + Math.random() * 0.4,
      outputSkippedFrames: 0, outputTotalFrames: frames, renderSkippedFrames: 2, renderTotalFrames: frames };
    if (t === 'GetStreamStatus') {
      var streamSec = live ? (performance.now() - liveSince) / 1000 : 0;
      r = { outputActive: live, outputBytes: Math.round(streamSec * 750000),
        outputTimecode: tc(streamSec), outputSkippedFrames: 0, outputTotalFrames: Math.round(streamSec * 60) };
    }
    if (t === 'GetRecordStatus') {
      var recordSec = recording ? (performance.now() - recordSince) / 1000 : 0;
      r = { outputActive: recording, outputPaused: false, outputBytes: Math.round(recordSec * 2500000),
        outputTimecode: tc(recordSec) };
    }
    if (t === 'GetRecordDirectory') r = { recordDirectory: 'C:\\Videos\\Sample' };
    if (t === 'GetVideoSettings') r = { fpsNumerator: 60, fpsDenominator: 1 };
    return r;
  };
  FakeWS.prototype.close = function () { this.readyState = 3; };
  FakeWS.CONNECTING = 0; FakeWS.OPEN = 1; FakeWS.CLOSING = 2; FakeWS.CLOSED = 3;
  window.WebSocket = FakeWS;
  window.EventSource = class extends EventTarget { close() {} };
})();
