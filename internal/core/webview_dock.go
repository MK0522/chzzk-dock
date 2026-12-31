//go:build windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const IDM_DOCK_TOPMOST = 0x1002

var (
	activeDockChromium *edge.Chromium
	dockHwnd           uintptr
	dockHwndMu         sync.Mutex
	dockRegisteredMsg  uint32
	toggleDockTopmost  func()
	setDockTopmost     func(bool)
)

// GetShowDockMessageId: 전역 고유 등록 윈도우 메시지 ID 조회 (RegisterWindowMessageW)
func GetShowDockMessageId() uint32 {
	msgNamePtr, _ := syscall.UTF16PtrFromString("ChzzkDock_ShowUI")
	msgId, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgNamePtr)))
	return uint32(msgId)
}

func loadDockWindowState() DockWindowState {
	return loadToolWindowState("dock_window.json", 480, 850, 360, 480)
}

func saveDockWindowState(state DockWindowState) {
	saveToolWindowState("dock_window.json", state)
}

func captureDockWindowState(hwnd uintptr) DockWindowState {
	st := loadDockWindowState()
	var rect RECT
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))

	w := int(rect.Right - rect.Left)
	h := int(rect.Bottom - rect.Top)
	x := int(rect.Left)
	y := int(rect.Top)

	if ok == 0 || w < 360 || h < 480 {
		x = st.X
		y = st.Y
		w = st.Width
		h = st.Height
		if w < 360 || h < 480 {
			w = 480
			h = 850
		}
	}

	return DockWindowState{
		X:       x,
		Y:       y,
		Width:   w,
		Height:  h,
		Topmost: st.Topmost,
	}
}

var (
	savedDockPort              int
	savedDockVersion           string
	dockShutdownCallback       func()
	dockClassMu                sync.Mutex
	dockClassRegistered        bool
	dockClassIcon              syscall.Handle
	pendingOpenOverlaySettings atomic.Bool
	trayThreadID               atomic.Uint32
)

const (
	dockOpenOverlayMsg = 0x8000 + 101 // WM_APP + 101: open overlay settings tab inside main dock
	dockDestroyMsg     = 0x8000 + 106 // WM_APP + 106: destroy dock window without re-entering shutdown
)

// SetDockShutdownCallback: 인스톨러나 시스템 종료 시그널 수신 시 메인 앱을 안전하게 종료하기 위한 콜백 등록
func SetDockShutdownCallback(cb func()) {
	dockShutdownCallback = cb
}

func hideDockWindow(hwnd uintptr) {
	saveDockWindowState(captureDockWindowState(hwnd))
	if activeDockChromium != nil {
		_ = activeDockChromium.Hide()
		setWebViewMemoryTarget(activeDockChromium, true)
	}
	procShowWindow.Call(hwnd, 0 /* SW_HIDE */)
}

func dockWndProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	// 전역 등록 윈도우 메시지 수신 시 (중복 실행 프로세스에서 창 열기 요청)
	if dockRegisteredMsg != 0 && msg == dockRegisteredMsg {
		procShowWindow.Call(uintptr(hwnd), 9 /* SW_RESTORE */)
		procUpdateWindow.Call(uintptr(hwnd))
		if activeDockChromium != nil {
			setWebViewMemoryTarget(activeDockChromium, false)
			_ = activeDockChromium.Show()
			activeDockChromium.Resize()
			activeDockChromium.Focus()
		}
		st := loadDockWindowState()
		ForceForegroundWindow(uintptr(hwnd), st.Topmost)
		return 0
	}

	switch msg {
	case dockThemeMsg:
		if wParam <= 1 && lParam == 0 {
			setWindowDarkMode(uintptr(hwnd), wParam == 1)
		}
		return 0
	case deckDockHideMsg:
		// Only use the title bar's hide-to-tray path. WM_CLOSE shuts down the server.
		if windowState(uintptr(hwnd)) == "foreground" {
			hideDockWindow(uintptr(hwnd))
		}
		return 0
	case deckDockPinMsg:
		applyDeckWindowPin(uintptr(hwnd), wParam, true, setDockTopmost)
		return 0
	case dockToolRaiseMsg:
		if !windowBlocked(uintptr(hwnd)) {
			restoreTool(uintptr(hwnd))
			if activeDockChromium != nil {
				setWebViewMemoryTarget(activeDockChromium, false)
				_ = activeDockChromium.Show()
				activeDockChromium.Resize()
			}
		}
		return 0
	case WM_MOVE_WV:
		if activeDockChromium != nil {
			_ = activeDockChromium.NotifyParentWindowPositionChanged()
		}
		return 0

	case WM_SIZE_WV:
		if activeDockChromium != nil {
			activeDockChromium.Resize()
		}
		return 0

	case dockOpenOverlayMsg:
		if activeDockChromium != nil {
			activeDockChromium.Eval("if (typeof openOverlaySettingsPanel === 'function') openOverlaySettingsPanel();")
		}
		return 0

	case 0x0112 /* WM_SYSCOMMAND */ :
		if (wParam&0xFFFF) == IDM_DOCK_TOPMOST || wParam == IDM_DOCK_TOPMOST {
			if toggleDockTopmost != nil {
				toggleDockTopmost()
			}
			return 0
		}
		// [사용자 창 닫기] X 버튼이나 Alt+F4는 WM_SYSCOMMAND의 SC_CLOSE로 유입 -> 프로세스 유지하고 창만 숨김
		if (wParam & 0xFFF0) == 0xF060 /* SC_CLOSE */ {
			hideDockWindow(uintptr(hwnd))
			return 0
		}

	case 0x0024: // WM_GETMINMAXINFO: 최소 창 크기 제한
		if lParam != 0 {
			setMinTrackSize(lParam, 360, 480)
			return 0
		}

	case dockDestroyMsg:
		saveDockWindowState(captureDockWindowState(uintptr(hwnd)))
		procDestroyWindow.Call(uintptr(hwnd))
		return 0

	case WM_CLOSE_VAL:
		// [Ponytail/YAGNI] 인스톨러(Inno Setup) 또는 OS 시스템 종료 요청 시 즉시 완전 종료 수행
		saveDockWindowState(captureDockWindowState(uintptr(hwnd)))
		if dockShutdownCallback != nil {
			dockShutdownCallback()
		}
		return 0

	case 0x0011 /* WM_QUERYENDSESSION */ :
		return 1 // 시스템 종료 가능 응답

	case 0x0016 /* WM_ENDSESSION */ :
		if wParam != 0 {
			saveDockWindowState(captureDockWindowState(uintptr(hwnd)))
			if dockShutdownCallback != nil {
				dockShutdownCallback()
			}
		}
		return 0

	case WM_DESTROY_WV:
		saveDockWindowState(captureDockWindowState(uintptr(hwnd)))
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

// EnsureDockWindow: 독 윈도우 인스턴스를 준비합니다. showInitially가 false인 경우 지연 초기화(Lazy Init)로 메모리를 절약합니다.
func EnsureDockWindow(port int, version string, showInitially bool) uintptr {
	savedDockPort = port
	savedDockVersion = version
	if showInitially {
		return InitDockWindow(port, version)
	}
	LogInfo("[Dock Window] 시작 시 팝업 비활성화 상태 -> WebView2 지연 초기화(Lazy Init) 모드로 대기 (~240MB 메모리 절감)")
	return 0
}

// DockWindowVisible reports whether a port restart should restore the current popup.
func DockWindowVisible() bool {
	dockHwndMu.Lock()
	defer dockHwndMu.Unlock()
	if dockHwnd == 0 {
		return false
	}
	visible, _, _ := procIsWindowVisible.Call(dockHwnd)
	return visible != 0
}

func onTrayThread() bool {
	owner := trayThreadID.Load()
	if owner == 0 {
		return true
	}
	cur, _, _ := procGetCurrentThreadId.Call()
	return uint32(cur) == owner
}

func trayWindowHandle() uintptr {
	if GlobalTray == nil {
		return 0
	}
	GlobalTray.mu.Lock()
	defer GlobalTray.mu.Unlock()
	return uintptr(GlobalTray.Hwnd)
}

// ShowDockWindow: 독 윈도우를 화면에 복원 및 표시하고 맨 앞으로 가져옵니다. 미초기화 상태면 트레이 UI 스레드에서 생성합니다.
func ShowDockWindow() {
	dockHwndMu.Lock()
	hwnd := dockHwnd
	dockHwndMu.Unlock()
	if hwnd == 0 {
		if !onTrayThread() {
			if trayHwnd := trayWindowHandle(); trayHwnd != 0 {
				procPostMessageW.Call(trayHwnd, trayShowDockMsg, 0, 0)
				return
			}
		}
		if savedDockPort > 0 {
			InitDockWindow(savedDockPort, savedDockVersion)
		}
		return
	}
	if dockRegisteredMsg != 0 {
		procPostMessageW.Call(hwnd, uintptr(dockRegisteredMsg), 0, 0)
		return
	}
	procShowWindow.Call(hwnd, 9 /* SW_RESTORE */)
	procUpdateWindow.Call(hwnd)
	st := loadDockWindowState()
	ForceForegroundWindow(hwnd, st.Topmost)
}

// ShowDockOverlaySettings: 메인 독 창을 표시하고 오버레이 설정 탭을 엽니다.
func ShowDockOverlaySettings() {
	dockHwndMu.Lock()
	hwnd := dockHwnd
	dockHwndMu.Unlock()
	if hwnd == 0 {
		pendingOpenOverlaySettings.Store(true)
		if !onTrayThread() {
			if trayHwnd := trayWindowHandle(); trayHwnd != 0 {
				procPostMessageW.Call(trayHwnd, trayOpenOverlayMsg, 0, 0)
				return
			}
		}
		ShowDockWindow()
		return
	}
	ShowDockWindow()
	procPostMessageW.Call(hwnd, dockOpenOverlayMsg, 0, 0)
}

func registerDockWindowClass(instance uintptr, className *uint16) (syscall.Handle, error) {
	dockClassMu.Lock()
	defer dockClassMu.Unlock()
	if dockClassRegistered {
		return dockClassIcon, nil
	}
	if dockClassIcon == 0 {
		dockClassIcon = LoadAppIcon()
	}
	brush, _, err := procCreateSolidBrush.Call(0x00110E0B) // #0B0E11
	if brush == 0 {
		return 0, err
	}
	wc := WNDCLASSW{
		Style:         0x0002 | 0x0001, // CS_HREDRAW | CS_VREDRAW
		LpfnWndProc:   syscall.NewCallback(dockWndProc),
		HInstance:     syscall.Handle(instance),
		HIcon:         dockClassIcon,
		HbrBackground: syscall.Handle(brush),
		LpszClassName: className,
	}
	if atom, _, err := procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		procDeleteObject.Call(brush)
		return 0, err
	}
	dockClassRegistered = true
	return dockClassIcon, nil
}

// InitDockWindow: 독 독립 윈도우 및 WebView2 생성
func InitDockWindow(port int, version string) uintptr {
	dockRegisteredMsg = GetShowDockMessageId()

	classNameStr := "ChzzkDockWindowClass"
	className, _ := syscall.UTF16PtrFromString(classNameStr)
	displayVer := version
	if !strings.HasPrefix(displayVer, "v") {
		displayVer = "v" + displayVer
	}
	windowTitle, _ := syscall.UTF16PtrFromString(fmt.Sprintf("CHZZK OBS Dock (%s)", displayVer))

	state := loadDockWindowState()

	profileDir := filepath.Join(AppDataDir(), "dock_profile")
	_ = os.MkdirAll(profileDir, 0700)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	hIcon, err := registerDockWindowClass(hInst, className)
	if err != nil {
		LogError("[Dock Window Error] [%s] 독 윈도우 클래스 등록 실패: %v", ErrSysFileIoFailed, err)
		return 0
	}

	// 화면 이탈 방지 및 다중 모니터 작업 영역 기반 안전 복원 (음수 좌표 지원)
	state.X, state.Y, state.Width, state.Height = visibleWindowBounds(state.X, state.Y, state.Width, state.Height)

	// 표준 윈도우 스타일 (캡션, 최소화/최대화/닫기 버튼, 테두리 크기조절 가능)
	dwStyle := uintptr(0x00CF0000 | 0x02000000 | 0x04000000) // WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN | WS_CLIPSIBLINGS
	var exStyle uintptr = WS_EX_APPWINDOW_VAL

	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		dwStyle,
		uintptr(state.X), uintptr(state.Y), uintptr(state.Width), uintptr(state.Height),
		0, 0, hInst, 0,
	)

	if hwnd == 0 {
		LogError("[Dock Window Error] [%s] 독 윈도우 생성 실패", ErrSysFileIoFailed)
		return 0
	}

	dockHwndMu.Lock()
	dockHwnd = hwnd
	dockHwndMu.Unlock()
	isDockTopmost := state.Topmost

	// 타이틀바 및 작업표시줄 아이콘 설정
	setWindowIcons(hwnd, uintptr(hIcon))

	// 시스템 메뉴(창 우클릭 / 타이틀 메뉴)에 '📌 항상 위에 고정' 등록
	appendTopmostSystemMenu(hwnd, IDM_DOCK_TOPMOST)

	baseDockTitle := fmt.Sprintf("CHZZK OBS Dock (%s)", displayVer)
	updateWindowTitle(hwnd, baseDockTitle, isDockTopmost)
	updateSystemMenuTopmost(hwnd, isDockTopmost, IDM_DOCK_TOPMOST)

	// DWM 다크 테마 적용
	setWindowDarkMode(hwnd, LoadSettings().GetThemeMode() == "dark")

	chromium := edge.NewChromium()
	chromium.DataPath = profileDir
	chromium.AdditionalBrowserArgs = GetSharedBrowserArgs()
	activeDockChromium = chromium

	toggleDockTopmost = func() {
		setDockTopmost(!isDockTopmost)
	}
	setDockTopmost = func(pin bool) {
		SetWindowTopmost(hwnd, pin)
		if actual := nativeDockPin(hwnd); actual == nil || *actual != pin {
			return
		}
		isDockTopmost = pin
		updateWindowTitle(hwnd, baseDockTitle, isDockTopmost)
		updateSystemMenuTopmost(hwnd, isDockTopmost, IDM_DOCK_TOPMOST)
		if activeDockChromium != nil {
			activeDockChromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isDockTopmost))
		}
		curState := loadDockWindowState()
		curState.Topmost = isDockTopmost
		saveDockWindowState(curState)
	}

	chromium.ProcessFailedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		LogError("[Dock Window] [%s] WebView2 렌더러 프로세스 장애 발생", ErrSysWebviewRuntime)
	}

	var embedFailed bool
	var embedErr error
	chromium.SetErrorCallback(func(err error) {
		LogWarn("[Dock Window] WebView2 초기화 에러 콜백: %v", err)
		embedFailed = true
		embedErr = err
	})

	dockToolbarScript := makeFloatingToolbarScript("dock_pin_pos", true, false)
	dockUrl := fmt.Sprintf("http://127.0.0.1:%d", port)
	chromium.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		src, _ := sender.GetSource()
		LogInfo("[Dock Window] 방송 독 페이지 로드 완료: %s", redactURLForLog(src))
		if activeDockChromium != nil {
			_ = activeDockChromium.Show()
			activeDockChromium.Resize()
			activeDockChromium.Eval(dockToolbarScript)
			if isTrustedWebMessageSource(src, dockUrl) {
				remotePanelState.Store(0)
				activeDockChromium.Eval(dockRemoteScript)
				if pendingRemote {
					pendingRemote = false
					activeDockChromium.Eval("window.__dockRemote?.(true);")
				}
			}
			activeDockChromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isDockTopmost))
			if pendingOpenOverlaySettings.Swap(false) {
				activeDockChromium.Eval("if (typeof openOverlaySettingsPanel === 'function') openOverlaySettingsPanel();")
			}
		}
	}

	if !chromium.Embed(hwnd) || embedFailed {
		LogWarn("[Dock Window] [%s] WebView2 임베딩 실패 (에러: %v)", ErrSysWebviewRuntime, embedErr)
		message, _ := syscall.UTF16PtrFromString("독 창을 열지 못했습니다. Microsoft Edge WebView2 런타임을 설치하거나 복구한 뒤 트레이에서 독을 다시 열어 주세요.")
		title, _ := syscall.UTF16PtrFromString("CHZZK OBS Dock")
		procMessageBoxW.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
		procDestroyWindow.Call(hwnd)
		dockHwndMu.Lock()
		dockHwnd = 0
		dockHwndMu.Unlock()
		activeDockChromium = nil
		toggleDockTopmost, setDockTopmost = nil, nil
		return 0
	}

	hardenWebViewSettings(chromium)

	// 컨트롤러 가시성 보장 및 크기 동기화
	_ = chromium.Show()
	chromium.Resize()
	chromium.Focus()

	chromium.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		source, err := args.GetSource()
		if err != nil || !isTrustedWebMessageSource(source, dockUrl) {
			return
		}
		switch message {
		case "toggle-topmost":
			if toggleDockTopmost != nil {
				toggleDockTopmost()
			}
		case "remote-panel:open":
			remotePanelState.Store(2)
		case "remote-panel:closed":
			remotePanelState.Store(1)
		case "get-topmost-state":
			chromium.Eval(fmt.Sprintf("if (window.__updateTopmostUI) window.__updateTopmostUI(%v);", isDockTopmost))
		default:
			if strings.HasPrefix(message, "open-external:") {
				openInterceptedWebLink(strings.TrimPrefix(message, "open-external:"))
			}
		}
	}

	// 외부 링크 가드 및 플로팅 핀 툴바 스크립트 적용
	chromium.Init(ExternalLinkGuardScript)
	chromium.Init("if (window.top === window) window.__chzzkMainDock = true;")
	chromium.Init(dockToolbarScript)

	// 초기 백색 화면 방지 (배경 다크 테마)
	chromium.SetBackgroundColour(0x0B, 0x0E, 0x11, 255)

	// 서버 구동 안정화를 위한 150ms 지연 후 페이지 로드
	time.Sleep(150 * time.Millisecond)
	chromium.Navigate(dockUrl)

	if isDockTopmost {
		SetWindowTopmost(hwnd, true)
	}

	procShowWindow.Call(hwnd, 5 /* SW_SHOW */)
	procUpdateWindow.Call(hwnd)
	_ = chromium.Show()
	chromium.Resize()
	chromium.Focus()
	ForceForegroundWindow(hwnd, isDockTopmost)

	return hwnd
}

// DestroyDockWindow: 프로그램 완전 종료 시 윈도우 파괴
func DestroyDockWindow() {
	dockHwndMu.Lock()
	hwnd := dockHwnd
	dockHwnd = 0
	dockHwndMu.Unlock()
	if hwnd != 0 {
		saveDockWindowState(captureDockWindowState(hwnd))
		procPostMessageW.Call(hwnd, dockDestroyMsg, 0, 0)
	}
}

// 플로팅 툴 웹뷰
