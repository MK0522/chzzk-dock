package app

import (
	"chzzk-dock/internal/core"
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

func (s *Server) buildRouter() http.Handler {
	mux := http.NewServeMux()
	if s.deckBridge != nil {
		mux.Handle("POST /streamdeck/v1", s.deckBridge)
	}

	// 공통 미들웨어 가드 (보안 헤더, CORS, API 인증)
	wrapMode := func(pattern string, handler http.HandlerFunc, mode routeAuthMode) {
		handler = core.WithRemoteDiagnostics(pattern, handler)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !core.CheckSecurity(w, r) {
				return
			}
			s.setCORSHeaders(w, r)
			activePort := s.Port()
			switch mode {
			case routeAuthBrowserAPI:
				if !core.CheckBrowserApiAuth(w, r, activePort) {
					return
				}
			case routeAuthSSE:
				if !core.CheckSSEAuth(w, r, activePort) {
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
					if !core.CheckOriginAndFetchSite(w, r, activePort) || !core.CheckSessionCookie(w, r) {
						return
					}
				}
			case routeAuthCollabPublicView:
				if !core.CheckApiAuth(w, r) {
					return
				}
				if r.Header.Get(core.CollabViewerTokenHeader) != "" {
					if !s.nativeCollabViewerAllowed(w, r) {
						return
					}
				} else if !core.CheckOriginAndFetchSite(w, r, activePort) || !core.CheckSessionCookie(w, r) {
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
	wrap("GET /config", s.handleConfig, true)
	wrap("GET /sessions", s.handleSessions, true)
	wrap("GET /login-webview", s.handleLoginWebview, true)
	wrap("GET /login-wait", s.handleLoginWait, true)
	wrap("POST /logout", s.handleLogout, true)
	wrap("POST /switch-session", s.handleSwitchSession, true)
	wrap("POST /remove-session", s.handleRemoveSession, true)

	// 방송 설정 & 프리셋 & 썸네일 라우트
	wrap("GET /broadcast-presets", s.handleGetBroadcastPresets, true)
	wrap("POST /save-broadcast-presets", s.handleSaveBroadcastPresets, true)
	wrap("GET /category-favorites", s.handleGetCategoryFavorites, true)
	wrap("POST /save-category-favorites", s.handleSaveCategoryFavorites, true)
	wrap("POST /upload-thumbnail", s.handleUploadThumbnail, true)

	// 시스템 설정 & 윈도우 웹뷰 제어 라우트
	wrap("GET /open-browser", s.handleOpenBrowser, true)
	wrap("GET /remote-webview", s.handleRemoteWebview, true)
	wrap("GET /custom-remote-webview", s.handleCustomRemoteWebview, true)
	wrap("GET /chat-webview", s.handleChatWebview, true)
	wrap("POST /collab-chat-webview", collabChatLocal(s.handleCollabChatWebview), true)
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
	wrap("POST /collab-chat/roster", collabChatLocal(s.handleCollabChatRoster), true)
	wrap("GET /collab-chat/roster", collabChatLocal(s.handleCollabChatRoster), true)
	wrapMode("PUT /collab-chat/public-view", collabChatLocal(s.handlePublicCollabView), routeAuthCollabPublicView)
	wrapMode("GET /collab-chat/public-view", collabChatLocal(s.handlePublicCollabView), routeAuthCollabPublicView)
	wrapMode("GET "+core.CollabViewerStreamPath, collabChatLocal(s.handleViewerStream), routeAuthHeaderOnly)
	wrapMode("POST "+core.CollabViewerSelectionPath, collabChatLocal(s.handleViewerSelection), routeAuthHeaderOnly)
	wrapMode("GET "+core.CollabRosterNoticePath, collabChatLocal(s.handleCollabRosterNotices), routeAuthHeaderOnly)
	wrap("GET /collab-chat/search", collabChatLocal(s.handleCollabChatSearch), true)
	wrap("GET /collab-chat/settings", collabChatLocal(s.handleCollabChatSettings), true)
	wrap("PUT /collab-chat/settings", collabChatLocal(s.handleCollabChatSettings), true)
	wrap("PUT /collab-chat/preview", collabChatLocal(s.handleCollabChatPreview), true)
	wrap("DELETE /collab-chat/preview", collabChatLocal(s.handleCollabChatPreview), true)
	wrap("GET /overlay-layers", s.handleOverlayLayers, true)
	wrap("PUT /overlay-layers", s.handleOverlayLayers, true)
	wrap("POST /overlay-layers/action", s.handleOverlayAction, true)
	wrap("GET /overlay-shortcut", s.handleOverlayShortcut, true)
	wrap("PUT /overlay-shortcut", s.handleOverlayShortcut, true)
	wrap("GET /ad-postpone-shortcut", s.handleAdPostponeShortcut, true)
	wrap("PUT /ad-postpone-shortcut", s.handleAdPostponeShortcut, true)
	wrap("POST /check-port", s.handleCheckPort, true)
	wrap("POST /save-port", s.handleSavePort, true)
	wrap("GET /app-settings", s.handleAppSettingsGet, true)
	wrap("PUT /app-settings", s.handleAppSettingsPut, true)
	wrapMode("GET /events/theme", s.handleDockEvents, routeAuthSSE)
	wrap("GET /dock-ui", s.handleDockUI, true)
	wrap("POST /dock-ui", s.handleDockUI, true)

	// OBS 연동 & 업데이트 라우트
	wrapMode("GET /obs-plugin/ready", func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() {
			respondErr(w, http.StatusForbidden, "Local access only.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "CHZZK-DOCK/1 %d %d\n", os.Getpid(), s.Port())
	}, routeAuthHeaderOnly)
	wrapMode("POST /obs-plugin/thumbnail/{step}", s.handleOBSPluginThumbnail, routeAuthOBSThumbnail)
	wrap("GET /obs-plugin/status", s.handleOBSPluginStatus, true)
	wrap("POST /browse-obs-folder", s.handleBrowseObsFolder, true)
	wrap("POST /obs-plugin/link", s.handleLinkOBSPlugin, true)
	wrap("POST /obs-plugin/auto-start", s.handleOBSAutoStart, true)
	wrap("GET /check-update", s.handleCheckUpdate, true)
	wrap("GET /update-status", s.handleUpdateStatus, true)
	wrap("POST /execute-update", s.handleExecuteUpdate, true)
	wrap("GET /api/disk-total", s.handleDiskTotal, true)
	wrap("GET /api/open-folder", s.handleOpenFolder, true)
	wrap("GET /api/obs-bitrate-target", s.handleObsBitrateTarget, true)
	wrap("GET /api/obs-ws-diagnosis", s.handleObsWsDiagnosis, true)
	wrap("GET /api/clipboard-image", s.handleClipboardImage, true)

	// 치지직 채널 설정
	wrap("GET /chzzkdock/chat-mode", s.handleChzzkChatModeGet, true)
	wrap("PUT /chzzkdock/chat-mode/emoji", s.handleChzzkChatEmojiPut, true)
	wrap("PUT /chzzkdock/chat-mode/slow", s.handleChzzkChatSlowPut, true)

	wrap("GET /chzzkdock/donations", s.handleChzzkDonationsGet, true)
	wrap("GET /chzzkdock/fever-time/setting", s.handleFeverSetting, true)
	wrap("PUT /chzzkdock/fever-time/setting", s.handleFeverSetting, true)
	wrap("GET /chzzkdock/fever-time/section", s.handleFeverSection, true)
	wrap("GET /chzzkdock/fever-time/alert", s.handleFeverAlert, true)
	wrap("PATCH /chzzkdock/fever-time/alert", s.handleFeverAlert, true)
	wrap("PUT /chzzkdock/donations/chat", s.handleChzzkDonationToggle("chat"), true)
	wrap("PUT /chzzkdock/donations/video", s.handleChzzkDonationToggle("video"), true)
	wrap("PUT /chzzkdock/donations/mission", s.handleChzzkDonationToggle("mission"), true)
	wrap("PUT /chzzkdock/donations/subscription", s.handleChzzkDonationToggle("subscription"), true)
	wrap("GET /chzzkdock/donations/details", s.handleChzzkDonationDetailsGet, true)
	wrap("PUT /chzzkdock/donations/details/chat", s.handleChzzkDonationDetailChatPut, true)
	wrap("PUT /chzzkdock/donations/details/video", s.handleChzzkDonationDetailVideoPut, true)
	wrap("PUT /chzzkdock/donations/details/mission", s.handleChzzkDonationDetailMissionPut, true)
	wrap("PATCH /chzzkdock/donations/details/subscription", s.handleChzzkDonationDetailSubscriptionPatch, true)
	wrap("POST /chzzkdock/donations/test", s.handleChzzkDonationTestPost, true)

	wrap("GET /chzzkdock/streaming-urls", s.handleChzzkStreamingUrlsGet, true)
	wrap("PUT /chzzkdock/streamkey", s.handleChzzkStreamKeyPut, true)
	wrap("GET /chzzkdock/revenue/summary", s.handleChzzkRevenueSummaryGet, true)
	wrap("GET /chzzkdock/profile", s.handleChzzkProfileGet, true) // 치지직 쿠키 불필요 (공개 프로필)
	wrap("GET /chzzkdock/mypage", s.handleChzzkMyPageGet, true)
	wrap("GET /chzzkdock/live-status", s.handleChzzkLiveStatusGet, true) // 치지직 쿠키 불필요 (공개 라이브 상태)
	wrap("GET /chzzkdock/user-status", s.handleChzzkUserStatusGet, true)
	wrap("GET /chzzkdock/session/bootstrap", s.handleChzzkSessionBootstrap, true)
	wrap("GET /chzzkdock/chat-rule", s.handleChzzkChatRuleGet, true)
	wrap("PUT /chzzkdock/chat-rule", s.handleChzzkChatRulePut, true)
	wrap("GET /chzzkdock/chat-rules", s.handleChatPolicy(chatGuidelines), true)
	wrap("PUT /chzzkdock/chat-rules", s.handleChatPolicy(chatGuidelines), true)
	wrap("GET /chzzkdock/prohibit-words", s.handleChatPolicy(chatWords), true)
	wrap("POST /chzzkdock/prohibit-words", s.handleChatPolicy(chatWords), true)
	wrap("PUT /chzzkdock/prohibit-words/{id}", s.handleChatPolicy(chatWords), true)
	wrap("DELETE /chzzkdock/prohibit-words/{id}", s.handleChatPolicy(chatWords), true)
	wrap("DELETE /chzzkdock/prohibit-words", s.handleChatPolicy(chatWords), true)
	wrap("GET /chzzkdock/broadcast", s.handleChzzkBroadcastGet, true)
	wrap("PUT /chzzkdock/broadcast", s.handleChzzkBroadcastPut, true)
	wrap("PUT /chzzkdock/donation-board", s.handleDonationBoardPut, true)
	wrap("GET /chzzkdock/categories/search", s.handleChzzkCategoriesSearchGet, true)           // 치지직 쿠키 불필요 (공개 검색)
	wrap("GET /chzzkdock/categories/recommended", s.handleChzzkCategoriesRecommendedGet, true) // 치지직 쿠키 불필요 (공개 추천)
	wrap("GET /chzzkdock/categories/stats", s.handleChzzkCategoriesStatsGet, true)             // 치지직 쿠키 불필요 (공개 통계)
	wrap("GET /chzzkdock/drops/campaigns", s.handleChzzkDropsCampaignsGet, true)
	wrap("GET /chzzkdock/drops/match", s.handleChzzkDropsMatchGet, true) // 치지직 쿠키 불필요 (공개 드롭스)
	wrap("GET /chzzkdock/watch-parties", s.handleChzzkWatchPartiesGet, true)

	// 리모컨 · 파티 · 채널 열기
	wrap("POST /chzzkdock/remote/diagnostic", core.HandleRemoteDiagnostic, true)
	wrap("GET /chzzkdock/remote/state", s.handleChzzkRemoteStateGet, true)
	wrap("GET /chzzkdock/remote/feeds", s.handleChzzkRemoteFeedsGet, true)
	wrap("PUT /chzzkdock/remote/pause", s.handleChzzkRemotePausePut, true)
	wrap("PATCH /chzzkdock/remote/volume", s.handleChzzkRemoteVolumePatch, true)
	wrap("POST /chzzkdock/remote/command", s.handleChzzkRemoteCommandPost, true)
	wrap("GET /chzzkdock/ad-timeline", s.handleChzzkAdTimelineGet, true)
	wrap("GET /chzzkdock/ad-hud/pending-preview", s.handleChzzkAdHudPendingPreviewGet, true)
	wrap("POST /chzzkdock/remote/ad/postpone", s.handleChzzkRemoteAdPostponePost, true)
	for _, action := range []string{"approve", "reject", "succeed", "fail"} {
		wrap("PUT /chzzkdock/remote/mission/"+action, s.handleChzzkRemoteMissionPut(action), true)
	}
	wrap("GET /chzzkdock/remote/party", s.handleChzzkRemotePartyGet, true)
	wrap("GET /chzzkdock/remote/party/donation-eligible", s.handleChzzkPartyDonationEligibleGet, true)
	wrap("GET /chzzkdock/remote/party/donation", s.handleNativePartyDonationStatus, true)
	wrap("POST /chzzkdock/remote/party/donation/start", s.handleNativePartyDonationStart, true)
	wrap("POST /chzzkdock/remote/party/donation/finish", s.handleNativePartyDonationFinish, true)
	wrap("GET /chzzkdock/remote/party/donation/quote", s.handleNativePartyDonationQuote, true)
	wrap("POST /chzzkdock/remote/party/donation/preview", s.handleNativePartyDonationPreview, true)
	wrap("POST /chzzkdock/remote/party/donation/confirm", s.handleNativePartyDonationConfirm, true)
	wrap("GET /chzzkdock/remote/party/donation/result", s.handleNativePartyDonationResult, true)
	wrap("POST /chzzkdock/remote/party", s.handleChzzkRemotePartyCreatePost, true)
	wrap("PUT /chzzkdock/remote/party/start", s.handleChzzkRemotePartyStartPut, true)
	wrap("POST /chzzkdock/remote/party/exclude", s.handleChzzkRemotePartyExcludePost, true)
	wrap("PUT /chzzkdock/remote/party/name", s.handleChzzkRemotePartyNamePut, true)
	wrap("PATCH /chzzkdock/remote/party/token", s.handleChzzkRemotePartyTokenPatch, true)
	wrap("POST /chzzkdock/remote/party/join", s.handleChzzkRemotePartyJoinPost, true)
	wrap("POST /chzzkdock/remote/party/leave", s.handleChzzkRemotePartyLeavePost, true)
	wrap("POST /chzzkdock/remote/party/end", s.handleChzzkRemotePartyEndPost, true)
	wrap("POST /chzzkdock/open-channel", s.handleChzzkOpenChannelPost, true)

	// 정적 자산 & 공개 문서 (API Auth 불필요)
	wrap("GET /app-icon.png", s.handleAppIconPNG, false)
	wrap("GET /stats", s.handleStatsHtml, false)
	wrap("GET /stat", s.handleStatsHtml, false)
	wrap("GET /mini", s.handleMiniHtml, false)
	wrap("GET /{$}", s.handleIndexHtml, false)
	wrap("GET /index.html", s.handleIndexHtml, false)
	wrap("GET /ui/", s.handleStaticUI, false)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
