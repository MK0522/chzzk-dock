//go:build windows

package core

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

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
	hr, _, _ := syscall.SyscallN(baseVtbl[0], uintptr(unsafe.Pointer(base)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&view)))
	if hr != 0 || view == nil {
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
	dockThemeMsg                      = 0x8000 + 117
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

func fitWindowToWorkArea(x, y, width, height int, work RECT, center bool) (int, int, int, int) {
	left, top, right, bottom := int(work.Left), int(work.Top), int(work.Right), int(work.Bottom)
	width, height = min(width, right-left), min(height, bottom-top)
	if center {
		x, y = left+(right-left-width)/2, top+(bottom-top-height)/2
	}
	return max(left, min(x, right-width)), max(top, min(y, bottom-height)), width, height
}

func visibleWindowBounds(x, y, width, height int) (int, int, int, int) {
	title := RECT{int32(x + 50), int32(y), int32(x + width - 50), int32(y + 40)}
	monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&title)), 0)
	center := monitor == 0 || x == 0 && y == 0
	if center {
		primary := RECT{0, 0, 1, 1}
		monitor, _, _ = procMonitorFromRect.Call(uintptr(unsafe.Pointer(&primary)), 1)
	}
	var mi MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return 0, 0, width, height
	}
	return fitWindowToWorkArea(x, y, width, height, mi.RcWork, center)
}

func activateWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, 9 /* SW_RESTORE */)
	procSetForegroundWindow.Call(hwnd)
	procBringWindowToTop.Call(hwnd)
}

// ForceForegroundWindow: 지정된 윈도우 창을 화면 최상단으로 강제 포커스/활성화
func ForceForegroundWindow(hwnd uintptr, isTopmost bool) {
	activateWindow(hwnd)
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

// PostWindowTheme sends a visual-only change to the expected Dock process.
func PostWindowTheme(className string, pid uint32, dark bool) {
	if className == "" || pid == 0 {
		return
	}
	hwnd := findWindowByClass(className)
	if hwnd == 0 {
		return
	}
	var owner uint32
	user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	if owner != pid {
		return
	}
	var value uintptr
	if dark {
		value = 1
	}
	procPostMessageW.Call(hwnd, dockThemeMsg, value, 0)
}

// officialChatThemeScript delegates to CHZZK's own theme provider.
// Only the exact normal popup path can change the profile's theme key.
func officialChatThemeScript(targetURL string, dark bool) string {
	u, err := url.Parse(targetURL)
	if err != nil || u.Scheme != "https" || u.Host != "chzzk.naver.com" || u.User != nil || u.Opaque != "" {
		return ""
	}
	parts := strings.Split(u.EscapedPath(), "/")
	if len(parts) != 4 || parts[1] != "live" || !ValidCollabChannelID(parts[2]) || parts[3] != "chat" {
		return ""
	}
	path, _ := json.Marshal(u.EscapedPath())
	mode := `"light"`
	if dark {
		mode = `"dark"`
	}
	return `(()=>{if(window.top!==window||location.origin!=="https://chzzk.naver.com"||location.pathname!==` + string(path) + `)return;try{const mode=` + mode + `;const oldValue=localStorage.getItem("theme");if(oldValue!==mode)localStorage.setItem("theme",mode);window.dispatchEvent(new StorageEvent("storage",{key:"theme",oldValue,newValue:mode,storageArea:localStorage,url:location.href}));}catch{}})();`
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

// GetSharedBrowserArgs: dock_profile / webview_profile을 사용하는 일반 창들의 브라우저 인자를 통일하여 0x8007139F 충돌을 방지합니다.
func GetSharedBrowserArgs() []string {
	if !LoadSettings().IsEnableGPU() {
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
	if !LoadSettings().IsEnableGPU() {
		args = append(args, "--disable-gpu")
	}
	return args
}

const IDM_REMOTE_TOPMOST = 0x1001

func setWindowIcons(hwnd, hIcon uintptr) {
	if hIcon == 0 {
		return
	}
	procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_SMALL), hIcon)
	procSendMessageW.Call(hwnd, uintptr(WM_SETICON), uintptr(ICON_BIG), hIcon)
}

func appendTopmostSystemMenu(hwnd, cmdId uintptr) {
	hSysMenu, _, _ := procGetSystemMenu.Call(hwnd, 0)
	if hSysMenu == 0 {
		return
	}
	procAppendMenuW.Call(hSysMenu, uintptr(MF_SEPARATOR), 0, 0)
	menuText, _ := syscall.UTF16PtrFromString("📌 항상 위에 고정")
	procAppendMenuW.Call(hSysMenu, 0 /* MF_STRING */, cmdId, uintptr(unsafe.Pointer(menuText)))
}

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
		flag := uintptr(0) // MF_BYCOMMAND | MF_UNCHECKED
		if topmost {
			flag = uintptr(8) // MF_BYCOMMAND | MF_CHECKED
		}
		procCheckMenuItem.Call(hSysMenu, cmdId, flag)
	}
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
	path := filepath.Join(AppDataDir(), fileName)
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
	dir := AppDataDir()
	_ = os.MkdirAll(dir, 0700)
	path := filepath.Join(dir, fileName)
	data, err := json.MarshalIndent(state, "", "  ")
	if err == nil {
		_ = os.WriteFile(path, data, 0600)
	}
}

func redactURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "<invalid-url>"
	}
	path := u.Path
	if strings.Contains(strings.ToLower(path), "/overlay/") {
		path = "/overlay/[가림]"
	}
	return u.Scheme + "://" + u.Host + path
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

func findWindowByClass(className string) uintptr {
	classNamePtr, _ := syscall.UTF16PtrFromString(className)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classNamePtr)), 0)
	return hwnd
}

func bringWindowByClass(className string) bool {
	hwnd := findWindowByClass(className)
	if hwnd != 0 {
		activateWindow(hwnd)
		return true
	}
	return false
}

// IsChatWindowOpen: 치지직 채팅창이 현재 열려 있는지 확인
func IsChatWindowOpen() bool {
	return ChatWindow.State() != "closed"
}

// 공식·커스텀 리모컨 창
