package core

import (
	_ "embed"
	"fmt"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:embed chat_overlay.js
var chatOverlayScript string

const (
	overlayClassName              = "ChzzkChatOverlayWindowClass"
	overlayPopupStyle             = 0x80000000 | 0x02000000 | 0x04000000
	overlayActivateMessage        = 0x8000 + 71 // WM_APP
	overlayDragMessage            = 0x8000 + 72
	overlayHotkeyID               = 51
	adPostponeHotkeyID            = 52
	overlaySetModeMessage         = 0x8000 + 73
	overlayTrayCycleMessage       = 0x8000 + 74
	overlayTrayModeMessage        = 0x8000 + 75
	overlayFailureMessage         = 0x8000 + 76
	overlayOrderMessage           = 0x8000 + 77
	overlayAppearanceMessage      = 0x8000 + 78
	overlayTraySetModeMessage     = 0x8000 + 79
	overlaySurfaceReadyMessage    = 0x8000 + 80
	overlayDonationMessage        = 0x8000 + 83
	overlayColorMessage           = 0x8000 + 81
	overlayShortcutMessage        = 0x8000 + 82
	overlayRestartMessage         = 0x8000 + 84
	overlayScaleMessage           = 0x8000 + 85
	overlayCaptureMessage         = 0x8000 + 86
	overlayHudVisibleMessage      = 0x8000 + 87
	overlayHudSnapMessage         = 0x8000 + 88
	adPostponeShortcutMessage     = 0x8000 + 89
	overlayReloadMessage          = 0x8000 + 90
	overlayWarmMessage            = 0x8000 + 91
	overlayBatchAppearanceMessage = 0x8000 + 92
	overlayWarmTimer              = 0x4345
	overlayWarmDuration           = 45 * time.Second
	overlayLayered                = 0x00080000
	overlayToolWindow             = 0x00000080
	overlayTransparent            = 0x00000020
	overlayNoActivate             = 0x08000000
	overlayExStyle                = ^uintptr(19) // GWL_EXSTYLE (-20)
	wdaNone                       = 0x00000000
	wdaExcludeFromCapture         = 0x00000011
)

type overlayMode uint8

const (
	overlayPass overlayMode = iota
	overlayArrange
	overlayInteract
)

var (
	registerOverlayHotkey     = user32.NewProc("RegisterHotKey")
	getOverlayStyle           = user32.NewProc("GetWindowLongW")
	setOverlayStyle           = user32.NewProc("SetWindowLongW")
	setOverlayAlpha           = user32.NewProc("SetLayeredWindowAttributes")
	setOverlayCapture         = user32.NewProc("SetCapture")
	releaseOverlayCapture     = user32.NewProc("ReleaseCapture")
	getOverlayAsyncKey        = user32.NewProc("GetAsyncKeyState")
	setOverlayCursor          = user32.NewProc("SetCursor")
	extendOverlayFrame        = dwmapiDLL.NewProc("DwmExtendFrameIntoClientArea")
	redrawOverlayWindow       = user32.NewProc("RedrawWindow")
	setOverlayDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	setOverlayProperty        = user32.NewProc("SetPropW")
	getOverlayProperty        = user32.NewProc("GetPropW")
	removeOverlayProperty     = user32.NewProc("RemovePropW")
	overlayParkedProperty, _  = syscall.UTF16PtrFromString("ChzzkDockOverlayParked")
	rtlGetVersionProc         = syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
)

type osVersionInfoW struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformId        uint32
	CSDVersion        [128]uint16
}

// SupportsExcludeFromCapture reports whether the host OS supports WDA_EXCLUDEFROMCAPTURE (Windows 10 2004 / build 19041+).
func SupportsExcludeFromCapture() bool {
	var info osVersionInfoW
	info.OSVersionInfoSize = uint32(unsafe.Sizeof(info))
	status, _, _ := rtlGetVersionProc.Call(uintptr(unsafe.Pointer(&info)))
	if status != 0 {
		return false
	}
	return info.MajorVersion > 10 || (info.MajorVersion == 10 && info.BuildNumber >= 19041)
}

type chatOverlayWindow struct {
	hwnd                      uintptr
	chromium                  *edge.Chromium
	state                     *ToolWindowState
	mode                      overlayMode
	previousForeground        uintptr
	reloaded                  bool
	restart                   bool
	target                    string
	resizeDrag                *overlayResizeDrag
	lastViewport              edge.Rect
	lastCrop                  overlayCrop
	windowOpacity             int
	donationBackgroundOpacity int
	backgroundColor           uint32
	backgroundOpacity         int
	chatScale                 int
	stateFileName             string
	surfaceReady              bool
	excludeFromCapture        bool
	isAdHud                   bool
	hudActive                 bool
	hudPreviewOnly            bool
	warmChat                  bool
	parkedUntil               time.Time
}

func overlayNeedsLayered(mode overlayMode, opacity int) bool {
	return mode == overlayPass || opacity < 100
}

func overlayModeExStyle(base uintptr, mode overlayMode, opacity int) uintptr {
	// Hide overlay windows from Alt+Tab and the taskbar across all modes.
	style := (base &^ (overlayLayered | overlayTransparent | overlayNoActivate | WS_EX_APPWINDOW_VAL)) | overlayToolWindow
	if mode == overlayPass {
		style |= overlayTransparent | overlayNoActivate
	}
	// Only enable WS_EX_LAYERED when click-through or window opacity needs it.
	// Keeping edit mode on pure DWM DirectComposition at 100% opacity avoids
	// layered redirection surface reallocations (white flashes) during resize.
	if overlayNeedsLayered(mode, opacity) {
		style |= overlayLayered
	}
	return style
}

func (o *chatOverlayWindow) extendFrame() {
	margins := [4]int32{-1, -1, -1, -1}
	result, _, _ := extendOverlayFrame.Call(o.hwnd, uintptr(unsafe.Pointer(&margins)))
	if int32(result) < 0 {
		LogWarn("[Chat Overlay] DWM transparency unavailable: 0x%08x", uint32(result))
	}
}

func (o *chatOverlayWindow) initialize(chromium *edge.Chromium, layer OverlayLayer) {
	o.chromium = chromium
	chromium.SetBackgroundColour(0, 0, 0, 0)
	o.resizeWebView()
	o.extendFrame()
	mode := overlayMode(CurrentOverlayMode())
	if loaded, err := LoadOverlayMode(); err == nil && loaded <= uint32(overlayInteract) {
		mode = overlayMode(loaded)
	}
	if tray := overlayTrayWindow(); tray != 0 {
		var trayMode uintptr
		if ok, _, _ := user32.NewProc("SendMessageTimeoutW").Call(tray, overlayTrayModeMessage, 0, 0, 0x0002 /* SMTO_ABORTIFHUNG */, 500, uintptr(unsafe.Pointer(&trayMode))); ok != 0 && trayMode <= uintptr(overlayInteract) {
			mode = overlayMode(trayMode)
		}
	}
	o.setMode(overlayMode(layer.EffectiveMode(uint32(mode))))
	o.applyCaptureExclusion()
}

func (o *chatOverlayWindow) applyCaptureExclusion() {
	if o.hwnd == 0 {
		return
	}
	affinity := uintptr(wdaNone)
	if o.excludeFromCapture {
		if !SupportsExcludeFromCapture() {
			LogWarn("[Chat Overlay] WDA_EXCLUDEFROMCAPTURE requires Windows 10 2004+; keeping window capturable")
			return
		}
		affinity = wdaExcludeFromCapture
	}
	if ok, _, err := setOverlayDisplayAffinity.Call(o.hwnd, affinity); ok == 0 {
		LogWarn("[Chat Overlay] SetWindowDisplayAffinity(%d) failed: %v", affinity, err)
	}
}

func (o *chatOverlayWindow) setMode(mode overlayMode) {
	if o.resizeDrag != nil && mode != overlayArrange {
		o.finishResizeDrag(false)
	}
	styleMode := mode
	if o.isAdHud && (mode == overlayInteract || o.hudPreviewOnly) {
		// Keep the midroll ad HUD click-through in Interact mode or standalone preview; only Arrange exposes drag handles.
		styleMode = overlayPass
	}
	if o.mode == overlayPass && styleMode != overlayPass {
		foreground, _, _ := procGetForegroundWindow.Call()
		if foreground != o.hwnd {
			o.previousForeground = foreground
		}
	}
	style, _, _ := getOverlayStyle.Call(o.hwnd, overlayExStyle)
	opacity := o.windowOpacity
	style = overlayModeExStyle(style, styleMode, opacity)
	setOverlayStyle.Call(o.hwnd, overlayExStyle, style)
	if style&overlayLayered != 0 {
		alpha := uintptr((opacity*255 + 50) / 100)
		if ok, _, err := setOverlayAlpha.Call(o.hwnd, 0, alpha, 0x02 /* LWA_ALPHA */); ok == 0 {
			LogWarn("[Chat Overlay] opacity setup failed: %v", err)
			if styleMode == overlayPass {
				styleMode = overlayInteract
			}
			fallbackStyle := overlayModeExStyle(style, styleMode, 100) &^ overlayLayered
			setOverlayStyle.Call(o.hwnd, overlayExStyle, fallbackStyle)
		}
	}
	o.mode = mode
	if styleMode == overlayPass && o.previousForeground != 0 {
		foreground, _, _ := procGetForegroundWindow.Call()
		if foreground == o.hwnd {
			procSetForegroundWindow.Call(o.previousForeground)
		}
	}
	procSetWindowPos.Call(o.hwnd, 0, 0, 0, 0, 0, 0x0037 /* FRAMECHANGED | NOACTIVATE | NOZORDER | NOMOVE | NOSIZE */)
	o.extendFrame()
	borderColor := uint32(0xfffffffe) // DWMWA_COLOR_NONE
	cornerPreference := uint32(1)     // DWMWCP_DONOTROUND
	procDwmSetWindowAttribute.Call(o.hwnd, 34, uintptr(unsafe.Pointer(&borderColor)), 4)
	procDwmSetWindowAttribute.Call(o.hwnd, 33, uintptr(unsafe.Pointer(&cornerPreference)), 4)
	o.applyCaptureExclusion()
	o.updatePage()
	if o.isAdHud {
		if (!o.hudPreviewOnly && o.mode == overlayArrange) || o.hudActive {
			if o.chromium != nil {
				setWebViewMemoryTarget(o.chromium, false)
				_ = o.chromium.Show()
			}
			procShowWindow.Call(o.hwnd, 4 /* SW_SHOWNOACTIVATE */)
		} else {
			if o.chromium != nil {
				_ = o.chromium.Hide()
				setWebViewMemoryTarget(o.chromium, true)
			}
			procShowWindow.Call(o.hwnd, 0 /* SW_HIDE */)
		}
	}
}

// Pack numeric values rather than a pointer: overlays may run in a child process.
type overlayAppearance struct {
	window, background, donation, scale int
	color                               uint32
}

func (a overlayAppearance) pack() (uintptr, uintptr) {
	return uintptr(a.window | a.background<<7 | a.donation<<14 | (a.scale-100)<<21), uintptr(a.color)
}

func unpackOverlayAppearance(wParam, lParam uintptr) (overlayAppearance, bool) {
	a := overlayAppearance{window: int(wParam & 127), background: int(wParam >> 7 & 127),
		donation: int(wParam >> 14 & 127), scale: 100 + int(wParam>>21&127), color: uint32(lParam)}
	return a, wParam>>28 == 0 && a.window <= 100 && a.background <= 100 && a.donation <= 100 && a.scale <= 170 && lParam <= 0xffffff
}

func (o *chatOverlayWindow) applyAppearance(a overlayAppearance) {
	opacityChanged := o.windowOpacity != a.window
	if !opacityChanged && o.backgroundOpacity == a.background && o.donationBackgroundOpacity == a.donation && o.chatScale == a.scale && o.backgroundColor == a.color {
		return
	}
	o.windowOpacity, o.backgroundOpacity, o.donationBackgroundOpacity, o.chatScale, o.backgroundColor = a.window, a.background, a.donation, a.scale, a.color
	if opacityChanged {
		o.setMode(o.mode) // also publishes the page update
	} else {
		o.updatePage()
	}
}

func (o *chatOverlayWindow) setBackgroundOpacity(percent int) {
	o.backgroundOpacity = percent
}

func (o *chatOverlayWindow) pageStateArguments() string {
	crop := o.state.OverlayCrop.normalized()
	background := 0
	if o.mode != overlayInteract || o.isAdHud {
		background = o.backgroundOpacity
	}
	scale := o.chatScale
	if scale < 100 || scale > 170 {
		scale = 100
	}
	return fmt.Sprintf(`%d, %d, [%d, %d, %d, %d], "#%06x", %d, %d`, o.mode, background, crop.Left, crop.Top, crop.Right, crop.Bottom, o.backgroundColor, o.donationBackgroundOpacity, scale)
}

func (o *chatOverlayWindow) persistBounds() {
	if o.state == nil || o.stateFileName == "" || o.hwnd == 0 || o.hudPreviewOnly {
		return
	}
	var rect RECT
	if ok, _, _ := procGetWindowRect.Call(o.hwnd, uintptr(unsafe.Pointer(&rect))); ok != 0 {
		w := int(rect.Right - rect.Left)
		h := int(rect.Bottom - rect.Top)
		if w >= minOverlayWidth && h >= minOverlayHeight {
			o.state.X = int(rect.Left)
			o.state.Y = int(rect.Top)
			o.state.Width = w
			o.state.Height = h
		}
	}
	saveToolWindowState(o.stateFileName, *o.state)
}

func (o *chatOverlayWindow) updatePage() {
	if o.chromium != nil {
		o.chromium.Eval("window.chzzkDockOverlay?.update(" + o.pageStateArguments() + ")")
	}
}

func overlayWindowParked(hwnd uintptr) bool {
	value, _, _ := getOverlayProperty.Call(hwnd, uintptr(unsafe.Pointer(overlayParkedProperty)))
	return value != 0
}

// Park only trusted chat and the local HUD preview. Third-party overlays still close on OFF.
func (o *chatOverlayWindow) park() bool {
	if o.chromium == nil || o.chromium.GetController() == nil {
		return false
	}
	hwnd := o.hwnd
	if ok, _, _ := setOverlayProperty.Call(hwnd, uintptr(unsafe.Pointer(overlayParkedProperty)), 1); ok == 0 {
		return false
	}
	if ok, _, _ := setOverlayMonitorTimer.Call(hwnd, overlayWarmTimer, uintptr(overlayWarmDuration.Milliseconds()), 0); ok == 0 {
		removeOverlayProperty.Call(hwnd, uintptr(unsafe.Pointer(overlayParkedProperty)))
		return false
	}
	o.parkedUntil = time.Now().Add(overlayWarmDuration)
	if o.resizeDrag != nil {
		o.finishResizeDrag(false)
	}
	_ = o.chromium.Hide()
	procShowWindow.Call(hwnd, 0 /* SW_HIDE */)
	return true
}

func (o *chatOverlayWindow) unpark() {
	if !o.parkedUntil.IsZero() {
		killOverlayMonitorTimer.Call(o.hwnd, overlayWarmTimer)
		removeOverlayProperty.Call(o.hwnd, uintptr(unsafe.Pointer(overlayParkedProperty)))
		o.parkedUntil = time.Time{}
	}
}

func (o *chatOverlayWindow) handleMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) (bool, uintptr) {
	switch msg {
	case 0x007E: // WM_DISPLAYCHANGE
		setOverlayMonitorTimer.Call(hwnd, overlayMonitorTimer, 300, 0)
	case 0x0113: // WM_TIMER
		if wParam == overlayWarmTimer {
			if !o.parkedUntil.IsZero() && !time.Now().Before(o.parkedUntil) {
				procSendMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
			}
			return true, 0
		}
		if wParam == overlayMonitorTimer {
			killOverlayMonitorTimer.Call(hwnd, overlayMonitorTimer)
			o.restoreMonitorPosition()
			return true, 0
		}
	case 0x0232: // WM_EXITSIZEMOVE: a manual move replaces the preferred position.
		o.rememberMonitorPosition()
		o.persistBounds()
	case 0x0083, 0x0085: // WM_NCCALCSIZE, WM_NCPAINT: no native frame.
		return true, 0
	case 0x0086: // WM_NCACTIVATE: skip the border repaint on focus changes.
		result, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, ^uintptr(0))
		return true, result
	case 0x0024: // WM_GETMINMAXINFO
		limits := (*MINMAXINFO)(unsafe.Pointer(lParam))
		limits.PtMinTrackSize = POINT{X: minOverlayWidth, Y: minOverlayHeight}
		return true, 0
	case 0x0020: // WM_SETCURSOR
		if o.resizeDrag != nil {
			cursor, _, _ := procLoadCursorW.Call(0, overlayResizeCursor(o.resizeDrag.hit))
			if cursor != 0 {
				setOverlayCursor.Call(cursor)
			}
			return true, 1
		}
	case 0x0200: // WM_MOUSEMOVE
		if o.resizeDrag != nil {
			o.updateResizeDrag()
			return true, 0
		}
	case 0x0202, 0x0215: // WM_LBUTTONUP, WM_CAPTURECHANGED
		if o.resizeDrag != nil {
			o.finishResizeDrag(false)
			return true, 0
		}
	case 0x0100: // WM_KEYDOWN
		if o.resizeDrag != nil && wParam == 0x1B /* VK_ESCAPE */ {
			o.finishResizeDrag(true)
			return true, 0
		}
	case overlayBatchAppearanceMessage:
		if appearance, ok := unpackOverlayAppearance(wParam, lParam); ok {
			o.applyAppearance(appearance)
		}
		return true, 0
	case overlayDonationMessage:
		if wParam <= 100 {
			o.donationBackgroundOpacity = int(wParam)
			o.updatePage()
		}
		return true, 0
	case overlayColorMessage:
		o.backgroundColor = uint32(wParam)
		o.updatePage()
		return true, 0
	case overlayScaleMessage:
		if wParam >= 100 && wParam <= 170 {
			o.chatScale = int(wParam)
			o.updatePage()
		}
		return true, 0
	case overlayAppearanceMessage:
		opacityChanged := wParam <= 100 && o.windowOpacity != int(wParam)
		if opacityChanged {
			o.windowOpacity = int(wParam)
		}
		if lParam <= 100 {
			o.setBackgroundOpacity(int(lParam))
		}
		if opacityChanged {
			o.setMode(o.mode)
		} else {
			o.updatePage()
		}
		return true, 0
	case overlaySetModeMessage:
		if wParam <= uintptr(overlayInteract) {
			if next := overlayMode(wParam); o.mode != next {
				o.setMode(next)
			}
		}
		return true, 0
	case overlayCaptureMessage:
		o.excludeFromCapture = wParam != 0
		o.applyCaptureExclusion()
		return true, 0
	case overlayWarmMessage:
		if !o.warmChat {
			return true, 0
		}
		if wParam == 0 {
			if o.park() {
				return true, 1
			}
			return true, 0
		}
		if o.parkedUntil.IsZero() {
			return true, 0
		}
		o.unpark()
		o.setMode(o.mode)
		_ = o.chromium.Show()
		procShowWindow.Call(hwnd, 4 /* SW_SHOWNOACTIVATE */)
		return true, 1
	case overlayHudVisibleMessage:
		o.hudActive = wParam != 0
		if !o.isAdHud {
			return true, 0
		}
		if o.hudPreviewOnly {
			if !o.hudActive {
				if !o.park() {
					procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
				}
				return true, 0
			}
			o.unpark()
		}
		if o.hudActive || (!o.hudPreviewOnly && o.mode == overlayArrange) {
			if o.chromium != nil {
				setWebViewMemoryTarget(o.chromium, false)
				_ = o.chromium.Show()
			}
			procShowWindow.Call(hwnd, 4 /* SW_SHOWNOACTIVATE */)
			procSetWindowPos.Call(hwnd, HWND_TOPMOST_VAL, 0, 0, 0, 0, 0x0013 /* NOMOVE | NOSIZE | NOACTIVATE */)
		} else {
			if o.chromium != nil {
				_ = o.chromium.Hide()
				setWebViewMemoryTarget(o.chromium, true)
			}
			procShowWindow.Call(hwnd, 0 /* SW_HIDE */)
		}
		return true, 0
	case overlayHudSnapMessage:
		o.snapToPreset(int(wParam))
		return true, 0
	case overlaySurfaceReadyMessage:
		// Refresh the layered surface after WebView2 has drawn its first frame.
		o.setMode(o.mode)
		o.lastViewport = edge.Rect{}
		o.resizeWebView()
		if o.chromium != nil {
			_ = o.chromium.NotifyParentWindowPositionChanged()
		}
		redrawOverlayWindow.Call(hwnd, 0, 0, 0x0181 /* INVALIDATE | ALLCHILDREN | UPDATENOW */)
		return true, 0
	case overlayActivateMessage:
		if !o.parkedUntil.IsZero() {
			return true, 0
		}
		if o.chromium != nil {
			if o.isAdHud {
				setWebViewMemoryTarget(o.chromium, false)
			}
			_ = o.chromium.Show()
		}
		procShowWindow.Call(hwnd, 4 /* SW_SHOWNOACTIVATE */)
		return true, 0
	case overlayReloadMessage:
		if o.chromium != nil && !o.isAdHud {
			o.chromium.Navigate(o.target)
		}
		return true, 0
	case overlayFailureMessage:
		if !o.parkedUntil.IsZero() {
			procSendMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
			return true, 0
		}
		if wParam == 1 && !o.reloaded && o.chromium != nil {
			o.reloaded = true
			o.chromium.Navigate(o.target)
		} else {
			o.restart = true
			procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
		}
		return true, 0
	case overlayRestartMessage:
		o.restart = true
		procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
		return true, 0
	case overlayDragMessage:
		if o.mode == overlayArrange {
			o.beginDrag(wParam != 0)
		}
		return true, 0
	}
	return false, 0
}

func (o *chatOverlayWindow) handleWebMessage(message string) {
	switch message {
	case "chat-overlay:surface-ready":
		if !o.surfaceReady {
			o.surfaceReady = true
			procPostMessageW.Call(o.hwnd, overlaySurfaceReadyMessage, 0, 0)
		}
	case "chat-overlay:drag", "chat-overlay:drag-crop":
		if o.mode == overlayArrange {
			flag := uintptr(0)
			if message == "chat-overlay:drag-crop" {
				flag = 1
			}
			procPostMessageW.Call(o.hwnd, overlayDragMessage, flag, 0)
		}
	case "ad-hud:show":
		procPostMessageW.Call(o.hwnd, overlayHudVisibleMessage, 1, 0)
	case "ad-hud:hide":
		procPostMessageW.Call(o.hwnd, overlayHudVisibleMessage, 0, 0)
	}
}

func (o *chatOverlayWindow) snapToPreset(posCode int) {
	if o.hwnd == 0 {
		return
	}
	var bounds RECT
	if ok, _, _ := procGetWindowRect.Call(o.hwnd, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	monitor, _, _ := getOverlayMonitor.Call(o.hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
	work, _, ok := overlayMonitorWork(monitor)
	if !ok {
		return
	}
	x, y := hudSnapCoords(work, bounds.Right-bounds.Left, posCode)
	x, y = overlayPositionInWorkArea(bounds, work, x, y)
	procSetWindowPos.Call(o.hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x0015 /* SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE */)
	if o.chromium != nil {
		_ = o.chromium.NotifyParentWindowPositionChanged()
	}
	o.rememberMonitorPosition()
	o.persistBounds()
}

func (o *chatOverlayWindow) beginDrag(cropRequested bool) {
	var pt POINT
	var bounds RECT
	gotCursor, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	gotBounds, _, _ := procGetWindowRect.Call(o.hwnd, uintptr(unsafe.Pointer(&bounds)))
	if gotCursor == 0 || gotBounds == 0 {
		return
	}

	const edge = 10
	hit := uintptr(2) // HTCAPTION: drag the whole window.
	if !o.isAdHud {
		switch {
		case pt.X < bounds.Left+edge:
			hit = 10 // HTLEFT
			if pt.Y < bounds.Top+edge {
				hit = 13 // HTTOPLEFT
			} else if pt.Y >= bounds.Bottom-edge {
				hit = 16 // HTBOTTOMLEFT
			}
		case pt.X >= bounds.Right-edge:
			hit = 11 // HTRIGHT
			if pt.Y < bounds.Top+edge {
				hit = 14 // HTTOPRIGHT
			} else if pt.Y >= bounds.Bottom-edge {
				hit = 17 // HTBOTTOMRIGHT
			}
		case pt.Y < bounds.Top+edge:
			hit = 12 // HTTOP
		case pt.Y >= bounds.Bottom-edge:
			hit = 15 // HTBOTTOM
		}
	}
	if hit == 2 {
		releaseOverlayCapture.Call()
		position := uintptr(uint16(pt.X)) | uintptr(uint16(pt.Y))<<16
		procSendMessageW.Call(o.hwnd, 0x00A1 /* WM_NCLBUTTONDOWN */, hit, position)
		return
	}
	// Resize directly via pointer capture instead of toggling WS_THICKFRAME +
	// WM_NCLBUTTONDOWN, which triggers DWM's framed resize surface and causes a
	// white background on transparent WebView2 overlays.
	lbtn, _, _ := getOverlayAsyncKey.Call(0x01 /* VK_LBUTTON */)
	if int16(lbtn) >= 0 {
		return
	}
	drag := &overlayResizeDrag{
		hit:    hit,
		origin: pt,
		start:  bounds,
		last:   bounds,
	}
	if o.state.OverlayCrop != nil {
		orig := *o.state.OverlayCrop
		drag.origCrop = &orig
	}
	alt, _, _ := getOverlayKeyState.Call(0x12 /* VK_MENU */)
	if cropRequested || int16(alt) < 0 {
		drag.crop = &overlayCropDrag{bounds: bounds, crop: o.state.OverlayCrop.normalized()}
	}
	o.resizeDrag = drag
	releaseOverlayCapture.Call()
	setOverlayCapture.Call(o.hwnd)
	if cursor, _, _ := procLoadCursorW.Call(0, overlayResizeCursor(hit)); cursor != 0 {
		setOverlayCursor.Call(cursor)
	}
}

func (o *chatOverlayWindow) updateResizeDrag() {
	drag := o.resizeDrag
	if drag == nil {
		return
	}
	lbtn, _, _ := getOverlayAsyncKey.Call(0x01 /* VK_LBUTTON */)
	if int16(lbtn) >= 0 {
		o.finishResizeDrag(false)
		return
	}
	var pt POINT
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return
	}
	proposed := overlayResizeRect(drag.start, drag.origin, pt, drag.hit)
	if drag.crop != nil {
		crop := drag.crop.sizing(overlayResizeEdge(drag.hit), &proposed)
		o.state.OverlayCrop = &crop
	}
	if proposed == drag.last {
		return
	}
	originMoved := proposed.Left != drag.last.Left || proposed.Top != drag.last.Top
	drag.last = proposed
	procSetWindowPos.Call(
		o.hwnd, 0,
		uintptr(proposed.Left), uintptr(proposed.Top),
		uintptr(proposed.Right-proposed.Left), uintptr(proposed.Bottom-proposed.Top),
		0x0014, // SWP_NOZORDER | SWP_NOACTIVATE
	)
	if originMoved && o.chromium != nil {
		_ = o.chromium.NotifyParentWindowPositionChanged()
	}
}

func (o *chatOverlayWindow) finishResizeDrag(cancel bool) {
	drag := o.resizeDrag
	if drag == nil {
		return
	}
	o.resizeDrag = nil
	releaseOverlayCapture.Call()
	if cancel {
		o.state.OverlayCrop = drag.origCrop
		procSetWindowPos.Call(
			o.hwnd, 0,
			uintptr(drag.start.Left), uintptr(drag.start.Top),
			uintptr(drag.start.Right-drag.start.Left), uintptr(drag.start.Bottom-drag.start.Top),
			0x0014,
		)
		if o.chromium != nil {
			o.resizeWebView()
			_ = o.chromium.NotifyParentWindowPositionChanged()
		}
		o.updatePage()
		return
	}
	o.rememberMonitorPosition()
	o.persistBounds()
	if overlayNeedsLayered(o.mode, o.windowOpacity) {
		redrawOverlayWindow.Call(o.hwnd, 0, 0, 0x0181 /* INVALIDATE | ALLCHILDREN | UPDATENOW */)
	}
}

var displayedOverlayMode atomic.Uint32
var overlayHotkeyRegistered atomic.Bool
var adPostponeHotkeyRegistered atomic.Bool
var OnAdPostponeHotkey func()

func InitializeOverlayMode() {
	mode, err := LoadOverlayMode()
	if err != nil {
		LogWarn("[Chat Overlay] mode restore: %v", err)
		return
	}
	displayedOverlayMode.Store(mode)
}

func overlayTrayWindow() uintptr {
	class, _ := syscall.UTF16PtrFromString("ChzzkPureTrayClass")
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	return hwnd
}

func CurrentOverlayMode() uint32 { return displayedOverlayMode.Load() }

func OverlayHotkeyAvailable() bool { return overlayHotkeyRegistered.Load() }

func AdPostponeHotkeyAvailable() bool { return adPostponeHotkeyRegistered.Load() }

func RequestOverlayCycle() {
	if hwnd := overlayTrayWindow(); hwnd != 0 {
		procPostMessageW.Call(hwnd, overlayTrayCycleMessage, 0, 0)
	}
}

func RequestOverlayMode(mode uint32) bool {
	if mode > uint32(overlayInteract) {
		return false
	}
	hwnd := overlayTrayWindow()
	if hwnd == 0 {
		return false
	}
	ok, _, _ := procPostMessageW.Call(hwnd, overlayTraySetModeMessage, uintptr(mode), 0)
	return ok != 0
}

// SetOverlayDefaultMode confirms the tray owner saved the selected default and
// posted its updates. The child windows render asynchronously.
func SetOverlayDefaultMode(mode uint32) (uint32, bool) {
	if mode > uint32(overlayInteract) {
		return 0, false
	}
	hwnd := overlayTrayWindow()
	if hwnd == 0 {
		return 0, false
	}
	var result uintptr
	ok, _, _ := sendOverlayMessage.Call(hwnd, overlayTraySetModeMessage, uintptr(mode), 0,
		0x0003 /* SMTO_BLOCK | SMTO_ABORTIFHUNG */, 2000, uintptr(unsafe.Pointer(&result)))
	if ok == 0 || result != uintptr(mode)+1 {
		return 0, false
	}
	return mode, true
}

func registerOverlayTrayShortcut(hwnd uintptr) {
	user32.NewProc("UnregisterHotKey").Call(hwnd, overlayHotkeyID)
	shortcut, _ := LoadOverlayShortcut()
	overlayHotkeyRegistered.Store(false)
	if shortcut.Key != 0 {
		ok, _, err := registerOverlayHotkey.Call(hwnd, overlayHotkeyID, uintptr(shortcut.Modifiers|0x4000), uintptr(shortcut.Key))
		overlayHotkeyRegistered.Store(ok != 0)
		if ok == 0 {
			LogWarn("[Chat Overlay] shortcut registration failed: %v", err)
		}
	}
	registerAdPostponeTrayShortcut(hwnd)
}

func registerAdPostponeTrayShortcut(hwnd uintptr) {
	user32.NewProc("UnregisterHotKey").Call(hwnd, adPostponeHotkeyID)
	shortcut, _ := LoadAdPostponeShortcut()
	adPostponeHotkeyRegistered.Store(false)
	if shortcut.Key == 0 {
		return
	}
	ok, _, err := registerOverlayHotkey.Call(hwnd, adPostponeHotkeyID, uintptr(shortcut.Modifiers|0x4000), uintptr(shortcut.Key))
	adPostponeHotkeyRegistered.Store(ok != 0)
	if ok == 0 {
		LogWarn("[AdHUD] postpone shortcut registration failed: %v", err)
	}
}

func handleOverlayTrayMessage(msg uint32, key uintptr) (bool, uintptr) {
	if msg == overlayShortcutMessage {
		registerOverlayTrayShortcut(overlayTrayWindow())
		return true, 0
	}
	if msg == adPostponeShortcutMessage {
		registerAdPostponeTrayShortcut(overlayTrayWindow())
		return true, 0
	}
	if msg == 0x0312 && key == adPostponeHotkeyID {
		if OnAdPostponeHotkey != nil {
			go OnAdPostponeHotkey()
		}
		return true, 0
	}
	if msg == overlayTrayModeMessage {
		return true, uintptr(CurrentOverlayMode())
	}
	if msg == overlayOrderMessage {
		if layers, err := LoadOverlayLayers(); err == nil {
			OrderOverlayLayers(layers)
		}
		return true, 0
	}
	if msg != overlayTraySetModeMessage && msg != overlayTrayCycleMessage && (msg != 0x0312 || key != overlayHotkeyID) {
		return false, 0
	}
	mode := (CurrentOverlayMode() + 1) % 3
	if msg == overlayTraySetModeMessage {
		if key > uintptr(overlayInteract) {
			return true, 0
		}
		mode = uint32(key)
	}
	if mode == CurrentOverlayMode() {
		return true, uintptr(mode) + 1
	}
	if err := SaveOverlayMode(mode); err != nil {
		LogWarn("[Chat Overlay] mode save: %v", err)
		return true, 0
	}
	displayedOverlayMode.Store(mode)
	ApplySavedOverlayModes()
	return true, uintptr(mode) + 1
}

func (o *chatOverlayWindow) processFailed(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
	kind, err := args.GetProcessFailedKind()
	if err != nil {
		return
	}
	switch kind {
	case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED,
		edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED,
		edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE:
		LogWarn("[Chat Overlay] WebView2 process failure: %d", kind)
		procPostMessageW.Call(o.hwnd, overlayFailureMessage, uintptr(kind), 0)
	}
}
