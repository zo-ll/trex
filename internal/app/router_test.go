package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// blockEvent is a terminal block event of session sid, as the server sends it.
func blockEvent(sid, block, name, payload string) rexapi.Event {
	return rexapi.Event{SessionID: sid, Type: "block_event", Payload: []byte(`{"block_id":"` + block +
		`","creator_name":"` + rexapi.TerminalCreator + `","name":"` + name + `","payload":` + payload + `}`)}
}

// The block events of a session that trex does not show change nothing in the
// shown one: no mark, no notification, no copy to the host clipboard.
func TestEventsOfOtherSessions(t *testing.T) {
	for _, c := range []struct{ name, payload string }{
		{"bell", `{}`},
		{"desktop_notification", `{"title":"Build","body":"ok"}`},
		{"program_status_changed", `{"id":"x","record":{"state":"blocked","msg":"Deploy?"}}`},
		{"clipboard_written", `{"id":1,"bytes":2,"text":"hi"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := twoWindows(t)
			var out strings.Builder
			a.out = &out
			a.dirty = false
			a.handleEvent(blockEvent("session:other", "other", c.name, c.payload))
			if out.Len() != 0 || a.dirty || len(a.shownState().marks) != 0 {
				t.Fatalf("out %q, dirty %v, marks %v", out.String(), a.dirty, a.shownState().marks)
			}
			if _, ok := a.sessions["session:other"]; ok != (c.name == "program_status_changed" || c.name == "desktop_notification") {
				t.Fatalf("state of the session: %v", ok)
			}
		})
	}
}

// A copy to the clipboard comes only from the session that the user sees.
// The scope of the route is the rule, so a later change of the router must
// not widen it.
func TestClipboardRouteIsForTheShownSession(t *testing.T) {
	for _, r := range routes["block_event:clipboard_written"] {
		if r.scope != scopeShown {
			t.Fatalf("scope %v", r.scope)
		}
	}
}

// Block events of other creators than the terminal have no routes.
func TestEventsOfOtherCreators(t *testing.T) {
	a, _ := twoWindows(t)
	var out strings.Builder
	a.out = &out
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_event", Payload: []byte(
		`{"block_id":"left","creator_name":"com.example.web","name":"clipboard_written","payload":{"id":1,"bytes":2,"text":"hi"}}`)})
	if out.Len() != 0 {
		t.Fatalf("host got %q", out.String())
	}
}

// trex notes the revision of each session, also of one that it does not show
// yet, and forgets a session that ended.
func TestSessionRevisions(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.fetchIn = true // no read of the view
	viewChanged := func(sid string, rev int) {
		a.handleEvent(rexapi.Event{SessionID: sid, Type: "session_view_changed",
			Payload: []byte(`{"revision":` + strconv.Itoa(rev) + `}`)})
	}
	viewChanged("session:next", 3)
	viewChanged("session:next", 2) // an older one does not count
	if got := a.session("session:next").revision; got != 3 {
		t.Fatalf("revision %d, want 3", got)
	}
	a.handleEvent(rexapi.Event{Type: "session_destroyed", Payload: []byte(`{"session_id":"session:next"}`)})
	if _, ok := a.sessions["session:next"]; ok {
		t.Fatal("the state of an ended session stays")
	}
}

// When trex leaves a session, it keeps the program status of its blocks, but
// reads it again when it comes back. The marks go, and the revision stays.
func TestLeaveSessionKeepsItsStatus(t *testing.T) {
	a, _ := twoWindows(t)
	statusEvent(a, "other", "bell", `{}`)
	setState(a, "other", "x", "blocked", "")
	old := a.shownState()
	old.revision = 7
	if len(old.marks) == 0 || len(old.blocks) == 0 {
		t.Fatalf("no state: marks %v, blocks %v", old.marks, old.blocks)
	}
	a.enterSession("session:b", &rexapi.View{SessionID: "session:b", ActiveWindowID: "w",
		Windows: []rexapi.Window{{WindowID: "w", FocusedBlockID: "b",
			Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "b"}}}}}})
	b := old.blocks["other"]
	if len(old.marks) != 0 || old.revision != 7 || b == nil || b.inView || b.states["x"].State != "blocked" {
		t.Fatalf("marks %v, revision %d, block %+v", old.marks, old.revision, b)
	}
}

// trex keeps the program status of the blocks of other sessions from their
// events.
func TestStatusOfOtherSessions(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	ev := func(name, payload string) { a.handleEvent(blockEvent("session:o", "b", name, payload)) }
	ev("program_status_changed", `{"id":"x","record":{"state":"working"}}`)
	ev("program_status_changed", `{"id":"y","record":{"state":"blocked"}}`)
	ev("program_status_removed", `{"ids":["x"]}`)
	states := a.sessions["session:o"].blocks["b"].states
	if len(states) != 1 || states["y"].State != "blocked" || states["y"].ID != "y" {
		t.Fatalf("states %+v", states)
	}
	if len(a.shownState().blocks) != 0 {
		t.Fatalf("the shown session got blocks: %v", a.shownState().blocks)
	}
}

// The control connection keeps only the events that have a route.
func TestHasRoutes(t *testing.T) {
	for _, c := range []struct {
		ev   rexapi.Event
		want bool
	}{
		{blockEvent("s", "b", "bell", `{}`), true},
		{blockEvent("s", "b", "title_changed", `{}`), false},
		{rexapi.Event{SessionID: "s", Type: "block_event", Payload: []byte(
			`{"block_id":"b","creator_name":"com.example.web","name":"bell","payload":{}}`)}, false},
		{rexapi.Event{SessionID: "s", Type: "session_view_changed", Payload: []byte(`{"revision":1}`)}, true},
		{rexapi.Event{Type: "client_joined", Payload: []byte(`{}`)}, false},
		{rexapi.Event{Type: "keymap_changed", Payload: []byte(`{}`)}, true},
	} {
		if got := hasRoutes(c.ev); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.ev.Type, c.ev.Payload, got, c.want)
		}
	}
}

// trex forgets a block that closed in another session, and makes no state for
// a session that it knows nothing about.
func TestForgetBlockOfOtherSession(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	other := a.session("session:other")
	other.block("b1")
	other.block("b2")
	closed := func(sid, block string) {
		a.handleEvent(rexapi.Event{SessionID: sid, Type: "block_closed", Payload: []byte(`{"block_id":"` + block + `"}`)})
	}
	closed("session:other", "b1")
	if _, ok := other.blocks["b1"]; ok || len(other.blocks) != 1 {
		t.Fatalf("blocks %v, want only b2", other.blocks)
	}
	closed("session:new", "b3")
	if _, ok := a.sessions["session:new"]; ok {
		t.Fatal("a closed block made a state for its session")
	}
}
