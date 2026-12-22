package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
)

// publicCollabWebViewSync keeps the last configuration sent to a single
// document. A feed change still has to reach the page when the config matches.
type publicCollabWebViewSync struct {
	config []byte
}

func (s *publicCollabWebViewSync) update(payload []byte, delta publicCollabDelta, ackSetting bool) string {
	var script strings.Builder
	// An explicit settings save confirms the UI's pending selection even when
	// the resulting settings match the last poll (e.g. a quick A -> B -> A).
	if len(payload) != 0 && (ackSetting || !bytes.Equal(payload, s.config)) {
		fmt.Fprintf(&script, "window.__dockPublicCollab?.(%s);", payload)
		// configure returns a new buffer on every response.
		s.config = payload
	}
	if delta.changed() {
		if wire, err := json.Marshal(delta); err == nil {
			fmt.Fprintf(&script, "window.__dockPublicCollabFeed?.(%s);", wire)
		}
	}
	return script.String()
}

// setWebViewMemoryTarget keeps hidden pages connected while reducing their memory target.
func setWebViewMemoryTarget(chromium *edge.Chromium, low bool) {
	if chromium == nil || chromium.GetController() == nil {
		return
	}
	base, err := chromium.GetController().GetCoreWebView2()
	if err != nil || base == nil {
		return
	}
	defer base.Release()
	baseVtbl := *(**[3]uintptr)(unsafe.Pointer(base))
	iid := edge.NewGUID("{6921f954-79b0-437f-a997-c85811897c68}")
	var view unsafe.Pointer
	_, _, _ = syscall.SyscallN(baseVtbl[0], uintptr(unsafe.Pointer(base)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&view)))
	if view == nil {
		return
	}
	// The library's ICoreWebView2_19 vtable omits inherited methods; the SDK places this method at slot 120.
	vtbl := *(**[121]uintptr)(view)
	defer syscall.SyscallN(vtbl[2], uintptr(view))
	level := uintptr(0)
	if low {
		level = 1
	}
	_, _, _ = syscall.SyscallN(vtbl[120], uintptr(view), level)
}

const (
	SM_CXSCREEN = 0
	SM_CYSCREEN = 1

	HWND_TOPMOST_VAL   = ^uintptr(0) // -1
	HWND_NOTOPMOST_VAL = ^uintptr(1) // -2
	SWP_NOSIZE_VAL     = 0x0001
	SWP_NOMOVE_VAL     = 0x0002

	DWMWA_USE_IMMERSIVE_DARK_MODE_OLD = 19
	DWMWA_USE_IMMERSIVE_DARK_MODE     = 20
	WM_CLOSE_VAL                      = 0x0010
	WS_OVERLAPPEDWINDOW_VAL           = 0x00CF0000 | 0x02000000 | 0x04000000
	WS_EX_APPWINDOW_VAL               = 0x00040000
	WS_EX_TOPMOST_VAL                 = 0x00000008
)

var (
	procIsWindowVisible        = user32.NewProc("IsWindowVisible")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procFindWindowW            = user32.NewProc("FindWindowW")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procBringWindowToTop       = user32.NewProc("BringWindowToTop")
	procGetSystemMenu          = user32.NewProc("GetSystemMenu")
	procCheckMenuItem          = user32.NewProc("CheckMenuItem")
	procSetWindowTextW         = user32.NewProc("SetWindowTextW")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procMonitorFromRect        = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW        = user32.NewProc("GetMonitorInfoW")

	dwmapiDLL                 = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapiDLL.NewProc("DwmSetWindowAttribute")

	gdi32DLL             = syscall.NewLazyDLL("gdi32.dll")
	procCreateSolidBrush = gdi32DLL.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32DLL.NewProc("DeleteObject")
)

type RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT // 작업표시줄을 제외한 실제 사용 가능 영역
	DwFlags   uint32
}

// EnsureWindowVisible: 창 좌표가 실제 활성 모니터 작업 영역 내에 온전히 노출되도록 보정
// (Ponytail: YAGNI 준수, 음수 좌표 지원 및 허공 갇힘/가려짐 방지)
func EnsureWindowVisible(x, y, width, height int) (int, int) {
	// 1. 처음 실행(0, 0)인 경우 -> 주 모니터 중앙 배치
	if x == 0 && y == 0 {
		sw, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
		sh, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
		return (int(sw) - width) / 2, (int(sh) - height) / 2
	}

	// 2. 창 상단 제목 표시줄(마우스로 드래그 가능한 영역)이 활성 모니터에 걸치는지 검사
	titleRect := RECT{
		Left:   int32(x + 50),
		Top:    int32(y),
		Right:  int32(x + width - 50),
		Bottom: int32(y + 40),
	}

	// MONITOR_DEFAULTTONULL (0): 모니터가 아예 없는 빈 허공이면 0 반환
	hMon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&titleRect)), 0)

	// 3. 모니터가 연결 해제되었거나 완전히 허공에 갇힌 경우 -> 주 모니터 중앙으로 안전 복구
	if hMon == 0 {
		sw, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
		sh, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
		if sw > 0 && sh > 0 {
			return (int(sw) - width) / 2, (int(sh) - height) / 2
		}
		return 150, 150
	}

	// 4. 활성 모니터의 실제 작업 영역(작업표시줄 제외)을 기준으로 화면 이탈/가려짐 클램핑
	var mi MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))

	work := mi.RcWork
	if int32(x) < work.Left {
		x = int(work.Left)
	}
	if int32(y) < work.Top {
		y = int(work.Top)
	}
	if int32(x+width) > work.Right && int32(x) > work.Left {
		x = int(work.Right) - width
	}
	if int32(y+height) > work.Bottom && int32(y) > work.Top {
		y = int(work.Bottom) - height
	}

	return x, y
}

// ForceForegroundWindow: 지정된 윈도우 창을 화면 최상단으로 강제 포커스/활성화
func ForceForegroundWindow(hwnd uintptr, isTopmost bool) {
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, 9 /* SW_RESTORE */)
	procSetForegroundWindow.Call(hwnd)
	procBringWindowToTop.Call(hwnd)

	SetWindowTopmost(hwnd, isTopmost)
}

// SetWindowTopmost: 창의 Always-on-top (최상위 고정) 속성 토글
func SetWindowTopmost(hwnd uintptr, topmost bool) {
	if hwnd == 0 {
		return
	}
	var insertAfter uintptr = HWND_NOTOPMOST_VAL
	if topmost {
		insertAfter = HWND_TOPMOST_VAL
	}
	procSetWindowPos.Call(
		hwnd, insertAfter, 0, 0, 0, 0,
		uintptr(SWP_NOMOVE_VAL|SWP_NOSIZE_VAL|0x0040 /* SWP_SHOWWINDOW */),
	)
}

// applyDarkTheme: Windows 10/11 순정 DWM 다크 테마 적용
func applyDarkTheme(hwnd uintptr) {
	setWindowDarkMode(hwnd, true)
}

func setWindowDarkMode(hwnd uintptr, dark bool) {
	var darkMode int32
	if dark {
		darkMode = 1
	}
	r, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		DWMWA_USE_IMMERSIVE_DARK_MODE,
		uintptr(unsafe.Pointer(&darkMode)),
		unsafe.Sizeof(darkMode),
	)
	if r != 0 {
		procDwmSetWindowAttribute.Call(
			hwnd,
			DWMWA_USE_IMMERSIVE_DARK_MODE_OLD,
			uintptr(unsafe.Pointer(&darkMode)),
			unsafe.Sizeof(darkMode),
		)
	}
}

type ToolWindowState struct {
	X           int                 `json:"x"`
	Y           int                 `json:"y"`
	Width       int                 `json:"width"`
	Height      int                 `json:"height"`
	Topmost     bool                `json:"topmost"`
	OverlayCrop *overlayCrop        `json:"overlay_crop,omitempty"`
	OverlayHome *overlayMonitorHome `json:"overlay_home,omitempty"`
}

type DockWindowState = ToolWindowState

type MINMAXINFO struct {
	PtReserved     POINT
	PtMaxSize      POINT
	PtMaxPosition  POINT
	PtMinTrackSize POINT
	PtMaxTrackSize POINT
}

// WM_GETMINMAXINFO supplies a borrowed buffer. Only update the minimum size.
func setMinTrackSize(param uintptr, width, height int32) {
	if param == 0 {
		return
	}
	size := POINT{X: width, Y: height}
	procMoveMemory.Call(param+unsafe.Offsetof(MINMAXINFO{}.PtMinTrackSize), uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size))
}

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
)

const dockOpenOverlayMsg = 0x8000 + 101 // WM_APP + 101: open overlay settings tab inside main dock

// SetDockShutdownCallback: 인스톨러나 시스템 종료 시그널 수신 시 메인 앱을 안전하게 종료하기 위한 콜백 등록
func SetDockShutdownCallback(cb func()) {
	dockShutdownCallback = cb
}

// GetSharedBrowserArgs: dock_profile / webview_profile을 사용하는 일반 창들의 브라우저 인자를 통일하여 0x8007139F 충돌을 방지합니다.
func GetSharedBrowserArgs() []string {
	if !GetEnableGPU() {
		return []string{"--disable-gpu"}
	}
	return nil
}

// GetOverlayBrowserArgs: 투명 오버레이 창이 백그라운드에서도 부드럽게 렌더링되도록 쓰로틀링 해제 플래그를 적용합니다.
func GetOverlayBrowserArgs() []string {
	args := []string{
		"--disable-features=CalculateNativeWinOcclusion",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
	}
	if !GetEnableGPU() {
		args = append(args, "--disable-gpu")
	}
	return args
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
		return InitDockWindow(port, version, true)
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

// ShowDockWindow: 독 윈도우를 화면에 복원 및 표시하고 맨 앞으로 가져옵니다. 미초기화 상태면 즉시 생성합니다.
func ShowDockWindow() {
	dockHwndMu.Lock()
	hwnd := dockHwnd
	dockHwndMu.Unlock()
	if hwnd == 0 {
		if savedDockPort > 0 {
			InitDockWindow(savedDockPort, savedDockVersion, true)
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
func InitDockWindow(port int, version string, showInitially bool) uintptr {
	dockRegisteredMsg = GetShowDockMessageId()

	classNameStr := "ChzzkDockWindowClass"
	className, _ := syscall.UTF16PtrFromString(classNameStr)
	displayVer := version
	if !strings.HasPrefix(displayVer, "v") {
		displayVer = "v" + displayVer
	}
	windowTitle, _ := syscall.UTF16PtrFromString(fmt.Sprintf("CHZZK OBS Dock (%s)", displayVer))

	state := loadDockWindowState()

	profileDir := filepath.Join(appDataDir(), "dock_profile")
	_ = os.MkdirAll(profileDir, 0755)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	hIcon, err := registerDockWindowClass(hInst, className)
	if err != nil {
		LogError("[Dock Window Error] [%s] 독 윈도우 클래스 등록 실패: %v", ErrSysFileIoFailed, err)
		return 0
	}

	// 화면 이탈 방지 및 다중 모니터 작업 영역 기반 안전 복원 (음수 좌표 지원)
	state.X, state.Y = EnsureWindowVisible(state.X, state.Y, state.Width, state.Height)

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
	if hIcon != 0 {
		procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_SMALL), uintptr(hIcon))
		procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_BIG), uintptr(hIcon))
	}

	// 시스템 메뉴(창 우클릭 / 타이틀 메뉴)에 '📌 항상 위에 고정' 등록
	hSysMenu, _, _ := procGetSystemMenu.Call(hwnd, 0)
	if hSysMenu != 0 {
		procAppendMenuW.Call(hSysMenu, uintptr(MF_SEPARATOR), 0, 0)
		menuText, _ := syscall.UTF16PtrFromString("📌 항상 위에 고정")
		procAppendMenuW.Call(hSysMenu, 0 /* MF_STRING */, IDM_DOCK_TOPMOST, uintptr(unsafe.Pointer(menuText)))
	}

	baseDockTitle := fmt.Sprintf("CHZZK OBS Dock (%s)", displayVer)
	updateWindowTitle(hwnd, baseDockTitle, isDockTopmost)
	updateSystemMenuTopmost(hwnd, isDockTopmost, IDM_DOCK_TOPMOST)

	// DWM 다크 테마 적용
	applyDarkTheme(hwnd)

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
		if GlobalTray != nil {
			errMsg := fmt.Sprintf("독 창 웹뷰 초기화 실패 (에러: %v). 잠시 후 다시 시도해 주세요.", embedErr)
			if embedErr == nil {
				errMsg = "독 창 웹뷰 초기화 실패 (WebView2 런타임 오류). 잠시 후 다시 시도해 주세요."
			}
			GlobalTray.ShowErrorNotification("CHZZK OBS Dock", errMsg)
		}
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

	if showInitially {
		procShowWindow.Call(hwnd, 5 /* SW_SHOW */)
		procUpdateWindow.Call(hwnd)
		_ = chromium.Show()
		chromium.Resize()
		chromium.Focus()
		ForceForegroundWindow(hwnd, isDockTopmost)
	}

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
		procPostMessageW.Call(hwnd, uintptr(WM_CLOSE_VAL), 0, 0)
	}
}

// 플로팅 툴 웹뷰

const IDM_REMOTE_TOPMOST = 0x1001

func updateWindowTitle(hwnd uintptr, baseTitle string, topmost bool) {
	title := baseTitle
	if topmost {
		title = "📌 " + baseTitle
	}
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(titlePtr)))
}

func updateSystemMenuTopmost(hwnd uintptr, topmost bool, cmdId uintptr) {
	hSysMenu, _, _ := procGetSystemMenu.Call(hwnd, 0)
	if hSysMenu != 0 {
		flag := uintptr(0 /* MF_BYCOMMAND */ | 0 /* MF_UNCHECKED */)
		if topmost {
			flag = uintptr(0 /* MF_BYCOMMAND */ | 8 /* MF_CHECKED */)
		}
		procCheckMenuItem.Call(hSysMenu, cmdId, flag)
	}
}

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

func loadToolWindowState(fileName string, defW, defH, minW, minH int) ToolWindowState {
	defState := ToolWindowState{
		X:       0,
		Y:       0,
		Width:   defW,
		Height:  defH,
		Topmost: false,
	}
	if fileName == "" {
		return defState
	}
	path := filepath.Join(appDataDir(), fileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return defState
	}
	var state ToolWindowState
	if err := json.Unmarshal(data, &state); err != nil {
		return defState
	}
	if state.Width < minW || state.Height < minH {
		state.Width = defW
		state.Height = defH
	}
	return state
}

func saveToolWindowState(fileName string, state ToolWindowState) {
	if fileName == "" {
		return
	}
	dir := appDataDir()
	_ = os.MkdirAll(dir, 0755)
	path := filepath.Join(dir, fileName)
	data, err := json.MarshalIndent(state, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, data, 0644)
	}
}

func makeFloatingToolbarScript(storageKey string, alignRight bool, enableReload bool) string {
	return fmt.Sprintf(`
(function() {
  if (window.top !== window.self) return;

  function initToolbar() {
    if (document.getElementById('chzzk-floating-toolbar')) return;

    var container = document.documentElement || document.body;
    if (!container) {
      setTimeout(initToolbar, 50);
      return;
    }

    if (!document.getElementById('chzzk-floating-toolbar-style')) {
      var style = document.createElement('style');
      style.id = 'chzzk-floating-toolbar-style';
      style.textContent = [
        '#chzzk-floating-toolbar {',
        '  position: fixed !important;',
        '  display: flex !important;',
        '  gap: calc(5px * var(--chzzk-pin-scale, 1)) !important;',
        '  align-items: center !important;',
        '  z-index: 9999999 !important;',
        '  user-select: none !important;',
        '  -webkit-user-select: none !important;',
        '  touch-action: none !important;',
        '}',
        '#chzzk-floating-toolbar button {',
        '  width: calc(28px * var(--chzzk-pin-scale, 1)) !important;',
        '  height: calc(28px * var(--chzzk-pin-scale, 1)) !important;',
        '  border-radius: calc(7px * var(--chzzk-pin-scale, 1)) !important;',
        '  background: #161F2E !important;',
        '  border: 1.5px solid #334155 !important;',
        '  color: #94A3B8 !important;',
        '  font-size: calc(13px * var(--chzzk-pin-scale, 1)) !important;',
        '  cursor: grab !important;',
        '  display: flex !important;',
        '  align-items: center !important;',
        '  justify-content: center !important;',
        '  box-shadow: 0 4px 10px rgba(0, 0, 0, 0.35) !important;',
        '  transition: background 0.15s, border-color 0.15s, color 0.15s, box-shadow 0.15s !important;',
        '  outline: none !important;',
        '  padding: 0 !important;',
        '  margin: 0 !important;',
        '  line-height: 1 !important;',
        '}',
        '#chzzk-floating-toolbar button:hover {',
        '  background: #1E293B !important;',
        '  border-color: #475569 !important;',
        '  color: #F8FAFC !important;',
        '}',
        '#chzzk-floating-toolbar button.is-active {',
        '  background: #00FFA3 !important;',
        '  border-color: #00C77F !important;',
        '  color: #000000 !important;',
        '  box-shadow: 0 0 14px rgba(0, 255, 163, 0.7), 0 3px 8px rgba(0, 0, 0, 0.3) !important;',
        '}'
      ].join('\n');
      (document.head || container).appendChild(style);
    }

    var bar = document.createElement('div');
    bar.id = 'chzzk-floating-toolbar';

    var savedPos = null;
    try {
      var raw = localStorage.getItem('%s');
      if (raw) savedPos = JSON.parse(raw);
    } catch(e) {}

    var pinBtn = document.createElement('button');
    pinBtn.id = 'chzzk-floating-pin-btn';
    pinBtn.title = '항상 위에 고정 (드래그하여 위치 이동)';
    pinBtn.innerHTML = '&#x1F4CC;';
    bar.appendChild(pinBtn);

    var enableReload = %t;
    var reloadBtn = null;
    if (enableReload) {
      reloadBtn = document.createElement('button');
      reloadBtn.id = 'chzzk-floating-reload-btn';
      reloadBtn.title = '화면 새로고침 (드래그하여 위치 이동)';
      reloadBtn.innerHTML = '&#x1F504;';
      bar.appendChild(reloadBtn);
    }

    var isDragging = false;
    var desiredPos = savedPos && typeof savedPos.top === 'number' && typeof savedPos.left === 'number'
      ? { left: savedPos.left, top: savedPos.top } : null;
    var startX = 0, startY = 0;
    var offsetX = 0, offsetY = 0;
    var hasMoved = false;

    bar.addEventListener('mousedown', function(e) {
      if (e.button !== 0) return;
      isDragging = true;
      hasMoved = false;
      startX = e.clientX;
      startY = e.clientY;
      var rect = bar.getBoundingClientRect();

      // [UI 배율(zoom) 좌표 독립성 보장 - 0.6.3-alpha2 긴급패치]
      // 플로팅 툴바(#chzzk-floating-toolbar)는 document.documentElement(<html>) 직속으로 마운트됩니다.
      // 설정에서 독 화면 크기(document.body.style.zoom: 1.0, 1.2, 1.35)를 변경하더라도,
      // <body> 바깥의 <html> 직속 fixed 요소이므로 body zoom의 CSS 상속을 받지 않고
      // 항상 순수 뷰포트 절대 좌표계(1.0x)에서 렌더링됩니다.
      // 과거(0.6.3-alpha1)에 body zoom을 고려한다는 의도로 clientX, rect.left, window.innerWidth를
      // zoom으로 나누면서 마우스 포인터와 툴바 좌표 사이에 역보정 오차가 발생하여
      // 드래그 시작 즉시 버튼이 좌측으로 튕기거나 밀려나는(offset jump) 결함이 있었습니다.
      // 따라서 뷰포트 기준 좌표(e.clientX, rect.left, window.innerWidth)를 1:1 그대로 사용하여
      // 어떤 UI 배율 설정에서도 마우스 커서와 버튼 위치가 완벽히 밀착되도록 유지합니다.
      offsetX = e.clientX - rect.left;
      offsetY = e.clientY - rect.top;
      if (reloadBtn) reloadBtn.style.cursor = 'grabbing';
      pinBtn.style.cursor = 'grabbing';
      e.preventDefault();

      function onMouseMove(moveEvent) {
        if (!isDragging) return;
        var dx = moveEvent.clientX - startX;
        var dy = moveEvent.clientY - startY;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
          hasMoved = true;
        }
        if (!hasMoved) return;
        var maxW = window.innerWidth - bar.offsetWidth;
        var maxH = window.innerHeight - bar.offsetHeight;
        var newLeft = Math.max(0, Math.min(maxW, moveEvent.clientX - offsetX));
        var newTop = Math.max(0, Math.min(maxH, moveEvent.clientY - offsetY));
        bar.style.left = newLeft + 'px';
        bar.style.top = newTop + 'px';
        bar.style.right = 'auto';
      }

      function onMouseUp() {
        if (!isDragging) return;
        isDragging = false;
        if (reloadBtn) reloadBtn.style.cursor = 'grab';
        pinBtn.style.cursor = 'grab';
        document.removeEventListener('mousemove', onMouseMove);
        document.removeEventListener('mouseup', onMouseUp);
        if (hasMoved) {
          try {
            var rect = bar.getBoundingClientRect();
            desiredPos = { left: rect.left, top: rect.top };
            localStorage.setItem('%s', JSON.stringify({ left: rect.left, top: rect.top }));
          } catch(err) {}
          setTimeout(function() { hasMoved = false; }, 50);
        }
      }

      document.addEventListener('mousemove', onMouseMove);
      document.addEventListener('mouseup', onMouseUp);
    });

    if (reloadBtn) {
      reloadBtn.addEventListener('click', function(e) {
        e.stopPropagation();
        e.preventDefault();
        if (hasMoved) { hasMoved = false; return; }
        location.reload();
      });
    }

    pinBtn.addEventListener('click', function(e) {
      e.stopPropagation();
      e.preventDefault();
      if (hasMoved) { hasMoved = false; return; }
      if (window.chrome && window.chrome.webview) {
        window.chrome.webview.postMessage('toggle-topmost');
      }
    });

    container.appendChild(bar);

    function fitToolbar() {
      var left = desiredPos ? desiredPos.left : (%t ? window.innerWidth - bar.offsetWidth - 14 : 14);
      var top = desiredPos ? desiredPos.top : window.innerHeight - bar.offsetHeight - 14;
      bar.style.left = Math.max(0, Math.min(left, window.innerWidth - bar.offsetWidth)) + 'px';
      bar.style.top = Math.max(0, Math.min(top, window.innerHeight - bar.offsetHeight)) + 'px';
      bar.style.right = 'auto';
    }
    window.addEventListener('resize', fitToolbar);
    fitToolbar();

    window.__updatePinScale = function(scale) {
      var s = parseFloat(scale);
      if (!isFinite(s) || s <= 0) {
        s = parseFloat(document.body && document.body.style.zoom) || 1.0;
      }
      var pinScale = Math.max(0.5, 1 + (s - 1) * 0.5);
      document.documentElement.style.setProperty('--chzzk-pin-scale', String(Math.round(pinScale * 1000) / 1000));
      fitToolbar();
    };
    window.__updatePinScale();

    window.__updateTopmostUI = function(isTopmost) {
      var b = document.getElementById('chzzk-floating-pin-btn');
      if (!b) return;
      if (isTopmost) {
        b.classList.add('is-active');
        b.title = '항상 위 고정 활성화됨 (클릭 시 해제, 드래그 이동 가능)';
      } else {
        b.classList.remove('is-active');
        b.title = '항상 위에 고정 (드래그하여 위치 이동)';
      }
    };

    if (window.chrome && window.chrome.webview) {
      window.chrome.webview.postMessage('get-topmost-state');
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initToolbar);
  } else {
    initToolbar();
  }
  window.addEventListener('load', initToolbar);
  setTimeout(initToolbar, 300);
  setTimeout(initToolbar, 1000);
})();
`, storageKey, enableReload, storageKey, alignRight)
}

// RunToolWebview: 치지직 팝업 툴(채팅창, 리모컨 등) 공통 실행 함수
const publicCollabExpiryTimer = 0x4346

type publicCollabNavigationSink struct {
	begin func(uint64)
}

// Reuse the ICoreWebView2NavigationStartingEventHandler ABI already
// registered by the isolated link viewer.
func (s *publicCollabNavigationSink) Invoke(_ *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
	// ICoreWebView2NavigationStartingEventArgs::get_NavigationId (slot 9).
	if args == nil {
		return 0x80004003
	}
	vtable := *(**[10]edge.ComProc)(args)
	var id uint64
	hr, _, _ := vtable[9].Call(uintptr(args), uintptr(unsafe.Pointer(&id)))
	if hr == 0 {
		s.begin(id)
	}
	return 0
}

func watchPublicCollabNavigation(chromium *edge.Chromium, begin func(uint64)) (func(), error) {
	view, err := chromium.GetController().GetCoreWebView2()
	if err != nil || view == nil {
		return nil, fmt.Errorf("Collab chat WebView unavailable")
	}
	// ICoreWebView2::add_NavigationStarting / remove_NavigationStarting.
	vtable := *(**[9]edge.ComProc)(unsafe.Pointer(view))
	ptr := uintptr(unsafe.Pointer(view))
	sink := combridge.New[linkNavigationStartHandler](&publicCollabNavigationSink{begin})
	var token uint64
	hr, _, _ := vtable[7].Call(ptr, sink.Ref(), uintptr(unsafe.Pointer(&token)))
	if hr != 0 {
		sink.Close()
		view.Release()
		return nil, fmt.Errorf("Collab chat NavigationStarting error 0x%X", uint32(hr))
	}
	return func() {
		vtable[8].Call(ptr, uintptr(token))
		sink.Close()
		view.Release()
	}, nil
}

func publicCollabNavigationComplete(args *edge.ICoreWebView2NavigationCompletedEventArgs, expected uint64) bool {
	// The wrapper exposes neither getter; base ABI slots 3 and 5.
	vtable := *(**[6]edge.ComProc)(unsafe.Pointer(args))
	ptr := uintptr(unsafe.Pointer(args))
	var id uint64
	var success int32
	idErr, _, _ := vtable[5].Call(ptr, uintptr(unsafe.Pointer(&id)))
	successErr, _, _ := vtable[3].Call(ptr, uintptr(unsafe.Pointer(&success)))
	return idErr == 0 && successErr == 0 && id == expected && success != 0
}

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
				ForceForegroundWindow(existingHwnd, false)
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
			overlay.setBackgroundOpacity(min(max(*cfg.OverlayLayer.BackgroundOpacity, 0), 100))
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
	state.X, state.Y = EnsureWindowVisible(state.X, state.Y, state.Width, state.Height)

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

	if hIcon != 0 {
		procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_SMALL), uintptr(hIcon))
		procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_BIG), uintptr(hIcon))
	}

	// 시스템 메뉴(창 우클릭 / 타이틀 메뉴)에 '📌 항상 위에 고정' 등록
	hSysMenu, _, _ := procGetSystemMenu.Call(hwnd, 0)
	if hSysMenu != 0 {
		procAppendMenuW.Call(hSysMenu, uintptr(MF_SEPARATOR), 0, 0)
		menuText, _ := syscall.UTF16PtrFromString("📌 항상 위에 고정")
		procAppendMenuW.Call(hSysMenu, 0 /* MF_STRING */, IDM_REMOTE_TOPMOST, uintptr(unsafe.Pointer(menuText)))
	}

	if overlay == nil {
		updateWindowTitle(hwnd, cfg.Title, isTopmost)
		updateSystemMenuTopmost(hwnd, isTopmost, IDM_REMOTE_TOPMOST)
	}
	applyDarkTheme(hwnd)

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

func redactURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "<redacted-url>"
	}
	return u.Scheme + "://" + u.Host + "/<redacted>"
}

func isNaverOriginHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	return h == "naver.com" || strings.HasSuffix(h, ".naver.com")
}

func isLoopbackHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func isTrustedWebMessageSource(source, expectedURL string) bool {
	srcU, srcOk := overlayURL(source)
	expU, expOk := overlayURL(expectedURL)
	if !srcOk || !expOk {
		return false
	}
	srcScheme := strings.ToLower(srcU.Scheme)
	expScheme := strings.ToLower(expU.Scheme)
	if srcScheme != expScheme {
		return false
	}
	if strings.EqualFold(srcU.Host, expU.Host) {
		return true
	}
	if expScheme == "https" && isNaverOriginHost(expU.Hostname()) {
		return isNaverOriginHost(srcU.Hostname())
	}
	if expScheme == "http" && isLoopbackHost(expU.Hostname()) && isLoopbackHost(srcU.Hostname()) {
		return srcU.Port() == expU.Port()
	}
	return false
}

// hardenWebViewSettings: WebView2 인스턴스의 DevTools/HostObjects/비밀번호 자동저장을 비활성화하고 권한을 거부합니다.
func hardenWebViewSettings(chromium *edge.Chromium) {
	if chromium == nil {
		return
	}
	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		defer settings.Release()
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutAreHostObjectsAllowed(false)
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreDefaultScriptDialogsEnabled(false)
		if s4 := settings.GetICoreWebView2Settings4(); s4 != nil {
			defer s4.Vtbl.Release.Call(uintptr(unsafe.Pointer(s4)))
			_ = s4.PutIsPasswordAutosaveEnabled(false)
			_ = s4.PutIsGeneralAutofillEnabled(false)
		}
	}
	chromium.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
}

func runChatWebview(channelId string, overlay bool, layer OverlayLayer) {
	if channelId == "" {
		LogWarn("[Chat Webview] 채널을 확인하지 못해 채팅창을 열지 않았습니다.")
		return
	}
	targetUrl := fmt.Sprintf("https://chzzk.naver.com/live/%s/chat", channelId)
	LogInfo("[Chat Webview] 치지직 채팅창 구동 요청 (overlay: %v)", overlay)

	profileDir := filepath.Join(appDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0755)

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
			cfg.ProfileDir = filepath.Join(appDataDir(), "collab_renderer_overlay_profile")
		} else {
			configureOverlayLogin(&cfg, layer)
		}
	}
	RunToolWebview(cfg)
}

func findWindowByClass(className string) uintptr {
	classNamePtr, _ := syscall.UTF16PtrFromString(className)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classNamePtr)), 0)
	return hwnd
}

func bringWindowByClass(className string) bool {
	hwnd := findWindowByClass(className)
	if hwnd != 0 {
		ForceForegroundWindow(hwnd, false)
		return true
	}
	return false
}

// IsChatWindowOpen: 치지직 채팅창이 현재 열려 있는지 확인
func IsChatWindowOpen() bool {
	return ChatWindow.State() != "closed"
}

// 공식·커스텀 리모컨 창

// RunRemoteWebview: 치지직 공식 리모컨 웹뷰 창 실행
func RunRemoteWebview(channelId string) {
	targetUrl := "https://studio.chzzk.naver.com"
	if channelId != "" {
		targetUrl = fmt.Sprintf("https://studio.chzzk.naver.com/%s/remotecontrol", channelId)
	}
	LogInfo("[Remote Webview] 치지직 리모컨 창 구동 요청 (Channel ID: %s, URL: %s)", channelId, targetUrl)

	profileDir := filepath.Join(appDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0755)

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

	profileDir := filepath.Join(appDataDir(), "webview_profile")
	_ = os.MkdirAll(profileDir, 0755)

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
