package app

import (
	"context"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The program status of the sessions that trex does not show comes from
// their events. Events tell only changes, so before trex shows the marks of
// those sessions, or looks for a pane that waits, it reads the status of
// their blocks once. Events keep it current after that.

// openRead is what events change while a read of other sessions is open.
type openRead struct {
	touched map[string]map[string]bool // blocks with newer status, by session
	gone    map[string]bool            // sessions that ended
	then    []func()                   // to run when the read ends
}

// sessionRead is what readSession read of one session.
type sessionRead struct {
	view    *rexapi.View
	records map[string][]rexapi.StatusRecord // by block
}

// readOthers reads the views and the program status of the sessions that trex
// does not show, where trex has no current copy, and then runs then on the
// main loop. When a read is open already, then waits for it.
func (a *app) readOthers(then func()) {
	if a.c == nil { // tests without a server
		then()
		return
	}
	if a.reading != nil {
		a.reading.then = append(a.reading.then, then)
		return
	}
	a.reading = &openRead{touched: map[string]map[string]bool{}, gone: map[string]bool{}, then: []func(){then}}
	shown := a.sid
	current := map[string]bool{}
	for sid, s := range a.sessions {
		current[sid] = s.loaded && s.view != nil && s.view.Revision >= s.revision
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var list struct {
			Sessions []sessionItem `json:"sessions"`
		}
		err := c.Call(ctx, "session.list", map[string]any{}, &list)
		got := map[string]sessionRead{}
		for _, s := range list.Sessions {
			if s.ID != shown && !current[s.ID] {
				if r := readSession(ctx, c, s.ID); r.view != nil {
					got[s.ID] = r
				}
			}
		}
		return func() {
			if err == nil {
				a.order = a.order[:0]
				for _, s := range list.Sessions {
					a.order = append(a.order, s.ID)
				}
			}
			for sid, r := range got {
				a.applySession(sid, r)
			}
			fs := a.reading.then
			a.reading = nil
			for _, f := range fs {
				f()
			}
		}
	})
}

// readSession reads the view of session sid and the program status of its
// blocks. A block that is not a terminal has none.
func readSession(ctx context.Context, c *rexapi.Control, sid string) sessionRead {
	v := &rexapi.View{}
	if c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v) != nil {
		return sessionRead{}
	}
	r := sessionRead{view: v, records: map[string][]rexapi.StatusRecord{}}
	for _, w := range v.Windows {
		for _, id := range w.Blocks() {
			var s struct {
				Records []rexapi.StatusRecord `json:"records"`
			}
			args := map[string]any{"session_id": sid, "block_id": id, "args": map[string]any{}}
			if c.Call(ctx, rexapi.TerminalCreator+".program_status", args, &s) == nil {
				r.records[id] = s.Records
			}
		}
	}
	return r
}

// applySession takes over what readSession read of session sid. The status
// of a block that events changed meanwhile stays: those events are newer.
func (a *app) applySession(sid string, r sessionRead) {
	if sid == a.sid || a.reading.gone[sid] { // trex shows it by now, or it ended
		return
	}
	s := a.session(sid)
	if s.view == nil || r.view.Revision >= s.view.Revision {
		s.view = r.view
	}
	for id, records := range r.records {
		if a.reading.touched[sid][id] {
			continue
		}
		states := map[string]rexapi.StatusRecord{}
		for _, rec := range records {
			states[rec.ID] = rec
		}
		s.block(id).states = states
	}
	s.loaded = true
}

// touch notes that an event changed the status of a block of session sid, if
// a read is open.
func (a *app) touch(sid, block string) {
	if a.reading == nil {
		return
	}
	if a.reading.touched[sid] == nil {
		a.reading.touched[sid] = map[string]bool{}
	}
	a.reading.touched[sid][block] = true
}

// sessionMark returns the most urgent program status of session sid as a
// mark, or "" if there is none, or trex does not know the session.
func (a *app) sessionMark(sid string) string {
	v, s, active := a.view, a.shownState(), a.view.ActiveWindowID
	if sid != a.sid {
		if s = a.sessions[sid]; s == nil || s.view == nil {
			return ""
		}
		v, active = s.view, ""
	}
	state := ""
	for i := range v.Windows {
		if st := a.programStateIn(s, active, &v.Windows[i]); urgency[st] > urgency[state] {
			state = st
		}
	}
	return map[string]string{"blocked": "?", "error": "✗", "working": "…", "done": "✓"}[state]
}
