package core

import "time"

const viewerWarmOpeningLifetime = 4 * time.Second

type viewerWarmOpening struct {
	scope CollabViewerScope
	taps  map[string]*viewerTap
	timer *time.Timer
}

// WarmOpening is called only by the parent for an explicitly opened window.
// Pin the same streams normal subscribers would get. The first real subscriber
// for this opening transfers the pin; a failed launch or deadline drops it.
func (h *CollabViewerHub) WarmOpening(scope CollabViewerScope, manual []CollabChannel) (uint64, func()) {
	return h.warmOpening(scope, manual, viewerWarmOpeningLifetime)
}

func (h *CollabViewerHub) warmOpening(scope CollabViewerScope, manual []CollabChannel, lifetime time.Duration) (uint64, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if scope != h.scope || !h.view.Enabled || !h.allowed[scope.Owner] || lifetime <= 0 {
		return 0, nil
	}
	opening := &viewerWarmOpening{scope: scope, taps: make(map[string]*viewerTap)}
	pin := func(channel string) {
		if !h.allowed[channel] || opening.taps[channel] != nil {
			return
		}
		key := viewerHubKey{scope, channel}
		s := h.rooms[key]
		if s == nil {
			s = h.startUpstream(key)
		} else if s.ctx.Err() != nil {
			// Normal subscribers already know how to wait for a retiring stream.
			return
		}
		t := &viewerTap{key: key, source: s, detached: make(chan struct{})}
		opening.taps[channel], s.taps[t] = t, true
	}
	pin(scope.Owner)
	for _, channel := range manual {
		if len(opening.taps) >= collabViewerConnectLimit {
			break
		}
		pin(channel.ID)
	}
	if len(opening.taps) == 0 {
		return 0, nil
	}
	h.serial++
	id := h.serial
	if h.warm == nil {
		h.warm = make(map[uint64]*viewerWarmOpening)
	}
	h.warm[id] = opening
	cancel := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if current := h.warm[id]; current != nil {
			for channel := range current.taps {
				h.dropWarmTap(id, current, channel)
			}
		}
	}
	opening.timer = time.AfterFunc(lifetime, cancel)
	return id, cancel
}

// Caller holds h.mu. An opening can be consumed a channel at a time.
func (h *CollabViewerHub) dropWarmTap(id uint64, opening *viewerWarmOpening, channel string) {
	if t := opening.taps[channel]; t != nil {
		h.detach(t.source, t)
		delete(opening.taps, channel)
	}
	if len(opening.taps) == 0 {
		opening.timer.Stop()
		delete(h.warm, id)
	}
}
