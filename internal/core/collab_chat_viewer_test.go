package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type hubFixture struct {
	h       *CollabViewerHub
	scope   CollabViewerScope
	opts    PublicCollabView
	started chan hubMockSource
	ctx     context.Context
}
type hubMockSource struct {
	id   string
	emit func([]publicCollabRow)
	stop chan struct{}
	done chan struct{}
}

func newHubFixture(t *testing.T) *hubFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	t.Cleanup(cancel)
	f := &hubFixture{h: NewCollabViewerHub(), scope: CollabViewerScope{strings.Repeat("a", 32), 10}, started: make(chan hubMockSource, 5), ctx: ctx}
	f.opts.Enabled = true
	for _, c := range []string{"a", "b", "c"} {
		f.opts.Channels = append(f.opts.Channels, publicCollabPane{ID: strings.Repeat(c, 32)})
	}
	f.h.SetRoster(f.scope, f.opts)
	f.h.stream = func(ctx context.Context, id string, emit func([]publicCollabRow)) error {
		s := hubMockSource{id, emit, make(chan struct{}), make(chan struct{})}
		f.started <- s
		select {
		case <-ctx.Done():
		case <-s.stop:
		}
		close(s.done)
		return ctx.Err()
	}
	return f
}
func (f *hubFixture) sub(t *testing.T, id string) (*viewerTap, func()) {
	t.Helper()
	tap, leave, ok := f.h.subscribe(f.ctx, viewerHubKey{f.scope, id})
	if !ok {
		t.Fatal("subscribe")
	}
	t.Cleanup(leave)
	return tap, leave
}
func (f *hubFixture) source(t *testing.T) hubMockSource {
	t.Helper()
	select {
	case s := <-f.started:
		return s
	case <-f.ctx.Done():
		t.Fatal("source not ready")
		return hubMockSource{}
	}
}
func (f *hubFixture) read(t *testing.T, tap *viewerTap) viewerWirePacket {
	t.Helper()
	p, ok := f.h.nextPacket(f.ctx, tap)
	if !ok {
		t.Fatal("missing packet")
	}
	return p
}
func TestCollabViewerSharedAndLastDeparture(t *testing.T) {
	f := newHubFixture(t)
	id := f.opts.Channels[0].ID
	a, closeA := f.sub(t, id)
	s := f.source(t)
	b, closeB := f.sub(t, id)
	if a.source != b.source {
		t.Fatal("duplicate source")
	}
	s.emit([]publicCollabRow{{Channel: id, Text: "first"}})
	for _, tap := range []*viewerTap{a, b} {
		if got := f.read(t, tap).Rows; len(got) != 1 || got[0].Text != "first" || got[0].History {
			t.Fatal(got)
		}
	}
	closeA()
	select {
	case <-s.done:
		t.Fatal("closed shared receiver")
	default:
	}
	s.emit([]publicCollabRow{{Channel: id, Text: "second"}})
	if got := f.read(t, b).Rows; len(got) != 1 || got[0].Text != "second" {
		t.Fatal(got)
	}
	closeB()
	select {
	case <-s.done:
	case <-f.ctx.Done():
		t.Fatal("upstream not cancelled")
	}
	select {
	case <-f.started:
		t.Fatal("unexpected upstream")
	default:
	}
}
func TestCollabViewerLateWindowGets50HistoryBeforeLive(t *testing.T) {
	f := newHubFixture(t)
	id := f.scope.Owner
	_, _ = f.sub(t, id)
	s := f.source(t)
	for i := 0; i < 53; i++ {
		s.emit([]publicCollabRow{{Text: fmt.Sprint(i), Channel: id}})
	}
	s.emit([]publicCollabRow{{Text: "older", Channel: id, History: true}})
	late, _ := f.sub(t, id)
	s.emit([]publicCollabRow{{Text: "53", Channel: id}})
	old := f.read(t, late).Rows
	if len(old) != 50 {
		t.Fatal(len(old))
	}
	for i, row := range old {
		if !row.History || row.Text != fmt.Sprint(i+3) {
			t.Fatal(i, row)
		}
	}
	live := f.read(t, late).Rows
	if len(live) != 1 || live[0].Text != "53" || live[0].History {
		t.Fatal(live)
	}
}
func TestCollabViewerScopesAndRoster(t *testing.T) {
	f := newHubFixture(t)
	a, _ := f.sub(t, f.scope.Owner)
	sa := f.source(t)
	b, _ := f.sub(t, f.opts.Channels[1].ID)
	sb := f.source(t)
	if sa.id == sb.id {
		t.Fatal("different channels collapsed")
	}
	f.opts.Channels = f.opts.Channels[:1]
	f.h.SetRoster(f.scope, f.opts)
	if !f.read(t, b).Detached {
		t.Fatal("removed channel active")
	}
	sa.emit([]publicCollabRow{{Text: "old-account"}})
	old := f.scope
	f.scope.Generation++
	f.h.SetRoster(f.scope, f.opts)
	if !f.read(t, a).Detached {
		t.Fatal("old buffered rows leaked")
	}
	f.h.SetRoster(old, f.opts)
	if _, _, ok := f.h.subscribe(f.ctx, viewerHubKey{old, old.Owner}); ok {
		t.Fatal("accepted stale generation")
	}
	next, _ := f.sub(t, f.scope.Owner)
	src := f.source(t)
	src.emit([]publicCollabRow{{Text: "new-account"}})
	if got := f.read(t, next).Rows; len(got) != 1 || got[0].Text != "new-account" {
		t.Fatal(got)
	}
}
func TestCollabViewerPressureIndependent(t *testing.T) {
	f := newHubFixture(t)
	fast, _ := f.sub(t, f.scope.Owner)
	slow, _ := f.sub(t, f.scope.Owner)
	s := f.source(t)
	for i := 0; i < collabPerChannel+40; i++ {
		txt := fmt.Sprint(i)
		s.emit([]publicCollabRow{{Text: txt}})
		if got := f.read(t, fast).Rows; len(got) != 1 || got[0].Text != txt {
			t.Fatal(got)
		}
	}
	count := 0
	for count < collabPerChannel {
		p := f.read(t, slow)
		for _, row := range p.Rows {
			if row.Text != fmt.Sprint(count+40) {
				t.Fatal("duplicate or stale", row.Text)
			}
			count++
		}
	}
	s.emit([]publicCollabRow{{Text: "back"}})
	if f.read(t, slow).Rows[0].Text != "back" {
		t.Fatal("slow subscriber stopped")
	}
}
func TestCollabViewerNativeHTTPStream(t *testing.T) {
	f := newHubFixture(t)
	sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.h.ServeWindow(w, r, f.scope, f.scope.Owner) }))
	defer sv.Close()
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, sv.URL, nil)
	res, err := sv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	src := f.source(t)
	src.emit([]publicCollabRow{{Text: "localloop"}})
	var p viewerWirePacket
	dec := json.NewDecoder(res.Body)
	if err := dec.Decode(&p); err != nil || len(p.Rows) != 1 || p.Rows[0].Text != "localloop" {
		t.Fatal(p, err)
	}
	f.scope.Generation++
	f.h.SetRoster(f.scope, PublicCollabView{})
	p = viewerWirePacket{}
	if err := dec.Decode(&p); err != nil || !p.Detached {
		t.Fatal(p, err)
	}
}

func TestViewerHubStartsTenThenRefillsOnReady(t *testing.T) {
	f := newHubFixture(t)
	for i := 0; i < 11; i++ {
		f.opts.Channels = append(f.opts.Channels, publicCollabPane{ID: fmt.Sprintf("%032x", i+1)})
	}
	f.h.SetRoster(f.scope, f.opts)
	for _, p := range f.opts.Channels[3:] {
		f.sub(t, p.ID)
	}
	var first hubMockSource
	for i := 0; i < 10; i++ {
		first = f.source(t)
	}
	if len(f.h.slots) != 10 {
		t.Fatalf("startup slots = %d, want 10", len(f.h.slots))
	}
	first.emit(nil)
	if queued := f.source(t); queued.id == first.id {
		t.Fatal("ready connection restarted rather than admitting another channel")
	}
}

func fillViewerOrdinaryLane(t *testing.T, f *hubFixture) ([]hubMockSource, []string) {
	t.Helper()
	f.started = make(chan hubMockSource, 20)
	view := f.opts
	var ids []string
	for n := 1; n <= 15; n++ {
		id := fmt.Sprintf("%032x", n)
		ids = append(ids, id)
		view.Channels = append(view.Channels, publicCollabPane{ID: id})
	}
	f.h.SetRoster(f.scope, view)
	var ordinary []hubMockSource
	for _, id := range ids[:collabViewerConnectLimit] {
		f.sub(t, id)
		ordinary = append(ordinary, f.source(t))
	}
	if len(f.h.slots) != collabViewerConnectLimit {
		t.Fatal("ordinary lane not filled")
	}
	return ordinary, ids[collabViewerConnectLimit:]
}

func TestViewerSelectionFastFIFOThroughNativeLoopback(t *testing.T) {
	f := newHubFixture(t)
	_, extra := fillViewerOrdinaryLane(t, f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.h.ServeSelection(w, r, f.scope)
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(f.ctx)
	t.Cleanup(cancel)
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, reader)
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal("duplex control unavailable:", res.StatusCode)
	}
	enc, dec := json.NewEncoder(writer), json.NewDecoder(res.Body)
	send := func(channel string, choice uint64) {
		t.Helper()
		if err := enc.Encode(viewerChoiceMessage{Channel: channel, Choice: choice}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(channel string, choice uint64) hubMockSource {
		t.Helper()
		var got viewerChoiceMessage
		if err := dec.Decode(&got); err != nil || got.Channel != channel || got.Choice != choice {
			t.Fatalf("want %q %d, got %+v: %v", channel, choice, got, err)
		}
		s := f.source(t)
		if s.id != channel {
			t.Fatalf("upstream: got %q, want %q", s.id, channel)
		}
		return s
	}
	send(strings.Repeat("f", 32), 1) // not in the authorized roster
	send(extra[0], 2)
	first := expect(extra[0], 2)
	send(extra[1], 3)
	send(extra[1], 4) // duplicate: one receiver and one admission
	send(extra[2], 5)
	waitViewerChoiceDepth(t, f, 2)
	select {
	case <-f.started:
		t.Fatal("a second fast socket started while the fast slot was occupied")
	default:
	}
	if len(f.h.slots) != collabViewerConnectLimit {
		t.Fatal("fast source displaced an ordinary connection")
	}
	first.emit(nil)
	second := expect(extra[1], 3)
	second.emit(nil)
	third := expect(extra[2], 5)
	third.emit(nil)
	awaitWarmStopAfterClose := []hubMockSource{first, second, third}
	cancel()
	for _, s := range awaitWarmStopAfterClose {
		awaitWarmStop(t, f, s)
	}
}

func waitViewerChoiceDepth(t *testing.T, f *hubFixture, want int) {
	t.Helper()
	for {
		f.h.mu.Lock()
		got := len(f.h.choiceQueue)
		f.h.mu.Unlock()
		if got == want {
			return
		}
		select {
		case <-f.ctx.Done():
			t.Fatalf("choice queue depth %d, want %d", got, want)
		case <-time.After(time.Millisecond):
		}
	}
}

func TestViewerSelectionNormalAdmissionAndOwnership(t *testing.T) {
	f := newHubFixture(t)
	ordinary, extra := fillViewerOrdinaryLane(t, f)
	first, firstAdmitted, closeFirst, ok := f.h.chooseViewer(f.ctx, viewerHubKey{f.scope, extra[0]})
	if !ok || first == nil {
		t.Fatal("missing first choice")
	}
	t.Cleanup(closeFirst)
	if firstAdmitted != nil {
		select {
		case <-firstAdmitted:
		case <-f.ctx.Done():
			t.Fatal("first fast admission missing")
		}
	}
	fast := f.source(t)
	second, _, closeSecond, ok := f.h.chooseViewer(f.ctx, viewerHubKey{f.scope, extra[1]})
	if !ok {
		t.Fatal("missing queued choice")
	}
	other, admission, closeOther, ok := f.h.chooseViewer(f.ctx, viewerHubKey{f.scope, extra[1]})
	if !ok || other.source != second.source {
		t.Fatal("duplicate across windows")
	}
	t.Cleanup(closeOther)
	closeSecond()
	waitViewerChoiceDepth(t, f, 1)
	ordinary[0].emit(nil)
	select {
	case <-admission:
	case <-f.ctx.Done():
		t.Fatal("ordinary admission did not consume the choice")
	}
	s := f.source(t)
	if s.id != extra[1] || len(f.h.slots) != collabViewerConnectLimit {
		t.Fatal("ordinary slot did not carry the selected connection")
	}
	waitViewerChoiceDepth(t, f, 0)
	closeOther()
	awaitWarmStop(t, f, s)
	fast.emit(nil)
}

func TestViewerSelectionCancellationAndCooldown(t *testing.T) {
	f := newHubFixture(t)
	f.h.deferRateLimitedRequests()
	old := f.scope
	channel := f.opts.Channels[1].ID
	key := viewerHubKey{old, channel}
	_, _, closeChoice, ok := f.h.chooseViewer(f.ctx, key)
	if !ok {
		t.Fatal("cooldown prevented registering a choice")
	}
	t.Cleanup(closeChoice)
	waitViewerChoiceDepth(t, f, 1)
	if len(f.h.slots) != 0 {
		t.Fatal("cooldown consumed an ordinary slot")
	}
	select {
	case <-f.started:
		t.Fatal("fast slot bypassed shared rate limit")
	default:
	}
	f.scope.Generation++
	f.h.SetRoster(f.scope, f.opts)
	waitViewerChoiceDepth(t, f, 0)
	if _, _, _, ok := f.h.chooseViewer(f.ctx, key); ok {
		t.Fatal("old account acquired a priority")
	}
	_, _, closeNew, ok := f.h.chooseViewer(f.ctx, viewerHubKey{f.scope, channel})
	if !ok {
		t.Fatal("new authorized choice rejected")
	}
	t.Cleanup(closeNew)
	view := f.opts
	view.Channels = view.Channels[:1]
	f.h.SetRoster(f.scope, view)
	waitViewerChoiceDepth(t, f, 0)
	if _, _, _, ok := f.h.chooseViewer(f.ctx, viewerHubKey{f.scope, channel}); ok {
		t.Fatal("removed channel acquired a priority")
	}
}

func TestViewerSelectionPreservesTerminalForOneAttempt(t *testing.T) {
	f := newHubFixture(t)
	f.h.stream = func(context.Context, string, func([]publicCollabRow)) error {
		return errViewerChatUnavailable
	}
	key := viewerHubKey{f.scope, f.scope.Owner}
	choice, _, closeChoice, ok := f.h.chooseViewer(f.ctx, key)
	if !ok {
		t.Fatal("selection did not obtain a source")
	}
	t.Cleanup(closeChoice)
	select {
	case <-choice.source.done:
	case <-f.ctx.Done():
		t.Fatal("source never gave its definitive denial")
	}
	tap, _ := f.sub(t, key.channel)
	if tap.source != choice.source || f.read(t, tap).Terminal != viewerTerminalRestricted {
		t.Fatal("late renderer retried an already denied selection")
	}
	closeChoice()
	f.h.mu.Lock()
	_, held := f.h.rooms[key]
	f.h.mu.Unlock()
	if held {
		t.Fatal("definitive result was retained after the last selection owner left")
	}
}

func TestViewerSelectionReleasesAlreadyAttachedWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &collabViewerSource{channel: "guest", choice: 1, selected: make(chan struct{}, 1)}
	worker.attached.Store(true)
	s := &viewerWindowSelection{
		cancel:  cancel,
		done:    ctx.Done(),
		out:     make(chan struct{}, 1),
		workers: map[uint64]*collabViewerSource{1: worker},
	}
	s.acceptAdmission(viewerChoiceMessage{Channel: "guest", Choice: 1})
	s.release(worker)
	if len(s.queue) != 1 || !s.queue[0].Release || len(s.workers) != 0 || len(worker.selected) != 0 {
		t.Fatalf("selected hold was not exactly released without an extra attachment: %+v", s.queue)
	}
}

func TestViewerHistoryStateCarriedWithoutBlockingLive(t *testing.T) {
	f := newHubFixture(t)
	f.h.stream = nil
	emits := make(chan func(viewerStreamUpdate), 1)
	f.h.streamWithHistory = func(ctx context.Context, _ string, emit func(viewerStreamUpdate)) error {
		emits <- emit
		<-ctx.Done()
		return ctx.Err()
	}
	tap, _ := f.sub(t, f.scope.Owner)
	var emit func(viewerStreamUpdate)
	select {
	case emit = <-emits:
	case <-f.ctx.Done():
		t.Fatal("fake source did not start")
	}
	emit(viewerStreamUpdate{history: viewerHistoryPending})
	if p := f.read(t, tap); p.History != viewerHistoryPending || len(p.Rows) != 0 {
		t.Fatalf("pending: %+v", p)
	}
	emit(viewerStreamUpdate{rows: []publicCollabRow{{Text: "live"}}})
	if p := f.read(t, tap); p.History != viewerHistoryPending || len(p.Rows) != 1 || p.Rows[0].Text != "live" {
		t.Fatalf("live: %+v", p)
	}
	emit(viewerStreamUpdate{history: viewerHistoryLate, historyOnly: true})
	if p := f.read(t, tap); p.History != viewerHistoryLate || len(p.Rows) != 0 || p.Offline || p.Retrying {
		t.Fatalf("late: %+v", p)
	}
	emit(viewerStreamUpdate{history: viewerHistoryLoaded, rows: []publicCollabRow{{Text: "history", History: true}}})
	if p := f.read(t, tap); p.History != viewerHistoryLoaded || len(p.Rows) != 1 || !p.Rows[0].History {
		t.Fatalf("loaded: %+v", p)
	}
}

func TestViewerOpenWarmHandoff(t *testing.T) {
	f := newHubFixture(t)
	id, cancel := f.h.WarmOpening(f.scope, nil)
	if id == 0 || cancel == nil {
		t.Fatal("opening did not reserve its own channel")
	}
	t.Cleanup(cancel)
	first := f.source(t)
	first.emit([]publicCollabRow{{Channel: first.id, Text: "before display opened"}})

	secondID, cancelSecond := f.h.WarmOpening(f.scope, nil)
	if secondID == 0 || secondID == id {
		t.Fatal("openings did not get independent reservations")
	}
	t.Cleanup(cancelSecond)
	tap, leave, ok := f.h.resumeWindow(f.ctx, viewerHubKey{f.scope, first.id}, viewerCursor{}, id)
	if !ok {
		t.Fatal("window did not subscribe")
	}
	t.Cleanup(leave)
	cancel() // late failure/exit cleanup of the older opening
	leave()

	second, leaveSecond, ok := f.h.resumeWindow(f.ctx, viewerHubKey{f.scope, first.id}, viewerCursor{}, secondID)
	if !ok {
		t.Fatal("second window did not subscribe")
	}
	t.Cleanup(leaveSecond)
	cancelSecond() // consumed reservation must not close the active window
	if second.source != tap.source {
		t.Fatal("windows did not share the early upstream")
	}
	got := f.read(t, second)
	if len(got.Rows) != 1 || got.Rows[0].Text != "before display opened" {
		t.Fatal("early rows missing from the renderer snapshot")
	}
	leaveSecond()
	awaitWarmStop(t, f, first)
	select {
	case <-f.started:
		t.Fatal("duplicate channel connection")
	default:
	}
}

func awaitWarmStop(t *testing.T, f *hubFixture, s hubMockSource) {
	t.Helper()
	select {
	case <-s.done:
	case <-f.ctx.Done():
		t.Fatal("warm source was not cancelled")
	}
}

func TestViewerOpenWarmCancellation(t *testing.T) {
	for _, reason := range []string{"launch failure or close", "expiry", "account", "removed", "disabled"} {
		t.Run(reason, func(t *testing.T) {
			f := newHubFixture(t)
			manual := f.opts.Channels[1].ID
			lifetime := 4 * time.Second
			if reason == "expiry" {
				lifetime = 150 * time.Millisecond
			}
			id, cancel := f.h.warmOpening(f.scope, []CollabChannel{{ID: manual}}, lifetime)
			if id == 0 {
				t.Fatal("nothing reserved")
			}
			t.Cleanup(cancel)
			a, b := f.source(t), f.source(t)
			if a.id == manual {
				a, b = b, a
			}
			switch reason {
			case "launch failure or close":
				cancel()
			case "account":
				next := f.scope
				next.Generation++
				f.h.SetRoster(next, f.opts)
				if _, _, ok := f.h.resumeWindow(f.ctx, viewerHubKey{f.scope, a.id}, viewerCursor{}, id); ok {
					t.Fatal("accepted an old opening")
				}
			case "removed":
				view := f.opts
				view.Channels = view.Channels[:1]
				f.h.SetRoster(f.scope, view)
				if _, _, ok := f.h.resumeWindow(f.ctx, viewerHubKey{f.scope, manual}, viewerCursor{}, id); ok {
					t.Fatal("accepted removed channel")
				}
			case "disabled":
				view := f.opts
				view.Enabled = false
				f.h.SetRoster(f.scope, view)
				if id, cancel := f.h.WarmOpening(f.scope, nil); id != 0 || cancel != nil {
					t.Fatal("a disabled view started an opening")
				}
			}
			awaitWarmStop(t, f, b)
			if reason == "removed" {
				select {
				case <-a.done:
					t.Fatal("disconnected a different channel when removing a guest")
				default:
				}
				cancel()
			}
			awaitWarmStop(t, f, a)
		})
	}
}

func TestViewerOpenWarmOwnManualOnlyAndBounded(t *testing.T) {
	f := newHubFixture(t)
	f.started = make(chan hubMockSource, collabViewerConnectLimit+3)
	view := f.opts
	var manual []CollabChannel
	for i := range collabViewerConnectLimit + 5 {
		id := fmt.Sprintf("%032x", i+1)
		manual = append(manual, CollabChannel{ID: id})
		view.Channels = append(view.Channels, publicCollabPane{ID: id})
	}
	f.h.SetRoster(f.scope, view)
	if id, _ := f.h.WarmOpening(CollabViewerScope{f.scope.Owner, f.scope.Generation - 1}, manual); id != 0 {
		t.Fatal("reserved channels for an old account generation")
	}
	id, cancel := f.h.WarmOpening(f.scope, manual)
	if id == 0 {
		t.Fatal("nothing reserved")
	}
	t.Cleanup(cancel)
	want := map[string]bool{f.scope.Owner: true}
	for _, c := range manual[:collabViewerConnectLimit-1] {
		want[c.ID] = true
	}
	for range collabViewerConnectLimit {
		s := f.source(t)
		if !want[s.id] {
			t.Fatal("unexpected, duplicate or party-only channel reserved:", s.id)
		}
		delete(want, s.id)
	}
	f.h.mu.Lock()
	n := len(f.h.warm[id].taps)
	f.h.mu.Unlock()
	if n != collabViewerConnectLimit {
		t.Fatal("warm reservation was not bounded:", n)
	}
}

func TestViewerOpenWarmTerminalHandoff(t *testing.T) {
	f := newHubFixture(t)
	f.h.stream = func(context.Context, string, func([]publicCollabRow)) error {
		return errViewerChatUnavailable
	}
	id, cancel := f.h.WarmOpening(f.scope, nil)
	if id == 0 {
		t.Fatal("nothing reserved")
	}
	t.Cleanup(cancel)
	f.h.mu.Lock()
	source := f.h.warm[id].taps[f.scope.Owner].source
	f.h.mu.Unlock()
	select {
	case <-source.done:
	case <-f.ctx.Done():
		t.Fatal("expected the mock socket to terminate")
	}
	tap, leave, ok := f.h.resumeWindow(f.ctx, viewerHubKey{f.scope, f.scope.Owner}, viewerCursor{}, id)
	if !ok {
		t.Fatal("could not consume the terminal result")
	}
	t.Cleanup(leave)
	if tap.source != source || f.read(t, tap).Terminal != viewerTerminalRestricted {
		t.Fatal("the window retried instead of using the terminal result")
	}
}
