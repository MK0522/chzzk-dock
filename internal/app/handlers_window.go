package app

import (
	"chzzk-dock/internal/core"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func (s *Server) handleOpenBrowser(w http.ResponseWriter, r *http.Request) {
	rawURL := r.URL.Query().Get("url")
	if rawURL == "" || (!strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://")) {
		respondErr(w, http.StatusBadRequest, "잘못된 URL입니다.")
		return
	}
	s.openBrowserFn(rawURL)
	respondOK(w, map[string]any{"status": "ok"})
}

type toolWebviewChild struct {
	cancelWarm  func()
	warmOverlay bool
	themeClass  string
	pid         uint32
}

func (s *Server) postWindowTheme(mode string) {
	dark := mode == "dark"
	core.PostWindowTheme("ChzzkDockWindowClass", uint32(os.Getpid()), dark)
	s.toolWebviews.Lock()
	defer s.toolWebviews.Unlock()
	for _, child := range s.toolWebviews.inputs {
		core.PostWindowTheme(child.themeClass, child.pid, dark)
	}
}

func (s *Server) cancelCollabOverlayWarm() {
	s.toolWebviews.Lock()
	defer s.toolWebviews.Unlock()
	for _, child := range s.toolWebviews.inputs {
		if child.warmOverlay && child.cancelWarm != nil {
			child.cancelWarm()
		}
	}
}

func (s *Server) startToolWebview(mode, channelID string, extra ...string) error {
	return s.startToolWebviewWithCollabWarm(mode, channelID, "", extra...)
}

func (s *Server) startToolWebviewWithCollabWarm(mode, channelID, warmOwner string, extra ...string) error {
	s.toolWebviews.Lock()
	defer s.toolWebviews.Unlock()
	return s.startToolWebviewLocked(mode, channelID, 0, warmOwner, extra...)
}

func (s *Server) startToolWebviewLocked(mode, channelID string, retries int, warmOwner string, extra ...string) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{mode}
	if channelID != "" || len(extra) != 0 {
		args = append(args, channelID)
	}
	args = append(args, extra...)
	cmd := exec.Command(exePath, args...)
	cmd.Env = append(os.Environ(), "CHZZK_DOCK_TOOL_CHILD=1")
	collabOverlay := mode == "--chat-overlay" && len(extra) > 0 && extra[0] == "collab-chat"
	collabWindow := mode == "--collab-chat-window" || collabOverlay
	if collabWindow {
		capability, err := s.collabViewerNonce()
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, core.CollabViewerTokenEnv+"="+capability)
	}
	if port := s.Port(); port > 0 {
		cmd.Env = append(cmd.Env, fmt.Sprintf("CHZZK_DOCK_PORT=%d", port))
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	child := toolWebviewChild{warmOverlay: collabOverlay}
	if collabWindow && warmOwner != "" {
		var opening uint64
		opening, child.cancelWarm = s.warmCollabViewerOpen(warmOwner)
		if opening != 0 {
			cmd.Env = append(cmd.Env, core.CollabViewerOpenEnv+"="+strconv.FormatUint(opening, 10))
		}
	}
	if err := startWebview(cmd); err != nil {
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		_ = stdin.Close()
		return err
	}
	child.pid = uint32(cmd.Process.Pid)
	switch mode {
	case "--chat":
		child.themeClass = string(core.ChatWindow)
	case "--remote":
		child.themeClass = "ChzzkRemoteWindowClass"
	case "--custom-remote":
		child.themeClass = string(core.CustomRemoteWindow)
	case "--collab-chat-window":
		child.themeClass = string(core.CollabChatReaderWindow)
	}
	s.toolWebviews.inputs[stdin] = child
	go func() {
		startedAt := time.Now()
		waitErr := cmd.Wait()
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		s.toolWebviews.Lock()
		defer s.toolWebviews.Unlock()
		_, active := s.toolWebviews.inputs[stdin]
		delete(s.toolWebviews.inputs, stdin)
		exitCode := 0
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		if waitErr != nil && active && !(mode == "--chat-overlay" && exitCode == core.OverlayRestartCode) {
			core.LogWarn("[Subprocess] %s exited abnormally (code=%d): %v", mode, exitCode, waitErr)
		}
		// Allow unlimited restarts for live config/URL edits while still capping rapid crash loops.
		if active && mode == "--chat-overlay" && exitCode == core.OverlayRestartCode && (retries < 2 || time.Since(startedAt) > 3*time.Second) {
			nextRetries := retries + 1
			if time.Since(startedAt) > 3*time.Second {
				nextRetries = 0
			}
			if err := s.startToolWebviewLocked(mode, channelID, nextRetries, "", extra...); err != nil {
				core.LogError("[Chat Overlay] restart failed: %v", err)
			}
		}
	}()
	return nil
}

func (s *Server) handleRemoteWebview(w http.ResponseWriter, r *http.Request) {
	channelId := s.resolveChannelIdFromRequest(r)
	core.LogInfo("[Remote] /remote-webview 요청 수신")
	if core.BringRemoteWindowToFront() {
		respondOK(w, map[string]any{
			"status":  "started",
			"message": "이미 실행 중인 치지직 리모컨 창을 앞으로 가져왔습니다.",
		})
		return
	}
	if err := s.startToolWebview("--remote", channelId); err != nil {
		core.LogError("[Remote] /remote-webview start failed: %v", err)
		respondErr(w, http.StatusInternalServerError, "리모컨 창을 시작할 수 없습니다.")
		return
	}
	respondOK(w, map[string]any{"status": "started", "message": "치지직 리모컨 창이 열렸습니다."})
}

func toolWindowError(w http.ResponseWriter, failure string) {
	switch failure {
	case "login_required":
		respondErr(w, http.StatusConflict, "로그인 상태와 선택한 채널을 확인해 주세요.")
	case "busy":
		respondErr(w, http.StatusConflict, "다른 창을 여는 중이에요. 잠시 후 다시 눌러 주세요.")
	case "window_blocked":
		respondErr(w, http.StatusConflict, "열려 있는 안내창을 닫고 다시 눌러 주세요.")
	case "unconfirmed":
		respondErr(w, http.StatusConflict, "창이 앞으로 표시됐는지 확인하지 못했어요. 작업 표시줄을 확인해 주세요.")
	default:
		respondErr(w, http.StatusInternalServerError, "창을 실행하지 못했습니다.")
	}
}

func (s *Server) handleCustomRemoteWebview(w http.ResponseWriter, r *http.Request) {
	_, failure := s.runToolWindow(r.Context(), core.CustomRemoteWindow, false, func() string {
		if err := s.startToolWebview("--custom-remote", strconv.Itoa(s.Port())); err != nil {
			core.LogError("[Remote] /custom-remote-webview start failed: %v", err)
			return "unavailable"
		}
		return ""
	})
	if failure != "" {
		toolWindowError(w, failure)
		return
	}
	respondOK(w, map[string]any{"status": "started", "message": "커스텀 리모컨 창이 열렸습니다."})
}

func (s *Server) handleChatWebview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("status") == "1" {
		respondOK(w, map[string]any{"open": core.IsChatWindowOpen()})
		return
	}
	closed, failure := s.runToolWindow(r.Context(), core.ChatWindow, r.URL.Query().Get("toggle") == "1", func() string {
		channelID := s.resolveChannelIdFromRequest(r)
		if channelID == "" {
			return "login_required"
		}
		if err := s.startToolWebview("--chat", channelID); err != nil {
			core.LogError("[Chat] /chat-webview start failed: %v", err)
			return "unavailable"
		}
		return ""
	})
	if failure != "" {
		toolWindowError(w, failure)
		return
	}
	if closed {
		respondOK(w, map[string]any{"status": "closed", "open": false, "message": "실시간 채팅창을 닫았습니다."})
		return
	}
	respondOK(w, map[string]any{"status": "started", "open": true, "message": "치지직 채팅 창이 열렸습니다."})
}

func (s *Server) handleClipboardImage(w http.ResponseWriter, r *http.Request) {
	data, mime, err := core.GetClipboardImageBytes()
	if err != nil || len(data) == 0 {
		http.Error(w, "no image in clipboard", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
