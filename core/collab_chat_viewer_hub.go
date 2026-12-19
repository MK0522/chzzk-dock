package core

import (
	"cmp"
	"context"
	"encoding/json"
	"hash/maphash"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The parent owns the anonymous transport. All window-specific ordering,
// visibility, expiry and IDs remain private to the individual tool process.
type CollabViewerScope struct {
	Owner      string
	Generation uint64
}
type viewerHubKey struct {
	CollabViewerScope
	channel string
}

const viewerRecentCount = 50

// An ephemeral comparison tag for native IPC; do not transmit raw author IDs.
var viewerAuthorSeed = maphash.MakeSeed()

type viewerTap struct {
	key      viewerHubKey
	wake     chan struct{}
	detached chan struct{}
	source   *viewerUpstream
	cursor   uint64
	initial  []publicCollabRow
	started  bool
}
type viewerUpstream struct {
	id       uint64
	terminal string
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	ready    bool
	seq      uint64
	recent   []publicCollabRow // cyclic, capped at the per-channel retention limit
	taps     map[*viewerTap]bool
}

func (s *viewerUpstream) remember(rows []publicCollabRow) {
	for _, row := range rows {
		if len(s.recent) < collabPerChannel {
			s.recent = append(s.recent, row)
		} else {
			s.recent[s.seq%collabPerChannel] = row
		}
		s.seq++
	}
}
func (s *viewerUpstream) snapshot() []publicCollabRow {
	// Use original times when available, not the arrival order of a replay.
	// Untimed historical/live rows stay on their respective side in receipt order.
	rows := make([]publicCollabRow, 0, len(s.recent))
	for n := s.seq - uint64(len(s.recent)); n < s.seq; n++ {
		rows = append(rows, s.recent[n%collabPerChannel])
	}
	rank := func(r publicCollabRow) int {
		if r.SentAt > 0 {
			return 1
		}
		if r.History {
			return 0
		}
		return 2
	}
	slices.SortStableFunc(rows, func(a, b publicCollabRow) int {
		if order := cmp.Compare(rank(a), rank(b)); order != 0 {
			return order
		}
		return cmp.Compare(a.SentAt, b.SentAt)
	})
	rows = rows[max(0, len(rows)-viewerRecentCount):]
	for i := range rows {
		rows[i].History = true
	}
	return rows
}

type CollabViewerHub struct {
	mu      sync.Mutex
	scope   CollabViewerScope
	view    PublicCollabView // channels are immutable snapshots from the parent
	allowed map[string]bool
	rooms   map[viewerHubKey]*viewerUpstream
	slots   chan struct{}
	next    time.Time
	spacing time.Duration
	serial  uint64
	backoff []time.Duration
	stream  func(context.Context, string, func([]publicCollabRow)) error
}

func NewCollabViewerHub() *CollabViewerHub {
	return &CollabViewerHub{rooms: make(map[viewerHubKey]*viewerUpstream), slots: make(chan struct{}, 3), spacing: 500 * time.Millisecond, backoff: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}, stream: newPublicViewerChat().stream}
}

// SetRoster is called only from trusted parent state. Ignore older refreshes.
func (h *CollabViewerHub) SetRoster(scope CollabViewerScope, view PublicCollabView) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if scope.Generation < h.scope.Generation {
		return
	}
	if h.scope == scope && h.view.Enabled == view.Enabled && len(view.Channels) == len(h.view.Channels) && (len(view.Channels) == 0 || &view.Channels[0] == &h.view.Channels[0]) {
		return
	}
	h.view = view
	allowed := make(map[string]bool, len(view.Channels))
	if view.Enabled && ValidCollabChannelID(scope.Owner) {
		for _, c := range view.Channels {
			if ValidCollabChannelID(c.ID) {
				allowed[c.ID] = true
			}
		}
	}
	h.scope, h.allowed = scope, allowed
	for key, s := range h.rooms {
		if key.CollabViewerScope != scope || !allowed[key.channel] {
			for t := range s.taps {
				h.detach(s, t)
			}
			s.cancel()
		}
	}
}
func (h *CollabViewerHub) detach(s *viewerUpstream, t *viewerTap) {
	if s.taps[t] {
		delete(s.taps, t)
		close(t.detached)
	}
	if len(s.taps) == 0 {
		s.cancel()
	}
}
func (h *CollabViewerHub) subscribe(ctx context.Context, key viewerHubKey) (*viewerTap, func(), bool) {
	return h.resume(ctx, key, viewerCursor{})
}
func (h *CollabViewerHub) resume(ctx context.Context, key viewerHubKey, cursor viewerCursor) (*viewerTap, func(), bool) {
	for {
		h.mu.Lock()
		if key.CollabViewerScope != h.scope || !h.allowed[key.channel] || ctx.Err() != nil {
			h.mu.Unlock()
			return nil, nil, false
		}
		s := h.rooms[key]
		if s != nil && s.ctx.Err() != nil {
			done := s.done
			h.mu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return nil, nil, false
			}
		}
		if s == nil {
			c, cancel := context.WithCancel(context.Background())
			h.serial++
			s = &viewerUpstream{id: h.serial, ctx: c, cancel: cancel, done: make(chan struct{}), taps: make(map[*viewerTap]bool)}
			h.rooms[key] = s
			go h.run(key, s)
		}
		t := &viewerTap{key: key, source: s, cursor: s.seq, wake: make(chan struct{}, 1), detached: make(chan struct{})}
		if cursor.Run == s.id && cursor.Seq <= s.seq {
			t.cursor = cursor.Seq
			t.started = true
		} else if s.ready {
			t.initial = s.snapshot()
		}
		s.taps[t] = true
		h.mu.Unlock()
		return t, func() { h.mu.Lock(); defer h.mu.Unlock(); h.detach(s, t) }, true
	}
}
func (h *CollabViewerHub) run(key viewerHubKey, s *viewerUpstream) {
	terminal := h.receive(key, s)
	h.mu.Lock()
	defer h.mu.Unlock()
	s.terminal = terminal
	if terminal == viewerFallbackHard {
		s.recent = nil
		for t := range s.taps {
			t.initial = nil
		}
	}
	s.cancel()
	delete(h.rooms, key)
	close(s.done)
}

// One cursor per local window. A delayed reader never blocks another window or the socket.
// If it falls behind the entire retained ring, resume at the oldest retained row.
func (h *CollabViewerHub) nextPacket(ctx context.Context, t *viewerTap) (viewerWirePacket, bool) {
	s := t.source
	for {
		h.mu.Lock()
		if ctx.Err() != nil {
			h.mu.Unlock()
			return viewerWirePacket{}, false
		}
		if !s.taps[t] || h.scope != t.key.CollabViewerScope || !h.allowed[t.key.channel] {
			h.mu.Unlock()
			return viewerWirePacket{Detached: true}, true
		}
		if s.terminal == viewerFallbackHard {
			h.mu.Unlock()
			return viewerWirePacket{Terminal: viewerFallbackHard}, true
		}
		if t.initial != nil {
			rows := t.initial
			t.initial = nil
			t.started = true
			h.mu.Unlock()
			return viewerWirePacket{Rows: rows}, true
		}
		if t.cursor < s.seq {
			t.cursor = max(t.cursor, s.seq-uint64(len(s.recent)))
			size := min(s.seq-t.cursor, collabMaxBatch)
			rows := make([]publicCollabRow, 0, size)
			for i := uint64(0); i < size; i++ {
				rows = append(rows, s.recent[t.cursor%collabPerChannel])
				t.cursor++
			}
			t.started = true
			h.mu.Unlock()
			return viewerWirePacket{Rows: rows}, true
		}
		if !t.started && s.ready {
			t.started = true
			h.mu.Unlock()
			return viewerWirePacket{}, true
		}
		ended := s.ctx.Err() != nil
		terminal := s.terminal
		h.mu.Unlock()
		if ended {
			return viewerWirePacket{Terminal: terminal}, terminal != ""
		}
		select {
		case <-ctx.Done():
			return viewerWirePacket{}, false
		case <-t.detached:
		case <-s.done:
		case <-t.wake:
		}
	}
}

// An explicit control packet prevents revoked/stale subscriptions from turning
// into browser fallback. Only an explicit upstream terminal permits browser fallback.
type viewerCursor struct {
	Run uint64 `json:"run,omitempty"`
	Seq uint64 `json:"seq,omitempty"`
}
type viewerWirePacket struct {
	viewerCursor
	Terminal string            `json:"terminal,omitempty"`
	Authors  []string          `json:"authors,omitempty"` // optional source identities, internal loopback only
	Rows     []publicCollabRow `json:"rows,omitempty"`
	Detached bool              `json:"detached,omitempty"`
}

func (h *CollabViewerHub) ServeWindow(w http.ResponseWriter, r *http.Request, scope CollabViewerScope, channel string) {
	run, _ := strconv.ParseUint(r.URL.Query().Get("run"), 10, 64)
	seq, _ := strconv.ParseUint(r.URL.Query().Get("seq"), 10, 64)
	tap, leave, ok := h.resume(r.Context(), viewerHubKey{scope, channel}, viewerCursor{run, seq})
	if !ok {
		http.Error(w, "subscription changed", http.StatusConflict)
		return
	}
	defer leave()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(packet viewerWirePacket) bool {
		if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
			return false
		}
		if enc.Encode(packet) != nil || rc.Flush() != nil {
			return false
		}
		return rc.SetWriteDeadline(time.Time{}) == nil
	}
	// A quiet connection may outlive the server's normal HTTP write deadline.
	if rc.SetWriteDeadline(time.Time{}) != nil || rc.Flush() != nil {
		return
	}
	for {
		p, ok := h.nextPacket(r.Context(), tap)
		if !ok {
			return
		}
		p.viewerCursor = viewerCursor{tap.source.id, tap.cursor}
		for i, row := range p.Rows {
			if row.viewerAuthor != "" {
				if p.Authors == nil {
					p.Authors = make([]string, len(p.Rows))
				}
				p.Authors[i] = strconv.FormatUint(maphash.String(viewerAuthorSeed, row.viewerAuthor), 36)
			}
		}
		if !send(p) || p.Detached || p.Terminal != "" {
			return
		}
	}
}
