package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const remoteLogLimit = 256 << 10

var remoteLog struct {
	sync.Mutex
	seq    atomic.Uint64
	failed bool
}

// Only registered operations, never request paths, parameters, bodies or error strings.
var remoteOperations = map[string]string{
	"GET /remote-webview":                   "official-window",
	"GET /custom-remote-webview":            "dock-window",
	"GET /chzzkdock/remote/state":           "state",
	"GET /chzzkdock/remote/feeds":           "feeds",
	"PUT /chzzkdock/remote/pause":           "pause-toggle",
	"PATCH /chzzkdock/remote/volume":        "volume",
	"POST /chzzkdock/remote/command":        "command",
	"GET /chzzkdock/ad-timeline":            "ad-timeline",
	"POST /chzzkdock/remote/ad/postpone":    "ad-postpone",
	"PUT /chzzkdock/remote/mission/approve": "mission-approve",
	"PUT /chzzkdock/remote/mission/reject":  "mission-reject",
	"PUT /chzzkdock/remote/mission/succeed": "mission-succeed",
	"PUT /chzzkdock/remote/mission/fail":    "mission-fail",
}

type remoteResponse struct {
	http.ResponseWriter
	action      string
	status      int
	writeFailed bool
}

func (w *remoteResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *remoteResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *remoteResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		w.writeFailed = true
	}
	return n, err
}

func SetRemoteAction(w http.ResponseWriter, action string) {
	if result, ok := w.(*remoteResponse); ok {
		switch action {
		case "SKIP", "PLAY", "STOP", "IGNORE", "DONATION_TTS_REPLAY", "SUBSCRIPTION_TTS_REPLAY",
			"TTS", "CHAT", "VIDEO", "VIDEO_ALERT", "MISSION":
			result.action = "." + action
		}
	}
}

func WithRemoteDiagnostics(pattern string, next http.HandlerFunc) http.HandlerFunc {
	op, ok := remoteOperations[pattern]
	if !ok {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		result := &remoteResponse{ResponseWriter: w}
		seq := remoteLog.seq.Add(1)
		start := time.Now()
		if r.Method != http.MethodGet {
			logRemote(fmt.Sprintf("#%d %s RECEIVED", seq, op))
		}
		defer func() {
			// An HTTP reply is not proof of playback, settlement or other visible effects.
			stage := "RESPONSE"
			switch {
			case result.writeFailed:
				stage = "WRITE_FAILED"
			case r.Context().Err() != nil:
				stage = "CANCELED"
			case result.status == 0:
				stage = "NO_RESPONSE"
			case result.status == http.StatusPartialContent:
				stage = "PARTIAL"
			case result.status >= 400:
				stage = "HTTP_ERROR"
			}
			logRemote(fmt.Sprintf("#%d %s%s %s http=%d ms=%d", seq, op, result.action, stage, result.status, time.Since(start).Milliseconds()))
		}()
		next(result, r)
	}
}

func RemoteFeedEvent(stage string, status int, retry time.Duration) {
	switch stage {
	case "INFO_FAILED", "SESSION_FAILED", "CONNECT_FAILED", "CONNECTED", "DISCONNECTED":
		logRemote(fmt.Sprintf("feed %s http=%d retry_ms=%d", stage, status, retry.Milliseconds()))
	}
}

func HandleRemoteDiagnostic(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
	var code string
	if err == nil && json.Unmarshal(raw, &code) == nil {
		switch code {
		case "FEED_FAILED", "STATE_FAILED", "STALE_ACTION", "CONTROL_BLOCKED", "ACTION_FAILED",
			"SKIP_DISABLED", "VOLUME_DISABLED", "MISSION_DISABLED", "SSE_LOST", "LIVE_RENDER_FAILED":
			if logRemote("ui " + code) {
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
	}
	w.WriteHeader(http.StatusBadRequest)
}

func logRemote(event string) bool {
	appLogger.mu.RLock()
	dir, active := appLogger.logDir, appLogger.activeFile != nil
	appLogger.mu.RUnlock()
	if !active || dir == "" {
		return false
	}
	line := fmt.Sprintf("[%s] %s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), currentAppVersion, event)
	remoteLog.Lock()
	defer remoteLog.Unlock()
	err := appendRemoteLog(filepath.Join(dir, "remote"), line)
	if err != nil && !remoteLog.failed {
		LogWarn("[Remote] 리모컨 진단 로그를 저장하지 못했습니다.")
	}
	remoteLog.failed = err != nil
	return err == nil
}

func appendRemoteLog(dir, line string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "remote.log")
	info, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && info.Size()+int64(len(line)) > remoteLogLimit {
		if err := os.Rename(path, filepath.Join(dir, "remote-previous.log")); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
