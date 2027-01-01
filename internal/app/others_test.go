package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// othersApp is notifyApp with the session session:o of otherView, which trex
// read.
func othersApp(t *testing.T) (*app, *[]sent) {
	a, log, _ := notifyApp(t)
	s := a.session("session:o")
	s.view, s.loaded = otherView(), true
	a.order = []string{a.sid, "session:o"}
	return a, log
}

func setOther(a *app, block, state string, at time.Time) {
	a.session("session:o").block(block).states["x"] = rexapi.StatusRecord{ID: "x", State: state, UpdatedAt: at}
}

// The session picker marks each session with its most urgent program status.
// News, such as done, counts only in a window that the user was not in since.
func TestSessionMark(t *testing.T) {
	a, _ := othersApp(t)
	if m := a.sessionMark("session:o"); m != "" {
		t.Fatalf("no status: %q", m)
	}
	now := time.Now()
	setOther(a, "c", "done", now)
	if m := a.sessionMark("session:o"); m != "✓" {
		t.Fatalf("done: %q", m)
	}
	a.visited["window:0000beef"] = now.Add(time.Second)
	if m := a.sessionMark("session:o"); m != "" {
		t.Fatalf("done, seen since: %q", m)
	}
	setOther(a, "a", "blocked", now)
	if m := a.sessionMark("session:o"); m != "?" {
		t.Fatalf("blocked: %q", m)
	}
	report(a, "other", "program_status_changed", `{"id":"y","record":{"state":"error","updated_at":"`+now.Format(time.RFC3339Nano)+`"}}`)
	if m := a.sessionMark(a.sid); m != "✗" {
		t.Fatalf("the shown session: %q", m)
	}
	if m := a.sessionMark("session:unknown"); m != "" {
		t.Fatalf("a session that trex does not know: %q", m)
	}
}

// The marks tell what a program waits for and how far its work is, if it says so.
func TestStatusDetails(t *testing.T) {
	for _, c := range []struct{ name, records, line, picker string }{
		{"no details", `{"id":"x","record":{"state":"blocked"}}`, "?", "?"},
		{"permission", `{"id":"x","record":{"state":"blocked","kind":"permission"}}`, "?", "? permission"},
		{"question", `{"id":"x","record":{"state":"blocked","kind":"question","progress":30}}`, "?", "? question"},
		{"a password", `{"id":"x","record":{"state":"blocked","kind":"auth"}}`, "?", "? password"},
		{"an unknown kind", `{"id":"x","record":{"state":"blocked","kind":"coffee"}}`, "?", "?"},
		{"work", `{"id":"x","record":{"state":"working","progress":null}}`, "…", "…"},
		{"the start", `{"id":"x","record":{"state":"working","progress":0}}`, " 0%", "0%"},
		{"progress", `{"id":"x","record":{"state":"working","progress":40}}`, " 40%", "40%"},
		{"a kind without a wait", `{"id":"x","record":{"state":"working","kind":"auth"}}`, "…", "…"},
		{"one of two tells", `{"id":"a","record":{"state":"working"}} {"id":"b","record":{"state":"working","progress":7}}`, " 7%", "7%"},
		{"two tell", `{"id":"b","record":{"state":"working","progress":7}} {"id":"a","record":{"state":"working","progress":9}}`, " 9%", "9%"},
		{"the mark has no details", `{"id":"a","record":{"state":"working","progress":7}} {"id":"b","record":{"state":"blocked"}}`, "?", "?"},
	} {
		a, _ := othersApp(t)
		for _, r := range strings.Split(c.records, "} {") {
			r = "{" + strings.Trim(r, "{}") + "}}"
			report(a, "other", "program_status_changed", r)
			a.handleEvent(blockEvent("session:o", "a", "program_status_changed", r))
		}
		ms := a.windowMarks(nil, a.windowOf("other"))
		if len(ms) != 1 || ms[0].text != c.line {
			t.Errorf("%s: marks %v, want %s", c.name, ms, c.line)
		}
		for _, sid := range []string{a.sid, "session:o"} {
			if m := a.sessionMark(sid); m != c.picker {
				t.Errorf("%s: mark of %s is %q, want %q", c.name, sid, m, c.picker)
			}
		}
	}
}

// A new percentage redraws only if it shows.
func TestProgressRedraws(t *testing.T) {
	a, _ := othersApp(t)
	step := func(record string, redraw bool) {
		t.Helper()
		a.dirty = false
		report(a, "other", "program_status_changed", record)
		if a.dirty != redraw {
			t.Errorf("%s: redraw %v, want %v", record, a.dirty, redraw)
		}
	}
	step(`{"id":"x","record":{"state":"working"}}`, true)
	step(`{"id":"x","record":{"state":"working","progress":1}}`, true)
	step(`{"id":"x","record":{"state":"working","progress":1,"msg":"new"}}`, false)
	step(`{"id":"x","record":{"state":"working","progress":2}}`, true)
	step(`{"id":"x","record":{"state":"working"}}`, true)
	step(`{"id":"y","record":{"state":"blocked"}}`, true)
	step(`{"id":"x","record":{"state":"working","progress":3}}`, false) // the ? shows
	step(`{"id":"y","record":{"state":"blocked","progress":3}}`, false)
	if p := a.block("other").states["x"].Progress; p == nil || *p != 3 {
		t.Errorf("progress %v is kept", p)
	}
}

// pane.focus_waiting tells what the program waits for, if it says so.
func TestWaitNotice(t *testing.T) {
	for _, c := range []struct{ program, record, want string }{
		{"claude", `{"state":"blocked","kind":"permission","effective_app":"claude-code"}`, "claude needs a permission"},
		{"bash", `{"state":"blocked","kind":"auth","effective_app":"deploy"}`, "deploy needs a password"},
		{"sleep", `{"state":"blocked","kind":"auth","effective_app":"deploy"}`, "deploy needs a password"},
		{"vim", `{"state":"blocked","kind":"question"}`, "vim asks a question"},
		{"", `{"state":"blocked","kind":"question"}`, "a program asks a question"},
		{"claude", `{"state":"blocked"}`, ""},
	} {
		a, _ := othersApp(t)
		report(a, "other", "program_status_changed", `{"id":"x","record":`+c.record+`}`)
		a.block("other").program = c.program
		a.goToWaiting()
		if a.msg != c.want {
			t.Errorf("%s %s: notice %q, want %q", c.program, c.record, a.msg, c.want)
		}
	}
}

// An action from rex do presses no key, which takes each notice away. A pane
// without a notice then takes away that of the last pane, but no other notice.
func TestWaitNoticeWithoutAKey(t *testing.T) {
	a, _ := othersApp(t)
	wait := func(record string) {
		report(a, "other", "program_status_changed", `{"id":"x","record":`+record+`}`)
		a.goToWaiting()
	}
	a.goToWaiting()
	if a.msg != "no program waits for you" {
		t.Errorf("notice %q", a.msg)
	}
	wait(`{"state":"blocked"}`)
	if a.msg != "" {
		t.Errorf("a program waits now: %q", a.msg)
	}
	for range 2 {
		wait(`{"state":"blocked","kind":"auth","effective_app":"deploy"}`)
		if a.msg != "deploy needs a password" {
			t.Errorf("notice %q", a.msg)
		}
		wait(`{"state":"blocked"}`)
		if a.msg != "" {
			t.Errorf("the notice of the last pane stays: %q", a.msg)
		}
		a.status("init.lua:3: unknown action")
		wait(`{"state":"blocked"}`)
		if a.msg != "init.lua:3: unknown action" {
			t.Errorf("another notice is gone: %q", a.msg)
		}
	}
}

// pane.focus_waiting goes to the next pane where a program waits: first in the
// shown session, then in the others, and then from the start again.
func TestGoToWaiting(t *testing.T) {
	a, log := othersApp(t)
	a.goToWaiting()
	if a.msg != "no program waits for you" {
		t.Fatalf("notice %q", a.msg)
	}
	setState(a, "other", "y", "blocked", "")
	setOther(a, "b", "blocked", time.Now())
	if sid, w, b := a.nextWaiting(); sid != a.sid || w != "w2" || b != "other" {
		t.Fatalf("from left: %s %s %s", sid, w, b)
	}
	*log = nil
	a.goToWaiting()
	if len(*log) != 2 || (*log)[0].payload["window_id"] != "w2" || (*log)[1].payload["block_id"] != "other" {
		t.Fatalf("sent %v", *log)
	}
	a.view.ActiveWindowID = "w2" // the server took the focus there
	if sid, w, b := a.nextWaiting(); sid != "session:o" || w != "o1" || b != "b" {
		t.Fatalf("from other: %s %s %s", sid, w, b)
	}
	a.session("session:o").blocks["b"].states = map[string]rexapi.StatusRecord{}
	if sid, _, b := a.nextWaiting(); sid != a.sid || b != "other" {
		t.Fatalf("from the start again: %s %s", sid, b)
	}
}

// A read of other sessions does not replace the status that an event changed
// meanwhile, and does not bring back a session that ended.
func TestReadKeepsNewerEvents(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.reading = newOpenRead()
	a.handleEvent(blockEvent("session:o", "a", "program_status_changed", `{"id":"x","record":{"state":"blocked"}}`))
	a.handleEvent(rexapi.Event{Type: "session_destroyed", Payload: []byte(`{"session_id":"session:gone"}`)})
	read := sessionRead{view: otherView(), records: map[string][]rexapi.StatusRecord{
		"a": {{ID: "x", State: "working"}},
		"b": {{ID: "z", State: "done"}},
	}}
	a.applySession("session:o", read)
	a.applySession("session:gone", read)
	s := a.sessions["session:o"]
	if !s.loaded || s.view == nil || s.blocks["a"].states["x"].State != "blocked" || s.blocks["b"].states["z"].State != "done" {
		t.Fatalf("loaded %v, view %v, a %+v, b %+v", s.loaded, s.view != nil, s.blocks["a"].states, s.blocks["b"].states)
	}
	if _, ok := a.sessions["session:gone"]; ok {
		t.Fatal("a session that ended came back")
	}
}

// An event during a read makes only its own status record newer: trex takes over
// the other records of the same pane, whose events can be lost (#120).
func TestReadKeepsNewerRecordsOnly(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.session("session:o").block("a").states["removed"] = rexapi.StatusRecord{ID: "removed", State: "working"}
	a.reading = newOpenRead()
	a.handleEvent(blockEvent("session:o", "a", "program_status_changed", `{"id":"beta","record":{"state":"working"}}`))
	a.handleEvent(blockEvent("session:o", "a", "program_status_removed", `{"ids":["removed"]}`))
	a.applySession("session:o", sessionRead{view: otherView(), records: map[string][]rexapi.StatusRecord{
		"a": {{ID: "alpha", State: "blocked"}, {ID: "beta", State: "done"}, {ID: "removed", State: "working"}},
	}})
	states := a.sessions["session:o"].blocks["a"].states
	if len(states) != 2 || states["alpha"].State != "blocked" || states["beta"].State != "working" {
		t.Fatalf("states %+v", states)
	}
}

// When trex leaves a session, it keeps its last view, so the picker can show
// its mark at once.
func TestLeftSessionKeepsItsView(t *testing.T) {
	a, _ := twoWindows(t)
	setState(a, "other", "x", "blocked", "")
	old, view := a.sid, a.view
	a.enterSession("session:b", &rexapi.View{SessionID: "session:b", ActiveWindowID: "w",
		Windows: []rexapi.Window{{WindowID: "w", FocusedBlockID: "b",
			Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "b"}}}}}})
	if s := a.sessions[old]; s.view != view || !s.loaded {
		t.Fatalf("view kept %v, loaded %v", s.view == view, s.loaded)
	}
	if m := a.sessionMark(old); m != "?" {
		t.Fatalf("mark %q", m)
	}
}

// A new session has no program status yet, so trex knows all of it.
func TestNewSessionCountsAsRead(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.handleEvent(rexapi.Event{Type: "session_created", Payload: []byte(`{"session":{"session_id":"session:n","label":"n"}}`)})
	if s := a.sessions["session:n"]; s == nil || !s.loaded {
		t.Fatalf("state %+v", s)
	}
}

// A read of all sessions forgets the sessions that the server no longer has,
// such as those that ended while trex was disconnected. It keeps the shown
// session, and those that events told of during the read (#74).
func TestReadForgetsEndedSessions(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	for _, sid := range []string{"session:gone", "session:kept", a.sid} {
		a.session(sid)
	}
	a.reading = newOpenRead()
	a.handleEvent(rexapi.Event{Type: "session_created", Payload: []byte(`{"session":{"session_id":"session:new","label":"n"}}`)})
	a.endRead(true, []sessionItem{{ID: "session:kept"}}, nil)
	for sid, want := range map[string]bool{"session:gone": false, "session:kept": true, "session:new": true, a.sid: true} {
		if _, ok := a.sessions[sid]; ok != want {
			t.Errorf("%s: kept %v, want %v", sid, ok, want)
		}
	}
	if a.reading != nil || len(a.order) != 1 {
		t.Fatalf("reading %v, order %v", a.reading, a.order)
	}
}
