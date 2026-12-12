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
//
// Once ctx ends, the worker gives the main loop nothing more: the main loop
// stopped it because the pane went away, or trex ends. The messages that it
// sends after its own end, such as that the block closed, still come.
func (a *app) streamPane(ctx context.Context, cancel func(), sid, blockID string, worker int) {
	a.liveWorkers.Add(1)
	defer a.liveWorkers.Add(-1)
	defer cancel() // after the last message, which needs ctx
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
	send := func(m paneMsg) bool { return a.deliver(ctx, m) }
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
		cur = s // before the message: the main loop's stop closes it
		mu.Unlock()
		if !send(paneMsg{blockID: blockID, worker: worker, opened: true, nonce: s.Nonce, cancel: stop}) {
			// The main loop stopped this worker before it knew the stream, so
			// it cannot close it: the worker does, and opens no other.
			s.Close()
			return nil, ctx.Err()
		}
		return s, nil
	}

	// Retry the first open too: during a reconnect, data.connect fails
	// until the control connection is back.
	s, err := reopen(ctx, open)
	for err == nil {
		var snapErr *snapshotError
		var restored <-chan struct{}
		var sent int // the output that the pane holds: first what came with FINISH
		if restored, sent, err = a.collectSnapshot(ctx, s, blockID, worker); errors.As(err, &snapErr) {
			// The main loop stops this worker, and tries again with another.
			send(paneMsg{blockID: blockID, worker: worker, snapErr: snapErr.err})
			break
		}
		// While the pane restores the history, it keeps the output for after
		// it: up to liveHold, then the output waits here, one message at
		// most, and on the server.
		for err == nil {
			var b []byte
			if b, err = s.Read(ctx); err != nil {
				break
			}
			if restored != nil {
				if sent += len(b); sent > liveHold {
					select {
					case <-restored:
					case <-ctx.Done():
						err = ctx.Err()
						continue
					}
				}
				select {
				case <-restored:
					restored = nil // no more limit
				default:
				}
			}
			if !send(paneMsg{blockID: blockID, worker: worker, data: b}) {
				err = ctx.Err()
			}
		}
		if ctx.Err() != nil || rexapi.Final(err) {
			break
		}
		s, err = reopen(ctx, open) // a new stream, with a fresh snapshot
	}
	send(paneMsg{blockID: blockID, worker: worker, err: err})
}

// deliver gives m to the main loop. It reports false, and gives nothing, once
// ctx ends.
func (a *app) deliver(ctx context.Context, m paneMsg) bool {
	if ctx.Err() != nil {
		return false // also when dataCh has room
	}
	select {
	case a.dataCh <- m:
		return true
	case <-ctx.Done():
		return false
	}
}

// releaseQueued frees the snapshot budget of the messages that the main loop
// will not handle, when trex ends: it waits up to limit for the workers to
// stop, and takes the messages that they left.
func (a *app) releaseQueued(limit time.Duration) {
	deadline := time.Now().Add(limit)
	for {
		select {
		case m := <-a.dataCh:
			if m.release != nil {
				m.release()
			}
			continue
		default:
		}
		if a.liveWorkers.Load() == 0 || time.Now().After(deadline) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// liveHold is the most output that a worker gives the main loop while the
// pane restores the history of its snapshot, with the output that came with
// the end of the snapshot. The pane keeps it until then; its buffer can have
// up to twice the room. The worker can hold one more message, of up to
// rexapi.MaxStreamMessage, until the restore ends.
const liveHold = 1 << 20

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
// the snapshot in a terminal.
//
// Before each read it reserves the largest message that a read can return,
// and gives it back after: a worker that waits for memory holds no message
// that the budget does not count. A snapshot that brings no new byte for
// snapStall, also before its first one, gives a snapshotError, as one that is
// not valid. Empty messages are no progress; the time that the worker waits
// for memory does not count.
//
// It returns a channel that closes when the main loop has the snapshot, with
// all its history, in the terminal of the pane, or dropped it; and the bytes of
// output that came with the end of the snapshot.
func (a *app) collectSnapshot(ctx context.Context, s *rexapi.Stream, blockID string, worker int) (<-chan struct{}, int, error) {
	stall := a.snapStall
	if stall == 0 {
		stall = snapStall
	}
	h := a.snaps.begin(blockID)
	defer func() { a.snaps.end(h) }() // nil once the main loop has it
	var c pane.Collector
	deadline := time.Now().Add(stall)
	reserve := func(n int) error {
		start := time.Now()
		err := a.snaps.reserve(ctx, h, n)
		deadline = deadline.Add(time.Since(start))
		return err
	}
	for {
		if err := reserve(rexapi.MaxStreamMessage); err != nil {
			return nil, 0, err
		}
		rctx, cancel := context.WithDeadline(ctx, deadline)
		b, err := s.Read(rctx)
		stalled := rctx.Err() == context.DeadlineExceeded
		cancel()
		switch {
		case err == nil:
		case stalled && ctx.Err() == nil:
			return nil, 0, &snapshotError{fmt.Errorf("no progress for %v", stall)}
		default:
			return nil, 0, err
		}
		end, err := c.Add(b, reserve)
		a.snaps.unreserve(h, rexapi.MaxStreamMessage)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, 0, ctx.Err()
		case err != nil:
			return nil, 0, &snapshotError{err}
		case end >= 0:
			held, restored := h, make(chan struct{})
			release := func() { a.snaps.end(held); close(restored) } // the main loop calls it once
			if !a.deliver(ctx, paneMsg{blockID: blockID, worker: worker, data: c.Bytes(), release: release}) {
				return nil, 0, ctx.Err() // the deferred end frees the memory
			}
			h = nil // the main loop frees it now
			return restored, len(c.Bytes()) - end, nil
		case len(b) > 0:
			deadline = time.Now().Add(stall)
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
	release := m.release // nil once a restore owns the snapshot
	defer func() {
		if release != nil {
			release() // after Feed: the snapshot is in the terminal, or gone
		}
	}()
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
		switch {
		case p.Restoring():
			// The decoder reads the snapshot until the restore ends.
			if release != nil {
				p.WhenRestored(release)
				release = nil
			}
			a.startRestore(m.blockID)
		case p.Failed() == nil:
			delete(a.snapFails, m.blockID) // all of a small snapshot is there
		}
	}
	if output {
		a.markWindow(m.blockID, func(w winMarks) winMarks { w.activity = true; return w })
	}
	a.paneOutput(m.blockID, output, !wasReady && p.Ready())
}

// paneOutput asks for the frame that the output of pane id needs, if it is on the
// screen: at once for the answer to a key, or a pane that appears.
func (a *app) paneOutput(id string, output, appeared bool) {
	if _, shown := a.placedBlock(id); shown {
		a.dirty = true
		// The user waits for a pane to appear, and for the answer to a key.
		answer := a.typed && output && id == a.focusedBlock()
		if answer || appeared {
			a.urgent = true
		}
		if answer {
			a.typed = false
		}
	}
}
