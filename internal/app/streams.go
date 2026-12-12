package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
)

// pendingOpen is a stream worker whose first stream is not open yet.
type pendingOpen struct {
	worker int
	cancel func()
}

// paneMsg comes from a stream worker. worker tells messages from a worker
// that was cancelled apart from those of the one that serves the pane now.
type paneMsg struct {
	blockID string
	worker  int
	opened  bool   // a new stream started; nonce is its channel nonce
	nonce   uint64 // copied by the stream goroutine, which owns the Stream
	cancel  func()
	data    []byte
	err     error
	snapErr error  // the worker could not collect the snapshot of its stream
	release func() // frees the snapshot budget of data, once handled
}

// openPane starts a stream worker for a block of the session that trex
// shows now. Tests see it as a send.
func (a *app) openPane(blockID string) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.workers++
	a.opening[blockID] = pendingOpen{worker: a.workers, cancel: cancel}
	if a.sendHook != nil {
		a.sendHook("data.connect", map[string]any{"block_id": blockID})
		return
	}
	go a.streamPane(ctx, cancel, a.sid, blockID, a.workers)
}

// streamPane opens a block's data stream and copies it to the main loop.
// When the stream drops, it opens a new one, which starts with a fresh
// snapshot; it stops when the stream ends for good or the pane goes away.
// sid is the session of the block: a.sid belongs to the main loop.
func (a *app) streamPane(ctx context.Context, cancel func(), sid, blockID string, worker int) {
	var mu sync.Mutex
	var cur *rexapi.Stream
	stop := func() {
		cancel()
		mu.Lock()
		defer mu.Unlock()
		if cur != nil {
			cur.Close()
		}
	}
	open := func() (*rexapi.Stream, error) {
		cctx, ccancel := context.WithTimeout(ctx, 5*time.Second)
		defer ccancel()
		var tk struct {
			Ticket string `json:"ticket"`
		}
		c := a.control()
		if err := c.Call(cctx, "data.connect", map[string]any{
			"session_id": sid, "block_id": blockID,
			"data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1",
		}, &tk); err != nil {
			return nil, err
		}
		s, err := c.OpenTerminal(cctx, tk.Ticket)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		cur = s
		mu.Unlock()
		a.dataCh <- paneMsg{blockID: blockID, worker: worker, opened: true, nonce: s.Nonce, cancel: stop}
		return s, nil
	}

	// Retry the first open too: during a reconnect, data.connect fails
	// until the control connection is back.
	s, err := reopen(ctx, open)
	for err == nil {
		var snapErr *snapshotError
		if err = a.collectSnapshot(ctx, s, blockID, worker); errors.As(err, &snapErr) {
			// The main loop stops this worker, and tries again with another.
			a.dataCh <- paneMsg{blockID: blockID, worker: worker, snapErr: snapErr.err}
			break
		}
		for err == nil {
			var b []byte
			if b, err = s.Read(ctx); err == nil {
				a.dataCh <- paneMsg{blockID: blockID, worker: worker, data: b}
			}
		}
		if ctx.Err() != nil || rexapi.Final(err) {
			break
		}
		s, err = reopen(ctx, open) // a new stream, with a fresh snapshot
	}
	cancel()
	a.dataCh <- paneMsg{blockID: blockID, worker: worker, err: err}
}

// snapStall is how long the snapshot at the start of a stream can make no
// progress: then trex stops the stream and tries again. A live terminal can be
// quiet as long as it likes.
const snapStall = 15 * time.Second

// snapshotError is a snapshot that a worker cannot collect: it does not come,
// it is not one, or it is too large.
type snapshotError struct{ err error }

func (e *snapshotError) Error() string { return e.err.Error() }

// collectSnapshot reads the snapshot at the start of stream s with the memory
// that the snapshot budget gives, and hands it to the main loop, with the live
// output that came with its end. The main loop frees the memory when it has
// the snapshot in a terminal. A snapshot that makes no progress for snapStall,
// also before its first byte, gives a snapshotError, as one that is not valid.
func (a *app) collectSnapshot(ctx context.Context, s *rexapi.Stream, blockID string, worker int) error {
	stall := a.snapStall
	if stall == 0 {
		stall = snapStall
	}
	h := a.snaps.begin(blockID)
	defer func() { a.snaps.end(h) }() // nil once the main loop has it
	var c pane.Collector
	reserve := func(n int) error { return a.snaps.reserve(ctx, h, n) }
	for {
		rctx, cancel := context.WithTimeout(ctx, stall)
		b, err := s.Read(rctx)
		stalled := rctx.Err() == context.DeadlineExceeded
		cancel()
		switch {
		case err == nil:
		case stalled && ctx.Err() == nil:
			return &snapshotError{fmt.Errorf("no progress for %v", stall)}
		default:
			return err
		}
		end, err := c.Add(b, reserve)
		switch {
		case err != nil && ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return &snapshotError{err}
		case end >= 0:
			held := h
			h = nil
			a.dataCh <- paneMsg{blockID: blockID, worker: worker, data: c.Bytes(), release: func() { a.snaps.end(held) }}
			return nil
		}
	}
}

// reopen retries open until it works, the block is gone (404), or ctx ends.
// It waits through a control reconnect, during which data.connect fails.
func reopen(ctx context.Context, open func() (*rexapi.Stream, error)) (*rexapi.Stream, error) {
	wait := 250 * time.Millisecond
	for {
		s, err := open()
		var rerr *rexapi.Error
		if err == nil || ctx.Err() != nil || (errors.As(err, &rerr) && rerr.Status == 404) {
			return s, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(2*wait, 5*time.Second)
	}
}

func (a *app) handlePane(m paneMsg) {
	if m.release != nil {
		defer m.release() // after Feed: the snapshot is in the terminal, or gone
	}
	po, pending := a.opening[m.blockID]
	pendingHere := pending && po.worker == m.worker
	p := a.panes[m.blockID]
	current := p != nil && p.Worker == m.worker
	if m.opened {
		if !pendingHere && !current {
			stopLater(m.cancel) // its block left the view, or its worker is stale
			return
		}
		delete(a.opening, m.blockID)
		if p != nil { // a reopen: the new stream replaces the terminal
			p.Cancel = nil // the worker lives on in the new pane
			p.Close()
		}
		np := pane.New(m.blockID, m.nonce, m.cancel)
		np.Worker = m.worker
		a.panes[m.blockID] = np
		a.relayout() // send this pane's size now that it exists
		return
	}
	if m.err != nil {
		if current {
			// The stream ended for good. If the block is still there, the
			// next view opens its pane again.
			p.Close()
			delete(a.panes, m.blockID)
			delete(a.owned, m.blockID)
			a.dirty = true
		}
		if pendingHere {
			delete(a.opening, m.blockID)
			if a.ctx.Err() == nil {
				a.msg = "stream: " + m.err.Error()
				a.dirty = true
			}
		}
		return
	}
	if !current {
		return // data from a cancelled worker
	}
	if m.snapErr != nil {
		p.FailSnapshot(m.snapErr)
		a.snapshotFailed(m.blockID, p)
		return
	}
	// Every block streams, but only a placed pane, a new mark or a notice
	// changes the screen; output in hidden panes must not redraw it.
	wasReady := p.Ready()
	output, err := p.Feed(m.data)
	if err != nil {
		a.snapshotFailed(m.blockID, p)
	}
	if !wasReady && p.Ready() {
		delete(a.snapFails, m.blockID)
	}
	if output {
		a.markWindow(m.blockID, func(w winMarks) winMarks { w.activity = true; return w })
	}
	if _, shown := a.placedBlock(m.blockID); shown {
		a.dirty = true
		// The user waits for a pane to appear, and for the answer to a key.
		answer := a.typed && output && m.blockID == a.focusedBlock()
		if answer || !wasReady && p.Ready() {
			a.urgent = true
		}
		if answer {
			a.typed = false
		}
	}
}
