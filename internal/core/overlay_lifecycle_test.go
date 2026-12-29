//go:build windows

package core

import (
	"bytes"
	"fmt"
	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestMinTrackSizeUpdatesOnlyMinimum(t *testing.T) {
	setMinTrackSize(0, 1, 2)
	info := &MINMAXINFO{PtMaxSize: POINT{X: 1920, Y: 1080}, PtMaxTrackSize: POINT{X: 900, Y: 700}}
	want := *info
	want.PtMinTrackSize = POINT{X: 360, Y: 480}
	var pin runtime.Pinner
	pin.Pin(info)
	defer pin.Unpin()
	setMinTrackSize(uintptr(unsafe.Pointer(info)), 360, 480)
	if *info != want {
		t.Fatalf("unexpected window bounds: %+v", info)
	}
}

func TestWebViewCallbacksRejectMissingArgs(t *testing.T) {
	link := &linkViewerEventSink{}
	nav := &publicCollabNavigationSink{}
	if link.Invoke(nil, nil) != 0x80004003 || link.NewWindow(nil, nil) != 0x80004003 || nav.Invoke(nil, nil) != 0x80004003 {
		t.Fatal("missing event arguments must return E_POINTER")
	}
	if publicCollabNavigationComplete(nil, 1) {
		t.Fatal("nil navigation completed args must return false")
	}
}

func TestCopyUTF16FixedNullTerminates(t *testing.T) {
	var buf [4]uint16
	copyUTF16Fixed(buf[:], "abcdef")
	if buf[len(buf)-1] != 0 || syscall.UTF16ToString(buf[:]) != "abc" {
		t.Fatalf("overlong ASCII not safely NUL-terminated: %v (%q)", buf, syscall.UTF16ToString(buf[:]))
	}
	// Each emoji takes 2 UTF-16 code units; a 4-element buffer (3 usable + NUL) must not leave a trailing high surrogate.
	copyUTF16Fixed(buf[:], "😀😀")
	if buf[len(buf)-1] != 0 || buf[2] != 0 || syscall.UTF16ToString(buf[:]) != "😀" {
		t.Fatalf("surrogate pair split at boundary: %x (%q)", buf, syscall.UTF16ToString(buf[:]))
	}
	copyUTF16Fixed(buf[:], "ok")
	if buf[2] != 0 || buf[3] != 0 || syscall.UTF16ToString(buf[:]) != "ok" {
		t.Fatalf("short string copy failed: %v (%q)", buf, syscall.UTF16ToString(buf[:]))
	}
}

func runMemoryTargetHelper(t *testing.T) {
	runHelperWebview(t, func(hwnd syscall.Handle, chromium *edge.Chromium, _ *edge.ICoreWebView2CookieManager, _ *[]*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler]) {
		base, err := chromium.GetController().GetCoreWebView2()
		if err != nil {
			t.Fatal(err)
		}
		defer base.Release()
		baseVtbl := *(**[3]uintptr)(unsafe.Pointer(base))
		iid := edge.NewGUID("{6921f954-79b0-437f-a997-c85811897c68}")
		var view **[121]uintptr
		syscall.SyscallN(baseVtbl[0], uintptr(unsafe.Pointer(base)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&view)))
		if view == nil {
			t.Fatal("WebView2 runtime does not support memory target")
		}
		vtbl := *view
		defer syscall.SyscallN(vtbl[2], uintptr(unsafe.Pointer(view)))
		for _, want := range []uint32{1, 0} {
			setWebViewMemoryTarget(chromium, want == 1)
			var got uint32
			hr, _, _ := syscall.SyscallN(vtbl[119], uintptr(unsafe.Pointer(view)), uintptr(unsafe.Pointer(&got)))
			if hr != 0 || got != want {
				t.Fatalf("memory target: got %d, want %d, HRESULT %#x", got, want, hr)
			}
		}
		procPostMessageW.Call(uintptr(hwnd), WM_CLOSE_VAL, 0, 0)
	})
}

func TestWebViewMemoryTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAuthWebviewHelper$")
	cmd.Env = append(os.Environ(), "CHZZK_AUTH_TEST_ROLE=memory_target", "LOCALAPPDATA="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("memory target helper: %v\n%s", err, out)
	}
}

func TestOverlayLifecycleHelper(t *testing.T) {
	if os.Getenv("CHZZK_OVERLAY_TEST") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 2)
	if hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}
	RunToolWebview(ToolWebviewConfig{
		Title: "Overlay lifecycle test", ClassName: os.Getenv("CHZZK_OVERLAY_CLASS"),
		MutexName: os.Getenv("CHZZK_OVERLAY_MUTEX"), StateFileName: "overlay-test.json",
		DefaultWidth: 320, DefaultHeight: 240, TargetURL: os.Getenv("CHZZK_OVERLAY_URL"),
		ProfileDir:  filepath.Join(os.Getenv("LOCALAPPDATA"), "overlay-test-profile"),
		ChatOverlay: true, CustomOverlay: true, OverlayLayer: OverlayLayer{ID: "ad-hud"},
	})
}

func TestOverlayWindowLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>overlay lifecycle test</body></html>")
	}))
	defer server.Close()
	var initialHandles uint32
	for i := 0; i < 5; i++ {
		class := fmt.Sprintf("ChzzkOverlayLifecycleTest-%d-%d", os.Getpid(), i)
		className, _ := syscall.UTF16PtrFromString(class)
		cmd := exec.Command(os.Args[0], "-test.run=^TestOverlayLifecycleHelper$")
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		cmd.Env = append(os.Environ(), "CHZZK_OVERLAY_TEST=1", "CHZZK_OVERLAY_CLASS="+class,
			"CHZZK_OVERLAY_MUTEX=Local\\"+class, "CHZZK_OVERLAY_URL="+server.URL, "LOCALAPPDATA="+t.TempDir())
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		finished := make(chan error, 1)
		go func() { finished <- cmd.Wait() }()
		var hwnd uintptr
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			hwnd, _, _ = procFindWindowW.Call(uintptr(unsafe.Pointer(className)), 0)
			if hwnd != 0 {
				break
			}
			select {
			case err := <-finished:
				t.Fatalf("overlay exited before opening: %v\n%s", err, output.String())
			default:
			}
		}
		if hwnd == 0 {
			_ = cmd.Process.Kill()
			t.Fatal("overlay window did not open")
		}
		// Allow WebView2 initialization, then exercise the three window styles.
		time.Sleep(2 * time.Second)
		for _, mode := range []uintptr{0, 1, 2, 0} {
			procPostMessageW.Call(hwnd, overlaySetModeMessage, mode, 0)
			time.Sleep(100 * time.Millisecond)
		}
		procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
		select {
		case err := <-finished:
			if err != nil {
				t.Fatalf("overlay exit: %v", err)
			}
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("overlay did not close")
		}
		var handles uint32
		process, _, _ := procGetCurrentProcess.Call()
		ok, _, err := kernel32.NewProc("GetProcessHandleCount").Call(process, uintptr(unsafe.Pointer(&handles)))
		if ok == 0 {
			t.Fatalf("GetProcessHandleCount: %v", err)
		}
		if i == 1 {
			initialHandles = handles
		}
		if i == 4 && handles > initialHandles+8 {
			t.Fatalf("parent handles grew from %d to %d", initialHandles, handles)
		}
		t.Logf("cycle %d: parent handles %d", i+1, handles)
	}
	time.Sleep(5 * time.Second)
}

func TestWarmOverlayChild(t *testing.T) {
	class := os.Getenv("CHZZK_TEST_WARM_CLASS")
	if class == "" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 2)
	if hr != 0 && hr != 1 {
		t.Fatalf("COM initialization: %#x", hr)
	}
	defer procCoUninitialize.Call()
	id := os.Getenv("CHZZK_TEST_WARM_LAYER")
	RunToolWebview(ToolWebviewConfig{
		Title: "Warm overlay test", ClassName: class, MutexName: "Local\\test-" + class,
		StateFileName: "warm-overlay-test.json", DefaultWidth: 180, DefaultHeight: 100,
		TargetURL: os.Getenv("CHZZK_TEST_WARM_URL"), ProfileDir: filepath.Join(os.Getenv("LOCALAPPDATA"), "warm-overlay-test"),
		ChatOverlay: true, CustomOverlay: true, OverlayLayer: OverlayLayer{ID: id},
		AdHudPreviewOnly: id == "ad-hud",
	})
}

func TestWarmOverlayReuse(t *testing.T) {
	if testing.Short() || os.Getenv("CHZZK_OVERLAY_INTEGRATION") != "1" {
		t.Skip("requires a Windows interactive desktop with WebView2")
	}
	for _, id := range []string{"chzzk", "ad-hud"} {
		t.Run(id, func(t *testing.T) {
			var loads atomic.Int32
			ready := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					loads.Add(1)
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					fmt.Fprint(w, `<body style="background:transparent"><script>fetch("/ready")</script>`)
				case "/ready":
					select {
					case ready <- struct{}{}:
					default:
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			class := fmt.Sprintf("ChzzkWarmOverlayTest-%d-%s", os.Getpid(), id)
			classPtr, err := syscall.UTF16PtrFromString(class)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestWarmOverlayChild$")
			cmd.Env = append(os.Environ(), "CHZZK_TEST_WARM_CLASS="+class, "CHZZK_TEST_WARM_URL="+server.URL,
				"CHZZK_TEST_WARM_LAYER="+id, "LOCALAPPDATA="+t.TempDir())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			waited := false
			defer func() {
				if !waited {
					_ = cmd.Process.Kill()
					<-done
				}
			}()
			find := func() uintptr {
				hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classPtr)), 0)
				return hwnd
			}
			select {
			case <-ready:
			case <-time.After(12 * time.Second):
				t.Fatal("overlay page did not initialize")
			}
			hwnd := find()
			if hwnd == 0 {
				t.Fatal("overlay did not create a window")
			}
			waitState := func(parked bool) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					visible, _, _ := procIsWindowVisible.Call(hwnd)
					if find() == hwnd && overlayWindowParked(hwnd) == parked && (visible == 0) == parked {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("same HWND did not reach parked=%v (current=%#x)", parked, find())
			}
			msg := uintptr(overlayWarmMessage)
			if id == "ad-hud" {
				msg = overlayHudVisibleMessage
			}
			waitState(false)
			for _, flag := range []uintptr{0, 1, 0, 1} {
				if ok, _, _ := procPostMessageW.Call(hwnd, msg, flag, 0); ok == 0 {
					t.Fatal("could not post visibility change")
				}
				waitState(flag == 0)
			}
			if got := loads.Load(); got != 1 {
				t.Fatalf("repeat visibility caused navigation: %d page loads", got)
			}
			if ok, _, _ := procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0); ok == 0 {
				t.Fatal("could not post shutdown")
			}
			select {
			case err := <-done:
				waited = true
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("overlay did not close")
			}
		})
	}
}
