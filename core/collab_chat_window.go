package core

import "path/filepath"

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
		ProfileDir:   filepath.Join(appDataDir(), "collab_renderer_window_profile"),
	})
}
