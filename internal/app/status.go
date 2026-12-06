package app

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/zo-ll/trex/internal/rexapi"
)

// blockInfo is what the status line shows of one block: the program
// status records that its programs reported, by record ID, and the name
// of its program.
type blockInfo struct {
	states map[string]string
	// inView: the block is in the view and its state was read. An event
	// can make a blockInfo for a block out of the view, such as one that
	// is detached; the block is read when it enters the view.
	inView bool
	// changed holds the record IDs that events changed while a read of
	// the state is open, or nil.
	changed map[string]bool
	// program is the name of the program in the foreground, or "" before
	// the first read; reads is how many reads of it are due, and reading
	// tells that one is open.
	program string
	reads   int
	reading bool
}

// winMarks tells what happened in a window since the user was last in it.
type winMarks struct{ activity, bell bool }

func (a *app) block(id string) *blockInfo {
	b := a.blocks[id]
	if b == nil {
		b = &blockInfo{states: map[string]string{}, reads: nameReads}
		a.blocks[id] = b
	}
	return b
}

// handleStatusEvent applies a terminal's block event to the status line.
// It redraws only when a mark changes: a program may report the same
// status again and again.
func (a *app) handleStatusEvent(be rexapi.BlockEvent) {
	switch be.Name {
	case "bell":
		a.markWindow(be.BlockID, func(m *winMarks) { m.bell = true })
	case "program_status_changed":
		var s rexapi.StatusChanged
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		b := a.block(be.BlockID)
		b.change(s.ID)
		states := b.states
		if old, ok := states[s.ID]; !ok || old != s.Record.State {
			states[s.ID] = s.Record.State
			a.dirty = true
		}
	case "program_status_removed":
		var s rexapi.StatusRemoved
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		b := a.block(be.BlockID)
		states := b.states
		for _, id := range s.IDs {
			b.change(id)
			if _, ok := states[id]; ok {
				delete(states, id)
				a.dirty = true
			}
		}
	}
}

// change notes that an event changed record id, if a read is open.
func (b *blockInfo) change(id string) {
	if b.changed != nil {
		b.changed[id] = true
	}
}

// markWindow sets a mark on the window of a block, unless the window is
// shown. It redraws only when the mark is new.
func (a *app) markWindow(blockID string, set func(*winMarks)) {
	for _, w := range a.view.Windows {
		if w.WindowID == a.view.ActiveWindowID {
			continue
		}
		for _, l := range w.Layers {
			for _, lf := range l.Layout.Leaves() {
				if lf.BlockID == blockID {
					m := a.marks[w.WindowID]
					set(&m)
					if m != a.marks[w.WindowID] {
						a.marks[w.WindowID] = m
						a.dirty = true
					}
					return
				}
			}
		}
	}
}

// trackView keeps status state for the view. It clears the marks of the
// shown window, and forgets windows and blocks that left. It reads the
// whole state of each block that enters the view, because events only
// report changes, and some came while the block was out of the view.
func (a *app) trackView(inView map[string]bool) {
	delete(a.marks, a.view.ActiveWindowID)
	for id := range a.marks {
		if !slices.ContainsFunc(a.view.Windows, func(w rexapi.Window) bool { return w.WindowID == id }) {
			delete(a.marks, id)
		}
	}
	for id := range a.blocks {
		if !inView[id] {
			delete(a.blocks, id)
		}
	}
	for id := range inView {
		if b := a.block(id); !b.inView {
			b.inView = true
			a.loadBlock(id)
		}
	}
	a.readNames() // now, so a new window does not show its ID for long
}

// loadBlock reads a block's program status. A block that is not a
// terminal has none, and the call fails.
func (a *app) loadBlock(id string) {
	a.blocks[id].changed = map[string]bool{}
	args := map[string]any{"session_id": a.sid, "block_id": id, "args": map[string]any{}}
	if a.sendHook != nil {
		a.sendHook(rexapi.TerminalCreator+".program_status", args)
		return
	}
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var s struct {
			Records []rexapi.StatusRecord `json:"records"`
		}
		err := c.Call(ctx, rexapi.TerminalCreator+".program_status", args, &s)
		return func() {
			if sid != a.sid {
				return
			}
			a.applyStatus(id, s.Records, err == nil)
		}
	})
}

// applyStatus ends a read of a block's status. If it worked, the records
// that the server read replace the block's records, except those that
// events changed after the read began: those events are newer.
func (a *app) applyStatus(id string, records []rexapi.StatusRecord, ok bool) {
	b := a.blocks[id]
	if b == nil {
		return
	}
	changed := b.changed
	b.changed = nil
	if !ok {
		return
	}
	states := map[string]string{}
	for _, r := range records {
		states[r.ID] = r.State
	}
	for rid := range changed {
		if s, ok := b.states[rid]; ok {
			states[rid] = s
		} else {
			delete(states, rid)
		}
	}
	b.states = states
	a.dirty = true
}

// programState returns the most urgent program status in window w:
// blocked (a program waits for the user), then working, or "".
func (a *app) programState(w *rexapi.Window) string {
	state := ""
	for _, l := range w.Layers {
		for _, lf := range l.Layout.Leaves() {
			if b := a.blocks[lf.BlockID]; b != nil {
				for _, s := range b.states {
					switch s {
					case "blocked":
						return s
					case "working":
						state = s
					}
				}
			}
		}
	}
	return state
}

// mark is a marker after a window's label on the status line.
type mark struct{ text, sgr string }

// windowMarks returns the markers after window w's label: its program
// status, then a bell (!) and activity (#) since the user was last there.
func (a *app) windowMarks(w *rexapi.Window) []mark {
	var ms []mark
	switch a.programState(w) {
	case "blocked":
		ms = append(ms, mark{"?", "\x1b[1;31m"})
	case "working":
		ms = append(ms, mark{"…", "\x1b[36m"})
	}
	m := a.marks[w.WindowID]
	if m.bell {
		ms = append(ms, mark{"!", "\x1b[1;33m"})
	}
	if m.activity {
		ms = append(ms, mark{"#", "\x1b[33m"})
	}
	return ms
}
