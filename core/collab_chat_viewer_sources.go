package core

import (
	"context"
	"sync/atomic"
)

const publicCollabViewerMsg = 0x8000 + 109

type collabViewerSource struct {
	channel        string
	scope          CollabViewerScope
	cancel         context.CancelFunc
	browser, ready bool
	expired        atomic.Bool
}

type collabViewerUpdate struct {
	clear   bool // positive upstream access/permission/moderation invalidation
	source  *collabViewerSource
	rows    []publicCollabRow
	browser bool
}

// Source selection and feed mutation run on the window thread; only network
// reads run in workers. A removed room or document cannot publish stale rows.
type collabViewerSources struct {
	source  map[string]*collabViewerSource
	updates chan collabViewerUpdate
	slots   chan struct{}
}

func newCollabViewerSources() *collabViewerSources {
	return &collabViewerSources{source: make(map[string]*collabViewerSource), updates: make(chan collabViewerUpdate, 32), slots: make(chan struct{}, 3)}
}

func (s *collabViewerSources) stop() {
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
			worker.cancel()
			delete(s.source, id)
		}
	}
	for _, id := range b.roster {
		if s.source[id] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		worker := &collabViewerSource{channel: id, scope: CollabViewerScope{b.owner, b.accountGeneration}, cancel: cancel}
		s.source[id] = worker
		go s.run(ctx, worker, notify)
	}
}

func (s *collabViewerSources) run(ctx context.Context, worker *collabViewerSource, notify func()) {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	init := true
	release := func() {
		if init {
			<-s.slots
			init = false
		}
	}
	defer release()
	publish := func(rows []publicCollabRow, browser, clear bool) {
		select {
		case <-ctx.Done():
		case s.updates <- collabViewerUpdate{source: worker, rows: rows, browser: browser, clear: clear}:
			notify()
		}
	}
	if ctx.Err() != nil {
		return
	}
	err := streamParentViewer(ctx, worker.scope, worker.channel, func(rows []publicCollabRow) {
		release()
		publish(rows, false, false)
	})
	if err == errViewerSubscriptionExpired {
		worker.expired.Store(true)
		return
	}
	if ctx.Err() == nil {
		publish(nil, true, err == errViewerChatUnavailable)
	}
}
