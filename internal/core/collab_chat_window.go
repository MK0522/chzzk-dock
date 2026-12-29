//go:build windows

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
)

const CollabChatReaderWindow ToolWindow = "ChzzkCollabChatReaderWindowClass"

func RunCollabChatWebview(port int, view, channelID string) {
	target := publicCollabRendererURL(port)
	if target == "" || view != "window" || !ValidCollabChannelID(channelID) {
		return
	}
	className := string(CollabChatReaderWindow)
	RunToolWebview(ToolWebviewConfig{
		Title: "합방 채팅", ClassName: className,
		MutexName:     `Local\` + className + "Mutex",
		StateFileName: "collab_chat_window_window.json",
		StoragePinKey: "chzzk_collab_chat_preview_window_pin",
		DefaultWidth:  440, DefaultHeight: 760,
		AlignRight:   true,
		TargetURL:    target,
		PublicCollab: true,
		ProfileDir:   filepath.Join(AppDataDir(), "collab_renderer_window_profile"),
	})
}

// publicCollabWebViewSync keeps the last configuration sent to a single
// document. A feed change still has to reach the page when the config matches.
type publicCollabWebViewSync struct {
	config []byte
}

func (s *publicCollabWebViewSync) update(payload []byte, delta publicCollabDelta, ackSetting bool) string {
	var script strings.Builder
	// An explicit settings save confirms the UI's pending selection even when
	// the resulting settings match the last poll (e.g. a quick A -> B -> A).
	if len(payload) != 0 && (ackSetting || !bytes.Equal(payload, s.config)) {
		fmt.Fprintf(&script, "window.__dockPublicCollab?.(%s);", payload)
		// configure returns a new buffer on every response.
		s.config = payload
	}
	if delta.changed() {
		if wire, err := json.Marshal(delta); err == nil {
			fmt.Fprintf(&script, "window.__dockPublicCollabFeed?.(%s);", wire)
		}
	}
	return script.String()
}

const publicCollabExpiryTimer = 0x4346

type publicCollabNavigationSink struct {
	begin func(uint64)
}

// Reuse the ICoreWebView2NavigationStartingEventHandler ABI already
// registered by the isolated link viewer.
func (s *publicCollabNavigationSink) Invoke(_ *edge.ICoreWebView2, args unsafe.Pointer) uintptr {
	// ICoreWebView2NavigationStartingEventArgs::get_NavigationId (slot 9).
	if args == nil {
		return 0x80004003
	}
	vtable := *(**[10]edge.ComProc)(args)
	var id uint64
	hr, _, _ := vtable[9].Call(uintptr(args), uintptr(unsafe.Pointer(&id)))
	if hr == 0 {
		s.begin(id)
	}
	return 0
}

func watchPublicCollabNavigation(chromium *edge.Chromium, begin func(uint64)) (func(), error) {
	view, err := chromium.GetController().GetCoreWebView2()
	if err != nil || view == nil {
		return nil, fmt.Errorf("Collab chat WebView unavailable")
	}
	// ICoreWebView2::add_NavigationStarting / remove_NavigationStarting.
	vtable := *(**[9]edge.ComProc)(unsafe.Pointer(view))
	ptr := uintptr(unsafe.Pointer(view))
	sink := combridge.New[linkNavigationStartHandler](&publicCollabNavigationSink{begin})
	var token uint64
	hr, _, _ := vtable[7].Call(ptr, sink.Ref(), uintptr(unsafe.Pointer(&token)))
	if hr != 0 {
		sink.Close()
		view.Release()
		return nil, fmt.Errorf("Collab chat NavigationStarting error 0x%X", uint32(hr))
	}
	return func() {
		vtable[8].Call(ptr, uintptr(token))
		sink.Close()
		view.Release()
	}, nil
}

func publicCollabNavigationComplete(args *edge.ICoreWebView2NavigationCompletedEventArgs, expected uint64) bool {
	if args == nil {
		return false
	}
	// The wrapper exposes neither getter; base ABI slots 3 and 5.
	vtable := *(**[6]edge.ComProc)(unsafe.Pointer(args))
	ptr := uintptr(unsafe.Pointer(args))
	var id uint64
	var success int32
	idErr, _, _ := vtable[5].Call(ptr, uintptr(unsafe.Pointer(&id)))
	successErr, _, _ := vtable[3].Call(ptr, uintptr(unsafe.Pointer(&success)))
	return idErr == 0 && successErr == 0 && id == expected && success != 0
}
