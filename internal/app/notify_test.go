package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// notifyApp shows the panes left and right, and has the pane other in window 2.
func notifyApp(t *testing.T) (*app, *[]sent, *strings.Builder) {
	a, log := testApp(t, twoPanes(), "left")
	a.view.Label = "work"
	a.view.Windows[0].Label = "one"
	a.view.Windows = append(a.view.Windows, rexapi.Window{WindowID: "w2", Label: "agent", FocusedBlockID: "other",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "other"}}}})
	a.relayout()
	*log = nil
	var out strings.Builder
	a.out = &out
	return a, log, &out
}

func report(a *app, block, name, payload string) {
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_event", Payload: []byte(`{"block_id":"` + block +
		`","creator_name":"` + rexapi.TerminalCreator + `","name":"` + name + `","payload":` + payload + `}`)})
}

func setState(a *app, block, id, state, msg string) {
	report(a, block, "program_status_changed", fmt.Sprintf(`{"id":%q,"record":{"state":%q,"msg":%q}}`, id, state, msg))
}

func focus(a *app, in bool) { a.handleInput(input.Event{Kind: input.EventFocus, Focused: in}) }

func TestNotifications(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(a *app)
		want string
	}{
		{"asked for", func(a *app) { report(a, "other", "desktop_notification", `{"title":"Build","body":"ok"}`) }, "work 2:agent: Build;ok"},
		{"without a title", func(a *app) { report(a, "other", "desktop_notification", `{"title":"","body":"ok"}`) }, "work 2:agent;ok"},
		{"the user looks at it", func(a *app) { report(a, "right", "desktop_notification", `{"title":"Build","body":"ok"}`) }, ""},
		{"the terminal lost the focus, but is on the screen", func(a *app) {
			focus(a, false)
			report(a, "right", "desktop_notification", `{"title":"Build","body":"ok"}`)
		}, ""},
		{"the terminal lost the focus, and the pane is not in sight", func(a *app) {
			focus(a, false)
			report(a, "other", "desktop_notification", `{"title":"Build","body":"ok"}`)
		}, "work 2:agent: Build;ok"},
		{"the user came back", func(a *app) { focus(a, false); focus(a, true); setState(a, "left", "", "done", "") }, ""},
		{"needs an answer", func(a *app) { setState(a, "other", "", "working", ""); setState(a, "other", "", "blocked", "May I?") }, "work 2:agent needs an answer;May I?"},
		{"two different things", func(a *app) {
			report(a, "other", "desktop_notification", `{"title":"","body":"Build passed"}`)
			setState(a, "other", "", "blocked", "Deploy?")
		}, "work 2:agent;Build passed\x1b\\\x1b]777;notify;work 2:agent needs an answer;Deploy?"},
		{"the same in two ways", func(a *app) {
			setState(a, "other", "", "blocked", "Deploy?")
			report(a, "other", "desktop_notification", `{"title":"Agent","body":"Deploy?"}`)
		}, "work 2:agent needs an answer;Deploy?"},
		{"behind a floating pane", func(a *app) {
			w := &a.view.Windows[0]
			w.Layers = append(w.Layers, floatLayer("f", ""))
			f := &w.Layers[1]
			f.Bounds = [4]float64{0, 0, 1, 1}
			f.Layout.Rect = f.Bounds
			a.relayout()
			setState(a, "left", "", "done", "")
		}, "work 1:one is done;"},
		{"works", func(a *app) { setState(a, "other", "", "working", "x"); setState(a, "other", "", "idle", "x") }, ""},
		{"a part is done", func(a *app) { setState(a, "other", "build/test", "done", "x") }, ""},
		{"the same again", func(a *app) {
			a.block("other").states[""] = rexapi.StatusRecord{State: "done"}
			setState(a, "other", "", "done", "x")
		}, ""},
		{"while trex reads the state", func(a *app) {
			a.block("other").changed = map[string]bool{}
			setState(a, "other", "", "done", "x")
		}, ""},
		{"hostile text", func(a *app) {
			report(a, "other", "desktop_notification", `{"title":"a\u001b\\;\u202eb","body":"c\nd\u0007"}`)
		}, "work 2:agent: a\\,b;c d"},
		{"no pane in view", func(a *app) { setState(a, "gone", "", "done", "x") }, ""},
	} {
		a, _, out := notifyApp(t)
		c.do(a)
		want := c.want
		if want != "" {
			want = "\x1b]777;notify;" + want + "\x1b\\"
		}
		if out.String() != want {
			t.Errorf("%s: got %q, want %q", c.name, out.String(), want)
		}
	}
}

func TestNotificationLimits(t *testing.T) {
	now := time.Now()
	var n notices
	step := func(after time.Duration, id string, asked bool, body string, want bool) {
		t.Helper()
		now = now.Add(after)
		if got := n.allow(id, asked, body, now); got != want {
			t.Errorf("%s %v %q: %v", id, asked, body, got)
		}
	}
	step(0, "a", false, "x", true)
	step(time.Second, "a", true, "x", false) // the same news in the other way
	step(0, "b", true, "x", true)            // another pane
	step(0, "a", true, "z", true)
	step(0, "a", false, "z", false)            // the same news, with others after it
	step(0, "a", false, "", true)              // no text tells that it is the same
	step(3*time.Second, "b", false, "x", true) // later
	step(0, "c", false, "y", false)            // too many
	step(30*time.Second, "c", false, "y", true)
}

// The program in the focused pane knows about the focus of the host terminal.
func TestHostFocus(t *testing.T) {
	a, log, _ := notifyApp(t)
	check := func(want ...string) {
		t.Helper()
		var got []string
		for _, s := range *log {
			ev := s.payload["event"].(map[string]any)
			got = append(got, fmt.Sprint(s.payload["block_id"], " ", ev["type"], " ", ev["payload"].(map[string]any)["action"]))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("sent %v, want %v", got, want)
		}
		*log = nil
	}
	a.msg = "a notice"
	focus(a, false)
	check("left focus out")
	a.confirm("sure?", func() {})
	focus(a, true)
	check("left focus in")
	if a.msg != "a notice" || a.modal == nil {
		t.Error("the focus counts as a key")
	}
	// Another client has the pane: the user can be there.
	a.view.Windows[0].Layers[0].Blocks = []rexapi.Block{{BlockID: "left", Owner: "client:other"}}
	focus(a, false)
	check()
	focus(a, true)
	check("left focus in")
}

// Of the trex clients on a session, only the one that the user used last
// notifies. -1 is never used; ties go to the lowest client ID.
func TestUsedLast(t *testing.T) {
	for _, c := range []struct {
		name   string
		idle   int64
		others map[string]int64
		want   bool
	}{
		{"alone", -1, nil, true},
		{"used more recently", 100, map[string]int64{"a": 5000}, true},
		{"the other more recently", 5000, map[string]int64{"a": 100}, false},
		{"a new trex that the user did not use", -1, map[string]int64{"z": 100}, false},
		{"the used one, beside a new one", 100, map[string]int64{"z": -1}, true},
		{"none used, lowest ID", -1, map[string]int64{"z": -1}, true},
		{"none used, higher ID", -1, map[string]int64{"a": -1}, false},
	} {
		if got := usedLast("m", c.idle, c.others); got != c.want {
			t.Errorf("%s: usedLast = %v, want %v", c.name, got, c.want)
		}
	}
}

// trex answers another trex with the time since the user used it. For another
// session, only if it notifies for other sessions. A key counts as use.
func TestAnswerIdle(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	// The answer is the only message: an answer that asks another trex first
	// can wait for the request that it answers.
	askFor := func(action, sid string) map[string]any {
		*log = nil
		a.performRequested([]byte(`{"call_id":"c1","action":"` + action + `","session_id":"` + sid + `"}`))
		if len(*log) != 1 || (*log)[0].method != "client.reply" {
			t.Fatalf("sent %v", *log)
		}
		return (*log)[0].payload
	}
	ask := func(sid string) map[string]any { return askFor(serverIdleAction, sid) }
	// Only an older trex asks with idleAction: this trex leaves the session to it.
	if r := askFor(idleAction, a.sid); r["error"] == nil {
		t.Errorf("an older trex asks: %v", r)
	}
	if r := ask(a.sid); r["result"] != int64(-1) {
		t.Errorf("before any key: %v", r)
	}
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'x'}})
	if r := ask(a.sid); r["result"] == nil || r["result"].(int64) < 0 {
		t.Errorf("after a key: %v", r)
	}
	if r := ask("session:other"); r["error"] == nil {
		t.Errorf("another session: %v", r)
	}
	a.notifyOthers = true
	if r := ask("session:other"); r["result"] == nil {
		t.Errorf("another session, with notifications of other sessions: %v", r)
	}
	a.inPane = true // its notifications go to its pane: it must lose
	if r := ask(a.sid); r["error"] == nil {
		t.Errorf("a trex in a pane: %v", r)
	}
}

// otherView is the view of session:o: window 1 has the panes a and b, and
// window 2, which is not active, has the pane c.
func otherView() *rexapi.View {
	pane := func(id string, x float64) *rexapi.Node {
		return &rexapi.Node{Rect: [4]float64{x, 0, .5, 1}, BlockID: id}
	}
	return &rexapi.View{SessionID: "session:o", Label: "build", ActiveWindowID: "o1", Revision: 4, Windows: []rexapi.Window{
		{WindowID: "o1", Label: "make", FocusedBlockID: "a", Layers: []rexapi.Layer{{Kind: "tiled",
			Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{Direction: "horizontal", Ratio: .5,
				Before: pane("a", 0), After: pane("b", .5)}}}}},
		{WindowID: "window:0000beef", Label: "Window 0000beef", FocusedBlockID: "c", Layers: []rexapi.Layer{{Kind: "tiled",
			Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "c"}}}},
	}}
}

// A notification of another session has the place of the block there. If
// another trex shows that session, a pane in sight there gives none.
func TestNotifyOtherSession(t *testing.T) {
	for _, c := range []struct {
		name    string
		shown   bool
		zoom    string // the zoomed block of window 1
		block   string
		program string
		want    string
	}{
		{"no trex shows it", false, "", "a", "", "build 1:make: Build;ok"},
		{"in sight in another trex", true, "", "a", "", ""},
		{"in a window that is not active", true, "", "c", "", "build 2:Window 0000beef: Build;ok"},
		{"its program names the window", true, "", "c", "cargo", "build 2:cargo: Build;ok"},
		{"another pane is zoomed", true, "b", "a", "", "build 1:make: Build;ok"},
		{"it is zoomed", true, "a", "a", "", ""},
	} {
		a, _, out := notifyApp(t)
		a.session("session:o")
		v := otherView()
		v.Windows[0].ZoomedBlockID, v.Windows[0].TiledZoomedBlockID = c.zoom, c.zoom
		a.notifyIn("session:o", v, c.shown, c.program, c.block, true, "Build", "ok")
		want := c.want
		if want != "" {
			want = "\x1b]777;notify;" + want + "\x1b\\"
		}
		if got := out.String(); got != want {
			t.Errorf("%s: got %q, want %q", c.name, got, want)
		}
		if a.sessions["session:o"].view != v {
			t.Errorf("%s: the view is not kept", c.name)
		}
	}
}

// No notification for a session that ended, or that trex shows by now. The
// limit counts the notifications of all sessions.
func TestNotifyOtherSessionLimits(t *testing.T) {
	a, _, out := notifyApp(t)
	a.notifyIn("session:o", otherView(), false, "", "a", true, "Build", "ok")
	if out.Len() != 0 {
		t.Fatalf("a session that ended: %q", out.String())
	}
	a.session("session:o")
	for i := range noticeLimit {
		a.notify(a.sid, "other", true, "", fmt.Sprint("shown ", i))
	}
	out.Reset()
	a.notifyIn("session:o", otherView(), false, "", "a", true, "Build", "ok")
	if out.Len() != 0 {
		t.Fatalf("over the limit: %q", out.String())
	}
}

// The limit also holds for the notifications that trex still checks with
// the server, so that a busy session does not cause server calls for
// notifications that the limit refuses.
func TestNoticesFull(t *testing.T) {
	now := time.Now()
	var n notices
	for i := range noticeLimit - 2 {
		if !n.allow(fmt.Sprint("b", i), true, "x", now) {
			t.Fatal("refused under the limit")
		}
	}
	if n.full("b9", true, "y", now, 1) {
		t.Error("one place is free")
	}
	if !n.full("b9", true, "y", now, 2) {
		t.Error("the pending checks fill the limit")
	}
	if !n.full("b0", false, "x", now, 0) {
		t.Error("the same news told in another way")
	}
	if n.full("b9", true, "y", now.Add(noticeWindow), 1) {
		t.Error("old notifications count")
	}
}
