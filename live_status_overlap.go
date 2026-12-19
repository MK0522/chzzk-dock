package main

import (
	"context"
	"sync"
	"time"
)

// Only the fixed anonymous CHZZK live-status GET uses this group. Separate
// channels and account generations never share a response, even on switch-back.
type liveStatusReadKey struct {
	channel, account string
	generation       uint64
}

type liveStatusRead struct {
	done   chan struct{}
	cancel context.CancelFunc
	users  int
	status *CleanLiveStatus
	err    error
}

type liveStatusReadGroup struct {
	mu     sync.Mutex
	active map[liveStatusReadKey]*liveStatusRead
}

var displayLiveStatusReads liveStatusReadGroup

const (
	liveStatusReadLimit   = 64
	liveStatusReadTimeout = 10 * time.Second // Same ceiling as the existing CHZZK HTTP client.
)

func fetchLiveStatusForDisplay(ctx context.Context, channel string) (*CleanLiveStatus, error) {
	account, generation := dockAccountSnapshot()
	return displayLiveStatusReads.fetch(ctx, liveStatusReadKey{channel, account, generation}, fetchLiveStatusWithCtx)
}

func (g *liveStatusReadGroup) fetch(ctx context.Context, key liveStatusReadKey, upstream func(context.Context, string) (*CleanLiveStatus, error)) (*CleanLiveStatus, error) {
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
			return upstream(ctx, key.channel)
		}
		if g.active == nil {
			g.active = make(map[liveStatusReadKey]*liveStatusRead)
		}
		// The first waiter is not special. Only the shared deadline, or
		// the last waiter leaving, cancels this anonymous upstream GET.
		requestCtx, cancel := context.WithTimeout(context.Background(), liveStatusReadTimeout)
		f = &liveStatusRead{done: make(chan struct{}), cancel: cancel, users: 1}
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

func (g *liveStatusReadGroup) run(ctx context.Context, key liveStatusReadKey, f *liveStatusRead, upstream func(context.Context, string) (*CleanLiveStatus, error)) {
	defer f.cancel()
	status, err := upstream(ctx, key.channel)
	g.mu.Lock()
	if g.active[key] == f {
		delete(g.active, key)
	}
	f.status, f.err = status, err
	close(f.done)
	g.mu.Unlock()
}

func (g *liveStatusReadGroup) leave(key liveStatusReadKey, f *liveStatusRead) {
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
