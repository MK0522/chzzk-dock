package app

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"chzzk-dock/core"
)

// The native display process needs only an invalidation, not a second copy of
// the roster. An atomic revision/wake snapshot also covers reconnect races.
type collabRosterNoticeSignal struct {
	mu       sync.Mutex
	revision uint64
	wake     chan struct{}
}

var collabRosterNotices = collabRosterNoticeSignal{wake: make(chan struct{})}

func (s *collabRosterNoticeSignal) snapshot() (uint64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revision, s.wake
}

func (s *collabRosterNoticeSignal) publish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision++
	close(s.wake)
	s.wake = make(chan struct{})
}

func currentCollabRosterNotice() uint64 {
	notice, _ := collabRosterNotices.snapshot()
	return notice
}

func sameCollabPartyMembership(before, after []core.CollabChannel) bool {
	if len(before) != len(after) {
		return false
	}
	known := make(map[string]bool, len(before))
	for _, c := range before {
		known[c.ID] = true
	}
	for _, c := range after {
		if !known[c.ID] {
			return false
		}
	}
	return true
}

func publishCollabParty(id string, generation uint64, snapshot collabPartySnapshot) {
	party := snapshot.members
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	if cachedActiveChannelId != id || cachedAccountRevision != generation {
		return
	}
	cache := &collabPartyCache
	cache.Lock()
	defer cache.Unlock()
	if cache.id != id || cache.rev != generation {
		return
	}
	changed := cache.good.PartyKey != snapshot.key || !sameCollabPartyMembership(cache.good.Party, party)
	cache.good.PartyKey = snapshot.key
	cache.good.Party, cache.good.PartyKnown = party, true
	if changed {
		collabRosterNotices.publish()
	}
}

func handleCollabRosterNotices(w http.ResponseWriter, r *http.Request) {
	if !nativeCollabViewerAllowed(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	if rc.SetWriteDeadline(time.Time{}) != nil || rc.Flush() != nil {
		return
	}
	enc := json.NewEncoder(w)
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()
	var sent uint64
	for {
		revision, wake := collabRosterNotices.snapshot()
		if revision > sent {
			if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil || enc.Encode(revision) != nil || rc.Flush() != nil || rc.SetWriteDeadline(time.Time{}) != nil {
				return
			}
			sent = revision
		}
		select {
		case <-r.Context().Done():
			return
		case <-wake:
		case <-heartbeat.C:
			if rc.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil || enc.Encode(0) != nil || rc.Flush() != nil || rc.SetWriteDeadline(time.Time{}) != nil {
				return
			}
		}
	}
}
