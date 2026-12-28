package app

import (
	"chzzk-dock/core"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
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
