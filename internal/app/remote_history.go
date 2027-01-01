package app

import (
	"bytes"
	"chzzk-dock/internal/party"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"

	"chzzk-dock/internal/core"
)

const (
	remoteHistoryLease    = 85 * time.Second
	remoteHistoryDelay    = 450 * time.Millisecond
	maxRemoteHistoryViews = 24
)

var remoteHistoryViewToken = regexp.MustCompile("^[a-zA-Z0-9-]{8,64}$")

type remoteHistoryAccount struct {
	channel    string
	generation uint64
}
type remoteHistoryScope struct {
	remoteHistoryAccount
	filters string
	size    int
}
type remoteHistoryWatch struct {
	scope   remoteHistoryScope
	expires time.Time
}
type remoteHistoryResult struct {
	feeds    json.RawMessage
	raw      []byte
	status   int
	revision uint64
	badShape bool
}
type remoteHistoryJob struct {
	done   chan struct{}
	result remoteHistoryResult
}
type remoteHistoryEntry struct {
	request  party.PartyRequest
	current  func() bool
	job      *remoteHistoryJob
	again    bool
	epoch    uint64
	last     json.RawMessage
	revision uint64
}

type remoteHistoryBroker struct {
	mu       sync.Mutex
	watches  map[string]remoteHistoryWatch
	scopes   map[remoteHistoryScope]*remoteHistoryEntry
	timers   map[remoteHistoryAccount]*time.Timer
	sequence uint64
	emit     func(dockEvent)
}

func newRemoteHistoryBroker(emit func(dockEvent)) *remoteHistoryBroker {
	return &remoteHistoryBroker{
		watches: make(map[string]remoteHistoryWatch),
		scopes:  make(map[remoteHistoryScope]*remoteHistoryEntry),
		timers:  make(map[remoteHistoryAccount]*time.Timer),
		emit:    emit,
	}
}

func (h *remoteHistoryBroker) pruneLocked(now time.Time) map[remoteHistoryScope]bool {
	active := make(map[remoteHistoryScope]bool, len(h.watches))
	for view, lease := range h.watches {
		if !now.Before(lease.expires) {
			delete(h.watches, view)
		} else {
			active[lease.scope] = true
		}
	}
	for scope := range h.scopes {
		if !active[scope] {
			delete(h.scopes, scope)
		}
	}
	return active
}

func (h *remoteHistoryBroker) watch(view string, scope remoteHistoryScope, request party.PartyRequest, current func() bool) *remoteHistoryJob {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	h.pruneLocked(now)
	if _, old := h.watches[view]; !old && len(h.watches) >= maxRemoteHistoryViews {
		return nil
	}
	h.watches[view] = remoteHistoryWatch{scope, now.Add(remoteHistoryLease)}
	h.pruneLocked(now)
	if h.scopes[scope] == nil {
		h.scopes[scope] = &remoteHistoryEntry{request: request, current: current}
	}
	return h.startLocked(scope, h.scopes[scope])
}

func (h *remoteHistoryBroker) schedule(account remoteHistoryAccount) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for scope := range h.pruneLocked(time.Now()) {
		if scope.remoteHistoryAccount == account {
			h.scheduleLocked(account)
			break
		}
	}
}

func (h *remoteHistoryBroker) invalidate(account remoteHistoryAccount) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for scope, entry := range h.scopes {
		if scope.remoteHistoryAccount == account {
			entry.epoch++
			if entry.job != nil {
				entry.again = true
			}
		}
	}
	h.scheduleLocked(account)
}

func (h *remoteHistoryBroker) scheduleLocked(account remoteHistoryAccount) {
	if h.timers[account] != nil {
		return
	}
	h.timers[account] = time.AfterFunc(remoteHistoryDelay, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.timers, account)
		for scope := range h.pruneLocked(time.Now()) {
			if scope.remoteHistoryAccount != account {
				continue
			}
			entry := h.scopes[scope]
			if entry == nil {
				continue
			}
			if entry.job != nil {
				entry.again = true
			} else {
				h.startLocked(scope, entry)
			}
		}
	})
}

func (h *remoteHistoryBroker) startLocked(scope remoteHistoryScope, entry *remoteHistoryEntry) *remoteHistoryJob {
	if entry.job != nil {
		return entry.job
	}
	job := &remoteHistoryJob{done: make(chan struct{})}
	entry.job = job
	epoch := entry.epoch
	go func() {
		defer close(job.done)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result := fetchRemoteHistory(ctx, scope, entry.request, entry.current)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.scopes[scope] != entry || !entry.current() {
			if entry.job == job {
				entry.job = nil
			}
			entry.again = false
			job.result = remoteHistoryResult{status: http.StatusConflict}
			return
		}
		entry.job = nil
		if epoch != entry.epoch {
			result = remoteHistoryResult{status: http.StatusConflict}
		}
		if result.feeds != nil {
			if !bytes.Equal(entry.last, result.feeds) {
				h.sequence++
				entry.revision = h.sequence
				entry.last = result.feeds
				wire := remoteFeedWire{
					Channel: scope.channel, Generation: scope.generation, Kind: "history",
					History: &remoteHistoryWire{Filters: scope.filters, Size: scope.size, Revision: entry.revision, Feeds: result.feeds},
				}
				emitRemoteFeed(h.emit, wire, entry.current)
			}
			result.revision = entry.revision
		}
		job.result = result
		if entry.again {
			entry.again = false
			h.scheduleLocked(scope.remoteHistoryAccount)
		}
	}()
	return job
}

func fetchRemoteHistory(ctx context.Context, scope remoteHistoryScope, request party.PartyRequest, current func() bool) remoteHistoryResult {
	if !current() {
		return remoteHistoryResult{status: http.StatusConflict}
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/news-feeds?size=%d", scope.channel, scope.size)
	if scope.filters != "" {
		path += "&typeFilters=" + url.QueryEscape(scope.filters)
	}
	status, raw, err := request(ctx, http.MethodGet, path, nil, "")
	if !current() {
		return remoteHistoryResult{status: http.StatusConflict}
	}
	if err != nil {
		return remoteHistoryResult{status: http.StatusBadGateway}
	}
	if status >= 400 {
		return remoteHistoryResult{status: status, raw: raw}
	}
	body, ok := core.ManagementContent(raw)
	if status != http.StatusOK || !ok {
		return remoteHistoryResult{status: http.StatusBadGateway}
	}
	var feeds []json.RawMessage
	var paged struct{ Data []json.RawMessage }
	if json.Unmarshal(body, &paged) == nil && paged.Data != nil {
		feeds = paged.Data
	} else if json.Unmarshal(body, &feeds) != nil || feeds == nil {
		return remoteHistoryResult{status: http.StatusBadGateway, badShape: true}
	}
	core.AddRemoteMissionActions(feeds)
	core.FilterFeverHistory(feeds)
	data, err := json.Marshal(feeds)
	if err != nil {
		return remoteHistoryResult{status: http.StatusBadGateway, badShape: true}
	}
	return remoteHistoryResult{status: http.StatusOK, feeds: data}
}

type remoteHistoryWire struct {
	Filters  string          `json:"typeFilters"`
	Size     int             `json:"size"`
	Revision uint64          `json:"revision"`
	Feeds    json.RawMessage `json:"feeds"`
}

type remoteFeedWire struct {
	Channel    string             `json:"channelId"`
	Kind       string             `json:"kind"`
	Generation uint64             `json:"generation"`
	Sequence   uint64             `json:"sequence,omitempty"`
	Item       json.RawMessage    `json:"item,omitempty"`
	History    *remoteHistoryWire `json:"history,omitempty"`
	Local      bool               `json:"local,omitempty"`
}

func emitRemoteFeed(send func(dockEvent), wire remoteFeedWire, current func() bool) {
	if !current() {
		return
	}
	payload, err := json.Marshal(wire)
	if err == nil {
		send(dockEvent{name: "remote-feed", data: string(payload), current: current})
	}
}

func (s *Server) captureRemoteHistorySession(w http.ResponseWriter, r *http.Request) (remoteHistoryAccount, party.PartyRequest, func() bool) {
	s.dockAccountMu.RLock()
	defer s.dockAccountMu.RUnlock()
	if s.dockLoginPending() {
		respondChannelSessionChanged(w)
		return remoteHistoryAccount{}, nil, nil
	}
	cid, request, current := s.captureActiveChannelSession(w, r)
	if request == nil {
		return remoteHistoryAccount{}, nil, nil
	}
	_, generation := s.dockAccountSnapshot()
	return remoteHistoryAccount{cid, generation}, request, func() bool { return !s.dockLoginPending() && current() }
}

func (s *Server) serveWatchedRemoteHistory(w http.ResponseWriter, r *http.Request, view string, filters string, size int) {
	account, request, current := s.captureRemoteHistorySession(w, r)
	if request == nil {
		return
	}
	scope := remoteHistoryScope{account, filters, size}
	var result remoteHistoryResult
	job := s.remoteHistory.watch(view, scope, request, current)
	if job == nil {
		result = fetchRemoteHistory(r.Context(), scope, request, current)
	} else {
		select {
		case <-job.done:
			result = job.result
		case <-r.Context().Done():
			return
		}
	}
	if !requireCurrentChannelSession(w, current) {
		return
	}
	if result.feeds != nil {
		respondOK(w, map[string]any{"feeds": result.feeds, "generation": account.generation, "revision": result.revision})
		return
	}
	msg := "알림 피드 조회 실패"
	if result.badShape {
		msg = "알림 피드 형식을 확인할 수 없습니다."
	}
	respondErr(w, result.status, extractChzzkMessage(result.raw, msg))
}
