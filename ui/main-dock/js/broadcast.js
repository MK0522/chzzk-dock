

let sessionBootstrapSequence = 0;

async function fetchSessionBootstrap() {
  const sequence = ++sessionBootstrapSequence;
  const res = await chzzkApi.getSessionBootstrap();
  if (!res.ok) throw new Error(`부트스트랩 실패 (HTTP ${res.status})`);
  const data = await res.json();
  if (sequence !== sessionBootstrapSequence) return userChannelId;

  if (data.config) {
    serverConfig = data.config;
    const offlineBanner = document.getElementById('dock-server-offline-banner');
    if (offlineBanner) offlineBanner.classList.add('hidden');
  }

  if (Array.isArray(data.sessions)) {
    cachedSessions = sessionListWithLastNames(data.sessions);
  }

  return applyBootstrapState(data);
}

function setAuthConnectedUI() {
  const elLoginBox = document.getElementById('header-login-required-btn');
  if (elLoginBox) elLoginBox.style.display = 'none';
}

function applyBootstrapState(content) {
  if (userChannelId !== (content?.channelId || '')) {
    window.feverTime?.reset();
    // 새 계정을 웹뷰로 추가한 경우에도 이전 채널의 편집 기준을 넘기지 않는다.
    if (broadcastSettingsLoaded) clearAccountCaches();
    else {
      resetDropsAccount();
      window.resetThumbnailAccountState?.();
      resetLiveStatus();
      window.chatSettings?.reset();
    }
    window.remoteLive?.reset();
    if (typeof closeAccountSourceUrls === 'function') closeAccountSourceUrls();
  }
  const elChannelName = document.getElementById('header-channel-name');
  const elLoginBox = document.getElementById('header-login-required-btn');

  if (content && (content.loggedIn === true || content.channelId)) {
    userChannelId = content.channelId || "";
    currentChannelName = content.nickname || "";
    currentChannelAvatarUrl = content.profileImageUrl || "";
    window.myPageAccountChanged?.(userChannelId);

    const headerAvatarImg = document.getElementById('header-avatar-img');
    const headerLiveSvg = document.getElementById('header-live-svg');
    if (headerAvatarImg && headerLiveSvg) {
      const safeAvatarUrl = safeHttpUrl(currentChannelAvatarUrl);
      if (safeAvatarUrl) {
        headerAvatarImg.src = safeAvatarUrl;
        headerAvatarImg.classList.remove('hidden');
        headerLiveSvg.classList.add('hidden');
      } else {
        headerAvatarImg.classList.add('hidden');
        headerLiveSvg.classList.remove('hidden');
      }
    }

    if (elLoginBox) elLoginBox.style.display = 'none';
    if (elChannelName) {
      if (currentChannelName) {
        elChannelName.style.display = 'inline-flex';
        updateLiveStatusUI(isCurrentlyLive, currentViewerCount);
      } else {
        elChannelName.style.display = 'none';
      }
    }
    checkLiveStatus();

    setAuthConnectedUI();
    setBroadcastFormLocked(false);
    window.dispatchEvent(new Event('dock-channel-ready'));
    return userChannelId;
  } else {
    userChannelId = "";
    currentChannelName = "";
    window.closeMyPageModal?.();
    if (elChannelName) elChannelName.style.display = 'none';
    if (elLoginBox) elLoginBox.style.display = 'inline-flex';
    showSavedAccountPicker();
    handleSessionExpired();
    return "";
  }
}

async function updateConnectionStatus() {
  try {
    return await fetchSessionBootstrap();
  } catch (e) {
    if (!userChannelId) {
      const elChannelName = document.getElementById('header-channel-name');
      const elLoginBox = document.getElementById('header-login-required-btn');
      if (elChannelName) elChannelName.style.display = 'none';
      if (elLoginBox) elLoginBox.style.display = 'inline-flex';
      showSavedAccountPicker();
      setBroadcastFormLocked(true);
    }
    return userChannelId;
  }
}

async function initConnection() {
  const INIT_MAX_RETRIES = 5;
  const INIT_RETRY_DELAY_MS = 1500;
  for (let attempt = 1; attempt <= INIT_MAX_RETRIES; attempt++) {
    if (isLoggingIn) return;

    try {
      const channelId = await updateConnectionStatus();
      if (channelId) {
        await loadCurrentSettings(true);
        return;
      }
    } catch (e) {
      console.warn(`[CHZZK Dock] 연결 시도 ${attempt} 예외:`, e);
    }

    if (cachedSessions?.[0]?.expired) {
      showToast('로그인이 만료됐어요.', 'warn', '저장 계정 선택에서 다른 계정을 선택하거나 다시 로그인해 주세요.');
      return;
    }
    if (attempt < INIT_MAX_RETRIES) {
      await new Promise(r => setTimeout(r, INIT_RETRY_DELAY_MS));
    }
  }

  if (!serverConfig.nid_aut && !serverConfig.nid_ses) {
    showToast('⚙ 로그인 필요', 'warn', '치지직 로그인이 필요합니다. 상단 "로그인 필요" 박스를 눌러 연동해 주세요.');
  } else {
    showToast('⚠️ 치지직 연결 지연', 'warn', '치지직 서버 응답이 지연되고 있습니다. 잠시 후 다시 시도해 주세요.');
  }
}

    var currentTags = [];
    var categorySearchTimeout = null;
    var userChannelId = "";
    var currentChannelName = "";
    var currentChannelAvatarUrl = "";

    var currentLiveSetting = {
      adult: false,
      clipActive: true,
      paidPromotion: false,
      krOnlyViewing: false,
      replayPublishType: 'MANUAL',
      rawContent: null
    };

    // 드롭스(Drops) 상태 관리
    var currentDropsCampaignNo = null;
    var isDropsActive = false;
    var isDropsSupported = false;

    var availableWatchParties = [];
    var activeWatchParty = null;
    var isLoggingIn = false;

    // 카테고리 & 태그 & OBS 전역 상태
    var livePopularCategories = [];
    var livePopularCategoriesLastFetch = 0;
    var categoryFavoritesList = [];
    var isTagInputOpen = false;
    var currentObsStatus = { detected: false, path: '' };
    var selfHealRunning = false;
    var pendingBroadcastSave = null;
    var broadcastClientId = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
    var broadcastSaveSequence = 0;
    var broadcastRevision = null;
    var broadcastLoadSequence = 0;
    var broadcastAccountGeneration = 0;
    var broadcastSettingsLoaded = false;
    var broadcastReloading = false;

    function captureCurrentBroadcastState() {
      const elTitle = document.getElementById('live-title');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      const elCatSearch = document.getElementById('category-search');
      const elAdult = document.getElementById('toggle-adult');
      const elClip = document.getElementById('toggle-clip');
      const elOverseas = document.getElementById('toggle-overseas');
      const elPaid = document.getElementById('toggle-paid-promotion');
      const elReplay = document.querySelector('input[name="replayPublishType"]:checked');

      return {
        title: (elTitle ? elTitle.value : '').trim(),
        categoryId: elCatId ? elCatId.value : '',
        categoryType: elCatType ? elCatType.value : '',
        categoryValue: (elCatSearch ? elCatSearch.value : '').trim(),
        tags: (currentTags || []).slice().sort().join(','),
        thumbnail: currentLiveSetting.defaultThumbnailImageUrl || '',
        adult: elAdult ? elAdult.checked : false,
        clipActive: elClip ? elClip.checked : true,
        overseas: elOverseas ? elOverseas.checked : true,
        paidPromotion: elPaid ? elPaid.checked : false,
        replayPublishType: elReplay ? elReplay.value : 'MANUAL',
        watchPartyNo: (document.getElementById('select-watch-party')?.value || ''),
        boardMessage: currentDonationBoardMessage || '',
        dropsCampaignNo: (isDropsSupported && isDropsActive) ? currentDropsCampaignNo : null
      };
    }

    function broadcastChangesSince(base) {
      if (!base) return null;
      const current = captureCurrentBroadcastState();
      const keys = Object.keys(current).filter(key => current[key] !== base[key]);
      if (!keys.length) return null;
      if (keys.some(key => key.startsWith('category') || key === 'dropsCampaignNo')) {
        for (const key of ['categoryId', 'categoryType', 'categoryValue', 'dropsCampaignNo']) {
          if (!keys.includes(key)) keys.push(key);
        }
      }
      return Object.fromEntries(keys.map(key => [key, {base:base[key], value:current[key]}]));
    }

    function setThumbnailSummary(hasThumb, dirty) {
      const summary = document.getElementById('btn-thumbnail');
      const state = document.getElementById('thumbnail-summary-state');
      if (!summary || !state) return;
      state.textContent = dirty ? (hasThumb ? '변경 예정' : '삭제 예정') : (hasThumb ? '등록됨' : '미등록');
      summary.setAttribute('data-empty', String(!hasThumb && !dirty));
    }

    function updateThumbnailToolbarButton() {
      const btn = document.getElementById('btn-thumbnail');
      const summaryImg = document.getElementById('thumbnail-summary-img');
      const remove = document.getElementById('btn-remove-thumb');
      if (!btn) return;

      const thumbUrl = safeHttpUrl(currentLiveSetting.defaultThumbnailImageUrl || '');
      const hasThumb = !!thumbUrl;
      if (summaryImg) {
        if (!hasThumb) summaryImg.removeAttribute('src');
        else if (summaryImg.src !== thumbUrl) summaryImg.src = thumbUrl;
        summaryImg.classList.toggle('hidden', !hasThumb);
      }
      if (remove) remove.hidden = !hasThumb;
      btn.classList.toggle('text-[#00FFA3]', hasThumb);
      setThumbnailSummary(hasThumb, savedBroadcastBaseline && (currentLiveSetting.defaultThumbnailImageUrl || '') !== savedBroadcastBaseline.thumbnail);
    }

    const DROPS_CACHE_TTL_MS = 5000;
    const dropsCampaignDetailsCache = {};
    let dropsAccountRevision = 0;
    let dropsSelectionRevision = 0;

    function guardDropsSelection(
      categoryId = document.getElementById('category-id')?.value || '',
      categoryValue = document.getElementById('category-search')?.value || ''
    ) {
      const channel = userChannelId;
      const account = dropsAccountRevision;
      const selection = dropsSelectionRevision;
      return () => account === dropsAccountRevision && channel === userChannelId && selection === dropsSelectionRevision &&
        (document.getElementById('category-id')?.value || '') === categoryId &&
        (document.getElementById('category-search')?.value || '').trim() === categoryValue.trim();
    }

    function extractDropsCampaignNo(cat) {
      if (!cat) return null;
      if (Array.isArray(cat.dropsCampaignNos) && cat.dropsCampaignNos.length > 0) {
        const validNos = cat.dropsCampaignNos.map(Number).filter(n => !isNaN(n) && n > 0);
        if (validNos.length > 0) {
          // 배열 내 가장 최신(번호가 가장 큰) 활성 캠페인 선택
          return Math.max(...validNos);
        }
      }
      if (cat.dropsCampaignNo) {
        return Number(cat.dropsCampaignNo) || cat.dropsCampaignNo;
      }
      if (cat.dropsCampaign && cat.dropsCampaign.campaignNo) {
        return Number(cat.dropsCampaign.campaignNo) || cat.dropsCampaign.campaignNo;
      }
      return null;
    }

    async function fetchDropsCampaignDetails(campaignNo) {
      if (!campaignNo) return null;
      const stillSelected = guardDropsSelection();
      const now = Date.now();
      const cached = dropsCampaignDetailsCache[campaignNo];
      if (cached && (now - cached.ts < DROPS_CACHE_TTL_MS)) {
        return cached.details;
      }
      delete dropsCampaignDetailsCache[campaignNo];
      try {
        const res = await chzzkApi.matchDropsCampaign(campaignNo);
        if (res.ok) {
          const matchData = await res.json();
          if (stillSelected() && matchData?.supported) {
            const details = {
              campaignNo: matchData.campaignNo || campaignNo,
              title: matchData.title || '드롭스 캠페인',
              isTerminated: matchData.isTerminated,
              rewards: matchData.rewards || [],
              linkUrl: matchData.linkUrl
            };
            dropsCampaignDetailsCache[campaignNo] = { details, ts: Date.now() };
            return details;
          }
        }
      } catch (e) {
        console.warn('드롭스 캠페인 상세 조회 오류:', e);
      }
      return null;
    }

    async function refreshSelectedDrops(campaignNo, stillSelected) {
      await fetchDropsCampaignDetails(campaignNo);
      if (stillSelected() && String(currentDropsCampaignNo) === String(campaignNo)) {
        updateDropsBadgeUI();
      }
    }

    let activeChannelDrops = []; // 채널별 실시간 활성 드롭스 캠페인 목록 캐시

    function resetDropsAccount() {
      dropsAccountRevision++;
      Object.keys(dropsCampaignDetailsCache).forEach(k => delete dropsCampaignDetailsCache[k]);
      activeChannelDrops = [];
      clearDropsSelection();
      updateDropsBadgeUI();
    }

    async function fetchChannelDropsCampaigns() {
      const requestedChannel = userChannelId;
      const account = dropsAccountRevision;
      try {
        const res = await chzzkApi.getDropsCampaigns();
        if (res.ok) {
          const data = await res.json();
          if (account !== dropsAccountRevision || requestedChannel !== userChannelId) return activeChannelDrops;
          activeChannelDrops = Array.isArray(data) ? data : (data?.content?.campaignList || []);
          return activeChannelDrops;
        }
      } catch (e) {
        console.warn('채널 드롭스 캠페인 목록 조회 실패:', e);
      }
      return activeChannelDrops;
    }

    function findActiveDropsCampaign(categoryId, categoryValue) {
      if (!activeChannelDrops || activeChannelDrops.length === 0) return null;
      const targetIdStr = categoryId ? String(categoryId).trim() : '';
      const targetValStr = categoryValue ? String(categoryValue).trim().toLowerCase() : '';

      return activeChannelDrops.find(c => {
        const catId = c.categoryId || c.category?.categoryId || '';
        const catVal = c.categoryValue || c.category?.categoryValue || '';
        if (targetIdStr && catId && String(catId).trim() === targetIdStr) return true;
        if (targetValStr && catVal && String(catVal).trim().toLowerCase() === targetValStr) return true;
        return false;
      }) || null;
    }

    function clearDropsSelection() {
      currentDropsCampaignNo = null;
      isDropsSupported = false;
      isDropsActive = false;
    }

    async function checkCategoryDropsSupport(keyword, targetId, activate = true) {
      if (!keyword && !targetId) return;
      const stillSelected = guardDropsSelection(targetId || '', keyword || '');
      try {
        if (activeChannelDrops.length === 0 && userChannelId) {
          await fetchChannelDropsCampaigns();
        }
        if (!stillSelected()) return;

        const matched = findActiveDropsCampaign(targetId, keyword);
        if (matched && matched.campaignNo) {
          currentDropsCampaignNo = matched.campaignNo;
          isDropsSupported = true;
          if (activate) isDropsActive = true;
          updateDropsBadgeUI();
          checkBroadcastStateDirty();
          await refreshSelectedDrops(matched.campaignNo, stillSelected);
          return;
        }

        // 활성 목록에 없는 드롭스는 카테고리 검색 결과로 한 번 더 확인한다.
        const results = await fetchCategoriesApi(keyword || targetId);
        if (!stillSelected()) return;
        const match = results.find(item => (targetId && item.categoryId === targetId) || (item.categoryValue && keyword && item.categoryValue.toLowerCase() === keyword.toLowerCase())) || results[0];
        if (match) {
          const dropsNo = extractDropsCampaignNo(match);
          if (dropsNo) {
            const details = await fetchDropsCampaignDetails(dropsNo);
            if (!stillSelected()) return;
            if (details && !details.isTerminated) {
              currentDropsCampaignNo = dropsNo;
              isDropsSupported = true;
              if (activate) isDropsActive = true;
              updateDropsBadgeUI();
              checkBroadcastStateDirty();
              return;
            }
          }
        }

        clearDropsSelection();
        updateDropsBadgeUI();
      } catch (e) {
        console.warn('드롭스 지원 여부 확인 오류', e);
      }
    }

    // ── 드롭스(Drops) 캠페인 원클릭 토글 뱃지 & 보상 툴팁 UI ──

    function updateDropsBadgeUI() {
      const btn = document.getElementById('badge-drops-toggle');
      if (!document.getElementById('category-error-msg')?.classList.contains('hidden')) {
        btn?.classList.add('hidden');
        return;
      }
      const text = document.getElementById('drops-toggle-text');
      const tooltip = document.getElementById('drops-reward-tooltip');
      const tooltipTitle = document.getElementById('drops-tooltip-title');
      const tooltipRewards = document.getElementById('drops-tooltip-rewards');
      if (!btn || !text) return;

      if (!isDropsSupported || !currentDropsCampaignNo) {
        btn.classList.add('hidden');
        if (tooltip) tooltip.classList.add('!hidden');
        return;
      }

      btn.classList.remove('hidden');
      if (tooltip) tooltip.classList.remove('!hidden');

      btn.setAttribute('aria-pressed', String(isDropsActive));
      text.textContent = isDropsActive ? '드롭스 ON' : '드롭스 OFF';

      const details = dropsCampaignDetailsCache[currentDropsCampaignNo]?.details;
      if (tooltipTitle) {
        const titleText = details?.title || '드롭스 보상';
        const safeLink = safeHttpUrl(details?.linkUrl || '');
        if (safeLink) {
          let extIcon = null;
          if (typeof document.createElementNS === 'function') {
            extIcon = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
            extIcon.setAttribute('width', '10');
            extIcon.setAttribute('height', '10');
            extIcon.setAttribute('viewBox', '0 0 24 24');
            extIcon.setAttribute('fill', 'none');
            extIcon.setAttribute('stroke', 'currentColor');
            extIcon.setAttribute('stroke-width', '2.5');
            extIcon.setAttribute('class', 'shrink-0');
            const p1 = document.createElementNS('http://www.w3.org/2000/svg', 'path');
            p1.setAttribute('d', 'M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6');
            const p2 = document.createElementNS('http://www.w3.org/2000/svg', 'polyline');
            p2.setAttribute('points', '15 3 21 3 21 9');
            const p3 = document.createElementNS('http://www.w3.org/2000/svg', 'line');
            p3.setAttribute('x1', '10'); p3.setAttribute('y1', '14'); p3.setAttribute('x2', '21'); p3.setAttribute('y2', '3');
            extIcon.appendChild(p1);
            extIcon.appendChild(p2);
            extIcon.appendChild(p3);
          }
          tooltipTitle.replaceChildren(
            domEl('a', {
              href: safeLink,
              target: '_blank',
              className: 'underline truncate flex items-center gap-1 cursor-pointer',
              title: '드롭스 안내 페이지 열기 (기본 브라우저)',
              on: {
                click: (e) => {
                  e.preventDefault();
                  openExternalUrl(safeLink, '드롭스 상세 안내');
                }
              }
            },
              domEl('span', { className: 'truncate', text: titleText }),
              extIcon
            )
          );
        } else {
          tooltipTitle.textContent = titleText;
        }
      }
      if (tooltipRewards) {
        if (!details || !details.rewards || details.rewards.length === 0) {
          tooltipRewards.replaceChildren(
            domEl('div', { className: 'text-[10px] text-slate-400 py-1.5 text-center', text: '등록된 보상 정보가 없습니다.' })
          );
        } else {
          tooltipRewards.replaceChildren(...details.rewards.map(r => {
            const safeImg = safeHttpUrl(r.imageUrl || '');
            return domEl('div', { className: 'flex items-center gap-2 p-1.5 rounded-lg drops-reward-card border' },
              domEl('div', { className: 'w-8 h-8 rounded-md drops-reward-art border flex items-center justify-center p-0.5 shrink-0 overflow-hidden' },
                safeImg
                  ? domEl('img', {
                      src: safeImg,
                      alt: '',
                      className: 'w-full h-full object-contain',
                      on: { error: (e) => { if (e.currentTarget.parentElement) e.currentTarget.parentElement.textContent = '—'; } }
                    })
                  : domEl('span', { className: 'text-xs', text: '—' })
              ),
              domEl('div', { className: 'min-w-0 flex-1' },
                r.conditionText ? domEl('div', { className: 'text-[9.5px] text-slate-400 font-medium leading-none mb-0.5', text: r.conditionText }) : null,
                domEl('div', { className: 'text-[10.5px] font-bold text-white leading-snug break-keep', text: r.name || '' })
              )
            );
          }));
        }
      }
    }

    function toggleDropsCampaign() {
      if (!isDropsSupported) return;
      isDropsActive = !isDropsActive;
      updateDropsBadgeUI();
      checkBroadcastStateDirty();
      showToast(isDropsActive ? '🎁 드롭스 활성화' : '🎁 드롭스 비활성화', 'info', isDropsActive ? '이번 방송에 드롭스 보상이 적용됩니다.' : '이번 방송에서 드롭스 보상이 제외됩니다.');
    }

    function updateSavedBroadcastBaseline() {
      savedBroadcastBaseline = captureCurrentBroadcastState();
      updateThumbnailToolbarButton();
      updateDropsBadgeUI();
      checkBroadcastStateDirty();
    }

    function checkBroadcastStateDirty() {
      if (!savedBroadcastBaseline) {
        setSaveButtonDirty(false);
        return false;
      }
      const cur = captureCurrentBroadcastState();
      const base = savedBroadcastBaseline;

      const titleDirty = cur.title !== base.title;
      const catDirty = (cur.categoryId !== base.categoryId || cur.categoryValue !== base.categoryValue);
      const tagsDirty = cur.tags !== base.tags;
      const thumbDirty = cur.thumbnail !== base.thumbnail;
      const adultDirty = cur.adult !== base.adult;
      const clipDirty = cur.clipActive !== base.clipActive;
      const overseasDirty = cur.overseas !== base.overseas;
      const paidDirty = cur.paidPromotion !== base.paidPromotion;
      const replayDirty = cur.replayPublishType !== base.replayPublishType;
      const wpDirty = cur.watchPartyNo !== base.watchPartyNo;
      const boardDirty = cur.boardMessage !== base.boardMessage;
      const dropsDirty = cur.dropsCampaignNo !== (base.dropsCampaignNo || null);

      const elTitle = document.getElementById('live-title');
      if (elTitle) elTitle.classList.toggle('border-dirty', titleDirty);
      const dotTitle = document.getElementById('dot-dirty-title');
      if (dotTitle) dotTitle.style.display = titleDirty ? 'inline-flex' : 'none';

      const elCatSearch = document.getElementById('category-search');
      if (elCatSearch) elCatSearch.classList.toggle('border-dirty', (catDirty || dropsDirty));
      const dotCat = document.getElementById('dot-dirty-category');
      if (dotCat) dotCat.style.display = (catDirty || dropsDirty) ? 'inline-flex' : 'none';

      const elTagBox = document.getElementById('tag-container');
      if (elTagBox) elTagBox.classList.toggle('border-dirty', tagsDirty);
      const dotTags = document.getElementById('dot-dirty-tags');
      if (dotTags) dotTags.style.display = tagsDirty ? 'inline-flex' : 'none';

      const elThumbBtn = document.getElementById('btn-thumbnail');
      if (elThumbBtn) elThumbBtn.classList.toggle('border-dirty', thumbDirty);
      const dotThumb = document.getElementById('dot-dirty-thumbnail');
      if (dotThumb) dotThumb.style.display = thumbDirty ? 'inline-flex' : 'none';
      setThumbnailSummary(!!cur.thumbnail, thumbDirty);

      const elWpSelect = document.getElementById('select-watch-party');
      if (elWpSelect) elWpSelect.classList.toggle('border-dirty', wpDirty);
      const elWpTrigger = document.getElementById('watch-party-trigger');
      if (elWpTrigger) elWpTrigger.classList.toggle('border-dirty', wpDirty);
      const dotWp = document.getElementById('dot-dirty-watch-party');
      if (dotWp) dotWp.style.display = wpDirty ? 'inline-flex' : 'none';

      [
        ['btn-opt-replay', replayDirty],
        ['btn-opt-adult', adultDirty],
        ['btn-opt-clip', clipDirty],
        ['btn-opt-overseas', overseasDirty],
        ['btn-opt-paid', paidDirty]
      ].forEach(([id, dirty]) => {
        document.getElementById(id)?.classList.toggle('is-dirty', dirty);
      });

      const dirtyCount = [
        titleDirty, catDirty || dropsDirty, tagsDirty, thumbDirty,
        adultDirty, clipDirty, overseasDirty, paidDirty,
        replayDirty, wpDirty, boardDirty
      ].filter(Boolean).length;
      const isDirty = dirtyCount > 0;

      setSaveButtonDirty(isDirty, dirtyCount);
      if (typeof updatePresetToolbarLabel === 'function') updatePresetToolbarLabel();
      return isDirty;
    }

    function setSaveButtonDirty(isDirty, dirtyCount = 0) {
      const btn = document.getElementById('btn-save');
      const saveText = document.getElementById('save-text');
      if (!btn) return;

      if (isDirty) {
        btn.classList.add('is-dirty');
        if (saveText) saveText.textContent = dirtyCount > 0 ? `변경사항 적용 (${dirtyCount})` : '변경사항 적용';
      } else {
        btn.classList.remove('is-dirty');
        if (saveText) saveText.textContent = '적용';
      }
    }

    function toggleStreamOptionCheckbox(inputId) {
      const el = document.getElementById(inputId);
      if (!el || el.disabled) return;
      el.checked = !el.checked;
      el.dispatchEvent(new Event('change'));
    }

    function toggleReplayMenu(event) {
      if (event) event.stopPropagation();
      const btn = document.getElementById('btn-opt-replay');
      const menu = document.getElementById('popover-replay-menu');
      if (!btn || !menu || btn.disabled) return;
      const willOpen = menu.classList.contains('hidden');
      if (willOpen && typeof closeAllPopovers === 'function') closeAllPopovers('popover-replay-menu');
      menu.classList.toggle('hidden', !willOpen);
      btn.setAttribute('aria-expanded', String(willOpen));
    }

    function closeReplayMenu() {
      const btn = document.getElementById('btn-opt-replay');
      const menu = document.getElementById('popover-replay-menu');
      if (menu) menu.classList.add('hidden');
      if (btn) btn.setAttribute('aria-expanded', 'false');
    }

    function selectReplayPublishType(val) {
      const radios = Array.from(document.querySelectorAll('input[name="replayPublishType"]'));
      if (!radios.length || radios.every(r => r.disabled)) return;
      const target = radios.find(r => r.value === val);
      if (target) {
        target.checked = true;
        target.dispatchEvent(new Event('change'));
      }
      closeReplayMenu();
    }

    function syncStreamOptionIconButtons() {
      const replayRadios = Array.from(document.querySelectorAll('input[name="replayPublishType"]'));
      const replayLocked = replayRadios.length > 0 && replayRadios.every(r => r.disabled);
      const replayVal = replayRadios.find(r => r.checked)?.value || 'MANUAL';
      const btnReplay = document.getElementById('btn-opt-replay');
      const svgReplay = document.getElementById('svg-opt-replay');
      if (btnReplay) {
        btnReplay.disabled = replayLocked;
        btnReplay.classList.remove('is-on', 'is-manual');
        let replayLabel = '확인 후 공개';
        if (replayVal === 'AUTO') {
          btnReplay.classList.add('is-on');
          replayLabel = '자동 공개';
          if (svgReplay) {
            const ns = 'http://www.w3.org/2000/svg';
            const mk = (d) => { const p = document.createElementNS(ns, 'path'); p.setAttribute('d', d); return p; };
            svgReplay.replaceChildren(mk('M12 15V3'), mk('m7 8 5-5 5 5'), mk('M4 16v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3'));
          }
        } else if (replayVal === 'NONE') {
          replayLabel = '생성 안함';
          if (svgReplay) {
            const ns = 'http://www.w3.org/2000/svg';
            const c = document.createElementNS(ns, 'circle');
            c.setAttribute('cx', '12'); c.setAttribute('cy', '12'); c.setAttribute('r', '9');
            const l = document.createElementNS(ns, 'line');
            l.setAttribute('x1', '5.6'); l.setAttribute('y1', '5.6'); l.setAttribute('x2', '18.4'); l.setAttribute('y2', '18.4');
            svgReplay.replaceChildren(c, l);
          }
        } else {
          btnReplay.classList.add('is-manual');
          if (svgReplay) {
            const ns = 'http://www.w3.org/2000/svg';
            const c = document.createElementNS(ns, 'circle');
            c.setAttribute('cx', '12'); c.setAttribute('cy', '12'); c.setAttribute('r', '9');
            const p = document.createElementNS(ns, 'path');
            p.setAttribute('d', 'm8.5 12.5 2.5 2.5 4.5-5');
            svgReplay.replaceChildren(c, p);
          }
        }
        const label = document.getElementById('opt-replay-label');
        if (label) label.textContent = replayLabel;
        const replayTip = '다시보기: ' + replayLabel;
        btnReplay.dataset.tooltip = replayTip;
        btnReplay.setAttribute('aria-label', replayTip);
        if (replayLocked) closeReplayMenu();
      }
      document.querySelectorAll('#popover-replay-menu .replay-menu-item').forEach(item => {
        item.classList.toggle('active', item.dataset.replay === replayVal);
      });

      const syncToggle = (inputId, btnId, activeCls, onTip, offTip) => {
        const input = document.getElementById(inputId);
        const btn = document.getElementById(btnId);
        if (!input || !btn) return;
        const checked = !!input.checked;
        const locked = !!input.disabled;
        btn.disabled = locked;
        btn.classList.toggle(activeCls, checked);
        btn.setAttribute('aria-pressed', String(checked));
        const tip = checked ? onTip : offTip;
        btn.dataset.tooltip = tip;
        btn.setAttribute('aria-label', tip);
      };

      syncToggle('toggle-adult', 'btn-opt-adult', 'is-adult-on', '연령제한 ON', '연령제한 OFF');
      syncToggle('toggle-clip', 'btn-opt-clip', 'is-clip-on', '클립 ON', '클립 OFF');
      syncToggle('toggle-overseas', 'btn-opt-overseas', 'is-overseas-on', '해외 시청 ON', '해외 시청 OFF');
      syncToggle('toggle-paid-promotion', 'btn-opt-paid', 'is-paid-on', '유료 광고 ON', '유료 광고 OFF');
    }

    // ===== Live Status & Real-time Viewers Polling (방송 중: 10초 실시간 갱신, 오프라인: 15초) =====
    let liveCheckTimeout = null;
    let pendingLiveStatus = null;
    let isCurrentlyLive = false;
    let currentViewerCount = 0;
    let showViewerCountState = false;

    let lastLiveCheck = '';
    let liveStatusDelayed = false;
    function resetLiveStatus() {
      lastLiveCheck = '';
      liveStatusDelayed = false;
      clearTimeout(liveCheckTimeout);
      pendingLiveStatus = null;
      isCurrentlyLive = false;
      currentViewerCount = 0;
    }

    async function checkLiveStatus() {
      clearTimeout(liveCheckTimeout);
      if (pendingLiveStatus?.channel === userChannelId) return;
      if (!userChannelId || document.hidden) {
        liveCheckTimeout = setTimeout(checkLiveStatus, 10000);
        return;
      }

      const request = pendingLiveStatus = { channel: userChannelId };
      try {
        const res = await chzzkApi.getLiveStatus();
        if (!res.ok) throw new Error('방송 상태 조회 실패');
        const content = await res.json();
        if (request !== pendingLiveStatus || request.channel !== userChannelId) return;
        if (typeof content?.isLive !== 'boolean' && !['OPEN', 'CLOSE', 'CLOSED'].includes(content?.status)) {
          throw new Error('방송 상태 확인 불가');
        }
        const isLive = content.isLive || content.status === 'OPEN';
        const viewerCount = isLive ? content.concurrentUserCount ?? 0 : 0;
        liveStatusDelayed = false;
        lastLiveCheck = new Date().toLocaleTimeString('ko-KR');
        isCurrentlyLive = isLive;
        currentViewerCount = viewerCount;
        updateLiveStatusUI(isLive, viewerCount);
        if (userChannelId && !document.hidden && typeof refreshPartyStatus === 'function' && (typeof partyPageVisible !== 'function' || !partyPageVisible())) {
          void refreshPartyStatus(false, false, true);
        }
      } catch (e) {
        if (request !== pendingLiveStatus || request.channel !== userChannelId) return;
        liveStatusDelayed = true;
        updateLiveStatusUI(isCurrentlyLive, currentViewerCount);
        console.warn('[CHZZK Dock] 라이브 상태 확인 오류:', e);
      } finally {
        if (request === pendingLiveStatus) {
          pendingLiveStatus = null;
          if (request.channel === userChannelId) {
            liveCheckTimeout = setTimeout(checkLiveStatus, isCurrentlyLive ? 10000 : 15000);
          }
        }
      }
    }

    function updateLiveStatusUI(openLive, viewerCount = 0) {
      const iconBtn = document.getElementById('header-live-icon');
      const iconSvg = document.getElementById('header-live-svg');
      const liveBadge = document.getElementById('header-live-badge');
      const elChannelName = document.getElementById('header-channel-name');
      const elChannelText = document.getElementById('header-channel-text');
      const elViewerBadge = document.getElementById('header-viewer-count');
      const elViewerVal = document.getElementById('viewer-count-val');
      if (!iconBtn) return;

      if (liveBadge) liveBadge.textContent = 'LIVE';
      if (openLive) {
        iconBtn.classList.add('is-live');
        iconBtn.style.border = '2px solid #FF4D6A';
        iconBtn.style.boxShadow = 'none';
        iconBtn.style.filter = 'none';
        iconBtn.title = '치지직 방송 중 (ON) - 클릭 시 마이페이지 보기';
        if (liveBadge) {
          liveBadge.classList.remove('hidden');
          liveBadge.classList.add('inline-flex');
        }
        if (iconSvg) {
          iconSvg.setAttribute('stroke', '#FF4D6A');
          iconSvg.classList.remove('opacity-70');
        }

        if (elViewerBadge && elViewerVal) {
          const formattedCount = Number(viewerCount || 0).toLocaleString('ko-KR');
          elViewerVal.textContent = formattedCount;
          if (showViewerCountState) {
            elViewerBadge.classList.remove('hidden');
            elViewerBadge.classList.add('flex');
            elViewerBadge.title = `실시간 동시 시청자: ${formattedCount}명 (10초 주기 실시간 반영)`;
          } else {
            elViewerBadge.classList.add('hidden');
            elViewerBadge.classList.remove('flex');
          }
        }
      } else {
        iconBtn.classList.remove('is-live');
        iconBtn.style.removeProperty('border');
        iconBtn.style.boxShadow = 'none';
        iconBtn.style.filter = 'none';
        iconBtn.title = '치지직 방송 꺼짐 (OFF) - 클릭 시 마이페이지 보기';
        if (liveBadge) {
          liveBadge.classList.add('hidden');
          liveBadge.classList.remove('inline-flex');
        }
        if (iconSvg) {
          iconSvg.setAttribute('stroke', '#64748B');
          iconSvg.classList.add('opacity-70');
        }

        if (elViewerBadge) {
          elViewerBadge.classList.add('hidden');
          elViewerBadge.classList.remove('flex');
        }
      }

      if (liveStatusDelayed) {
        if (liveBadge) {
          liveBadge.textContent = '지연';
          liveBadge.classList.remove('hidden');
          liveBadge.classList.add('inline-flex');
        }
        iconBtn.title = lastLiveCheck ? '방송 조회 지연 · 마지막 확인 ' + lastLiveCheck : '방송 상태 확인 중';
      }
      if (elChannelText && currentChannelName) {
        elChannelText.textContent = currentChannelName;
      }
      if (elChannelName) {
        elChannelName.style.display = currentChannelName ? 'inline-flex' : 'none';
        if (!currentChannelName) showSavedAccountPicker();
      }

      const popover = document.getElementById('channel-popover-menu');
      if (popover && !popover.classList.contains('hidden')) {
        renderChannelPopoverList();
      }
    }

    const obsStreamTelemetry = {
      streaming: false,
      time: '00:00:00',
      lastBroadcastAt: 0
    };

    function updateStreamElapsedBadge(patch = {}) {
      Object.assign(obsStreamTelemetry, patch);
      const elapsedEl = document.getElementById('stream-elapsed-badge');
      if (!elapsedEl) return;
      const isStreaming = !!obsStreamTelemetry.streaming;
      if (obsStreamTelemetry.streaming === null) {
        elapsedEl.classList.remove('hidden');
        elapsedEl.textContent = 'OBS 미확인';
        return;
      }
      elapsedEl.classList.toggle('hidden', !isStreaming);
      elapsedEl.textContent = isStreaming ? (obsStreamTelemetry.time || '00:00:00') : '00:00:00';
    }

    (function initMainDockObsTelemetry() {
      if (typeof window === 'undefined') return;
      let telemetryChannel = null;
      try {
        if (typeof BroadcastChannel === 'function') {
          telemetryChannel = new BroadcastChannel('chzzk_obs_telemetry');
          telemetryChannel.onmessage = (e) => {
            const sample = e?.data;
            // 끊김 알림은 마지막 수신 시각을 갱신하거나 자체 조회를 늦추지 않는다.
            if (sample?.connected === false && obsStreamTelemetry.lastBroadcastAt) {
              updateStreamElapsedBadge({ streaming: null, lastBroadcastAt: 0 });
              return;
            }
            if (sample?.connected !== true || typeof sample.streaming !== 'boolean') return;
            if (sample.streaming && !sample.time) return;
            updateStreamElapsedBadge({
              streaming: sample.streaming,
              time: sample.time || '00:00:00',
              lastBroadcastAt: Date.now()
            });
          };
        }
      } catch (_) {}

      let mainWs = null;
      let mainPollTimer = null;
      let mainReqSeq = 0;

      const connectFallbackObs = () => {
        if (typeof WebSocket !== 'function') return;
        if (Date.now() - obsStreamTelemetry.lastBroadcastAt < 3500) {
          mainPollTimer = setTimeout(connectFallbackObs, 3000);
          return;
        }
        try {
          mainWs = new WebSocket('ws://127.0.0.1:4455');
          mainWs.onmessage = (ev) => {
            try {
              const msg = JSON.parse(ev.data);
              if (msg.op === 0) {
                mainWs.send(JSON.stringify({ op: 1, d: { rpcVersion: 1 } }));
              } else if (msg.op === 2) {
                const poll = () => {
                  if (!mainWs || mainWs.readyState !== WebSocket.OPEN) return;
                  if (Date.now() - obsStreamTelemetry.lastBroadcastAt < 3500) {
                    mainPollTimer = setTimeout(poll, 2000);
                    return;
                  }
                  mainReqSeq++;
                  mainWs.send(JSON.stringify({ op: 6, d: { requestType: 'GetStreamStatus', requestId: `mt-${mainReqSeq}` } }));
                  mainPollTimer = setTimeout(poll, 1000);
                };
                poll();
              } else if (msg.op === 7 && msg.d?.responseData && msg.d.requestStatus?.result !== false) {
                if (Date.now() - obsStreamTelemetry.lastBroadcastAt < 3500) return;
                const d = msg.d.responseData;
                if (msg.d.requestType === 'GetStreamStatus') {
                  updateStreamElapsedBadge({
                    streaming: !!d.outputActive,
                    time: (d.outputTimecode || '00:00:00').split('.')[0] || '00:00:00'
                  });
                }
              }
            } catch (_) {}
          };
          mainWs.onclose = () => {
            if (Date.now() - obsStreamTelemetry.lastBroadcastAt >= 3500) {
              if (obsStreamTelemetry.streaming) updateStreamElapsedBadge({ streaming: null });
            }
            mainPollTimer = setTimeout(connectFallbackObs, 5000);
          };
          mainWs.onerror = () => { try { mainWs.close(); } catch (_) {} };
        } catch (_) {
          mainPollTimer = setTimeout(connectFallbackObs, 5000);
        }
      };
      const initFallbackTimer = setTimeout(connectFallbackObs, 1200);
      window.addEventListener('pagehide', () => {
        clearTimeout(initFallbackTimer);
        if (mainPollTimer) { clearTimeout(mainPollTimer); mainPollTimer = null; }
        try { if (mainWs) mainWs.close(); } catch (_) {}
        try { if (telemetryChannel) telemetryChannel.close(); } catch (_) {}
      }, { once: true });
    })();

    let channelPopoverPollTimer = null;
    let channelSessionsFetchInFlight = false;

    function stopChannelPopoverPolling() {
      if (channelPopoverPollTimer) {
        clearInterval(channelPopoverPollTimer);
        channelPopoverPollTimer = null;
      }
    }

    function startChannelPopoverPolling() {
      stopChannelPopoverPolling();
      channelPopoverPollTimer = setInterval(() => {
        const menu = document.getElementById('channel-popover-menu');
        if (!menu || menu.classList.contains('hidden')) {
          stopChannelPopoverPolling();
          return;
        }
        renderChannelPopoverList(true);
      }, 10000);
    }

    function toggleChannelMenu() {
      const menu = document.getElementById('channel-popover-menu');
      if (!menu) return;
      const isHidden = menu.classList.contains('hidden');
      if (isHidden) {
        if (typeof closeAllPopovers === 'function') closeAllPopovers('channel-popover-menu');
        menu.classList.remove('hidden');
        renderChannelPopoverList();
        startChannelPopoverPolling();
      } else {
        menu.classList.add('hidden');
        stopChannelPopoverPolling();
      }
    }

    let cachedSessions = null;

    function sessionListWithLastNames(sessions) {
      return sessions.map(item => {
        const last = cachedSessions?.[item.index];
        if (!item.check_failed || !last?.channel_id || last.list_revision !== item.list_revision) return item;
        return { ...item, channel_name: last.channel_name, channel_id: last.channel_id, profile_image_url: last.profile_image_url };
      });
    }

    function showSavedAccountPicker() {
      if (!cachedSessions?.length || userChannelId) return;
      const button = document.getElementById('header-channel-name');
      const text = document.getElementById('header-channel-text');
      if (!button || !text) return;
      text.textContent = '저장 계정 선택';
      button.style.display = 'inline-flex';
      document.getElementById('header-login-required-btn').style.display = 'none';
    }

    function renderSessionItems(sessions) {
      const listContainer = document.getElementById('channel-list-items');
      if (!listContainer) return;
      if (!sessions || sessions.length === 0) {
        listContainer.replaceChildren(
          domEl('div', { className: 'p-2 text-center text-[10px] text-slate-400', text: '연동된 계정이 없습니다.' })
        );
        return;
      }
      const focused = document.activeElement;
      const card = focused?.closest?.('.channel-session-card');
      const action = card ? Array.from(card.querySelectorAll('button')).indexOf(focused) : -1;
      const previous = card?.dataset.session;
      listContainer.replaceChildren(...sessions.map(s => {
        const isActive = s.active;
        const isExp = s.expired;
        const isAvatarLive = Boolean(isActive && isCurrentlyLive);
        const avatarStateCls = isAvatarLive ? 'is-live' : '';
        const safeAvatar = safeHttpUrl(s.profile_image_url || '');
        const fallbackAvatar = () => domEl('div', {
          className: `channel-session-avatar ${avatarStateCls} w-10 h-10 rounded-full flex items-center justify-center text-sm flex-shrink-0`,
          text: '📺'
        });
        const avatarEl = safeAvatar
          ? domEl('img', {
              src: safeAvatar,
              className: `channel-session-avatar ${avatarStateCls} w-10 h-10 rounded-full object-cover flex-shrink-0`,
              alt: '',
              on: { error: (e) => { if (e.currentTarget.replaceWith) e.currentTarget.replaceWith(fallbackAvatar()); } }
            })
          : fallbackAvatar();

        const activeBadge = isActive
          ? domEl('span', { className: 'channel-session-badge text-[8.5px] px-1 py-0.2 rounded font-bold border', text: '사용 중' })
          : null;
        const expiredBadge = isExp
          ? domEl('span', { className: 'channel-session-badge is-expired text-[8.5px] px-1 py-0.2 rounded font-bold border', text: '⚠️ 만료됨' })
          : null;

        const followerText = (typeof s.follower_count === 'number')
          ? `팔로워 ${s.follower_count.toLocaleString()}`
          : '';
        const channelName = s.check_failed && s.channel_id ? '다시 확인 · ' + s.channel_name : s.channel_name || '치지직 채널';

        return domEl('div', {
          className: `channel-session-card ${isActive ? 'is-current' : ''} flex items-center justify-between p-1.5 rounded-lg border transition-colors group cursor-pointer`,
          dataset: { session: s.list_revision + ':' + s.index }
        },
          domEl('button', {
            type: 'button', className: 'flex items-center gap-2 min-w-0 pr-1 flex-1',
            on: { click: () => s.check_failed ? renderChannelPopoverList(true) :
              handleSessionCardClick(s.index, isExp, isActive, s.list_revision) }
          },
            avatarEl,
            domEl('div', { className: 'min-w-0 flex-1' },
              domEl('div', { className: 'flex items-center gap-1' },
                domEl('span', { className: 'channel-session-name text-[14px] font-bold truncate', text: channelName }),
                activeBadge,
                expiredBadge
              ),
              domEl('div', { className: 'channel-session-meta flex items-center gap-1.5 text-[10px] min-w-0' },
                followerText ? domEl('span', { className: 'font-semibold tabular-nums shrink-0', text: followerText }) : null,
                (followerText && s.channel_id) ? domEl('span', { className: 'shrink-0', text: '·' }) : null,
                domEl('span', { className: 'text-[9px] font-mono truncate', text: s.channel_id || (isExp ? '재로그인 필요' : '') })
              )
            )
          ),
          domEl('div', {
            className: 'flex items-center gap-1 flex-shrink-0',
            on: { click: (e) => e.stopPropagation() }
          },
            s.channel_id ? domEl('button', {
              type: 'button',
              className: 'channel-session-action w-6 h-6 rounded-md border flex items-center justify-center transition-colors cursor-pointer',
              title: '방송 바로가기 (브라우저)',
              on: { click: () => openExternalUrl(`https://chzzk.naver.com/live/${encodeURIComponent(s.channel_id)}`, channelName) }
            }, domEl('span', { className: 'text-xs leading-none', text: '🌐' })) : null,
            domEl('button', {
              type: 'button',
              className: 'channel-session-action is-destructive w-6 h-6 rounded-md border flex items-center justify-center transition-colors cursor-pointer',
              title: '계정 연동 해제',
              on: { click: () => removeAccountSession(s.index, s.list_revision) }
            }, domEl('span', { className: 'text-xs leading-none', text: '🗑️' }))
          )
        );
      }));
      if (previous && action >= 0) {
        const next = Array.from(listContainer.children).find(el => el.dataset.session === previous);
        next?.querySelectorAll('button')[action]?.focus({ preventScroll: true });
      }
    }

    async function renderChannelPopoverList(silent = false) {
      const listContainer = document.getElementById('channel-list-items');
      if (!listContainer) return;

      // SWR: 캐시가 존재하면 로딩 문구 없이 즉시 이전 데이터 렌더링 (깜빡임 원천 차단)
      if (!silent) {
        if (cachedSessions && cachedSessions.length > 0) {
          renderSessionItems(cachedSessions);
        } else {
          const loading = document.createElement('div');
          loading.className = 'p-2 text-center text-[10px] text-slate-400';
          loading.textContent = '계정 목록 불러오는 중...';
          listContainer.replaceChildren(loading);
        }
      }

      if (channelSessionsFetchInFlight) return;
      channelSessionsFetchInFlight = true;
      try {
        const res = await apiFetch('/sessions');
        if (!res.ok) throw new Error('세션 목록 조회 실패');
        const data = await res.json();
        cachedSessions = sessionListWithLastNames(data.sessions || []);
        renderSessionItems(cachedSessions);
      } catch (e) {
        if (!silent && !cachedSessions) {
          const failed = document.createElement('div');
          failed.className = 'p-2 text-center text-[10px] text-rose-400';
          failed.textContent = '계정 목록 불러오기 실패';
          listContainer.replaceChildren(failed);
        }
      } finally {
        channelSessionsFetchInFlight = false;
      }
    }

    function clearAccountCaches() {
      window.feverTime?.reset();
      window.__resolveConfirmModal?.(false);
      broadcastAccountGeneration++;
      window.resetThumbnailAccountState?.();
      if (typeof updateSelectedCategory === 'function') updateSelectedCategory(true);
      resetLiveStatus();
      updateLiveStatusUI(false);
      broadcastRevision = null;
      broadcastLoadSequence++;
      if (typeof resetPartyAccountState === 'function') resetPartyAccountState();
      window.chatSettings?.reset();
      if (typeof resetDonationAccountState === 'function') resetDonationAccountState();
      broadcastSettingsLoaded = false;
      savedBroadcastBaseline = null;
      currentLiveSetting.defaultThumbnailImageUrl = null;
      updateThumbnailToolbarButton();
      window.myPageAccountChanged?.('');
      resetDropsAccount();
      livePopularCategories = [];
      livePopularCategoriesLastFetch = 0;
      if (typeof categoryPosterCache !== 'undefined' && categoryPosterCache) {
        categoryPosterCache.clear();
      }
      if (typeof categoryStatsCache !== 'undefined' && categoryStatsCache) {
        categoryStatsCache.clear();
      }
      if (typeof cachedNewsFeeds !== 'undefined') cachedNewsFeeds = [];
    }

    async function refreshActiveSession() {
      if (typeof closeAccountSourceUrls === 'function') closeAccountSourceUrls();
      window.remoteLive?.reset();
      clearAccountCaches();
      cachedSessions = null;
      serverConfig = {};
      userChannelId = "";
      currentChannelName = "";
      currentChannelAvatarUrl = "";
      const sequence = sessionBootstrapSequence + 1;
      const channelId = await updateConnectionStatus();
      if (sequence !== sessionBootstrapSequence) return userChannelId;
      if (channelId) await loadCurrentSettings(true);
      if (!channelId) window.closeMyPageModal?.();
      return channelId;
    }

    function refreshChangedSessionList(res) {
      if (res.status !== 409) return false;
      cachedSessions = null;
      renderChannelPopoverList();
      showToast('계정 목록이 바뀌었어요', 'warn', '목록을 확인하고 다시 선택해 주세요.');
      return true;
    }

    async function handleSessionCardClick(index, isExpired, isActive, listRevision) {
      if (isActive && !isExpired) {
        toggleChannelMenu();
        if (!userChannelId) await initConnection();
        return;
      }
      if (isExpired) {
        showToast('⚠️ 세션 만료', 'warn', '네이버 로그인이 만료되었습니다. 다시 로그인해 주세요.');
        toggleChannelMenu();
        startWebviewLogin();
        return;
      }
      try {
        const res = await apiFetch('/switch-session', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ index, listRevision })
        });
        if (res.ok) {
          showToast('계정 전환 완료', 'success', '선택한 계정으로 전환되었습니다.');
          toggleChannelMenu();
          await refreshActiveSession();
        } else if (!refreshChangedSessionList(res)) {
          showToast('계정 전환 실패', 'error', '세션을 전환할 수 없습니다.');
        }
      } catch (e) {
        showToast('오류', 'error', e.message);
      }
    }

    async function removeAccountSession(index, listRevision) {
      if (index === 0) return handleLogout(listRevision);
      const ok = await showConfirmModal({
        title: '계정 연동 해제',
        message: '해당 치지직 계정 연동을 해제하시겠습니까?',
        submessage: '금고에서 세션이 삭제됩니다.',
        confirmText: '연동 해제',
        cancelText: '취소',
        danger: true,
        icon: '🗑️'
      });
      if (!ok) return;

      try {
        const res = await apiFetch('/remove-session', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ index, listRevision })
        });
        if (res.ok) {
          cachedSessions = null; // 캐시 무효화
          showToast('계정 연동 해제', 'info', '계정이 삭제되었습니다.');
          renderChannelPopoverList();
        } else if (!refreshChangedSessionList(res)) {
          showToast('삭제 실패', 'error', '계정 삭제에 실패했습니다.');
        }
      } catch (e) {
        showToast('오류', 'error', e.message);
      }
    }

    function updatePanelScrollLock() {
      const hasOpenPanel = document.querySelector('.settings-panel.open') !== null;
      if (typeof syncDockBackground === 'function') syncDockBackground(hasOpenPanel);
      if (hasOpenPanel) {
        document.body.classList.add('panel-open');
      } else {
        document.body.classList.remove('panel-open');
      }
    }

    function setBroadcastFormLocked(locked) {
      const card = document.getElementById('card-broadcast');
      const titleInput = document.getElementById('live-title');
      const catInput = document.getElementById('category-search');
      if (titleInput) titleInput.readOnly = locked;
      if (catInput) catInput.readOnly = locked;
      if (card) {
        if (locked) {
          card.classList.add('opacity-75');
        } else {
          card.classList.remove('opacity-75');
        }
      }
    }

    // 로그인 전에는 웹뷰 실행 요청도 보내지 않는다.
    function checkLoginGuard(actionName) {
      const hasCookies = (serverConfig.nid_aut && serverConfig.nid_ses);
      if (!userChannelId && !hasCookies) {
        showToast('🔒 네이버 로그인 필요', 'warn', (actionName ? actionName + '을(를) 사용하려면 ' : '') + '네이버 로그인이 필요합니다. 상단 "로그인 필요" 박스를 눌러 로그인해 주세요.');
        const elLoginBox = document.getElementById('header-login-required-btn');
        if (elLoginBox) {
          elLoginBox.classList.add('live-soft-glow');
          setTimeout(() => elLoginBox.classList.remove('live-soft-glow'), 2500);
        }
        return false;
      }
      return true;
    }

    function toggleSettings() {
      toggleSidePanel('settings-panel', {
        onOpen: () => {
          if (typeof checkObsScriptStatus === 'function') checkObsScriptStatus();
          if (typeof loadAllDockSettings === 'function') loadAllDockSettings();
        }
      });
    }

    function switchSettingsTab(tabName) {
      const tabs = ['general', 'ui', 'shortcuts', 'info'];
      const normalized = tabs.includes(tabName) ? tabName : 'general';
      tabs.forEach(t => {
        const btn = document.getElementById(`tab-btn-${t}`);
        const content = document.getElementById(`tab-content-${t}`);
        btn?.setAttribute('aria-pressed', String(t === normalized));
        if (t === normalized) {
          if (btn) btn.classList.add('active');
          if (content) content.classList.remove('hidden');
        } else {
          if (btn) btn.classList.remove('active');
          if (content) content.classList.add('hidden');
        }
      });
    }

    function onReplayNoneClicked() {
      const elWp = document.getElementById('select-watch-party');
      if (elWp && elWp.value) {
        showToast('다시보기 고정 안내', 'warn', '같이보기 방송 중에는 규정에 따라 다시보기가 생성되지 않도록 고정되어 있습니다.');
        return;
      }
      showToast('다시보기 미생성 주의', 'warn', '생성 안 함 선택 시 방송 종료 후 다시보기가 저장되지 않으며 복구할 수 없습니다.');
    }

    let lastWatchPartyRefreshMs = 0;

    function validateAndFallbackWatchParty(parties, showWarn = true) {
      const select = document.getElementById('select-watch-party');
      if (!select || !select.value) return false;
      const selectedNo = String(select.value);
      const found = Array.isArray(parties)
        ? parties.find(p => String(p.watchPartyNo) === selectedNo)
        : null;
      if (!found || found.selectable === false) {
        select.value = '';
        releaseWatchPartyLock(false);
        checkBroadcastStateDirty();
        if (showWarn) {
          showToast(
            '같이보기 사용 불가 안내',
            'warn',
            '선택했던 같이보기가 종료되었거나 변경되어 "사용 안 함"으로 전환되었습니다.'
          );
        }
        return true;
      }
      return false;
    }

    async function fetchAndRenderWatchParties() {
      const requestedChannel = userChannelId;
      const wpRes = await chzzkApi.getWatchParties();
      if (!wpRes.ok) return { ok: false, list: null };
      const wpData = await wpRes.json();
      const list = wpData.watchParties || wpData.content?.watchParties || [];
      if (!Array.isArray(list) || requestedChannel !== userChannelId) return { ok: false, list: null };
      availableWatchParties = list;
      renderWatchPartyOptions(availableWatchParties);
      return { ok: true, list };
    }

    async function reloadWatchPartiesOnly(silent = false) {
      const isSilent = silent === true;
      const icon = document.getElementById('wp-reload-icon');
      if (icon) icon.classList.add('animate-spin');
      try {
        if (!userChannelId) await resolveChannelId();
        if (!userChannelId) {
          if (!isSilent) showToast('로그인 필요', 'warn', '치지직 로그인을 먼저 확인해 주세요.');
          return null;
        }
        const wpResult = await fetchAndRenderWatchParties();
        lastWatchPartyRefreshMs = Date.now();
        if (wpResult.ok) {
          const didFallback = validateAndFallbackWatchParty(availableWatchParties, true);
          const curVal = document.getElementById('select-watch-party')?.value;
          if (!didFallback && curVal) {
            const wp = availableWatchParties.find(p => String(p.watchPartyNo) === String(curVal));
            if (wp) {
              const editedBoard = currentDonationBoardMessage;
              const preserveBoard = !savedBroadcastBaseline || editedBoard !== savedBroadcastBaseline.boardMessage;
              applyWatchPartyLock(wp, false);
              if (preserveBoard) currentDonationBoardMessage = editedBoard;
            }
          }
          if (!isSilent && !didFallback) {
            showToast('같이보기 목록 갱신', 'success', `${availableWatchParties.length}개의 방송이 조회되었습니다.`);
          }
          return availableWatchParties;
        } else if (!isSilent) {
          showToast('같이보기 목록 갱신 실패', 'error');
        }
      } catch (e) {
        if (!isSilent) showToast('통신 오류', 'error', e.message);
      } finally {
        if (icon) setTimeout(() => icon.classList.remove('animate-spin'), 350);
      }
      return null;
    }

    function renderWatchPartyOptions(parties) {
      const select = document.getElementById('select-watch-party');
      if (!select) return;
      const currentVal = select.value;
      const defaultOpt = document.createElement('option');
      defaultOpt.value = '';
      defaultOpt.textContent = '일반 방송';
      select.replaceChildren(defaultOpt);
      if (Array.isArray(parties)) {
        parties.forEach(p => {
          const opt = document.createElement('option');
          opt.value = String(p.watchPartyNo);
          const catStr = p.category && p.category.categoryValue ? ` [${p.category.categoryValue}]` : '';
          const isSelectable = p.selectable !== false;
          if (!isSelectable) {
            opt.disabled = true;
            opt.textContent = `${p.watchPartyTitle}${catStr} (선택 불가)`;
          } else {
            opt.textContent = `${p.watchPartyTitle}${catStr}`;
          }
          select.appendChild(opt);
        });
      }
      if (currentVal) {
        select.value = currentVal;
      }
    }

    let currentDonationBoardMessage = '';
    let preWatchPartySnapshot = null;

    function capturePreWatchPartySnapshot() {
      const replayChecked = document.querySelector('input[name="replayPublishType"]:checked')?.value || 'MANUAL';
      return {
        categoryId: document.getElementById('category-id')?.value || '',
        categoryType: document.getElementById('category-type')?.value || '',
        categorySearch: document.getElementById('category-search')?.value || '',
        categoryConfirmedValue: document.getElementById('category-search')?.dataset.confirmedValue,
        adult: document.getElementById('toggle-adult')?.checked ?? false,
        clip: document.getElementById('toggle-clip')?.checked ?? true,
        overseas: document.getElementById('toggle-overseas')?.checked ?? true,
        replay: replayChecked,
        chatDonation: document.getElementById('toggle-chat-donation')?.checked ?? false
      };
    }

    var dismissedWatchPartyNotices = {};
    const WATCH_PARTY_NOTICE_DEFINITIONS = [
      {
        index: '0',
        shouldShow: (wp) => Boolean(wp && wp.hasLiveRestartTrigger),
        icon: '🔄',
        title: '같이보기 송출 재정비 안내',
        message: '이 같이보기는 원활한 방송을 위해 자동으로 송출 장비를 재설정합니다.\n\n• 송출 프로그램(OBS/Prism 등)의 [설정 > 고급 > 자동으로 다시 연결] 옵션을 반드시 켜주세요.\n• 같이보기 on/off 시 송출이 잠시 끊겼다가 자동 재시작되며 안내 화면이 노출됩니다.\n• 채팅과 후원 참여 내역은 모두 유지됩니다.\n• 다시보기는 분할된 영상으로 저장됩니다.'
      },
      {
        index: '1',
        shouldShow: (wp) => Boolean(wp && wp.midRollAdIntegrationControl),
        icon: '📢',
        title: '안내',
        message: '선택하신 같이보기는 중간광고를 직접 제어할 수 없으며, 콘텐츠 흐름에 따라 적절한 시점에 중간광고가 재생됩니다.'
      }
    ];

    function showWatchPartyNoticesFor(wp) {
      const pending = WATCH_PARTY_NOTICE_DEFINITIONS.filter(def => def.shouldShow(wp) && !dismissedWatchPartyNotices[def.index]);
      if (pending.length === 0) return;

      let cursor = 0;
      function showNext() {
        if (cursor >= pending.length) return;
        const def = pending[cursor++];
        const saveIfDismissed = (checked) => {
          if (checked) {
            dismissedWatchPartyNotices[def.index] = true;
            if (typeof saveAppSettingField === 'function') {
              saveAppSettingField('dismissed_watch_party_notices', dismissedWatchPartyNotices);
            }
          }
          setTimeout(showNext, 0);
        };
        showNoticeModal({
          icon: def.icon,
          title: def.title,
          message: def.message,
          checkboxLabel: '다시 보지 않음',
          onConfirm: saveIfDismissed,
          onDismiss: () => {
            const checked = Boolean(document.getElementById('confirm-modal-checkbox')?.checked);
            saveIfDismissed(checked);
          }
        });
      }
      showNext();
    }

    function onBoardMessageInput(val) {
      currentDonationBoardMessage = (val || '').slice(0, 25);
      const preview = document.getElementById('preview-board-banner');
      const count = document.getElementById('count-board-message');
      if (count) count.textContent = `${currentDonationBoardMessage.length}/25`;
      if (preview) {
        preview.textContent = currentDonationBoardMessage || '원하는 대로 전광판 메시지를 입력해보세요!';
        preview.className = currentDonationBoardMessage
          ? 'text-xs font-bold text-[#00FFA3] tracking-wide break-all min-h-[18px]'
          : 'text-xs font-bold text-slate-300 tracking-wide break-all min-h-[18px]';
      }
    }

    function setBoardMessagePreset(text) {
      const input = document.getElementById('input-board-message');
      if (input) {
        input.value = text;
        onBoardMessageInput(text);
      }
    }

    async function openDonationBoardModal() {
      const modal = document.getElementById('modal-donation-board');
      const input = document.getElementById('input-board-message');
      const presetsBox = document.getElementById('board-preset-chips');
      const selectedPartyNo = String(activeWatchParty?.watchPartyNo || '');
      const channelAtOpen = userChannelId;
      const draftMessage = currentDonationBoardMessage;
      const keepDraft = savedBroadcastBaseline && draftMessage !== savedBroadcastBaseline.boardMessage;

      try {
        const res = await chzzkApi.getBroadcast();
        if (res.ok) {
          const liveData = await res.json();
          const content = liveData.content || liveData;
          if (channelAtOpen !== userChannelId || String(activeWatchParty?.watchPartyNo || '') !== selectedPartyNo) return;
          if (content && content.watchParty && String(content.watchParty.watchPartyNo) === selectedPartyNo) {
            activeWatchParty = content.watchParty;
            if (content.watchParty.donationBoardInfo) {
              currentDonationBoardMessage = keepDraft || currentDonationBoardMessage !== draftMessage ? currentDonationBoardMessage : (content.watchParty.donationBoardInfo.channelDonationBoardMessage || content.watchParty.donationBoardInfo.message || '');
            }
          }
        }
      } catch (_) {}

      if (channelAtOpen !== userChannelId || String(activeWatchParty?.watchPartyNo || '') !== selectedPartyNo) return;
      if (!activeWatchParty || !activeWatchParty.donationBoardInfo) return;

      if (input) {
        input.value = currentDonationBoardMessage;
        onBoardMessageInput(currentDonationBoardMessage);
      }

      if (presetsBox) {
        const msgs = activeWatchParty.donationBoardInfo.defaultMessages || [];
        presetsBox.replaceChildren(...msgs.map(m =>
          domEl('button', {
            type: 'button',
            className: 'px-2 py-1 rounded bg-[#161F2E] hover:bg-[#1E2738] border border-[#1E2738] text-[11px] text-slate-200 hover:text-[#00FFA3] cursor-pointer transition-colors text-left truncate max-w-full',
            text: m.text || '',
            on: { click: () => setBoardMessagePreset(m.text || '') }
          })
        ));
      }

      if (modal) modal.classList.remove('hidden');
    }

    function closeDonationBoardModal() {
      const modal = document.getElementById('modal-donation-board');
      if (modal) modal.classList.add('hidden');
      checkBroadcastStateDirty();
    }

    let donationBoardSaving = false;
    async function saveDonationBoardNow() {
      if (donationBoardSaving || !activeWatchParty?.donationBoardInfo) return;
      const channel = userChannelId;
      const partyNo = Number(activeWatchParty.watchPartyNo);
      const message = currentDonationBoardMessage;
      const button = document.getElementById('btn-save-donation-board');
      donationBoardSaving = true;
      if (button) button.disabled = true;
      try {
        const response = await chzzkApi.saveDonationBoard({message,watchPartyNo:partyNo},channel);
        if (channel !== userChannelId) return;
        if (!response.ok) {
          const error = await response.json().catch(() => ({}));
          throw new Error(error.message || '전광판을 저장하지 못했습니다.');
        }
        syncBroadcastFromDock({channelDonationBoardMessage:message,_dockRevision:response.headers?.get('X-ChzzkDock-Revision') || broadcastRevision});
        if (Number(activeWatchParty?.watchPartyNo) === partyNo && currentDonationBoardMessage === message) closeDonationBoardModal();
        showToast('전광판 저장 완료','success','다른 방송 설정은 변경하지 않았습니다.');
      } catch(error) {
        if (channel === userChannelId) showToast('전광판 저장 실패','error',error.message);
      } finally {
        donationBoardSaving = false;
        if (button) button.disabled = false;
      }
    }

    function setWatchPartyCategoryLock(locked) {
      const search = document.getElementById('category-search');
      const clear = document.getElementById('category-clear');
      const icon = document.getElementById('lock-category');
      if (search) search.disabled = locked;
      if (clear) clear.style.display = !locked && document.getElementById('category-id')?.value ? 'block' : 'none';
      document.getElementById('category-wrapper')?.classList.toggle('locked-by-party', locked);
      if (icon) icon.style.display = locked ? 'inline' : 'none';
    }

    function applyWatchPartyLock(wp, showNotify = true) {
      activeWatchParty = wp;
      window.updateWatchPartyViewerNotice?.();
      const isRs = !!(wp && wp.watchPartyType === 'RS');
      const badge = document.getElementById('watch-party-badge');
      if (badge) {
        badge.hidden = false;
        badge.textContent = isRs ? '같이보기+' : '같이보기';
      }
      const notice = document.getElementById('watch-party-notice');
      if (notice) notice.style.display = 'flex';

      const elCatSearch = document.getElementById('category-search');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      const categoryLocked = !!(wp?.category?.categoryId || wp?.category?.categoryValue);
      if (categoryLocked) {
        if (elCatId) elCatId.value = wp.category.categoryId || '';
        if (elCatType) elCatType.value = wp.category.categoryType || 'ENTERTAINMENT';
        if (elCatSearch) elCatSearch.value = wp.category.categoryValue || wp.category.categoryId || '';
      } else {
        // 강제되는 카테고리가 없는 경우 기본값 talk 적용 (수정 가능)
        if (showNotify || !elCatId || !elCatId.value) {
          if (elCatId) elCatId.value = 'talk';
          if (elCatType) elCatType.value = 'ETC';
          if (elCatSearch) elCatSearch.value = 'talk';
        }
      }
      if (elCatSearch && (categoryLocked || elCatId?.value === 'talk')) elCatSearch.dataset.confirmedValue = elCatSearch.value;
      setWatchPartyCategoryLock(categoryLocked);
      if (typeof updateSelectedCategory === 'function') updateSelectedCategory();

      renderTags();

      const elOverseas = document.getElementById('toggle-overseas');
      if (elOverseas && wp && wp.krOnlyViewing !== undefined) {
        elOverseas.checked = !wp.krOnlyViewing;
        elOverseas.disabled = true;
      }

      const isClipLocked = !!(wp && wp.clipActive === false);
      const elClip = document.getElementById('toggle-clip');
      if (elClip) {
        if (isClipLocked) elClip.checked = false;
        elClip.disabled = isClipLocked;
      }

      const isReplayLocked = !!(wp && wp.allowReplayVideo === false);
      document.querySelectorAll('input[name="replayPublishType"]').forEach(r => {
        if (isReplayLocked) r.checked = (r.value === 'NONE');
        r.disabled = isReplayLocked;
      });

      const isAdultLocked = !!(wp && wp.adult);
      const elAdult = document.getElementById('toggle-adult');
      if (elAdult) {
        if (isAdultLocked) elAdult.checked = true;
        elAdult.disabled = isAdultLocked;
      }

      // 같이보기+(RS)는 채팅 후원이 필수다.
      if (isRs) {
        const elChatDonation = document.getElementById('toggle-chat-donation');
        if (elChatDonation && !elChatDonation.checked) {
          elChatDonation.checked = true;
          if (typeof updateDonationDetailButtonsState === 'function') {
            updateDonationDetailButtonsState();
          }
        }
      }

      const btnBoard = document.getElementById('btn-open-donation-board');
      if (btnBoard) btnBoard.style.display = wp?.donationBoardInfo ? 'inline-flex' : 'none';
      currentDonationBoardMessage = wp?.donationBoardInfo?.channelDonationBoardMessage || '';

      const lockedItems = [];
      if (categoryLocked) lockedItems.push('카테고리');
      lockedItems.push(wp && wp.krOnlyViewing ? '한국 전용' : '해외 시청 허용');
      if (isClipLocked) lockedItems.push('클립 OFF');
      if (isReplayLocked) lockedItems.push('다시보기 OFF');
      if (isAdultLocked) lockedItems.push('연령 제한(19세)');
      if (isRs) lockedItems.push('채팅 후원 필수(ON)');

      const noticeText = document.getElementById('watch-party-notice-text');
      if (noticeText) {
        const fullNotice = `같이보기 규정에 따라 ${lockedItems.join(', ')} 설정이 고정/적용됩니다.`;
        noticeText.textContent = fullNotice;
        noticeText.title = fullNotice;
      }
      syncStreamOptionIconButtons();

      if (showNotify && wp) {
        const title = wp.watchPartyTitle || '같이보기';
        const lockSummary = lockedItems.length > 0 ? ` (${lockedItems.join(', ')})` : '';
        showToast('같이보기 방송 설정', 'info', `"${title}" 규정에 맞춰 설정이 조정되었습니다.${lockSummary}`);
      }
    }

    function releaseWatchPartyLock(showNotify = true) {
      activeWatchParty = null;
      window.updateWatchPartyViewerNotice?.();
      currentDonationBoardMessage = '';
      const badge = document.getElementById('watch-party-badge');
      const notice = document.getElementById('watch-party-notice');
      if (badge) {
        badge.hidden = true;
        badge.textContent = '';
      }
      if (notice) notice.style.display = 'none';
      const btnBoard = document.getElementById('btn-open-donation-board');
      if (btnBoard) btnBoard.style.display = 'none';

      renderTags();

      const elCatSearch = document.getElementById('category-search');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      if (preWatchPartySnapshot) {
        if (elCatId) elCatId.value = preWatchPartySnapshot.categoryId || '';
        if (elCatType) elCatType.value = preWatchPartySnapshot.categoryType || '';
        if (elCatSearch) {
          elCatSearch.value = preWatchPartySnapshot.categorySearch || preWatchPartySnapshot.categoryId || '';
          elCatSearch.dataset.confirmedValue = preWatchPartySnapshot.categoryConfirmedValue || '';
        }
      }
      setWatchPartyCategoryLock(false);
      if (preWatchPartySnapshot && typeof updateSelectedCategory === 'function') updateSelectedCategory();

      [
        ['toggle-overseas', preWatchPartySnapshot?.overseas],
        ['toggle-clip', preWatchPartySnapshot?.clip],
        ['toggle-adult', preWatchPartySnapshot?.adult]
      ].forEach(([id, prevVal]) => {
        const el = document.getElementById(id);
        if (!el) return;
        if (prevVal !== undefined) el.checked = prevVal;
        el.disabled = false;
      });
      document.querySelectorAll('input[name="replayPublishType"]').forEach(r => {
        if (preWatchPartySnapshot?.replay) {
          r.checked = (r.value === preWatchPartySnapshot.replay);
        }
        r.disabled = false;
      });

      if (preWatchPartySnapshot && preWatchPartySnapshot.chatDonation !== undefined) {
        const elChatDonation = document.getElementById('toggle-chat-donation');
        if (elChatDonation) {
          elChatDonation.checked = preWatchPartySnapshot.chatDonation;
          if (typeof updateDonationDetailButtonsState === 'function') {
            updateDonationDetailButtonsState();
          }
        }
      }

      preWatchPartySnapshot = null;
      syncStreamOptionIconButtons();

      if (showNotify) {
        showToast('일반 방송 전환', 'info', '카테고리 및 방송 옵션이 같이보기 전의 원래 상태로 복원되었습니다.');
      }
    }

    function onWatchPartyChange(val) {
      if (!val) {
        releaseWatchPartyLock(true);
      } else {
        // 같이보기 첫 진입 시 직전 방송 설정을 스냅샷으로 보존 (해제 시 원복용)
        if (!preWatchPartySnapshot) {
          preWatchPartySnapshot = capturePreWatchPartySnapshot();
        }
        const wp = availableWatchParties.find(p => String(p.watchPartyNo) === String(val));
        if (wp) {
          applyWatchPartyLock(wp, true);
          showWatchPartyNoticesFor(wp);
        }
      }
      checkBroadcastStateDirty();
    }

    function startApp() {
      document.getElementById('btn-load-settings')?.addEventListener('mousedown', event => {
        const focused = document.activeElement;
        if (event.button === 0 && focused?.matches?.('#broadcast-body input')) event.preventDefault();
      });

      // 계정 확인 전에는 방송 폼을 잠근다.
      setBroadcastFormLocked(true);

      const titleInput = document.getElementById('live-title');
      if (titleInput) {
        titleInput.addEventListener('input', () => {
          syncLiveTitleUI(titleInput.value.length);
          checkBroadcastStateDirty();
        });
      }

      const portInput = document.getElementById('input-custom-port');
      if (portInput) {
        portInput.addEventListener('input', () => {
          updatePortClearButton();
        });
        portInput.addEventListener('blur', () => {
          if (!portInput.value.trim()) {
            portInput.value = currentActivePort || currentConfiguredPort || 8081;
            updatePortClearButton();
          }
        });
      }

      const catSearch = document.getElementById('category-search');
      if (catSearch) {
        const dropdown = document.getElementById('category-dropdown');
        const openPicker = () => {
          if (dropdown.style.display === 'block') return;
          refreshCategoryPicker();
          if (!categoryPickerQuery()) catSearch.select();
        };

        catSearch.addEventListener('input', () => {
          clearTimeout(categorySearchTimeout);
          categorySearchSeq++;
          const query = categoryPickerQuery();
          updateSelectedCategory();
          setCategoryErrorState(false);
          const clearBtn = document.getElementById('category-clear');
          if (clearBtn) clearBtn.style.display = catSearch.value.trim() ? 'block' : 'none';
          dropdown.replaceChildren();
          dropdown.style.display = 'block';
          if (!query) {
            renderFavoritesDropdown();
            return;
          }
          categorySearchTimeout = setTimeout(() => {
            if (dropdown.style.display === 'block' && categoryPickerQuery() === query) searchCategories(query);
          }, 300);
        });

        catSearch.addEventListener('focus', openPicker);
        catSearch.addEventListener('click', openPicker);

        catSearch.addEventListener('blur', () => {
          // 웹뷰 창 바깥 클릭으로 OS 포커스가 빠져나간 경우에는 목록을 닫지 않음
          if (typeof document.hasFocus === 'function' && !document.hasFocus()) {
            return;
          }
          // 마우스 클릭 이벤트가 먼저 완료될 수 있도록 지연 후 자동 확정
          setTimeout(() => {
            if (document.activeElement === catSearch || dropdown?.contains?.(document.activeElement) ||
                document.getElementById('modal-custom-confirm')?.classList.contains('hidden') === false ||
                (typeof document.hasFocus === 'function' && !document.hasFocus())) {
              return;
            }
            if (dropdown && dropdown.style.display !== 'none') {
              const q = categoryPickerQuery();
              autoConfirmOrValidateCategory().then(result => {
                if (result === 'unavailable' && categoryPickerQuery() === q) showCategorySearchFailure();
              });
              dropdown.style.display = 'none';
            } else {
              validateCategoryInput();
            }
          }, 200);
        });

        window.addEventListener('blur', () => {
          const dropdown = document.getElementById('category-dropdown');
          const isOpen = dropdown && dropdown.style.display && dropdown.style.display !== 'none';
          // 목록이 닫혀 있는데 입력창에만 포커스가 남아있으면 재진입 시 목록이 불쑥 열리지 않도록 정리
          if (!isOpen && document.activeElement === catSearch) {
            catSearch.blur();
          }
        });

        catSearch.addEventListener('keydown', (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          const dropdown = document.getElementById('category-dropdown');
          if (!dropdown || dropdown.style.display === 'none') return;
          const items = Array.from(dropdown.querySelectorAll('.category-item')).filter(item => !item.closest('.hidden'));
          if (!items.length) return;
          const current = items.findIndex(item => item.classList.contains('highlighted'));

          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const next = e.key === 'ArrowDown' ? (current + 1) % items.length :
              (current < 0 ? items.length - 1 : (current - 1 + items.length) % items.length);
            items.forEach((item, index) => item.classList.toggle('highlighted', index === next));
            items[next].scrollIntoView({ block: 'nearest' });
          } else if (e.key === 'Enter') {
            e.preventDefault();
            if (current >= 0) selectCategoryItem(items[current]);
            else if (categoryPickerQuery()) selectCategoryItem(items[0]);
            else dropdown.style.display = 'none';
          }
        });
      }

      document.addEventListener('click', (e) => {
        if (e.target?.closest?.('#modal-custom-confirm') || e.target?.closest?.('#btn-load-settings')) return;
        const catWrapper = document.getElementById('category-wrapper');
        if (catWrapper && !catWrapper.contains(e.target)) {
          const drop = document.getElementById('category-dropdown');
          if (drop && drop.style.display !== 'none') {
            const q = categoryPickerQuery();
            autoConfirmOrValidateCategory().then(result => {
              if (result === 'unavailable' && categoryPickerQuery() === q) showCategorySearchFailure();
            });
            drop.style.display = 'none';
          }
        }
      });

      // 방송 설정 변경 감지 리스너 일괄 등록
      document.getElementById('toggle-adult')?.addEventListener('change', () => { syncStreamOptionIconButtons(); checkBroadcastStateDirty(); });
      document.getElementById('toggle-clip')?.addEventListener('change', () => { syncStreamOptionIconButtons(); checkBroadcastStateDirty(); });
      document.getElementById('toggle-overseas')?.addEventListener('change', () => { syncStreamOptionIconButtons(); checkBroadcastStateDirty(); });
      document.getElementById('toggle-paid-promotion')?.addEventListener('change', () => { syncStreamOptionIconButtons(); checkBroadcastStateDirty(); });
      document.querySelectorAll('input[name="replayPublishType"]').forEach(el => {
        el.addEventListener('change', () => {
          if (el.value === 'NONE' && el.checked) {
            onReplayNoneClicked();
          }
          syncStreamOptionIconButtons();
          checkBroadcastStateDirty();
        });
      });
      syncStreamOptionIconButtons();
      const selectWp = document.getElementById('select-watch-party');
      if (selectWp) {
        const triggerWpAutoRefresh = () => {
          if (userChannelId && Date.now() - lastWatchPartyRefreshMs > 5000) {
            lastWatchPartyRefreshMs = Date.now();
            reloadWatchPartiesOnly(true);
          }
        };
        selectWp.addEventListener('mousedown', triggerWpAutoRefresh);
        selectWp.addEventListener('focus', triggerWpAutoRefresh);
        selectWp.addEventListener('change', (e) => {
          onWatchPartyChange(e.target.value);
        });
      }

      // 태그 인라인 입력 이벤트 리스너 (한글 IME 조합 및 좌표 이탈 완벽 대응)
      const tagInput = document.getElementById('tag-inline-input');
      if (tagInput) {
        let isTagComposing = false;
        tagInput.addEventListener('compositionstart', () => { isTagComposing = true; });
        tagInput.addEventListener('compositionend', () => { isTagComposing = false; });
        tagInput.addEventListener('keydown', (e) => {
          if (e.isComposing || e.keyCode === 229 || isTagComposing) {
            return;
          }
          if (e.key === 'Enter') {
            e.preventDefault();
            confirmTagInput();
          }
        });
        tagInput.addEventListener('keyup', (e) => {
          if (e.key === 'Enter' && !isTagComposing) {
            if (tagInput.value.trim().length > 0) {
              confirmTagInput();
            }
          }
        });
        document.addEventListener('mousedown', (e) => {
          if (!isTagInputOpen || e.target?.closest?.('#modal-custom-confirm') || e.target?.closest?.('#btn-load-settings')) return;
          const inlineBox = document.getElementById('tag-inline-box');
          const btnOpen = document.getElementById('btn-open-tag');
          if (inlineBox && inlineBox.contains(e.target)) return;
          if (btnOpen && btnOpen.contains(e.target)) return;
          closeTagInput();
        });
      }

      // 화면을 먼저 열고 로그인과 설정을 백그라운드에서 확인한다.
      try {
        const updatedVer = sessionStorage.getItem('chzzk_just_updated_version');
        if (updatedVer !== null) {
          sessionStorage.removeItem('chzzk_just_updated_version');
          showToast('🎉 업데이트 완료', 'success', updatedVer ? `${updatedVer} 버전이 적용되었습니다.` : '최신 버전이 적용되었습니다.');
        }
      } catch (_) {}
      initConnection();
      const settings = loadAllDockSettings();
      const obs = checkObsScriptStatus();
      if (window.__chzzkMainDock) Promise.all([settings, obs]).then(showObsConnectIntro);
      loadBroadcastPresets();
      loadCategoryFavorites();
      checkForUpdate(false);
    }

// [startApp moved to EOF]

    function openUpdateModal(forceProgress = false) {
      if (!cachedUpdateInfo) return;
      const modal = document.getElementById('modal-updater');
      const promptView = document.getElementById('update-prompt-view');
      const progressView = document.getElementById('update-progress-view');
      const latestVerEl = document.getElementById('update-latest-ver');
      const currentVerEl = document.getElementById('update-current-ver');

      if (latestVerEl) latestVerEl.textContent = cachedUpdateInfo.latest_version || '';
      if (currentVerEl) currentVerEl.textContent = cachedUpdateInfo.current_version || '';
      if (currentVerEl) currentVerEl.hidden = !cachedUpdateInfo.current_version;

      const errorBox = document.getElementById('update-error-box');
      const errorMsg = document.getElementById('update-error-msg');
      const hasFailedError = Boolean(cachedUpdateInfo.last_error);
      if (errorBox && errorMsg) {
        if (hasFailedError) {
          errorBox.classList.remove('hidden');
          const label = document.createElement('b');
          label.textContent = '이전 업데이트 시도가 실패했습니다:';
          errorMsg.replaceChildren(
            document.createTextNode('⚠️ '),
            label,
            document.createTextNode(' ' + cachedUpdateInfo.last_error)
          );
        } else {
          errorBox.classList.add('hidden');
          errorMsg.textContent = '';
        }
      }

      const installBtnLabel = document.getElementById('btn-start-update-label');
      if (installBtnLabel) {
        if (cachedUpdateInfo.can_force_install) {
          installBtnLabel.textContent = '일반 설치기 다시 열기';
        } else if (cachedUpdateInfo.portable) {
          installBtnLabel.textContent = hasFailedError ? '다시 시도' : '업데이트 후 다시 시작';
        } else if (cachedUpdateInfo.already_downloaded) {
          installBtnLabel.textContent = '지금 설치';
        } else {
          installBtnLabel.textContent = hasFailedError ? '다시 시도' : '업데이트 설치';
        }
      }

      if (forceProgress || (typeof isUpdateInProgress !== 'undefined' && isUpdateInProgress)) {
        if (promptView) promptView.classList.add('hidden');
        if (progressView) progressView.classList.remove('hidden');
      } else {
        if (promptView) promptView.classList.remove('hidden');
        if (progressView) progressView.classList.add('hidden');
      }

      if (modal) modal.classList.remove('hidden');
    }

    function closeUpdateModal() {
      const activeUpdate = (typeof isUpdateInProgress !== 'undefined' && isUpdateInProgress);
      if (updatePollTimer && !activeUpdate) {
        clearInterval(updatePollTimer);
        updatePollTimer = null;
      }
      const modal = document.getElementById('modal-updater');
      if (modal) modal.classList.add('hidden');
    }

    function openReleaseNotesLink() {
      const url = cachedUpdateInfo?.release_url || 'https://github.com/MK0522/chzzk-dock/releases';
      openExternalUrl(url, 'GitHub 릴리즈');
    }

    async function handleLogout(listRevision) {
      const ok = await showConfirmModal({
        title: '치지직 연동 해제',
        message: '치지직 계정 연동을 해제(로그아웃)하시겠습니까?',
        submessage: '현재 계정의 로그인 정보가 삭제됩니다. 저장된 계정이 남아 있으면 다음 계정으로 전환합니다.',
        confirmText: '연동 해제',
        cancelText: '취소',
        danger: true,
        icon: '🚪'
      });
      if (!ok) return;
      try {
        const res = await apiFetch('/logout', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ listRevision })
        });
        if (res.ok) {
          clearAccountCaches();
          document.getElementById('channel-popover-menu')?.classList.add('hidden');
          const channelId = await refreshActiveSession();
          if (channelId) {
            showToast('계정 전환 완료', 'success', '로그아웃 후 다음 저장 계정으로 전환되었습니다.');
          } else if (cachedSessions?.length) {
            showToast('로그아웃 완료', 'warn', '다음 계정의 연동 상태를 확인할 수 없습니다.');
          } else {
            showToast('로그아웃 완료', 'info');
          }
        } else if (!refreshChangedSessionList(res)) {
          showToast('로그아웃 실패', 'error', '서버에서 로그아웃 처리에 실패했습니다.');
        }
      } catch (e) {
        showToast('로그아웃 오류', 'error', e.message);
      }
    }

    async function startWebviewLogin() {
      if (isLoggingIn) return;
      isLoggingIn = true;

      const btnLoginHeader = document.getElementById('header-login-required-btn');
      if (btnLoginHeader) {
        btnLoginHeader.disabled = true;
        btnLoginHeader.classList.add('opacity-50', 'pointer-events-none');
      }

      try {
        const res = await apiFetch('/login-webview');
        const data = await res.json();
        if (data.status === 'started' || data.status === 'already_open') {
          showToast('네이버 로그인 창이 열렸습니다. 로그인해 주세요.', 'info');

          let waitData;
          do {
            const waitRes = await apiFetch('/login-wait');
            if (!waitRes.ok) throw new Error('로그인 상태 확인 실패');
            waitData = await waitRes.json();
          } while (waitData.status === 'pending');

          // 세션 완료 여부 다중 체크 (status === 'completed' 또는 쿠키 직접 보유)

          if (waitData.status === 'invalid_session') {
            const code = waitData.error_code ? `[${waitData.error_code}] ` : '';
            showToast('⚠️ 로그인 상태 확인 실패', 'warn', waitData.message || `${code}로그인 상태를 확인할 수 없습니다. 잠시 후 다시 시도하거나 문제가 계속되면 로그를 전달해 주세요.`);
          } else if (waitData.status === 'completed') {
            serverConfig = waitData.config || (await (await apiFetch('/config')).json());
            const cid = await updateConnectionStatus();
            if (cid) {
              showToast('🎉 치지직 로그인 및 방송 연동 완료!', 'success');
              const panel = document.getElementById('settings-panel');
              if (panel && panel.classList.contains('open')) {
                toggleSettings();
              }
              await loadCurrentSettings(true);
            } else {
              showToast('⚠️ 연동 확인 실패', 'warn', '쿠키는 저장되었으나 치지직 채널 정보 확인에 실패했습니다. 다시 [로그인] 버튼을 눌러주세요.');
            }
          } else {
            showToast('로그인 취소', 'info', '로그인 창을 닫았습니다.');
          }
        } else {
          showToast('웹뷰 로그인 알림', 'info', data.message || '로그인 창을 열 수 없습니다. 다시 시도해 주세요.');
        }
      } catch (e) {
        showToast('⚠️ 로그인 연결 오류', 'error', '통신 중 오류가 발생했습니다. [로그인] 버튼을 다시 눌러주세요.');
      } finally {
        setTimeout(() => {
          isLoggingIn = false;
          if (btnLoginHeader) {
            btnLoginHeader.disabled = false;
            btnLoginHeader.classList.remove('opacity-50', 'pointer-events-none');
          }
        }, 500);
      }
    }

    // [자가 치유 & 자동 동기화] 미연동 상태에서 독 창 복귀/가시 전환 시 자동 세션 확인

    async function trySelfHeal() {
      if (userChannelId || isLoggingIn || selfHealRunning) return;
      selfHealRunning = true;
      try {
        await loadServerConfig();
        if (serverConfig.nid_aut && serverConfig.nid_ses) {
          const cid = await updateConnectionStatus();
          if (cid) {
            showToast('🎉 치지직 로그인 자동 연결 완료!', 'success');
            await loadCurrentSettings(true);
          }
        }
      } finally {
        selfHealRunning = false;
      }
    }

    window.addEventListener('focus', () => trySelfHeal());

    // OBS 브라우저 독은 focus 이벤트가 발생하지 않을 수 있으므로 visibilitychange도 감시
    document.addEventListener('visibilitychange', () => {
      if (!document.hidden) trySelfHeal();
    });

    async function readSettingsPart(request) {
      try {
        const res = await request;
        if (!res.ok) return null;
        const data = await res.json();
        return { content: data?.content ?? data, revision: res.headers?.get('X-ChzzkDock-Revision') };
      } catch {
        return null;
      }
    }

    async function reloadBroadcastSettings(button) {
      if (broadcastReloading || !checkLoginGuard('방송 설정 불러오기')) return;
      broadcastReloading = true;
      try {
        const tagInput = document.getElementById('tag-inline-input');
        if (checkBroadcastStateDirty() || (isTagInputOpen && tagInput?.value.trim())) {
          const focusBefore = document.activeElement;
          const accountAtConfirm = broadcastAccountGeneration;
          const confirmed = await showConfirmModal({
            title: '편집한 방송 설정을 버릴까요?',
            message: '불러오면 아직 적용하지 않은 방송 설정이 사라집니다.',
            confirmText: '버리고 불러오기',
            cancelText: '계속 편집',
            danger: true
          });
          if (accountAtConfirm !== broadcastAccountGeneration) return;
          if (!confirmed) {
            if (document.getElementById('modal-custom-confirm')?.classList.contains('hidden')) {
              (focusBefore?.isConnected && focusBefore !== document.body ? focusBefore : button).focus({preventScroll: true});
            }
            return;
          }
          button.focus({preventScroll: true});
        }
        const dropdown = document.getElementById('category-dropdown');
        if (dropdown) dropdown.style.display = 'none';
        await loadCurrentSettings();
      } finally {
        broadcastReloading = false;
      }
    }

    async function loadCurrentSettings(silent = false) {
      const loadSpinner = document.getElementById('load-spinner');
      if (loadSpinner) loadSpinner.classList.add('animate-spin');

      try {
        if (!userChannelId) {
          await resolveChannelId();
        }
        if (!userChannelId) {
          showToast('로그인 필요', 'warn', '상단 "로그인 필요" 박스를 눌러 로그인해 주세요.');
          return;
        }

        const channelAtLoad = userChannelId;
        const loadSequence = ++broadcastLoadSequence;
        const accountGenerationAtLoad = broadcastAccountGeneration;
        const initial = !broadcastSettingsLoaded;
        const before = captureCurrentBroadcastState();
        const tagInput = document.getElementById('tag-inline-input');
        const tagBefore = !silent && isTagInputOpen ? tagInput?.value : undefined;
        const currentLoad = () => channelAtLoad === userChannelId && loadSequence === broadcastLoadSequence && accountGenerationAtLoad === broadcastAccountGeneration;

        const revisionBeforeLoad = broadcastRevision;
        const [wpSettled, , broadcastSettled, chatSettled] = await Promise.all([
          fetchAndRenderWatchParties().catch(() => ({ ok: false })),
          fetchChannelDropsCampaigns().catch(() => null),
          readSettingsPart(chzzkApi.getBroadcast()),
          readSettingsPart(chzzkApi.getChatRule(channelAtLoad))
        ]);
        if (!currentLoad() || broadcastRevision !== revisionBeforeLoad) return;
        const content = broadcastSettled?.content;
        const chatOK = typeof chatSettled?.content?.chatAvailableGroup === 'string';
        if (typeof content?.defaultLiveTitle !== 'string') {
          if (!silent) showToast('방송 설정 불러오기 실패', 'error', chatOK
            ? '채팅 설정만 확인했습니다. 방송 설정은 다시 불러와 주세요.'
            : '방송과 채팅 설정을 확인하지 못했습니다. 다시 시도해 주세요.');
          return;
        }

        const watchPartiesFetchOk = !!wpSettled?.ok;
        const reference = !initial && (silent || !chatOK) ? savedBroadcastBaseline : before;
        const edited = broadcastChangesSince(reference);
        if (chatOK && tagBefore !== undefined && isTagInputOpen && tagInput.value === tagBefore) closeTagInput();
        broadcastRevision = broadcastSettled.revision || broadcastRevision;
        if (edited) {
          // 요청을 보낸 뒤 편집한 항목은 다른 독에서 저장한 값과 같은 규칙으로 병합한다.
          syncBroadcastFromDock({
            ...content,
            defaultThumbnailImageUrl: content.defaultThumbnailImageUrl || null,
            dropsCampaignNo: content.dropsCampaignNo || null,
            watchPartyNo: content.watchParty?.watchPartyNo ?? null,
            channelDonationBoardMessage: content.watchParty?.donationBoardInfo?.channelDonationBoardMessage || ''
          }, reference);
          broadcastSettingsLoaded = true;
        } else {
          currentLiveSetting.rawContent = content;
          applyBroadcastFieldsToForm(content, { respectFocus: false });
          setCategoryErrorState(false);

          if (content.watchParty && content.watchParty.watchPartyNo) {
            const selWp = document.getElementById('select-watch-party');
            if (selWp) selWp.value = String(content.watchParty.watchPartyNo);
            const wpItem = availableWatchParties.find(p => String(p.watchPartyNo) === String(content.watchParty.watchPartyNo)) || content.watchParty;
            applyWatchPartyLock(wpItem, false);
            if (content.watchParty.donationBoardInfo && content.watchParty.donationBoardInfo.channelDonationBoardMessage) {
              currentDonationBoardMessage = content.watchParty.donationBoardInfo.channelDonationBoardMessage;
            }
            if (watchPartiesFetchOk) {
              validateAndFallbackWatchParty(availableWatchParties, !silent);
            }
          } else {
            const selWp = document.getElementById('select-watch-party');
            if (selWp) selWp.value = "";
            preWatchPartySnapshot = null;
            releaseWatchPartyLock(false);
          }

          currentLiveSetting.defaultThumbnailImageUrl = content.defaultThumbnailImageUrl || null;
          updateThumbnailToolbarButton();
          updateSavedBroadcastBaseline();
          broadcastSettingsLoaded = true;

          // 드롭스(Drops) 상태 동기화: 카테고리의 캠페인 지원 여부와 서버의 실제 ON/OFF(content.dropsCampaignNo) 분리 보존
          const cat = content.category || {};
          const catId = cat.categoryId || content.liveCategory || '';
          const catValue = catId ? categoryDisplayName(cat.categoryValue || catId) : '';
          const serverDropsActive = Boolean(content.dropsCampaignNo);
          const stillSelected = guardDropsSelection();
          const revisionBeforeDrops = broadcastRevision;
          const currentDropsLoad = () => currentLoad() && stillSelected() && broadcastRevision === revisionBeforeDrops;
          const matchedDrop = findActiveDropsCampaign(catId, catValue);
          if (matchedDrop && matchedDrop.campaignNo) {
            currentDropsCampaignNo = matchedDrop.campaignNo;
            isDropsSupported = true;
            isDropsActive = serverDropsActive;
            savedBroadcastBaseline.dropsCampaignNo = serverDropsActive ? currentDropsCampaignNo : null;
            checkBroadcastStateDirty();
            await fetchDropsCampaignDetails(matchedDrop.campaignNo);
          } else {
            // 공식 활성 목록에 일치하는 캠페인이 없는 경우 (미지원 카테고리이거나 종료됨)
            const catDropsNo = extractDropsCampaignNo(cat);
            const targetDropsNo = catDropsNo || content.dropsCampaignNo || null;
            if (targetDropsNo) {
              const dropsBeforeLoad = currentDropsCampaignNo;
              const activeBeforeLoad = isDropsActive;
              const details = await fetchDropsCampaignDetails(targetDropsNo);
              if (currentDropsLoad() && (document.getElementById('category-id')?.value || '') === catId &&
                  dropsBeforeLoad === currentDropsCampaignNo && activeBeforeLoad === isDropsActive) {
                if (details && !details.isTerminated) {
                  currentDropsCampaignNo = targetDropsNo;
                  isDropsSupported = true;
                  isDropsActive = serverDropsActive;
                  savedBroadcastBaseline.dropsCampaignNo = serverDropsActive ? targetDropsNo : null;
                } else {
                  clearDropsSelection();
                  savedBroadcastBaseline.dropsCampaignNo = null;
                }
              }
            } else {
              clearDropsSelection();
              savedBroadcastBaseline.dropsCampaignNo = null;
            }
          }
          if (currentDropsLoad()) {
            updateDropsBadgeUI();
            checkBroadcastStateDirty();
          }
        }

        if (!currentLoad()) return;
        if (!silent) {
          if (!chatOK) showToast('방송 설정만 불러왔습니다', 'warn', edited
            ? '채팅 설정은 확인하지 못했습니다. 수정한 내용은 유지했습니다.'
            : '채팅 설정은 확인하지 못했습니다.');
          else showToast('현재 방송 설정을 불러왔습니다', 'success', edited ? '불러오는 동안 수정한 내용은 유지했습니다.' : '');
        }
        setAuthConnectedUI();
        if (initial && !edited) window.restoreDockUI?.();
        if (typeof refreshPartyStatus === 'function') refreshPartyStatus(false);
      } catch (error) {
        console.warn('[CHZZK Dock] 방송 설정 불러오기 오류:', error);
        if (!silent) showToast('방송 설정 불러오기 실패', 'error', '설정을 다시 불러와 주세요.');
      } finally {
        if (loadSpinner) {
          setTimeout(() => loadSpinner.classList.remove('animate-spin'), 350);
        }
      }
    }

    async function saveAll() {
      if (!checkLoginGuard('설정 저장')) return;
      if (!userChannelId) {
        await resolveChannelId();
      }
      if (!userChannelId) {
        showToast('채널 정보 없음', 'error', '⚙ 로그인 설정을 먼저 완료해 주세요.');
        return;
      }
      if (!broadcastRevision || !broadcastSettingsLoaded) {
        showToast('방송 설정 확인 필요', 'warn', '현재 방송 설정을 불러온 뒤 다시 적용해 주세요.');
        return;
      }

      const btn = document.getElementById('btn-save');
      const saveText = document.getElementById('save-text');
      const spinner = document.getElementById('save-spinner');

      if (btn.disabled || !checkBroadcastStateDirty()) return;
      btn.disabled = true;
      saveText.textContent = '적용 중...';
      spinner.style.display = 'inline-block';

      let liveSuccess = false;
      const succeededParts = [];
      const failedParts = [];
      const submissionStart = captureCurrentBroadcastState();
      const baseline = savedBroadcastBaseline;
      const raw = currentLiveSetting.rawContent || {};
      const submittedTags = [...(currentTags || [])];
      const channelAtSave = userChannelId;
      const accountGeneration = broadcastAccountGeneration;
      const currentSave = () => channelAtSave === userChannelId && accountGeneration === broadcastAccountGeneration;
      const save = { id: '', state: submissionStart, accountGeneration };
      pendingBroadcastSave = save;

      try {
      try {
        const sentRevision = broadcastRevision;
        let title = document.getElementById('live-title').value.trim();
        if (!title) {
          if (savedBroadcastBaseline && savedBroadcastBaseline.title) {
            title = savedBroadcastBaseline.title;
            document.getElementById('live-title').value = title;
            syncLiveTitleUI(title.length);
            showToast('제목 복구', 'info', '제목이 비어있어 이전 값으로 복구되었습니다.');
          } else {
            showToast('입력 확인', 'warn', '방송 제목을 입력해 주세요.');
            btn.disabled = false;
            saveText.textContent = '적용';
            spinner.style.display = 'none';
            return;
          }
        }

        let catSearchVal = (document.getElementById('category-search')?.value || '').trim();
        let catId = (document.getElementById('category-id')?.value || '').trim();
        let catType = (document.getElementById('category-type')?.value || '').trim();
        const categoryInput = document.getElementById('category-search');
        let categoryWasAutoConfirmed = false;
        let targetDropsCampaignNo = submissionStart.dropsCampaignNo;

        if (!catSearchVal && !categoryInput?.disabled) {
          catId = '';
          catType = '';
          targetDropsCampaignNo = null;
        }

        // 검색어가 입력되어 있는데 카테고리가 미확정인 경우 자동 확정 1회 시도 (빈 값은 "없음"으로 허용)
        if (catSearchVal && !categoryInput?.disabled && (!catId || (categoryInput.dataset.confirmedValue !== catSearchVal && catId !== catSearchVal))) {
          const result = await autoConfirmOrValidateCategory();
          if (!currentSave()) return;
          if (result === 'unavailable') {
            showCategorySearchFailure();
            return;
          }
          if (result === false) {
            if (categoryPickerQuery() === catSearchVal) emphasizeCategoryError();
            return;
          }
          catSearchVal = (document.getElementById('category-search')?.value || '').trim();
          catId = (document.getElementById('category-id')?.value || '').trim();
          catType = (document.getElementById('category-type')?.value || '').trim();
          submissionStart.dropsCampaignNo = (isDropsSupported && isDropsActive) ? currentDropsCampaignNo : null;
          targetDropsCampaignNo = submissionStart.dropsCampaignNo;
          categoryWasAutoConfirmed = true;
        }
        if (catId.toLowerCase() === 'talk' || catSearchVal.toLowerCase() === 'talk') {
          catId = 'talk';
          catSearchVal = 'talk';
          catType = 'ETC';
        }

        if (catSearchVal && !catId) {
          setCategoryErrorState(true);
          emphasizeCategoryError();
          btn.disabled = false;
          saveText.textContent = '적용';
          spinner.style.display = 'none';
          return;
        }
        setCategoryErrorState(false);
        const targetAdult = submissionStart.adult;
        const targetClip = submissionStart.clipActive;
        const targetPaid = submissionStart.paidPromotion;
        const targetOverseas = submissionStart.overseas;
        const targetKrOnly = !targetOverseas;
        const targetReplay = submissionStart.replayPublishType;
        let targetWpNo = submissionStart.watchPartyNo;
        let isWp = !!targetWpNo;

        // 저장 직전 같이보기 최신 상태 검증 및 변경/종료 시 자동 해제("사용 안 함")
        if (isWp) {
          const freshList = await reloadWatchPartiesOnly(true);
          if (!currentSave()) return;
          if (!freshList) {
            showToast('같이보기 상태 확인 실패', 'error', '최신 같이보기 목록을 확인할 수 없어 저장을 중단했습니다.');
            saveText.textContent = '적용';
            return;
          }
          targetWpNo = document.getElementById('select-watch-party')?.value || '';
          isWp = !!targetWpNo;
          if (!isWp || targetWpNo !== submissionStart.watchPartyNo) {
            saveText.textContent = '적용';
            return;
          }
          activeWatchParty = freshList.find(p => String(p.watchPartyNo) === String(targetWpNo)) || activeWatchParty;
          if (activeWatchParty && activeWatchParty.selectable === false) {
            validateAndFallbackWatchParty(availableWatchParties, true);
            saveText.textContent = '적용';
            return;
          }
        }

        // 같이보기+(RS) 선택 시 필수인 채팅 후원 자동 ON 동기화 (영상/미션 후원은 스위치 조작 시 개별 저장)
        if (isWp && activeWatchParty && activeWatchParty.watchPartyType === 'RS' && !currentDonationState.chatDonationActive) {
          const elChat = document.getElementById('toggle-chat-donation');
          if (elChat && !elChat.checked) {
            elChat.checked = true;
          }
          if (await updateDonationSetting('CHAT', true)) succeededParts.push('채팅 후원');
          else failedParts.push('채팅 후원');
          if (!currentSave()) return;
        }

        // 캠페인별 규칙 적용 (카테고리/클립/다시보기/성인/해외시청/응원전광판)
        const isWpAdult = !!(isWp && activeWatchParty && activeWatchParty.adult);
        const isWpClipFalse = !!(isWp && activeWatchParty && activeWatchParty.clipActive === false);
        const isWpReplayFalse = !!(isWp && activeWatchParty && activeWatchParty.allowReplayVideo === false);

        if (isWp && activeWatchParty && activeWatchParty.category && (activeWatchParty.category.categoryId || activeWatchParty.category.categoryValue)) {
          catId = activeWatchParty.category.categoryId || catId;
          catType = activeWatchParty.category.categoryType || catType;
        }

        // Send only edited fields and the values the editor started with.
        const changes = {}, expected = {};
        const change = (key, value, before = raw[key] ?? null) => {
          changes[key] = value;
          expected[key] = before;
        };
        const partyChanged = baseline.watchPartyNo !== targetWpNo;
        if (title !== baseline.title) change('defaultLiveTitle', title);
        if (catId !== baseline.categoryId || (catId && catType !== baseline.categoryType) || (partyChanged && isWp)) {
          change('liveCategory', catId || null, baseline.categoryId || null);
          change('categoryType', catId ? catType : null, baseline.categoryType || null);
        }
        if (baseline.tags !== submissionStart.tags) change('tags', submittedTags);
        if (targetAdult !== baseline.adult || (partyChanged && isWpAdult)) change('adult', isWpAdult || targetAdult);
        if (targetClip !== baseline.clipActive || (partyChanged && isWpClipFalse)) change('clipActive', !isWpClipFalse && targetClip);
        if (partyChanged && isWpClipFalse) change('timeMachineActive', false);
        if (targetReplay !== baseline.replayPublishType || (partyChanged && isWpReplayFalse)) change('replayPublishType', isWpReplayFalse ? 'NONE' : targetReplay);
        if (targetPaid !== baseline.paidPromotion) change('paidPromotion', targetPaid);
        if (targetOverseas !== baseline.overseas || (partyChanged && isWp)) change('krOnlyViewing', isWp ? !!activeWatchParty.krOnlyViewing : targetKrOnly);
        if (submissionStart.thumbnail !== baseline.thumbnail) change('defaultThumbnailImageUrl', submissionStart.thumbnail || null);
        if (targetDropsCampaignNo !== (baseline.dropsCampaignNo || null)) {
          expected.liveCategory = baseline.categoryId || null;
          change('dropsCampaignNo', targetDropsCampaignNo);
        }
        if (partyChanged) change('watchPartyNo', isWp ? Number(targetWpNo) : null, Number(baseline.watchPartyNo) || null);
        if (isWp && activeWatchParty?.donationBoardInfo && (partyChanged || submissionStart.boardMessage !== baseline.boardMessage)) {
          expected.watchPartyNo = Number(baseline.watchPartyNo) || null;
          change('channelDonationBoardMessage', submissionStart.boardMessage, baseline.boardMessage || null);
        }

        const submittedState = { ...submissionStart };
        submittedState.title = title;
        if (categoryWasAutoConfirmed) {
          submittedState.categoryId = catId;
          submittedState.categoryType = catType;
          submittedState.categoryValue = catSearchVal;
        }
        submittedState.adult = targetAdult;
        submittedState.clipActive = targetClip;
        submittedState.paidPromotion = targetPaid;
        submittedState.overseas = targetOverseas;
        submittedState.replayPublishType = targetReplay;
        submittedState.watchPartyNo = targetWpNo;
        const requestId = `${broadcastClientId}-${++broadcastSaveSequence}`;
        if (!currentSave()) return;
        save.id = requestId;
        save.state = submittedState;
        const resLive = await chzzkApi.saveBroadcast({ changes, expected }, requestId, sentRevision, channelAtSave);
        if (!currentSave()) return;

        if (resLive.ok) {
          if (broadcastRevision === sentRevision) {
            broadcastRevision = resLive.headers?.get('X-ChzzkDock-Revision') || broadcastRevision;
          }
          let responseContent = {};
          try {
            const response = await resLive.json();
            responseContent = response.content || {};
          } catch (e) {}
          if (!currentSave()) return;
          const savedContent = { ...changes, ...responseContent };
          if (savedContent.category === undefined && savedContent.liveCategory === catId && catId) {
            savedContent.category = { categoryType: catType, categoryId: catId, categoryValue: catSearchVal || catId };
          }
          if (resLive.headers?.get('X-ChzzkDock-Fallback') === 'drops_disabled') {
            savedContent.dropsCampaignNo = null;
            failedParts.push('드롭스 (캠페인을 다시 확인해 주세요)');
          }
          if (!save.seenEvent) syncBroadcastFromDock(savedContent, submittedState);
          liveSuccess = true;
          succeededParts.push('방송 정보');
        } else {
          failedParts.push('방송 정보');
          let errorMsg = '치지직 서버 권한을 확인하세요.';
          try {
            const errData = await resLive.json();
            if (errData && errData.message) {
              errorMsg = errData.message;
            }
          } catch (e) {}
          if (!currentSave()) return;
          if (resLive.status === 409) {
            const revisionBeforeRefresh = broadcastRevision;
            try {
              const latest = await chzzkApi.getBroadcast();
              if (!currentSave()) return;
              if (latest.ok) {
                const data = await latest.json();
                if (currentSave() && broadcastRevision === revisionBeforeRefresh) {
                  broadcastRevision = latest.headers?.get('X-ChzzkDock-Revision') || broadcastRevision;
                  const latestContent = data.content || data;
                  syncBroadcastFromDock({
                    ...latestContent,
                    watchPartyNo: latestContent.watchParty?.watchPartyNo ?? latestContent.watchPartyNo ?? null,
                    channelDonationBoardMessage: latestContent.watchParty?.donationBoardInfo?.channelDonationBoardMessage ?? latestContent.channelDonationBoardMessage ?? '',
                    dropsCampaignNo: latestContent.dropsCampaignNo ?? null,
                    defaultThumbnailImageUrl: latestContent.defaultThumbnailImageUrl ?? null
                  });
                }
              }
            } catch (e) {}
          }
          if (!currentSave()) return;
          showToast('방송 정보 저장 실패', 'error', errorMsg);
          if (isWp) {
            const freshAfterErr = await reloadWatchPartiesOnly(true);
            if (!currentSave()) return;
            if (freshAfterErr) {
              validateAndFallbackWatchParty(freshAfterErr, true);
            }
          }
        }
      } catch (err) {
        if (!currentSave()) return;
        if (!failedParts.includes('방송 정보')) failedParts.push('방송 정보');
        showToast('방송 정보 저장 오류', 'error', err.message);
      }

        // 저장 직후 다시 조회하면 저장 중 입력한 변경을 덮어쓸 수 있다.
        if (!currentSave()) return;
        if (succeededParts.length > 0 && failedParts.length > 0) {
          saveText.textContent = '일부 적용됨';
          showToast('일부 설정만 적용됨', 'warn', `적용됨: ${succeededParts.join(', ')} · 실패: ${failedParts.join(', ')}`);
          if (liveSuccess) setTimeout(() => { if (currentSave()) checkBroadcastStateDirty(); }, 1500);
        } else if (liveSuccess) {
          saveText.textContent = '✅ 적용 완료!';
          showToast('🎉 방송 설정 적용 완료!', 'success');
          setTimeout(() => { if (currentSave()) checkBroadcastStateDirty(); }, 1500);
        } else {
          saveText.textContent = '적용';
        }
      } finally {
        if (pendingBroadcastSave === save) {
          pendingBroadcastSave = null;
          btn.disabled = false;
          spinner.style.display = 'none';
          if (!liveSuccess || !currentSave()) checkBroadcastStateDirty();
        }
      }
    }

    function applyBroadcastFieldsToForm(content, { respectFocus = false, clearMissingTags = true } = {}) {
      if (typeof content.defaultLiveTitle === 'string') {
        const titleEl = document.getElementById('live-title');
        if (titleEl && (!respectFocus || document.activeElement !== titleEl)) {
          titleEl.value = content.defaultLiveTitle;
          syncLiveTitleUI(content.defaultLiveTitle.length);
        }
      }

      const elCatSearch = document.getElementById('category-search');
      if (elCatSearch && (!respectFocus || document.activeElement !== elCatSearch) &&
          (content.category !== undefined || content.liveCategory !== undefined)) {
        const cat = content.category || {};
        const catId = cat.categoryId || content.liveCategory || '';
        const catType = catId ? (cat.categoryType || content.categoryType || 'ETC') : '';
        const catValue = catId ? categoryDisplayName(cat.categoryValue || catId) : '';
        const elCatId = document.getElementById('category-id');
        if (elCatId.value !== catId || elCatSearch.value !== catValue) dropsSelectionRevision++;
        elCatId.value = catId;
        document.getElementById('category-type').value = catType;
        elCatSearch.value = catValue;
        if (cat.posterImageUrl) rememberCategoryPoster(catId, catValue, cat.posterImageUrl);
        if (typeof cat.openLiveCount === 'number') rememberCategoryStats(cat);
        elCatSearch.dataset.confirmedValue = catValue;
        elCatSearch.dataset.confirmedId = catId;
        const catClearBtn = document.getElementById('category-clear');
        if (catClearBtn) catClearBtn.style.display = (catId || catValue) ? 'block' : 'none';
        updateCategoryFavoriteToggleUI();
      }

      if (Array.isArray(content.tags)) {
        currentTags = [...content.tags];
        renderTags();
      } else if (!respectFocus && clearMissingTags) {
        currentTags = [];
        renderTags();
      }

      if (content.adult !== undefined) currentLiveSetting.adult = !!content.adult;
      if (content.clipActive !== undefined) currentLiveSetting.clipActive = !!content.clipActive;
      if (content.paidPromotion !== undefined) currentLiveSetting.paidPromotion = !!content.paidPromotion;
      if (content.krOnlyViewing !== undefined) currentLiveSetting.krOnlyViewing = !!content.krOnlyViewing;
      if (content.replayPublishType) currentLiveSetting.replayPublishType = content.replayPublishType;

      const setChecked = (id, val) => { const el = document.getElementById(id); if (el) el.checked = val; };
      if (content.adult !== undefined) setChecked('toggle-adult', currentLiveSetting.adult);
      if (content.clipActive !== undefined) setChecked('toggle-clip', currentLiveSetting.clipActive);
      if (content.paidPromotion !== undefined) setChecked('toggle-paid-promotion', currentLiveSetting.paidPromotion);
      if (content.krOnlyViewing !== undefined) setChecked('toggle-overseas', !currentLiveSetting.krOnlyViewing);
      const radio = content.replayPublishType && document.querySelector(`input[name="replayPublishType"][value="${currentLiveSetting.replayPublishType}"]`);
      if (radio) radio.checked = true;
      syncStreamOptionIconButtons();
    }

    function syncBroadcastFromDock(content, reference = savedBroadcastBaseline) {
      if (!content || typeof content !== 'object') return;
      if (content._dockChannelId && content._dockChannelId !== userChannelId) return;
      if (typeof content._dockRevision === 'string' && broadcastRevision) {
        const incoming = content._dockRevision.split(':');
        const current = broadcastRevision.split(':');
        if (incoming.length === 2 && current.length === 2 && incoming[0] === current[0] && Number(incoming[1]) < Number(current[1])) return;
      }
      const activeSave = pendingBroadcastSave?.accountGeneration === broadcastAccountGeneration ? pendingBroadcastSave : null;
      if (typeof content._dockRequestId === 'string' && content._dockRequestId.startsWith(`${broadcastClientId}-`)) {
        if (activeSave && content._dockRequestId === activeSave.id && !activeSave.seenEvent) {
          activeSave.seenEvent = true;
          if (content._dockRevision) broadcastRevision = content._dockRevision;
          const { _dockRequestId, ...savedContent } = content;
          const sent = activeSave.state;
          if (savedContent.category === undefined && (savedContent.liveCategory || '') === sent.categoryId) {
            savedContent.category = sent.categoryId ? { categoryId: sent.categoryId, categoryType: sent.categoryType, categoryValue: sent.categoryValue } : null;
          }
          syncBroadcastFromDock(savedContent, activeSave.state);
        }
        return;
      }
      if (typeof content._dockRevision === 'string') broadcastRevision = content._dockRevision;
      const current = captureCurrentBroadcastState();
      const previous = reference || current;
      const baseline = { ...(savedBroadcastBaseline || current) };
      const applicable = {};
      const fields = [
        ['defaultLiveTitle', 'title', value => value.trim()],
        ['tags', 'tags', value => [...value].sort().join(',')],
        ['adult', 'adult', Boolean],
        ['clipActive', 'clipActive', Boolean],
        ['paidPromotion', 'paidPromotion', Boolean],
        ['krOnlyViewing', 'overseas', value => !value],
        ['replayPublishType', 'replayPublishType', value => value],
        ['defaultThumbnailImageUrl', 'thumbnail', value => value || ''],
        ['dropsCampaignNo', 'dropsCampaignNo', value => value || null],
        ['watchPartyNo', 'watchPartyNo', value => value == null ? '' : String(value)],
        ['channelDonationBoardMessage', 'boardMessage', value => value || '']
      ];
      for (const [key, field, normalize] of fields) {
        if (content[key] === undefined || (key === 'tags' && !Array.isArray(content[key])) ||
            (key === 'defaultLiveTitle' && typeof content[key] !== 'string')) continue;
        baseline[field] = normalize(content[key]);
        if (current[field] === previous[field] && (!activeSave || current[field] === activeSave.state[field])) applicable[key] = content[key];
      }
      if (content.category !== undefined || content.liveCategory !== undefined) {
        const cat = content.category || {};
        const id = cat.categoryId || content.liveCategory || '';
        const oldCategoryId = baseline.categoryId;
        const oldCategoryValue = baseline.categoryValue;
        baseline.categoryId = id;
        baseline.categoryType = id ? (cat.categoryType || content.categoryType || 'ETC') : '';
        baseline.categoryValue = id ? categoryDisplayName(cat.categoryValue || (id === current.categoryId ? current.categoryValue : id === oldCategoryId ? oldCategoryValue : id)) : '';
        if (current.categoryId === previous.categoryId && current.categoryValue === previous.categoryValue && current.categoryType === previous.categoryType &&
            current.dropsCampaignNo === previous.dropsCampaignNo &&
            (!activeSave || (current.categoryId === activeSave.state.categoryId && current.categoryValue === activeSave.state.categoryValue && current.categoryType === activeSave.state.categoryType))) {
          applicable.category = { categoryId: id, categoryType: baseline.categoryType, categoryValue: baseline.categoryValue };
        }
        if (!applicable.category && id !== current.categoryId) delete applicable.dropsCampaignNo;
      }
      currentLiveSetting.rawContent = { ...(currentLiveSetting.rawContent || {}), ...content };
      if (applicable.watchPartyNo !== undefined && baseline.watchPartyNo !== current.watchPartyNo) {
        const party = availableWatchParties.find(item => String(item.watchPartyNo) === baseline.watchPartyNo) || content.watchParty;
        if (!baseline.watchPartyNo || party) {
          const select = document.getElementById('select-watch-party');
          if (select) select.value = baseline.watchPartyNo;
          if (party && baseline.watchPartyNo) {
            if (!preWatchPartySnapshot) preWatchPartySnapshot = capturePreWatchPartySnapshot();
            applyWatchPartyLock(party, false);
          } else {
            releaseWatchPartyLock(false);
          }
          const edited = {};
          if (current.categoryId !== previous.categoryId || current.categoryValue !== previous.categoryValue || current.categoryType !== previous.categoryType) {
            edited.category = { categoryId: current.categoryId, categoryType: current.categoryType, categoryValue: current.categoryValue };
          }
          if (current.adult !== previous.adult) edited.adult = current.adult;
          if (current.clipActive !== previous.clipActive) edited.clipActive = current.clipActive;
          if (current.paidPromotion !== previous.paidPromotion) edited.paidPromotion = current.paidPromotion;
          if (current.overseas !== previous.overseas) edited.krOnlyViewing = !current.overseas;
          if (current.replayPublishType !== previous.replayPublishType) edited.replayPublishType = current.replayPublishType;
          applyBroadcastFieldsToForm(edited, { clearMissingTags: false });
          if (current.boardMessage !== previous.boardMessage) currentDonationBoardMessage = current.boardMessage;
        }
      }
      applyBroadcastFieldsToForm(applicable, { clearMissingTags: false });
      if (applicable.category && applicable.category.categoryId !== current.categoryId) {
        const category = applicable.category;
        const match = findActiveDropsCampaign(category.categoryId, category.categoryValue);
        currentDropsCampaignNo = match?.campaignNo || applicable.dropsCampaignNo || null;
        isDropsSupported = !!currentDropsCampaignNo;
        isDropsActive = !!applicable.dropsCampaignNo;
        if (!isDropsSupported && category.categoryId) {
          checkCategoryDropsSupport(category.categoryValue, category.categoryId, false);
        }
        updateDropsBadgeUI();
      }
      if (applicable.channelDonationBoardMessage !== undefined) {
        currentDonationBoardMessage = applicable.channelDonationBoardMessage || '';
      }
      if (applicable.defaultThumbnailImageUrl !== undefined) {
        currentLiveSetting.defaultThumbnailImageUrl = applicable.defaultThumbnailImageUrl || null;
        updateThumbnailToolbarButton();
      }
      if (applicable.dropsCampaignNo !== undefined) {
        isDropsActive = !!applicable.dropsCampaignNo;
        if (isDropsActive) {
          currentDropsCampaignNo = applicable.dropsCampaignNo;
          isDropsSupported = true;
        }
        updateDropsBadgeUI();
      }
      savedBroadcastBaseline = baseline;
      checkBroadcastStateDirty();
    }

    // 인기 방송 카테고리 및 약칭/은어 자동 완성 매핑 사전
    function categoryDisplayName(name) {
      return /^minecraft$/i.test(name) ? '마인크래프트' : name;
    }

    function categorySearchAlias(query) {
      const alias = CATEGORY_ALIAS_MAP[query];
      return alias === '마인크래프트' && query !== 'minecraft' ? 'Minecraft' : alias;
    }

    const CATEGORY_ALIAS_MAP = {
      '롤': '리그 오브 레전드',
      'lol': '리그 오브 레전드',
      '리그': '리그 오브 레전드',
      'league': '리그 오브 레전드',
      'league of legends': '리그 오브 레전드',
      'leagueoflegends': '리그 오브 레전드',
      '리그오브레전드': '리그 오브 레전드',
      '배그': 'PUBG: 배틀그라운드',
      'pubg': 'PUBG: 배틀그라운드',
      '배틀그라운드': 'PUBG: 배틀그라운드',
      '옵치': '오버워치',
      '옵치2': '오버워치 2',
      '오버워치2': '오버워치 2',
      'overwatch': '오버워치',
      '로아': '로스트아크',
      'lostark': '로스트아크',
      'lost ark': '로스트아크',
      '로스트아크': '로스트아크',
      '발로': '발로란트',
      '발로란트': '발로란트',
      'valorant': '발로란트',
      '저챗': 'talk',
      '저스트채팅': 'talk',
      '토크': 'talk',
      '소통': 'talk',
      'chat': 'talk',
      'talk': 'talk',
      '마크': '마인크래프트',
      'minecraft': '마인크래프트',
      '마인크래프트': '마인크래프트',
      '메플': '메이플스토리',
      '메이플': '메이플스토리',
      '메이플스토리': '메이플스토리',
      'maplestory': '메이플스토리',
      '던파': '던전앤파이터',
      'dnf': '던전앤파이터',
      '던전앤파이터': '던전앤파이터',
      '스타': '스타크래프트',
      'starcraft': '스타크래프트',
      '스타크래프트': '스타크래프트',
      '피파': 'EA SPORTS FC™ 온라인',
      'fconline': 'EA SPORTS FC™ 온라인',
      'fc온라인': 'EA SPORTS FC™ 온라인',
      '에펙': 'Apex 레전드',
      'apex': 'Apex 레전드',
      'apex레전드': 'Apex 레전드',
      '철권': '철권',
      '철권8': '철권 8',
      'tekken': '철권',
      '몬헌': '몬스터 헌터',
      '몬스터헌터': '몬스터 헌터',
      '원신': '원신',
      'genshin': '원신',
      '붕스': '붕괴: 스타레일',
      '스타레일': '붕괴: 스타레일',
      '붕괴스타레일': '붕괴: 스타레일',
      '블아': '블루 아카이브',
      '블루아카': '블루 아카이브',
      '블루아카이브': '블루 아카이브',
      '명조': '명조: 워더링 웨이브',
      '팰월드': '팰월드',
      'palworld': '팰월드',
      '스팀': '스팀',
      '포지텍스': '포지택스'
    };

    // ===== 카테고리 즐겨찾기 관리 (최대 8개, settings.json 연동) =====
    const MAX_CATEGORY_FAVORITES = 8;

    async function fetchLivePopularCategories() {
      const now = Date.now();
      if (livePopularCategories.length > 0 && (now - livePopularCategoriesLastFetch < 5000)) {
        return livePopularCategories;
      }
      livePopularCategories = [];
      try {
        const res = await chzzkApi.getRecommendedCategories();
        if (res.ok) {
          const data = await res.json();
          const list = data?.categories || [];
          if (Array.isArray(list) && list.length > 0) {
            livePopularCategories = list;
            livePopularCategoriesLastFetch = now;
          }
        }
      } catch (err) {
        console.warn('실시간 인기 카테고리 로드 실패:', err);
      }
      return livePopularCategories;
    }

    const categoryRequests = new Map();

    async function fetchCategoriesApi(keyword, reportFailure = false, includeStats = true) {
      const query = keyword?.trim();
      if (!query) return [];
      const key = JSON.stringify([dropsAccountRevision, userChannelId, query, includeStats]);
      if (!categoryRequests.has(key)) {
        const request = requestCategories(query, includeStats).finally(() => categoryRequests.delete(key));
        categoryRequests.set(key, request);
      }
      const results = await categoryRequests.get(key);
      return reportFailure ? results : (results ?? []);
    }

    async function requestCategories(query, includeStats, retries = 1) {
      for (let attempt = 0; attempt <= retries; attempt++) {
        try {
          const res = await chzzkApi.searchCategories(query, 50, includeStats);
          if (res.ok) {
            const data = await res.json();
            const items = Array.isArray(data) ? data : data?.content?.results;
            if (Array.isArray(items)) return items;
          }
        } catch {}
        if (attempt < retries) {
          await new Promise(resolve => setTimeout(resolve, 250));
        }
      }
      return null;
    }

    function showCategorySearchFailure() {
      const dropdown = document.getElementById('category-dropdown');
      const retry = domEl('button', {
        type: 'button', text: '↻ 다시 시도',
        on: { click: () => {
          retry.disabled = true;
          document.getElementById('category-search').focus();
          refreshCategoryPicker();
        } }
      });
      setCategoryErrorState(false);
      dropdown.replaceChildren(domEl('div', { className: 'category-search-failure' },
        domEl('span', { text: '검색에 실패했어요', attrs: { role: 'status' } }), retry));
      dropdown.style.display = 'block';
    }

    let categorySearchSeq = 0;

    function categoryPickerQuery() {
      const input = document.getElementById('category-search');
      const value = input?.value.trim() || '';
      const selected = document.getElementById('category-id')?.value;
      return selected && (value === input?.dataset.confirmedValue || value === selected) ? '' : value;
    }

    function refreshCategoryPicker() {
      const dropdown = document.getElementById('category-dropdown');
      if (!dropdown) return;
      dropdown.style.display = 'block';
      const query = categoryPickerQuery();
      if (query) return searchCategories(query);
      return renderFavoritesDropdown();
    }
    async function searchCategories(query) {
      const seq = ++categorySearchSeq;
      if (!query || !query.trim()) {
        const dropdown = document.getElementById('category-dropdown');
        if (dropdown) dropdown.style.display = 'none';
        return;
      }

      const qTrim = query.trim();
      const qLower = qTrim.toLowerCase();
      const mappedAlias = categorySearchAlias(qLower);

      try {
        if (activeChannelDrops.length === 0 && userChannelId) {
          fetchChannelDropsCampaigns().catch(() => {});
        }
        // 별칭 매핑이 있는 경우, 별칭 검색과 원본 검색을 병렬로 동시 요청
        const includeStats = categoryStatsEnabled();
        const reqs = [fetchCategoriesApi(qTrim, true, includeStats)];
        if (mappedAlias && mappedAlias.toLowerCase() !== qLower) {
          reqs.push(fetchCategoriesApi(mappedAlias, true, includeStats));
        }

        const responses = await Promise.all(reqs);
        if (seq !== categorySearchSeq) return;
        let mergedList = [];
        const seenIds = new Set();

        // 매핑된 별칭 결과가 있으면 최우선 배치
        if (responses.length > 1) {
          for (const item of responses[1] || []) {
            if (item && item.categoryId && !seenIds.has(item.categoryId)) {
              seenIds.add(item.categoryId);
              mergedList.push(item);
            }
          }
        }

        for (const item of responses[0] || []) {
          if (item && item.categoryId && !seenIds.has(item.categoryId)) {
            seenIds.add(item.categoryId);
            mergedList.push(item);
          }
        }

        // '저챗'/'토크'/'소통'/'talk'의 경우 공식 talk 항목 보장
        if (qLower === '저챗' || qLower === '저스트채팅' || qLower === '토크' || qLower === '소통' || qLower === 'talk') {
          if (!seenIds.has('talk')) {
            mergedList.unshift({
              categoryType: 'ETC',
              categoryId: 'talk',
              categoryValue: 'talk',
              posterImageUrl: 'https://ssl.pstatic.net/static/nng/glive/icon/category_poster_talk.png'
            });
          }
        }

        const cleanStr = s => (s || '').replace(/\s+/g, '').toLowerCase();
        const targetClean = cleanStr(categoryDisplayName(mappedAlias || qTrim));

        mergedList.sort((a, b) => {
          const aId = a.categoryId || '';
          const bId = b.categoryId || '';
          const aFav = isCategoryFavorite(aId) ? 1 : 0;
          const bFav = isCategoryFavorite(bId) ? 1 : 0;
          if (aFav !== bFav) return bFav - aFav; // 즐겨찾기 등록 항목 최우선

          const aVal = categoryDisplayName(a.categoryValue || a.categoryId || '').toLowerCase();
          const bVal = categoryDisplayName(b.categoryValue || b.categoryId || '').toLowerCase();
          const target = categoryDisplayName(mappedAlias || qTrim).toLowerCase();

          // 1단계: 띄어쓰기 무관 완전 일치
          const aCleanExact = cleanStr(aVal) === targetClean ? 1 : 0;
          const bCleanExact = cleanStr(bVal) === targetClean ? 1 : 0;
          if (aCleanExact !== bCleanExact) return bCleanExact - aCleanExact;

          // 2단계: 띄어쓰기 포함 원문 완전 일치
          const aExact = aVal === target ? 1 : 0;
          const bExact = bVal === target ? 1 : 0;
          if (aExact !== bExact) return bExact - aExact;

          // 3단계: 전방 일치
          const aStarts = aVal.startsWith(target) ? 1 : 0;
          const bStarts = bVal.startsWith(target) ? 1 : 0;
          if (aStarts !== bStarts) return bStarts - aStarts;

          return 0;
        });

        const dropdown = document.getElementById('category-dropdown');
        if (dropdown?.style.display !== 'block' || seq !== categorySearchSeq || categoryPickerQuery() !== qTrim) return;

        if (!mergedList.length && responses.includes(null)) return showCategorySearchFailure();
        if (!mergedList.length) {
          dropdown.replaceChildren(
            domEl('div', { className: 'px-2.5 py-3 text-[11px] text-chzzk-muted text-center', text: '검색 결과 없음' })
          );
          dropdown.style.display = 'block';
          return;
        }

        dropdown.replaceChildren(...mergedList.map(cat => {
          const catType = cat.categoryType || 'GAME';
          const catId = cat.categoryId || '';
          const catVal = categoryDisplayName(cat.categoryValue || catId);
          const poster = cat.posterImageUrl || '';
          if (poster && typeof rememberCategoryPoster === 'function') {
            rememberCategoryPoster(catId, catVal, poster);
          }
          if (typeof rememberCategoryStats === 'function') {
            rememberCategoryStats(cat);
          }
          const stats = (typeof cat.openLiveCount === 'number')
            ? cat
            : (typeof getCategoryStats === 'function' ? getCategoryStats(catId, livePopularCategories) : null);
          const dropsCampaignNo = extractDropsCampaignNo(cat);
          const isFav = isCategoryFavorite(catId);
          return createCategoryRowEl(catType, catId, catVal, poster, dropsCampaignNo, isFav, stats);
        }));
        dropdown.style.display = 'block';
      } catch (err) {
        console.error('카테고리 검색 오류', err);
      }
    }

    function selectCategoryItem(el) {
      const id = el.getAttribute('data-id') || '';
      const value = el.getAttribute('data-value') || '';
      if (!id && !value) {
        clearCategory(true);
        return;
      }
      const type = el.getAttribute('data-type') || 'ETC';
      const drops = el.getAttribute('data-drops') || '';
      selectCategory(type, id, value, drops ? (Number(drops) || drops) : null);
      const elSearch = document.getElementById('category-search');
      if (elSearch && document.activeElement === elSearch && typeof elSearch.blur === 'function') {
        elSearch.blur();
      }
    }

    function selectCategory(type, id, value, dropsCampaignNo = null) {
      value = categoryDisplayName(value);
      dropsSelectionRevision++;
      if ((id && id.toLowerCase() === 'talk') || (value && value.toLowerCase() === 'talk')) {
        id = 'talk';
        value = 'talk';
        type = 'ETC';
      }
      const elSearch = document.getElementById('category-search');
      if (elSearch) {
        elSearch.value = value;
        elSearch.dataset.confirmedValue = value;
        elSearch.dataset.confirmedId = id;
      }
      document.getElementById('category-type').value = type;
      document.getElementById('category-id').value = id;
      document.getElementById('category-dropdown').style.display = 'none';
      document.getElementById('category-clear').style.display = 'block';

      const matchedDrop = findActiveDropsCampaign(id, value);
      const targetDropNo = (matchedDrop && matchedDrop.campaignNo) ? matchedDrop.campaignNo : dropsCampaignNo;

      if (targetDropNo) {
        currentDropsCampaignNo = targetDropNo;
        isDropsSupported = true;
        isDropsActive = true;
        void refreshSelectedDrops(targetDropNo, guardDropsSelection());
      } else {
        clearDropsSelection();
        if (value || id) {
          checkCategoryDropsSupport(value, id);
        }
      }
      updateDropsBadgeUI();
      setCategoryErrorState(false);
      updateCategoryFavoriteToggleUI();

      showToast(`카테고리: ${value}`, 'info');
      checkBroadcastStateDirty();
    }

    function setCategoryErrorState(hasError) {
      const elSearch = document.getElementById('category-search');
      const elMsg = document.getElementById('category-error-msg');
      if (elSearch) {
        if (hasError) {
          elSearch.classList.add('!border-rose-500', 'bg-rose-950/20');
        } else {
          elSearch.classList.remove('!border-rose-500', 'bg-rose-950/20');
        }
      }
      if (elMsg) {
        if (hasError) {
          elMsg.classList.remove('hidden');
          elMsg.classList.add('flex');
        } else {
          elMsg.classList.add('hidden');
          elMsg.classList.remove('flex');
        }
      }
      if (hasError) document.getElementById('badge-drops-toggle')?.classList.add('hidden');
      else updateDropsBadgeUI();
    }

    let pendingCategoryConfirmation;

    function autoConfirmOrValidateCategory() {
      const input = document.getElementById('category-search');
      const id = document.getElementById('category-id');
      const key = JSON.stringify([dropsAccountRevision, userChannelId, input?.value.trim(), id?.value]);
      if (pendingCategoryConfirmation?.key === key) return pendingCategoryConfirmation.promise;
      const promise = confirmCategoryInput().finally(() => {
        if (pendingCategoryConfirmation?.promise === promise) pendingCategoryConfirmation = null;
      });
      pendingCategoryConfirmation = { key, promise };
      return promise;
    }

    async function confirmCategoryInput() {
      const elSearch = document.getElementById('category-search');
      const elId = document.getElementById('category-id');
      const dropdown = document.getElementById('category-dropdown');
      if (!elSearch) return;

      const val = elSearch.value.trim();
      const initialId = elId?.value || '';
      if (!val || val === '없음') {
        clearCategory();
        setCategoryErrorState(false);
        return;
      }
      const valLower = val.toLowerCase();
      if (valLower === 'talk' || valLower === '저챗' || valLower === '저스트채팅' || valLower === '토크' || valLower === '소통') {
        selectCategory('ETC', 'talk', 'talk', null);
        setCategoryErrorState(false);
        return;
      }

      // 1. 이미 정상 확정된 카테고리인 경우 (confirmedValue와 일치하고 id가 있는 경우)
      if (elId && elId.value && (elSearch.dataset.confirmedValue === val || elId.value === val)) {
        setCategoryErrorState(false);
        return;
      }

      // 2. 이전 검색 결과가 남아 있을 수 있으므로 정확히 일치하는 항목만 선택
      const items = dropdown ? dropdown.querySelectorAll('.category-item') : [];
      const matchingItem = Array.from(items).find(item =>
        (item.getAttribute('data-value') || '').trim().toLowerCase() === valLower ||
        (item.getAttribute('data-id') || '').trim().toLowerCase() === valLower
      );
      if (matchingItem) {
        selectCategoryItem(matchingItem);
        setCategoryErrorState(false);
        return;
      }

      // 3. 드롭다운이 안 떴거나 비어있었다면 직접 API로 1위 항목 검색 후 자동 매핑
      try {
        const account = dropsAccountRevision;
        const channel = userChannelId;
        const alias = categorySearchAlias(valLower);
        const queries = CATEGORY_ALIAS_MAP[valLower] === '마인크래프트' ? [val, alias] : [val];
        const responses = await Promise.all(queries.map(q => fetchCategoriesApi(q, true)));
        const results = responses.filter(Boolean).flat();
        if (account !== dropsAccountRevision || channel !== userChannelId) return false;
        if (elSearch.value.trim() !== val || (elId?.value || '') !== initialId) return false;
        if (!results.length && responses.includes(null)) return 'unavailable';
        if (results.length > 0) {
          const match = results.find(item => queries.length > 1
            ? categoryDisplayName(item.categoryValue || item.categoryId) === '마인크래프트'
            : item.categoryValue?.toLowerCase() === valLower || item.categoryId === val) || results[0];
          const dropsCampaignNo = extractDropsCampaignNo(match);
          rememberCategoryPoster(match.categoryId, match.categoryValue, match.posterImageUrl);
          rememberCategoryStats(match);
          selectCategory(match.categoryType || 'GAME', match.categoryId || '', match.categoryValue || match.categoryId || '', dropsCampaignNo);
          setCategoryErrorState(false);
        } else {
          setCategoryErrorState(true);
          return false;
        }
      } catch (e) {
        if (elSearch.value.trim() !== val || (elId?.value || '') !== initialId) return false;
        return 'unavailable';
      }
    }

    function validateCategoryInput() {
      const elSearch = document.getElementById('category-search');
      const elId = document.getElementById('category-id');
      if (!elSearch) return;
      const val = elSearch.value.trim();
      if (!val || val === '없음') {
        setCategoryErrorState(false);
      } else if (elId && elId.value && (elSearch.dataset.confirmedValue === val || !elSearch.dataset.confirmedValue)) {
        setCategoryErrorState(false);
      } else {
        autoConfirmOrValidateCategory().then(result => {
          if (result === 'unavailable' && categoryPickerQuery() === val) {
            showCategorySearchFailure();
          }
        });
      }
    }

    function clearCategory(showNotify = false) {
      dropsSelectionRevision++;
      const elSearch = document.getElementById('category-search');
      if (elSearch) {
        elSearch.value = '';
        elSearch.dataset.confirmedValue = '';
        elSearch.dataset.confirmedId = '';
        if (typeof document !== 'undefined' && document.activeElement === elSearch && typeof elSearch.blur === 'function') {
          elSearch.blur();
        }
      }
      document.getElementById('category-type').value = '';
      document.getElementById('category-id').value = '';
      const dropdown = document.getElementById('category-dropdown');
      if (dropdown) dropdown.style.display = 'none';
      document.getElementById('category-clear').style.display = 'none';

      clearDropsSelection();
      updateDropsBadgeUI();
      setCategoryErrorState(false);
      updateCategoryFavoriteToggleUI();

      checkBroadcastStateDirty();
      if (showNotify) {
        showToast('카테고리: 없음', 'info');
      }
    }

    function syncLiveTitleUI(len) {
      const n = Math.max(0, Number(len) || 0);
      const elTitle = document.getElementById('live-title');
      const countEl = document.getElementById('title-count');
      const clearBtn = document.getElementById('title-clear');
      const showCounter = n > 0;
      if (countEl) {
        countEl.textContent = `${n}/50`;
        countEl.classList.toggle('hidden', !showCounter);
        countEl.classList.toggle('font-bold', n >= 48);
        countEl.classList.toggle('near-limit', n >= 40);
        countEl.classList.toggle('at-limit', n >= 48);
      }
      if (elTitle) elTitle.classList.toggle('has-title-counter', showCounter);
      if (clearBtn) clearBtn.style.display = n > 0 ? 'block' : 'none';
    }

    function clearTitle() {
      const elTitle = document.getElementById('live-title');
      if (elTitle) {
        elTitle.value = '';
        syncLiveTitleUI(0);
        elTitle.focus();
        checkBroadcastStateDirty();
      }
    }

    function addTag(value) {
      if (!value) return false;
      value = value.replace(/\s+/g, '');
      if (!value) return false;
      if (!/^[a-zA-Z0-9가-힣ㄱ-ㅎㅏ-ㅣ]+$/.test(value)) {
        showToast('입력 오류', 'error', '공백 및 특수문자는 사용할 수 없습니다.');
        return false;
      }
      if (value.length > 15) {
        showToast('태그 길이 제한', 'warn', '태그는 최대 15자까지 입력할 수 있습니다.');
        return false;
      }
      if (currentTags.length >= 5) {
        showToast('태그 제한', 'warn', '태그는 최대 5개까지 추가할 수 있습니다.');
        return false;
      }
      if (currentTags.includes(value)) {
        showToast('중복 태그', 'warn', '이미 추가된 태그입니다.');
        return false;
      }
      currentTags.push(value);
      renderTags();
      return true;
    }

    function removeTag(index) {
      if (index >= 0 && index < currentTags.length) {
        currentTags.splice(index, 1);
        renderTags();
      }
    }

    function updateTagCharCounter() {
      const inputEl = document.getElementById('tag-inline-input');
      const counterEl = document.getElementById('tag-char-counter');
      if (!inputEl || !counterEl) return;
      const len = inputEl.value.length;
      counterEl.textContent = `${len}/15`;
      if (len >= 15) {
        counterEl.className = 'absolute -top-3 right-0 text-[8.5px] font-bold px-1 py-0 rounded bg-rose-950/90 border border-rose-500 text-rose-300 shadow-md select-none pointer-events-none transition-colors duration-150 animate-pulse';
      } else if (len >= 12) {
        counterEl.className = 'absolute -top-3 right-0 text-[8.5px] font-bold px-1 py-0 rounded bg-amber-950/90 border border-amber-500 text-amber-300 shadow-md select-none pointer-events-none transition-colors duration-150';
      } else {
        counterEl.className = 'absolute -top-3 right-0 text-[8.5px] font-bold px-1 py-0 rounded bg-[#0B0F15] border border-[#00FFA3]/50 text-[#00FFA3] shadow-md select-none pointer-events-none transition-colors duration-150';
      }
    }

    function openTagInput() {
      if (currentTags.length >= 5) {
        showToast('태그 제한', 'warn', '태그는 최대 5개까지 추가할 수 있습니다.');
        return;
      }
      isTagInputOpen = true;
      const inlineBox = document.getElementById('tag-inline-box');
      const btnOpen = document.getElementById('btn-open-tag');
      const inputEl = document.getElementById('tag-inline-input');

      if (inlineBox) inlineBox.style.display = 'inline-flex';
      if (btnOpen) btnOpen.style.display = 'none';

      if (inputEl) {
        inputEl.value = '';
        updateTagCharCounter();
        requestAnimationFrame(() => {
          inputEl.focus();
        });
      }
    }

    function closeTagInput() {
      isTagInputOpen = false;
      const inlineBox = document.getElementById('tag-inline-box');
      const btnOpen = document.getElementById('btn-open-tag');
      const inputEl = document.getElementById('tag-inline-input');

      if (inlineBox) inlineBox.style.display = 'none';
      if (btnOpen && currentTags.length < 5) btnOpen.style.display = 'inline-flex';
      if (inputEl) inputEl.value = '';
    }

    function confirmTagInput() {
      const inputEl = document.getElementById('tag-inline-input');
      if (!inputEl) return;
      const val = inputEl.value.trim();
      if (!val) {
        closeTagInput();
        return;
      }
      const ok = addTag(val);
      if (ok) {
        inputEl.value = '';
        updateTagCharCounter();
        if (currentTags.length >= 5) {
          closeTagInput();
        } else {
          requestAnimationFrame(() => {
            inputEl.focus();
          });
        }
      }
    }

    function renderTags() {
      const chipsWrapper = document.getElementById('tag-chips-wrapper');
      const countEl = document.getElementById('tag-count-label');
      const inlineBox = document.getElementById('tag-inline-box');
      const btnOpen = document.getElementById('btn-open-tag');

      if (countEl) {
        countEl.textContent = `${currentTags.length}/5`;
      }

      if (chipsWrapper) {
        const nodes = [];

        // 1. 치지직 같이보기 시스템 규정 필수 태그 (스튜디오 동일: 삭제 불가 전용 고정 뱃지)
        if (activeWatchParty && activeWatchParty.watchPartyTag) {
          const isRs = activeWatchParty.watchPartyType === 'RS';
          const badgeClass = isRs
            ? '!border-[#00FFA3]/40 !bg-[#00FFA3]/10 !text-[#00FFA3]'
            : '!border-purple-500/40 !bg-purple-500/10 !text-purple-300';

          const chip = document.createElement('span');
          chip.className = `tag-chip ${badgeClass} font-semibold cursor-default flex items-center gap-1 select-none`;
          chip.title = '치지직 같이보기 규정 태그 (자동 부여 및 고정)';

          const ns = 'http://www.w3.org/2000/svg';
          const svg = document.createElementNS(ns, 'svg');
          svg.setAttribute('width', '11');
          svg.setAttribute('height', '11');
          svg.setAttribute('viewBox', '0 0 24 24');
          svg.setAttribute('fill', 'none');
          svg.setAttribute('class', 'flex-shrink-0');
          svg.setAttribute('aria-hidden', 'true');
          const addSvg = (tag, attrs) => {
            const el = document.createElementNS(ns, tag);
            Object.entries(attrs).forEach(([k, v]) => el.setAttribute(k, v));
            svg.appendChild(el);
          };
          addSvg('path', { d: 'M8 10V7.5a4 4 0 0 1 8 0V10', stroke: '#CBD5E1', 'stroke-width': '2.6', 'stroke-linecap': 'round' });
          addSvg('rect', { x: '4.5', y: '10', width: '15', height: '11', rx: '2.6', fill: '#FBBF24' });
          addSvg('path', { d: 'M12 10h4.9a2.6 2.6 0 0 1 2.6 2.6v5.8a2.6 2.6 0 0 1-2.6 2.6H12V10Z', fill: '#F59E0B' });
          addSvg('circle', { cx: '12', cy: '15', r: '1.7', fill: '#78350F' });
          addSvg('rect', { x: '11.2', y: '15.5', width: '1.6', height: '2.8', rx: '0.8', fill: '#78350F' });

          const txt = document.createElement('span');
          txt.textContent = activeWatchParty.watchPartyTag;
          chip.append(svg, txt);
          nodes.push(chip);
        }

        // 2. 사용자가 직접 등록한 일반 태그 목록 (최대 5개, 삭제 가능)
        currentTags.forEach((tag, i) => {
          const chip = document.createElement('span');
          chip.className = 'tag-chip';
          chip.appendChild(document.createTextNode(tag + ' '));
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.title = '태그 삭제';
          btn.textContent = '✕';
          btn.addEventListener('click', () => removeTag(i));
          chip.appendChild(btn);
          nodes.push(chip);
        });

        chipsWrapper.replaceChildren(...nodes);
      }

      if (currentTags.length >= 5) {
        if (inlineBox) inlineBox.style.display = 'none';
        if (btnOpen) btnOpen.style.display = 'none';
        isTagInputOpen = false;
      } else {
        if (isTagInputOpen) {
          if (inlineBox) inlineBox.style.display = 'inline-flex';
          if (btnOpen) btnOpen.style.display = 'none';
        } else {
          if (inlineBox) inlineBox.style.display = 'none';
          if (btnOpen) btnOpen.style.display = 'inline-flex';
        }
      }

      checkBroadcastStateDirty();
    }

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', startApp);
} else {
  startApp();
}

function emphasizeCategoryError() {
  setCategoryErrorState(true);
  const message = document.getElementById('category-error-msg');
  if (message && typeof message.animate === 'function' && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) {
    message.animate([{transform:'translateX(0)'},{transform:'translateX(-5px)'},{transform:'translateX(5px)'},{transform:'translateX(-3px)'},{transform:'translateX(0)'}], {duration:320});
  }
}
