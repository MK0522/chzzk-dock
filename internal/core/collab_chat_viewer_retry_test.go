package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestViewerRecoverySingleRetryPreservesHistoryAndMultiplicity(t *testing.T) {
	f := newHubFixture(t)
	f.h.backoff = []time.Duration{0}
	step := make(chan struct{})
	started := make(chan struct{})
	var calls atomic.Int32
	base := publicCollabRow{Text: "repeat", Channel: f.scope.Owner, viewerAuthor: strings.Repeat("b", 32), SentAt: 1000}
	f.h.stream = func(ctx context.Context, c string, emit func([]publicCollabRow)) error {
		if calls.Add(1) == 1 {
			emit([]publicCollabRow{base, base})
			select {
			case <-step:
				return errViewerChatTransient
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		old := base
		old.History = true
		other := old
		other.viewerAuthor = strings.Repeat("d", 32)
		missing := old
		missing.viewerAuthor = ""
		later := old
		later.SentAt++
		// Three identical replay rows versus two existing originals: keep one.
		emit([]publicCollabRow{old, old, old, other, missing, later})
		emit([]publicCollabRow{base})
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	a, _ := f.sub(t, f.scope.Owner)
	first := f.read(t, a)
	if len(first.Rows) != 2 {
		t.Fatal(first)
	}
	b, _ := f.sub(t, f.scope.Owner)
	if initial := f.read(t, b); len(initial.Rows) != 2 || !initial.Rows[0].History {
		t.Fatal(initial)
	}
	close(step)
	select {
	case <-started:
	case <-f.ctx.Done():
		t.Fatal("retry not made")
	}
	for _, tap := range []*viewerTap{a, b} {
		rows := f.read(t, tap).Rows
		for len(rows) < 5 {
			rows = append(rows, f.read(t, tap).Rows...)
		}
		if len(rows) != 5 || !rows[0].History || rows[0].viewerAuthor != base.viewerAuthor || rows[1].viewerAuthor == base.viewerAuthor || rows[2].viewerAuthor != "" || rows[3].SentAt != 1001 || rows[4].History {
			t.Fatal(rows)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("retry duplicated per window", calls.Load())
	}
}
func TestViewerRecoveryRetryBudgetAndHardRevoke(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		want  string
		tries int32
	}{
		{"malformed", errViewerChatProtocol, viewerTerminalUnavailable, 1},
		{"unknown", errors.New("unclassified upstream"), viewerTerminalUnavailable, 1},
		{"restricted", errViewerChatUnavailable, viewerTerminalRestricted, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHubFixture(t)
			f.h.backoff = []time.Duration{0, 0, 0}
			var count atomic.Int32
			f.h.stream = func(ctx context.Context, c string, emit func([]publicCollabRow)) error {
				if count.Add(1) == 1 {
					emit([]publicCollabRow{{Text: "previous", Channel: c}})
				}
				return tc.err
			}
			tap, _ := f.sub(t, f.scope.Owner)
			select {
			case <-tap.source.done:
			case <-f.ctx.Done():
				t.Fatal("no terminal")
			}
			got := f.read(t, tap)
			if tc.want == viewerTerminalUnavailable {
				if len(got.Rows) != 1 || got.Rows[0].Text != "previous" {
					t.Fatal("cleared previous", got)
				}
				got = f.read(t, tap)
			} else if len(tap.source.recent) != 0 {
				t.Fatal("restricted cache retained")
			}
			if got.Terminal != tc.want || count.Load() != tc.tries {
				t.Fatal(got, count.Load())
			}
		})
	}
}
func TestViewerRecoveryCancelDuringRetryWait(t *testing.T) {
	f := newHubFixture(t)
	f.h.backoff = []time.Duration{time.Hour}
	attempt := make(chan struct{})
	f.h.stream = func(ctx context.Context, c string, emit func([]publicCollabRow)) error {
		close(attempt)
		return errViewerChatTransient
	}
	tap, leave := f.sub(t, f.scope.Owner)
	<-attempt
	leave()
	select {
	case <-tap.source.done:
	case <-f.ctx.Done():
		t.Fatal("retry leaked")
	}
}
func TestViewerRecoveryIPCResumeSameSourceNoReplay(t *testing.T) {
	f := newHubFixture(t)
	a, _ := f.sub(t, f.scope.Owner)
	s := f.source(t)
	s.emit([]publicCollabRow{{Text: "old"}})
	_ = f.read(t, a)
	oldCursor := viewerCursor{Run: a.source.id, Seq: a.cursor}
	s.emit([]publicCollabRow{{Text: "new"}})
	b, leave, ok := f.h.resume(f.ctx, viewerHubKey{f.scope, f.scope.Owner}, oldCursor)
	if !ok {
		t.Fatal("resume")
	}
	defer leave()
	p := f.read(t, b)
	if len(p.Rows) != 1 || p.Rows[0].Text != "new" || p.Rows[0].History {
		t.Fatal(p)
	}
}
func TestViewerRecoveryIPCSessionChangeNoFalseHardOrDuplicate(t *testing.T) {
	c := viewerLocalResume{}
	var got []publicCollabRow
	emit := func(rows []publicCollabRow) { got = append(got, rows...) }
	original := publicCollabRow{Text: "hi", SentAt: 10}
	old := original
	old.History = true
	c.apply(viewerWirePacket{viewerCursor: viewerCursor{1, 1}, Rows: []publicCollabRow{original}, Authors: []string{"opaque-a"}}, emit)
	c.apply(viewerWirePacket{viewerCursor: viewerCursor{2, 3}, Rows: []publicCollabRow{old, old, old}, Authors: []string{"opaque-a", "opaque-b", ""}}, emit)
	if len(got) != 3 || got[1].viewerAuthor != "opaque-b" || got[2].viewerAuthor != "" {
		t.Fatal(got)
	}
	sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(viewerWirePacket{viewerCursor: viewerCursor{2, 4}})
	}))
	defer sv.Close()
	err := readViewerPackets(context.Background(), sv.URL, CollabViewerScope{"fixture", 1}, "guest", &c, func(rows []publicCollabRow, offline, retrying bool, _ viewerHistoryState) { emit(rows) })
	if err == nil || errors.Is(err, errViewerChatUnavailable) || errors.Is(err, errViewerTerminalUnavailable) {
		t.Fatal("ordinary IPC EOF became browser fallback", err)
	}
}

func TestViewerChatOfflineRetainsAndRecovers(t *testing.T) {
	f := newHubFixture(t)
	f.h.offlineDelay = func(string, bool) time.Duration { return 30 * time.Millisecond }
	toOffline := make(chan struct{})
	resumeLive := make(chan struct{})
	var attempts atomic.Int32
	base := publicCollabRow{Text: "prior", Channel: f.scope.Owner, SentAt: 100, viewerAuthor: strings.Repeat("e", 32)}
	f.h.stream = func(ctx context.Context, _ string, emit func([]publicCollabRow)) error {
		if attempts.Add(1) == 1 {
			emit([]publicCollabRow{base})
			select {
			case <-toOffline:
				return errViewerChatOffline
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		select {
		case <-resumeLive:
			emit(nil)
			replay := base
			replay.History = true
			emit([]publicCollabRow{replay, {Text: "resumed", Channel: f.scope.Owner, SentAt: 200}})
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	a, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, a); p.Offline || len(p.Rows) != 1 || p.Rows[0].Text != "prior" {
		t.Fatalf("initial: %+v", p)
	}
	close(toOffline)
	if p := f.read(t, a); !p.Offline || len(p.Rows) != 0 || p.Terminal != "" {
		t.Fatalf("offline transition: %+v", p)
	}
	b, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, b); !p.Offline || len(p.Rows) != 1 || !p.Rows[0].History || p.Rows[0].Text != "prior" {
		t.Fatalf("offline subscriber snapshot: %+v", p)
	}
	close(resumeLive)
	for _, tap := range []*viewerTap{a, b} {
		p := f.read(t, tap)
		if p.Offline || p.Terminal != "" {
			t.Fatalf("ready transition: %+v", p)
		}
		if len(p.Rows) == 0 {
			p = f.read(t, tap)
		}
		if len(p.Rows) != 1 || p.Rows[0].Text != "resumed" {
			t.Fatalf("resumed history dedupe: %+v", p)
		}
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("two subscribers used %d upstream attempts", got)
	}
}

func TestViewerChatOfflineStopsWhenLastWindowCloses(t *testing.T) {
	f := newHubFixture(t)
	f.h.offlineDelay = func(string, bool) time.Duration { return time.Hour }
	var attempts atomic.Int32
	f.h.stream = func(context.Context, string, func([]publicCollabRow)) error {
		attempts.Add(1)
		return errViewerChatOffline
	}
	a, leave := f.sub(t, f.scope.Owner)
	if p := f.read(t, a); !p.Offline || p.Terminal != "" || len(p.Rows) != 0 {
		t.Fatalf("initial offline: %+v", p)
	}
	if got := len(f.h.slots); got != 0 {
		t.Fatalf("offline channel held %d connection slots", got)
	}
	leave()
	select {
	case <-a.source.done:
	case <-f.ctx.Done():
		t.Fatal("offline recheck did not cancel")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("unexpected attempts: %d", got)
	}
}

func TestViewerChatRetryingRetainsThenRecovers(t *testing.T) {
	f := newHubFixture(t)
	f.h.backoff = []time.Duration{0, 0, 10 * time.Millisecond}
	fail := make(chan struct{})
	resume := make(chan struct{})
	var attempts atomic.Int32
	f.h.stream = func(ctx context.Context, c string, emit func([]publicCollabRow)) error {
		switch attempts.Add(1) {
		case 1:
			emit([]publicCollabRow{{Text: "prior", Channel: c}})
			select {
			case <-fail:
			case <-ctx.Done():
				return ctx.Err()
			}
		case 4:
			select {
			case <-resume:
				emit(nil)
			case <-ctx.Done():
				return ctx.Err()
			}
			<-ctx.Done()
			return ctx.Err()
		}
		return errViewerChatTransient
	}
	a, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, a); p.Retrying || len(p.Rows) != 1 {
		t.Fatalf("first row: %+v", p)
	}
	close(fail)
	if p := f.read(t, a); !p.Retrying || p.Offline || p.Terminal != "" {
		t.Fatalf("transient failure: %+v", p)
	}
	b, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, b); !p.Retrying || p.Terminal != "" || len(p.Rows) != 1 || p.Rows[0].Text != "prior" {
		t.Fatalf("retrying subscriber snapshot: %+v", p)
	}
	close(resume)
	for _, tap := range []*viewerTap{a, b} {
		if p := f.read(t, tap); p.Offline || p.Retrying || p.Terminal != "" {
			t.Fatalf("empty readiness did not recover: %+v", p)
		}
	}
	if got := attempts.Load(); got != 4 {
		t.Fatalf("two subscribers used %d upstream attempts", got)
	}
}

func TestViewerChatRateLimitPausesOtherStarts(t *testing.T) {
	f := newHubFixture(t)
	f.h.stream = func(context.Context, string, func([]publicCollabRow)) error {
		return errViewerChatRateLimited
	}
	a, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, a); !p.Retrying || p.Offline || p.Terminal != "" {
		t.Fatalf("rate-limit state: %+v", p)
	}
	if d := time.Until(time.Unix(0, f.h.rateLimitedUntil.Load())); d < 29*time.Second {
		t.Fatalf("no shared cooldown: %s", d)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	sawCooldown := false
	if release, ok := f.h.startSlot(ctx, strings.Repeat("c", 32), func() { sawCooldown = true }); ok {
		release()
		t.Fatal("another channel started during rate limit")
	}
	if !sawCooldown {
		t.Fatal("waiting channel did not get retrying state")
	}
	if len(f.h.slots) != 0 {
		t.Fatal("cooldown occupied a startup slot")
	}
}
