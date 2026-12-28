package core

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

type viewerChoice struct {
	source   *viewerUpstream
	windows  int
	admitted chan struct{}
}

// Each request is an authenticated native window's interest in one specific
// receiver. The normal stream may arrive before/after it; neither dials twice.
func (h *CollabViewerHub) chooseViewer(ctx context.Context, key viewerHubKey) (*viewerTap, <-chan struct{}, func(), bool) {
	var s *viewerUpstream
	for {
		h.mu.Lock()
		if key.CollabViewerScope != h.scope || !h.allowed[key.channel] || ctx.Err() != nil {
			h.mu.Unlock()
			return nil, nil, nil, false
		}
		s = h.rooms[key]
		if s == nil {
			s = h.startUpstream(key)
		} else if s.ctx.Err() != nil && s.terminal == "" {
			h.mu.Unlock()
			select {
			case <-s.done:
				continue
			case <-ctx.Done():
				return nil, nil, nil, false
			}
		}
		break
	}
	// Pin the receiver before it can run or discard a definitive result.
	tap := &viewerTap{key: key, source: s, detached: make(chan struct{}), chosen: true}
	s.taps[tap] = true
	s.choiceHolds++
	if s.attempted {
		// A normal slot is already working on it (or has completed).
		h.mu.Unlock()
		return tap, nil, func() { h.mu.Lock(); defer h.mu.Unlock(); h.detach(s, tap) }, true
	}
	choice := h.choices[s]
	if choice == nil {
		choice = &viewerChoice{source: s, admitted: make(chan struct{})}
		if h.choices == nil {
			h.choices = make(map[*viewerUpstream]*viewerChoice)
		}
		h.choices[s] = choice
		h.choiceQueue = append(h.choiceQueue, choice)
	}
	choice.windows++
	h.wakeChoiceHead()
	h.mu.Unlock()
	return tap, choice.admitted, func() {
		h.mu.Lock()
		if h.choices[s] == choice && s.taps[tap] {
			choice.windows--
			if choice.windows == 0 {
				h.finishChoice(s)
			}
		}
		h.detach(s, tap)
		h.mu.Unlock()
	}, true
}

// Caller holds h.mu. Suspended normal waiters keep their own existing queue
// order; only the head of the separate click queue gets a wake signal.
func (h *CollabViewerHub) wakeChoiceHead() {
	if len(h.choiceQueue) != 0 && !h.fastBusy {
		select {
		case h.choiceQueue[0].source.choiceWake <- struct{}{}:
		default:
		}
	}
}

func (h *CollabViewerHub) finishChoice(s *viewerUpstream) {
	choice := h.choices[s]
	if choice == nil {
		return
	}
	delete(h.choices, s)
	if i := slices.Index(h.choiceQueue, choice); i >= 0 {
		h.choiceQueue = slices.Delete(h.choiceQueue, i, i+1)
	}
	close(choice.admitted)
	h.wakeChoiceHead()
}

func (h *CollabViewerHub) fastChoiceSlot(s *viewerUpstream) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fastBusy || len(h.choiceQueue) == 0 || h.choiceQueue[0].source != s || s.ctx.Err() != nil {
		return nil
	}
	h.fastBusy = true
	return sync.OnceFunc(func() {
		h.mu.Lock()
		h.fastBusy = false
		h.wakeChoiceHead()
		h.mu.Unlock()
	})
}

func (h *CollabViewerHub) confirmViewerAdmission(s *viewerUpstream, fast bool) bool {
	if s == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.ctx.Err() != nil || (fast && (len(h.choiceQueue) == 0 || h.choiceQueue[0].source != s)) {
		return false
	}
	s.attempted = true
	h.finishChoice(s)
	return true
}

type viewerChoiceMessage struct {
	Channel string `json:"channel"`
	Choice  uint64 `json:"choice"`
	Release bool   `json:"release,omitempty"`
}

// The native child sends ordered picks over one duplex connection. One local
// control connection owns all this window's choices and cleans them up on exit.
func (h *CollabViewerHub) ServeSelection(w http.ResponseWriter, r *http.Request, scope CollabViewerScope) {
	h.mu.Lock()
	valid := h.scope == scope && h.view.Enabled
	h.mu.Unlock()
	if !valid {
		http.Error(w, "selection changed", http.StatusConflict)
		return
	}
	rc := http.NewResponseController(w)
	if err := rc.EnableFullDuplex(); err != nil {
		http.Error(w, "native selection unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	if rc.SetReadDeadline(time.Time{}) != nil || rc.SetWriteDeadline(time.Time{}) != nil || rc.Flush() != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer r.Body.Close()
	ready := make(chan viewerChoiceMessage, collabMaxChannels)
	go h.readViewerSelections(ctx, scope, r.Body, ready, cancel)
	enc := json.NewEncoder(w)
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-ready:
			if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil || enc.Encode(msg) != nil || rc.Flush() != nil || rc.SetWriteDeadline(time.Time{}) != nil {
				return
			}
		}
	}
}

func (h *CollabViewerHub) readViewerSelections(ctx context.Context, scope CollabViewerScope, body io.Reader, ready chan<- viewerChoiceMessage, cancel func()) {
	defer cancel()
	type heldChoice struct {
		id    uint64
		leave func()
	}
	held := map[string]heldChoice{}
	defer func() {
		for _, hold := range held {
			hold.leave()
		}
	}()
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 256), 512)
	for scanner.Scan() {
		var msg viewerChoiceMessage
		if ctx.Err() != nil || json.Unmarshal(scanner.Bytes(), &msg) != nil || !collabChannelID.MatchString(msg.Channel) || msg.Choice == 0 {
			return
		}
		if old, exists := held[msg.Channel]; exists {
			if msg.Release && old.id == msg.Choice {
				old.leave()
				delete(held, msg.Channel)
			}
			continue
		}
		if msg.Release || len(held) >= collabMaxChannels {
			continue
		}
		tap, admitted, leave, ok := h.chooseViewer(ctx, viewerHubKey{scope, msg.Channel})
		if !ok {
			continue
		}
		held[msg.Channel] = heldChoice{id: msg.Choice, leave: leave}
		go func() {
			if admitted != nil {
				select {
				case <-admitted:
				case <-tap.detached:
					return
				case <-ctx.Done():
					return
				}
			}
			h.mu.Lock()
			active := tap.source.attempted && tap.source.taps[tap] && h.scope == scope && h.allowed[msg.Channel]
			h.mu.Unlock()
			if active {
				select {
				case ready <- msg:
				case <-ctx.Done():
				}
			}
		}()
	}
}
