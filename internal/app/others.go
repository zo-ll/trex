package app

import (
	"cmp"
	"context"
	"strings"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The program status of the sessions that trex does not show comes from
// their events. Events tell only changes, so before trex shows the marks of
// those sessions, or looks for a pane that waits, it reads the status of
// their blocks once. Events keep it current after that.

// openRead is what events change while a read of other sessions is open.
type openRead struct {
	touched map[string]map[string]map[string]bool // status records that changed, by session and block
	gone    map[string]bool                       // sessions that ended
	seen    map[string]bool                       // sessions that events tell of
	then    []func()                              // to run when the read ends
	again   bool                                  // read again after it
}

func newOpenRead() *openRead {
	return &openRead{touched: map[string]map[string]map[string]bool{}, gone: map[string]bool{}, seen: map[string]bool{}}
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
	// Tests without a server, or with a Control that Dial did not make.
	if a.c == nil || a.c.Done == nil {
		then()
		return
	}
	if a.reading != nil {
		a.reading.then = append(a.reading.then, then)
		return
	}
	a.reading = newOpenRead()
	a.reading.then = []func(){then}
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
		if err != nil {
			list.Sessions = nil
		}
		return func() { a.endRead(err == nil, list.Sessions, got) }
	})
}

// refreshOthers reads the other sessions again, after a read that is open now.
func (a *app) refreshOthers() {
	if a.reading != nil {
		a.reading.again = true
		return
	}
	a.readOthers(func() {})
}

// endRead ends a read of the other sessions on the main loop. listed tells
// whether sessions is the list of all sessions. Then trex forgets the
// sessions that are not in it, unless events told of them meanwhile: those
// that ended while trex was disconnected send no event any more.
func (a *app) endRead(listed bool, sessions []sessionItem, got map[string]sessionRead) {
	if listed {
		a.order = a.order[:0]
		there := map[string]bool{}
		for _, s := range sessions {
			a.order = append(a.order, s.ID)
			there[s.ID] = true
		}
		for sid := range a.sessions {
			if !there[sid] && sid != a.sid && !a.reading.seen[sid] {
				delete(a.sessions, sid)
			}
		}
	}
	for sid, r := range got {
		a.applySession(sid, r)
	}
	if listed {
		a.relaySweep()
	}
	fs, again := a.reading.then, a.reading.again
	a.reading = nil
	for _, f := range fs {
		f()
	}
	if again {
		a.refreshOthers()
	}
	a.checkNews()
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
// records that events changed meanwhile stay: those events are newer.
func (a *app) applySession(sid string, r sessionRead) {
	if sid == a.sid || a.reading.gone[sid] { // trex shows it by now, or it ended
		return
	}
	s := a.session(sid)
	if s.view == nil || r.view.Revision >= s.view.Revision {
		s.view = r.view
	}
	for id, records := range r.records {
		b := s.block(id)
		b.replaceStates(records, a.reading.touched[sid][id])
		a.relayBlockRead(sid, id, b.states)
	}
	s.loaded = true
}

// touch notes that an event changed status records of a block of session sid,
// if a read is open.
func (a *app) touch(sid, block string, ids ...string) {
	if a.reading == nil {
		return
	}
	a.reading.seen[sid] = true
	if a.reading.touched[sid] == nil {
		a.reading.touched[sid] = map[string]map[string]bool{}
	}
	if a.reading.touched[sid][block] == nil {
		a.reading.touched[sid][block] = map[string]bool{}
	}
	for _, id := range ids {
		a.reading.touched[sid][block][id] = true
	}
}

// sessionView returns the view and the state of session sid, and the window
// that the user sees in it, or "". The view is nil if trex does not know it.
func (a *app) sessionView(sid string) (v *rexapi.View, s *sessionState, active string) {
	if sid == a.sid {
		return a.view, a.shownState(), a.view.ActiveWindowID
	}
	if s = a.sessions[sid]; s == nil {
		return nil, nil, ""
	}
	return s.view, s, ""
}

// sessionMark returns the most urgent program status of session sid as a
// mark, or "" if there is none, or trex does not know the session. The mark tells
// what a program waits for, or how far its work is, if the program says it.
func (a *app) sessionMark(sid string) string {
	v, s, active := a.sessionView(sid)
	if v == nil {
		return ""
	}
	var best rexapi.StatusRecord
	for i := range v.Windows {
		if r := a.programStatusIn(s, active, &v.Windows[i]); moreUrgent(r, best) {
			best = r
		}
	}
	d := detail(best)
	switch best.State {
	case "blocked":
		return strings.TrimSpace("? " + d)
	case "working":
		return cmp.Or(d, "…")
	}
	return map[string]string{"error": "✗", "done": "✓"}[best.State]
}

// goToWaiting goes to the next pane where a program waits for the user
// (OSC 7501 blocked): first in the session that trex shows, then in the
// others. Each use goes on to the next one.
func (a *app) goToWaiting() {
	a.readOthers(func() {
		sid, window, block := a.nextWaiting()
		if block == "" {
			a.waitMsg = "no program waits for you"
			a.status(a.waitMsg)
			return
		}
		a.goTo(sid, window, block)
		msg := a.waitNotice(a.session(sid).blocks[block])
		if msg != "" || a.msg == a.waitMsg { // "" takes away only its own last notice
			a.status(msg)
		}
		a.waitMsg = msg
	})
}

// waitNotice tells what a program of the block waits for, such as "claude needs
// a permission", or "" if the program did not say.
func (a *app) waitNotice(b *blockInfo) string {
	var best rexapi.StatusRecord
	for _, r := range b.states {
		if r.State == "blocked" && detail(r) != "" && (best.State == "" || r.ID < best.ID) {
			best = r
		}
	}
	if best.State == "" {
		return ""
	}
	// The program in the foreground can be one that a script runs, so the name in
	// the report counts. The one in the foreground can be its short form, such as
	// claude for claude-code.
	name := best.App
	if p := b.program; p != "" && !shells[p] && strings.HasPrefix(name, p) {
		name = p
	} else if name == "" {
		name = "a program"
		if p != "" && !shells[p] {
			name = p
		}
	}
	return name + " " + kinds[best.Kind].notice
}

// goTo gives the focus to a pane, also of a session that trex does not show.
func (a *app) goTo(sid, window, block string) {
	if sid == a.sid {
		a.send("session.focus_window", map[string]any{"window_id": window})
		a.send("session.focus_block", map[string]any{"block_id": block})
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		err := c.Call(ctx, "session.focus_window", map[string]any{"session_id": sid, "window_id": window}, nil)
		if err == nil {
			err = c.Call(ctx, "session.focus_block", map[string]any{"session_id": sid, "block_id": block}, nil)
		}
		return func() {
			if err != nil {
				a.status("go to the pane: " + err.Error())
				return
			}
			a.switchSession(sid)
		}
	})
}

// nextWaiting returns the place of the next pane after the focused one where a
// program waits for the user, or "" for block if there is none.
func (a *app) nextWaiting() (sid, window, block string) {
	type place struct{ sid, window, block string }
	var all []place
	add := func(sid string, v *rexapi.View, s *sessionState) {
		for _, w := range v.Windows {
			for _, id := range w.Blocks() {
				if b := s.blocks[id]; b != nil && b.waits() {
					all = append(all, place{sid, w.WindowID, id})
				}
			}
		}
	}
	add(a.sid, a.view, a.shownState())
	for _, sid := range a.order {
		if s := a.sessions[sid]; sid != a.sid && s != nil && s.view != nil {
			add(sid, s.view, s)
		}
	}
	if len(all) == 0 {
		return "", "", ""
	}
	focused := a.focusedBlock()
	i := 0
	for j, p := range all {
		if p.sid == a.sid && p.block == focused {
			i = j + 1
			break
		}
	}
	p := all[i%len(all)]
	return p.sid, p.window, p.block
}

// waits reports whether a program of the block waits for the user.
func (b *blockInfo) waits() bool {
	for _, r := range b.states {
		if r.State == "blocked" {
			return true
		}
	}
	return false
}
