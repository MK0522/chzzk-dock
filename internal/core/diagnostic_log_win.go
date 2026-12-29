//go:build windows

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const diagnosticLogPath = "/ui/diagnostic-log/index.html"

var (
	diagnosticWindow             diagnosticLogWindow // tray and window callbacks run on the same Win32 thread
	diagnosticWindowProc         = syscall.NewCallback(diagnosticWndProc)
	diagnosticClassRegistered    bool
	procDiagnosticReleaseCapture = user32.NewProc("ReleaseCapture")
	procDiagnosticIsIconic       = user32.NewProc("IsIconic")
	procDiagnosticGetClientRect  = user32.NewProc("GetClientRect")
)

type diagnosticLogSnapshot struct {
	revision string
	text     string
}

type diagnosticLogSnapshots struct {
	next           uint64
	offered, shown diagnosticLogSnapshot
}

func (s *diagnosticLogSnapshots) offer(text string) diagnosticLogSnapshot {
	if s.offered.revision == "" || s.offered.text != text {
		s.next++
		s.offered = diagnosticLogSnapshot{strconv.FormatUint(s.next, 10), text}
	}
	return s.offered
}

func (s *diagnosticLogSnapshots) acknowledge(revision string) bool {
	if revision == "" || s.offered.revision != revision {
		return false
	}
	s.shown = s.offered
	return true
}

func (s *diagnosticLogSnapshots) visible(revision string) string {
	if revision != "" && revision == s.shown.revision {
		return s.shown.text
	}
	return ""
}

type diagnosticLogWindow struct {
	hwnd                   uintptr
	browser                *edge.Chromium
	view                   *edge.ICoreWebView2
	target                 string
	open, ready, maximized bool
	theme                  string
	snapshots              diagnosticLogSnapshots
	saveSnapshot           diagnosticLogSnapshot
	logRevision            uint64
	haveLogRevision        bool
	saveBusy               bool
}

func isDiagnosticLogSource(source, current, target string) bool {
	return target != "" && source == target && current == target
}

// ShowDiagnosticLogWindow opens the standalone log tool without opening the Dock.
func ShowDiagnosticLogWindow(port int) {
	w := &diagnosticWindow
	if w.hwnd == 0 && !w.create(port) {
		diagnosticWindowError()
		return
	}
	if w.view == nil { // WebView initialization pumps the Win32 queue.
		return
	}
	if !w.open {
		w.open = true
		w.syncFrameTheme()
		setWebViewMemoryTarget(w.browser, false)
		_ = w.browser.Show()
		if err := w.view.Navigate(w.target); err != nil {
			w.destroy()
			diagnosticWindowError()
			return
		}
	}
	if iconic, _, _ := procDiagnosticIsIconic.Call(w.hwnd); iconic != 0 {
		procShowWindow.Call(w.hwnd, 9) // SW_RESTORE
	} else {
		procShowWindow.Call(w.hwnd, 5) // SW_SHOW
	}
	ForceForegroundWindow(w.hwnd, false)
}

func diagnosticWindowError() {
	if GlobalTray != nil {
		GlobalTray.ShowErrorNotification("진단 로그", "로그 창을 열지 못했습니다.")
	}
}

func (w *diagnosticLogWindow) create(port int) bool {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	class, _ := syscall.UTF16PtrFromString("ChzzkDiagnosticLogWindow")
	title, _ := syscall.UTF16PtrFromString("CHZZK OBS Dock · 진단 로그")
	if !diagnosticClassRegistered {
		cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
		wc := WNDCLASSW{
			LpfnWndProc:   diagnosticWindowProc,
			HInstance:     syscall.Handle(hInst),
			HIcon:         LoadAppIcon(),
			HCursor:       syscall.Handle(cursor),
			HbrBackground: syscall.Handle(6), // COLOR_WINDOW + 1
			LpszClassName: class,
		}
		if atom, _, _ := procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			return false
		}
		diagnosticClassRegistered = true
	}
	const width, height = 780, 560
	x, y := EnsureWindowVisible(0, 0, width, height)
	hwnd, _, _ := procCreateWindowExW.Call(
		WS_EX_APPWINDOW_VAL, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		WS_OVERLAPPEDWINDOW_VAL, uintptr(x), uintptr(y), width, height, 0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return false
	}
	w.hwnd = hwnd
	w.target = fmt.Sprintf("http://127.0.0.1:%d%s", port, diagnosticLogPath)
	browser := edge.NewChromium()
	browser.DataPath = filepath.Join(AppDataDir(), "dock_profile")
	browser.AdditionalBrowserArgs = GetSharedBrowserArgs()
	browser.SetErrorCallback(func(err error) {
		LogError("[진단 로그] [%s] WebView2 오류: %v", ErrSysWebviewRuntime, err)
	})
	browser.MessageCallback = func(message string, sender *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if !w.open || w.browser != browser {
			return
		}
		source, sourceErr := args.GetSource()
		current, currentErr := sender.GetSource()
		if sourceErr == nil && currentErr == nil && isDiagnosticLogSource(source, current, w.target) {
			w.message(message)
		}
	}
	browser.ProcessFailedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2ProcessFailedEventArgs) {
		LogError("[진단 로그] [%s] WebView2 렌더러 오류", ErrSysWebviewRuntime)
		procPostMessageW.Call(hwnd, diagnosticDestroyMsg, 0, 0)
	}
	if !browser.Embed(hwnd) || browser.GetController() == nil {
		procDestroyWindow.Call(hwnd)
		w.hwnd = 0
		return false
	}
	hardenWebViewSettings(browser)
	view, err := browser.GetController().GetCoreWebView2()
	if err != nil || view == nil {
		procDestroyWindow.Call(hwnd)
		w.hwnd = 0
		return false
	}
	w.browser, w.view = browser, view
	w.resize()
	return true
}

func (w *diagnosticLogWindow) resize() {
	var bounds edge.Rect
	if ok, _, _ := procDiagnosticGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&bounds))); ok != 0 {
		_ = w.browser.GetController().PutBounds(bounds)
	}
}

func (w *diagnosticLogWindow) eval(script string) {
	if w.open && w.view != nil {
		_ = w.view.ExecuteScript(fmt.Sprintf("if (location.href === %q) %s", w.target, script), nil)
	}
}

func (w *diagnosticLogWindow) syncFrameTheme() {
	theme := LoadSettings().GetThemeMode()
	if theme == w.theme {
		return
	}
	w.theme = theme

	// Windows가 그리는 상단 크기 조절 영역을 WebView 제목 배경과 맞춘다.
	const dwmCaptionColor = 35 // DWMWA_CAPTION_COLOR (Windows 11+)
	color := rgbColorref(0x1b1d20)
	if theme == "light" {
		color = rgbColorref(0xf3f5f8)
	}
	if hr, _, _ := procDwmSetWindowAttribute.Call(w.hwnd, dwmCaptionColor, uintptr(unsafe.Pointer(&color)), unsafe.Sizeof(color)); hr != 0 {
		setWindowDarkMode(w.hwnd, theme == "dark")
	}
}

func (w *diagnosticLogWindow) syncTheme() {
	previous := w.theme
	w.syncFrameTheme()
	if !w.ready || previous != w.theme {
		w.eval(fmt.Sprintf("window.applyDiagnosticLogTheme?.(%q)", w.theme))
	}
}

func (w *diagnosticLogWindow) close() {
	w.open, w.ready = false, false
	w.snapshots.offered, w.snapshots.shown = diagnosticLogSnapshot{}, diagnosticLogSnapshot{}
	w.haveLogRevision = false
	w.saveSnapshot = diagnosticLogSnapshot{}
	procShowWindow.Call(w.hwnd, 0) // SW_HIDE
	if w.view != nil {
		_ = w.browser.Hide()
		setWebViewMemoryTarget(w.browser, true)
		_ = w.view.Navigate("about:blank")
	}
}

func (w *diagnosticLogWindow) message(message string) {
	message, ok := strings.CutPrefix(message, "diagnostic-log:")
	if !ok {
		return
	}
	command, revision, _ := strings.Cut(message, ":")
	switch command {
	case "ready":
		w.syncTheme()
		w.ready = true
		w.eval(fmt.Sprintf("window.updateDiagnosticLogWindowState?.(%v)", w.maximized))
	case "read":
		if iconic, _, _ := procDiagnosticIsIconic.Call(w.hwnd); iconic != 0 {
			return
		}
		w.syncTheme()
		current := w.snapshots.offered.revision
		// Do not retire an offer until the page has received it. A late
		// display acknowledgment must still identify the exact offered text.
		if current == "" || revision == current || w.snapshots.shown.revision == current {
			version, snapshot, changed := appLogger.diagnosticSnapshotSince(w.logRevision, w.haveLogRevision)
			if changed {
				w.logRevision, w.haveLogRevision = version, true
				w.snapshots.offer(snapshot)
			}
		}
		next := w.snapshots.offered
		if revision == next.revision {
			w.eval("window.diagnosticLogHeartbeat?.()")
			return
		}
		text, _ := json.Marshal(next.text)
		w.eval(fmt.Sprintf("window.updateDiagnosticLog?.(%s,%q)", text, next.revision))
	case "shown":
		if w.snapshots.acknowledge(revision) {
			w.eval(fmt.Sprintf("window.acknowledgeDiagnosticLogShown?.(%q)", revision))
		}
	case "copy", "save", "folder":
		outcome := "error"
		if command == "folder" {
			if OpenLogDir() == nil {
				outcome = "ok"
			}
		} else if visible := w.snapshots.visible(revision); visible != "" {
			if command == "copy" {
				if SetClipboardText(visible) == nil {
					outcome = "ok"
				}
			} else if !w.saveBusy && w.saveSnapshot.revision == "" {
				// Avoid running the modal dialog inside the WebView2 callback.
				w.saveSnapshot = w.snapshots.shown
				procPostMessageW.Call(w.hwnd, diagnosticSaveMsg, 0, 0)
				return
			}
		}
		w.actionResult(command, outcome)
	case "close":
		procPostMessageW.Call(w.hwnd, WM_CLOSE_VAL, 0, 0)
	case "minimize":
		procPostMessageW.Call(w.hwnd, 0x0112, 0xF020, 0) // WM_SYSCOMMAND / SC_MINIMIZE
	case "maximize":
		command := uintptr(0xF030) // SC_MAXIMIZE
		if w.maximized {
			command = 0xF120 // SC_RESTORE
		}
		procPostMessageW.Call(w.hwnd, 0x0112, command, 0)
	case "drag":
		procDiagnosticReleaseCapture.Call()
		procPostMessageW.Call(w.hwnd, 0x0112, 0xF012, 0) // SC_MOVE | HTCAPTION
	}
}

func (w *diagnosticLogWindow) actionResult(action, outcome string) {
	w.eval(fmt.Sprintf("window.diagnosticLogActionResult?.(%q,%q)", action, outcome))
}

func (w *diagnosticLogWindow) destroy() {
	w.open, w.ready, w.maximized = false, false, false
	w.theme = ""
	w.snapshots.offered, w.snapshots.shown = diagnosticLogSnapshot{}, diagnosticLogSnapshot{}
	w.haveLogRevision = false
	w.saveSnapshot = diagnosticLogSnapshot{}
	w.saveBusy = false
	if w.view != nil {
		w.view.Release()
		w.view = nil
	}
	w.browser = nil
	if w.hwnd != 0 {
		hwnd := w.hwnd
		w.hwnd = 0
		procDestroyWindow.Call(hwnd)
	}
}

const (
	diagnosticSaveMsg    = 0x8000 + 102
	diagnosticDestroyMsg = 0x8000 + 107
)

func diagnosticWndProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	w := &diagnosticWindow
	h := uintptr(hwnd)
	switch msg {
	case 0x0083: // WM_NCCALCSIZE: remove the caption but leave native sizing borders.
		if lParam != 0 {
			var window RECT
			procMoveMemory.Call(uintptr(unsafe.Pointer(&window)), lParam, unsafe.Sizeof(window))
			result, _, _ := procDefWindowProcW.Call(h, uintptr(msg), wParam, lParam)
			var left int32
			procMoveMemory.Call(uintptr(unsafe.Pointer(&left)), lParam, unsafe.Sizeof(left))
			top := window.Top + (left - window.Left)
			procMoveMemory.Call(lParam+unsafe.Offsetof(window.Top), uintptr(unsafe.Pointer(&top)), unsafe.Sizeof(top))
			return result
		}
	case 0x0024: // WM_GETMINMAXINFO
		if lParam != 0 {
			setMinTrackSize(lParam, 420, 290)
			return 0
		}
	case diagnosticDestroyMsg:
		w.destroy()
		return 0
	case WM_CLOSE_VAL:
		w.close()
		return 0
	case WM_MOVE_WV:
		if w.browser != nil {
			_ = w.browser.NotifyParentWindowPositionChanged()
		}
	case WM_SIZE_WV:
		if w.browser != nil && wParam != 1 { // SIZE_MINIMIZED
			w.resize()
		}
		if wParam == 0 || wParam == 2 { // SIZE_RESTORED, SIZE_MAXIMIZED
			maximized := wParam == 2
			if maximized != w.maximized {
				w.maximized = maximized
				if w.ready {
					w.eval(fmt.Sprintf("window.updateDiagnosticLogWindowState?.(%v)", maximized))
				}
			}
		}
	case diagnosticSaveMsg:
		visible := w.saveSnapshot
		w.saveSnapshot = diagnosticLogSnapshot{}
		if w.open && visible.text != "" {
			w.saveBusy = true
			saved, err := saveDiagnosticLogAs(h, visible.text)
			w.saveBusy = false
			switch {
			case errors.Is(err, os.ErrExist):
				w.actionResult("save", "exists")
			case err != nil:
				w.actionResult("save", "error")
			case saved:
				w.actionResult("save", "ok")
			default:
				w.actionResult("save", "cancel")
			}
		}
		return 0
	}
	result, _, _ := procDefWindowProcW.Call(h, uintptr(msg), wParam, lParam)
	return result
}
