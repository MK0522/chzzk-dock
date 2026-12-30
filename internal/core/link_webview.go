//go:build windows

package core

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const MaxWebLinkLength = 16 * 1024

func validWebLink(raw string) bool {
	if len(raw) > MaxWebLinkLength || strings.ContainsAny(raw, "\\\r\n\t\x00") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http")
}

func externalBrowserForLink(data []byte, fallback bool) bool {
	var settings struct {
		ExternalBrowserGuard *bool `json:"external_browser_guard"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return fallback
	}
	return settings.ExternalBrowserGuard == nil || *settings.ExternalBrowserGuard
}

func routeWebLink(raw string, useExternal bool, external, isolated func(string) error) error {
	if !validWebLink(raw) {
		return fmt.Errorf("invalid HTTP(S) link")
	}
	if useExternal {
		return external(raw)
	}
	return isolated(raw)
}

func openInterceptedWebLink(raw string) {
	// Tool/login windows live in other processes whose general settings cache may be stale.
	data, _ := os.ReadFile(SettingsFilePath())
	useExternal := externalBrowserForLink(data, LoadSettings().IsExternalBrowserGuard())
	err := routeWebLink(raw, useExternal, func(target string) error {
		OpenBrowser(target)
		return nil
	}, startLinkViewer)
	if err != nil {
		LogWarn("[Link Viewer] 링크를 열지 못했습니다 (%T)", err)
	}
}

func startLinkViewer(target string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--link-viewer")
	cmd.Stdin = strings.NewReader(target)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			LogWarn("[Link Viewer] 창 프로세스 종료 오류: %v", err)
		}
	}()
	return nil
}

func RunLinkViewer(target string) {
	if !validWebLink(target) {
		return
	}
	RunToolWebview(ToolWebviewConfig{
		Title:              "링크 뷰어 - CHZZK OBS Dock",
		ClassName:          "ChzzkLinkViewerWindowClass",
		MutexName:          fmt.Sprintf("Local\\ChzzkLinkViewer_%d", os.Getpid()),
		StateFileName:      "link_viewer_window.json",
		DefaultWidth:       1000,
		DefaultHeight:      720,
		TargetURL:          target,
		ProfileDir:         filepath.Join(AppDataDir(), "link_viewer_profile"),
		IsolatedLinkViewer: true,
	})
}

type linkNavigationStartHandler interface {
	combridge.IUnknown
	Invoke(sender *edge.ICoreWebView2, args unsafe.Pointer) uintptr
}

// Distinct Invoke method names keep the Go interface types disjoint in combridge.
type linkNewWindowEventHandler interface {
	combridge.IUnknown
	NewWindow(sender *edge.ICoreWebView2, args unsafe.Pointer) uintptr
}

type linkViewerEventSink struct{}

func init() {
	combridge.RegisterVTable[combridge.IUnknown, linkNavigationStartHandler](
		"{9adbe429-f36d-432b-9ddc-f8881fbd76e3}",
		func(this uintptr, sender *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
			return combridge.Resolve[linkNavigationStartHandler](this).Invoke(sender, args)
		},
	)
	combridge.RegisterVTable[combridge.IUnknown, linkNewWindowEventHandler](
		"{d4c185fe-c81c-4989-97af-2d3fa7ab5651}",
		func(this uintptr, sender *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
			return combridge.Resolve[linkNewWindowEventHandler](this).NewWindow(sender, args)
		},
	)
}

func linkViewerEventURI(args unsafe.Pointer, getURI edge.ComProc) string {
	var uri *uint16
	hr, _, _ := getURI.Call(uintptr(args), uintptr(unsafe.Pointer(&uri)))
	if hr != 0 || uri == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(uri)))
	return windows.UTF16PtrToString(uri)
}

func (*linkViewerEventSink) Invoke(_ *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
	// ICoreWebView2NavigationStartingEventArgs: get_Uri (3), put_Cancel (8).
	if args == nil {
		return 0x80004003
	}
	vtable := *(**[9]edge.ComProc)(args)
	if !validWebLink(linkViewerEventURI(args, vtable[3])) {
		hr, _, _ := vtable[8].Call(uintptr(args), 1)
		return hr
	}
	return 0
}

func (*linkViewerEventSink) NewWindow(sender *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
	// ICoreWebView2NewWindowRequestedEventArgs: get_Uri (3), put_Handled (6), get_IsUserInitiated (8).
	if args == nil {
		return 0x80004003
	}
	vtable := *(**[9]edge.ComProc)(args)
	hr, _, _ := vtable[6].Call(uintptr(args), 1)
	if hr != 0 {
		return hr
	}
	var userInitiated int32
	hr, _, _ = vtable[8].Call(uintptr(args), uintptr(unsafe.Pointer(&userInitiated)))
	if hr == 0 && userInitiated != 0 && sender != nil {
		if target := linkViewerEventURI(args, vtable[3]); validWebLink(target) {
			_ = sender.Navigate(target)
		}
	}
	return 0
}

func installIsolatedLinkViewerGuards(chromium *edge.Chromium) (func(), error) {
	settings, err := chromium.GetSettings()
	if err != nil || settings == nil {
		return nil, fmt.Errorf("link viewer settings unavailable")
	}
	err = settings.PutIsWebMessageEnabled(false)
	settings.Release()
	if err != nil {
		return nil, err
	}
	view, err := chromium.GetController().GetCoreWebView2()
	if err != nil || view == nil {
		return nil, fmt.Errorf("link viewer unavailable")
	}
	// ICoreWebView2 uses one shared base ABI for these event registrations.
	const addNavigationStarting, removeNavigationStarting = 7, 8
	const addNewWindowRequested, removeNewWindowRequested = 44, 45
	vtable := *(**[46]edge.ComProc)(unsafe.Pointer(view))
	ptr := uintptr(unsafe.Pointer(view))
	nav := combridge.New[linkNavigationStartHandler](&linkViewerEventSink{})
	popup := combridge.New[linkNewWindowEventHandler](&linkViewerEventSink{})
	var navToken, popupToken uint64
	hr, _, _ := vtable[addNavigationStarting].Call(ptr, nav.Ref(), uintptr(unsafe.Pointer(&navToken)))
	if hr != 0 {
		nav.Close()
		popup.Close()
		view.Release()
		return nil, fmt.Errorf("NavigationStarting error 0x%X", uint32(hr))
	}
	hr, _, _ = vtable[addNewWindowRequested].Call(ptr, popup.Ref(), uintptr(unsafe.Pointer(&popupToken)))
	if hr != 0 {
		vtable[removeNavigationStarting].Call(ptr, uintptr(navToken))
		nav.Close()
		popup.Close()
		view.Release()
		return nil, fmt.Errorf("NewWindowRequested error 0x%X", uint32(hr))
	}
	return func() {
		vtable[removeNewWindowRequested].Call(ptr, uintptr(popupToken))
		vtable[removeNavigationStarting].Call(ptr, uintptr(navToken))
		nav.Close()
		popup.Close()
		view.Release()
		runtime.KeepAlive(view)
	}, nil
}
