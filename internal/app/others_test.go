package app

import (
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
