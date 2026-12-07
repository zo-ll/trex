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
		{"the user left the terminal", func(a *app) {
			focus(a, false)
			report(a, "right", "desktop_notification", `{"title":"Build","body":"ok"}`)
		}, "work 1:one: Build;ok"},
		{"the user came back", func(a *app) { focus(a, false); focus(a, true); setState(a, "left", "", "done", "") }, ""},
		{"needs an answer", func(a *app) { setState(a, "other", "", "working", ""); setState(a, "other", "", "blocked", "May I?") }, "work 2:agent needs an answer;May I?"},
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
	step := func(after time.Duration, id, state string, want bool) {
		t.Helper()
		now = now.Add(after)
		if got := n.allow(id, state, now); got != want {
			t.Errorf("%s %q: %v", id, state, got)
		}
	}
	step(0, "a", "done", true)
	step(time.Second, "a", "", false)       // the same news in the other way
	step(0, "b", "", true)                  // another pane
	step(0, "b", "blocked", false)          // the same news
	step(0, "a", "blocked", true)           // more urgent
	step(time.Second, "a", "done", false)   // less urgent
	step(2*time.Second, "a", "", true)      // later
	step(0, "a", "", true)                  // two that the program asked for
	step(5*time.Second, "c", "done", false) // too many
	step(30*time.Second, "c", "done", true)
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
