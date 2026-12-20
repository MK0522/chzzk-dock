package core

import (
	"context"
	"errors"
	"hash/maphash"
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

const viewerTerminalRestricted = "restricted"
const viewerTerminalUnavailable = "unavailable"

// Spread offline rechecks across channels; the same shared startup bound
// still covers each recheck. No requests continue without a subscriber.
func viewerOfflineDelay(channel string, repeat bool) time.Duration {
	const spread = 15 * time.Second
	delay := 30 * time.Second
	if repeat {
		delay = 2 * time.Minute
	}
	return delay + time.Duration(maphash.String(viewerAuthorSeed, channel)%uint64(spread))
}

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
func (h *CollabViewerHub) startSlot(ctx context.Context, channel string, onCooldown func()) (func(), bool) {
	return h.startViewerSlot(ctx, channel, nil, onCooldown)
}

func (h *CollabViewerHub) startViewerSlot(ctx context.Context, channel string, source *viewerUpstream, onCooldown func()) (func(), bool) {
	var choiceWake <-chan struct{}
	if source != nil {
		choiceWake = source.choiceWake
	}
	const spread = 5 * time.Second
	stagger := int64(maphash.String(viewerAuthorSeed, channel) % uint64(spread))
	for {
		d := time.Until(time.Unix(0, h.rateLimitedUntil.Load()+stagger))
		if d > 0 {
			onCooldown()
			if !waitViewer(ctx, d) {
				return nil, false
			}
		}
		var release func()
		fast := false
		select {
		case h.slots <- struct{}{}:
			release = sync.OnceFunc(func() { <-h.slots })
		default:
			if source != nil {
				release = h.fastChoiceSlot(source)
				fast = release != nil
			}
			if release == nil {
				select {
				case h.slots <- struct{}{}:
					release = sync.OnceFunc(func() { <-h.slots })
				case <-choiceWake:
					continue
				case <-ctx.Done():
					return nil, false
				}
			}
		}
		if ctx.Err() != nil {
			release()
			return nil, false
		}
		if time.Now().UnixNano() < h.rateLimitedUntil.Load()+stagger {
			release()
			continue
		}
		if !h.confirmViewerAdmission(source, fast) {
			release()
			continue
		}
		return release, true
	}
}

// Caller holds h.mu.
func (s *viewerUpstream) wakeTaps() {
	for tap := range s.taps {
		select {
		case tap.wake <- struct{}{}:
		default:
		}
	}
}

// Stop queueing new upstream attempts across channels for at least 30s after
// a rate limit. Already active streams are unaffected.
func (h *CollabViewerHub) deferRateLimitedRequests() {
	until := time.Now().Add(30 * time.Second).UnixNano()
	for old := h.rateLimitedUntil.Load(); old < until; old = h.rateLimitedUntil.Load() {
		if h.rateLimitedUntil.CompareAndSwap(old, until) {
			return
		}
	}
}

func (h *CollabViewerHub) receive(key viewerHubKey, s *viewerUpstream) string {
	attempt := 0
	markRetrying := func() {
		h.mu.Lock()
		if !s.retrying {
			s.offline, s.retrying = false, true
			s.wakeTaps()
		}
		h.mu.Unlock()
	}
	for {
		release, ok := h.startViewerSlot(s.ctx, key.channel, s, markRetrying)
		if !ok {
			return ""
		}
		h.mu.Lock()
		overlap := viewerOverlap(s.recent)
		h.mu.Unlock()
		started := time.Now()
		emit := func(update viewerStreamUpdate) {
			if !update.historyOnly {
				release()
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if s.ctx.Err() != nil {
				return
			}
			if update.history != "" {
				s.history = update.history
			}
			if !update.historyOnly {
				rows := filterViewerOverlap(update.rows, overlap)
				s.ready = true
				s.offline, s.retrying = false, false
				s.remember(rows)
			}
			s.wakeTaps()
		}
		var err error
		if h.stream != nil {
			err = h.stream(s.ctx, key.channel, func(rows []publicCollabRow) { emit(viewerStreamUpdate{rows: rows}) })
		} else {
			err = h.streamWithHistory(s.ctx, key.channel, emit)
		}
		rateLimited := errors.Is(err, errViewerChatRateLimited)
		if rateLimited {
			h.deferRateLimitedRequests()
		}
		release()
		if s.ctx.Err() != nil {
			return ""
		}
		if errors.Is(err, errViewerChatOffline) {
			h.mu.Lock()
			alreadyOffline := s.offline
			if !alreadyOffline {
				s.offline, s.retrying = true, false
				s.wakeTaps()
			}
			h.mu.Unlock()
			attempt = 0
			if !waitViewer(s.ctx, h.offlineDelay(key.channel, alreadyOffline)) {
				return ""
			}
			continue
		}
		if errors.Is(err, errViewerChatUnavailable) {
			return viewerTerminalRestricted
		}
		if !errors.Is(err, errViewerChatTransient) {
			return viewerTerminalUnavailable
		}
		if time.Since(started) >= time.Minute {
			attempt = 0
		}
		markRetrying()
		delay := viewerOfflineDelay(key.channel, false)
		if attempt < len(h.backoff) && !rateLimited {
			delay = h.backoff[attempt]
			attempt++
		}
		if !waitViewer(s.ctx, delay) {
			return ""
		}
	}
}
