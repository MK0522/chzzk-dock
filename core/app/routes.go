package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chzzk-dock/core"
)

const defaultJSONBodyLimit int64 = 1 << 20

func bindJSON[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	return bindJSONLimit(w, r, defaultJSONBodyLimit, dst)
}

func bindJSONLimit[T any](w http.ResponseWriter, r *http.Request, maxBytes int64, dst *T) bool {
	if r.Body == nil {
		respondErr(w, http.StatusBadRequest, "요청 본문이 비어있습니다.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			respondErr(w, http.StatusRequestEntityTooLarge, "요청 본문이 너무 큽니다.")
			return false
		}
		respondErr(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return false
	}
	return true
}

type routeAuthMode uint8

const (
	routeAuthNone routeAuthMode = iota
	routeAuthBrowserAPI
	routeAuthSSE
	routeAuthHeaderOnly
	routeAuthOBSThumbnail
	routeAuthCollabPublicView
)

func respondOK(w http.ResponseWriter, data any) {
	sendJSON(w, data, http.StatusOK)
}

func respondErr(w http.ResponseWriter, status int, msg string) {
	sendJSON(w, map[string]any{
		"code":    status,
		"message": msg,
	}, status)
}

const mainDockCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline' https://cdn.jsdelivr.net https://fonts.googleapis.com; img-src 'self' https: data: blob:; connect-src 'self' ws://127.0.0.1:* ws://localhost:*; font-src 'self' data: https://cdn.jsdelivr.net https://fonts.gstatic.com; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func buildRouter() http.Handler {
	mux := http.NewServeMux()
	if deckBridge != nil {
		mux.Handle("POST /streamdeck/v1", deckBridge)
	}

	// 공통 미들웨어 가드 (보안 헤더, CORS, API 인증)
	wrapMode := func(pattern string, handler http.HandlerFunc, mode routeAuthMode) {
		handler = core.WithRemoteDiagnostics(pattern, handler)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !core.CheckSecurity(w, r) {
				return
			}
			setCORSHeaders(w, r)
			switch mode {
			case routeAuthBrowserAPI:
				if !core.CheckBrowserApiAuth(w, r, activeHttpPort) {
					return
				}
			case routeAuthSSE:
				if !core.CheckSSEAuth(w, r, activeHttpPort) {
					return
				}
			case routeAuthHeaderOnly:
				if !core.CheckApiAuth(w, r) {
					return
				}
			case routeAuthOBSThumbnail:
				if !core.CheckApiAuth(w, r) {
					return
				}
				if r.PathValue("step") != "write" {
					if !core.CheckOriginAndFetchSite(w, r, activeHttpPort) || !core.CheckSessionCookie(w, r) {
						return
					}
				}
			case routeAuthCollabPublicView:
				if !core.CheckApiAuth(w, r) {
					return
				}
				if r.Header.Get(core.CollabViewerTokenHeader) != "" {
					if !nativeCollabViewerAllowed(w, r) {
						return
					}
				} else if !core.CheckOriginAndFetchSite(w, r, activeHttpPort) || !core.CheckSessionCookie(w, r) {
					return
				}
			}
			handler(w, r)
		})
	}
	wrap := func(pattern string, handler http.HandlerFunc, isApi bool) {
		mode := routeAuthNone
		if isApi {
			mode = routeAuthBrowserAPI
		}
		wrapMode(pattern, handler, mode)
	}

	// 인증 & 다중 계정 세션 라우트
	wrap("GET /config", handleConfig, true)
	wrap("GET /sessions", handleSessions, true)
	wrap("GET /login-webview", handleLoginWebview, true)
	wrap("GET /login-wait", handleLoginWait, true)
	wrap("POST /logout", handleLogout, true)
	wrap("POST /switch-session", handleSwitchSession, true)
	wrap("POST /remove-session", handleRemoveSession, true)

	// 방송 설정 & 프리셋 & 썸네일 라우트
	wrap("GET /broadcast-presets", handleGetBroadcastPresets, true)
	wrap("POST /save-broadcast-presets", handleSaveBroadcastPresets, true)
	wrap("GET /category-favorites", handleGetCategoryFavorites, true)
	wrap("POST /save-category-favorites", handleSaveCategoryFavorites, true)
	wrap("POST /upload-thumbnail", handleUploadThumbnail, true)

	// 시스템 설정 & 윈도우 웹뷰 제어 라우트
	wrap("GET /open-browser", handleOpenBrowser, true)
	wrap("GET /remote-webview", handleRemoteWebview, true)
	wrap("GET /custom-remote-webview", handleCustomRemoteWebview, true)
	wrap("GET /chat-webview", handleChatWebview, true)
	wrap("POST /collab-chat-webview", collabChatLocal(handleCollabChatWebview), true)
	wrap("GET "+core.CollabRendererPath, collabChatLocal(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src https://*.pstatic.net https://*.naver.net; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, core.CollabRendererHTML)
	}), false)
	wrap("POST /collab-chat/roster", collabChatLocal(handleCollabChatRoster), true)
	wrap("GET /collab-chat/roster", collabChatLocal(handleCollabChatRoster), true)
	wrapMode("PUT /collab-chat/public-view", collabChatLocal(handlePublicCollabView), routeAuthCollabPublicView)
	wrapMode("GET /collab-chat/public-view", collabChatLocal(handlePublicCollabView), routeAuthCollabPublicView)
	wrapMode("GET "+core.CollabViewerStreamPath, collabChatLocal(handleViewerStream), routeAuthHeaderOnly)
	wrapMode("POST "+core.CollabViewerSelectionPath, collabChatLocal(handleViewerSelection), routeAuthHeaderOnly)
	wrapMode("GET "+core.CollabRosterNoticePath, collabChatLocal(handleCollabRosterNotices), routeAuthHeaderOnly)
	wrap("GET /collab-chat/search", collabChatLocal(handleCollabChatSearch), true)
	wrap("GET /collab-chat/settings", collabChatLocal(handleCollabChatSettings), true)
	wrap("PUT /collab-chat/settings", collabChatLocal(handleCollabChatSettings), true)
	wrap("PUT /collab-chat/preview", collabChatLocal(handleCollabChatPreview), true)
	wrap("DELETE /collab-chat/preview", collabChatLocal(handleCollabChatPreview), true)
	wrap("GET /overlay-layers", handleOverlayLayers, true)
	wrap("PUT /overlay-layers", handleOverlayLayers, true)
	wrap("POST /overlay-layers/action", handleOverlayAction, true)
	wrap("GET /overlay-shortcut", handleOverlayShortcut, true)
	wrap("PUT /overlay-shortcut", handleOverlayShortcut, true)
	wrap("GET /ad-postpone-shortcut", handleAdPostponeShortcut, true)
	wrap("PUT /ad-postpone-shortcut", handleAdPostponeShortcut, true)
	wrap("POST /check-port", handleCheckPort, true)
	wrap("POST /save-port", handleSavePort, true)
	wrap("GET /app-settings", handleAppSettingsGet, true)
	wrap("PUT /app-settings", handleAppSettingsPut, true)
	wrapMode("GET /events/theme", handleDockEvents, routeAuthSSE)
	wrap("GET /dock-ui", handleDockUI, true)
	wrap("POST /dock-ui", handleDockUI, true)

	// OBS 연동 & 업데이트 라우트
	wrapMode("GET /obs-plugin/ready", func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() {
			respondErr(w, http.StatusForbidden, "Local access only.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "CHZZK-DOCK/1 %d %d\n", os.Getpid(), activeHttpPort)
	}, routeAuthHeaderOnly)
	wrapMode("POST /obs-plugin/thumbnail/{step}", handleOBSPluginThumbnail, routeAuthOBSThumbnail)
	wrap("GET /obs-plugin/status", handleOBSPluginStatus, true)
	wrap("POST /browse-obs-folder", handleBrowseObsFolder, true)
	wrap("POST /obs-plugin/link", handleLinkOBSPlugin, true)
	wrap("POST /obs-plugin/auto-start", handleOBSAutoStart, true)
	wrap("GET /check-update", handleCheckUpdate, true)
	wrap("GET /update-status", handleUpdateStatus, true)
	wrap("POST /execute-update", handleExecuteUpdate, true)
	wrap("GET /api/disk-total", handleDiskTotal, true)
	wrap("GET /api/open-folder", handleOpenFolder, true)
	wrap("GET /api/obs-bitrate-target", handleObsBitrateTarget, true)
	wrap("GET /api/obs-ws-diagnosis", handleObsWsDiagnosis, true)
	wrap("GET /api/clipboard-image", handleClipboardImage, true)

	// 치지직 채널 설정
	wrap("GET /chzzkdock/chat-mode", handleChzzkChatModeGet, true)
	wrap("PUT /chzzkdock/chat-mode/emoji", handleChzzkChatEmojiPut, true)
	wrap("PUT /chzzkdock/chat-mode/slow", handleChzzkChatSlowPut, true)

	wrap("GET /chzzkdock/donations", handleChzzkDonationsGet, true)
	wrap("PUT /chzzkdock/donations/chat", handleChzzkDonationToggle("chat"), true)
	wrap("PUT /chzzkdock/donations/video", handleChzzkDonationToggle("video"), true)
	wrap("PUT /chzzkdock/donations/mission", handleChzzkDonationToggle("mission"), true)
	wrap("PUT /chzzkdock/donations/subscription", handleChzzkDonationToggle("subscription"), true)
	wrap("GET /chzzkdock/donations/details", handleChzzkDonationDetailsGet, true)
	wrap("PUT /chzzkdock/donations/details/chat", handleChzzkDonationDetailChatPut, true)
	wrap("PUT /chzzkdock/donations/details/video", handleChzzkDonationDetailVideoPut, true)
	wrap("PUT /chzzkdock/donations/details/mission", handleChzzkDonationDetailMissionPut, true)
	wrap("PATCH /chzzkdock/donations/details/subscription", handleChzzkDonationDetailSubscriptionPatch, true)
	wrap("POST /chzzkdock/donations/test", handleChzzkDonationTestPost, true)

	wrap("GET /chzzkdock/streaming-urls", handleChzzkStreamingUrlsGet, true)
	wrap("PUT /chzzkdock/streamkey", handleChzzkStreamKeyPut, true)
	wrap("GET /chzzkdock/revenue/summary", handleChzzkRevenueSummaryGet, true)
	wrap("GET /chzzkdock/profile", handleChzzkProfileGet, true) // 치지직 쿠키 불필요 (공개 프로필)
	wrap("GET /chzzkdock/mypage", handleChzzkMyPageGet, true)
	wrap("GET /chzzkdock/live-status", handleChzzkLiveStatusGet, true) // 치지직 쿠키 불필요 (공개 라이브 상태)
	wrap("GET /chzzkdock/user-status", handleChzzkUserStatusGet, true)
	wrap("GET /chzzkdock/session/bootstrap", handleChzzkSessionBootstrap, true)
	wrap("GET /chzzkdock/chat-rule", handleChzzkChatRuleGet, true)
	wrap("PUT /chzzkdock/chat-rule", handleChzzkChatRulePut, true)
	wrap("GET /chzzkdock/chat-rules", handleChatPolicy(chatGuidelines), true)
	wrap("PUT /chzzkdock/chat-rules", handleChatPolicy(chatGuidelines), true)
	wrap("GET /chzzkdock/prohibit-words", handleChatPolicy(chatWords), true)
	wrap("POST /chzzkdock/prohibit-words", handleChatPolicy(chatWords), true)
	wrap("PUT /chzzkdock/prohibit-words/{id}", handleChatPolicy(chatWords), true)
	wrap("DELETE /chzzkdock/prohibit-words/{id}", handleChatPolicy(chatWords), true)
	wrap("DELETE /chzzkdock/prohibit-words", handleChatPolicy(chatWords), true)
	wrap("GET /chzzkdock/broadcast", handleChzzkBroadcastGet, true)
	wrap("PUT /chzzkdock/broadcast", handleChzzkBroadcastPut, true)
	wrap("PUT /chzzkdock/donation-board", handleDonationBoardPut, true)
	wrap("GET /chzzkdock/categories/search", handleChzzkCategoriesSearchGet, true)           // 치지직 쿠키 불필요 (공개 검색)
	wrap("GET /chzzkdock/categories/recommended", handleChzzkCategoriesRecommendedGet, true) // 치지직 쿠키 불필요 (공개 추천)
	wrap("GET /chzzkdock/categories/stats", handleChzzkCategoriesStatsGet, true)             // 치지직 쿠키 불필요 (공개 통계)
	wrap("GET /chzzkdock/drops/campaigns", handleChzzkDropsCampaignsGet, true)
	wrap("GET /chzzkdock/drops/match", handleChzzkDropsMatchGet, true) // 치지직 쿠키 불필요 (공개 드롭스)
	wrap("GET /chzzkdock/watch-parties", handleChzzkWatchPartiesGet, true)

	// 리모컨 · 파티 · 채널 열기
	wrap("POST /chzzkdock/remote/diagnostic", core.HandleRemoteDiagnostic, true)
	wrap("GET /chzzkdock/remote/state", handleChzzkRemoteStateGet, true)
	wrap("GET /chzzkdock/remote/feeds", handleChzzkRemoteFeedsGet, true)
	wrap("PUT /chzzkdock/remote/pause", handleChzzkRemotePausePut, true)
	wrap("PATCH /chzzkdock/remote/volume", handleChzzkRemoteVolumePatch, true)
	wrap("POST /chzzkdock/remote/command", handleChzzkRemoteCommandPost, true)
	wrap("GET /chzzkdock/ad-timeline", handleChzzkAdTimelineGet, true)
	wrap("GET /chzzkdock/ad-hud/pending-preview", handleChzzkAdHudPendingPreviewGet, true)
	wrap("POST /chzzkdock/remote/ad/postpone", handleChzzkRemoteAdPostponePost, true)
	for _, action := range []string{"approve", "reject", "succeed", "fail"} {
		wrap("PUT /chzzkdock/remote/mission/"+action, handleChzzkRemoteMissionPut(action), true)
	}
	wrap("GET /chzzkdock/remote/party", handleChzzkRemotePartyGet, true)
	wrap("GET /chzzkdock/remote/party/donation-eligible", handleChzzkPartyDonationEligibleGet, true)
	wrap("GET /chzzkdock/remote/party/donation", handleNativePartyDonationStatus, true)
	wrap("POST /chzzkdock/remote/party/donation/start", handleNativePartyDonationStart, true)
	wrap("POST /chzzkdock/remote/party/donation/finish", handleNativePartyDonationFinish, true)
	wrap("GET /chzzkdock/remote/party/donation/quote", handleNativePartyDonationQuote, true)
	wrap("POST /chzzkdock/remote/party/donation/preview", handleNativePartyDonationPreview, true)
	wrap("POST /chzzkdock/remote/party/donation/confirm", handleNativePartyDonationConfirm, true)
	wrap("GET /chzzkdock/remote/party/donation/result", handleNativePartyDonationResult, true)
	wrap("POST /chzzkdock/remote/party", handleChzzkRemotePartyCreatePost, true)
	wrap("PUT /chzzkdock/remote/party/start", handleChzzkRemotePartyStartPut, true)
	wrap("POST /chzzkdock/remote/party/exclude", handleChzzkRemotePartyExcludePost, true)
	wrap("PUT /chzzkdock/remote/party/name", handleChzzkRemotePartyNamePut, true)
	wrap("PATCH /chzzkdock/remote/party/token", handleChzzkRemotePartyTokenPatch, true)
	wrap("POST /chzzkdock/remote/party/join", handleChzzkRemotePartyJoinPost, true)
	wrap("POST /chzzkdock/remote/party/leave", handleChzzkRemotePartyLeavePost, true)
	wrap("POST /chzzkdock/remote/party/end", handleChzzkRemotePartyEndPost, true)
	wrap("POST /chzzkdock/open-channel", handleChzzkOpenChannelPost, true)

	// 정적 자산 & 공개 문서 (API Auth 불필요)
	wrap("GET /app-icon.png", handleAppIconPNG, false)
	wrap("GET /stats", handleStatsHtml, false)
	wrap("GET /stat", handleStatsHtml, false)
	wrap("GET /mini", handleMiniHtml, false)
	wrap("GET /{$}", handleIndexHtml, false)
	wrap("GET /index.html", handleIndexHtml, false)
	wrap("GET /ui/", handleStaticUI, false)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

// --- [인증 및 세션 핸들러] ---

func buildMaskedConfigResponse(cfg core.Config) map[string]any {
	autMask, sesMask := "", ""
	if cfg.NidAut != "" {
		autMask = "••••••••••••••••••••••••••••••••"
	}
	if cfg.NidSes != "" {
		sesMask = "••••••••••••••••••••••••••••••••"
	}
	return map[string]any{
		"nid_aut": autMask,
		"nid_ses": sesMask,
	}
}

func handleConfig(w http.ResponseWriter, r *http.Request) {
	core.InvalidateConfigCache()
	respondOK(w, buildMaskedConfigResponse(core.LoadConfig()))
}

type SessionView struct {
	Index                 int    `json:"index"`
	ListRevision          string `json:"list_revision"`
	Active                bool   `json:"active"`
	ChannelID             string `json:"channel_id"`
	ChannelName           string `json:"channel_name"`
	ProfileImageURL       string `json:"profile_image_url"`
	FollowerCount         *int   `json:"follower_count,omitempty"`
	SubscriptionAvailable *bool  `json:"subscription_available,omitempty"`
	Expired               bool   `json:"expired"`
}

func buildSessionViews(cfg core.Config) []SessionView {
	views := make([]SessionView, len(cfg.Sessions))
	var wg sync.WaitGroup
	for i, sess := range cfg.Sessions {
		wg.Add(1)
		go func(idx int, s core.SessionToken) {
			defer wg.Done()
			v := SessionView{Index: idx, Active: (idx == 0)}
			cid, cname, avatar, ok := fetchSessionUserStatus(s.NidAut, s.NidSes)
			if !ok {
				v.Expired = true
				v.ChannelName = "세션 만료됨"
			} else {
				v.ChannelID = cid
				v.ChannelName = cname
				v.ProfileImageURL = avatar
				if cid != "" {
					if profile, err := fetchChannelProfileFromChzzk(cid); err == nil && profile != nil {
						fc := profile.FollowerCount
						v.FollowerCount = &fc
						sa := profile.SubscriptionAvailable
						v.SubscriptionAvailable = &sa
					}
				}
			}
			views[idx] = v
		}(i, sess)
	}
	wg.Wait()
	return views
}

func handleSessions(w http.ResponseWriter, r *http.Request) {
	core.InvalidateConfigCache()
	cfg := core.LoadConfig()
	views := buildSessionViews(cfg)
	if !tagDockSessionList(views, cfg) {
		respondErr(w, http.StatusConflict, "계정 목록이 변경되었습니다.")
		return
	}
	respondOK(w, map[string]any{"sessions": views})
}

func tagDockSessionList(views []SessionView, cfg core.Config) bool {
	dockAccountMu.RLock()
	defer dockAccountMu.RUnlock()
	if !slices.Equal(cfg.Sessions, core.LoadConfig().Sessions) || dockLoginPending() {
		return false
	}
	_, revision := dockAccountSnapshot()
	for i := range views {
		views[i].ListRevision = strconv.FormatUint(revision, 10)
	}
	return true
}

func closeToolWebviewsLocked() {
	for stdin, child := range toolWebviews.inputs {
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		_, _ = stdin.Write([]byte{1})
		_ = stdin.Close()
		delete(toolWebviews.inputs, stdin)
	}
}

var dockAccountMu sync.RWMutex

func readDockSessionIndex(w http.ResponseWriter, r *http.Request) (int, bool) {
	if dockLoginPending() {
		respondErr(w, http.StatusConflict, "로그인이 진행 중입니다.")
		return 0, false
	}
	var req struct {
		Index        *int   `json:"index"`
		ListRevision string `json:"listRevision"`
	}
	if !bindJSON(w, r, &req) {
		return 0, false
	}
	if req.Index == nil || *req.Index < 0 {
		respondErr(w, http.StatusBadRequest, "계정 번호가 올바르지 않습니다.")
		return 0, false
	}
	if !requireDockSessionList(w, req.ListRevision) {
		return 0, false
	}
	return *req.Index, true
}

func handleSwitchSession(w http.ResponseWriter, r *http.Request) {
	dockAccountMu.Lock()
	index, ok := readDockSessionIndex(w, r)
	if !ok {
		dockAccountMu.Unlock()
		return
	}
	if !core.SwitchSession(index, nil) {
		dockAccountMu.Unlock()
		respondErr(w, http.StatusNotFound, "해당 세션을 찾을 수 없습니다.")
		return
	}
	SetCachedActiveChannelId("")
	cfg := core.LoadConfig()
	_, startRev := dockAccountSnapshot()
	dockAccountMu.Unlock()

	cid, _, _, _, _, _ := verifySessionUserStatusCtx(r.Context(), cfg.NidAut, cfg.NidSes)

	dockAccountMu.Lock()
	curCfg := core.LoadConfig()
	_, curRev := dockAccountSnapshot()
	if curRev != startRev || curCfg.NidAut != cfg.NidAut || curCfg.NidSes != cfg.NidSes {
		dockAccountMu.Unlock()
		respondErr(w, http.StatusConflict, "계정 상태가 변경되었습니다. 다시 확인해 주세요.")
		return
	}
	applyDockSessionChange(cid)
	dockAccountMu.Unlock()
	respondOK(w, map[string]any{"code": 200, "message": "계정 전환 완료"})
}

func applyDockSessionChange(cid string) {
	SetCachedActiveChannelId("")
	invalidateAdReminderCache("")
	toolWebviews.Lock()
	closeToolWebviewsLocked()
	toolWebviews.Unlock()
	SetCachedActiveChannelId(cid)
	broadcastDockEvent("session-changed", cid)
}

func requireDockSessionList(w http.ResponseWriter, received string) bool {
	_, revision := dockAccountSnapshot()
	if received != strconv.FormatUint(revision, 10) {
		respondErr(w, http.StatusConflict, "계정 목록이 변경되었습니다. 목록을 다시 확인해 주세요.")
		return false
	}
	return true
}

func dockLoginPending() bool {
	webviewLock.Lock()
	defer webviewLock.Unlock()
	return webviewProcess != nil
}

func handleRemoveSession(w http.ResponseWriter, r *http.Request) {
	dockAccountMu.Lock()
	defer dockAccountMu.Unlock()
	index, ok := readDockSessionIndex(w, r)
	if !ok {
		return
	}
	if !core.RemoveSession(index) {
		respondErr(w, http.StatusNotFound, "해당 세션을 찾을 수 없습니다.")
		return
	}
	if index != 0 {
		activeChannelIdLock.Lock()
		advanceDockAccountRevisionLocked()
		activeChannelIdLock.Unlock()
	} else {
		SetCachedActiveChannelId("")
		invalidateAdReminderCache("")
		toolWebviews.Lock()
		closeToolWebviewsLocked()
		toolWebviews.Unlock()
		broadcastDockEvent("session-changed", "")
	}
	respondOK(w, map[string]any{"code": 200, "message": "계정 삭제 완료"})
}

// [보안/UX 설계] 네이버 2차 인증 기기 기억(NID_JST) 토큰을 보존하기 위해 webview_profile 폴더는 삭제하지 않습니다.
func handleLogout(w http.ResponseWriter, r *http.Request) {
	dockAccountMu.Lock()
	defer dockAccountMu.Unlock()
	if dockLoginPending() {
		respondErr(w, http.StatusConflict, "로그인이 진행 중입니다.")
		return
	}
	var req struct {
		ListRevision string `json:"listRevision"`
	}
	if !bindJSON(w, r, &req) || !requireDockSessionList(w, req.ListRevision) {
		return
	}
	toolWebviews.Lock()
	if !core.ClearConfig() {
		toolWebviews.Unlock()
		respondErr(w, http.StatusInternalServerError, "로그아웃을 저장할 수 없습니다.")
		return
	}
	SetCachedActiveChannelId("")
	invalidateAdReminderCache("")
	closeToolWebviewsLocked()
	toolWebviews.Unlock()
	broadcastDockEvent("session-changed", "")
	respondOK(w, map[string]any{"code": 200, "message": "성공적으로 로그아웃되었습니다."})
}

type webviewStderr struct {
	pending        string
	loginCompleted bool
	loginError     string
}

var lastLoginCompleted bool
var lastLoginError string

func isSubprocessErrorLine(line string) bool {
	lower := strings.ToLower(line)
	for _, kw := range []string{"error", "failed", "fatal", "오류", "실패"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (w *webviewStderr) Write(p []byte) (int, error) {
	w.pending += string(p)
	for {
		line, rest, complete := strings.Cut(w.pending, "\n")
		if !complete {
			return len(p), nil
		}
		w.pending = rest
		line = strings.TrimRight(line, "\r")
		switch line {
		case "CHZZK_LOGIN_COMPLETED":
			w.loginCompleted = true
			w.loginError = ""
			continue
		case "CHZZK_LOGIN_FAILED:" + core.ErrAuthCookieReadFailed, "CHZZK_LOGIN_FAILED:" + core.ErrAuthVaultAccessFailed:
			w.loginError = strings.TrimPrefix(line, "CHZZK_LOGIN_FAILED:")
			continue
		}
		switch {
		case strings.HasPrefix(line, "[Watchdog] "):
			core.LogWarn("%s", line)
		case strings.HasPrefix(line, "Exception "),
			strings.HasPrefix(line, "panic:"):
			core.LogError("[Subprocess] %s", line)
		case strings.Contains(line, "[Webview"),
			strings.Contains(line, "[Login Webview]"),
			strings.Contains(line, "[Chat Webview]"),
			strings.Contains(line, "[Remote Webview]"),
			strings.Contains(line, "[Custom Remote Webview]"),
			strings.Contains(line, "[WebView2]"):
			if isSubprocessErrorLine(line) {
				core.LogError("[Subprocess] %s", line)
			} else {
				core.LogInfo("[Subprocess] %s", line)
			}
		default:
			if isSubprocessErrorLine(line) {
				core.LogError("[Subprocess] %s", line)
			}
		}
	}
}

var newLoginCommand = func(exePath string) *exec.Cmd {
	return exec.Command(exePath, "--login")
}

func startWebview(cmd *exec.Cmd) error {
	logPipe := &webviewStderr{}
	if cmd.Stdout == nil {
		cmd.Stdout = logPipe
	}
	if cmd.Stderr == nil {
		cmd.Stderr = logPipe
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	procAllowSetForegroundWindow.Call(uintptr(cmd.Process.Pid))
	return nil
}

func handleLoginWebview(w http.ResponseWriter, r *http.Request) {
	dockAccountMu.Lock()
	defer dockAccountMu.Unlock()
	core.LogInfo("[Auth] /login-webview 요청 수신")
	webviewLock.Lock()
	if webviewProcess != nil {
		webviewLock.Unlock()
		core.LogWarn("[Auth] /login-webview: 이미 네이버 로그인 창이 열려 있습니다.")
		respondOK(w, map[string]any{
			"status":  "already_open",
			"message": "이미 네이버 로그인 창이 열려 있습니다.",
		})
		return
	}

	exePath, err := os.Executable()
	if err != nil {
		webviewLock.Unlock()
		core.LogError("[Auth] /login-webview: 실행 파일 경로 확인 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "실행 파일 경로를 찾을 수 없습니다.")
		return
	}

	cmd := newLoginCommand(exePath)
	loginOutput := &webviewStderr{}
	cmd.Stdout, cmd.Stderr = loginOutput, loginOutput
	lastLoginCompleted = false
	lastLoginError = ""
	if err := startWebview(cmd); err != nil {
		webviewLock.Unlock()
		core.LogError("[Auth] /login-webview: 로그인 서브프로세스 시작 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "로그인 웹뷰를 시작할 수 없습니다.")
		return
	}
	webviewProcess = cmd
	waitCh := make(chan struct{})
	webviewWaitCh = waitCh
	go func() {
		waitErr := cmd.Wait()
		if waitErr != nil {
			core.LogError("[Auth] /login-webview: 로그인 서브프로세스 비정상 종료: %v", waitErr)
		}
		dockAccountMu.Lock()
		webviewLock.Lock()
		lastLoginCompleted = loginOutput.loginCompleted
		lastLoginError = loginOutput.loginError
		if webviewProcess == cmd {
			webviewProcess = nil
		}
		if webviewWaitCh == waitCh {
			webviewWaitCh = nil
		}
		webviewLock.Unlock()
		core.InvalidateConfigCache()
		cfg := core.LoadConfig()
		_, startRev := dockAccountSnapshot()
		close(waitCh)
		dockAccountMu.Unlock()
		if loginOutput.loginError != "" {
			core.LogError("[Auth] [%s] 로그인 정보 연동 실패", loginOutput.loginError)
			return
		}

		if cfg.NidAut == "" || cfg.NidSes == "" {
			return
		}
		cid, _, _, ok := fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
		if !ok || cid == "" {
			return
		}

		dockAccountMu.Lock()
		curCfg := core.LoadConfig()
		_, curRev := dockAccountSnapshot()
		if curRev == startRev && curCfg.NidAut == cfg.NidAut && curCfg.NidSes == cfg.NidSes {
			if loginOutput.loginCompleted {
				applyDockSessionChange(cid)
			} else {
				SetCachedActiveChannelId(cid)
			}
		}
		dockAccountMu.Unlock()
	}()
	webviewLock.Unlock()
	core.LogInfo("[Auth] /login-webview: 로그인 서브프로세스 시작 완료 (PID: %d)", cmd.Process.Pid)

	respondOK(w, map[string]any{
		"status":  "started",
		"message": "네이버 로그인 웹뷰 창이 열렸습니다.",
	})
}

func handleLoginWait(w http.ResponseWriter, r *http.Request) {
	// startup.go 서버의 WriteTimeout(15초)으로 인해 180초 로그인 대기 중 소켓이 끊기지 않도록 응답 마감 시한 연장
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(190 * time.Second))

	webviewLock.Lock()
	waitCh := webviewWaitCh
	webviewLock.Unlock()

	if waitCh != nil {
		core.LogInfo("[Auth] /login-wait 대기 시작")
		timer := time.NewTimer(180 * time.Second)
		defer timer.Stop()
		select {
		case <-waitCh:
			core.LogInfo("[Auth] /login-wait: 로그인 프로세스 종료 감지")
		case <-r.Context().Done():
			core.LogInfo("[Auth] /login-wait: 클라이언트 연결 종료로 대기 중단")
			return
		case <-timer.C:
			core.LogWarn("[Auth] /login-wait: 180초 대기 타임아웃")
		}
	}
	core.InvalidateConfigCache()
	webviewLock.Lock()
	completed, loginError := lastLoginCompleted, lastLoginError
	webviewLock.Unlock()
	if loginError != "" {
		msg := "로그인 정보를 읽지 못했습니다."
		if loginError == core.ErrAuthVaultAccessFailed {
			msg = "Windows 자격 증명 관리자에 로그인 정보를 저장하지 못했습니다."
		}
		respondOK(w, map[string]any{
			"status":     "invalid_session",
			"error_code": loginError,
			"message":    fmt.Sprintf("%s 다시 로그인해 주세요. (오류 코드: %s)", msg, loginError),
		})
		return
	}
	cfg := core.LoadConfig()
	if waitCh == nil && (cfg.NidAut == "" || cfg.NidSes == "") {
		respondOK(w, map[string]any{"status": "closed", "message": "로그인 창이 열려있지 않습니다."})
		return
	}
	if !completed {
		respondOK(w, map[string]any{"status": "closed", "message": "로그인 창이 닫혔습니다."})
		return
	}
	if cfg.NidAut != "" && cfg.NidSes != "" {
		cid, cname, _, errCode, detail, ok := verifySessionUserStatusCtx(r.Context(), cfg.NidAut, cfg.NidSes)
		if !ok {
			core.LogWarn("[Auth] [%s] /login-wait: 세션 검증 실패 (%s)", errCode, detail)
			respondOK(w, map[string]any{
				"status":     "invalid_session",
				"error_code": errCode,
				"message":    fmt.Sprintf("로그인 상태를 확인할 수 없습니다. 잠시 후 다시 시도하거나 문제가 계속되면 로그를 전달해 주세요. (오류 코드: %s)", errCode),
			})
			return
		}
		if cname != "" {
			core.LogInfo("[Auth] /login-wait: 네이버 로그인 연동 성공 -> 스트리머 '%s' (채널 ID: %s)", cname, cid)
		} else {
			core.LogInfo("[Auth] /login-wait: 네이버 로그인 세션 쿠키 연동 성공")
		}
		respondOK(w, map[string]any{
			"status": "completed",
			"config": map[string]string{
				"nid_aut": "••••••••••••••••••••••••••••••••",
				"nid_ses": "••••••••••••••••••••••••••••••••",
			},
		})
	} else {
		core.LogWarn("[Auth] /login-wait: 쿠키 미취득 상태로 창 닫힘")
		respondOK(w, map[string]any{
			"status":  "closed",
			"message": "로그인 창이 닫혔습니다.",
		})
	}
}

// --- [방송 설정 & 프리셋 핸들러] ---

func handleGetBroadcastPresets(w http.ResponseWriter, r *http.Request) {
	presets := core.GetBroadcastPresets()
	respondOK(w, map[string]any{"code": 200, "presets": presets})
}

func handleSaveBroadcastPresets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Presets []core.BroadcastPreset `json:"presets"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	for i, p := range req.Presets {
		name := strings.TrimSpace(p.Name)
		title := strings.TrimSpace(p.Title)
		if name == "" || len([]rune(name)) > 10 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 이름은 1~10자 이내여야 합니다.", i+1))
			return
		}
		if title == "" || len([]rune(title)) > 50 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 제목은 1~50자 이내여야 합니다.", i+1))
			return
		}
		if len(p.Tags) > 5 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 태그는 최대 5개까지 가능합니다.", i+1))
			return
		}
		for _, t := range p.Tags {
			if len([]rune(t)) > 15 {
				respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 각 태그는 최대 15자까지 가능합니다.", i+1))
				return
			}
		}
	}
	if err := core.SaveBroadcastPresets(req.Presets); err != nil {
		core.LogError("[Settings] Failed to save presets: %v", err)
		respondErr(w, http.StatusInternalServerError, "프리셋 저장에 실패했습니다.")
		return
	}
	respondOK(w, map[string]any{"code": 200, "presets": req.Presets, "message": "프리셋이 성공적으로 저장되었습니다."})
}

func handleGetCategoryFavorites(w http.ResponseWriter, r *http.Request) {
	favs := core.GetCategoryFavorites()
	respondOK(w, map[string]any{"code": 200, "favorites": favs})
}

func handleSaveCategoryFavorites(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Favorites []core.CategoryFavorite `json:"favorites"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if len(req.Favorites) > 8 {
		respondErr(w, http.StatusBadRequest, "카테고리 즐겨찾기는 최대 8개까지만 저장할 수 있습니다.")
		return
	}
	if err := core.SaveCategoryFavorites(req.Favorites); err != nil {
		core.LogError("[Settings] 카테고리 즐겨찾기 저장 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "설정 저장에 실패했습니다.")
		return
	}
	respondOK(w, map[string]any{"code": 200, "favorites": req.Favorites, "message": "카테고리 즐겨찾기가 저장되었습니다."})
	if payload, err := json.Marshal(req.Favorites); err == nil {
		broadcastDockEvent("category-favorites", string(payload))
	}
}

func handleUploadThumbnail(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(6 * 1024 * 1024); err != nil {
		respondErr(w, http.StatusBadRequest, "파일을 읽을 수 없습니다 (최대 5MB).")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := r.FormFile("file")
	if err != nil {
		respondErr(w, http.StatusBadRequest, "업로드할 파일이 없습니다.")
		return
	}

	if header.Size > 5*1024*1024 {
		_ = file.Close()
		respondErr(w, http.StatusBadRequest, "이미지 파일 크기는 5MB 이하여야 합니다.")
		return
	}

	pr, pw := io.Pipe()
	mpWriter := multipart.NewWriter(pw)
	contentType := mpWriter.FormDataContentType()
	copyDone := make(chan struct{})
	go func() {
		defer close(copyDone)
		defer file.Close()
		part, pErr := mpWriter.CreateFormFile("file", header.Filename)
		if pErr != nil {
			_ = pw.CloseWithError(pErr)
			return
		}
		if _, cErr := io.Copy(part, file); cErr != nil {
			_ = pw.CloseWithError(cErr)
			return
		}
		if mErr := mpWriter.Close(); mErr != nil {
			_ = pw.CloseWithError(mErr)
			return
		}
		_ = pw.Close()
	}()

	status, respBytes, err := doChzzkRequestCtx(
		r.Context(),
		"POST",
		"https://comm-api.game.naver.com/nng_main/v1/remote/photo/upload",
		pr,
		contentType,
		true,
	)
	_ = pr.Close()
	<-copyDone
	if status == http.StatusUnauthorized {
		respondErr(w, http.StatusUnauthorized, "로그인 쿠키가 설정되지 않았습니다. 설정에서 로그인하세요.")
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "치지직 업로드 서버 연결 실패")
		return
	}

	var uploadResult struct {
		Content []struct {
			URL string `json:"url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(respBytes, &uploadResult); err == nil && len(uploadResult.Content) > 0 && uploadResult.Content[0].URL != "" {
		core.LogInfo("[Thumbnail] 치지직 서버에 썸네일 업로드 완료: %s", uploadResult.Content[0].URL)
		respondOK(w, map[string]any{
			"code":     200,
			"imageUrl": uploadResult.Content[0].URL,
			"message":  "썸네일이 성공적으로 업로드되었습니다.",
		})
		return
	}

	core.LogError("[Thumbnail] 치지직 서버 업로드 응답 실패 (HTTP %d, 바이트 크기: %d)", status, len(respBytes))
	sendJSON(w, map[string]any{
		"code":    500,
		"message": "치지직 서버에서 이미지 URL을 반환하지 않았습니다.",
	}, http.StatusInternalServerError)
}

// --- [시스템 설정 & 윈도우 웹뷰 제어 핸들러] ---

func handleOpenBrowser(w http.ResponseWriter, r *http.Request) {
	rawURL := r.URL.Query().Get("url")
	if rawURL == "" || (!strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://")) {
		respondErr(w, http.StatusBadRequest, "잘못된 URL입니다.")
		return
	}
	core.OpenBrowser(rawURL)
	respondOK(w, map[string]any{"status": "ok"})
}

var (
	channelIdRegex        = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)
	activeChannelIdLock   sync.RWMutex
	cachedActiveChannelId string
	cachedAccountRevision uint64
)

// SetCachedActiveChannelId: 현재 활성 계정의 채널 ID를 백엔드 메모리에 캐시
func SetCachedActiveChannelId(cid string) {
	activeChannelIdLock.Lock()
	if cachedActiveChannelId != cid || cid == "" {
		cachedActiveChannelId = cid
		advanceDockAccountRevisionLocked()
	}
	activeChannelIdLock.Unlock()
}

// GetCachedActiveChannelId: 백엔드 메모리에 캐시된 활성 계정의 채널 ID 반환
func GetCachedActiveChannelId() string {
	cid, _ := dockAccountSnapshot()
	return cid
}

func dockAccountSnapshot() (string, uint64) {
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	return cachedActiveChannelId, cachedAccountRevision
}

func cacheVerifiedChannel(cfg core.Config, revision uint64, cid string) bool {
	activeChannelIdLock.Lock()
	defer activeChannelIdLock.Unlock()
	active := core.LoadConfig()
	if cachedAccountRevision != revision || active.NidAut != cfg.NidAut || active.NidSes != cfg.NidSes {
		return false
	}
	if cachedActiveChannelId != cid {
		cachedActiveChannelId = cid
		advanceDockAccountRevisionLocked()
	}
	return true
}

// resolveActiveChannelId: 백엔드 캐시 또는 활성 세션 쿠키에서 채널 ID를 단일 경로로 조회·캐싱
func resolveActiveChannelId() string {
	if cached, revision := dockAccountSnapshot(); cached != "" {
		return cached
	} else {
		cfg := core.LoadConfig()
		if cfg.NidAut != "" && cfg.NidSes != "" {
			if cid, _, _, ok := fetchSessionUserStatus(cfg.NidAut, cfg.NidSes); ok && cid != "" && cacheVerifiedChannel(cfg, revision, cid) {
				return cid
			}
		}
	}
	return GetCachedActiveChannelId()
}

// resolveChannelIdFromRequest: 클라이언트 전달 channelId 또는 백엔드 캐시된 활성 채널 ID 해석 (외부 통신 지연 제거)
func resolveChannelIdFromRequest(r *http.Request) string {
	// 1. 요청 파라미터로 명시 전달된 channelId 우선 (영숫자/언더스코어/하이픈 정규식 형식 검증)
	channelId := strings.TrimSpace(r.URL.Query().Get("channelId"))
	if channelId != "" && channelIdRegex.MatchString(channelId) {
		return channelId
	}

	// 2. 활성 세션 채널 ID 폴백
	return resolveActiveChannelId()
}

type toolWebviewChild struct {
	cancelWarm  func()
	warmOverlay bool
}

var toolWebviews = struct {
	sync.Mutex
	inputs map[io.WriteCloser]toolWebviewChild
}{inputs: make(map[io.WriteCloser]toolWebviewChild)}

func cancelCollabOverlayWarm() {
	toolWebviews.Lock()
	defer toolWebviews.Unlock()
	for _, child := range toolWebviews.inputs {
		if child.warmOverlay && child.cancelWarm != nil {
			child.cancelWarm()
		}
	}
}

func startToolWebview(mode, channelID string, extra ...string) error {
	return startToolWebviewWithCollabWarm(mode, channelID, "", extra...)
}

func startToolWebviewWithCollabWarm(mode, channelID, warmOwner string, extra ...string) error {
	toolWebviews.Lock()
	defer toolWebviews.Unlock()
	return startToolWebviewLocked(mode, channelID, 0, warmOwner, extra...)
}

func startToolWebviewLocked(mode, channelID string, retries int, warmOwner string, extra ...string) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{mode}
	if channelID != "" || len(extra) != 0 {
		args = append(args, channelID)
	}
	args = append(args, extra...)
	cmd := exec.Command(exePath, args...)
	cmd.Env = append(os.Environ(), "CHZZK_DOCK_TOOL_CHILD=1")
	collabOverlay := mode == "--chat-overlay" && len(extra) > 0 && extra[0] == "collab-chat"
	collabWindow := mode == "--collab-chat-window" || collabOverlay
	if collabWindow {
		capability, err := collabViewerNonce()
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, core.CollabViewerTokenEnv+"="+capability)
	}
	if activeHttpPort > 0 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("CHZZK_DOCK_PORT=%d", activeHttpPort))
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	child := toolWebviewChild{warmOverlay: collabOverlay}
	if collabWindow && warmOwner != "" {
		var opening uint64
		opening, child.cancelWarm = warmCollabViewerOpen(warmOwner)
		if opening != 0 {
			cmd.Env = append(cmd.Env, core.CollabViewerOpenEnv+"="+strconv.FormatUint(opening, 10))
		}
	}
	if err := startWebview(cmd); err != nil {
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		_ = stdin.Close()
		return err
	}
	toolWebviews.inputs[stdin] = child
	go func() {
		startedAt := time.Now()
		waitErr := cmd.Wait()
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		toolWebviews.Lock()
		defer toolWebviews.Unlock()
		_, active := toolWebviews.inputs[stdin]
		delete(toolWebviews.inputs, stdin)
		exitCode := 0
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		if waitErr != nil && active && !(mode == "--chat-overlay" && exitCode == core.OverlayRestartCode) {
			core.LogWarn("[Subprocess] %s exited abnormally (code=%d): %v", mode, exitCode, waitErr)
		}
		// Allow unlimited restarts for live config/URL edits while still capping rapid crash loops.
		if active && mode == "--chat-overlay" && exitCode == core.OverlayRestartCode && (retries < 2 || time.Since(startedAt) > 3*time.Second) {
			nextRetries := retries + 1
			if time.Since(startedAt) > 3*time.Second {
				nextRetries = 0
			}
			if err := startToolWebviewLocked(mode, channelID, nextRetries, "", extra...); err != nil {
				core.LogError("[Chat Overlay] restart failed: %v", err)
			}
		}
	}()
	return nil
}

func handleRemoteWebview(w http.ResponseWriter, r *http.Request) {
	channelId := resolveChannelIdFromRequest(r)
	core.LogInfo("[Remote] /remote-webview 요청 수신")
	if core.BringRemoteWindowToFront() {
		respondOK(w, map[string]any{
			"status":  "started",
			"message": "이미 실행 중인 치지직 리모컨 창을 앞으로 가져왔습니다.",
		})
		return
	}
	if err := startToolWebview("--remote", channelId); err != nil {
		core.LogError("[Remote] /remote-webview start failed: %v", err)
		respondErr(w, http.StatusInternalServerError, "리모컨 창을 시작할 수 없습니다.")
		return
	}
	respondOK(w, map[string]any{"status": "started", "message": "치지직 리모컨 창이 열렸습니다."})
}

func toolWindowError(w http.ResponseWriter, failure string) {
	switch failure {
	case "login_required":
		respondErr(w, http.StatusConflict, "로그인 상태와 선택한 채널을 확인해 주세요.")
	case "busy":
		respondErr(w, http.StatusConflict, "다른 창을 여는 중이에요. 잠시 후 다시 눌러 주세요.")
	case "window_blocked":
		respondErr(w, http.StatusConflict, "열려 있는 안내창을 닫고 다시 눌러 주세요.")
	case "unconfirmed":
		respondErr(w, http.StatusConflict, "창이 앞으로 표시됐는지 확인하지 못했어요. 작업 표시줄을 확인해 주세요.")
	default:
		respondErr(w, http.StatusInternalServerError, "창을 실행하지 못했습니다.")
	}
}

func handleCustomRemoteWebview(w http.ResponseWriter, r *http.Request) {
	_, failure := runToolWindow(r.Context(), core.CustomRemoteWindow, false, func() string {
		if err := startToolWebview("--custom-remote", strconv.Itoa(activeHttpPort)); err != nil {
			core.LogError("[Remote] /custom-remote-webview start failed: %v", err)
			return "unavailable"
		}
		return ""
	})
	if failure != "" {
		toolWindowError(w, failure)
		return
	}
	respondOK(w, map[string]any{"status": "started", "message": "커스텀 리모컨 창이 열렸습니다."})
}

func handleChatWebview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("status") == "1" {
		respondOK(w, map[string]any{"open": core.IsChatWindowOpen()})
		return
	}
	closed, failure := runToolWindow(r.Context(), core.ChatWindow, r.URL.Query().Get("toggle") == "1", func() string {
		channelID := resolveChannelIdFromRequest(r)
		if channelID == "" {
			return "login_required"
		}
		if err := startToolWebview("--chat", channelID); err != nil {
			core.LogError("[Chat] /chat-webview start failed: %v", err)
			return "unavailable"
		}
		return ""
	})
	if failure != "" {
		toolWindowError(w, failure)
		return
	}
	if closed {
		respondOK(w, map[string]any{"status": "closed", "open": false, "message": "실시간 채팅창을 닫았습니다."})
		return
	}
	respondOK(w, map[string]any{"status": "started", "open": true, "message": "치지직 채팅 창이 열렸습니다."})
}
func validateDockPort(w http.ResponseWriter, port int) bool {
	if core.ValidDockPort(port) {
		return true
	}
	respondErr(w, http.StatusBadRequest, fmt.Sprintf("포트 번호는 1024 ~ 65535 사이여야 합니다 (입력값: %d).", port))
	return false
}

func handleCheckPort(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port int `json:"port"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if !validateDockPort(w, req.Port) {
		return
	}
	if req.Port == activeHttpPort {
		respondOK(w, map[string]any{
			"code":      200,
			"available": true,
			"port":      req.Port,
			"message":   fmt.Sprintf("현재 CHZZK OBS Dock에서 정상 작동 중인 포트(%d)입니다.", req.Port),
		})
		return
	}
	available, pid, procName, err := core.CheckPortAvailable(req.Port)
	if !available {
		displayName := procName
		if displayName == "" {
			displayName = "알 수 없는 프로그램"
		}
		if err != nil {
			core.LogWarn("[PortCheck] Port %d unavailable: %v", req.Port, err)
		}
		respondOK(w, map[string]any{
			"code":        409,
			"available":   false,
			"port":        req.Port,
			"occupied_by": displayName,
			"pid":         pid,
			"message":     fmt.Sprintf("포트 %d번은 이미 다른 프로그램('%s', PID %d)에서 사용 중입니다.", req.Port, displayName, pid),
		})
		return
	}
	respondOK(w, map[string]any{"code": 200, "available": true, "port": req.Port, "message": fmt.Sprintf("포트 %d번은 사용 가능합니다.", req.Port)})
}

var portChange struct {
	sync.Mutex
	restarting bool
}

func handleSavePort(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port    int  `json:"port"`
		Restart bool `json:"restart"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if !validateDockPort(w, req.Port) {
		return
	}
	portChange.Lock()
	defer portChange.Unlock()
	if portChange.restarting {
		respondErr(w, http.StatusConflict, "이미 포트를 변경하고 있습니다.")
		return
	}
	restart := req.Restart && req.Port != activeHttpPort
	if restart {
		if available, _, _, _ := core.CheckPortAvailable(req.Port); !available {
			respondErr(w, http.StatusConflict, "사용할 수 없는 포트입니다. 다른 포트를 선택해 주세요.")
			return
		}
	}
	if err := core.SaveConfiguredPort(req.Port); err != nil {
		core.LogError("[Settings] Failed to save port: %v", err)
		respondErr(w, http.StatusInternalServerError, "포트 설정을 저장하는 중 오류가 발생했습니다.")
		return
	}
	if restart {
		if err := restartExecutor(); err != nil {
			core.LogError("[Main] 재시작 실패: %v", err)
			respondErr(w, http.StatusInternalServerError, "포트는 저장했지만 재시작하지 못했습니다. 기존 서버는 계속 실행됩니다.")
			return
		}
		portChange.restarting = true
		respondOK(w, map[string]any{
			"code":             200,
			"port":             req.Port,
			"restart_required": true,
			"restarting":       true,
			"message":          fmt.Sprintf("기본 포트가 %d번으로 설정되었습니다.\n프로그램을 재시작합니다.", req.Port),
		})
		time.AfterFunc(300*time.Millisecond, exitApp)
		return
	}
	respondOK(w, map[string]any{
		"code":             200,
		"port":             req.Port,
		"restart_required": req.Port != activeHttpPort,
		"message":          fmt.Sprintf("기본 포트가 %d번으로 설정되었습니다.\n프로그램을 재시작하면 새 포트로 작동합니다.", req.Port),
	})
}

var obsConnectIntroSnoozed atomic.Bool

func appSettingsControls(st core.AppSettings) map[string]any {
	channel := st.GetUpdateChannel()
	return map[string]any{
		"font_scale":             st.FontScale,
		"donation_banner":        st.DonationBanner == nil || *st.DonationBanner,
		"remote_card_pulse":      st.RemoteCardPulse == nil || *st.RemoteCardPulse,
		"split_stream_options":   st.SplitStreamOptions,
		"dismissed_chat_hints":   st.DismissedChatHints,
		"show_category_stats":    st.ShowCategoryStats,
		"show_viewer_count":      st.IsShowViewerCount(),
		"popup_on_start":         st.IsPopupOnStart(),
		"notify_on_startup":      st.IsNotifyOnStartup(),
		"notify_on_shutdown":     st.IsNotifyOnShutdown(),
		"enable_gpu":             st.IsEnableGPU(),
		"external_browser_guard": st.IsExternalBrowserGuard(),
		"update_channel":         channel,
		"enable_beta_updates":    channel == core.UpdateChannelPreview,
		"auto_check_update":      st.IsAutoCheckUpdate(),
		"watchdog_timeout_sec":   st.WatchdogTimeoutSec,
	}
}

// settings.json의 모든 일반 설정 및 런타임 상태(포트, 기본 브라우저)를 단일 JSON 객체로 반환
func handleAppSettingsGet(w http.ResponseWriter, r *http.Request) {
	st := core.LoadSettings()
	data := appSettingsControls(st)
	maps.Copy(data, map[string]any{
		"code":                          200,
		"http_port":                     st.HttpPort,
		"active_port":                   activeHttpPort,
		"configured_port":               st.HttpPort,
		"is_fallback":                   isFallbackPort,
		"fallback_reason":               portFallbackReason,
		"default_browser":               core.GetDefaultBrowserName(),
		"theme_mode":                    st.GetThemeMode(),
		"remote_filter_colors":          st.RemoteFilterColors,
		"remote_filter_enabled":         st.RemoteFilterEnabled,
		"dismissed_watch_party_notices": st.DismissedWatchPartyNotices,
		"dismissed_beta_notices":        st.DismissedBetaNotices,
		"obs_connect_intro_hidden":      st.OBSConnectIntroHidden,
		"obs_connect_intro_snoozed":     obsConnectIntroSnoozed.Load(),
		"collapsed_category_sections":   st.CollapsedCategorySections,
		"overlay_source_columns":        st.OverlaySourceColumns,
	})
	respondOK(w, data)
}

var (
	dockEventsMu     sync.Mutex
	dockEventSubs    = make(map[chan dockEvent]bool) // true for same-origin remote feed subscribers
	serverInstanceID = fmt.Sprintf("%d", time.Now().UnixNano())
)

type dockEvent struct {
	name    string
	data    string
	current func() bool // Recheck private feed events after queueing, just before writing.
}

func broadcastDockEvent(name, data string) {
	sendDockEvent(dockEvent{name: name, data: data})
}

func sendDockEvent(event dockEvent) {
	dockEventsMu.Lock()
	for ch, withRemote := range dockEventSubs {
		if (event.name == "remote-feed" || event.name == "chat-policy") && !withRemote {
			continue
		}
		select {
		case ch <- event:
		default:
		}
	}
	dockEventsMu.Unlock()
}

// handleDockEvents streams settings updates over the existing /events/theme connection.
func handleDockEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	withRemote := remoteFeedEnabled(r)
	ch := make(chan dockEvent, 32)
	dockEventsMu.Lock()
	dockEventSubs[ch] = withRemote
	dockEventsMu.Unlock()
	defer func() {
		dockEventsMu.Lock()
		delete(dockEventSubs, ch)
		dockEventsMu.Unlock()
	}()

	if withRemote {
		defer subscribeRemoteFeed()()
	}

	writeSSE := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		flusher.Flush()
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}

	current := core.LoadSettings().GetThemeMode()
	if !writeSSE("retry: 5000\nid: %s\nevent: theme\ndata: %s\n\n", serverInstanceID, current) {
		return
	}

	keepAlive := time.NewTicker(30 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-ch:
			if (event.name == "remote-feed" && event.current == nil) || (event.current != nil && !event.current()) {
				continue
			}
			if !writeSSE("event: %s\ndata: %s\n\n", event.name, event.data) {
				return
			}
		case <-keepAlive.C:
			if !writeSSE(": ping\n\n") {
				return
			}
		}
	}
}

// 부분 설정(JSON map)을 기존 설정에 안전하게 머지하고 %LOCALAPPDATA%\ChzzkObsDock\settings.json에 즉시 디스크 영속화
var dockSettingsPatchMu sync.Mutex

func handleAppSettingsPut(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if !bindJSON(w, r, &patch) {
		return
	}
	if len(patch) == 1 && patch["obs_connect_intro_snoozed"] == true {
		obsConnectIntroSnoozed.Store(true)
		respondOK(w, map[string]any{"code": 200})
		return
	}
	dockSettingsPatchMu.Lock()
	defer dockSettingsPatchMu.Unlock()
	themeUpdated := false
	var channel core.UpdateChannel
	if raw, exists := patch["update_channel"]; exists {
		value, _ := raw.(string)
		channel = core.UpdateChannel(value)
		if !channel.Valid() {
			respondErr(w, http.StatusBadRequest, "업데이트 채널을 올바르게 선택해 주세요.")
			return
		}
	}
	watchdog, watchdogChanged := 0, false
	if raw, exists := patch["watchdog_timeout_sec"]; exists {
		v, ok := raw.(float64)
		if !ok || !(v == -1 || v == 0 || (v >= 5 && v <= 86400 && v == float64(int(v)))) {
			respondErr(w, http.StatusBadRequest, "OBS 종료 대기 시간은 -1, 0 또는 5~86400 사이의 정수여야 합니다.")
			return
		}
		watchdog, watchdogChanged = int(v), true
	}
	st, err := core.UpdateSettings(func(st *core.AppSettings) error {
		if v, ok := patch["font_scale"].(float64); ok && v > 0 {
			st.SetFontScale(v)
		}
		if v, ok := patch["theme_mode"].(string); ok {
			st.SetThemeMode(v)
			themeUpdated = true
		}
		if v, ok := patch["donation_banner"].(bool); ok {
			st.DonationBanner = &v
		}
		if v, ok := patch["remote_card_pulse"].(bool); ok {
			st.RemoteCardPulse = &v
		}
		if v, ok := patch["show_category_stats"].(bool); ok {
			st.ShowCategoryStats = v
		}
		if v, ok := patch["split_stream_options"].(bool); ok {
			st.SplitStreamOptions = v
		}
		if hints, ok := patch["dismissed_chat_hints"].(map[string]any); ok {
			seen := make(map[string]bool, 3)
			for _, key := range []string{"mode", "rules", "words"} {
				if st.DismissedChatHints[key] || hints[key] == true {
					seen[key] = true
				}
			}
			st.DismissedChatHints = seen
		}
		if v, ok := patch["show_viewer_count"].(bool); ok {
			st.SetShowViewerCount(v)
		}
		if v, ok := patch["auto_check_update"].(bool); ok {
			st.SetAutoCheckUpdate(v)
		}
		if channel.Valid() {
			st.SetUpdateChannel(channel)
		} else if v, ok := patch["enable_beta_updates"].(bool); ok {
			st.SetEnableBetaUpdates(v)
		}
		if v, ok := patch["enable_gpu"].(bool); ok {
			st.SetEnableGPU(v)
		}
		if v, ok := patch["external_browser_guard"].(bool); ok {
			st.SetExternalBrowserGuard(v)
		}
		if v, ok := patch["popup_on_start"].(bool); ok {
			st.SetPopupOnStart(v)
		}
		if v, ok := patch["notify_on_startup"].(bool); ok {
			st.SetNotifyOnStartup(v)
		}
		if v, ok := patch["notify_on_shutdown"].(bool); ok {
			st.SetNotifyOnShutdown(v)
		}
		if watchdogChanged {
			st.WatchdogTimeoutSec = watchdog
			st.WatchdogDisabled = (watchdog == -1)
		}
		if v, ok := patch["skip_update_version"].(string); ok {
			st.SetSkipUpdateVersion(v)
		}
		if rawColors, exists := patch["remote_filter_colors"]; exists {
			st.RemoteFilterColors = sanitizeRemoteFilterColors(rawColors)
		}
		if rawEnabled, exists := patch["remote_filter_enabled"]; exists {
			st.RemoteFilterEnabled = sanitizeRemoteFilterEnabled(rawEnabled)
		}
		if rawDismissed, exists := patch["dismissed_watch_party_notices"]; exists {
			st.DismissedWatchPartyNotices = sanitizeBoolFlagMap(rawDismissed)
		}
		if v, ok := patch["obs_connect_intro_hidden"].(bool); ok {
			st.OBSConnectIntroHidden = v
		}
		if rawBeta, exists := patch["dismissed_beta_notices"]; exists {
			st.DismissedBetaNotices = sanitizeBoolFlagMap(rawBeta)
		}
		if rawCat, exists := patch["collapsed_category_sections"]; exists {
			st.CollapsedCategorySections = sanitizeBoolFlagMap(rawCat)
		}
		if v, ok := patch["overlay_source_columns"].(float64); ok && (int(v) == 1 || int(v) == 2) {
			st.OverlaySourceColumns = int(v)
		}
		return nil
	})
	if err != nil {
		core.LogError("[Settings] 설정 저장 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "설정 저장에 실패했습니다.")
		return
	}
	if watchdogChanged {
		core.SetWatchdogTimeoutSec(st.WatchdogTimeoutSec)
	}
	if themeUpdated {
		broadcastDockEvent("theme", st.GetThemeMode())
	}
	changedControls := appSettingsControls(st)
	_, channelChanged := patch["update_channel"]
	_, legacyChanged := patch["enable_beta_updates"].(bool)
	maps.DeleteFunc(changedControls, func(field string, _ any) bool {
		if field == "update_channel" || field == "enable_beta_updates" {
			return !channelChanged && !legacyChanged
		}
		_, present := patch[field]
		return !present
	})
	if len(changedControls) > 0 {
		if b, err := json.Marshal(changedControls); err == nil {
			broadcastDockEvent("app-settings", string(b))
		}
	}
	respondOK(w, map[string]any{"code": 200, "message": "설정이 성공적으로 저장되었습니다.", "settings": st})
}

var (
	hexColorPattern       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	validRemoteFilterKeys = map[string]bool{"FOLLOW": true, "SUB": true, "DONATION": true, "AD": true, "SHOP": true}
)

func sanitizeRemoteFilterColors(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]string, len(m))
	for k, v := range m {
		if !validRemoteFilterKeys[k] {
			continue
		}
		if s, ok := v.(string); ok && hexColorPattern.MatchString(s) {
			cleaned[k] = strings.ToUpper(s)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func sanitizeRemoteFilterEnabled(raw any) map[string]bool {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]bool, len(m))
	for k, v := range m {
		if !validRemoteFilterKeys[k] {
			continue
		}
		if b, ok := v.(bool); ok {
			cleaned[k] = b
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

var validNoticeIndexPattern = regexp.MustCompile(`^[0-9a-zA-Z_-]{1,32}$`)

func sanitizeBoolFlagMap(raw any) map[string]bool {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]bool, len(m))
	for k, v := range m {
		if !validNoticeIndexPattern.MatchString(k) {
			continue
		}
		if b, ok := v.(bool); ok && b {
			cleaned[k] = true
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

// --- [OBS 연동 & 업데이트 핸들러] ---

func handleObsBitrateTarget(w http.ResponseWriter, r *http.Request) {
	profile := r.URL.Query().Get("profile")
	respondOK(w, core.GetObsBitrateTargets(profile))
}

// OBS reads may start at the same time from several panels. Share only the
// in-progress read; requests after it finishes and all write paths recheck.
type obsReadJob[T any] struct {
	done  chan struct{}
	value T
}

type obsReadGate[T any] struct {
	mu   sync.Mutex
	jobs map[string]*obsReadJob[T]
}

func (g *obsReadGate[T]) read(ctx context.Context, key string, probe func() T) (T, bool) {
	g.mu.Lock()
	if g.jobs == nil {
		g.jobs = make(map[string]*obsReadJob[T])
	}
	if job := g.jobs[key]; job != nil {
		g.mu.Unlock()
		select {
		case <-job.done:
			return job.value, true
		case <-ctx.Done():
			var zero T
			return zero, false
		}
	}
	job := &obsReadJob[T]{done: make(chan struct{})}
	g.jobs[key] = job
	g.mu.Unlock()
	job.value = probe()
	g.mu.Lock()
	delete(g.jobs, key)
	close(job.done)
	g.mu.Unlock()
	return job.value, true
}

var obsDiagReads obsReadGate[core.ObsWsDiagnosis]

func handleObsWsDiagnosis(w http.ResponseWriter, r *http.Request) {
	dir := core.LoadSettings().ObsScriptsDir
	if result, ok := obsDiagReads.read(r.Context(), dir, core.DiagnoseObsWebSocket); ok {
		respondOK(w, result)
	}
}

func handleClipboardImage(w http.ResponseWriter, r *http.Request) {
	data, mime, err := core.GetClipboardImageBytes()
	if err != nil || len(data) == 0 {
		http.Error(w, "no image in clipboard", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

var (
	updateShutdownFn     = exitApp
	obsPluginMu          sync.Mutex
	selectedOBSPluginDir atomic.Pointer[string]
	obsStatusReads       obsReadGate[map[string]any]
	obsStatusGeneration  atomic.Uint64
)

func obsDraftRoot() string {
	if draft := selectedOBSPluginDir.Load(); draft != nil {
		return *draft
	}
	return ""
}

func currentOBSRoot() string { return resolveOBSRoot(core.LoadSettings().ObsScriptsDir) }

func resolveOBSRoot(savedDir string) string {
	if saved := core.ResolveExistingOBSRoot(savedDir); saved != "" {
		return saved
	}
	root, _ := core.DetectOBSRoot()
	return root
}

func obsPluginStatus(root string) map[string]any {
	return map[string]any{
		"code":     200,
		"detected": root != "",
		"path":     root,
		"plugin":   core.OBSPluginFor(root),
	}
}

func respondOBSPluginStatus(w http.ResponseWriter, root string) {
	respondOK(w, obsPluginStatus(root))
}

func handleOBSPluginStatus(w http.ResponseWriter, r *http.Request) {
	draft, saved := obsDraftRoot(), core.LoadSettings().ObsScriptsDir
	key := strconv.FormatUint(obsStatusGeneration.Load(), 10) + "\x00" + draft + "\x00" + saved
	if status, ok := obsStatusReads.read(r.Context(), key, func() map[string]any {
		if draft != "" {
			return obsPluginStatus(draft)
		}
		return obsPluginStatus(resolveOBSRoot(saved))
	}); ok {
		respondOK(w, status)
	}
}

func handleOBSAutoStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir     string `json:"custom_dir"`
		Enabled *bool  `json:"enabled"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	obsPluginMu.Lock()
	defer obsPluginMu.Unlock()
	if req.Enabled == nil || req.Dir == "" || (req.Dir != obsDraftRoot() && req.Dir != currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if err := core.SetOBSAutoStart(req.Dir, *req.Enabled); err != nil {
		respondErr(w, http.StatusConflict, "자동 시작을 변경하지 못했어요.")
		return
	}
	obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func handleLinkOBSPlugin(w http.ResponseWriter, r *http.Request) {
	var req core.OBSPluginRequest
	if !bindJSON(w, r, &req) {
		return
	}
	// 사용자가 Windows 권한 요청에 응답하는 동안 기본 15초 제한을 연장합니다.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(190 * time.Second))
	obsPluginMu.Lock()
	defer obsPluginMu.Unlock()
	if req.Dir == "" || (req.Dir != obsDraftRoot() && req.Dir != currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "설정에서 OBS 폴더를 다시 선택해 주세요.")
		return
	}
	p := core.OBSPluginFor(req.Dir)
	if p == nil || !p.Supported || p.InstallBlocked || p.Portable != req.Portable {
		respondErr(w, http.StatusConflict, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if collections := core.OBSLegacyRegistrations(req.Dir, p.Portable); len(collections) > 0 {
		sendJSON(w, map[string]any{"code": http.StatusConflict, "legacy_collections": collections}, http.StatusConflict)
		return
	}
	if req.CheckOnly {
		respondOK(w, map[string]any{"code": http.StatusOK})
		return
	}
	if err := core.LinkOBSPlugin(req); err != nil {
		sendJSON(w, map[string]any{
			"code":               http.StatusConflict,
			"message":            err.Error(),
			"approval_cancelled": errors.Is(err, core.ErrOBSApprovalCancelled),
			"obs_running":        errors.Is(err, core.ErrOBSRunning),
		}, http.StatusConflict)
		return
	}
	if _, err := core.UpdateSettings(func(st *core.AppSettings) error { st.ObsScriptsDir = req.Dir; return nil }); err != nil {
		respondErr(w, http.StatusInternalServerError, "연결했지만 OBS 폴더를 저장하지 못했어요. 설정을 확인하세요.")
		return
	}
	selectedOBSPluginDir.Store(nil)
	obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func handleBrowseObsFolder(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(190 * time.Second))
	selected, err := core.BrowseForObsFolder("OBS 폴더 선택")
	if err != nil {
		core.LogError("[OBS] [%s] 선택한 폴더 경로를 읽지 못했습니다.", core.ErrSysObsFolderReadFailed)
		sendJSON(w, map[string]any{
			"code":       http.StatusInternalServerError,
			"error_code": core.ErrSysObsFolderReadFailed,
			"message":    fmt.Sprintf("선택한 폴더 경로를 읽지 못했습니다. 다시 선택해 주세요. (오류 코드: %s)", core.ErrSysObsFolderReadFailed),
		}, http.StatusInternalServerError)
		return
	}
	if selected == "" {
		respondOK(w, map[string]any{"code": 200, "cancelled": true})
		return
	}
	resolved := core.ResolveExistingOBSRoot(selected)
	if resolved == "" {
		respondErr(w, http.StatusBadRequest, "OBS를 찾지 못했어요. OBS 폴더를 다시 선택해 주세요.")
		return
	}
	obsPluginMu.Lock()
	selectedOBSPluginDir.Store(&resolved)
	obsStatusGeneration.Add(1)
	obsPluginMu.Unlock()
	respondOBSPluginStatus(w, resolved)
}

func handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true"
	info, err := core.CheckForUpdate(runtimeAppVersion, force)
	if err != nil {
		core.LogWarn("[Updater] 업데이트 확인 실패: %v", err)
		respondOK(w, map[string]any{"code": 500, "message": "업데이트 정보를 확인할 수 없습니다."})
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info})
}

func handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	progress := core.GetUpdateProgress()
	respondOK(w, map[string]any{
		"code":     200,
		"version":  runtimeAppVersion,
		"progress": progress,
	})
}

func handleExecuteUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := core.CheckForUpdate(runtimeAppVersion, true)
	if err != nil || info == nil {
		respondErr(w, http.StatusBadGateway, "최신 버전을 확인하지 못했습니다. 다시 시도하세요.")
		return
	}
	if !info.HasUpdate {
		respondOK(w, map[string]any{"code": 200, "info": info})
		return
	}
	if r.Header.Get("X-Update-Version") != info.LatestVersion || r.Header.Get("X-Update-Channel") != string(info.Channel) {
		sendJSON(w, map[string]any{"code": 409, "info": info, "message": "업데이트 대상이 변경되었습니다. 새 버전을 확인한 뒤 다시 선택해 주세요."}, http.StatusConflict)
		return
	}
	if err := core.ExecuteUpdate(*info, updateShutdownFn); err != nil {
		core.LogError("[Updater] 업데이트 실행 실패: %v", err)
		respondErr(w, http.StatusBadRequest, err.Error())
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info, "message": "업데이트 다운로드를 시작했습니다."})
}

func sendNoCacheBytes(w http.ResponseWriter, content []byte, contentType string) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	sendBytes(w, content, http.StatusOK, contentType)
}

func serveDockPage(w http.ResponseWriter, content []byte) {
	core.SetDockSessionCookie(w)
	w.Header().Set("Content-Security-Policy", mainDockCSP)
	sendNoCacheBytes(w, content, "text/html; charset=utf-8")
}

func handleIndexHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, getRenderedHTML())
}

func handleStatsHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, embeddedStatsHTML)
}

func handleMiniHtml(w http.ResponseWriter, r *http.Request) {
	serveDockPage(w, embeddedMiniHTML)
}

func handleAppIconPNG(w http.ResponseWriter, r *http.Request) {
	sendBytes(w, embeddedAppIconPNG, http.StatusOK, "image/png")
}

func handleStaticUI(w http.ResponseWriter, r *http.Request) {
	relPath := strings.TrimPrefix(r.URL.Path, "/ui/")
	if strings.Contains(relPath, "..") {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	cleanRel := filepath.Clean(relPath)
	if cleanRel == "." || cleanRel == "/" {
		http.NotFound(w, r)
		return
	}

	slashPath := "ui/" + filepath.ToSlash(cleanRel)
	if data, err := fs.ReadFile(embeddedUI, slashPath); err == nil {
		if slashPath == "ui/main-dock/index.html" {
			data = getRenderedHTML()
		}
		if strings.EqualFold(filepath.Ext(cleanRel), ".html") {
			core.SetDockSessionCookie(w)
			w.Header().Set("Content-Security-Policy", mainDockCSP)
		}
		sendStaticAsset(w, cleanRel, data)
		return
	}

	http.NotFound(w, r)
}

func sendStaticAsset(w http.ResponseWriter, path string, data []byte) {
	ctype := mime.TypeByExtension(filepath.Ext(path))
	if ctype == "" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".css":
			ctype = "text/css; charset=utf-8"
		case ".js":
			ctype = "application/javascript; charset=utf-8"
		case ".html":
			ctype = "text/html; charset=utf-8"
		case ".json":
			ctype = "application/json; charset=utf-8"
		case ".png":
			ctype = "image/png"
		case ".svg":
			ctype = "image/svg+xml"
		default:
			ctype = "application/octet-stream"
		}
	}
	sendNoCacheBytes(w, data, ctype)
}

func openPartyDonationScope(w http.ResponseWriter, r *http.Request, channel string, partyNo int64) (*core.PartyDonationScope, context.CancelFunc, bool) {
	if partyNo <= 0 || !channelIdRegex.MatchString(channel) {
		respondErr(w, http.StatusBadRequest, "파티 정보를 확인할 수 없습니다.")
		return nil, nil, false
	}
	cid, ok := requireChannelID(w, r)
	if !ok {
		return nil, nil, false
	}
	if cid != channel {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	request, current := partySession(cid)
	return core.NewPartyDonationScope(ctx, cid, partyNo, current, channelIdRegex.MatchString, request), cancel, true
}

func writePartyDonationResponse(w http.ResponseWriter, result any, failure *core.PartyDonationError) {
	if failure == nil {
		respondOK(w, result)
		return
	}
	status := http.StatusConflict
	switch failure.Kind {
	case core.PartyDonationInvalid:
		status = http.StatusBadRequest
	case core.PartyDonationUpstream:
		status = http.StatusBadGateway
	}
	respondErr(w, status, failure.Message)
}

func handleNativePartyDonationStatus(w http.ResponseWriter, r *http.Request) {
	partyNo, _ := strconv.ParseInt(r.URL.Query().Get("partyNo"), 10, 64)
	scope, cancel, ok := openPartyDonationScope(w, r, r.URL.Query().Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Status()
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel  string                  `json:"channelId"`
		PartyNo  int64                   `json:"partyNo"`
		Settings core.PartyDonationStart `json:"settings"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Start(req.Settings)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel   string `json:"channelId"`
		PartyNo   int64  `json:"partyNo"`
		SettingNo int64  `json:"partyDonationSettingNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if req.SettingNo <= 0 {
		respondErr(w, http.StatusBadRequest, "종료할 파티 후원을 확인할 수 없습니다.")
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Finish(req.SettingNo)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationQuote(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	partyNo, _ := strconv.ParseInt(q.Get("partyNo"), 10, 64)
	settingNo, _ := strconv.ParseInt(q.Get("partyDonationSettingNo"), 10, 64)
	scope, cancel, ok := openPartyDonationScope(w, r, q.Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Quote(settingNo)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationPreview(w http.ResponseWriter, r *http.Request) {
	var req core.PartyDonationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Preview(req)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationResult(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	partyNo, _ := strconv.ParseInt(q.Get("partyNo"), 10, 64)
	settingNo, _ := strconv.ParseInt(q.Get("partyDonationSettingNo"), 10, 64)
	scope, cancel, ok := openPartyDonationScope(w, r, q.Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Result(settingNo)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationConfirm(w http.ResponseWriter, r *http.Request) {
	var req core.PartyDonationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	if len(req.Digest) != 64 {
		respondErr(w, http.StatusBadRequest, "최종 분배 금액을 먼저 확인해 주세요.")
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Confirm(req)
	writePartyDonationResponse(w, result, failure)
}
