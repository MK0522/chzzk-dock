//go:build windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

// injectUserSessionCookies: 저장된 네이버 인증 쿠키를 도구 웹뷰에 주입
func injectUserSessionCookies(chromium *edge.Chromium) {
	cfg := LoadConfig()
	if cfg.NidAut != "" && cfg.NidSes != "" {
		if cm, err := chromium.GetCookieManager(); err == nil && cm != nil {
			defer cm.Release()
			InjectRemoteCookies(cm, cfg.NidAut, cfg.NidSes)
		}
	}
}

// RunChatWebview: 치지직 실시간 채팅 웹뷰 창 실행
func RunChatWebview(channelId string) {
	runChatWebview(channelId, false, OverlayLayer{})
}

func runChatWebview(channelId string, overlay bool, layer OverlayLayer) {
	if channelId == "" {
		LogWarn("[Chat Webview] 채널을 확인하지 못해 채팅창을 열지 않았습니다.")
		return
	}
	targetUrl := fmt.Sprintf("https://chzzk.naver.com/live/%s/chat", channelId)
	LogInfo("[Chat Webview] 치지직 채팅창 구동 요청 (overlay: %v)", overlay)

	profileDir := filepath.Join(AppDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0700)

	cfg := ToolWebviewConfig{
		Title:          "치지직 채팅 - CHZZK OBS Dock",
		ClassName:      "ChzzkChatWindowClass",
		MutexName:      `Local\ChzzkChatWindowMutex`,
		StateFileName:  "chat_window.json",
		StoragePinKey:  "chzzk_chat_pin_pos",
		DefaultWidth:   440,
		DefaultHeight:  720,
		AlignRight:     false,
		TargetURL:      targetUrl,
		ProfileDir:     profileDir,
		CookieInjector: injectUserSessionCookies,
		PublicCollab:   overlay && layer.ID == "collab-chat",
		ChatOverlay:    overlay,
		OverlayLayer:   layer,
	}
	if overlay {
		cfg.Title = layer.Name
		cfg.ClassName = overlayLayerClass(layer.ID)
		cfg.MutexName = overlayLayerMutex(layer.ID)
		cfg.StateFileName = overlayLayerStateFile(layer.ID)
		if cfg.PublicCollab {
			port, _ := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
			cfg.TargetURL = publicCollabRendererURL(port)
			if cfg.TargetURL == "" {
				return
			}
			cfg.CookieInjector = nil
			cfg.ProfileDir = filepath.Join(AppDataDir(), "collab_renderer_overlay_profile")
		} else {
			configureOverlayLogin(&cfg, layer)
		}
	}
	RunToolWebview(cfg)
}

// RunRemoteWebview: 치지직 공식 리모컨 웹뷰 창 실행
func RunRemoteWebview(channelId string) {
	targetUrl := "https://studio.chzzk.naver.com"
	if channelId != "" {
		targetUrl = fmt.Sprintf("https://studio.chzzk.naver.com/%s/remotecontrol", channelId)
	}
	LogInfo("[Remote Webview] 치지직 리모컨 창 구동 요청 (Channel ID: %s, URL: %s)", channelId, targetUrl)

	profileDir := filepath.Join(AppDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0700)

	RunToolWebview(ToolWebviewConfig{
		Title:          "치지직 리모컨 - CHZZK OBS Dock",
		ClassName:      "ChzzkRemoteWindowClass",
		MutexName:      `Local\ChzzkRemoteWindowMutex`,
		StateFileName:  "remote_window.json",
		StoragePinKey:  "chzzk_remote_pin_pos",
		DefaultWidth:   720,
		DefaultHeight:  880,
		AlignRight:     true,
		TargetURL:      targetUrl,
		ProfileDir:     profileDir,
		CookieInjector: injectUserSessionCookies,
	})
}

// RunCustomRemoteWebview: 커스텀 리모컨 독립 웹뷰 창 실행
func RunCustomRemoteWebview(port int) {
	if port <= 0 {
		port = 8081
	}
	targetUrl := fmt.Sprintf("http://127.0.0.1:%d/?view=remote", port)
	LogInfo("[Custom Remote Webview] 커스텀 리모컨 창 구동 요청 (URL: %s)", targetUrl)

	profileDir := filepath.Join(AppDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0700)

	RunToolWebview(ToolWebviewConfig{
		Title:         "커스텀 리모컨 - CHZZK OBS Dock",
		ClassName:     "ChzzkCustomRemoteWindowClass",
		MutexName:     `Local\ChzzkCustomRemoteWindowMutex`,
		StateFileName: "custom_remote_window.json",
		StoragePinKey: "chzzk_custom_remote_pin_pos",
		DefaultWidth:  420,
		DefaultHeight: 760,
		AlignRight:    true,
		TargetURL:     targetUrl,
		ProfileDir:    profileDir,
	})
}

// BringRemoteWindowToFront: 이미 켜져 있는 리모컨 창을 최상단으로 복원
func BringRemoteWindowToFront() bool {
	return bringWindowByClass("ChzzkRemoteWindowClass")
}

// InjectRemoteCookies: 리모컨/채팅 웹뷰에 네이버 인증 쿠키를 주입
func InjectRemoteCookies(cookieManager *edge.ICoreWebView2CookieManager, aut, ses string) {
	if cookieManager == nil || aut == "" || ses == "" {
		return
	}
	targetDomain := ".naver.com"
	if cookie, err := cookieManager.CreateCookie("NID_AUT", aut, targetDomain, "/"); err == nil && cookie != nil {
		_ = cookie.PutIsSecure(true)
		_ = cookie.PutIsHttpOnly(true)
		_ = cookieManager.AddOrUpdateCookie(cookie)
		cookie.Release()
	}
	if cookie, err := cookieManager.CreateCookie("NID_SES", ses, targetDomain, "/"); err == nil && cookie != nil {
		_ = cookie.PutIsSecure(true)
		_ = cookie.PutIsHttpOnly(true)
		_ = cookieManager.AddOrUpdateCookie(cookie)
		cookie.Release()
	}
}
