package app

import (
	"context"
	"slices"
	"sync"
)

// snapBudgetBytes is the memory that the snapshots of all panes can hold while
// trex collects them, from the first byte until the main loop has them in a
// terminal. The largest snapshot that we measured, a full scrollback with a
// different color in each cell, has 26 MiB; most have less than 1 MiB. So the
// budget holds two of the largest at a time. One collection can always go on
// (see snapBudget), up to the 256 MiB limit of one snapshot, so all snapshots
// together hold at most the budget and one snapshot.
const snapBudgetBytes = 64 << 20

// snapBudget shares the memory of the snapshots that the stream workers
// collect at the same time: on the first open, after a drop, a retry or a
// reconnect. A worker reserves each growth of its buffer before it reads on;
// while the budget is full, it waits, and its stream waits on the server.
//
// The collection that began first may always reserve, so the snapshots that
// wait for it cannot keep it from its end, which frees its memory. Among the
// others, those of visible panes come first; a hidden pane gets the memory
// that they do not need. The methods do nothing on a nil budget.
type snapBudget struct {
	mu      sync.Mutex
	limit   int
	used    int
	active  []*snapHold // the collections, in the order that they began
	waiting map[*snapHold]bool
	visible map[string]bool // the blocks on the screen
	changed chan struct{}   // closed when a waiter can have a chance
}

// snapHold is the memory of one collection.
type snapHold struct {
	block string
	held  int
}

func newSnapBudget(limit int) *snapBudget {
	return &snapBudget{limit: limit, waiting: map[*snapHold]bool{}, changed: make(chan struct{})}
}

// wake tells the waiters to look again. Call it with b.mu held.
func (b *snapBudget) wake() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// begin starts a collection for block.
func (b *snapBudget) begin(block string) *snapHold {
	h := &snapHold{block: block}
	if b == nil {
		return h
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active = append(b.active, h)
	return h
}

// end frees the memory of a collection, after its end or when it stops.
func (b *snapBudget) end(h *snapHold) {
	if b == nil || h == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= h.held
	h.held = 0
	if i := slices.Index(b.active, h); i >= 0 {
		b.active = slices.Delete(b.active, i, i+1)
	}
	b.wake()
}

// reserve gives h n more bytes, and waits while it cannot. It returns ctx's
// error if ctx ends first.
func (b *snapBudget) reserve(ctx context.Context, h *snapHold, n int) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for {
		if b.mayReserve(h, n) {
			if b.waiting[h] {
				delete(b.waiting, h)
				b.wake() // a hidden pane may have waited for this one
			}
			b.used += n
			h.held += n
			return nil
		}
		b.waiting[h] = true
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
			b.mu.Lock()
		case <-ctx.Done():
			b.mu.Lock()
			delete(b.waiting, h)
			b.wake() // a hidden pane may wait for this visible one
			return ctx.Err()
		}
	}
}

// unreserve gives back n bytes of h before its end.
func (b *snapBudget) unreserve(h *snapHold, n int) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n = min(n, h.held)
	b.used -= n
	h.held -= n
	b.wake()
}

// mayReserve reports whether h can have n bytes now. Call it with b.mu held.
func (b *snapBudget) mayReserve(h *snapHold, n int) bool {
	if len(b.active) > 0 && b.active[0] == h {
		return true // the oldest collection must reach its end
	}
	if b.used+n > b.limit {
		return false
	}
	if b.visible[h.block] {
		return true
	}
	for w := range b.waiting {
		if w != h && b.visible[w.block] {
			return false // a visible pane waits for this memory
		}
	}
	return true
}

// setVisible tells the budget which blocks are on the screen.
func (b *snapBudget) setVisible(blocks map[string]bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.visible = blocks
	b.wake()
}

// inUse returns the bytes that the collections hold, and how many there are.
func (b *snapBudget) inUse() (bytes, collections int) {
	if b == nil {
		return 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, len(b.active)
}
