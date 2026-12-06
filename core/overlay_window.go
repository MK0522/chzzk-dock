package core

import (
	"math/bits"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

// ==============================================================================
//  Overlay Window Helpers (Monitor Placement, Shortcuts, Resize & Crop)
// ==============================================================================

const (
	overlayMonitorTimer = 0x4344
	minOverlayWidth     = 100
	minOverlayHeight    = 80
	maxOverlayCrop      = 8192
)

var (
	getOverlayMonitor         = user32.NewProc("MonitorFromWindow")
	enumOverlayMonitors       = user32.NewProc("EnumDisplayMonitors")
	enumOverlayDisplayDevices = user32.NewProc("EnumDisplayDevicesW")
	setOverlayMonitorTimer    = user32.NewProc("SetTimer")
	killOverlayMonitorTimer   = user32.NewProc("KillTimer")
	getOverlayClientRect      = user32.NewProc("GetClientRect")
	getOverlayKeyState        = user32.NewProc("GetKeyState")
)

// --- 1. Multi-Monitor Placement ---

type overlayMonitorHome struct {
	Device string
	X, Y   int32
}

type overlayMonitorInfo struct {
	MONITORINFO
	Device [32]uint16
}

type overlayDisplayDevice struct {
	Size  uint32
	Name  [32]uint16
	Label [128]uint16
	Flags uint32
	ID    [128]uint16
	Key   [128]uint16
}

func overlayMonitorWork(monitor uintptr) (RECT, string, bool) {
	var info overlayMonitorInfo
	info.CbSize = uint32(unsafe.Sizeof(info))
	ok, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return RECT{}, "", false
	}
	var device overlayDisplayDevice
	device.Size = uint32(unsafe.Sizeof(device))
	found, _, _ := enumOverlayDisplayDevices.Call(uintptr(unsafe.Pointer(&info.Device[0])), 0, uintptr(unsafe.Pointer(&device)), 1)
	if found != 0 && device.ID[0] != 0 {
		return info.RcWork, syscall.UTF16ToString(device.ID[:]), true
	}
	return info.RcWork, syscall.UTF16ToString(info.Device[:]), true
}

type overlayMonitorMatch struct {
	device string
	work   RECT
	found  bool
}

var matchOverlayMonitor = syscall.NewCallback(func(monitor, _, _, param uintptr) uintptr {
	match := (*overlayMonitorMatch)(unsafe.Pointer(param))
	if work, device, ok := overlayMonitorWork(monitor); ok && strings.EqualFold(device, match.device) {
		match.work, match.found = work, true
		return 0
	}
	return 1
})

func (o *chatOverlayWindow) rememberMonitorPosition() {
	var bounds RECT
	if ok, _, _ := procGetWindowRect.Call(o.hwnd, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	monitor, _, _ := getOverlayMonitor.Call(o.hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
	if work, device, ok := overlayMonitorWork(monitor); ok && device != "" {
		o.state.OverlayHome = &overlayMonitorHome{device, bounds.Left - work.Left, bounds.Top - work.Top}
	}
}

func overlayPositionInWorkArea(bounds, work RECT, x, y int32) (int32, int32) {
	w, h := bounds.Right-bounds.Left, bounds.Bottom-bounds.Top
	return min(max(x, work.Left), max(work.Left, work.Right-w)),
		min(max(y, work.Top), max(work.Top, work.Bottom-h))
}

func (o *chatOverlayWindow) restoreMonitorPosition() {
	if o.state.OverlayHome == nil {
		o.rememberMonitorPosition()
		return
	}
	var bounds RECT
	if ok, _, _ := procGetWindowRect.Call(o.hwnd, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	home := o.state.OverlayHome
	match := overlayMonitorMatch{device: home.Device}
	enumOverlayMonitors.Call(0, 0, matchOverlayMonitor, uintptr(unsafe.Pointer(&match)))
	work := match.work
	x, y := bounds.Left, bounds.Top
	if match.found {
		x, y = work.Left+home.X, work.Top+home.Y
	} else {
		monitor, _, _ := getOverlayMonitor.Call(o.hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
		var ok bool
		work, _, ok = overlayMonitorWork(monitor)
		if !ok {
			return
		}
	}
	x, y = overlayPositionInWorkArea(bounds, work, x, y)
	if x != bounds.Left || y != bounds.Top {
		procSetWindowPos.Call(o.hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x0015 /* SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE */)
	}
}

// --- 2. Global Shortcuts ---

type OverlayShortcut struct {
	Key       uint32 `json:"key"`
	Modifiers uint32 `json:"modifiers"`
	Label     string `json:"label"`
}

func shortcutsEqual(a, b OverlayShortcut) bool {
	return a.Key != 0 && a.Key == b.Key && a.Modifiers == b.Modifiers
}

func LoadOverlayShortcut() (OverlayShortcut, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	return settings.Shortcut, err
}

func LoadAdPostponeShortcut() (OverlayShortcut, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	return settings.AdPostponeShortcut, err
}

func SaveOverlayShortcut(shortcut OverlayShortcut) error {
	return saveTrayShortcut(shortcut, false)
}

func SaveAdPostponeShortcut(shortcut OverlayShortcut) error {
	return saveTrayShortcut(shortcut, true)
}

func saveTrayShortcut(shortcut OverlayShortcut, isAdPostpone bool) error {
	if shortcut.Key > 255 || shortcut.Modifiers > 15 || bits.OnesCount32(shortcut.Modifiers) > 3 || len(shortcut.Label) > 80 {
		return OverlayValidationError{Msg: "단축키 값을 확인해 주세요."}
	}
	var previous OverlayShortcut
	overlaySettingsLock.Lock()
	settings, err := loadOverlaySettingsLocked()
	if err == nil {
		if isAdPostpone {
			if shortcutsEqual(shortcut, settings.Shortcut) {
				overlaySettingsLock.Unlock()
				return OverlayValidationError{Msg: "오버레이 모드 전환 단축키와 같은 키 조합은 사용할 수 없습니다."}
			}
			previous = settings.AdPostponeShortcut
			settings.AdPostponeShortcut = shortcut
		} else {
			if shortcutsEqual(shortcut, settings.AdPostponeShortcut) {
				overlaySettingsLock.Unlock()
				return OverlayValidationError{Msg: "중간 광고 10분 미루기 단축키와 같은 키 조합은 사용할 수 없습니다."}
			}
			previous = settings.Shortcut
			settings.Shortcut = shortcut
		}
		err = saveOverlaySettingsLocked(settings)
		if err == nil {
			removeLegacyOverlaySettings()
		}
	}
	overlaySettingsLock.Unlock()
	if err != nil {
		return err
	}
	msg := uintptr(overlayShortcutMessage)
	available := OverlayHotkeyAvailable
	if isAdPostpone {
		msg = adPostponeShortcutMessage
		available = AdPostponeHotkeyAvailable
	}
	if hwnd := overlayTrayWindow(); hwnd != 0 {
		procSendMessageTimeoutW := user32.NewProc("SendMessageTimeoutW")
		procSendMessageTimeoutW.Call(hwnd, msg, 0, 0, 0x0002 /* SMTO_ABORTIFHUNG */, 500, 0)
		if shortcut.Key != 0 && !available() {
			overlaySettingsLock.Lock()
			settings, loadErr := loadOverlaySettingsLocked()
			if loadErr == nil {
				if isAdPostpone {
					settings.AdPostponeShortcut = previous
				} else {
					settings.Shortcut = previous
				}
				err = saveOverlaySettingsLocked(settings)
			} else {
				err = loadErr
			}
			overlaySettingsLock.Unlock()
			procSendMessageTimeoutW.Call(hwnd, msg, 0, 0, 0x0002 /* SMTO_ABORTIFHUNG */, 500, 0)
			if err != nil {
				return err
			}
			return OverlayValidationError{Msg: "다른 프로그램에서 사용 중이거나 등록할 수 없는 단축키입니다. 다른 키를 지정해 주세요."}
		}
	}
	return nil
}

// --- 3. Resize & Crop Transform ---

type overlayCrop struct {
	Left, Top, Right, Bottom int32
}

func (c *overlayCrop) normalized() overlayCrop {
	if c == nil {
		return overlayCrop{}
	}
	return overlayCrop{
		Left: min(max(c.Left, 0), maxOverlayCrop), Top: min(max(c.Top, 0), maxOverlayCrop),
		Right: min(max(c.Right, 0), maxOverlayCrop), Bottom: min(max(c.Bottom, 0), maxOverlayCrop),
	}
}

type overlayCropDrag struct {
	bounds RECT
	crop   overlayCrop
}

type overlayResizeDrag struct {
	hit      uintptr
	origin   POINT
	start    RECT
	last     RECT
	crop     *overlayCropDrag
	origCrop *overlayCrop
}

func overlayResizeEdge(hit uintptr) uintptr {
	if hit >= 10 && hit <= 17 {
		return hit - 9
	}
	return 0
}

func overlayResizeCursor(hit uintptr) uintptr {
	switch hit {
	case 10, 11: // HTLEFT, HTRIGHT
		return 32644 // IDC_SIZEWE
	case 12, 15: // HTTOP, HTBOTTOM
		return 32645 // IDC_SIZENS
	case 13, 17: // HTTOPLEFT, HTBOTTOMRIGHT
		return 32642 // IDC_SIZENWSE
	case 14, 16: // HTTOPRIGHT, HTBOTTOMLEFT
		return 32643 // IDC_SIZENESW
	default:
		return 32512 // IDC_ARROW
	}
}

func overlayResizeRect(start RECT, origin, cursor POINT, hit uintptr) RECT {
	dx := cursor.X - origin.X
	dy := cursor.Y - origin.Y
	r := start
	switch hit {
	case 10, 13, 16: // HTLEFT, HTTOPLEFT, HTBOTTOMLEFT
		r.Left = min(start.Left+dx, start.Right-minOverlayWidth)
	case 11, 14, 17: // HTRIGHT, HTTOPRIGHT, HTBOTTOMRIGHT
		r.Right = max(start.Right+dx, start.Left+minOverlayWidth)
	}
	switch hit {
	case 12, 13, 14: // HTTOP, HTTOPLEFT, HTTOPRIGHT
		r.Top = min(start.Top+dy, start.Bottom-minOverlayHeight)
	case 15, 16, 17: // HTBOTTOM, HTBOTTOMLEFT, HTBOTTOMRIGHT
		r.Bottom = max(start.Bottom+dy, start.Top+minOverlayHeight)
	}
	return r
}

func (d overlayCropDrag) sizing(edge uintptr, proposed *RECT) overlayCrop {
	crop, start := d.crop, d.bounds
	switch edge {
	case 1, 4, 7:
		crop.Left = min(max(crop.Left+proposed.Left-start.Left, 0), maxOverlayCrop)
		crop.Left = min(crop.Left, d.crop.Left+max(0, start.Right-start.Left-minOverlayWidth))
		proposed.Left = start.Left + crop.Left - d.crop.Left
	case 2, 5, 8:
		crop.Right = min(max(crop.Right+start.Right-proposed.Right, 0), maxOverlayCrop)
		crop.Right = min(crop.Right, d.crop.Right+max(0, start.Right-start.Left-minOverlayWidth))
		proposed.Right = start.Right - crop.Right + d.crop.Right
	}
	switch edge {
	case 3, 4, 5:
		crop.Top = min(max(crop.Top+proposed.Top-start.Top, 0), maxOverlayCrop)
		crop.Top = min(crop.Top, d.crop.Top+max(0, start.Bottom-start.Top-minOverlayHeight))
		proposed.Top = start.Top + crop.Top - d.crop.Top
	case 6, 7, 8:
		crop.Bottom = min(max(crop.Bottom+start.Bottom-proposed.Bottom, 0), maxOverlayCrop)
		crop.Bottom = min(crop.Bottom, d.crop.Bottom+max(0, start.Bottom-start.Top-minOverlayHeight))
		proposed.Bottom = start.Bottom - crop.Bottom + d.crop.Bottom
	}
	return crop
}

func (o *chatOverlayWindow) resizeWebView() {
	var r RECT
	if ok, _, _ := getOverlayClientRect.Call(o.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	if r.Right <= 0 || r.Bottom <= 0 {
		return
	}
	crop := o.state.OverlayCrop.normalized()
	bounds := edge.Rect{
		Left: -crop.Left, Top: -crop.Top,
		Right: r.Right + crop.Right, Bottom: r.Bottom + crop.Bottom,
	}
	if bounds != o.lastViewport {
		o.lastViewport = bounds
		if o.chromium != nil {
			o.chromium.ResizeWithBounds(&bounds)
		}
	}
	if crop != o.lastCrop {
		o.lastCrop = crop
		o.updatePage()
	}
}
