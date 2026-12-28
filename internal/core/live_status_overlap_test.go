package core

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

type testLiveStatus struct {
	Status              string
	IsLive              bool
	ConcurrentUserCount int
}

type liveStatusOverlapTestResult struct {
	status *testLiveStatus
	err    error
}

func receiveLiveStatusOverlapTest[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for overlapping live-status test")
		var zero T
		return zero
	}
}

func waitLiveStatusOverlapUsers[T any](t *testing.T, g *LiveStatusReadGroup[T], key LiveStatusReadKey, users int) *liveStatusRead[T] {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		g.mu.Lock()
		f := g.active[key]
		match := (f != nil && f.users == users) || (f == nil && users == 0)
		g.mu.Unlock()
		if match {
			return f
		}
		runtime.Gosched()
	}
	t.Fatalf("did not reach %d users for key %+v", users, key)
	return nil
}

func TestLiveStatusOverlapConcurrentAndNoCompletedReuse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	leader, cancelLeader := context.WithCancel(ctx)
	defer cancelLeader()
	var g LiveStatusReadGroup[testLiveStatus]
	var calls atomic.Int32
	k := LiveStatusReadKey{Channel: "channel", Account: "account", Generation: 1}
	started, release := make(chan context.Context, 3), make(chan struct{})
	upstream := func(ctx context.Context, channel string) (*testLiveStatus, error) {
		calls.Add(1)
		started <- ctx
		select {
		case <-release:
			return &testLiveStatus{Status: "OPEN", IsLive: true, ConcurrentUserCount: 33}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ask := func(ctx context.Context) <-chan liveStatusOverlapTestResult {
		result := make(chan liveStatusOverlapTestResult, 1)
		go func() {
			value, err := g.Fetch(ctx, k, upstream)
			result <- liveStatusOverlapTestResult{value, err}
		}()
		return result
	}
	first := ask(leader)
	shared := receiveLiveStatusOverlapTest(t, started)
	second, third := ask(ctx), ask(ctx)
	waitLiveStatusOverlapUsers(t, &g, k, 3)
	cancelLeader()
	if got := receiveLiveStatusOverlapTest(t, first); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("leader error = %v", got.err)
	}
	if shared.Err() != nil || calls.Load() != 1 {
		t.Fatalf("leader cancellation cancelled the others or did not share: %v, %d reads", shared.Err(), calls.Load())
	}
	close(release)
	a, b := receiveLiveStatusOverlapTest(t, second), receiveLiveStatusOverlapTest(t, third)
	if a.err != nil || b.err != nil || a.status == nil || b.status == nil || *a.status != *b.status || a.status == b.status || b.status.ConcurrentUserCount != 33 {
		t.Fatalf("expected equal independent responses: %+v %+v", a, b)
	}
	if _, err := g.Fetch(ctx, k, upstream); err != nil || calls.Load() != 2 {
		t.Fatalf("later read did not get a new upstream request: %v, calls=%d", err, calls.Load())
	}
	waitLiveStatusOverlapUsers(t, &g, k, 0)
}

func TestLiveStatusOverlapLastCancelDoesNotPoisonReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	firstCtx, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()
	var g LiveStatusReadGroup[testLiveStatus]
	k := LiveStatusReadKey{Channel: "channel", Account: "account", Generation: 1}
	seenCancel, releaseOld := make(chan struct{}), make(chan struct{})
	oldErr := make(chan error, 1)
	go func() {
		_, err := g.Fetch(firstCtx, k, func(ctx context.Context, _ string) (*testLiveStatus, error) {
			<-ctx.Done()
			close(seenCancel)
			<-releaseOld
			return nil, ctx.Err()
		})
		oldErr <- err
	}()
	old := waitLiveStatusOverlapUsers(t, &g, k, 1)
	cancelFirst()
	if err := receiveLiveStatusOverlapTest(t, oldErr); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	receiveLiveStatusOverlapTest(t, seenCancel)
	releaseNew := make(chan struct{})
	newResult := make(chan liveStatusOverlapTestResult, 1)
	go func() {
		status, err := g.Fetch(ctx, k, func(ctx context.Context, _ string) (*testLiveStatus, error) {
			select {
			case <-releaseNew:
				return &testLiveStatus{Status: "CLOSED"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		newResult <- liveStatusOverlapTestResult{status, err}
	}()
	replacement := waitLiveStatusOverlapUsers(t, &g, k, 1)
	if replacement == old {
		t.Fatal("new caller joined an abandoned request")
	}
	close(releaseOld)
	receiveLiveStatusOverlapTest(t, old.done)
	if waitLiveStatusOverlapUsers(t, &g, k, 1) != replacement {
		t.Fatal("old response displaced the replacement")
	}
	close(releaseNew)
	if got := receiveLiveStatusOverlapTest(t, newResult); got.err != nil || got.status == nil || got.status.Status != "CLOSED" {
		t.Fatalf("replacement response: %+v", got)
	}
}

func TestLiveStatusOverlapSeparatesTargetsAndGenerations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var g LiveStatusReadGroup[testLiveStatus]
	release, started := make(chan struct{}), make(chan string, 4)
	keys := []LiveStatusReadKey{
		{Channel: "channelA", Account: "accountA", Generation: 1},
		{Channel: "channelB", Account: "accountA", Generation: 1},
		{Channel: "channelA", Account: "accountA", Generation: 2},
		{Channel: "channelA", Account: "accountB", Generation: 2},
	}
	var calls atomic.Int32
	results := make(chan error, len(keys))
	boom := errors.New("temporary read error")
	upstream := func(ctx context.Context, channel string) (*testLiveStatus, error) {
		calls.Add(1)
		started <- channel
		select {
		case <-release:
			return nil, boom
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	for _, key := range keys {
		go func() {
			_, err := g.Fetch(ctx, key, upstream)
			results <- err
		}()
	}
	for range keys {
		receiveLiveStatusOverlapTest(t, started)
	}
	close(release)
	for range keys {
		if err := receiveLiveStatusOverlapTest(t, results); !errors.Is(err, boom) {
			t.Fatal(err)
		}
	}
	done, cancelDone := context.WithCancel(ctx)
	cancelDone()
	if _, err := g.Fetch(done, keys[0], upstream); !errors.Is(err, context.Canceled) || calls.Load() != int32(len(keys)) {
		t.Fatalf("pre-cancelled read contacted upstream: %v, %d", err, calls.Load())
	}
	if _, err := g.Fetch(ctx, keys[0], upstream); !errors.Is(err, boom) || calls.Load() != int32(len(keys)+1) {
		t.Fatalf("previous failure affected a new request: %v, %d", err, calls.Load())
	}
}
