# CHZZK OBS Dock — 메모리 · 성능 최적화 체크리스트 (`v0.7.3` 정식 안정화용)

> 작성일: 2026-12-06 (`v0.7.3-rc4` 코드 감사 기준)  
> 목적: `v0.7.3` 정식 안정화 릴리즈 전까지 순차 적용·검증한 뒤 완료 시 제거할 최적화 백로그 문서입니다.

---

## 백엔드 (Go / WebView2 프로세스·메모리 제어)

- [ ] **P1. [최고 효과 · RAM] 숨겨진 WebView2 창 Suspend / 메모리 타겟 제어 + `ad-hud` 프로필 공유**
  - **현황**: 메인 독을 닫거나 `ad-hud`를 숨길 때 Win32 `SW_HIDE`만 호출하고 `chromium.Hide()` / `TrySuspend()` / `SetMemoryUsageTargetLevel(LOW)`를 호출하지 않아, 숨긴 뒤에도 WebView2 렌더러(~150–240 MB)와 타이머가 상주함([core/user_webview.go](../core/user_webview.go), [core/chat_overlay.go](../core/chat_overlay.go)). 또한 로컬 페이지인 `ad-hud`도 별도 `ProfileDir`을 사용해 독립 WebView2 프로세스 트리를 하나 더 실행함([core/overlay_layers.go](../core/overlay_layers.go)).
  - **개선**: 창 숨김 시 `Hide()` + `TrySuspend()`(또는 낮은 메모리 타겟) 적용, 백그라운드 쓰로틀링 해제 플래그는 실제 오버레이 창에만 선택 적용, `ad-hud`는 기존 `dock_profile` 공유 검토.

- [ ] **P2. [상시 디스크 I/O 제거] `AdMonitor` 매초 `overlay_settings.json` 디스크 읽기 → 메모리 캐시화**
  - **현황**: `AdMonitor.loop()`가 `ad-hud` 비활성 상태에서도 **1초마다** `core.LoadOverlayLayers()`를 호출해 `overlay_settings.json` 전체(커스텀 CSS 포함)를 디스크에서 읽고 JSON 언마샬함([ad_hud.go](../ad_hud.go), [core/overlay_layers.go](../core/overlay_layers.go)).
  - **개선**: `core/overlay_layers.go`에 설정 메모리 캐시(저장 시 무효화)를 두고, `ad-hud` 비활성 시 1초 티커를 대기 상태로 전환.

- [ ] **P3. [상시 커널 스캔·할당 절감] `StartObsWatchdog` 1초 2회 프로세스 스냅샷 단일화**
  - **현황**: 매초 `IsProcessRunning("obs64.exe") || IsProcessRunning("obs32.exe")`로 전체 OS 프로세스 스냅샷을 2회 스캔하며 매 프로세스명을 UTF-16→Go string 할당함([core/watchdog.go](../core/watchdog.go), [core/process.go](../core/process.go)).
  - **개선**: 1회 스냅샷으로 `obs64.exe`/`obs32.exe` 동시 검사 + OBS 감지 중에는 핸들 대기(`WaitForSingleObject`) 또는 폴링 주기 완화(2–3초).

- [ ] **P4. [메모리 상한 & 할당 감소] Go 인메모리 캐시 상한/만료 정리 + HTTP 커넥션 풀·컨텍스트 전파**
  - **현황**: `catStatsCache`([chzzkdock_handlers.go](../chzzkdock_handlers.go))와 `adReminderCache`([ad_hud.go](../ad_hud.go))에 최대 개수/주기 정리가 없고, 공유 `httpClient`가 `MaxIdleConnsPerHost: 2` 기본값으로 동작하며([main.go](../main.go)), 썸네일 업로드 시 5MB 파일을 메모리에 2중 버퍼링함([routes.go](../routes.go)).
  - **개선**: 캐시 상한·로그아웃 시 무효화(`invalidateAdReminderCache` 연동), `http.Transport` 풀링 확대, `io.Pipe` 스트리밍 업로드 + `r.MultipartForm.RemoveAll()`, `r.Context()` 전파 및 `setCORSHeaders` 요청당 맵 할당 제거.

- [ ] **P5. [로그·JSON 메모리/CPU 최적화] `MemoryLogger` 이중 포맷팅·락 경합 및 이중 JSON 직렬화 제거**
  - **현황**: `MemoryLogger.Log()`가 `-H windowsgui` 빌드에서도 `fmt.Printf` 포함 3회 문자열 포맷팅을 수행하고([core/logger.go](../core/logger.go)), 후원/수익 프록시 핸들러 5곳이 업스트림 JSON을 `any`로 풀었다가 그대로 다시 `Marshal`함([chzzkdock_handlers.go](../chzzkdock_handlers.go)).
  - **개선**: `json.RawMessage` 패스스루, `GetLogsText()` 락 밖에서 시스템 스펙 수집 + `strings.Builder.Grow` 적용.

---

## 프론트엔드 (WebView2 / DOM / JS 캐시)

- [ ] **P6. [GPU/JS 메모리 누수 수정] 썸네일 모달 Blob URL · 디코딩 이미지 · 오프스크린 캔버스 해제**
  - **현황**: `URL.createObjectURL(file)`이 에러 시에만 해제되고 정상 로드/모달 닫기 시 해제되지 않으며, 닫은 뒤에도 `currentCropImage`와 `#thumb-crop-img.src`(8–32 MB 디코딩 비트맵) 및 `1920×1080` 오프스크린 캔버스가 메모리에 남음([ui/main-dock/js/settings.js](../ui/main-dock/js/settings.js)).
  - **개선**: 이미지 교체/닫기 시 `URL.revokeObjectURL`, `currentCropImage = null`, `src = ''`, `toBlob` 완료 후 `offCanvas.width = offCanvas.height = 0` 정리 + 모달 닫힐 때 전역 `mousemove`/`mouseup` 리스너 해제.

- [ ] **P7. [DOM 스래싱·애니메이션 깨짐 방지] `stats-dock` 500ms `innerHTML` 덮어쓰기 및 WS 재연결 중복 가드**
  - **현황**: 500ms마다 방송/녹화 상태가 바뀌지 않았는데도 `badge.innerHTML`을 덮어써 초당 4회 DOM 재생성 + 펄스 애니메이션 초기화가 발생하며, OBS 미실행 시 재연결 타이머가 중복될 수 있음([ui/stats-dock/index.html](../ui/stats-dock/index.html)).
  - **개선**: 직전 상태와 동일할 때 DOM 갱신 생략 + 단일 재연결 타이머 ID 관리 및 백오프 적용.

- [ ] **P8. [불필요한 폴링·리플로우 차단] 패널 닫힘/비활성 탭 폴링 중지 & 리사이즈 쓰로틀링**
  - **현황**: 오버레이 설정 패널이 닫혀 있어도 1.2초마다 `getClientRects()` 강제 레이아웃 조회가 실행되고([ui/overlay-settings/settings.js](../ui/overlay-settings/settings.js)), `checkLiveStatus()`([broadcast.js](../ui/main-dock/js/broadcast.js))·`remotePollTimer`([moderation.js](../ui/main-dock/js/moderation.js))에 중복 실행 방지 및 `document.hidden` 가드가 없으며, `window.resize`마다 `syncAllVisibleLiquidPills`가 매 프레임 리플로우를 유발함.
  - **개선**: 패널 열림·`document.hidden` 가드, 요청 세대 토큰/in-flight 락, `requestAnimationFrame` 기반 resize 디바운스.

- [ ] **P9. [슬라이더 요청 폭주 완화] 오버레이 슬라이더(특히 `#hud-bg-opacity`) 60Hz POST 코얼레싱**
  - **현황**: 슬라이더 드래그 시 프레임당 1–2회 POST 요청이 직렬 큐에 쌓여 지연 및 메모리 점유를 유발함([ui/overlay-settings/settings.js](../ui/overlay-settings/settings.js)).
  - **개선**: 최신 값 1건만 유지(coalesce)하며 50–80ms 단위로 전송.

- [ ] **P10. [캐시 상한 & 계정 전환 시 초기화 + 초기 로딩 병렬화]**
  - **현황**: `categoryPosterCache`/`categoryStatsCache`/`dropsCampaignDetailsCache`/`locallySettledMissions`에 크기 제한·TTL이 없고, 로그아웃/계정 전환 시 이전 계정의 `revenueCache`/`cachedMyPageData`/`cachedNewsFeeds` 등이 메모리에 잔류함. 또한 `loadCurrentSettings()`가 독립 API 4건을 순차 `await`함([ui/main-dock/js/broadcast.js](../ui/main-dock/js/broadcast.js)).
  - **개선**: 캐시 상한(예: 200개)·TTL(60초) 도입, 로그아웃/계정 전환 시 단일 `clearAccountCaches()` 호출, `Promise.all` 병렬화 및 `pagehide` 시 `EventSource.close()` 정리.
