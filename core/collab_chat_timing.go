package core

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

var collabTimingLog struct {
	sync.Once
	lines chan string
	run   uint64
	seq   atomic.Uint64
}

// CollabTimingEnabled is opt-in for a local diagnostic launch only.
func CollabTimingEnabled() bool {
	return os.Getenv("CHZZK_DOCK_COLLAB_TIMING") == "1"
}

// NextCollabTimingID gives a process-local correlation number unrelated to the data.
func NextCollabTimingID() uint64 {
	return collabTimingLog.seq.Add(1)
}

// LogCollabTiming logs fixed caller-supplied stage labels and durations only.
// Never pass channel IDs, addresses, request data, or error strings as labels.
func LogCollabTiming(scope string, id uint64, stage, phase, result string, elapsed, stageElapsed time.Duration) {
	if !CollabTimingEnabled() {
		return
	}
	stamp := time.Now().UnixMilli()
	collabTimingLog.Do(func() {
		collabTimingLog.run = rand.Uint64()
		collabTimingLog.lines = make(chan string, 4096)
		go writeCollabTiming(collabTimingLog.lines)
	})
	line := fmt.Sprintf("[CollabTiming] wall_ms=%d run=%016x scope=%s id=%d stage=%s phase=%s result=%s elapsed_ms=%d stage_ms=%d\n",
		stamp, collabTimingLog.run, scope, id, stage, phase, result, elapsed.Milliseconds(), stageElapsed.Milliseconds())
	select {
	case collabTimingLog.lines <- line:
	default: // diagnostics must never stall chat
	}
}

func CollabDataDir() (string, error) {
	if IsPortable() {
		return appDataDir(), nil
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "ChzzkObsDock"), nil
}

func writeCollabTiming(lines <-chan string) {
	dir, err := CollabDataDir()
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, "collab-timing.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	for line := range lines {
		_, _ = file.WriteString(line)
	}
}

type viewerChatTiming struct {
	started, stageStarted time.Time
	id                    uint64
	stage                 string
	firstRows, done       bool
	record                func(string, uint64, string, string, string, time.Duration, time.Duration)
}

func newViewerChatTiming() *viewerChatTiming {
	if !CollabTimingEnabled() {
		return nil
	}
	return &viewerChatTiming{started: time.Now(), id: NextCollabTimingID(), record: LogCollabTiming}
}

func (t *viewerChatTiming) begin(stage string) {
	if t != nil {
		now := time.Now()
		t.stage, t.stageStarted = stage, now
		t.record("viewer", t.id, stage, "start", "-", now.Sub(t.started), 0)
	}
}

func (t *viewerChatTiming) end(result string) {
	if t != nil && t.stage != "" {
		now := time.Now()
		t.record("viewer", t.id, t.stage, "end", result, now.Sub(t.started), now.Sub(t.stageStarted))
		t.stage = ""
	}
}

func (t *viewerChatTiming) noteRows(history bool) {
	if t != nil && !t.firstRows {
		t.firstRows = true
		source := "live"
		if history {
			source = "history"
		}
		t.record("viewer", t.id, "first_rows", "point", source, time.Since(t.started), 0)
	}
}

func (t *viewerChatTiming) finish(err error) {
	if t == nil || t.done {
		return
	}
	result := viewerChatTimingOutcome(err)
	t.end(result)
	t.record("viewer", t.id, "startup", "end", result, time.Since(t.started), 0)
	t.done = true
}

func viewerChatTimingOutcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, errViewerChatOffline):
		return "offline"
	case errors.Is(err, errViewerChatTransient):
		return "transient"
	case errors.Is(err, errViewerChatUnavailable):
		return "unavailable"
	default:
		return "failed"
	}
}
