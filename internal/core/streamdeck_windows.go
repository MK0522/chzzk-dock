package core

import (
	"fmt"
	"os"
	"sync/atomic"
	"unsafe"
)

type ToolWindow string

const (
	ChatWindow         ToolWindow = "ChzzkChatWindowClass"
	CustomRemoteWindow ToolWindow = "ChzzkCustomRemoteWindowClass"
)

var (
	isIconic        = user32.NewProc("IsIconic")
	windowAt        = user32.NewProc("WindowFromPoint")
	ancestor        = user32.NewProc("GetAncestor")
	isWindowEnabled = user32.NewProc("IsWindowEnabled")
	windowStyle     = user32.NewProc("GetWindowLongW")
	toolRelation    = user32.NewProc("GetWindow")
	lastPopup       = user32.NewProc("GetLastActivePopup")
)

func windowState(hwnd uintptr) string {
	if hwnd == 0 {
		return "closed"
	}
	if windowBlocked(hwnd) {
		return "background"
	}
	if unobstructed(hwnd) {
		return "foreground"
	}
	return "background"
}

func windowBlocked(hwnd uintptr) bool {
	enabled, _, _ := isWindowEnabled.Call(hwnd)
	return hwnd != 0 && enabled == 0
}

func (tool ToolWindow) State() string { return windowState(findWindowByClass(string(tool))) }
func (tool ToolWindow) Blocked() bool { return windowBlocked(findWindowByClass(string(tool))) }

// A Stream Deck press doesn't necessarily transfer Windows keyboard focus.
// Use visible points on the window itself rather than activation alone.
func unobstructed(hwnd uintptr) bool {
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		return false
	}
	if minimized, _, _ := isIconic.Call(hwnd); minimized != 0 {
		return false
	}
	var rect RECT
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return false
	}
	if rect.Right-rect.Left < 48 || rect.Bottom-rect.Top < 48 {
		return false
	}
	for _, pt := range [][2]int32{{rect.Left + 20, rect.Top + 20}, {rect.Right - 20, rect.Top + 20}, {rect.Left + 20, rect.Bottom - 20}, {rect.Right - 20, rect.Bottom - 20}, {(rect.Left + rect.Right) / 2, (rect.Top + rect.Bottom) / 2}} {
		packed := uintptr(uint32(pt[0])) | uintptr(uint32(pt[1]))<<32
		hit, _, _ := windowAt.Call(packed)
		root, _, _ := ancestor.Call(hit, 2)
		if root != hwnd {
			return false
		}
	}
	return true
}

// Operate on the existing window by posting to its own UI thread.
func (tool ToolWindow) ShowOrToggleExisting(toggle bool) string {
	hwnd := findWindowByClass(string(tool))
	if hwnd == 0 {
		return "absent"
	}
	if windowBlocked(hwnd) {
		return "window_blocked"
	}
	msg, operation := uintptr(dockToolRaiseMsg), "restored"
	if toggle && windowState(hwnd) == "foreground" {
		msg, operation = WM_CLOSE_VAL, "closed"
	}
	if ok, _, _ := procPostMessageW.Call(hwnd, msg, 0, 0); ok == 0 {
		return "unavailable"
	}
	return operation
}

func restoreTool(hwnd uintptr) {
	if windowBlocked(hwnd) {
		return
	}
	if minimized, _, _ := isIconic.Call(hwnd); minimized != 0 {
		procShowWindow.Call(hwnd, 9 /* SW_RESTORE */)
	}
	const placeOnly = SWP_NOSIZE_VAL | SWP_NOMOVE_VAL | 0x0010 // SWP_NOACTIVATE
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, placeOnly|0x0040 /* SWP_SHOWWINDOW */)
	procSetForegroundWindow.Call(hwnd)
	if unobstructed(hwnd) {
		return
	}

	// A background foreground-lock can leave HWND_TOP behind a normal window.
	// Briefly moving through the topmost band raises our window without
	// changing keyboard focus or the user's actual pin setting.
	owner, _, _ := toolRelation.Call(hwnd, 4 /* GW_OWNER */)
	popup, _, _ := lastPopup.Call(hwnd)
	enabledPopup, _, _ := toolRelation.Call(hwnd, 6 /* GW_ENABLEDPOPUP */)
	if owner != 0 || popup != 0 && popup != hwnd || enabledPopup != 0 && enabledPopup != hwnd {
		return
	}
	style, _, _ := windowStyle.Call(hwnd, ^uintptr(19) /* GWL_EXSTYLE */)
	if moved, _, _ := procSetWindowPos.Call(hwnd, HWND_TOPMOST_VAL, 0, 0, 0, 0, placeOnly); moved == 0 || style&WS_EX_TOPMOST_VAL != 0 {
		return
	}
	if reset, _, _ := procSetWindowPos.Call(hwnd, HWND_NOTOPMOST_VAL, 0, 0, 0, 0, placeOnly); reset == 0 {
		if retried, _, _ := procSetWindowPos.Call(hwnd, HWND_NOTOPMOST_VAL, 0, 0, 0, 0, placeOnly); retried == 0 {
			LogWarn("[Stream Deck] Failed to restore the original window pin state.")
		}
	}
}

const (
	dockRemoteMsg    = 0x8000 + 102
	dockToolRaiseMsg = 0x8000 + 103
	deckDockOpenMsg  = 0x8000 + 104
	deckDockPinMsg   = 0x8000 + 105
	deckToolPinMsg   = 0x8000 + 106
	deckDockHideMsg  = 0x8000 + 107
)

func mainDockHandle() uintptr {
	dockHwndMu.Lock()
	defer dockHwndMu.Unlock()
	return dockHwnd
}

func visibleDockWindow(hwnd uintptr) bool {
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	return hwnd != 0 && visible != 0
}

func nativeDockPin(hwnd uintptr) *bool {
	// Dock and tool WebViews always have WS_EX_APPWINDOW.
	style, _, _ := windowStyle.Call(hwnd, ^uintptr(19) /* GWL_EXSTYLE */)
	if style == 0 {
		return nil
	}
	pinned := style&WS_EX_TOPMOST_VAL != 0
	return &pinned
}

func (tool ToolWindow) DeckWindow() (status string, pinned *bool) {
	hwnd := findWindowByClass(string(tool))
	if !visibleDockWindow(hwnd) {
		return windowState(hwnd), nil
	}
	return windowState(hwnd), nativeDockPin(hwnd)
}

func (tool ToolWindow) RequestDeckPin(enabled bool) (uintptr, string) {
	if tool != ChatWindow && tool != CustomRemoteWindow && tool != CollabChatReaderWindow {
		return 0, "unsupported"
	}
	hwnd := findWindowByClass(string(tool))
	if !visibleDockWindow(hwnd) {
		return 0, "window_closed"
	}
	if windowBlocked(hwnd) {
		return 0, "window_blocked"
	}
	if state := nativeDockPin(hwnd); state == nil {
		return 0, "unavailable"
	} else if *state == enabled {
		return hwnd, ""
	}
	if !postDeckWindowFlag(hwnd, deckToolPinMsg, enabled) {
		return 0, "unavailable"
	}
	return hwnd, ""
}

func (tool ToolWindow) ConfirmDeckPin(hwnd uintptr, enabled bool) (bool, string) {
	if !visibleDockWindow(hwnd) || findWindowByClass(string(tool)) != hwnd {
		return false, "window_closed"
	}
	if windowBlocked(hwnd) {
		return false, "window_blocked"
	}
	pin := nativeDockPin(hwnd)
	return pin != nil && *pin == enabled, ""
}

func postDeckWindowFlag(hwnd, msg uintptr, enabled bool) bool {
	flag := uintptr(0)
	if enabled {
		flag = 1
	}
	ok, _, _ := procPostMessageW.Call(hwnd, msg, flag, 0)
	return ok != 0
}

func applyDeckWindowPin(hwnd, flag uintptr, ready bool, apply func(bool)) {
	if ready && flag <= 1 && visibleDockWindow(hwnd) && !windowBlocked(hwnd) && apply != nil {
		apply(flag == 1)
	}
}

func setToolWindowPin(hwnd uintptr, pin bool) bool {
	pos := HWND_NOTOPMOST_VAL
	if pin {
		pos = HWND_TOPMOST_VAL
	}
	const keepPlacement = SWP_NOSIZE_VAL | SWP_NOMOVE_VAL | 0x0010 // SWP_NOACTIVATE
	ok, _, _ := procSetWindowPos.Call(hwnd, pos, 0, 0, 0, 0, keepPlacement)
	return ok != 0
}

func DeckMainWindow() (status string, pinned *bool) {
	hwnd := mainDockHandle()
	if !visibleDockWindow(hwnd) {
		return "closed", nil
	}
	return windowState(hwnd), nativeDockPin(hwnd)
}

// Decide on the native state at the time of the tap, not a cached plugin snapshot.
func RequestDeckMainWindow(toggle bool) (string, string) {
	hwnd := mainDockHandle()
	if hwnd == 0 {
		if requestDeckMainOpen() {
			return "foreground", ""
		}
		return "", "unavailable"
	}
	if windowBlocked(hwnd) {
		return "", "window_blocked"
	}
	msg, target := uintptr(dockToolRaiseMsg), "foreground"
	if toggle && windowState(hwnd) == "foreground" {
		msg, target = deckDockHideMsg, "closed"
	}
	if ok, _, _ := procPostMessageW.Call(hwnd, msg, 0, 0); ok == 0 {
		return "", "unavailable"
	}
	return target, ""
}

func requestDeckMainOpen() bool {
	hwnd := overlayTrayWindow()
	if hwnd == 0 {
		return false
	}
	var owner uint32
	user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&owner)))
	if owner != uint32(os.Getpid()) {
		return false
	}
	ok, _, _ := procPostMessageW.Call(hwnd, deckDockOpenMsg, 0, 0)
	return ok != 0
}

// The tray owns the main WebView, including initial creation when it has no HWND yet.
func showDeckMainWindow() {
	if DockRemoteBlocked() {
		return
	}
	if mainDockHandle() == 0 {
		ShowDockWindow()
	}
	if hwnd := mainDockHandle(); hwnd != 0 {
		procPostMessageW.Call(hwnd, dockToolRaiseMsg, 0, 0)
	}
}

func RequestDeckMainPin(enabled bool) string {
	hwnd := mainDockHandle()
	if !visibleDockWindow(hwnd) {
		return "window_closed"
	}
	if windowBlocked(hwnd) {
		return "window_blocked"
	}
	if state := nativeDockPin(hwnd); state != nil && *state == enabled {
		return ""
	}
	if !postDeckWindowFlag(hwnd, deckDockPinMsg, enabled) {
		return "unavailable"
	}
	return ""
}

var remotePanelState atomic.Uint32 // 0 unknown, 1 closed, 2 open
var pendingRemote bool             // only used on the tray's UI thread

func DockRemoteState() (panel *bool, foreground bool) {
	hwnd := mainDockHandle()
	open := false
	if hwnd == 0 {
		return &open, false
	}
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	minimized, _, _ := isIconic.Call(hwnd)
	if visible == 0 || minimized != 0 {
		return &open, false
	}
	if state := remotePanelState.Load(); state != 0 {
		open = state == 2
		panel = &open
	}
	return panel, windowState(hwnd) == "foreground"
}

func DockRemoteBlocked() bool {
	return windowBlocked(mainDockHandle())
}

func RequestDockRemote(open bool) bool {
	hwnd := overlayTrayWindow()
	return hwnd != 0 && postDeckWindowFlag(hwnd, dockRemoteMsg, open)
}

func showDockRemote(open bool) {
	if DockRemoteBlocked() {
		return
	}
	if open {
		pendingRemote = activeDockChromium == nil || remotePanelState.Load() == 0
		showDeckMainWindow()
	}
	if !pendingRemote && activeDockChromium != nil {
		activeDockChromium.Eval(fmt.Sprintf("window.__dockRemote?.(%t);", open))
	}
}

// Observe actual panel changes, including Esc, pop-out and navigation to other panels.
const dockRemoteScript = `(()=>{
 const panel=document.getElementById('remote-panel');
 if(!panel||!window.chrome?.webview)return;
 const isOpen=()=>panel.classList.contains('open');
 const sync=()=>window.chrome.webview.postMessage(isOpen()?'remote-panel:open':'remote-panel:closed');
 new MutationObserver(sync).observe(panel,{attributes:true,attributeFilter:['class']});
 let cancelPending;
 window.__dockRemote=(open)=>{
   cancelPending?.();
   function apply(){
     cancelPending?.();
     if(isOpen()!==open && (!open || window.userChannelId))toggleRemotePanel();
     sync();
   }
   if(open&&!window.userChannelId){
     const timer=setTimeout(()=>{cancelPending();sync()},6000);
     cancelPending=()=>{
       clearTimeout(timer);
       window.removeEventListener('dock-channel-ready',apply);
       cancelPending=null;
     };
     window.addEventListener('dock-channel-ready',apply);
   }else apply();
 };
 sync();
})()`
