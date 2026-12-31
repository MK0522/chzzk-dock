//go:build windows

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

type ToolWebviewConfig struct {
	PublicCollab       bool
	Title              string
	ClassName          string
	MutexName          string
	StateFileName      string
	StoragePinKey      string
	DefaultWidth       int
	DefaultHeight      int
	AlignRight         bool // true: 기본 위치 우측 상단 (리모컨), false: 기본 위치 좌측 상단 (채팅)
	TargetURL          string
	ProfileDir         string
	CookieInjector     func(chromium *edge.Chromium)
	ChatOverlay        bool
	CustomOverlay      bool
	OverlayLayer       OverlayLayer
	AdHudPreviewOnly   bool
	IsolatedLinkViewer bool
}

// RunToolWebview: 치지직 팝업 툴(채팅창, 리모컨 등) 공통 실행 함수
func RunToolWebview(cfg ToolWebviewConfig) {
	var timing func(string)
	if cfg.PublicCollab && CollabTimingEnabled() {
		started := time.Now()
		id := NextCollabTimingID()
		seen := make(map[string]bool)
		timing = func(stage string) {
			if !seen[stage] {
				seen[stage] = true
				LogCollabTiming("window", id, stage, "mark", "ok", time.Since(started), 0)
			}
		}
		timing("child_start")
	}
	timingPainted := false
	if cfg.ChatOverlay {
		// The overlay runs in its own process. Make its initial surface transparent before Embed.
		_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "00000000")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	collabReader := ToolWindow(cfg.ClassName) == CollabChatReaderWindow
	isDeckTool := cfg.ClassName == string(ChatWindow) || cfg.ClassName == string(CustomRemoteWindow) || collabReader
	toolReady := false

	// 1. 단일 인스턴스 Mutex 검사
	mutexNamePtr, _ := syscall.UTF16PtrFromString(cfg.MutexName)
	mutexHandle, _, errCall := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(mutexNamePtr)))
	errno, isErrno := errCall.(syscall.Errno)
	if isErrno && errno == 183 { // ERROR_ALREADY_EXISTS
		LogWarn("[%s] 이미 실행 중인 창이 감지되어 기존 창을 화면 최상단으로 복원합니다.", cfg.Title)
		classNamePtr, _ := syscall.UTF16PtrFromString(cfg.ClassName)
		existingHwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classNamePtr)), 0)
		if existingHwnd != 0 {
			if cfg.ChatOverlay {
				procPostMessageW.Call(existingHwnd, overlayActivateMessage, 0, 0)
			} else if isDeckTool {
				procPostMessageW.Call(existingHwnd, dockToolRaiseMsg, 0, 0)
			} else {
				procShowWindow.Call(existingHwnd, 9 /* SW_RESTORE */)
				activateWindow(existingHwnd)
			}
		}
		if mutexHandle != 0 {
			procCloseHandle.Call(mutexHandle)
		}
		return
	}
	defer func() {
		if mutexHandle != 0 {
			procCloseHandle.Call(mutexHandle)
		}
	}()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(cfg.ClassName)
	windowTitle, _ := syscall.UTF16PtrFromString(cfg.Title)
	hIcon := LoadAppIcon()

	hBrush := uintptr(0)
	if !cfg.ChatOverlay {
		hBrush, _, _ = procCreateSolidBrush.Call(0x00110E0B) // #0B0E11 다크 브러시
		defer func() {
			if hBrush != 0 {
				procDeleteObject.Call(hBrush)
			}
		}()
	}
	minW, minH := 300, 400
	if cfg.ChatOverlay {
		minW, minH = minOverlayWidth, minOverlayHeight
	}
	state := loadToolWindowState(cfg.StateFileName, cfg.DefaultWidth, cfg.DefaultHeight, minW, minH)
	isTopmost := state.Topmost

	var activeHwnd uintptr
	var activeChromium *edge.Chromium
	themeDark := true
	officialChat := !cfg.ChatOverlay && cfg.ClassName == string(ChatWindow) && !cfg.IsolatedLinkViewer
	var toggleTopmost func()
	var setToolTopmost func(bool)
	var closing int32
	// Feed state, navigation state and UI dispatch belong to this Win32 thread.
	type collabReply struct {
		generation                      uint64
		requestedNotice, receivedNotice uint64
		payload                         []byte
		ackSetting                      bool
	}
	var publicCollabPayload atomic.Pointer[collabReply]
	var publicCollabRequest, publicCollabWatch context.CancelFunc
	var requestedRosterNotice, latestRosterNotice uint64
	var collabFeed publicCollabBuffer
	var viewerSources *collabViewerSources
	if cfg.PublicCollab {
		viewerSources = newCollabViewerSources()
	}
	var viewerDrain collabViewerNotifyDrain
	var viewerWake atomic.Bool
	notifyViewer := func() {
		if viewerWake.CompareAndSwap(false, true) {
			procPostMessageW.Call(activeHwnd, publicCollabViewerMsg, 0, 0)
		}
	}
	var collabSync publicCollabWebViewSync
	var collabNavID, collabGeneration uint64
	var collabPage, collabEvalGuard string
	resetCollab := func() {
		if viewerSources != nil {
			viewerSources.stop()
		}
		viewerDrain = collabViewerNotifyDrain{}
		if publicCollabRequest != nil {
			publicCollabRequest()
			publicCollabRequest = nil
		}
		if publicCollabWatch != nil {
			publicCollabWatch()
			publicCollabWatch = nil
		}
		requestedRosterNotice, latestRosterNotice = 0, 0
		collabPage = ""
		collabEvalGuard = ""
		collabFeed = publicCollabBuffer{}
		collabSync = publicCollabWebViewSync{}
	}
	defer resetCollab()
	trustedCollabSource := func(source string) bool {
		return cfg.PublicCollab && source == cfg.TargetURL
	}
	collabPresentation := func(payload []byte, delta publicCollabDelta, ackSetting bool) string {
		if collabPage == "" || activeChromium == nil || atomic.LoadInt32(&closing) != 0 {
			return ""
		}
		// A navigation/account change drops both the buffer and its page cursor.
		// A view request can render only retained rows of this trusted document.
		if delta.View == nil {
			projected := collabFeed.view.update(&collabFeed, delta)
			delta = publicCollabDelta{Page: collabFeed.pageToken, View: projected}
		}
		return collabSync.update(payload, delta, ackSetting)
	}
	evalCollab := func(script string) {
		if script != "" {
			activeChromium.Eval(collabEvalGuard + script + "}})();")
		}
	}
	pushCollab := func(payload []byte, delta publicCollabDelta, ackSetting bool) {
		evalCollab(collabPresentation(payload, delta, ackSetting))
	}
	requestCollab := func(hwnd uintptr, setting string) {
		ctx, cancel := context.WithCancel(context.Background())
		publicCollabRequest = cancel
		generation, requested := collabGeneration, latestRosterNotice
		go func() {
			payload, notice := fetchPublicCollabView(ctx, setting)
			reply := &collabReply{generation: generation, payload: payload, requestedNotice: requested, receivedNotice: notice, ackSetting: setting != ""}
			for ctx.Err() == nil {
				prior := publicCollabPayload.Load()
				if prior != nil && prior.generation > generation {
					return
				}
				if publicCollabPayload.CompareAndSwap(prior, reply) {
					procPostMessageW.Call(hwnd, publicCollabReadyMsg, 0, 0)
					return
				}
			}
		}()
	}
	var overlay *chatOverlayWindow
	if cfg.ChatOverlay {
		globalExclude, _ := LoadOverlayCaptureExclude()
		overlay = &chatOverlayWindow{
			state:                     &state,
			target:                    cfg.TargetURL,
			windowOpacity:             100,
			donationBackgroundOpacity: 100,
			backgroundColor:           0x141517,
			chatScale:                 100,
			stateFileName:             cfg.StateFileName,
			excludeFromCapture:        EffectiveCaptureExcluded(globalExclude, cfg.OverlayLayer),
			isAdHud:                   cfg.OverlayLayer.IsAdHud(),
			hudPreviewOnly:            cfg.AdHudPreviewOnly,
			warmChat:                  cfg.OverlayLayer.ID == "chzzk" && cfg.OverlayLayer.URL == "",
			hudActive:                 cfg.AdHudPreviewOnly,
		}
		if cfg.OverlayLayer.ChatScale != nil {
			overlay.chatScale = min(max(*cfg.OverlayLayer.ChatScale, 100), 170)
		}
		if cfg.OverlayLayer.DonationBackgroundOpacity != nil {
			overlay.donationBackgroundOpacity = min(max(*cfg.OverlayLayer.DonationBackgroundOpacity, 0), 100)
		}
		if cfg.OverlayLayer.WindowOpacity != nil {
			overlay.windowOpacity = min(max(*cfg.OverlayLayer.WindowOpacity, 0), 100)
		}
		if cfg.OverlayLayer.BackgroundOpacity != nil {
			overlay.backgroundOpacity = min(max(*cfg.OverlayLayer.BackgroundOpacity, 0), 100)
		}
	}

	wndProc := func(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
		if cfg.PublicCollab && msg == publicCollabRosterMsg {
			if uint64(wParam) == collabGeneration && collabPage != "" && atomic.LoadInt32(&closing) == 0 {
				latestRosterNotice = max(latestRosterNotice, uint64(lParam))
				if publicCollabRequest == nil && latestRosterNotice > requestedRosterNotice {
					requestCollab(uintptr(hwnd), "")
				}
			}
			return 0
		}
		if cfg.PublicCollab && msg == publicCollabReadyMsg {
			reply := publicCollabPayload.Swap(nil)
			if reply == nil || reply.generation != collabGeneration || collabPage == "" || publicCollabRequest == nil || atomic.LoadInt32(&closing) != 0 {
				return 0
			}
			publicCollabRequest()
			publicCollabRequest = nil
			requestedRosterNotice = max(requestedRosterNotice, reply.requestedNotice, reply.receivedNotice)
			if view, err := activeChromium.GetController().GetCoreWebView2(); err == nil && view != nil {
				defer view.Release()
				if source, err := view.GetSource(); err == nil && trustedCollabSource(source) {
					if len(reply.payload) != 0 {
						if timing != nil {
							timing("roster_received")
						}
						payload, delta := collabFeed.configure(time.Now(), collabPage, reply.payload)
						if payload != nil {
							if delta.Reset {
								viewerDrain = collabViewerNotifyDrain{}
								viewerSources.stop()
							}
							viewerSources.reconcile(&collabFeed, notifyViewer)
						}
						pushCollab(payload, delta, reply.ackSetting)
					}
					if latestRosterNotice > requestedRosterNotice {
						requestCollab(uintptr(hwnd), "")
					}
				}
			}
			return 0
		}
		if cfg.PublicCollab && msg == publicCollabViewerMsg {
			viewerWake.Store(false)
			batch := collabViewerEvalBatch{eval: evalCollab}
			more := viewerDrain.drain(viewerSources.updates, func(update collabViewerUpdate, final bool) {
				source := update.source
				if source == nil || collabPage == "" || activeChromium == nil || atomic.LoadInt32(&closing) != 0 || viewerSources.source[source.channel] != source {
					return
				}
				if source.admitted.Load() {
					viewerSources.releaseSelection(source)
				}
				if update.clear {
					// Only authoritative access/moderation invalidation can revoke old rows.
					if room := collabFeed.rooms[source.channel]; room != nil {
						batch.flush()
						collabFeed.trimRoom(&room.history, 0)
						collabFeed.trimRoom(&room.live, 0)
						pushCollab(nil, collabFeed.project(false), false)
					}
				}
				if len(update.rows) > 0 {
					if timing != nil {
						timing("native_first_rows")
					}
					batch.add(collabPresentation(nil, collabFeed.acceptViewer(time.Now(), update.rows), false))
				}
				if final && (!source.ready || source.offline != update.offline || source.retrying != update.retrying || source.unavailable != update.unavailable || (update.history != "" && source.history != update.history)) {
					batch.flush()
					source.ready, source.offline, source.retrying, source.unavailable = true, update.offline, update.retrying, update.unavailable
					if update.history != "" {
						source.history = update.history
					}
					args, _ := json.Marshal([]any{collabFeed.pageToken, source.channel, false, update.offline, update.retrying, update.unavailable, source.history})
					evalCollab("window.__dockCollabSource?.(..." + string(args) + ");")
				}
			})
			batch.flush()
			if more {
				notifyViewer()
			}
			return 0
		}
		if cfg.PublicCollab && msg == 0x0113 /* WM_TIMER */ && wParam == publicCollabExpiryTimer {
			if collabPage != "" {
				pushCollab(nil, collabFeed.expire(time.Now()), false)
			}
			return 0
		}
		if overlay != nil {
			if handled, result := overlay.handleMessage(uintptr(hwnd), msg, wParam, lParam); handled {
				return result
			}
		}
		switch msg {
		case dockThemeMsg:
			if overlay == nil && !cfg.IsolatedLinkViewer && wParam <= 1 && lParam == 0 && atomic.LoadInt32(&closing) == 0 {
				themeDark = wParam == 1
				setWindowDarkMode(uintptr(hwnd), themeDark)
				if officialChat && toolReady && activeChromium != nil {
					activeChromium.Eval(officialChatThemeScript(cfg.TargetURL, themeDark))
				}
			}
			return 0
		case deckToolPinMsg:
			applyDeckWindowPin(uintptr(hwnd), wParam, isDeckTool && toolReady, setToolTopmost)
			return 0
		case dockToolRaiseMsg:
			if isDeckTool && toolReady {
				restoreTool(uintptr(hwnd))
			}
			return 0
		case WM_MOVE_WV:
			if activeChromium != nil {
				_ = activeChromium.NotifyParentWindowPositionChanged()
			}
			return 0
		case WM_SIZE_WV:
			if overlay != nil && overlay.chromium != nil {
				overlay.resizeWebView()
			} else if activeChromium != nil {
				activeChromium.Resize()
			}
			return 0
		case 0x0112 /* WM_SYSCOMMAND */ :
			if (wParam&0xFFFF) == IDM_REMOTE_TOPMOST || wParam == IDM_REMOTE_TOPMOST {
				if toggleTopmost != nil {
					toggleTopmost()
				}
				return 0
			}
		case 0x0011 /* WM_QUERYENDSESSION */ :
			return 1
		case 0x0016 /* WM_ENDSESSION */ :
			if wParam != 0 {
				procPostQuitMessage.Call(0)
				os.Exit(0)
			}
			return 0
		case WM_CLOSE_VAL:
			atomic.StoreInt32(&closing, 1)
			procDestroyWindow.Call(uintptr(hwnd))
			return 0
		case WM_DESTROY_WV:
			atomic.StoreInt32(&closing, 1)
			if cfg.PublicCollab {
				killOverlayMonitorTimer.Call(uintptr(hwnd), publicCollabExpiryTimer)
				resetCollab()
			}
			if overlay != nil {
				if !overlay.parkedUntil.IsZero() {
					overlay.unpark()
				}
				killOverlayMonitorTimer.Call(uintptr(hwnd), overlayMonitorTimer)
				if overlay.resizeDrag != nil {
					overlay.finishResizeDrag(false)
				}
				if overlay.chromium != nil {
					_ = overlay.chromium.Hide()
				}
			}
			if overlay == nil || !overlay.hudPreviewOnly {
				var rect RECT
				procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rect)))
				w := int(rect.Right - rect.Left)
				h := int(rect.Bottom - rect.Top)
				if w >= minW && h >= minH {
					state.X = int(rect.Left)
					state.Y = int(rect.Top)
					state.Width = w
					state.Height = h
					state.Topmost = isTopmost
					saveToolWindowState(cfg.StateFileName, state)
				}
			}
			procPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
		return r
	}

	wc := WNDCLASSW{
		Style:         0x0002 | 0x0001, // CS_HREDRAW | CS_VREDRAW
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     syscall.Handle(hInst),
		HIcon:         hIcon,
		HCursor:       syscall.Handle(0),
		HbrBackground: syscall.Handle(hBrush),
		LpszClassName: className,
	}
	if overlay != nil {
		// Avoid full-window invalidation/repaint flashes during live resize.
		wc.Style = 0
		brush, _, _ := procGetStockObject.Call(4 /* BLACK_BRUSH */)
		wc.HbrBackground = syscall.Handle(brush)
	}
	procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc)))

	// 화면 이탈 방지 및 다중 모니터 작업 영역 기반 안전 복원 (음수 좌표 지원)
	state.X, state.Y, state.Width, state.Height = visibleWindowBounds(state.X, state.Y, state.Width, state.Height)

	var exStyle uintptr = WS_EX_APPWINDOW_VAL
	if isTopmost {
		exStyle |= WS_EX_TOPMOST_VAL
	}
	dwStyle := uintptr(WS_OVERLAPPEDWINDOW_VAL)
	if overlay != nil {
		exStyle |= WS_EX_TOPMOST_VAL
		dwStyle = overlayPopupStyle
	}

	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		dwStyle,
		uintptr(state.X), uintptr(state.Y), uintptr(state.Width), uintptr(state.Height),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		LogError("[%s] [%s] 창 생성 실패", cfg.Title, ErrSysFileIoFailed)
		return
	}
	activeHwnd = hwnd
	if overlay != nil {
		overlay.hwnd = hwnd
		if overlay.isAdHud && overlay.state.OverlayHome == nil {
			overlay.snapToPreset(hudPositionCode(cfg.OverlayLayer.EffectiveHudPosition()))
		} else {
			overlay.restoreMonitorPosition()
		}
	}

	setWindowIcons(hwnd, uintptr(hIcon))

	// 시스템 메뉴(창 우클릭 / 타이틀 메뉴)에 '📌 항상 위에 고정' 등록
	appendTopmostSystemMenu(hwnd, IDM_REMOTE_TOPMOST)

	if overlay == nil {
		updateWindowTitle(hwnd, cfg.Title, isTopmost)
		updateSystemMenuTopmost(hwnd, isTopmost, IDM_REMOTE_TOPMOST)
	}
	if overlay == nil && !cfg.IsolatedLinkViewer {
		InvalidateSettingsCache()
		themeDark = LoadSettings().GetThemeMode() == "dark"
	}
	setWindowDarkMode(hwnd, themeDark)

	chromium := edge.NewChromium()
	chromium.DataPath = cfg.ProfileDir
	if cfg.ChatOverlay {
		chromium.AdditionalBrowserArgs = GetOverlayBrowserArgs()
	} else {
		chromium.AdditionalBrowserArgs = GetSharedBrowserArgs()
	}
	activeChromium = chromium

	toggleTopmost = func() {
		setToolTopmost(!isTopmost)
	}
	setToolTopmost = func(pin bool) {
		if !setToolWindowPin(activeHwnd, pin) {
			return
		}
		isTopmost = pin
		updateWindowTitle(activeHwnd, cfg.Title, isTopmost)
		updateSystemMenuTopmost(activeHwnd, isTopmost, IDM_REMOTE_TOPMOST)
		if activeChromium != nil {
			activeChromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isTopmost))
		}
		state.Topmost = isTopmost
		saveToolWindowState(cfg.StateFileName, state)
	}

	var embedFailed bool
	var embedErr error
	chromium.SetErrorCallback(func(err error) {
		if atomic.LoadInt32(&closing) != 0 {
			return
		}
		LogError("[%s] WebView2 초기화 에러 콜백: %v", cfg.Title, err)
		embedFailed = true
		embedErr = err
		procPostMessageW.Call(hwnd, uintptr(WM_CLOSE_VAL), 0, 0)
	})

	// 웹뷰 IPC 메시지 핸들러
	chromium.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if cfg.IsolatedLinkViewer {
			return
		}
		source, err := args.GetSource()
		if err != nil {
			return
		}
		if strings.HasPrefix(message, "collab-public:") {
			if !cfg.PublicCollab || collabPage == "" || atomic.LoadInt32(&closing) != 0 || !trustedCollabSource(source) {
				return
			}
			current, err := sender.GetSource()
			if err != nil || !trustedCollabSource(current) {
				return
			}
			if raw, ok := strings.CutPrefix(message, "collab-public:paint:"); ok {
				painted, delta := collabFeed.acceptPaint(time.Now(), collabPage, raw)
				if timing != nil && !timingPainted && painted {
					timing("first_dom_rows_ack")
					timingPainted = true
				}
				pushCollab(nil, delta, false)
			} else if raw, ok := strings.CutPrefix(message, "collab-public:open:"); ok {
				var request struct{ Page, Channel string }
				if len(raw) < 256 && json.Unmarshal([]byte(raw), &request) == nil &&
					request.Page == collabFeed.pageToken && collabFeed.rooms[request.Channel] != nil {
					OpenBrowser("https://chzzk.naver.com/live/" + request.Channel + "/chat")
				}
			} else if raw, ok := strings.CutPrefix(message, "collab-public:select:"); ok {
				var request struct{ Page, Channel string }
				if len(raw) < 256 && json.Unmarshal([]byte(raw), &request) == nil &&
					request.Page == collabFeed.pageToken && collabFeed.rooms[request.Channel] != nil {
					viewerSources.choose(request.Channel)
				}
			} else if raw, ok := strings.CutPrefix(message, "collab-public:view:"); ok {
				if projected := collabFeed.view.request(&collabFeed, raw); projected != nil {
					pushCollab(nil, publicCollabDelta{Page: collabFeed.pageToken, View: projected}, false)
				}
			} else if publicCollabRequest == nil {
				setting := ""
				switch message {
				case "collab-public:sync":
				case "collab-public:badges:on", "collab-public:badges:off":
					setting = strings.TrimPrefix(message, "collab-public:")
				case "collab-public:layout:A", "collab-public:layout:B", "collab-public:layout:C":
					setting = message[len(message)-1:]
				default:
					return
				}
				requestCollab(hwnd, setting)
				if setting != "" {
					evalCollab(fmt.Sprintf("window.__dockCollabSaving?.(%q);", message))
				}
			}
			return
		}
		if overlay != nil {
			if !overlaySourceMatches(source, cfg.TargetURL, cfg.CustomOverlay) {
				return
			}
			if cfg.CustomOverlay || !strings.HasPrefix(message, "open-external:") {
				overlay.handleWebMessage(message)
				return
			}
		}
		if !isTrustedWebMessageSource(source, cfg.TargetURL) {
			return
		}
		switch message {
		case "toggle-topmost":
			if toggleTopmost != nil {
				toggleTopmost()
			}
		case "get-topmost-state":
			chromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isTopmost))
		default:
			if strings.HasPrefix(message, "open-external:") {
				openInterceptedWebLink(strings.TrimPrefix(message, "open-external:"))
			}
		}
	}

	// [중요] 반드시 Embed(hwnd) 성공 후에 Init/Show/Resize/Navigate를 호출해야 함 (Embed 전 Init 호출 시 nil pointer dereference 패닉 발생)
	if overlay != nil {
		chromium.ProcessFailedCallback = overlay.processFailed
	}
	if !chromium.Embed(hwnd) || embedFailed {
		if atomic.LoadInt32(&closing) != 0 {
			LogInfo("[%s] WebView2 초기화 중 창 닫기 요청으로 정상 종료", cfg.Title)
			return
		}
		LogError("[%s] [%s] WebView2 임베딩 실패 (에러: %v)", cfg.Title, ErrSysWebviewRuntime, embedErr)
		titlePtr, _ := syscall.UTF16PtrFromString(cfg.Title)
		errMsg := fmt.Sprintf("%s 초기화에 실패했습니다.\n\n오류: %v\n\n잠시 후 다시 시도해 주세요.", cfg.Title, embedErr)
		if embedErr == nil {
			errMsg = fmt.Sprintf("%s 초기화에 실패했습니다.\n\n잠시 후 다시 시도해 주세요.", cfg.Title)
		}
		msgPtr, _ := syscall.UTF16PtrFromString(errMsg)
		procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x10)
		procDestroyWindow.Call(hwnd)
		os.Exit(1)
	}

	hardenWebViewSettings(chromium)
	if cfg.IsolatedLinkViewer {
		cleanup, err := installIsolatedLinkViewerGuards(chromium)
		if err != nil {
			LogError("[Link Viewer] 브라우저 초기화 실패: %v", err)
			if title, titleErr := syscall.UTF16PtrFromString(cfg.Title); titleErr == nil {
				message, _ := syscall.UTF16PtrFromString("앱에서 링크를 열지 못했습니다. 잠시 뒤 다시 시도해 주세요.")
				procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
			}
			procDestroyWindow.Call(hwnd)
			return
		}
		defer cleanup()
	}

	// 컨트롤러 가시성 및 크기 동기화
	_ = chromium.Show()
	chromium.Resize()
	if overlay != nil {
		if len(cfg.OverlayLayer.BackgroundColor) == 7 {
			_, _ = fmt.Sscanf(cfg.OverlayLayer.BackgroundColor, "#%x", &overlay.backgroundColor)
		}
		overlay.initialize(chromium, cfg.OverlayLayer)
	} else {
		chromium.Focus()
		chromium.SetBackgroundColour(0x0B, 0x0E, 0x11, 255)
	}

	// 공통 링크 가드 및 플로팅 툴바 주입
	toolbarScript := makeFloatingToolbarScript(cfg.StoragePinKey, cfg.AlignRight, true)
	if !cfg.CustomOverlay && !cfg.IsolatedLinkViewer {
		chromium.Init(ExternalLinkGuardScript)
	}
	if overlay == nil && !cfg.IsolatedLinkViewer && !collabReader {
		chromium.Init(toolbarScript)
	}
	if officialChat {
		chromium.Init(officialChatThemeScript(cfg.TargetURL, themeDark))
	}

	chromium.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if cfg.IsolatedLinkViewer {
			return
		}
		src, _ := sender.GetSource()
		LogInfo("[%s] 웹뷰 페이지 로드 완료: %s", cfg.Title, redactURLForLog(src))
		if cfg.PublicCollab && publicCollabNavigationComplete(args, collabNavID) && trustedCollabSource(src) {
			if timing != nil {
				timing("chat_document_ready")
			}
			resetCollab()
			// ExecuteScript may be queued across a navigation; require exact origin and path.
			target, _ := json.Marshal(cfg.TargetURL)
			collabEvalGuard = fmt.Sprintf("(()=>{if(window.top===window&&location.href===%s){", target)
			collabPage = strconv.FormatUint(collabGeneration, 10)
			ctx, cancel := context.WithCancel(context.Background())
			publicCollabWatch = cancel
			generation := collabGeneration
			hwnd := activeHwnd
			go watchCollabRoster(ctx, func(notice uint64) {
				procPostMessageW.Call(hwnd, publicCollabRosterMsg, uintptr(generation), uintptr(notice))
			})
			chromium.Eval(collabEvalGuard + "(" + publicCollabScript + ")(null);}})();")
		}
		if overlay != nil {
			if overlaySourceMatches(src, cfg.TargetURL, cfg.CustomOverlay) {
				overlay.surfaceReady = false
				if overlay.isAdHud {
					overlay.updatePage()
				} else {
					chromium.Eval(overlayScriptFor(isChzzkChatURL(src) && !cfg.PublicCollab, cfg.OverlayLayer.ModeCSSMap(), overlay.pageStateArguments()))
				}
			}
			return
		}
		if !collabReader {
			chromium.Eval(toolbarScript)
		}
		if officialChat {
			chromium.Eval(officialChatThemeScript(cfg.TargetURL, themeDark))
		}
		chromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isTopmost))
	}

	// 창 표시 및 WebView2 바인딩
	if overlay != nil {
		if !overlay.isAdHud || (!overlay.hudPreviewOnly && overlay.mode == overlayArrange) || overlay.hudActive {
			procShowWindow.Call(hwnd, 4 /* SW_SHOWNOACTIVATE */)
		}
		if tray := overlayTrayWindow(); tray != 0 {
			procPostMessageW.Call(tray, overlayOrderMessage, 0, 0)
		}
	} else if isDeckTool {
		toolReady = true
		restoreTool(hwnd)
	} else {
		procShowWindow.Call(hwnd, 5 /* SW_SHOW */)
		ForceForegroundWindow(hwnd, isTopmost)
	}
	procUpdateWindow.Call(hwnd)

	if !cfg.IsolatedLinkViewer {
		if cfg.CookieInjector != nil {
			cfg.CookieInjector(chromium)
		}
		LogInfo("[%s] 웹뷰 페이지 이동: %s", cfg.Title, redactURLForLog(cfg.TargetURL))
	}
	if cfg.PublicCollab {
		cleanup, err := watchPublicCollabNavigation(chromium, func(id uint64) {
			if collabGeneration != 0 && id == collabNavID {
				return // redirects share a navigation id
			}
			resetCollab()
			collabGeneration++
			collabNavID = id
		})
		if err != nil {
			LogError("[Collab Chat] %v", err)
			procDestroyWindow.Call(hwnd)
			return
		}
		defer cleanup()
		procSetTimer.Call(hwnd, publicCollabExpiryTimer, 300, 0)
	}
	chromium.Navigate(cfg.TargetURL)

	// 독의 로그아웃 요청은 창이 뜨기 전에 도착해도 stdin에 남아 있습니다.
	go func() {
		var signal [1]byte
		if n, _ := os.Stdin.Read(signal[:]); (n == 1 && signal[0] == 1) || (n == 0 && overlay != nil && os.Getenv("CHZZK_DOCK_TOOL_CHILD") == "1") {
			procPostMessageW.Call(hwnd, uintptr(WM_CLOSE_VAL), 0, 0)
		}
	}()

	runMessageLoop()
	if overlay != nil && overlay.restart {
		os.Exit(OverlayRestartCode)
	}
}
