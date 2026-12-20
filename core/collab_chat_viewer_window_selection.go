package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
)

// One native control stream per window. The UI thread and network reader
// synchronize access to selection identities and the outgoing command queue.
type viewerWindowSelection struct {
	cancel  context.CancelFunc
	done    <-chan struct{}
	mu      sync.Mutex
	next    uint64
	out     chan struct{}
	queue   []viewerChoiceMessage
	workers map[uint64]*collabViewerSource
}

func newViewerWindowSelection(scope CollabViewerScope) *viewerWindowSelection {
	ctx, cancel := context.WithCancel(context.Background())
	s := &viewerWindowSelection{cancel: cancel, done: ctx.Done(), out: make(chan struct{}, 1), workers: map[uint64]*collabViewerSource{}}
	go s.run(ctx, scope)
	return s
}

func (s *viewerWindowSelection) selectWorker(worker *collabViewerSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if worker.choice != 0 || (worker.ready && !worker.retrying) || s.ended() {
		return
	}
	s.next++
	worker.choice = s.next
	s.workers[worker.choice] = worker
	s.enqueue(viewerChoiceMessage{Channel: worker.channel, Choice: worker.choice})
}

func (s *viewerWindowSelection) release(worker *collabViewerSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if worker.choice != 0 {
		if _, pending := s.workers[worker.choice]; pending {
			delete(s.workers, worker.choice)
			s.enqueue(viewerChoiceMessage{Channel: worker.channel, Choice: worker.choice, Release: true})
		}
		worker.choice = 0
		worker.admitted.Store(false)
	}
}

func (s *viewerWindowSelection) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// Caller holds s.mu. A dead connection cannot accumulate queued selections.
func (s *viewerWindowSelection) enqueue(msg viewerChoiceMessage) {
	if s.ended() {
		return
	}
	if len(s.queue) == 4*collabMaxChannels {
		// A stopped local control transport must not build an unbounded queue
		// through repeated roster replacement. Normal reception is unaffected.
		s.cancel()
		return
	}
	s.queue = append(s.queue, msg)
	select {
	case s.out <- struct{}{}:
	default:
	}
}

func (s *viewerWindowSelection) run(ctx context.Context, scope CollabViewerScope) {
	defer s.cancel()
	port, err := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
	if err != nil || !ValidDockPort(port) || viewerChildToken == "" {
		return
	}
	query := url.Values{"owner": {scope.Owner}, "generation": {strconv.FormatUint(scope.Generation, 10)}}
	reader, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+CollabViewerSelectionPath+"?"+query.Encode(), reader)
	if err != nil {
		return
	}
	req.Header.Set("X-Requested-With", "ChzzkDock")
	req.Header.Set(CollabViewerTokenHeader, viewerChildToken)
	go s.writeSelected(ctx, writer)
	resp, err := viewerWindowHTTP.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	decoder := json.NewDecoder(resp.Body)
	for {
		var msg viewerChoiceMessage
		if decoder.Decode(&msg) != nil {
			return
		}
		s.acceptAdmission(msg)
	}
}

func (s *viewerWindowSelection) acceptAdmission(msg viewerChoiceMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if worker := s.workers[msg.Choice]; worker != nil && worker.channel == msg.Channel {
		worker.admitted.Store(true)
		if worker.attached.Load() {
			// A regular renderer subscription can already have delivered the
			// initial state or terminal result before the control acknowledgement.
			delete(s.workers, msg.Choice)
			msg.Release = true
			s.enqueue(msg)
			return
		}
		select {
		case worker.selected <- struct{}{}:
		default:
		}
	}
}

func (s *viewerWindowSelection) writeSelected(ctx context.Context, writer *io.PipeWriter) {
	defer writer.Close()
	enc := json.NewEncoder(writer)
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.out:
		}
		s.mu.Lock()
		batch := s.queue
		s.queue = nil
		s.mu.Unlock()
		for _, msg := range batch {
			if enc.Encode(msg) != nil {
				return
			}
		}
	}
}
