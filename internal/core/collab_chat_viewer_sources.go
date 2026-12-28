package core

import (
	"context"
	"sync/atomic"
)

const publicCollabViewerMsg = 0x8000 + 109

type collabViewerSource struct {
	channel                               string
	scope                                 CollabViewerScope
	cancel                                context.CancelFunc
	ready, offline, retrying, unavailable bool
	history                               viewerHistoryState
	expired                               atomic.Bool
	admitted                              atomic.Bool
	attached                              atomic.Bool
	choice                                uint64 // native window thread
	selected                              chan struct{}
}

type collabViewerUpdate struct {
	clear                 bool // positive upstream access/permission/moderation invalidation
	source                *collabViewerSource
	rows                  []publicCollabRow
	retrying, unavailable bool
	offline               bool
	history               viewerHistoryState
}

// Source selection and feed mutation run on the window thread; only network
// reads run in workers. A removed room or document cannot publish stale rows.
type collabViewerSources struct {
	source       map[string]*collabViewerSource
	updates      chan collabViewerUpdate
	slots        chan struct{}
	selectedSlot chan struct{}
	selection    *viewerWindowSelection
}

func newCollabViewerSources() *collabViewerSources {
	return &collabViewerSources{source: make(map[string]*collabViewerSource), updates: make(chan collabViewerUpdate, 32), slots: make(chan struct{}, collabViewerConnectLimit), selectedSlot: make(chan struct{}, 1)}
}

func (s *collabViewerSources) stop() {
	if s.selection != nil {
		s.selection.cancel()
		s.selection = nil
	}
	for _, worker := range s.source {
		worker.cancel()
	}
	clear(s.source)
}

func (s *collabViewerSources) reconcile(b *publicCollabBuffer, notify func()) {
	for id, worker := range s.source {
		if room := b.rooms[id]; room == nil || worker.expired.Load() {
			if room != nil { // removal and re-addition between two window settings polls
				b.trimRoom(&room.history, 0)
				b.trimRoom(&room.live, 0)
			}
			s.releaseSelection(worker)
			worker.cancel()
			delete(s.source, id)
		}
	}
	for _, id := range b.roster {
		if s.source[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		worker := &collabViewerSource{channel: id, scope: CollabViewerScope{b.owner, b.accountGeneration}, cancel: cancel, selected: make(chan struct{}, 1)}
		s.source[id] = worker
		go s.run(ctx, worker, notify)
	}
}

func (s *collabViewerSources) choose(channel string) {
	worker := s.source[channel]
	if worker == nil || (worker.ready && !worker.retrying) || worker.expired.Load() {
		return
	}
	if s.selection != nil && s.selection.ended() {
		for _, current := range s.source {
			current.choice = 0
			current.admitted.Store(false)
		}
		s.selection = nil
	}
	if s.selection == nil {
		s.selection = newViewerWindowSelection(worker.scope)
	}
	s.selection.selectWorker(worker)
}

func (s *collabViewerSources) releaseSelection(worker *collabViewerSource) {
	if s.selection != nil {
		s.selection.release(worker)
	}
}

func (s *collabViewerSources) run(ctx context.Context, worker *collabViewerSource, notify func()) {
	slot := s.slots
	select {
	case slot <- struct{}{}:
	case <-worker.selected:
		// The parent has already admitted this exact upstream connection.
		// This only grants one extra local attachment, not an upstream slot.
		select {
		case slot <- struct{}{}:
		case s.selectedSlot <- struct{}{}:
			slot = s.selectedSlot
		case <-ctx.Done():
			return
		}
	case <-ctx.Done():
		return
	}
	init := true
	release := func() {
		if init {
			<-slot
			init = false
		}
	}
	defer release()
	publish := func(rows []publicCollabRow, clear, offline, retrying, unavailable bool, history viewerHistoryState) {
		select {
		case <-ctx.Done():
		case s.updates <- collabViewerUpdate{source: worker, rows: rows, clear: clear, offline: offline, retrying: retrying, unavailable: unavailable, history: history}:
			notify()
		}
	}
	if ctx.Err() != nil {
		return
	}
	err := streamParentViewer(ctx, worker.scope, worker.channel, func(rows []publicCollabRow, offline, retrying bool, history viewerHistoryState) {
		release()
		worker.attached.Store(true)
		publish(rows, false, offline, retrying, false, history)
	})
	if err == errViewerSubscriptionExpired {
		worker.expired.Store(true)
		return
	}
	if ctx.Err() == nil {
		worker.attached.Store(true)
		publish(nil, err == errViewerChatUnavailable, false, false, true, "")
	}
}
