package core

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"time"
)

const (
	CollabRosterNoticePath   = "/collab-chat/roster-notices"
	CollabRosterNoticeHeader = "X-Dock-Collab-Roster-Notice"
	publicCollabRosterMsg    = 0x8000 + 116
)

// One native local stream per displayed collab window, independent of its
// number of channels. The display's CSP and browser code are unchanged.
func watchCollabRoster(ctx context.Context, notice func(uint64)) {
	port, err := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
	if err != nil || !ValidDockPort(port) || viewerChildToken == "" {
		return
	}
	addr := "http://127.0.0.1:" + strconv.Itoa(port) + CollabRosterNoticePath
	var last uint64
	for delay := 250 * time.Millisecond; ctx.Err() == nil; delay = min(4*time.Second, delay*2) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
		if err != nil {
			return
		}
		req.Header.Set("X-Requested-With", "ChzzkDock")
		req.Header.Set(CollabViewerTokenHeader, viewerChildToken)
		if res, err := viewerWindowHTTP.Do(req); err == nil {
			if res.StatusCode == http.StatusOK {
				dec := json.NewDecoder(res.Body)
				for {
					var revision uint64
					if dec.Decode(&revision) != nil {
						break
					}
					if revision > last {
						last = revision
						notice(revision)
					}
				}
			}
			_ = res.Body.Close()
			if res.StatusCode == http.StatusForbidden {
				return
			}
		}
		if !waitViewer(ctx, delay) {
			return
		}
	}
}
