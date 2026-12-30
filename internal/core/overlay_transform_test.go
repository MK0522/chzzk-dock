package core

import "testing"

func TestOverlayResizeEdge(t *testing.T) {
	cases := []struct {
		hit  uintptr
		want uintptr
	}{
		{2, 0},
		{10, 1}, // HTLEFT -> WMSZ_LEFT
		{11, 2}, // HTRIGHT -> WMSZ_RIGHT
		{12, 3}, // HTTOP -> WMSZ_TOP
		{13, 4}, // HTTOPLEFT -> WMSZ_TOPLEFT
		{14, 5}, // HTTOPRIGHT -> WMSZ_TOPRIGHT
		{15, 6}, // HTBOTTOM -> WMSZ_BOTTOM
		{16, 7}, // HTBOTTOMLEFT -> WMSZ_BOTTOMLEFT
		{17, 8}, // HTBOTTOMRIGHT -> WMSZ_BOTTOMRIGHT
		{18, 0},
	}
	for _, tc := range cases {
		if got := overlayResizeEdge(tc.hit); got != tc.want {
			t.Errorf("overlayResizeEdge(%d) = %d, want %d", tc.hit, got, tc.want)
		}
	}
}

func TestOverlayResizeCursor(t *testing.T) {
	if got := overlayResizeCursor(10); got != 32644 {
		t.Errorf("HTLEFT cursor = %d, want 32644", got)
	}
	if got := overlayResizeCursor(15); got != 32645 {
		t.Errorf("HTBOTTOM cursor = %d, want 32645", got)
	}
	if got := overlayResizeCursor(13); got != 32642 {
		t.Errorf("HTTOPLEFT cursor = %d, want 32642", got)
	}
	if got := overlayResizeCursor(14); got != 32643 {
		t.Errorf("HTTOPRIGHT cursor = %d, want 32643", got)
	}
	if got := overlayResizeCursor(2); got != 32512 {
		t.Errorf("HTCAPTION cursor = %d, want 32512", got)
	}
}

func TestOverlayResizeRect(t *testing.T) {
	start := RECT{Left: 100, Top: 100, Right: 400, Bottom: 500}
	origin := POINT{X: 400, Y: 500}

	// Grow bottom-right
	got := overlayResizeRect(start, origin, POINT{X: 450, Y: 560}, 17)
	want := RECT{Left: 100, Top: 100, Right: 450, Bottom: 560}
	if got != want {
		t.Fatalf("grow bottom-right = %+v, want %+v", got, want)
	}

	// Shrink right past minOverlayWidth
	got = overlayResizeRect(start, origin, POINT{X: 50, Y: 500}, 11)
	if got.Right != start.Left+minOverlayWidth {
		t.Fatalf("min width clamp right = %d, want %d", got.Right, start.Left+minOverlayWidth)
	}

	// Shrink top-left past minOverlayWidth & minOverlayHeight
	tlOrigin := POINT{X: 100, Y: 100}
	got = overlayResizeRect(start, tlOrigin, POINT{X: 500, Y: 600}, 13)
	if got.Left != start.Right-minOverlayWidth || got.Top != start.Bottom-minOverlayHeight {
		t.Fatalf("min clamp top-left = %+v, want Left=%d Top=%d", got, start.Right-minOverlayWidth, start.Bottom-minOverlayHeight)
	}
}

func TestOverlayResizeCropIntegration(t *testing.T) {
	start := RECT{Left: 100, Top: 100, Right: 400, Bottom: 500}
	drag := overlayCropDrag{bounds: start, crop: overlayCrop{Left: 30}}

	// Drag left edge inward by 20px -> increases Left crop to 50
	proposed := overlayResizeRect(start, POINT{X: 100, Y: 200}, POINT{X: 120, Y: 200}, 10)
	crop := drag.sizing(overlayResizeEdge(10), &proposed)
	if crop.Left != 50 || proposed.Left != 120 {
		t.Fatalf("crop inward: crop=%+v proposed=%+v", crop, proposed)
	}

	// Drag left edge outward by 50px -> uncrops back to 0 (clamped at 0, Left = 70)
	proposed = overlayResizeRect(start, POINT{X: 100, Y: 200}, POINT{X: 50, Y: 200}, 10)
	crop = drag.sizing(overlayResizeEdge(10), &proposed)
	if crop.Left != 0 || proposed.Left != 70 {
		t.Fatalf("uncrop outward: crop=%+v proposed=%+v", crop, proposed)
	}
}

func TestOverlayNeedsLayered(t *testing.T) {
	if !overlayNeedsLayered(overlayPass, 100) {
		t.Error("broadcast mode must enable WS_EX_LAYERED for click-through")
	}
	if overlayNeedsLayered(overlayArrange, 100) {
		t.Error("edit mode at 100% opacity should avoid WS_EX_LAYERED to prevent resize flashes")
	}
	if !overlayNeedsLayered(overlayArrange, 80) {
		t.Error("edit mode below 100% opacity must enable WS_EX_LAYERED")
	}
	if overlayNeedsLayered(overlayInteract, 100) {
		t.Error("interact mode at 100% opacity should not enable WS_EX_LAYERED")
	}
	if !overlayNeedsLayered(overlayInteract, 50) {
		t.Error("interact mode below 100% opacity must enable WS_EX_LAYERED")
	}
}

func TestOverlayModeExStyleAltTab(t *testing.T) {
	base := uintptr(WS_EX_APPWINDOW_VAL | overlayToolWindow | overlayLayered | overlayTransparent | overlayNoActivate)

	for _, tc := range []struct {
		name     string
		mode     overlayMode
		wantPass bool
	}{
		{"pass", overlayPass, true},
		{"arrange", overlayArrange, false},
		{"interact", overlayInteract, false},
	} {
		got := overlayModeExStyle(base, tc.mode, 100)
		if got&WS_EX_APPWINDOW_VAL != 0 {
			t.Errorf("%s mode must clear WS_EX_APPWINDOW to stay hidden from Alt+Tab: got %#x", tc.name, got)
		}
		if got&overlayToolWindow == 0 {
			t.Errorf("%s mode must set WS_EX_TOOLWINDOW to hide from Alt+Tab and taskbar: got %#x", tc.name, got)
		}
		if tc.wantPass && got&(overlayTransparent|overlayNoActivate|overlayLayered) != (overlayTransparent|overlayNoActivate|overlayLayered) {
			t.Errorf("pass mode missing click-through/layered flags: got %#x", got)
		}
		if !tc.wantPass && got&(overlayTransparent|overlayNoActivate) != 0 {
			t.Errorf("%s mode must remain interactive (no transparent/noactivate): got %#x", tc.name, got)
		}
	}
}

func TestHudSnapCoords(t *testing.T) {
	work := RECT{Left: 100, Top: 50, Right: 2020, Bottom: 1130} // 1920x1080 offset monitor
	const hudW = int32(360)

	xL, yL := hudSnapCoords(work, hudW, 0)
	if xL != 116 || yL != 66 {
		t.Fatalf("top-left got (%d,%d), want (116,66)", xL, yL)
	}
	xC, yC := hudSnapCoords(work, hudW, 1)
	if xC != 880 || yC != 66 {
		t.Fatalf("top-center got (%d,%d), want (880,66)", xC, yC)
	}
	xR, yR := hudSnapCoords(work, hudW, 2)
	if xR != 1644 || yR != 66 {
		t.Fatalf("top-right got (%d,%d), want (1644,66)", xR, yR)
	}
}

func TestOverlayCaptureStatusDoesNotEchoRequestedSetting(t *testing.T) {
	window := chatOverlayWindow{captureApplied: captureAppliedExcluded}
	// No window can accept this new capture request. A prior success must not leak.
	window.handleMessage(0, overlayCaptureMessage, 1, 0)
	handled, status := window.handleMessage(0, overlayCaptureStatusMessage, 0, 0)
	if !window.excludeFromCapture || !handled || status != 0 {
		t.Fatalf("requested exclusion with no native window reported status %d", status)
	}
}
