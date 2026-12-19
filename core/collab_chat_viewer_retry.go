package core

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Only a sufficiently identified historical replay may consume an earlier
// occurrence. Repeated live messages, missing IDs and missing times survive.
func viewerOverlap(rows []publicCollabRow) map[viewerReplayKey]int {
	seen := make(map[viewerReplayKey]int)
	for _, r := range rows {
		if r.viewerAuthor != "" && r.SentAt > 0 {
			seen[viewerKey(r)]++
		}
	}
	return seen
}
func filterViewerOverlap(rows []publicCollabRow, seen map[viewerReplayKey]int) []publicCollabRow {
	if len(seen) == 0 {
		return rows
	}
	out := rows[:0]
	for _, r := range rows {
		k := viewerKey(r)
		if r.History && r.viewerAuthor != "" && r.SentAt > 0 && seen[k] > 0 {
			seen[k]--
			if seen[k] == 0 {
				delete(seen, k)
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

const viewerFallbackHard = "restricted"
const viewerFallbackSoft = "unavailable"

func waitViewer(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// All sockets, including reconnects, share the same bounded startup lane.
func (h *CollabViewerHub) startSlot(ctx context.Context) (func(), bool) {
	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	release := sync.OnceFunc(func() { <-h.slots })
	h.mu.Lock()
	start := time.Now()
	if h.next.After(start) {
		start = h.next
	}
	h.next = start.Add(h.spacing)
	h.mu.Unlock()
	if !waitViewer(ctx, time.Until(start)) {
		release()
		return nil, false
	}
	return release, true
}
func (h *CollabViewerHub) receive(key viewerHubKey, s *viewerUpstream) string {
	attempt := 0
	for {
		release, ok := h.startSlot(s.ctx)
		if !ok {
			return ""
		}
		h.mu.Lock()
		overlap := viewerOverlap(s.recent)
		h.mu.Unlock()
		started := time.Now()
		err := h.stream(s.ctx, key.channel, func(rows []publicCollabRow) {
			release()
			h.mu.Lock()
			defer h.mu.Unlock()
			if s.ctx.Err() != nil {
				return
			}
			rows = filterViewerOverlap(rows, overlap)
			s.ready = true
			s.remember(rows)
			for tap := range s.taps {
				select {
				case tap.wake <- struct{}{}:
				default:
				}
			}
		})
		release()
		if s.ctx.Err() != nil {
			return ""
		}
		if errors.Is(err, errViewerChatUnavailable) {
			return viewerFallbackHard
		}
		if !errors.Is(err, errViewerChatTransient) {
			return viewerFallbackSoft
		}
		if time.Since(started) >= time.Minute {
			attempt = 0
		}
		if attempt >= len(h.backoff) {
			return viewerFallbackSoft
		}
		delay := h.backoff[attempt]
		attempt++
		if !waitViewer(s.ctx, delay) {
			return ""
		}
	}
}
