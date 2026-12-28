package core

import "strings"

const (
	collabViewerStepsPerNotify = 8
	// Keep a batched Eval reasonably sized. A single large presentation
	// keeps its original standalone Eval rather than truncating the payload.
	collabViewerEvalBudget = 256 << 10
)

// Preserve FIFO order and bound a Win32 notify turn even when the transport
// delivers a packet larger than collabMaxBatch. Only one remainder is retained.
type collabViewerNotifyDrain struct {
	remainder collabViewerUpdate
}

func (d *collabViewerNotifyDrain) drain(updates <-chan collabViewerUpdate, apply func(collabViewerUpdate, bool)) bool {
	// Never wait for a batch to fill or pull a packet that arrives mid-turn.
	ready := len(updates)
	for step := 0; step < collabViewerStepsPerNotify; step++ {
		update := d.remainder
		if len(update.rows) == 0 {
			if ready == 0 {
				break
			}
			select {
			case next, open := <-updates:
				if !open {
					return false
				}
				update = next
				ready--
			default:
				return false
			}
		}
		final := update.unavailable || len(update.rows) <= collabMaxBatch
		if final {
			d.remainder = collabViewerUpdate{}
		} else {
			d.remainder = update
			d.remainder.rows = update.rows[collabMaxBatch:]
			update.rows = update.rows[:collabMaxBatch]
		}
		apply(update, final)
	}
	return len(d.remainder.rows) != 0 || len(updates) != 0
}

// Batch transport, not logical packets: retain each revision/sequence and its
// own pane, row and pending changes in generation order.
type collabViewerEvalBatch struct {
	eval    func(string)
	scripts [collabViewerStepsPerNotify]string
	n, size int
}

const collabViewerEvalTry = "try{"
const collabViewerEvalCatch = "}catch(_){ }"

func (b *collabViewerEvalBatch) add(script string) {
	if script == "" {
		return
	}
	size := len(collabViewerEvalTry) + len(script) + len(collabViewerEvalCatch)
	if b.n == len(b.scripts) || b.size+size > collabViewerEvalBudget {
		b.flush()
	}
	if size > collabViewerEvalBudget {
		b.eval(script)
		return
	}
	b.scripts[b.n] = script
	b.n++
	b.size += size
}

func (b *collabViewerEvalBatch) flush() {
	if b.n == 0 {
		return
	}
	if b.n == 1 {
		b.eval(b.scripts[0])
	} else {
		var body strings.Builder
		body.Grow(b.size)
		for _, script := range b.scripts[:b.n] {
			// Standalone Eval failures never prevented later packets. Keep
			// that isolation so later feeds can still request a resync.
			body.WriteString(collabViewerEvalTry)
			body.WriteString(script)
			body.WriteString(collabViewerEvalCatch)
		}
		b.eval(body.String())
	}
	clear(b.scripts[:b.n])
	b.n, b.size = 0, 0
}
