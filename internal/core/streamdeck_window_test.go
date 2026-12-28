//go:build windows

package core

import (
	"os"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"unsafe"
)

func TestDeckRestoreOccludedWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	open := user32.NewProc("CreateDesktopW")
	use := user32.NewProc("SetThreadDesktop")
	current := user32.NewProc("GetThreadDesktop")
	closeDesktop := user32.NewProc("CloseDesktop")
	thread := kernel32.NewProc("GetCurrentThreadId")
	tid, _, _ := thread.Call()
	initial, _, _ := current.Call(tid)
	name, _ := syscall.UTF16PtrFromString("ChzzkDockWindowTest" + strconv.Itoa(os.Getpid()))
	d, _, err := open.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x01ff, 0)
	if d == 0 {
		t.Fatal(err)
	}
	defer closeDesktop.Call(d)
	if ok, _, err := use.Call(d); ok == 0 {
		t.Fatal(err)
	}
	defer use.Call(initial)

	const getPreviousWindow = 3
	getWindow := user32.NewProc("GetWindow")
	getStyle := user32.NewProc("GetWindowLongW")
	class, _ := syscall.UTF16PtrFromString("ChzzkDockTestTool")
	instance, _, _ := procGetModuleHandleW.Call(0)
	wc := WNDCLASSW{
		LpfnWndProc: syscall.NewCallback(func(hwnd, message, w, l uintptr) uintptr {
			if hwnd == mainDockHandle() {
				return dockWndProc(syscall.Handle(hwnd), uint32(message), w, l)
			}
			r, _, _ := procDefWindowProcW.Call(hwnd, message, w, l)
			return r
		}),
		HInstance:     syscall.Handle(instance),
		LpszClassName: class,
	}
	if atom, _, err := procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(class)), instance)
	makeWindow := func(topmost uintptr) uintptr {
		h, _, err := procCreateWindowExW.Call(topmost, uintptr(unsafe.Pointer(class)), 0, 0x10cf0000, 10, 10, 320, 300, 0, 0, instance, 0)
		if h == 0 {
			t.Fatal(err)
		}
		return h
	}
	h := makeWindow(0)
	defer procDestroyWindow.Call(h)
	cover := makeWindow(0)
	defer procDestroyWindow.Call(cover)
	if before, _, _ := getWindow.Call(h, getPreviousWindow); before != cover {
		t.Fatalf("expected ordinary covering window above target; got %#x instead of %#x", before, cover)
	}
	restoreTool(h)
	if before, _, _ := getWindow.Call(cover, getPreviousWindow); before != h {
		t.Fatalf("background tool did not rise: %#x instead of %#x", before, h)
	}
	if style, _, _ := getStyle.Call(h, ^uintptr(19)); style&0x8 != 0 {
		t.Fatal("ordinary window became pinned")
	}
	if !unobstructed(h) {
		t.Fatal("target remained obscured")
	}
	if got := windowState(h); got != "foreground" {
		t.Fatalf("raised but not focused window must count as shown: %q", got)
	}

	enable := user32.NewProc("EnableWindow")
	enable.Call(h, 0)
	if !windowBlocked(h) || windowState(h) == "foreground" {
		t.Fatal("disabled owner is not actionable")
	}
	enable.Call(h, 1)

	procShowWindow.Call(h, 6) // SW_MINIMIZE
	if state := windowState(h); state != "background" {
		t.Fatalf("minimized window state = %q", state)
	}
	restoreTool(h)
	if iconic, _, _ := isIconic.Call(h); iconic != 0 {
		t.Fatal("did not restore minimized window")
	}

	pinned := makeWindow(8)
	defer procDestroyWindow.Call(pinned)
	restoreTool(pinned)
	if style, _, _ := getStyle.Call(pinned, ^uintptr(19)); style&0x8 == 0 {
		t.Fatal("pinned window lost its pin")
	}

	// Stay on the locked desktop: t.Run would dispatch the HWND checks on another thread.
	procShowWindow.Call(pinned, 0)
	func() {
		t.Setenv("LOCALAPPDATA", t.TempDir())
		oldArgs := os.Args
		defer func() { os.Args = oldArgs }()
		os.Args = []string{os.Args[0]}
		testDock := makeWindow(WS_EX_APPWINDOW_VAL)
		defer procDestroyWindow.Call(testDock)
		dockHwnd = testDock
		defer func() { dockHwnd = 0; setDockTopmost = nil }()
		applied := 0
		setDockTopmost = func(pin bool) { applied++; SetWindowTopmost(testDock, pin) }
		pump := func() {
			for {
				var msg MSG
				if ok, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); ok == 0 {
					return
				}
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		check := func(expectState string, expectPin *bool) {
			t.Helper()
			state, pin := DeckMainWindow()
			if state != expectState || ((pin == nil) != (expectPin == nil)) || pin != nil && *pin != *expectPin {
				t.Fatalf("window=%s pin=%v, expected %s %v", state, pin, expectState, expectPin)
			}
		}
		no, yes := false, true
		oldShutdown := dockShutdownCallback
		defer func() { dockShutdownCallback = oldShutdown }()
		dockShutdownCallback = func() { t.Error("Stream Deck must not shut down Dock") }
		tap := func(toggle bool, expected string, pinned *bool) {
			t.Helper()
			wanted, failure := RequestDeckMainWindow(toggle)
			if failure != "" || wanted != expected {
				t.Fatalf("toggle target=%s failure=%s", wanted, failure)
			}
			pump()
			check(expected, pinned)
			if mainDockHandle() != testDock {
				t.Fatal("short tap destroyed the window")
			}
		}
		procShowWindow.Call(testDock, 6) // SW_MINIMIZE
		check("background", &no)

		// Queue via the tray's actual open function; dispatch the real dock window messages.
		// This HWND is native only; there is no user WebView or login on the isolated desktop.
		showDeckMainWindow()
		pump()
		check("foreground", &no)
		showDeckMainWindow()
		pump()
		check("foreground", &no)

		if failure := RequestDeckMainPin(true); failure != "" {
			t.Fatal(failure)
		}
		pump()
		check("foreground", &yes)
		if failure := RequestDeckMainPin(true); failure != "" {
			t.Fatal(failure)
		}
		pump()
		if applied != 1 {
			t.Fatalf("idempotent action repeated %d times", applied)
		}

		coverPinned := makeWindow(WS_EX_TOPMOST_VAL)
		defer procDestroyWindow.Call(coverPinned)
		procShowWindow.Call(testDock, 6) // SW_MINIMIZE
		check("background", &yes)
		procShowWindow.Call(coverPinned, 0) // return to a restorable desktop
		showDeckMainWindow()
		pump()
		check("foreground", &yes)
		tap(false, "foreground", &yes) // Older plugin open is idempotent.
		tap(true, "closed", nil)
		tap(true, "foreground", &yes)
		procShowWindow.Call(testDock, 6)
		tap(true, "foreground", &yes)
		enable.Call(testDock, 0)
		if _, failure := RequestDeckMainWindow(true); failure != "window_blocked" {
			t.Fatal("modal owner must be left alone")
		}
		if failure := RequestDeckMainPin(false); failure != "window_blocked" {
			t.Fatal(failure)
		}
		enable.Call(testDock, 1)
		if failure := RequestDeckMainPin(false); failure != "" {
			t.Fatal(failure)
		}
		pump()
		check("foreground", &no)
		tap(true, "closed", nil)
		tap(true, "foreground", &no)
		restoreTool(cover)
		check("background", &no)
		tap(true, "foreground", &no)
		if applied != 2 {
			t.Fatalf("pin transitions=%d", applied)
		}

		if failure := RequestDeckMainPin(true); failure != "" {
			t.Fatal(failure)
		}
		procShowWindow.Call(testDock, 0) // hide before the UI thread sees the queued pin
		pump()
		check("closed", nil)
		if failure := RequestDeckMainPin(true); failure != "window_closed" {
			t.Fatal(failure)
		}
		if pinned := nativeDockPin(testDock); applied != 2 || pinned == nil || *pinned {
			t.Fatal("hidden dock changed pin")
		}
		showDeckMainWindow()
		pump()
		check("foreground", &no)
	}()
	for _, tool := range []ToolWindow{ChatWindow, CustomRemoteWindow} {
		func() {
			if hwnd, err := tool.RequestDeckPin(true); hwnd != 0 || err != "window_closed" {
				t.Fatalf("closed tool unexpectedly accepted pin: %v %s", hwnd, err)
			}
			class, _ := syscall.UTF16PtrFromString(string(tool))
			var attempts int
			var setterOK bool
			wc := WNDCLASSW{
				LpfnWndProc: syscall.NewCallback(func(hwnd, message, w, l uintptr) uintptr {
					if message == deckToolPinMsg {
						applyDeckWindowPin(hwnd, w, true, func(p bool) {
							attempts++
							setterOK = setToolWindowPin(hwnd, p)
						})
						return 0
					}
					r, _, _ := procDefWindowProcW.Call(hwnd, message, w, l)
					return r
				}),
				HInstance: syscall.Handle(instance), LpszClassName: class,
			}
			if atom, _, err := procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
				t.Fatal(err)
			}
			unregister := user32.NewProc("UnregisterClassW")
			defer unregister.Call(uintptr(unsafe.Pointer(class)), instance)
			hwnd, _, err := procCreateWindowExW.Call(WS_EX_APPWINDOW_VAL, uintptr(unsafe.Pointer(class)), 0, 0x10cf0000, 10, 10, 320, 300, 0, 0, instance, 0)
			if hwnd == 0 {
				t.Fatal(err)
			}
			defer procDestroyWindow.Call(hwnd)
			pump := func() {
				for {
					var m MSG
					if ok, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); ok == 0 {
						return
					}
					procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
				}
			}
			change := func(pin bool) {
				t.Helper()
				target, failure := tool.RequestDeckPin(pin)
				if target != hwnd || failure != "" {
					t.Fatalf("requested pin rejected: %v %s", target, failure)
				}
				pump()
				if done, failure := tool.ConfirmDeckPin(target, pin); !done || failure != "" || !setterOK {
					t.Fatalf("pin was not confirmed: %v %s", done, failure)
				}
			}
			change(true)
			change(true)
			if attempts != 1 {
				t.Fatalf("idempotent repeat changed pin %d times", attempts)
			}
			procShowWindow.Call(hwnd, 6) // SW_MINIMIZE
			change(false)
			if i, _, _ := isIconic.Call(hwnd); i == 0 {
				t.Fatal("pin action restored a minimized tool")
			}
			enable.Call(hwnd, 0)
			if target, failure := tool.RequestDeckPin(true); target != 0 || failure != "window_blocked" {
				t.Fatalf("blocked tool accepted: %v %s", target, failure)
			}
			enable.Call(hwnd, 1)
			target, failure := tool.RequestDeckPin(true)
			if target != hwnd || failure != "" {
				t.Fatalf("queue pin: %v %s", target, failure)
			}
			procShowWindow.Call(hwnd, 0) // hide before the UI handles the queued message
			pump()
			if done, failure := tool.ConfirmDeckPin(target, true); done || failure != "window_closed" || attempts != 2 {
				t.Fatalf("hidden tool changed pin: %v %s attempts=%d", done, failure, attempts)
			}
			if _, pin := tool.DeckWindow(); pin != nil {
				t.Fatal("hidden tool exposes an actionable pin state")
			}
		}()
	}
}
