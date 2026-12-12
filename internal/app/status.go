package app

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// blockInfo is what trex knows about the programs of one block.
type blockInfo struct {
	// states holds the program status records that its programs reported,
	// by record ID.
	states map[string]rexapi.StatusRecord
	// inView: the block is in the view and its state was read. An event
	// can make a blockInfo for a block out of the view, such as one that
	// is detached; the block is read when it enters the view.
	inView bool
	// changed holds the record IDs that events changed while a read of
	// the state is open, or nil.
	changed map[string]bool
	// program and cwd are the name and the folder of the process in the
	// foreground, or "" if not known. processes counts their changes.
	program, cwd string
	processes    int
}

// winMarks tells what happened in a window since the user was last in it.
type winMarks struct{ activity, bell bool }

// block returns the state of a block of the shown session, and makes it if it
// is new.
func (a *app) block(id string) *blockInfo { return a.shownState().block(id) }

func (s *sessionState) block(id string) *blockInfo {
	b := s.blocks[id]
	if b == nil {
		b = &blockInfo{states: map[string]rexapi.StatusRecord{}}
		s.blocks[id] = b
	}
	return b
}

// handleStatusEvent applies a terminal's block event to the status line.
// It redraws only when a mark changes: a program may report the same
// status again and again.
func (a *app) handleStatusEvent(be rexapi.BlockEvent) {
	switch be.Name {
	case "bell":
		a.markWindow(be.BlockID, func(m winMarks) winMarks { m.bell = true; return m })
	case "desktop_notification":
		var n rexapi.Notification
		if json.Unmarshal(be.Payload, &n) == nil {
			a.notifyProgram(a.sid, be.BlockID, n)
		}
	case "process_changed":
		var p rexapi.ProcessChanged
		if json.Unmarshal(be.Payload, &p) == nil {
			a.setProcess(a.block(be.BlockID), p.Foreground)
		}
	case "program_status_changed":
		var s rexapi.StatusChanged
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		b := a.block(be.BlockID)
		reading := b.changed != nil
		b.change(s.ID)
		states := b.states
		old, ok := states[s.ID]
		if ok || !reading { // else it may be no change
			s.Record.ID = s.ID
			a.notifyStatus(a.sid, be.BlockID, old.State, s.Record)
		}
		states[s.ID] = s.Record
		// A program that is done again is news, also after the same state.
		news := s.Record.State == "done" || s.Record.State == "error"
		if !ok || old.State != s.Record.State || news {
			a.dirty = true
		}
		if w := a.view.Active(); news && w != nil && slices.Contains(w.Blocks(), be.BlockID) {
			a.saveVisits() // the user saw it, also if the terminal closes now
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

// handleOtherStatus keeps the program status of a block in session sid, which
// trex does not show, and tells the user about it.
func (a *app) handleOtherStatus(sid string, be rexapi.BlockEvent) {
	if s := a.sessions[sid]; s == nil || s.view == nil {
		a.refreshOthers() // the status line shows news only with the view
	}
	switch be.Name {
	case "desktop_notification":
		var n rexapi.Notification
		if json.Unmarshal(be.Payload, &n) == nil {
			a.notifyProgram(sid, be.BlockID, n)
		}
	case "program_status_changed":
		var s rexapi.StatusChanged
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		s.Record.ID = s.ID
		a.touch(sid, be.BlockID)
		st := a.session(sid)
		states := st.block(be.BlockID).states
		old, known := states[s.ID]
		states[s.ID] = s.Record
		// A program can report the same status again. A record that trex
		// does not know is news only if trex read the session: else it can
		// be the same state as before trex started.
		if known || st.loaded {
			a.notifyStatus(sid, be.BlockID, old.State, s.Record)
		}
	case "program_status_removed":
		var s rexapi.StatusRemoved
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		a.touch(sid, be.BlockID)
		if st := a.sessions[sid]; st != nil {
			if b := st.blocks[be.BlockID]; b != nil {
				for _, id := range s.IDs {
					delete(b.states, id)
				}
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
func (a *app) markWindow(blockID string, set func(winMarks) winMarks) {
	w := a.windowOf(blockID)
	if w == nil || w.WindowID == a.view.ActiveWindowID {
		return
	}
	marks := a.shownState().marks
	m := set(marks[w.WindowID])
	if m != marks[w.WindowID] {
		marks[w.WindowID] = m
		a.dirty = true
	}
}

// windowOf returns the window of the shown view with block id, or nil.
// Output asks for each chunk, so it looks in an index of the view.
func (a *app) windowOf(id string) *rexapi.Window {
	if a.view == nil {
		return nil
	}
	if a.blocksOf != a.view {
		a.indexBlocks(a.view) // the view changed without applyView, as in tests
	}
	if i, ok := a.blockWindow[id]; ok && i < len(a.view.Windows) {
		return &a.view.Windows[i]
	}
	return nil
}

// indexBlocks makes the index of windowOf for view v: the window of each
// block in all its layers, floating and minimized ones too.
func (a *app) indexBlocks(v *rexapi.View) {
	if a.blockWindow == nil {
		a.blockWindow = map[string]int{}
	}
	clear(a.blockWindow)
	for i := range v.Windows {
		for id := range v.Windows[i].EachBlock() {
			if _, ok := a.blockWindow[id]; !ok {
				a.blockWindow[id] = i
			}
		}
	}
	a.blocksOf = v
}

// trackView keeps status state for the view. It clears the marks of the
// shown window, and forgets windows and blocks that left. It reads the
// whole state of each block that enters the view, because events only
// report changes, and some came while the block was out of the view.
func (a *app) trackView(inView map[string]bool) {
	s := a.shownState()
	delete(s.marks, a.view.ActiveWindowID)
	a.seeNotified()
	if a.shown != a.view.ActiveWindowID {
		a.saveVisits() // of the window before the switch
		a.shown = a.view.ActiveWindowID
		a.visited[a.shown] = time.Now()
	}
	for id := range s.marks {
		if !slices.ContainsFunc(a.view.Windows, func(w rexapi.Window) bool { return w.WindowID == id }) {
			delete(s.marks, id)
		}
	}
	for id := range s.blocks {
		if !inView[id] {
			delete(s.blocks, id)
		}
	}
	for id := range inView {
		if b := s.block(id); !b.inView {
			b.inView = true
			a.loadBlock(id)
			a.loadProcess(id)
		}
	}
}

// loadBlock reads a block's program status. A block that is not a
// terminal has none, and the call fails.
func (a *app) loadBlock(id string) {
	a.shownState().blocks[id].changed = map[string]bool{}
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
	b := a.shownState().blocks[id]
	if b == nil {
		return
	}
	changed := b.changed
	b.changed = nil
	if !ok {
		return
	}
	states := map[string]rexapi.StatusRecord{}
	for _, r := range records {
		states[r.ID] = r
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

// urgency orders the program states: the higher, the more the user must know.
var urgency = map[string]int{"done": 1, "working": 2, "error": 3, "blocked": 4}

// programState returns the most urgent program status in window w: blocked (a
// program waits for the user), error, working, done, or "". An error and the
// end of some work are news, so they count only in a window that the user was
// not in since.
func (a *app) programState(w *rexapi.Window) string {
	return a.programStateIn(a.shownState(), a.view.ActiveWindowID, w)
}

// programStateIn is programState for window w of the session with state s.
// active is the window that the user sees in that session, or "".
func (a *app) programStateIn(s *sessionState, active string, w *rexapi.Window) string {
	state := ""
	for id := range w.EachBlock() {
		b := s.blocks[id]
		if b == nil {
			continue
		}
		for _, r := range b.states {
			news := r.State == "done" || r.State == "error"
			if news && (w.WindowID == active || !r.UpdatedAt.After(a.visited[w.WindowID])) {
				continue
			}
			if urgency[r.State] > urgency[state] {
				state = r.State
			}
		}
	}
	return state
}

// mark is a marker after a window's label on the status line.
type mark struct{ text, sgr string }

// windowMarks adds to ms the markers after window w's label: its program
// status, then a notification (●), a bell (!) and activity (#) since the user
// was last there.
func (a *app) windowMarks(ms []mark, w *rexapi.Window) []mark {
	switch a.programState(w) {
	case "blocked":
		ms = append(ms, mark{"?", "\x1b[1;31m"})
	case "error":
		ms = append(ms, mark{"✗", "\x1b[1;31m"})
	case "working":
		ms = append(ms, mark{"…", "\x1b[36m"})
	case "done":
		ms = append(ms, mark{"✓", "\x1b[1;32m"})
	}
	if a.notifiedIn(w) {
		ms = append(ms, newsMarks["notified"])
	}
	m := a.shownState().marks[w.WindowID]
	if m.bell {
		ms = append(ms, mark{"!", "\x1b[1;33m"})
	}
	if m.activity {
		ms = append(ms, mark{"#", "\x1b[33m"})
	}
	return ms
}
