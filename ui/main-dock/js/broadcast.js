// ui/main-dock/js/broadcast.js


async function fetchSessionBootstrap() {
  const res = await chzzkApi.getSessionBootstrap();
  if (!res.ok) throw new Error(`부트스트랩 실패 (HTTP ${res.status})`);
  const data = await res.json();

  if (data.config) {
    serverConfig = data.config;
    const offlineBanner = document.getElementById('dock-server-offline-banner');
    if (offlineBanner) offlineBanner.classList.add('hidden');
  }

  if (Array.isArray(data.sessions)) {
    cachedSessions = data.sessions;
  }

  return applyBootstrapState(data);
}

function setAuthConnectedUI() {
  const elLoginBox = document.getElementById('header-login-required-btn');
  if (elLoginBox) elLoginBox.style.display = 'none';
}

function applyBootstrapState(content) {
  const elChannelName = document.getElementById('header-channel-name');
  const elLoginBox = document.getElementById('header-login-required-btn');

  if (content && (content.loggedIn === true || content.channelId)) {
    userChannelId = content.channelId || "";
    currentChannelName = content.nickname || "";
    currentChannelAvatarUrl = content.profileImageUrl || "";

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
        updateLiveStatusUI((typeof isCurrentlyLive !== 'undefined') ? isCurrentlyLive : false);
      } else {
        elChannelName.style.display = 'none';
      }
    }
    checkLiveStatus();

    setAuthConnectedUI();
    setBroadcastFormLocked(false);
    if (typeof IS_STANDALONE_REMOTE_VIEW !== 'undefined' && IS_STANDALONE_REMOTE_VIEW && typeof openRemotePanelData === 'function') {
      openRemotePanelData();
    }
    return userChannelId;
  } else {
    userChannelId = "";
    currentChannelName = "";
    if (elChannelName) elChannelName.style.display = 'none';
    if (elLoginBox) elLoginBox.style.display = 'inline-flex';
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
    var currentObsStatus = { detected: false, path: '', installed: false, needs_update: false };
    var selfHealRunning = false;
    var pendingBroadcastSave = null;
    var broadcastClientId = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
    var broadcastSaveSequence = 0;
    var broadcastRevision = null;
    var broadcastLoadSequence = 0;
    var broadcastSettingsLoaded = false;

    // ===== Font Scale & Screen Zoom (화면 및 글꼴 배율: 1.0, 1.2, 1.35) =====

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


    function updateThumbnailToolbarButton() {
      const wrap = document.getElementById('thumbnail-toolbar-wrap');
      const btn = document.getElementById('btn-thumbnail');
      const btnImg = document.getElementById('thumbnail-btn-img');
      const emptyEl = document.getElementById('thumbnail-empty-state');
      const editOverlay = document.getElementById('thumbnail-hover-edit');
      if (!btn) return;

      const thumbUrl = safeHttpUrl(currentLiveSetting.defaultThumbnailImageUrl || '');
      const hasThumb = !!thumbUrl;
      if (wrap) wrap.setAttribute('data-has-thumb', hasThumb ? 'true' : 'false');
      if (btnImg) {
        btnImg.src = hasThumb ? thumbUrl : '';
        btnImg.classList.toggle('hidden', !hasThumb);
      }
      if (emptyEl) emptyEl.classList.toggle('hidden', hasThumb);
      if (editOverlay) {
        editOverlay.classList.toggle('hidden', !hasThumb);
        editOverlay.classList.toggle('flex', hasThumb);
      }

      if (hasThumb) {
        btn.classList.remove('bg-[#121721]', 'bg-[#090D13]', 'border-dashed', 'border-[#243044]', 'text-slate-200');
        btn.classList.add('bg-[#00FFA3]/10', 'border-[#00FFA3]/60', 'text-[#00FFA3]');
        btn.title = '방송 썸네일 관리 (등록됨 · 클릭해 변경/삭제)';
      } else {
        btn.classList.remove('bg-[#00FFA3]/10', 'border-[#00FFA3]/60', 'text-[#00FFA3]');
        btn.classList.add('bg-[#090D13]', 'border-dashed', 'border-[#243044]', 'text-slate-200');
        btn.title = '방송 썸네일 관리 (없음 · 클릭해 등록)';
      }
    }

    // ── 드롭스(Drops) 캠페인 도우미 함수 ──
    const DROPS_CACHE_TTL_MS = 5000;
    const dropsCampaignDetailsCache = {};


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
      const now = Date.now();
      const cached = dropsCampaignDetailsCache[campaignNo];
      if (cached && (now - cached.ts < DROPS_CACHE_TTL_MS)) {
        applyDropsCampaignDetails(cached.details);
        return cached.details;
      }
      delete dropsCampaignDetailsCache[campaignNo];
      try {
        const res = await chzzkApi.matchDropsCampaign(campaignNo);
        if (res.ok) {
          const matchData = await res.json();
          if (matchData && matchData.supported) {
            const details = {
              campaignNo: matchData.campaignNo || campaignNo,
              title: matchData.title || '드롭스 캠페인',
              isTerminated: matchData.isTerminated,
              rewards: matchData.rewards || [],
              linkUrl: matchData.linkUrl
            };
            dropsCampaignDetailsCache[campaignNo] = { details, ts: Date.now() };
            updateDropsBadgeUI(details);
            return details;
          }
        }
      } catch (e) {
        console.warn('드롭스 캠페인 상세 조회 오류:', e);
      }
      return null;
    }

    let activeChannelDrops = []; // 채널별 실시간 활성 드롭스 캠페인 목록 캐시

    // 치지직 스튜디오 공식 API: 현재 채널이 참여 가능한 실시간 활성 드롭스 캠페인 목록 조회 (BFF)
    async function fetchChannelDropsCampaigns() {
      const requestedChannel = userChannelId;
      try {
        const res = await chzzkApi.getDropsCampaigns();
        if (res.ok) {
          const data = await res.json();
          if (requestedChannel !== userChannelId) return activeChannelDrops;
          activeChannelDrops = Array.isArray(data) ? data : (data?.content?.campaignList || []);
          return activeChannelDrops;
        }
      } catch (e) {
        console.warn('채널 드롭스 캠페인 목록 조회 실패:', e);
      }
      return activeChannelDrops;
    }

    // 카테고리 ID 또는 이름과 일치하는 실시간 활성 드롭스 캠페인 탐색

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


    async function checkCategoryDropsSupport(keyword, targetId, activate = true) {
      if (!keyword && !targetId) return;
      const requestedChannel = userChannelId;
      const stillSelected = () => requestedChannel === userChannelId && (document.getElementById('category-id')?.value || '') === (targetId || '') &&
        (document.getElementById('category-search')?.value || '').trim() === (keyword || '').trim();
      try {
        // 1. 채널 활성 드롭스 목록이 아직 비어있다면 공식 API 우선 로드
        if (activeChannelDrops.length === 0 && userChannelId) {
          await fetchChannelDropsCampaigns(userChannelId);
        }
        if (!stillSelected()) return;

        // 2. 공식 채널 활성 캠페인과 매칭
        const matched = findActiveDropsCampaign(targetId, keyword);
        if (matched && matched.campaignNo) {
          currentDropsCampaignNo = matched.campaignNo;
          isDropsSupported = true;
          if (activate) isDropsActive = true;
          updateDropsBadgeUI();
          await fetchDropsCampaignDetails(matched.campaignNo);
          checkBroadcastStateDirty();
          return;
        }

        // 3. 만약 채널 활성 목록에서 못 찾았더라도 카테고리 검색 결과 보조 확인
        const results = await fetchCategoriesApi(keyword || targetId);
        if (!stillSelected()) return;
        const match = results.find(item => (targetId && item.categoryId === targetId) || (item.categoryValue && keyword && item.categoryValue.toLowerCase() === keyword.toLowerCase())) || results[0];
        if (match) {
          const dropsNo = extractDropsCampaignNo(match);
          if (dropsNo) {
            const details = await fetchDropsCampaignDetails(dropsNo);
            if (!stillSelected()) return;
            // 종료되지 않은 캠페인인 경우에만 채택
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

        // 드롭스 미지원 카테고리인 경우 리셋
        currentDropsCampaignNo = null;
        isDropsSupported = false;
        isDropsActive = false;
        updateDropsBadgeUI();
      } catch (e) {
        console.warn('드롭스 지원 여부 확인 오류', e);
      }
    }

    // ── 드롭스(Drops) 캠페인 원클릭 토글 뱃지 & 보상 툴팁 UI ──

    function updateDropsBadgeUI(cachedDetails = null) {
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

      if (isDropsActive) {
        btn.className = 'px-1.5 py-0.5 rounded text-[9.5px] font-bold transition-all flex items-center gap-1 leading-none cursor-pointer border bg-[#00FFA3]/15 text-[#00FFA3] border-[#00FFA3]/40 hover:bg-[#00FFA3]/25';
        text.textContent = '드롭스 ON';
        btn.title = '클릭해서 On/Off';
      } else {
        btn.className = 'px-1.5 py-0.5 rounded text-[9.5px] font-medium transition-all flex items-center gap-1 leading-none cursor-pointer border bg-[#161F2E] text-slate-400 border-[#243044] hover:bg-[#1E2738] hover:text-slate-300';
        text.textContent = '드롭스 OFF';
        btn.title = '클릭해서 On/Off';
      }

      // 보상 툴팁 내용 업데이트
      const details = cachedDetails || (currentDropsCampaignNo ? dropsCampaignDetailsCache[currentDropsCampaignNo]?.details || null : null);
      if (tooltipTitle && details) {
        const titleText = details.title || '드롭스 보상';
        const safeLink = safeHttpUrl(details.linkUrl || '');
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
            extIcon.setAttribute('class', 'shrink-0 text-[#00FFA3]');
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
              className: 'text-white hover:text-[#00FFA3] underline decoration-[#00FFA3]/50 hover:decoration-[#00FFA3] transition-colors truncate flex items-center gap-1 cursor-pointer',
              title: '드롭스 안내 페이지 열기 (기본 브라우저)',
              on: {
                click: (e) => {
                  e.preventDefault();
                  openExternalUrl(safeLink, '드롭스 상세 안내');
                }
              }
            },
              domEl('span', { text: titleText }),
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
            return domEl('div', { className: 'flex items-center gap-2 p-1.5 rounded-lg bg-[#161F2E] border border-[#243044] hover:bg-[#1C283C] transition-colors' },
              domEl('div', { className: 'w-8 h-8 rounded-md bg-[#0D1219] border border-[#243044] flex items-center justify-center p-0.5 shrink-0 overflow-hidden' },
                safeImg
                  ? domEl('img', {
                      src: safeImg,
                      alt: '',
                      className: 'w-full h-full object-contain',
                      on: { error: (e) => { if (e.currentTarget.parentElement) e.currentTarget.parentElement.textContent = '🎁'; } }
                    })
                  : domEl('span', { className: 'text-xs', text: '🎁' })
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

      // 1. 개별 입력 요소 테두리 & 타이틀 점 하이라이트 (글로우 효과 없음)
      const elTitle = document.getElementById('live-title');
      if (elTitle) elTitle.classList.toggle('border-dirty', titleDirty);
      const dotTitle = document.getElementById('dot-dirty-title');
      if (dotTitle) dotTitle.style.display = titleDirty ? 'inline-block' : 'none';

      const elCatSearch = document.getElementById('category-search');
      if (elCatSearch) elCatSearch.classList.toggle('border-dirty', (catDirty || dropsDirty));
      const dotCat = document.getElementById('dot-dirty-category');
      if (dotCat) dotCat.style.display = (catDirty || dropsDirty) ? 'inline-block' : 'none';

      const elTagBox = document.getElementById('tag-container');
      if (elTagBox) elTagBox.classList.toggle('border-dirty', tagsDirty);
      const dotTags = document.getElementById('dot-dirty-tags');
      if (dotTags) dotTags.style.display = tagsDirty ? 'inline-block' : 'none';

      const elThumbBtn = document.getElementById('btn-thumbnail');
      if (elThumbBtn) elThumbBtn.classList.toggle('border-dirty', thumbDirty);
      const dotThumb = document.getElementById('dot-dirty-thumbnail');
      if (dotThumb) dotThumb.style.display = thumbDirty ? 'inline-block' : 'none';

      const elWpSelect = document.getElementById('select-watch-party');
      if (elWpSelect) elWpSelect.classList.toggle('border-dirty', wpDirty);
      const dotWp = document.getElementById('dot-dirty-watch-party');
      if (dotWp) dotWp.style.display = wpDirty ? 'inline-block' : 'none';

      // 2. 다시보기 & 방송 옵션 버튼 변경 알림
      const streamDirty = adultDirty || clipDirty || overseasDirty || paidDirty;
      [
        ['btn-opt-replay', replayDirty],
        ['btn-opt-adult', adultDirty],
        ['btn-opt-clip', clipDirty],
        ['btn-opt-overseas', overseasDirty],
        ['btn-opt-paid', paidDirty]
      ].forEach(([id, dirty]) => {
        document.getElementById(id)?.classList.toggle('is-dirty', dirty);
      });

      const isDirty = titleDirty || catDirty || tagsDirty || thumbDirty || streamDirty || replayDirty || wpDirty || boardDirty || dropsDirty;

      setSaveButtonDirty(isDirty);
      if (typeof updatePresetToolbarLabel === 'function') updatePresetToolbarLabel();
      return isDirty;
    }


    function setSaveButtonDirty(isDirty) {
      const btn = document.getElementById('btn-save');
      const saveText = document.getElementById('save-text');
      if (!btn) return;

      if (isDirty) {
        btn.classList.add('is-dirty');
        if (saveText) saveText.textContent = '변경사항 적용';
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

    function toggleBroadcastThumbView(show) {
      const mainView = document.getElementById('broadcast-card-main');
      const thumbView = document.getElementById('broadcast-card-thumbnail');
      if (!mainView || !thumbView) return;
      const openThumb = (typeof show === 'boolean') ? show : thumbView.classList.contains('hidden');
      if (openThumb && typeof closeAllPopovers === 'function') closeAllPopovers();
      mainView.classList.toggle('hidden', openThumb);
      thumbView.classList.toggle('hidden', !openThumb);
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
        let replayTip = '다시보기: 확인 후 공개';
        if (replayVal === 'AUTO') {
          btnReplay.classList.add('is-on');
          replayTip = '다시보기: 자동 공개';
          if (svgReplay) {
            svgReplay.innerHTML = '<path d="M12 15V3"/><path d="m7 8 5-5 5 5"/><path d="M4 16v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3"/>';
          }
        } else if (replayVal === 'NONE') {
          replayTip = '다시보기: 생성 안함';
          if (svgReplay) {
            svgReplay.innerHTML = '<circle cx="12" cy="12" r="9"/><line x1="5.6" y1="5.6" x2="18.4" y2="18.4"/>';
          }
        } else {
          btnReplay.classList.add('is-manual');
          replayTip = '다시보기: 확인 후 공개';
          if (svgReplay) {
            svgReplay.innerHTML = '<circle cx="12" cy="12" r="9"/><path d="m8.5 12.5 2.5 2.5 4.5-5"/>';
          }
        }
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
    let isCheckingLiveStatus = false;
    let isCurrentlyLive = false;
    let currentViewerCount = 0;
    let showViewerCountState = true;


    async function checkLiveStatus() {
      clearTimeout(liveCheckTimeout);
      if (isCheckingLiveStatus) return;
      if (!userChannelId || document.hidden) {
        liveCheckTimeout = setTimeout(checkLiveStatus, 10000);
        return;
      }

      isCheckingLiveStatus = true;
      try {
        let isLive = false;
        let viewerCount = 0;

        // 치지직 실시간 라이브 상태 BFF 호출 (쿠키 불필요, 공개 캐싱)
        const res = await chzzkApi.getLiveStatus();
        if (res.ok) {
          const content = await res.json();
          if (content && (content.isLive || content.status === 'OPEN')) {
            isLive = true;
            viewerCount = typeof content.concurrentUserCount === 'number' ? content.concurrentUserCount : 0;
          }
        }

        isCurrentlyLive = isLive;
        currentViewerCount = viewerCount;
        updateLiveStatusUI(isLive, viewerCount);
      } catch (e) {
        console.warn('[CHZZK Dock] 라이브 상태 확인 오류:', e);
      } finally {
        isCheckingLiveStatus = false;
      }

      // 방송 중일 때는 10초마다 시청자 증감 실시간 반영, 오프라인일 때는 15초마다 확인
      const nextDelay = isCurrentlyLive ? 10000 : 15000;
      liveCheckTimeout = setTimeout(checkLiveStatus, nextDelay);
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

      if (openLive) {
        // 방송 중 (ON / LIVE): 2px 솔리드 레드 테두리 + 아바타 하단 LIVE 배지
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
        // 방송 꺼짐 (OFF): 기본 대비 테두리 유지 + LIVE 배지 숨김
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

      if (elChannelText && currentChannelName) {
        elChannelText.textContent = currentChannelName;
      }
      if (elChannelName) {
        elChannelName.style.display = currentChannelName ? 'inline-flex' : 'none';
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
            if (!e || !e.data) return;
            updateStreamElapsedBadge({
              streaming: !!e.data.streaming,
              time: e.data.time || '00:00:00',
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
              updateStreamElapsedBadge({ streaming: false, time: '00:00:00' });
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


    function renderSessionItems(sessions) {
      const listContainer = document.getElementById('channel-list-items');
      if (!listContainer) return;
      if (!sessions || sessions.length === 0) {
        listContainer.replaceChildren(
          domEl('div', { className: 'p-2 text-center text-[10px] text-slate-400', text: '연동된 계정이 없습니다.' })
        );
        return;
      }
      listContainer.replaceChildren(...sessions.map(s => {
        const isActive = s.active;
        const isExp = s.expired;
        const isAvatarLive = Boolean(isActive && isCurrentlyLive);
        const avatarStateCls = isAvatarLive ? 'is-live' : '';
        const safeAvatar = safeHttpUrl(s.profile_image_url || '');
        const fallbackAvatar = () => domEl('div', {
          className: `channel-session-avatar ${avatarStateCls} w-10 h-10 rounded-full bg-[#161F2E] flex items-center justify-center text-sm flex-shrink-0`,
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
          ? domEl('span', { className: 'text-[8.5px] px-1 py-0.2 rounded font-bold bg-[#00FFA3]/15 text-[#00FFA3] border border-[#00FFA3]/30', text: '사용 중' })
          : null;
        const expiredBadge = isExp
          ? domEl('span', { className: 'text-[8.5px] px-1 py-0.2 rounded font-bold bg-amber-950 text-amber-400 border border-amber-800/60', text: '⚠️ 만료됨' })
          : null;

        const cardBorderClass = isActive
          ? 'border-[#00FFA3]/40 bg-[#161F2E]'
          : 'border-[#2E3F58] bg-[#0E131C] hover:border-slate-500 hover:bg-[#161F2E]';

        const followerText = (typeof s.follower_count === 'number')
          ? `팔로워 ${s.follower_count.toLocaleString()}`
          : '';
        const channelName = s.channel_name || '치지직 채널';

        return domEl('div', {
          className: `flex items-center justify-between p-1.5 rounded-lg border ${cardBorderClass} transition-colors group cursor-pointer`,
          on: { click: () => handleSessionCardClick(s.index, isExp, isActive) }
        },
          domEl('div', { className: 'flex items-center gap-2 min-w-0 pr-1 flex-1' },
            avatarEl,
            domEl('div', { className: 'min-w-0 flex-1' },
              domEl('div', { className: 'flex items-center gap-1' },
                domEl('span', { className: 'text-[14px] font-bold text-slate-100 truncate', text: channelName }),
                activeBadge,
                expiredBadge
              ),
              domEl('div', { className: 'flex items-center gap-1.5 text-[10px] text-slate-400 min-w-0' },
                followerText ? domEl('span', { className: 'text-[#00FFA3] font-semibold tabular-nums shrink-0', text: followerText }) : null,
                (followerText && s.channel_id) ? domEl('span', { className: 'text-slate-600 shrink-0', text: '·' }) : null,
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
              className: 'w-6 h-6 rounded-md bg-[#161F2E] hover:bg-[#202C3F] border border-[#26374D] hover:border-[#00FFA3]/50 flex items-center justify-center text-slate-300 hover:text-[#00FFA3] transition-colors cursor-pointer',
              title: '방송 바로가기 (브라우저)',
              on: { click: () => openExternalUrl(`https://chzzk.naver.com/live/${encodeURIComponent(s.channel_id)}`, channelName) }
            }, domEl('span', { className: 'text-xs leading-none', text: '🌐' })) : null,
            domEl('button', {
              type: 'button',
              className: 'w-6 h-6 rounded-md bg-[#161F2E] hover:bg-rose-950/60 border border-[#26374D] hover:border-rose-500/50 flex items-center justify-center text-slate-400 hover:text-rose-400 transition-colors cursor-pointer',
              title: '계정 연동 해제',
              on: { click: () => removeAccountSession(s.index) }
            }, domEl('span', { className: 'text-xs leading-none', text: '🗑️' }))
          )
        );
      }));
    }


    async function renderChannelPopoverList(silent = false) {
      const listContainer = document.getElementById('channel-list-items');
      if (!listContainer) return;

      // SWR: 캐시가 존재하면 로딩 문구 없이 즉시 이전 데이터 렌더링 (깜빡임 원천 차단)
      if (!silent) {
        if (cachedSessions && cachedSessions.length > 0) {
          renderSessionItems(cachedSessions);
        } else {
          listContainer.innerHTML = '<div class="p-2 text-center text-[10px] text-slate-400">계정 목록 불러오는 중...</div>';
        }
      }

      if (channelSessionsFetchInFlight) return;
      channelSessionsFetchInFlight = true;
      try {
        const res = await apiFetch('/sessions');
        if (!res.ok) throw new Error('세션 목록 조회 실패');
        const data = await res.json();
        cachedSessions = data.sessions || [];
        renderSessionItems(cachedSessions);
      } catch (e) {
        if (!silent && !cachedSessions) {
          listContainer.innerHTML = '<div class="p-2 text-center text-[10px] text-rose-400">계정 목록 불러오기 실패</div>';
        }
      } finally {
        channelSessionsFetchInFlight = false;
      }
    }


    function clearAccountCaches() {
      broadcastRevision = null;
      broadcastLoadSequence++;
      broadcastSettingsLoaded = false;
      savedBroadcastBaseline = null;
      if (typeof myPageRequestSeq !== 'undefined') myPageRequestSeq++;
      if (typeof cachedMyPageData !== 'undefined') cachedMyPageData = null;
      if (typeof myPageLoading !== 'undefined') myPageLoading = false;
      Object.keys(dropsCampaignDetailsCache).forEach(k => delete dropsCampaignDetailsCache[k]);
      activeChannelDrops = [];
      livePopularCategories = [];
      livePopularCategoriesLastFetch = 0;
      if (typeof categoryPosterCache !== 'undefined' && categoryPosterCache) {
        Object.keys(categoryPosterCache).forEach(k => delete categoryPosterCache[k]);
      }
      if (typeof categoryStatsCache !== 'undefined' && categoryStatsCache) {
        categoryStatsCache.clear();
      }
      if (typeof revenueCache !== 'undefined' && revenueCache) {
        Object.keys(revenueCache).forEach(k => delete revenueCache[k]);
      }
      if (typeof cachedNewsFeeds !== 'undefined') cachedNewsFeeds = [];
      if (typeof locallySettledMissions !== 'undefined' && locallySettledMissions) {
        Object.keys(locallySettledMissions).forEach(k => delete locallySettledMissions[k]);
      }
    }

    async function refreshActiveSession() {
      clearAccountCaches();
      cachedSessions = null;
      serverConfig = {};
      userChannelId = "";
      currentChannelName = "";
      currentChannelAvatarUrl = "";
      const channelId = await updateConnectionStatus();
      if (channelId) await loadCurrentSettings(true);
      const myPageModal = document.getElementById('modal-mypage');
      if (myPageModal && !myPageModal.classList.contains('hidden')) {
        if (channelId) {
          renderMyPageLoading();
          refreshMyPageModal(false);
        } else {
          closeMyPageModal();
        }
      }
      return channelId;
    }

    async function handleSessionCardClick(index, isExpired, isActive) {
      if (isActive && !isExpired) {
        toggleChannelMenu();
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
          body: JSON.stringify({ index })
        });
        if (res.ok) {
          showToast('계정 전환 완료', 'success', '선택한 계정으로 전환되었습니다.');
          toggleChannelMenu();
          await refreshActiveSession();
        } else {
          showToast('계정 전환 실패', 'error', '세션을 전환할 수 없습니다.');
        }
      } catch (e) {
        showToast('오류', 'error', e.message);
      }
    }


    async function removeAccountSession(index) {
      if (index === 0) return handleLogout();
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
          body: JSON.stringify({ index })
        });
        if (res.ok) {
          clearAccountCaches();
          cachedSessions = null; // 캐시 무효화
          showToast('계정 연동 해제', 'info', '계정이 삭제되었습니다.');
          await updateConnectionStatus();
          await loadCurrentSettings(true);
          renderChannelPopoverList();
        } else {
          showToast('삭제 실패', 'error', '계정 삭제에 실패했습니다.');
        }
      } catch (e) {
        showToast('오류', 'error', e.message);
      }
    }


    let cachedMyPageData = null;
    let myPageLoading = false;
    let myPageRequestSeq = 0;

    function getMyPageGradeMeta(grade) {
      switch (String(grade || '').trim().toUpperCase()) {
        case 'PRO':
          return { label: '⚡ 프로', cls: 'pro' };
        case 'CHALLENGER':
          return { label: '💎 챌린저', cls: 'challenger' };
        case 'PARTNER':
          return { label: '👑 파트너', cls: 'partner' };
        default:
          return { label: '🌱 루키', cls: 'rookie' };
      }
    }

    function openMyPageModal() {
      if (typeof checkLoginGuard === 'function' && !checkLoginGuard('내 채널 마이페이지')) return;
      const modal = document.getElementById('modal-mypage');
      if (!modal) return;
      modal.classList.remove('hidden');
      if (cachedMyPageData) {
        renderMyPageModal(cachedMyPageData);
      } else {
        renderMyPageLoading();
      }
      refreshMyPageModal(false);
    }

    function closeMyPageModal() {
      document.getElementById('modal-mypage')?.classList.add('hidden');
    }

    function renderMyPageLoading() {
      const body = document.getElementById('mypage-modal-body');
      if (!body) return;
      body.replaceChildren(
        domEl('div', { className: 'py-8 text-center text-slate-400 text-xs' }, '마이페이지 정보를 불러오는 중...')
      );
    }

    async function refreshMyPageModal(showFeedback = true) {
      if (myPageLoading) return;
      myPageLoading = true;
      const reqSeq = ++myPageRequestSeq;
      try {
        const res = await chzzkApi.getMyPage();
        if (!res.ok) throw new Error('마이페이지 정보를 가져오지 못했습니다.');
        const data = await res.json();
        if (reqSeq !== myPageRequestSeq) return;
        cachedMyPageData = data;
        renderMyPageModal(data);
        if (showFeedback && typeof showToast === 'function') {
          showToast('마이페이지 갱신', 'info', '최신 채널 등급 및 통계를 불러왔습니다.');
        }
      } catch (err) {
        if (reqSeq !== myPageRequestSeq) return;
        if (!cachedMyPageData) {
          const body = document.getElementById('mypage-modal-body');
          if (body) {
            body.replaceChildren(
              domEl('div', { className: 'flex items-center justify-between pb-2 border-b border-[#1E2738]' },
                domEl('span', { className: 'font-bold text-slate-100', text: '내 채널 마이페이지' }),
                domEl('button', { type: 'button', className: 'mypage-btn px-2 py-1 rounded text-[11px] cursor-pointer', text: '닫기 ✕', on: { click: closeMyPageModal } })
              ),
              domEl('div', { className: 'py-6 text-center text-rose-300 text-xs', text: err.message || '조회에 실패했습니다.' })
            );
          }
        }
      } finally {
        if (reqSeq === myPageRequestSeq) {
          myPageLoading = false;
        }
      }
    }

    function buildMyPageProgressRow(label, cur, target, unit) {
      const pct = Math.min(100, Math.max(0, (Number(cur || 0) / target) * 100));
      return domEl('div', { className: 'space-y-1' },
        domEl('div', { className: 'flex items-center justify-between text-[11px]' },
          domEl('span', { className: 'text-slate-400', text: label }),
          domEl('strong', { className: 'text-slate-100 tabular-nums', text: `${Number(cur || 0).toLocaleString('ko-KR')} / ${target.toLocaleString('ko-KR')}${unit}` })
        ),
        domEl('div', { className: 'mypage-prog-track' },
          domEl('div', { className: 'mypage-prog-fill', style: { width: `${pct.toFixed(1)}%` } })
        )
      );
    }

    function renderMyPageModal(data) {
      const body = document.getElementById('mypage-modal-body');
      if (!body || !data) return;

      const grade = String(data.grade || 'ROOKIE').trim().toUpperCase();
      const gradeMeta = getMyPageGradeMeta(grade);
      const chName = (document.getElementById('header-channel-text')?.textContent || '').trim() || '내 채널';
      const safeAvatarUrl = safeHttpUrl(document.getElementById('header-avatar-img')?.getAttribute('src') || '');
      const subTxt = data.joinedDate ? `스튜디오 가입 ${data.joinedDate}` : '치지직 스튜디오 연동됨';

      const sum = data.summary || {};
      const subs = Number(sum.subscriberCount || 0);
      const followers = Number(sum.followerCount || 0);
      const hours = Math.floor(Number(sum.totalLiveDurationSeconds || 0) / 3600);

      const headerAvatar = (safeAvatarUrl && !document.getElementById('header-avatar-img')?.classList.contains('hidden'))
        ? domEl('img', { src: safeAvatarUrl, alt: '프로필', className: 'w-10 h-10 rounded-full object-cover border-2 border-[#00FFA3] flex-shrink-0' })
        : domEl('div', { className: 'w-10 h-10 rounded-full bg-[#161F2E] border-2 border-[#00FFA3] flex items-center justify-center text-base flex-shrink-0', text: '📺' });

      const headerEl = domEl('div', { className: 'flex items-center justify-between gap-2 pb-2 border-b border-[#1E2738]' },
        domEl('div', { className: 'flex items-center gap-2.5 min-w-0' },
          headerAvatar,
          domEl('div', { className: 'min-w-0' },
            domEl('div', { className: 'flex items-center gap-1.5 flex-wrap' },
              domEl('span', { className: 'text-sm font-extrabold text-white truncate', text: chName }),
              domEl('span', { className: `mypage-grade-badge ${gradeMeta.cls}`, text: gradeMeta.label })
            ),
            domEl('div', { className: 'text-[10.5px] text-slate-400 mt-0.5', text: subTxt })
          )
        ),
        domEl('button', {
          type: 'button',
          className: 'mypage-btn px-2 py-1 rounded-md text-[11px] font-semibold cursor-pointer flex-shrink-0',
          text: '닫기 ✕',
          on: { click: closeMyPageModal }
        })
      );

      const makeKpi = (label, val, unit) => domEl('div', { className: 'mypage-box p-2' },
        domEl('div', { className: 'text-[10px] text-slate-400', text: label }),
        domEl('div', { className: 'text-[15px] font-extrabold text-slate-100 tabular-nums mt-0.5' },
          Number(val).toLocaleString('ko-KR'),
          domEl('span', { className: 'text-[10.5px] font-semibold text-slate-400 ml-0.5', text: unit })
        )
      );

      const kpiGrid = domEl('div', { className: 'grid grid-cols-3 gap-1.5' },
        makeKpi('구독자', subs, '명'),
        makeKpi('팔로워', followers, '명'),
        makeKpi('총 방송', hours, '시간')
      );

      let gradeSection;
      if (grade === 'ROOKIE' && data.proQualification) {
        const q = data.proQualification;
        const liveHours = Math.floor(Number(q.minutesOfLiveStreamingTime || 0) / 60);
        const chipCls = ok => ok ? 'mypage-chip-ok' : 'mypage-chip-warn';
        gradeSection = domEl('div', { className: 'mypage-box p-2.5 space-y-2' },
          domEl('div', { className: 'flex items-center justify-between text-[11.5px] font-bold text-slate-100' },
            domEl('span', { text: '🎯 프로 전환 조건' }),
            domEl('span', { className: 'text-[10.5px] font-mono text-slate-400', text: q.isQualified ? '전환 가능' : '누적 기준' })
          ),
          buildMyPageProgressRow('팔로워 (150명)', q.numberOfFollowers, 150, '명'),
          buildMyPageProgressRow('총 시청자 (500명)', q.numberOfViewers, 500, '명'),
          buildMyPageProgressRow('라이브 시간 (20시간)', liveHours, 20, '시간'),
          domEl('div', { className: 'flex flex-wrap gap-1.5 pt-0.5' },
            domEl('span', { className: chipCls(q.isTwoFactorAuthenticationEnabled), text: q.isTwoFactorAuthenticationEnabled ? '✓ 2단계 인증 완료' : '• 2단계 인증 필요' }),
            domEl('span', { className: chipCls(q.isCpAvailable), text: q.isCpAvailable ? '✓ 수익 창출 가능' : '• 수익 창출 조건 확인' })
          )
        );
      } else {
        const noticeTitle = grade === 'PRO' ? '⚠️ 챌린저 전환 현황 미지원' : '⚠️ 등급 전용 현황 미지원';
        const noticeDesc = grade === 'PRO'
          ? '프로 등급 계정의 전환 API 조사가 불가능해 지원하지 않습니다. 스튜디오 마이페이지에서 확인해 주세요.'
          : `${gradeMeta.label} 등급 계정은 API 조사가 불가능해 전용 현황을 지원하지 않습니다.`;
        gradeSection = domEl('div', { className: 'mypage-box p-2.5 space-y-1.5' },
          domEl('div', { className: 'flex items-center justify-between text-[11.5px] font-bold text-slate-100' },
            domEl('span', { text: noticeTitle }),
            domEl('span', { className: 'text-[10.5px] font-mono text-slate-400', text: 'API 미확인' })
          ),
          domEl('div', { className: 'text-[11px] text-slate-400 leading-relaxed' },
            noticeDesc,
            domEl('br'),
            domEl('span', { className: 'mypage-btn-accent font-medium', text: '🙋 프로·챌린저·파트너 API 조사를 도와주실 분을 모집하고 있어요! (GitHub 제보 환영)' })
          )
        );
      }

      const history = Array.isArray(data.history) ? data.history : [];
      const historyRows = history.slice(0, 6).map(h => {
        const dateTxt = (h.createdDate || '').slice(0, 10).replace(/-/g, '.');
        return domEl('div', { className: 'flex items-center justify-between text-[11px] text-slate-400 pt-1.5 border-t border-dashed border-[#1E2738]' },
          domEl('span', {},
            domEl('strong', { className: 'text-slate-100 mr-1', text: h.gradeName || h.grade || '' }),
            h.isAvailableToEarnProfit ? '· 수익 창출 가능' : '· 수익 창출 불가능'
          ),
          domEl('span', { className: 'text-[10.5px] font-mono text-slate-400', text: dateTxt })
        );
      });
      const historyDetails = domEl('details', { className: 'mypage-box px-2.5 py-2' },
        domEl('summary', { className: 'flex items-center justify-between text-[11px] font-semibold text-slate-400 cursor-pointer select-none list-none' },
          domEl('span', { text: `등급 변경 내역 (${history.length}건)` }),
          domEl('span', { text: '펼치기 ▾' })
        ),
        domEl('div', { className: 'mt-2 space-y-1.5' },
          ...(historyRows.length > 0 ? historyRows : [domEl('div', { className: 'text-[11px] text-slate-500 pt-1', text: '변경 내역이 없습니다.' })])
        )
      );

      const revenueSection = domEl('div', { id: 'mypage-revenue-section', className: 'hidden mypage-box p-2.5 space-y-2' },
        domEl('div', { className: 'flex items-center justify-between gap-1.5' },
          domEl('div', { className: 'flex items-center gap-1 flex-1 justify-between mypage-rev-row px-1.5 py-1 rounded-lg border' },
            domEl('button', {
              type: 'button',
              className: 'mypage-btn px-1.5 py-0.5 rounded text-[10.5px] font-bold cursor-pointer',
              'aria-label': '이전 달',
              text: '◀',
              on: { click: () => typeof changeRevenueMonth === 'function' && changeRevenueMonth(-1) }
            }),
            domEl('div', { className: 'text-[10.5px] font-bold flex items-center gap-1' },
              domEl('span', { id: 'revenue-month-display', text: '' }),
              domEl('span', { id: 'revenue-loading-spinner', className: 'animate-spin inline-block text-[#00FFA3]', style: { display: 'none' }, text: '⏳' })
            ),
            domEl('button', {
              type: 'button',
              className: 'mypage-btn px-1.5 py-0.5 rounded text-[10.5px] font-bold cursor-pointer',
              'aria-label': '다음 달',
              text: '▶',
              on: { click: () => typeof changeRevenueMonth === 'function' && changeRevenueMonth(1) }
            })
          ),
          domEl('button', {
            type: 'button',
            id: 'btn-toggle-rev-all',
            className: 'mypage-btn px-2 py-1 rounded-lg text-[10.5px] font-bold flex items-center gap-1 flex-shrink-0 cursor-pointer',
            title: '전체 금액 표시/숨김',
            on: { click: () => typeof toggleAllRevenuePrivacy === 'function' && toggleAllRevenuePrivacy() }
          },
            domEl('span', { id: 'label-toggle-rev-all', text: '전체 표시' })
          )
        ),
        domEl('div', { className: 'space-y-1.5' },
          domEl('button', {
            type: 'button',
            className: 'w-full px-2.5 py-2 rounded-lg border mypage-rev-row flex items-center justify-between text-left cursor-pointer transition-colors',
            title: '클릭해 총 후원액 표시/숨김',
            on: { click: () => typeof toggleRevenueFieldPrivacy === 'function' && toggleRevenueFieldPrivacy('total') }
          },
            domEl('span', { className: 'text-[11px] text-slate-400 font-medium', text: '총 후원액' }),
            domEl('span', { id: 'revenue-total-amount', className: 'text-xs font-bold text-amber-300 font-mono filter blur-[5px] select-none transition-all', text: '₩ ••••••' })
          ),
          domEl('button', {
            type: 'button',
            className: 'w-full px-2.5 py-2 rounded-lg border mypage-rev-row flex items-center justify-between text-left cursor-pointer transition-colors',
            title: '클릭해 정산 예정액 표시/숨김',
            on: { click: () => typeof toggleRevenueFieldPrivacy === 'function' && toggleRevenueFieldPrivacy('settlement') }
          },
            domEl('span', { className: 'text-[11px] text-slate-400 font-medium', text: '정산 예정액' }),
            domEl('span', { id: 'revenue-settlement-amount', className: 'text-xs font-bold text-[#00FFA3] font-mono filter blur-[5px] select-none transition-all', text: '₩ ••••••' })
          ),
          domEl('button', {
            type: 'button',
            className: 'w-full px-2.5 py-2 rounded-lg border mypage-rev-row flex items-center justify-between text-left cursor-pointer transition-colors',
            title: '클릭해 후원 건수 표시/숨김',
            on: { click: () => typeof toggleRevenueFieldPrivacy === 'function' && toggleRevenueFieldPrivacy('count') }
          },
            domEl('span', { className: 'text-[11px] text-slate-400 font-medium', text: '후원 건수' }),
            domEl('span', { id: 'revenue-donation-count', className: 'text-xs font-bold font-mono filter blur-[5px] select-none transition-all', text: '0건' })
          ),
          domEl('div', { className: 'px-2.5 py-2 rounded-lg border mypage-rev-row flex items-center justify-between text-[10.5px]' },
            domEl('div', { className: 'flex items-center gap-1.5' },
              domEl('span', { className: 'text-slate-400', text: '정산 상태' }),
              domEl('span', { id: 'revenue-settlement-status', className: 'px-1.5 py-0.5 rounded text-[9.5px] font-bold bg-[#161F2E] text-slate-300', text: '미정산' })
            ),
            domEl('span', { id: 'revenue-paid-date', className: 'font-mono text-slate-400 text-[10px]', text: '-' })
          )
        )
      );

      const studioUrl = data.studioMyPageUrl || (data.channelId ? `https://studio.chzzk.naver.com/${data.channelId}/my` : 'https://studio.chzzk.naver.com');
      const footerEl = domEl('div', { className: 'flex items-center justify-between gap-2 pt-0.5' },
        domEl('button', {
          type: 'button',
          className: 'mypage-btn px-2.5 py-1.5 rounded-md text-[11px] font-semibold cursor-pointer',
          text: '↻ 새로고침',
          on: { click: () => refreshMyPageModal(true) }
        }),
        domEl('div', { className: 'flex items-center gap-1.5' },
          domEl('button', {
            type: 'button',
            id: 'btn-mypage-revenue-toggle',
            className: 'mypage-btn px-2.5 py-1.5 rounded-md text-[11px] font-semibold cursor-pointer',
            text: '수익 요약',
            on: { click: () => toggleMyPageRevenueSection() }
          }),
          domEl('button', {
            type: 'button',
            className: 'mypage-btn mypage-btn-accent px-2.5 py-1.5 rounded-md text-[11px] font-semibold cursor-pointer',
            text: '스튜디오 마이페이지 ↗',
            on: { click: () => openExternalUrl(studioUrl, '스튜디오 마이페이지') }
          })
        )
      );

      body.replaceChildren(headerEl, kpiGrid, gradeSection, historyDetails, revenueSection, footerEl);
    }

    function toggleMyPageRevenueSection() {
      const section = document.getElementById('mypage-revenue-section');
      const btn = document.getElementById('btn-mypage-revenue-toggle');
      if (!section) return;
      const opening = section.classList.contains('hidden');
      section.classList.toggle('hidden', !opening);
      if (btn) btn.classList.toggle('mypage-btn-accent', opening);
      if (opening) {
        if (typeof openRevenueNoticeModal === 'function') openRevenueNoticeModal();
        if (typeof updateRevenueDisplayDate === 'function') updateRevenueDisplayDate();
        if (typeof fetchRevenueSummary === 'function') fetchRevenueSummary();
      }
    }


    function updatePanelScrollLock() {
      const hasOpenPanel = document.querySelector('.settings-panel.open') !== null;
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


    // checkLoginGuard: 비로그인 상태에서 방송 제어 및 웹뷰 창 실행 요청을 UI 단에서 사전 차단
    // 로그아웃 상태에서는 안내 토스트만 표시하고 백엔드 웹뷰 실행 요청 자체를 전송하지 않습니다.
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
          requestAnimationFrame(() => {
            const active = document.querySelector('#settings-liquid-nav .settings-nav-btn.active');
            if (typeof moveLiquidPill === 'function' && active) moveLiquidPill('settings-liquid-nav', active, false);
          });
        }
      });
    }

    // ===== 설정창 내비게이션 탭 전환 (일반 / UI / 단축키 / 앱 정보) =====

    function switchSettingsTab(tabName) {
      const tabs = ['general', 'ui', 'shortcuts', 'info'];
      const normalized = tabs.includes(tabName) ? tabName : 'general';
      tabs.forEach(t => {
        const btn = document.getElementById(`tab-btn-${t}`);
        const content = document.getElementById(`tab-content-${t}`);
        if (t === normalized) {
          if (btn) btn.classList.add('active');
          if (content) content.classList.remove('hidden');
        } else {
          if (btn) btn.classList.remove('active');
          if (content) content.classList.add('hidden');
        }
      });
      if (typeof moveLiquidPill === 'function') {
        moveLiquidPill('settings-liquid-nav', document.getElementById(`tab-btn-${normalized}`), true);
      }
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
      select.innerHTML = '<option value="">사용 안 함 (일반 방송)</option>';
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



    function applyWatchPartyLock(wp, showNotify = true) {
      activeWatchParty = wp;
      const isRs = !!(wp && wp.watchPartyType === 'RS');
      const badge = document.getElementById('watch-party-badge');
      if (badge) {
        badge.textContent = isRs ? '🎬 같이보기+' : '🎬 같이보기';
        badge.className = 'text-[9.5px] px-1.5 py-0.5 rounded font-bold text-[#00FFA3] bg-[#00FFA3]/10 border border-[#00FFA3]/30 leading-none';
      }
      const notice = document.getElementById('watch-party-notice');
      if (notice) notice.style.display = 'flex';

      // 1. 카테고리 고정 (캠페인에 지정된 카테고리가 있는 경우 고정, 없으면 기본값 talk 설정)
      const elCatSearch = document.getElementById('category-search');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      const elCatClear = document.getElementById('category-clear');
      const elCatWrapper = document.getElementById('category-wrapper');
      const lockCat = document.getElementById('lock-category');

      if (wp && wp.category && (wp.category.categoryId || wp.category.categoryValue)) {
        if (elCatId) elCatId.value = wp.category.categoryId || '';
        if (elCatType) elCatType.value = wp.category.categoryType || 'ENTERTAINMENT';
        if (elCatSearch) elCatSearch.value = wp.category.categoryValue || wp.category.categoryId || '';
        if (elCatSearch) elCatSearch.disabled = true;
        if (elCatClear) elCatClear.style.display = 'none';
        if (elCatWrapper) elCatWrapper.classList.add('locked-by-party');
        if (lockCat) lockCat.style.display = 'inline';
      } else {
        // 강제되는 카테고리가 없는 경우 기본값 talk 적용 (수정 가능)
        if (showNotify || !elCatId || !elCatId.value) {
          if (elCatId) elCatId.value = 'talk';
          if (elCatType) elCatType.value = 'ETC';
          if (elCatSearch) elCatSearch.value = 'talk';
        }
        if (elCatSearch) elCatSearch.disabled = false;
        if (elCatWrapper) elCatWrapper.classList.remove('locked-by-party');
        if (lockCat) lockCat.style.display = 'none';
        if (elCatClear) elCatClear.style.display = (elCatId && elCatId.value) ? 'block' : 'none';
      }

      // 2. 태그 영역: 같이보기 지정 태그 표시 갱신
      renderTags();

      // 3. 해외 시청 (캠페인 krOnlyViewing 규정 고정)
      const elOverseas = document.getElementById('toggle-overseas');
      if (elOverseas && wp && wp.krOnlyViewing !== undefined) {
        elOverseas.checked = !wp.krOnlyViewing;
        elOverseas.disabled = true;
      }

      // 4. 클립 생성 허용 (clipActive === false 일 때만 잠금)
      const isClipLocked = !!(wp && wp.clipActive === false);
      const elClip = document.getElementById('toggle-clip');
      if (elClip) {
        if (isClipLocked) elClip.checked = false;
        elClip.disabled = isClipLocked;
      }

      // 5. 다시보기 (allowReplayVideo === false 일 때만 '생성 안함' 고정)
      const isReplayLocked = !!(wp && wp.allowReplayVideo === false);
      document.querySelectorAll('input[name="replayPublishType"]').forEach(r => {
        if (isReplayLocked) r.checked = (r.value === 'NONE');
        r.disabled = isReplayLocked;
      });

      // 6. 연령 제한 (성인 방송 고정)
      const isAdultLocked = !!(wp && wp.adult);
      const elAdult = document.getElementById('toggle-adult');
      if (elAdult) {
        if (isAdultLocked) elAdult.checked = true;
        elAdult.disabled = isAdultLocked;
      }

      // 7. 같이보기+(RS)인 경우 채팅 후원 필수 자동 ON
      if (isRs) {
        const elChatDonation = document.getElementById('toggle-chat-donation');
        if (elChatDonation && !elChatDonation.checked) {
          elChatDonation.checked = true;
          if (typeof updateDonationDetailButtonsState === 'function') {
            updateDonationDetailButtonsState();
          }
        }
      }

      // 8. 응원 전광판 버튼 노출 및 초기화
      const btnBoard = document.getElementById('btn-open-donation-board');
      if (btnBoard) {
        btnBoard.style.display = (wp && wp.donationBoardInfo) ? 'inline-flex' : 'none';
      }
      if (wp && wp.donationBoardInfo) {
        currentDonationBoardMessage = wp.donationBoardInfo.channelDonationBoardMessage || '';
      } else {
        currentDonationBoardMessage = '';
      }

      // 안내 문구 생성
      const lockedItems = [];
      if (wp && wp.category && (wp.category.categoryId || wp.category.categoryValue)) lockedItems.push('카테고리');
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
      currentDonationBoardMessage = '';
      const badge = document.getElementById('watch-party-badge');
      const notice = document.getElementById('watch-party-notice');
      if (badge) {
        badge.textContent = '일반 방송';
        badge.className = 'text-[9.5px] px-1.5 py-0.5 rounded font-medium text-slate-400 bg-slate-800/80 border border-slate-700/50 leading-none';
      }
      if (notice) notice.style.display = 'none';
      const btnBoard = document.getElementById('btn-open-donation-board');
      if (btnBoard) btnBoard.style.display = 'none';

      // 1. 태그 렌더링 갱신 (지정 태그 표시 제거)
      renderTags();

      // 2. 카테고리 복원 및 잠금 해제
      const elCatSearch = document.getElementById('category-search');
      const elCatId = document.getElementById('category-id');
      const elCatType = document.getElementById('category-type');
      const elCatClear = document.getElementById('category-clear');
      const elCatWrapper = document.getElementById('category-wrapper');
      const lockCat = document.getElementById('lock-category');
      if (preWatchPartySnapshot) {
        if (elCatId) elCatId.value = preWatchPartySnapshot.categoryId || '';
        if (elCatType) elCatType.value = preWatchPartySnapshot.categoryType || '';
        if (elCatSearch) elCatSearch.value = preWatchPartySnapshot.categorySearch || preWatchPartySnapshot.categoryId || '';
      }
      if (elCatSearch) elCatSearch.disabled = false;
      if (elCatClear) elCatClear.style.display = (elCatId && elCatId.value) ? 'block' : 'none';
      if (elCatWrapper) elCatWrapper.classList.remove('locked-by-party');
      if (lockCat) lockCat.style.display = 'none';

      // 3~6. 세부 방송 옵션 및 다시보기 복원 및 잠금 해제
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

      // 7. 채팅 후원 복원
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

    // ===== App Initialization (UI 즉시 활성화 + 백그라운드 연결) =====

    function startApp() {
      // ── 0. 초기 미로그인 상태 설정 (연동 확인 전까지 방송 폼 잠금) ──
      setBroadcastFormLocked(true);

      // ── 1. 이벤트 리스너 즉시 등록 (UI 반응성 확보) ──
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
        let selectedCatIdx = -1;

        catSearch.addEventListener('input', (e) => {
          clearTimeout(categorySearchTimeout);
          selectedCatIdx = -1;
          const query = e.target.value.trim();
          setCategoryErrorState(false);
          const clearBtn = document.getElementById('category-clear');
          if (clearBtn) clearBtn.style.display = query ? 'block' : 'none';
          if (query.length < 1) {
            renderFavoritesDropdown();
            return;
          }
          categorySearchTimeout = setTimeout(() => searchCategories(query), 300);
        });

        catSearch.addEventListener('focus', () => {
          const dropdown = document.getElementById('category-dropdown');
          if (dropdown && dropdown.style.display && dropdown.style.display !== 'none') {
            // 웹뷰 창 재활성화 시 이미 열린 드롭다운 DOM을 다시 그려 오클릭·깜박임이 발생하지 않도록 유지
            return;
          }
          const query = catSearch.value.trim();
          selectedCatIdx = -1;
          if (query.length >= 1) {
            searchCategories(query);
          } else {
            renderFavoritesDropdown();
          }
        });

        catSearch.addEventListener('blur', () => {
          // 웹뷰 창 바깥 클릭으로 OS 포커스가 빠져나간 경우에는 목록을 닫지 않음
          if (typeof document.hasFocus === 'function' && !document.hasFocus()) {
            return;
          }
          // 마우스 클릭 이벤트가 먼저 완료될 수 있도록 지연 후 자동 확정
          setTimeout(() => {
            if (typeof document.hasFocus === 'function' && !document.hasFocus()) {
              return;
            }
            const dropdown = document.getElementById('category-dropdown');
            if (dropdown && dropdown.style.display !== 'none') {
              autoConfirmOrValidateCategory();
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
          const dropdown = document.getElementById('category-dropdown');
          if (!dropdown || dropdown.style.display === 'none') return;
          const items = dropdown.querySelectorAll('.category-item');
          if (!items.length) return;

          if (e.key === 'ArrowDown') {
            e.preventDefault();
            selectedCatIdx = (selectedCatIdx + 1) % items.length;
            items.forEach((it, idx) => it.classList.toggle('highlighted', idx === selectedCatIdx));
            items[selectedCatIdx]?.scrollIntoView({ block: 'nearest' });
          } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            selectedCatIdx = (selectedCatIdx - 1 + items.length) % items.length;
            items.forEach((it, idx) => it.classList.toggle('highlighted', idx === selectedCatIdx));
            items[selectedCatIdx]?.scrollIntoView({ block: 'nearest' });
          } else if (e.key === 'Enter') {
            e.preventDefault();
            if (selectedCatIdx >= 0 && selectedCatIdx < items.length) {
              selectCategoryItem(items[selectedCatIdx]);
            } else if (items.length > 0) {
              // 화살표로 선택하지 않았더라도 첫 번째 일치 항목 자동 선택
              selectCategoryItem(items[0]);
            }
            selectedCatIdx = -1;
          }
        });
      }

      document.addEventListener('click', (e) => {
        if (e.target?.closest?.('#modal-custom-confirm')) return;
        const catWrapper = document.getElementById('category-wrapper');
        if (catWrapper && !catWrapper.contains(e.target)) {
          const drop = document.getElementById('category-dropdown');
          if (drop && drop.style.display !== 'none') {
            autoConfirmOrValidateCategory();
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
          if (!isTagInputOpen) return;
          const inlineBox = document.getElementById('tag-inline-box');
          const btnOpen = document.getElementById('btn-open-tag');
          if (inlineBox && inlineBox.contains(e.target)) return;
          if (btnOpen && btnOpen.contains(e.target)) return;
          closeTagInput();
        });
      }

      // ── 2. 백그라운드에서 연결 시도 및 통합 설정 1회 로드 (원리 A) ──
      try {
        const updatedVer = sessionStorage.getItem('chzzk_just_updated_version');
        if (updatedVer !== null) {
          sessionStorage.removeItem('chzzk_just_updated_version');
          showToast('🎉 업데이트 완료', 'success', updatedVer ? `${updatedVer} 버전이 적용되었습니다.` : '최신 버전이 적용되었습니다.');
        }
      } catch (_) {}
      initConnection();
      if (typeof loadAllDockSettings === 'function') {
        loadAllDockSettings();
      }
      checkObsScriptStatus();
      loadBroadcastPresets();
      loadCategoryFavorites();
      checkForUpdate(false);
    }

// [startApp moved to EOF]


    // ===== OBS 자동 종료 대기 시간 설정 제어 =====

    function openUpdateModal(forceProgress = false) {
      if (!cachedUpdateInfo) return;
      const modal = document.getElementById('modal-updater');
      const promptView = document.getElementById('update-prompt-view');
      const progressView = document.getElementById('update-progress-view');
      const latestVerEl = document.getElementById('update-latest-ver');
      const currentVerEl = document.getElementById('update-current-ver');

      if (latestVerEl) latestVerEl.textContent = cachedUpdateInfo.latest_version || '';
      if (currentVerEl) currentVerEl.textContent = cachedUpdateInfo.current_version || '';

      const errorBox = document.getElementById('update-error-box');
      const errorMsg = document.getElementById('update-error-msg');
      const hasFailedError = Boolean(cachedUpdateInfo.last_error);
      if (errorBox && errorMsg) {
        if (hasFailedError) {
          errorBox.classList.remove('hidden');
          errorMsg.innerHTML = `⚠️ <b>이전 업데이트 시도가 실패했습니다:</b> ${escapeHtml(cachedUpdateInfo.last_error)}`;
        } else {
          errorBox.classList.add('hidden');
          errorMsg.textContent = '';
        }
      }

      const installBtnLabel = document.getElementById('btn-start-update-label');
      if (installBtnLabel) {
        if (cachedUpdateInfo.already_downloaded) {
          installBtnLabel.textContent = '즉시 설치 (다운로드 완료됨)';
        } else if (hasFailedError) {
          installBtnLabel.textContent = '다시 시도';
        } else {
          installBtnLabel.textContent = '업데이트 설치';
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


    async function handleLogout() {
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
        const res = await apiFetch('/logout', { method: 'POST' });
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
        } else {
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

          // [이벤트 기반] 단일 대기
          const waitRes = await apiFetch('/login-wait');
          const waitData = await waitRes.json();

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

    window.addEventListener('focus', () => trySelfHeal('focus'));

    // OBS 브라우저 독은 focus 이벤트가 발생하지 않을 수 있으므로 visibilitychange도 감시
    document.addEventListener('visibilitychange', () => {
      if (!document.hidden) trySelfHeal('visibility');
    });


    // ===== Main Settings Operations =====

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
        let loaded = false;

        // 독립 API 4종 병렬 조회 (초기 로딩 지연 최소화)
        const revisionBeforeLoad = broadcastRevision;
        const [wpSettled, , broadcastSettled, chatSettled] = await Promise.all([
          fetchAndRenderWatchParties().catch(() => ({ ok: false })),
          fetchChannelDropsCampaigns(userChannelId).catch(() => null),
          chzzkApi.getBroadcast().catch(() => null),
          chzzkApi.getChatRule().catch(() => null)
        ]);
        const watchPartiesFetchOk = !!(wpSettled && wpSettled.ok);

        // 1. 방송 정보 및 다시보기/연령제한/클립 설정 (BFF)
        try {
          const res = broadcastSettled;
          if (res && res.ok) {
            const data = await res.json();
            const content = data.content || data;
            if (content && userChannelId === channelAtLoad && loadSequence === broadcastLoadSequence && broadcastRevision === revisionBeforeLoad) {
              broadcastRevision = res.headers?.get('X-ChzzkDock-Revision') || broadcastRevision;
              currentLiveSetting.rawContent = content;
              applyBroadcastFieldsToForm(content, { respectFocus: false });
              setCategoryErrorState(false);

              // 같이보기 상태 확인 및 UI 반영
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
              const catValue = catId ? (cat.categoryValue || catId) : '';
              const serverDropsActive = Boolean(content.dropsCampaignNo);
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
                  const revisionBeforeDrops = broadcastRevision;
                  const details = await fetchDropsCampaignDetails(targetDropsNo);
                  const currentCategory = document.getElementById('category-id')?.value || '';
                  if (userChannelId === channelAtLoad && loadSequence === broadcastLoadSequence && broadcastRevision === revisionBeforeDrops && currentCategory === catId) {
                    if (details && !details.isTerminated) {
                      currentDropsCampaignNo = targetDropsNo;
                      isDropsSupported = true;
                      isDropsActive = serverDropsActive;
                      savedBroadcastBaseline.dropsCampaignNo = serverDropsActive ? targetDropsNo : null;
                    } else {
                      currentDropsCampaignNo = null;
                      isDropsSupported = false;
                      isDropsActive = false;
                      savedBroadcastBaseline.dropsCampaignNo = null;
                    }
                  }
                } else {
                  currentDropsCampaignNo = null;
                  isDropsSupported = false;
                  isDropsActive = false;
                  savedBroadcastBaseline.dropsCampaignNo = null;
                }
              }
              updateDropsBadgeUI();
              checkBroadcastStateDirty();

              loaded = true;
            }
          }
        } catch (e) {}

      // 2. 채팅 설정 (BFF)
      try {
        const chatRes = chatSettled;
        if (chatRes && chatRes.ok && userChannelId === channelAtLoad && loadSequence === broadcastLoadSequence) {
          const chatData = await chatRes.json();
          const chatContent = chatData.content || chatData;
          if (chatContent) {
            if (chatContent.chatAvailableGroup) {
              setSelectedChatGroup(chatContent.chatAvailableGroup);
            }
            if (chatContent.minFollowerMinute !== undefined) {
              document.getElementById('min-follower-minute').value = chatContent.minFollowerMinute;
            }
            if (chatContent.allowSubscriberInFollowerMode !== undefined) {
              document.getElementById('toggle-sub-exception').checked = chatContent.allowSubscriberInFollowerMode;
            }
            loaded = true;
          }
        }
      } catch (e) {}

      if (loaded) {
        if (!silent) showToast('현재 방송 설정을 불러왔습니다', 'success');
        // 설정 로드 성공 시 헤더 상태도 '연동됨(초록불)'으로 확정
        setAuthConnectedUI();
        if (typeof window.restoreDockUI === 'function') window.restoreDockUI();
        if (typeof refreshPartyStatus === 'function') {
          refreshPartyStatus(false);
        }
      } else {
        if (!silent) showToast('설정 불러오기 실패', 'error', '네이버 로그인 쿠키 상태를 확인해 주세요.');
      }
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

      if (btn.disabled) return;
      btn.disabled = true;
      saveText.textContent = '적용 중...';
      spinner.style.display = 'inline-block';

      let liveSuccess = false;
      const submissionStart = captureCurrentBroadcastState();
      const submittedTags = [...(currentTags || [])];
      const channelAtSave = userChannelId;
      pendingBroadcastSave = { id: '', state: submissionStart };

      try {
        // 1. 방송 정보 & 세부 설정 저장 (PUT /live-setting/normal)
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
          if (await autoConfirmOrValidateCategory() === false) { emphasizeCategoryError(); return; }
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
          if (freshList) {
            targetWpNo = document.getElementById('select-watch-party')?.value || '';
            isWp = !!targetWpNo;
            if (!isWp || targetWpNo !== submissionStart.watchPartyNo) {
              saveText.textContent = '적용';
              return;
            }
            activeWatchParty = freshList.find(p => String(p.watchPartyNo) === String(targetWpNo)) || activeWatchParty;
          }
          if (activeWatchParty && activeWatchParty.selectable === false) {
            validateAndFallbackWatchParty(availableWatchParties, true);
            saveText.textContent = '적용';
            return;
          }
        }

        // 같이보기+(RS) 선택 시 필수인 채팅 후원 자동 ON 동기화
        if (isWp && activeWatchParty && activeWatchParty.watchPartyType === 'RS') {
          const elChat = document.getElementById('toggle-chat-donation');
          if (elChat && !elChat.checked) {
            elChat.checked = true;
          }
        }

        // 1. 후원 3종 설정 선행 저장 (같이보기+ RS 방송의 채팅 후원 필수 요구조건 충족을 위해 선행)
        const chatActive = document.getElementById('toggle-chat-donation')?.checked ?? false;
        const videoActive = document.getElementById('toggle-video-donation')?.checked ?? false;
        const missionActive = document.getElementById('toggle-mission-donation')?.checked ?? false;

        if (chatActive !== currentDonationState.chatDonationActive) {
          await updateDonationSetting('CHAT', true);
        }
        if (videoActive !== currentDonationState.videoDonationActive) {
          await updateDonationSetting('VIDEO', true);
        }
        if (missionActive !== currentDonationState.missionDonationActive) {
          await updateDonationSetting('MISSION', true);
        }

        // 캠페인별 규칙 적용 (카테고리/클립/다시보기/성인/해외시청/응원전광판)
        const isWpAdult = !!(isWp && activeWatchParty && activeWatchParty.adult);
        const isWpClipFalse = !!(isWp && activeWatchParty && activeWatchParty.clipActive === false);
        const isWpReplayFalse = !!(isWp && activeWatchParty && activeWatchParty.allowReplayVideo === false);

        if (isWp && activeWatchParty && activeWatchParty.category && (activeWatchParty.category.categoryId || activeWatchParty.category.categoryValue)) {
          catId = activeWatchParty.category.categoryId || catId;
          catType = activeWatchParty.category.categoryType || catType;
        }

        const base = currentLiveSetting.rawContent || {};
        const payloadLive = {
          defaultLiveTitle: title,
          categoryType: catId ? catType : null,
          liveCategory: catId ? catId : null,
          tags: submittedTags,
          adult: isWpAdult ? true : targetAdult,
          clipActive: isWpClipFalse ? false : targetClip,
          replayPublishType: isWpReplayFalse ? 'NONE' : targetReplay,
          paidPromotion: targetPaid,
          krOnlyViewing: isWp ? !!activeWatchParty.krOnlyViewing : targetKrOnly,
          cvExposure: base.cvExposure !== undefined ? base.cvExposure : true,
          timeMachineActive: isWpClipFalse ? false : (base.timeMachineActive !== undefined ? base.timeMachineActive : true),
          aiCaptionActive: !!base.aiCaptionActive,
          streamerShopCatalogTagActive: !!base.streamerShopCatalogTagActive,
          defaultThumbnailImageUrl: submissionStart.thumbnail || null,
          dropsCampaignNo: targetDropsCampaignNo,
          paidProductId: base.paidProductId || null,
          broadcastLanguage: base.broadcastLanguage || null,
          watchPartyNo: isWp ? Number(targetWpNo) : null,
          channelDonationBoardMessage: (isWp && activeWatchParty && activeWatchParty.donationBoardInfo) ? submissionStart.boardMessage : void 0
        };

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
        if (userChannelId !== channelAtSave) return;
        pendingBroadcastSave = { id: requestId, state: submittedState };
        const resLive = await chzzkApi.saveBroadcast(payloadLive, requestId, sentRevision, channelAtSave);
        if (userChannelId !== channelAtSave) return;

        if (resLive.ok) {
          if (broadcastRevision === sentRevision) {
            broadcastRevision = resLive.headers?.get('X-ChzzkDock-Revision') || broadcastRevision;
          }
          let responseContent = {};
          try {
            const response = await resLive.json();
            responseContent = response.content || {};
          } catch (e) {}
          const savedContent = {
            ...payloadLive,
            category: catId ? { categoryType: catType, categoryId: catId, categoryValue: catSearchVal || catId } : null,
            ...responseContent
          };
          if (resLive.headers?.get('X-ChzzkDock-Fallback') === 'drops_disabled') {
            savedContent.dropsCampaignNo = null;
          }
          if (!pendingBroadcastSave?.seenEvent) syncBroadcastFromDock(savedContent, submittedState);
          liveSuccess = true;
        } else {
          let errorMsg = '치지직 서버 권한을 확인하세요.';
          try {
            const errData = await resLive.json();
            if (errData && errData.message) {
              errorMsg = errData.message;
            }
          } catch (e) {}
          if (resLive.status === 409) {
            const revisionBeforeRefresh = broadcastRevision;
            try {
              const latest = await chzzkApi.getBroadcast();
              if (latest.ok) {
                const data = await latest.json();
                if (broadcastRevision === revisionBeforeRefresh) {
                  broadcastRevision = latest.headers?.get('X-ChzzkDock-Revision') || broadcastRevision;
                  syncBroadcastFromDock(data.content || data);
                }
              }
            } catch (e) {}
          }
          showToast('방송 정보 저장 실패', 'error', errorMsg);
          if (isWp) {
            const freshAfterErr = await reloadWatchPartiesOnly(true);
            if (freshAfterErr) {
              validateAndFallbackWatchParty(freshAfterErr, true);
            }
          }
        }
      } catch (err) {
        showToast('방송 정보 저장 오류', 'error', err.message);
      }

        // 2. 저장 성공 시 Chzzk 재조회로 폼이 덮어써지지 않도록 로컬 기준 상태만 즉시 확정
        if (liveSuccess) {
          saveText.textContent = '✅ 적용 완료!';
          showToast('🎉 방송 설정 적용 완료!', 'success');
          setTimeout(() => { checkBroadcastStateDirty(); }, 1500);
        } else {
          saveText.textContent = '적용';
        }
      } finally {
        pendingBroadcastSave = null;
        btn.disabled = false;
        spinner.style.display = 'none';
        if (!liveSuccess) checkBroadcastStateDirty();
      }
    }

    function syncAppSettingsFromDock(data) {
      if (!data || typeof data !== 'object') return;
      if (typeof data.show_viewer_count === 'boolean') {
        showViewerCountState = data.show_viewer_count;
        const toggle = document.getElementById('toggle-show-viewer-count');
        if (toggle) toggle.checked = showViewerCountState;
        if (typeof updateLiveStatusUI === 'function') {
          updateLiveStatusUI(isCurrentlyLive, currentViewerCount);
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
        const catValue = catId ? (cat.categoryValue || catId) : '';
        document.getElementById('category-id').value = catId;
        document.getElementById('category-type').value = catType;
        elCatSearch.value = catValue;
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
      if (typeof content._dockRequestId === 'string' && content._dockRequestId.startsWith(`${broadcastClientId}-`)) {
        if (pendingBroadcastSave && content._dockRequestId === pendingBroadcastSave.id && !pendingBroadcastSave.seenEvent) {
          pendingBroadcastSave.seenEvent = true;
          if (content._dockRevision) broadcastRevision = content._dockRevision;
          const { _dockRequestId, ...savedContent } = content;
          const sent = pendingBroadcastSave.state;
          if (savedContent.category === undefined && (savedContent.liveCategory || '') === sent.categoryId) {
            savedContent.category = sent.categoryId ? { categoryId: sent.categoryId, categoryType: sent.categoryType, categoryValue: sent.categoryValue } : null;
          }
          syncBroadcastFromDock(savedContent, pendingBroadcastSave.state);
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
        if (current[field] === previous[field] && (!pendingBroadcastSave || current[field] === pendingBroadcastSave.state[field])) applicable[key] = content[key];
      }
      if (content.category !== undefined || content.liveCategory !== undefined) {
        const cat = content.category || {};
        const id = cat.categoryId || content.liveCategory || '';
        const oldCategoryId = baseline.categoryId;
        const oldCategoryValue = baseline.categoryValue;
        baseline.categoryId = id;
        baseline.categoryType = id ? (cat.categoryType || content.categoryType || 'ETC') : '';
        baseline.categoryValue = id ? (cat.categoryValue || (id === current.categoryId ? current.categoryValue : id === oldCategoryId ? oldCategoryValue : id)) : '';
        if (current.categoryId === previous.categoryId && current.categoryValue === previous.categoryValue && current.categoryType === previous.categoryType &&
            current.dropsCampaignNo === previous.dropsCampaignNo &&
            (!pendingBroadcastSave || (current.categoryId === pendingBroadcastSave.state.categoryId && current.categoryValue === pendingBroadcastSave.state.categoryValue && current.categoryType === pendingBroadcastSave.state.categoryType))) {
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
      '마크': 'Minecraft',
      'minecraft': 'Minecraft',
      '마인크래프트': 'Minecraft',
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
      '스팀': '스팀'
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

    


    async function fetchCategoriesApi(keyword) {
      if (!keyword || !keyword.trim()) return [];
      try {
        const res = await chzzkApi.searchCategories(keyword.trim(), 50);
        if (res.ok) {
          const results = await res.json();
          return Array.isArray(results) ? results : (results?.content?.results || []);
        }
      } catch (err) {
        console.error('fetchCategoriesApi 에러', err);
      }
      return [];
    }


    let categorySearchSeq = 0;
    async function searchCategories(query) {
      const seq = ++categorySearchSeq;
      if (!query || !query.trim()) {
        const dropdown = document.getElementById('category-dropdown');
        if (dropdown) dropdown.style.display = 'none';
        return;
      }

      const qTrim = query.trim();
      const qLower = qTrim.toLowerCase();
      const mappedAlias = CATEGORY_ALIAS_MAP[qLower];

      try {
        if (activeChannelDrops.length === 0 && userChannelId) {
          fetchChannelDropsCampaigns(userChannelId).catch(() => {});
        }
        // 별칭 매핑이 있는 경우, 별칭 검색과 원본 검색을 병렬로 동시 요청
        const reqs = [fetchCategoriesApi(qTrim)];
        if (mappedAlias && mappedAlias.toLowerCase() !== qLower) {
          reqs.push(fetchCategoriesApi(mappedAlias));
        }

        const responses = await Promise.all(reqs);
        if (seq !== categorySearchSeq) return;
        let mergedList = [];
        const seenIds = new Set();

        // 매핑된 별칭 결과가 있으면 최우선 배치
        if (responses.length > 1) {
          for (const item of responses[1]) {
            if (item && item.categoryId && !seenIds.has(item.categoryId)) {
              seenIds.add(item.categoryId);
              mergedList.push(item);
            }
          }
        }

        // 원본 검색어 결과 추가
        for (const item of responses[0]) {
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

        // 정확도(Relevance) 기반 우선순위 정렬
        // 1. 공백 제거 후 완전 일치 (예: '리그오브레전드' == '리그 오브 레전드')
        // 2. 카테고리명이 검색어나 별칭과 정확히 일치하는 경우
        // 3. 카테고리명이 검색어나 별칭으로 시작하는 경우
        const cleanStr = s => (s || '').replace(/\s+/g, '').toLowerCase();
        const targetClean = cleanStr(mappedAlias || qTrim);

        mergedList.sort((a, b) => {
          const aId = a.categoryId || '';
          const bId = b.categoryId || '';
          const aFav = isCategoryFavorite(aId) ? 1 : 0;
          const bFav = isCategoryFavorite(bId) ? 1 : 0;
          if (aFav !== bFav) return bFav - aFav; // 즐겨찾기 등록 항목 최우선

          const aVal = (a.categoryValue || a.categoryId || '').toLowerCase();
          const bVal = (b.categoryValue || b.categoryId || '').toLowerCase();
          const target = (mappedAlias || qTrim).toLowerCase();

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
        const currentInput = document.getElementById('category-search')?.value?.trim() || '';
        if (!dropdown || seq !== categorySearchSeq || !currentInput) return;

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
          const catVal = cat.categoryValue || catId;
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

      // 1. 치지직 채널 공식 실시간 활성 드롭스 캠페인 매칭 최우선
      const matchedDrop = findActiveDropsCampaign(id, value);
      const targetDropNo = (matchedDrop && matchedDrop.campaignNo) ? matchedDrop.campaignNo : dropsCampaignNo;

      if (targetDropNo) {
        currentDropsCampaignNo = targetDropNo;
        isDropsSupported = true;
        isDropsActive = true;
        fetchDropsCampaignDetails(targetDropNo);
      } else {
        currentDropsCampaignNo = null;
        isDropsSupported = false;
        isDropsActive = false;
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


    async function autoConfirmOrValidateCategory() {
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
        const results = await fetchCategoriesApi(val);
        if (elSearch.value.trim() !== val || (elId?.value || '') !== initialId) return false;
        if (results && results.length > 0) {
          const match = results.find(item => (item.categoryValue && item.categoryValue.toLowerCase() === val.toLowerCase()) || item.categoryId === val) || results[0];
          const dropsCampaignNo = extractDropsCampaignNo(match);
          selectCategory(match.categoryType || 'GAME', match.categoryId || '', match.categoryValue || match.categoryId || '', dropsCampaignNo);
          setCategoryErrorState(false);
        } else {
          // 일치하는 카테고리가 전혀 없으면 에러 표시
          setCategoryErrorState(true);
          return false;
        }
      } catch (e) {
        if (elSearch.value.trim() !== val || (elId?.value || '') !== initialId) return false;
        setCategoryErrorState(true);
        return false;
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
        autoConfirmOrValidateCategory();
      }
    }


    function clearCategory(showNotify = false) {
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

      currentDropsCampaignNo = null;
      isDropsSupported = false;
      isDropsActive = false;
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
      const showCounter = n >= 40;
      if (countEl) {
        countEl.textContent = `${n}/50`;
        countEl.classList.toggle('hidden', !showCounter);
        countEl.classList.toggle('font-bold', n >= 48);
        if (showCounter) {
          const t = Math.min(1, Math.max(0, (n - 40) / 10));
          const r = Math.round(245 + (220 - 245) * t);
          const g = Math.round(158 + (38 - 158) * t);
          const b = Math.round(11 + (38 - 11) * t);
          countEl.style.setProperty('color', `rgb(${r}, ${g}, ${b})`, 'important');
        } else {
          countEl.style.removeProperty('color');
        }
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
        let html = '';

        // 1. 치지직 같이보기 시스템 규정 필수 태그 (스튜디오 동일: 삭제 불가 전용 고정 뱃지)
        if (activeWatchParty && activeWatchParty.watchPartyTag) {
          const isRs = activeWatchParty.watchPartyType === 'RS';
          const badgeClass = isRs
            ? '!border-[#00FFA3]/40 !bg-[#00FFA3]/10 !text-[#00FFA3]'
            : '!border-purple-500/40 !bg-purple-500/10 !text-purple-300';

          html += `
            <span class="tag-chip ${badgeClass} font-semibold cursor-default flex items-center gap-1 select-none" title="치지직 같이보기 규정 태그 (자동 부여 및 고정)">
              <svg width="11" height="11" viewBox="0 0 24 24" fill="none" class="flex-shrink-0" aria-hidden="true"><path d="M8 10V7.5a4 4 0 0 1 8 0V10" stroke="#CBD5E1" stroke-width="2.6" stroke-linecap="round"/><rect x="4.5" y="10" width="15" height="11" rx="2.6" fill="#FBBF24"/><path d="M12 10h4.9a2.6 2.6 0 0 1 2.6 2.6v5.8a2.6 2.6 0 0 1-2.6 2.6H12V10Z" fill="#F59E0B"/><circle cx="12" cy="15" r="1.7" fill="#78350F"/><rect x="11.2" y="15.5" width="1.6" height="2.8" rx="0.8" fill="#78350F"/></svg>
              <span>${escapeHtml(activeWatchParty.watchPartyTag)}</span>
            </span>
          `;
        }

        // 2. 사용자가 직접 등록한 일반 태그 목록 (최대 5개, 삭제 가능)
        html += currentTags.map((tag, i) => `
          <span class="tag-chip">
            ${escapeHtml(tag)}
            <button type="button" onclick="removeTag(${i})" title="태그 삭제">✕</button>
          </span>
        `).join('');

        chipsWrapper.innerHTML = html;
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

// ============================================================
//  Bootstrap Entrypoint Execution
// ============================================================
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

function fitCategoryPopover(panel, anchor) {
  const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;
  const rect = anchor.getBoundingClientRect();
  const below = window.innerHeight - rect.bottom - 12;
  const above = rect.top - 12;
  const upward = below < 160 && above > below;
  panel.style.top = upward ? 'auto' : '100%';
  panel.style.bottom = upward ? '100%' : 'auto';
  panel.style.maxHeight = Math.max(48, Math.min(280, (upward ? above : below) / zoom)) + 'px';
  panel.style.overflowY = 'auto';
  panel.style.minWidth = '0';
  panel.style.maxWidth = Math.max(80, (window.innerWidth - rect.left - 12) / zoom) + 'px';
  const bounds = panel.getBoundingClientRect();
  const overflow = Math.max(0, 8 - bounds.top) + Math.max(0, bounds.bottom - window.innerHeight + 8);
  if (overflow > 0) panel.style.maxHeight = Math.max(24, (bounds.height - overflow - 2) / zoom) + 'px';
}
const categoryPopover = document.getElementById('category-dropdown');
const categoryAnchor = document.getElementById('category-search');
if (categoryPopover && categoryAnchor && typeof MutationObserver !== 'undefined') {
  let previousDisplay = categoryPopover.style.display;
  const update = () => fitCategoryPopover(categoryPopover, categoryAnchor);
  new MutationObserver(() => {
    const display = categoryPopover.style.display;
    if (display !== previousDisplay) { previousDisplay = display; if (display === 'block') update(); }
  }).observe(categoryPopover, {attributes:true, attributeFilter:['style']});
  window.addEventListener('resize', update);
}
const dropsPopover = document.getElementById('drops-reward-tooltip');
if (dropsPopover?.parentElement) {
  dropsPopover.parentElement.addEventListener('pointerenter', () => fitCategoryPopover(dropsPopover, dropsPopover.parentElement));
}
