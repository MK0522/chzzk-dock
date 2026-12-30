package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

const CollabViewerTokenEnv = "CHZZK_DOCK_COLLAB_VIEWER_CAP"
const CollabViewerTokenHeader = "X-Dock-Viewer-Cap"
const CollabViewerOpenEnv = "CHZZK_DOCK_COLLAB_VIEWER_OPEN"
const CollabViewerOpenHeader = "X-Dock-Viewer-Open"
const CollabViewerStreamPath = "/collab-chat/viewer-stream"
const CollabViewerSelectionPath = "/collab-chat/viewer-selection"

var viewerChildToken = func() string {
	capability := os.Getenv(CollabViewerTokenEnv)
	// Child WebView/runtime processes do not need this parent-to-tool capability.
	if capability != "" {
		_ = os.Unsetenv(CollabViewerTokenEnv)
	}
	return capability
}()
var viewerChildOpening = func() string {
	opening := os.Getenv(CollabViewerOpenEnv)
	if opening != "" {
		_ = os.Unsetenv(CollabViewerOpenEnv)
	}
	return opening
}()
var viewerWindowHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var errViewerSubscriptionExpired = errors.New("viewer subscription expired")

var errViewerTerminalUnavailable = errors.New("viewer direct stream unavailable")

type viewerLocalResume struct {
	cursor  viewerCursor
	recent  []publicCollabRow
	overlap map[viewerReplayKey]int
}

func (c *viewerLocalResume) apply(frame viewerWirePacket, emit func([]publicCollabRow)) {
	if c.cursor.Run != 0 && frame.Run != c.cursor.Run {
		c.overlap = viewerOverlap(c.recent)
	}
	for i := range frame.Rows {
		if i < len(frame.Authors) {
			frame.Rows[i].viewerAuthor = frame.Authors[i]
		}
	}
	rows := filterViewerOverlap(frame.Rows, c.overlap)
	// Save only the history window that a fresh source can replay.
	if len(rows) >= viewerRecentCount {
		c.recent = append(c.recent[:0], rows[len(rows)-viewerRecentCount:]...)
	} else {
		if skip := len(c.recent) + len(rows) - viewerRecentCount; skip > 0 {
			c.recent = c.recent[:copy(c.recent, c.recent[skip:])]
		}
		c.recent = append(c.recent, rows...)
	}
	c.cursor = frame.viewerCursor
	emit(rows)
}
func streamParentViewer(ctx context.Context, scope CollabViewerScope, channel string, emit func([]publicCollabRow, bool, bool, viewerHistoryState)) error {
	port, err := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
	if err != nil || !ValidDockPort(port) || viewerChildToken == "" {
		return errViewerSubscriptionExpired
	}
	addr := "http://127.0.0.1:" + strconv.Itoa(port) + CollabViewerStreamPath
	c := viewerLocalResume{}
	disconnected := false
	for delay := 250 * time.Millisecond; ; delay = min(4*time.Second, delay*2) {
		err := readViewerPackets(ctx, addr, scope, channel, &c, func(rows []publicCollabRow, offline, retrying bool, history viewerHistoryState) {
			disconnected = false
			emit(rows, offline, retrying, history)
		})
		if err == errViewerSubscriptionExpired || err == errViewerChatUnavailable || err == errViewerTerminalUnavailable {
			return err
		}
		// A broken loopback connection is not a moderation decision or an upstream end.
		// Rejoin the same cursor without clearing the current window.
		if !disconnected && ctx.Err() == nil {
			disconnected = true
			emit(nil, false, true, "")
		}
		if !waitViewer(ctx, delay) {
			return ctx.Err()
		}
	}
}
func readViewerPackets(ctx context.Context, addr string, scope CollabViewerScope, channel string, c *viewerLocalResume, emit func([]publicCollabRow, bool, bool, viewerHistoryState)) error {
	q := url.Values{"owner": {scope.Owner}, "generation": {strconv.FormatUint(scope.Generation, 10)}, "channel": {channel}, "run": {strconv.FormatUint(c.cursor.Run, 10)}, "seq": {strconv.FormatUint(c.cursor.Seq, 10)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Requested-With", "ChzzkDock")
	req.Header.Set(CollabViewerTokenHeader, viewerChildToken)
	if viewerChildOpening != "" {
		req.Header.Set(CollabViewerOpenHeader, viewerChildOpening)
	}
	resp, err := viewerWindowHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusForbidden {
		return errViewerSubscriptionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New("viewer IPC unavailable")
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var frame viewerWirePacket
		if err := dec.Decode(&frame); err != nil {
			return err
		}
		if frame.Detached {
			return errViewerSubscriptionExpired
		}
		switch frame.Terminal {
		case viewerTerminalRestricted:
			return errViewerChatUnavailable
		case viewerTerminalUnavailable:
			return errViewerTerminalUnavailable
		}
		c.apply(frame, func(rows []publicCollabRow) { emit(rows, frame.Offline, frame.Retrying, frame.History) })
	}
}
