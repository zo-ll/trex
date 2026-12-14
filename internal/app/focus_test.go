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

// trex sends no desktop notification of any kind to the host terminal. A
// notification and a new program status show only as marks in the status line.
func TestNewsOnlyInTheBar(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(a *app)
		mark string // in the status line
	}{
		{"asked for", func(a *app) { report(a, "other", "desktop_notification", `{"title":"Build","body":"ok"}`) }, "●"},
		{"asked for, the host terminal lost the focus", func(a *app) {
			focus(a, false)
			report(a, "other", "desktop_notification", `{"title":"Build","body":"ok"}`)
		}, "●"},
		{"empty", func(a *app) { report(a, "other", "desktop_notification", `{"title":"","body":""}`) }, ""},
		{"needs an answer", func(a *app) { setState(a, "other", "", "working", ""); setState(a, "other", "", "blocked", "May I?") }, "?"},
		{"has an error", func(a *app) {
			report(a, "other", "program_status_changed",
				fmt.Sprintf(`{"id":"","record":{"state":"error","updated_at":%q}}`, time.Now().Format(time.RFC3339Nano)))
		}, "✗"},
		{"another session", func(a *app) {
			a.session("session:o").view = otherView()
			a.handleEvent(blockEvent("session:o", "c", "desktop_notification", `{"title":"Build","body":"ok"}`))
			a.handleEvent(blockEvent("session:o", "c", "program_status_changed", `{"id":"x","record":{"state":"blocked"}}`))
		}, "? build"},
	} {
		a, _, out := notifyApp(t)
		c.do(a)
		if out.Len() != 0 {
			t.Errorf("%s: wrote %q to the host terminal", c.name, out.String())
		}
		if line := statusLine(a, 100); c.mark != "" && !strings.Contains(line, c.mark) {
			t.Errorf("%s: no %q in the status line %q", c.name, c.mark, line)
		}
	}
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
