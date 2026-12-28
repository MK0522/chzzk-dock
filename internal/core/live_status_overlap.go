package core

import (
	"context"
	"sync"
	"time"
)

// LiveStatusReadKey scopes an in-flight anonymous live-status read so separate
// channels and account generations never share a response, even on switch-back.
type LiveStatusReadKey struct {
	Channel    string
	Account    string
	Generation uint64
}

type liveStatusRead[T any] struct {
	done   chan struct{}
	cancel context.CancelFunc
	users  int
	status *T
	err    error
}

// LiveStatusReadGroup coalesces overlapping reads for the same LiveStatusReadKey.
type LiveStatusReadGroup[T any] struct {
	mu     sync.Mutex
	active map[LiveStatusReadKey]*liveStatusRead[T]
}

const (
	liveStatusReadLimit   = 64
	liveStatusReadTimeout = 10 * time.Second // Same ceiling as the existing CHZZK HTTP client.
)

func (g *LiveStatusReadGroup[T]) Fetch(ctx context.Context, key LiveStatusReadKey, upstream func(context.Context, string) (*T, error)) (*T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	f := g.active[key]
	if f != nil {
		f.users++
	} else {
		// Preserve ordinary independent reads when too many distinct keys
		// are pending rather than adding a queue or throttling callers.
		if len(g.active) >= liveStatusReadLimit {
			g.mu.Unlock()
			return upstream(ctx, key.Channel)
		}
		if g.active == nil {
			g.active = make(map[LiveStatusReadKey]*liveStatusRead[T])
		}
		// The first waiter is not special. Only the shared deadline, or
		// the last waiter leaving, cancels this anonymous upstream GET.
		requestCtx, cancel := context.WithTimeout(context.Background(), liveStatusReadTimeout)
		f = &liveStatusRead[T]{done: make(chan struct{}), cancel: cancel, users: 1}
		g.active[key] = f
		go g.run(requestCtx, key, f, upstream)
	}
	g.mu.Unlock()

	defer g.leave(key, f)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.status == nil {
			return nil, f.err
		}
		status := *f.status
		return &status, f.err
	}
}

func (g *LiveStatusReadGroup[T]) run(ctx context.Context, key LiveStatusReadKey, f *liveStatusRead[T], upstream func(context.Context, string) (*T, error)) {
	defer f.cancel()
	status, err := upstream(ctx, key.Channel)
	g.mu.Lock()
	if g.active[key] == f {
		delete(g.active, key)
	}
	f.status, f.err = status, err
	close(f.done)
	g.mu.Unlock()
}

func (g *LiveStatusReadGroup[T]) leave(key LiveStatusReadKey, f *liveStatusRead[T]) {
	g.mu.Lock()
	f.users--
	abandoned := f.users == 0 && g.active[key] == f
	if abandoned {
		delete(g.active, key)
	}
	g.mu.Unlock()
	if abandoned {
		f.cancel()
	}
}
