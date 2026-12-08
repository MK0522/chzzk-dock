package core

import (
	"sync"
	"syscall"
	"unsafe"
)

// Windows Win32 GDI + DWM 커스텀 트레이 팝업 메뉴 (시안 A: Win11 아크릴 네이티브 · 다크/라이트 테마 연동)

var (
	procBeginPaint              = user32.NewProc("BeginPaint")
	procEndPaint                = user32.NewProc("EndPaint")
	procFillRect                = user32.NewProc("FillRect")
	procInvalidateRect          = user32.NewProc("InvalidateRect")
	procMoveWindow              = user32.NewProc("MoveWindow")
	procTrackMouseEvent         = user32.NewProc("TrackMouseEvent")
	procGetDpiForWindow         = user32.NewProc("GetDpiForWindow")
	procMonitorFromPoint        = user32.NewProc("MonitorFromPoint")
	procDrawTextW               = user32.NewProc("DrawTextW")
	procLoadCursorW             = user32.NewProc("LoadCursorW")
	procCreateCompatibleDC      = gdi32DLL.NewProc("CreateCompatibleDC")
	procDeleteDC                = gdi32DLL.NewProc("DeleteDC")
	procCreateCompatibleBitmap  = gdi32DLL.NewProc("CreateCompatibleBitmap")
	procSelectObject            = gdi32DLL.NewProc("SelectObject")
	procBitBlt                  = gdi32DLL.NewProc("BitBlt")
	procCreatePen               = gdi32DLL.NewProc("CreatePen")
	procCreateFontW             = gdi32DLL.NewProc("CreateFontW")
	procSetBkMode               = gdi32DLL.NewProc("SetBkMode")
	procSetTextColor            = gdi32DLL.NewProc("SetTextColor")
	procRoundRect               = gdi32DLL.NewProc("RoundRect")
	procEllipse                 = gdi32DLL.NewProc("Ellipse")
	procMoveToEx                = gdi32DLL.NewProc("MoveToEx")
	procLineTo                  = gdi32DLL.NewProc("LineTo")
	procGetStockObject          = gdi32DLL.NewProc("GetStockObject")
)

const (
	csDropShadow          = 0x00020000
	wsPopup               = 0x80000000
	wsExTopmost           = 0x00000008
	wsExToolWindow        = 0x00000080
	wsExNoActivate        = 0x08000000
	swShowNoActivate      = 4
	swShow                = 5
	wmCreate              = 0x0001
	wmDestroy             = 0x0002
	wmActivate            = 0x0006
	wmPaint               = 0x000F
	wmEraseBkgnd          = 0x0014
	wmMouseActivate       = 0x0021
	maNoActivate          = 3
	wmKeyDown             = 0x0100
	wmMouseMove           = 0x0200
	wmLButtonUp           = 0x0202
	wmMouseLeave          = 0x02A3
	vkEscape              = 0x1B
	waInactive            = 0
	tmeLeave              = 0x00000002
	monitorDefaultToNear  = 2
	dtLeft                = 0x00000000
	dtRight               = 0x00000002
	dtSingleLine          = 0x00000020
	dtVCenter             = 0x00000004
	dtEndEllipsis         = 0x00008000
	transparentBk         = 1
	nullBrush             = 5
	psSolid               = 0
	srcCopy               = 0x00CC0020
	cleartypeQuality      = 5
	fwNormal              = 400
	fwSemiBold            = 600
	fwBold                = 700
	defaultCharset        = 1
	idcArrow              = 32512
	dwmCornerPreference   = 33
	dwmCornerRound        = 2
	dwmBorderColor        = 34
)

type paintStruct struct {
	Hdc        uintptr
	FErase     int32
	RcPaint    RECT
	FRestore   int32
	FIncUpdate int32
	RgbReserved [32]byte
}

type trackMouseEventStruct struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type trayPalette struct {
	bg          uint32
	border      uint32
	divider     uint32
	hoverBg     uint32
	text        uint32
	muted       uint32
	danger      uint32
	dangerHover uint32
	dotGreen    uint32
	iconDock    uint32
	iconOverlay uint32
	iconCopy    uint32
	iconDiag    uint32
}

// rgbColorref converts 0xRRGGBB into Win32 COLORREF (0x00BBGGRR).
func rgbColorref(rrggbb uint32) uint32 {
	r := (rrggbb >> 16) & 0xFF
	g := (rrggbb >> 8) & 0xFF
	b := rrggbb & 0xFF
	return (b << 16) | (g << 8) | r
}

func getTrayPalette(isLight bool) trayPalette {
	if isLight {
		return trayPalette{
			bg:          rgbColorref(0xFFFFFF),
			border:      rgbColorref(0xCBD5E1),
			divider:     rgbColorref(0xE2E8F0),
			hoverBg:     rgbColorref(0xF1F5F9),
			text:        rgbColorref(0x0F172A),
			muted:       rgbColorref(0x475569),
			danger:      rgbColorref(0xE11D48),
			dangerHover: rgbColorref(0xFFF1F2),
			dotGreen:    rgbColorref(0x059669),
			iconDock:    rgbColorref(0x059669),
			iconOverlay: rgbColorref(0x0284C7),
			iconCopy:    rgbColorref(0x7C3AED),
			iconDiag:    rgbColorref(0xD97706),
		}
	}
	return trayPalette{
		bg:          rgbColorref(0x101622),
		border:      rgbColorref(0x263650),
		divider:     rgbColorref(0x1E2A3D),
		hoverBg:     rgbColorref(0x1B2538),
		text:        rgbColorref(0xE2E8F0),
		muted:       rgbColorref(0x94A3B8),
		danger:      rgbColorref(0xFB7185),
		dangerHover: rgbColorref(0x2A141E),
		dotGreen:    rgbColorref(0x00FFA3),
		iconDock:    rgbColorref(0x00FFA3),
		iconOverlay: rgbColorref(0x38BDF8),
		iconCopy:    rgbColorref(0xA78BFA),
		iconDiag:    rgbColorref(0xFBBF24),
	}
}

type trayRowKind int

const (
	rowHeader trayRowKind = iota
	rowItem
	rowSubToggle
	rowSeparator
)

type trayLayoutRow struct {
	kind     trayRowKind
	rect     RECT
	item     *MenuItem
	subIdx   int
	isDanger bool
}

type trayPopupState struct {
	tray             *PureWinTrayIcon
	hInstance        uintptr
	classNamePtr     *uint16
	hwnd             uintptr
	subHwnd          uintptr
	dpi              int32
	isLight          bool
	anchorX          int32
	anchorY          int32
	winX             int32
	winY             int32
	width            int32
	height           int32
	subWidth         int32
	subHeight        int32
	hoverIndex       int
	openSubIdx       int // -1 if none, else index into MenuItems
	subHoverIndex    int
	trackingLeave    bool
	subTrackingLeave bool
	rows             []trayLayoutRow
	subRows          []trayLayoutRow
	chosenCb         func()
}

var (
	trayPopupClassOnce sync.Once
	trayPopupMu        sync.Mutex
	activeTrayPopup    *trayPopupState
)

func (s *trayPopupState) dp(px int32) int32 {
	if s.dpi <= 0 {
		return px
	}
	return (px*s.dpi + 48) / 96
}

func (s *trayPopupState) rebuildLayout() {
	padX := s.dp(8)
	padY := s.dp(8)
	hdrH := s.dp(34)
	itemH := s.dp(32)
	sepH := s.dp(9)

	w := s.dp(256)
	y := padY

	rows := make([]trayLayoutRow, 0, len(s.tray.MenuItems)+2)
	if s.tray.HeaderTitle != "" {
		rows = append(rows, trayLayoutRow{
			kind: rowHeader,
			rect: RECT{Left: padX, Top: y, Right: w - padX, Bottom: y + hdrH},
		})
		y += hdrH + s.dp(4)
	}

	for idx := range s.tray.MenuItems {
		item := &s.tray.MenuItems[idx]
		if item.IsSeparator {
			rows = append(rows, trayLayoutRow{
				kind: rowSeparator,
				rect: RECT{Left: padX, Top: y, Right: w - padX, Bottom: y + sepH},
			})
			y += sepH
			continue
		}

		if len(item.SubItems) > 0 {
			rows = append(rows, trayLayoutRow{
				kind:   rowSubToggle,
				rect:   RECT{Left: padX, Top: y, Right: w - padX, Bottom: y + itemH},
				item:   item,
				subIdx: idx,
			})
			y += itemH
			continue
		}

		rows = append(rows, trayLayoutRow{
			kind:     rowItem,
			rect:     RECT{Left: padX, Top: y, Right: w - padX, Bottom: y + itemH},
			item:     item,
			isDanger: item.Danger,
		})
		y += itemH
	}

	y += padY
	s.width = w
	s.height = y
	s.rows = rows
}

func monitorWorkRectForPoint(pt POINT) RECT {
	hMon, _, _ := procMonitorFromPoint.Call(
		uintptr(uint32(pt.X))|(uintptr(uint32(pt.Y))<<32),
		uintptr(monitorDefaultToNear),
	)
	var mi MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	work := RECT{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	if hMon != 0 {
		ret, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		if ret != 0 {
			work = mi.RcWork
		}
	}
	return work
}

func (s *trayPopupState) computeClampedPos() (int32, int32) {
	work := monitorWorkRectForPoint(POINT{X: s.anchorX, Y: s.anchorY})
	margin := s.dp(6)
	x := s.anchorX - s.width/2
	// Open upward from cursor (standard taskbar tray popup behavior)
	y := s.anchorY - s.height - margin
	if y < work.Top+margin {
		y = s.anchorY + margin
	}
	if x+s.width > work.Right-margin {
		x = work.Right - margin - s.width
	}
	if x < work.Left+margin {
		x = work.Left + margin
	}
	if y+s.height > work.Bottom-margin {
		y = work.Bottom - margin - s.height
	}
	if y < work.Top+margin {
		y = work.Top + margin
	}
	return x, y
}

func hitTestRows(rows []trayLayoutRow, x, y int32) int {
	for i, r := range rows {
		if r.kind != rowItem && r.kind != rowSubToggle {
			continue
		}
		if x >= r.rect.Left && x < r.rect.Right && y >= r.rect.Top && y < r.rect.Bottom {
			return i
		}
	}
	return -1
}

func applyTrayPopupDwmFrame(hwnd uintptr, isLight bool) {
	cornerPref := uint32(dwmCornerRound)
	procDwmSetWindowAttribute.Call(hwnd, uintptr(dwmCornerPreference), uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))
	pal := getTrayPalette(isLight)
	borderColor := pal.border
	procDwmSetWindowAttribute.Call(hwnd, uintptr(dwmBorderColor), uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))
}

func (s *trayPopupState) closeSubmenu() {
	if s.subHwnd != 0 {
		sub := s.subHwnd
		s.subHwnd = 0
		procDestroyWindow.Call(sub)
	}
	if s.openSubIdx != -1 {
		s.openSubIdx = -1
		s.subHoverIndex = -1
		s.subTrackingLeave = false
		s.subRows = nil
		if s.hwnd != 0 {
			procInvalidateRect.Call(s.hwnd, 0, 0)
		}
	}
}

func (s *trayPopupState) destroyPopups() {
	s.closeSubmenu()
	if s.hwnd != 0 {
		main := s.hwnd
		s.hwnd = 0
		procDestroyWindow.Call(main)
	}
}

func (s *trayPopupState) openSubmenu(menuIdx int) {
	if menuIdx < 0 || menuIdx >= len(s.tray.MenuItems) || len(s.tray.MenuItems[menuIdx].SubItems) == 0 {
		s.closeSubmenu()
		return
	}
	if s.openSubIdx == menuIdx && s.subHwnd != 0 {
		return
	}

	var toggleTop int32
	found := false
	for _, r := range s.rows {
		if r.kind == rowSubToggle && r.subIdx == menuIdx {
			toggleTop = r.rect.Top
			found = true
			break
		}
	}
	if !found {
		return
	}

	if s.subHwnd != 0 {
		sub := s.subHwnd
		s.subHwnd = 0
		procDestroyWindow.Call(sub)
	}

	padX := s.dp(6)
	padY := s.dp(6)
	subItemH := s.dp(30)
	subW := s.dp(194)
	subItems := s.tray.MenuItems[menuIdx].SubItems
	subRows := make([]trayLayoutRow, 0, len(subItems))
	y := padY
	for i := range subItems {
		sub := &subItems[i]
		subRows = append(subRows, trayLayoutRow{
			kind:     rowItem,
			rect:     RECT{Left: padX, Top: y, Right: subW - padX, Bottom: y + subItemH},
			item:     sub,
			isDanger: sub.Danger,
		})
		y += subItemH
	}
	y += padY

	s.subRows = subRows
	s.subWidth = subW
	s.subHeight = y
	s.openSubIdx = menuIdx
	s.subHoverIndex = -1
	s.subTrackingLeave = false

	work := monitorWorkRectForPoint(POINT{X: s.winX + s.width/2, Y: s.winY + s.height/2})
	margin := s.dp(6)
	gap := s.dp(4)
	subX := s.winX + s.width + gap
	if subX+s.subWidth > work.Right-margin {
		subX = s.winX - s.subWidth - gap
	}
	if subX < work.Left+margin {
		subX = work.Left + margin
	}
	if subX+s.subWidth > work.Right-margin {
		subX = work.Right - margin - s.subWidth
	}
	subY := s.winY + toggleTop - padY
	if subY+s.subHeight > work.Bottom-margin {
		subY = work.Bottom - margin - s.subHeight
	}
	if subY < work.Top+margin {
		subY = work.Top + margin
	}

	winNamePtr, _ := syscall.UTF16PtrFromString("CHZZK Tray Submenu")
	subHwnd, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(s.classNamePtr)),
		uintptr(unsafe.Pointer(winNamePtr)),
		uintptr(wsPopup),
		uintptr(subX), uintptr(subY),
		uintptr(s.subWidth), uintptr(s.subHeight),
		s.hwnd,
		0,
		s.hInstance,
		0,
	)
	if subHwnd == 0 {
		s.openSubIdx = -1
		s.subRows = nil
		return
	}

	s.subHwnd = subHwnd
	applyTrayPopupDwmFrame(subHwnd, s.isLight)
	procShowWindow.Call(subHwnd, uintptr(swShowNoActivate))
	if s.hwnd != 0 {
		procInvalidateRect.Call(s.hwnd, 0, 0)
	}
}

func (s *trayPopupState) createFont(pxHeight, weight int32) uintptr {
	facePtr, _ := syscall.UTF16PtrFromString("Segoe UI")
	hFont, _, _ := procCreateFontW.Call(
		uintptr(uint32(-pxHeight)),
		0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		uintptr(defaultCharset),
		0, 0,
		uintptr(cleartypeQuality),
		0,
		uintptr(unsafe.Pointer(facePtr)),
	)
	return hFont
}

func (s *trayPopupState) drawText(hdc uintptr, text string, rect RECT, flags uint32) {
	if text == "" {
		return
	}
	utf16, err := syscall.UTF16FromString(text)
	if err != nil || len(utf16) == 0 {
		return
	}
	procDrawTextW.Call(
		hdc,
		uintptr(unsafe.Pointer(&utf16[0])),
		uintptr(len(utf16)-1),
		uintptr(unsafe.Pointer(&rect)),
		uintptr(flags),
	)
}

func (s *trayPopupState) drawVectorIcon(hdc uintptr, kind string, cx, cy int32, color uint32) {
	r := s.dp(6)
	pen, _, _ := procCreatePen.Call(uintptr(psSolid), uintptr(s.dp(2)), uintptr(color))
	if pen != 0 {
		defer procDeleteObject.Call(pen)
	}
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush != 0 {
		defer procDeleteObject.Call(brush)
	}
	nullB, _, _ := procGetStockObject.Call(uintptr(nullBrush))

	switch kind {
	case "dock":
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, nullB)
		procRoundRect.Call(hdc, uintptr(cx-r), uintptr(cy-r+s.dp(1)), uintptr(cx+r), uintptr(cy+r-s.dp(1)), uintptr(s.dp(3)), uintptr(s.dp(3)))
		procMoveToEx.Call(hdc, uintptr(cx-s.dp(3)), uintptr(cy+r+s.dp(1)), 0)
		procLineTo.Call(hdc, uintptr(cx+s.dp(3)), uintptr(cy+r+s.dp(1)))
	case "overlay":
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, nullB)
		procMoveToEx.Call(hdc, uintptr(cx), uintptr(cy-r), 0)
		procLineTo.Call(hdc, uintptr(cx+r), uintptr(cy-s.dp(1)))
		procLineTo.Call(hdc, uintptr(cx), uintptr(cy+s.dp(3)))
		procLineTo.Call(hdc, uintptr(cx-r), uintptr(cy-s.dp(1)))
		procLineTo.Call(hdc, uintptr(cx), uintptr(cy-r))
		procMoveToEx.Call(hdc, uintptr(cx-r), uintptr(cy+s.dp(3)), 0)
		procLineTo.Call(hdc, uintptr(cx), uintptr(cy+r+s.dp(1)))
		procLineTo.Call(hdc, uintptr(cx+r), uintptr(cy+s.dp(3)))
	case "copy":
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, nullB)
		procRoundRect.Call(hdc, uintptr(cx-s.dp(4)), uintptr(cy-s.dp(3)), uintptr(cx+s.dp(5)), uintptr(cy+s.dp(6)), uintptr(s.dp(2)), uintptr(s.dp(2)))
		procMoveToEx.Call(hdc, uintptr(cx-s.dp(6)), uintptr(cy+s.dp(2)), 0)
		procLineTo.Call(hdc, uintptr(cx-s.dp(6)), uintptr(cy-s.dp(5)))
		procLineTo.Call(hdc, uintptr(cx+s.dp(2)), uintptr(cy-s.dp(5)))
	case "diag":
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, nullB)
		procRoundRect.Call(hdc, uintptr(cx-s.dp(5)), uintptr(cy-r), uintptr(cx+s.dp(5)), uintptr(cy+r), uintptr(s.dp(2)), uintptr(s.dp(2)))
		procMoveToEx.Call(hdc, uintptr(cx-s.dp(2)), uintptr(cy-s.dp(1)), 0)
		procLineTo.Call(hdc, uintptr(cx+s.dp(3)), uintptr(cy-s.dp(1)))
		procMoveToEx.Call(hdc, uintptr(cx-s.dp(2)), uintptr(cy+s.dp(2)), 0)
		procLineTo.Call(hdc, uintptr(cx+s.dp(2)), uintptr(cy+s.dp(2)))
	case "exit":
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, nullB)
		procEllipse.Call(hdc, uintptr(cx-s.dp(5)), uintptr(cy-s.dp(4)), uintptr(cx+s.dp(5)), uintptr(cy+s.dp(6)))
		procMoveToEx.Call(hdc, uintptr(cx), uintptr(cy-s.dp(6)), 0)
		procLineTo.Call(hdc, uintptr(cx), uintptr(cy))
	default:
		procSelectObject.Call(hdc, pen)
		procSelectObject.Call(hdc, brush)
		procEllipse.Call(hdc, uintptr(cx-s.dp(2)), uintptr(cy-s.dp(2)), uintptr(cx+s.dp(2)), uintptr(cy+s.dp(2)))
	}
}

func (s *trayPopupState) paintWindow(hwnd uintptr, width, height int32, rows []trayLayoutRow, hoverIdx int, isSub bool) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	pal := getTrayPalette(s.isLight)

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)

	memBmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(width), uintptr(height))
	if memBmp == 0 {
		return
	}
	defer procDeleteObject.Call(memBmp)

	oldBmp, _, _ := procSelectObject.Call(memDC, memBmp)
	defer procSelectObject.Call(memDC, oldBmp)

	bgBrush, _, _ := procCreateSolidBrush.Call(uintptr(pal.bg))
	if bgBrush != 0 {
		defer procDeleteObject.Call(bgBrush)
		full := RECT{Left: 0, Top: 0, Right: width, Bottom: height}
		procFillRect.Call(memDC, uintptr(unsafe.Pointer(&full)), bgBrush)
	}

	borderPen, _, _ := procCreatePen.Call(uintptr(psSolid), 1, uintptr(pal.border))
	if borderPen != 0 {
		defer procDeleteObject.Call(borderPen)
	}
	nullB, _, _ := procGetStockObject.Call(uintptr(nullBrush))
	procSelectObject.Call(memDC, borderPen)
	procSelectObject.Call(memDC, nullB)
	procRoundRect.Call(memDC, 0, 0, uintptr(width), uintptr(height), uintptr(s.dp(12)), uintptr(s.dp(12)))

	fontTitle := s.createFont(s.dp(12), fwBold)
	if fontTitle != 0 {
		defer procDeleteObject.Call(fontTitle)
	}
	fontItem := s.createFont(s.dp(12), fwSemiBold)
	if fontItem != 0 {
		defer procDeleteObject.Call(fontItem)
	}
	fontSmall := s.createFont(s.dp(10), fwNormal)
	if fontSmall != 0 {
		defer procDeleteObject.Call(fontSmall)
	}

	procSetBkMode.Call(memDC, uintptr(transparentBk))

	for i, r := range rows {
		switch r.kind {
		case rowHeader:
			dotBrush, _, _ := procCreateSolidBrush.Call(uintptr(pal.dotGreen))
			dotPen, _, _ := procCreatePen.Call(uintptr(psSolid), 1, uintptr(pal.dotGreen))
			if dotBrush != 0 {
				defer procDeleteObject.Call(dotBrush)
			}
			if dotPen != 0 {
				defer procDeleteObject.Call(dotPen)
			}
			dotR := s.dp(4)
			dotCx := r.rect.Left + s.dp(12)
			dotCy := (r.rect.Top + r.rect.Bottom) / 2
			procSelectObject.Call(memDC, dotBrush)
			procSelectObject.Call(memDC, dotPen)
			procEllipse.Call(memDC, uintptr(dotCx-dotR), uintptr(dotCy-dotR), uintptr(dotCx+dotR), uintptr(dotCy+dotR))

			procSelectObject.Call(memDC, fontTitle)
			procSetTextColor.Call(memDC, uintptr(pal.text))
			titleRect := RECT{Left: dotCx + s.dp(10), Top: r.rect.Top, Right: r.rect.Right - s.dp(84), Bottom: r.rect.Bottom}
			s.drawText(memDC, s.tray.HeaderTitle, titleRect, dtLeft|dtSingleLine|dtVCenter|dtEndEllipsis)

			procSelectObject.Call(memDC, fontSmall)
			procSetTextColor.Call(memDC, uintptr(pal.muted))
			verRect := RECT{Left: r.rect.Right - s.dp(84), Top: r.rect.Top, Right: r.rect.Right - s.dp(8), Bottom: r.rect.Bottom}
			s.drawText(memDC, s.tray.HeaderVersion, verRect, dtRight|dtSingleLine|dtVCenter|dtEndEllipsis)

			divPen, _, _ := procCreatePen.Call(uintptr(psSolid), 1, uintptr(pal.divider))
			if divPen != 0 {
				defer procDeleteObject.Call(divPen)
			}
			procSelectObject.Call(memDC, divPen)
			procMoveToEx.Call(memDC, uintptr(r.rect.Left+s.dp(4)), uintptr(r.rect.Bottom+s.dp(1)), 0)
			procLineTo.Call(memDC, uintptr(r.rect.Right-s.dp(4)), uintptr(r.rect.Bottom+s.dp(1)))

		case rowSeparator:
			divPen, _, _ := procCreatePen.Call(uintptr(psSolid), 1, uintptr(pal.divider))
			if divPen != 0 {
				defer procDeleteObject.Call(divPen)
			}
			cy := (r.rect.Top + r.rect.Bottom) / 2
			procSelectObject.Call(memDC, divPen)
			procMoveToEx.Call(memDC, uintptr(r.rect.Left+s.dp(6)), uintptr(cy), 0)
			procLineTo.Call(memDC, uintptr(r.rect.Right-s.dp(6)), uintptr(cy))

		case rowItem, rowSubToggle:
			isActiveSub := !isSub && r.kind == rowSubToggle && r.subIdx == s.openSubIdx
			if i == hoverIdx || isActiveSub {
				hbColor := pal.hoverBg
				if r.isDanger {
					hbColor = pal.dangerHover
				}
				hBrush, _, _ := procCreateSolidBrush.Call(uintptr(hbColor))
				hPen, _, _ := procCreatePen.Call(uintptr(psSolid), 1, uintptr(hbColor))
				if hBrush != 0 {
					defer procDeleteObject.Call(hBrush)
				}
				if hPen != 0 {
					defer procDeleteObject.Call(hPen)
				}
				procSelectObject.Call(memDC, hBrush)
				procSelectObject.Call(memDC, hPen)
				procRoundRect.Call(memDC, uintptr(r.rect.Left), uintptr(r.rect.Top), uintptr(r.rect.Right), uintptr(r.rect.Bottom), uintptr(s.dp(7)), uintptr(s.dp(7)))
			}

			textLeft := r.rect.Left + s.dp(10)
			if r.item != nil && r.item.IconKind != "" {
				iconColor := pal.muted
				switch r.item.IconKind {
				case "dock":
					iconColor = pal.iconDock
				case "overlay":
					iconColor = pal.iconOverlay
				case "copy":
					iconColor = pal.iconCopy
				case "diag":
					iconColor = pal.iconDiag
				case "exit":
					iconColor = pal.danger
				}
				s.drawVectorIcon(memDC, r.item.IconKind, r.rect.Left+s.dp(16), (r.rect.Top+r.rect.Bottom)/2, iconColor)
				textLeft = r.rect.Left + s.dp(32)
			}

			txtColor := pal.text
			if r.isDanger {
				txtColor = pal.danger
			}

			procSelectObject.Call(memDC, fontItem)
			procSetTextColor.Call(memDC, uintptr(txtColor))

			rightReserve := s.dp(8)
			if r.item != nil && r.item.RightText != "" {
				rightReserve = s.dp(72)
			} else if r.kind == rowSubToggle {
				rightReserve = s.dp(24)
			}

			labelRect := RECT{Left: textLeft, Top: r.rect.Top, Right: r.rect.Right - rightReserve, Bottom: r.rect.Bottom}
			if r.item != nil {
				s.drawText(memDC, r.item.Label, labelRect, dtLeft|dtSingleLine|dtVCenter|dtEndEllipsis)
			}

			if r.item != nil && r.item.RightText != "" {
				procSelectObject.Call(memDC, fontSmall)
				procSetTextColor.Call(memDC, uintptr(pal.muted))
				rightRect := RECT{Left: r.rect.Right - s.dp(70), Top: r.rect.Top, Right: r.rect.Right - s.dp(8), Bottom: r.rect.Bottom}
				s.drawText(memDC, r.item.RightText, rightRect, dtRight|dtSingleLine|dtVCenter)
			} else if r.kind == rowSubToggle {
				procSelectObject.Call(memDC, fontSmall)
				if isActiveSub {
					procSetTextColor.Call(memDC, uintptr(pal.text))
				} else {
					procSetTextColor.Call(memDC, uintptr(pal.muted))
				}
				arrowRect := RECT{Left: r.rect.Right - s.dp(22), Top: r.rect.Top, Right: r.rect.Right - s.dp(8), Bottom: r.rect.Bottom}
				s.drawText(memDC, "▸", arrowRect, dtRight|dtSingleLine|dtVCenter)
			}
		}
	}

	procBitBlt.Call(hdc, 0, 0, uintptr(width), uintptr(height), memDC, 0, 0, uintptr(srcCopy))
}

func (s *trayPopupState) handleSubWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return uintptr(maNoActivate)
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		s.paintWindow(hwnd, s.subWidth, s.subHeight, s.subRows, s.subHoverIndex, true)
		return 0
	case wmMouseMove:
		if !s.subTrackingLeave {
			tme := trackMouseEventStruct{
				CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
				DwFlags:   tmeLeave,
				HwndTrack: hwnd,
			}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			s.subTrackingLeave = true
		}
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		nextHover := hitTestRows(s.subRows, x, y)
		if nextHover != s.subHoverIndex {
			s.subHoverIndex = nextHover
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmMouseLeave:
		s.subTrackingLeave = false
		if s.subHoverIndex != -1 {
			s.subHoverIndex = -1
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		idx := hitTestRows(s.subRows, x, y)
		if idx >= 0 && idx < len(s.subRows) {
			r := s.subRows[idx]
			if r.item != nil && r.item.Callback != nil {
				s.chosenCb = r.item.Callback
				s.destroyPopups()
				return 0
			}
		}
		return 0
	case wmKeyDown:
		if wParam == vkEscape {
			s.destroyPopups()
			return 0
		}
	case wmActivate:
		if (wParam & 0xFFFF) == waInactive && lParam != s.hwnd {
			s.destroyPopups()
			return 0
		}
	case wmDestroy:
		if s.subHwnd == hwnd {
			s.subHwnd = 0
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func trayPopupWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	trayPopupMu.Lock()
	s := activeTrayPopup
	trayPopupMu.Unlock()
	if s == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}
	if s.subHwnd != 0 && hwnd == s.subHwnd {
		return s.handleSubWndProc(hwnd, msg, wParam, lParam)
	}
	if s.hwnd != 0 && hwnd != s.hwnd {
		ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return ret
	}

	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		s.paintWindow(hwnd, s.width, s.height, s.rows, s.hoverIndex, false)
		return 0
	case wmMouseMove:
		if !s.trackingLeave {
			tme := trackMouseEventStruct{
				CbSize:    uint32(unsafe.Sizeof(trackMouseEventStruct{})),
				DwFlags:   tmeLeave,
				HwndTrack: hwnd,
			}
			procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			s.trackingLeave = true
		}
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		nextHover := hitTestRows(s.rows, x, y)
		if nextHover != s.hoverIndex {
			s.hoverIndex = nextHover
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		if nextHover >= 0 && nextHover < len(s.rows) {
			r := s.rows[nextHover]
			if r.kind == rowSubToggle {
				s.openSubmenu(r.subIdx)
			} else if s.openSubIdx != -1 {
				s.closeSubmenu()
			}
		}
		return 0
	case wmMouseLeave:
		s.trackingLeave = false
		if s.hoverIndex != -1 {
			s.hoverIndex = -1
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		idx := hitTestRows(s.rows, x, y)
		if idx >= 0 && idx < len(s.rows) {
			r := s.rows[idx]
			if r.kind == rowSubToggle {
				if s.openSubIdx == r.subIdx {
					s.closeSubmenu()
				} else {
					s.openSubmenu(r.subIdx)
				}
				return 0
			}
			if r.item != nil && r.item.Callback != nil {
				s.chosenCb = r.item.Callback
				s.destroyPopups()
				return 0
			}
		}
		return 0
	case wmKeyDown:
		if wParam == vkEscape {
			s.destroyPopups()
			return 0
		}
	case wmActivate:
		if (wParam & 0xFFFF) == waInactive {
			if lParam == 0 || lParam != s.subHwnd {
				s.destroyPopups()
			}
			return 0
		}
	case wmDestroy:
		if s.subHwnd != 0 {
			sub := s.subHwnd
			s.subHwnd = 0
			procDestroyWindow.Call(sub)
		}
		s.hwnd = 0
		trayPopupMu.Lock()
		if activeTrayPopup == s {
			activeTrayPopup = nil
		}
		trayPopupMu.Unlock()
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (t *PureWinTrayIcon) showCustomMenu() bool {
	if len(t.MenuItems) == 0 {
		return true
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	classNamePtr, _ := syscall.UTF16PtrFromString("ChzzkTrayPopupClass")

	trayPopupClassOnce.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
		wc := WNDCLASSW{
			Style:         csDropShadow,
			LpfnWndProc:   syscall.NewCallback(trayPopupWndProc),
			HInstance:     syscall.Handle(hInstance),
			HCursor:       syscall.Handle(cursor),
			LpszClassName: classNamePtr,
		}
		procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	isLight := false
	if t.ThemeProvider != nil && t.ThemeProvider() == "light" {
		isLight = true
	}

	state := &trayPopupState{
		tray:          t,
		hInstance:     hInstance,
		classNamePtr:  classNamePtr,
		dpi:           96,
		isLight:       isLight,
		anchorX:       pt.X,
		anchorY:       pt.Y,
		hoverIndex:    -1,
		openSubIdx:    -1,
		subHoverIndex: -1,
	}

	if t.Hwnd != 0 {
		if d, _, _ := procGetDpiForWindow.Call(uintptr(t.Hwnd)); d >= 96 {
			state.dpi = int32(d)
		}
	}
	state.rebuildLayout()

	trayPopupMu.Lock()
	if activeTrayPopup != nil {
		activeTrayPopup.destroyPopups()
	}
	activeTrayPopup = state
	trayPopupMu.Unlock()

	winNamePtr, _ := syscall.UTF16PtrFromString("CHZZK Tray Menu")
	x, y := state.computeClampedPos()
	state.winX = x
	state.winY = y

	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(wsExTopmost|wsExToolWindow),
		uintptr(unsafe.Pointer(classNamePtr)),
		uintptr(unsafe.Pointer(winNamePtr)),
		uintptr(wsPopup),
		uintptr(x), uintptr(y),
		uintptr(state.width), uintptr(state.height),
		uintptr(t.Hwnd),
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		trayPopupMu.Lock()
		if activeTrayPopup == state {
			activeTrayPopup = nil
		}
		trayPopupMu.Unlock()
		return false
	}

	state.hwnd = hwnd
	if d, _, _ := procGetDpiForWindow.Call(hwnd); d >= 96 && int32(d) != state.dpi {
		state.dpi = int32(d)
		state.rebuildLayout()
		x, y = state.computeClampedPos()
		state.winX = x
		state.winY = y
		procMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(state.width), uintptr(state.height), 0)
	}

	applyTrayPopupDwmFrame(hwnd, isLight)
	procShowWindow.Call(hwnd, uintptr(swShow))
	procSetForegroundWindow.Call(hwnd)

	// Modal message loop until popup closes
	var msg MSG
	for {
		trayPopupMu.Lock()
		alive := activeTrayPopup == state && state.hwnd != 0
		trayPopupMu.Unlock()
		if !alive {
			break
		}
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	if state.chosenCb != nil {
		go state.chosenCb()
	}
	return true
}
