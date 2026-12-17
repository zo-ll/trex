package app

import (
	"reflect"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

func TestModalTakesKeysUntilDone(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	answer := ""
	a.prompt("Rename", "ab", func(text string) { answer = text })
	typeKeys(a, "c")
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{Press: true, X: 2, Y: 2}})
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
	if answer != "abc" || a.modal != nil || len(*log) != 0 {
		t.Fatalf("answer=%q open=%v sent=%v", answer, a.modal != nil, *log)
	}
	typeKeys(a, "x")
	if count(*log, "client.key") != 1 {
		t.Fatal("a key after the modal did not reach the program")
	}
}

// A program that got a press before a question opened gets its release.
func TestModalLetsHeldGestureFinish(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	press(a, "w k")
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{X: 3, Y: 2}})
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{Press: true, X: 3, Y: 2}})
	typeKeys(a, "n")
	if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left", "release:left"}) {
		t.Fatalf("got %v", got)
	}
}

func TestCloseWindowAsksFirst(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "w k")
	typeKeys(a, "n")
	if a.modal != nil || len(*log) != 0 {
		t.Fatalf("open=%v sent=%v after no", a.modal != nil, *log)
	}
}

// Another client switches windows while the question is open: the window
// the question named closes, not the new active one.
func TestCloseWindowClosesTheNamedWindow(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "w k")
	v := *a.view
	v.Windows = append(append([]rexapi.Window(nil), v.Windows...), rexapi.Window{WindowID: "w2"})
	v.ActiveWindowID = "w2"
	a.view = &v
	typeKeys(a, "y")
	if len(*log) != 1 || (*log)[0].payload["window_id"] != "w" {
		t.Fatalf("sent %v, want session.close_window for w", *log)
	}
}

// A session switch closes a question about the old session: a later yes
// must not close anything.
func TestSessionSwitchClosesTheQuestion(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "w k")
	if a.modal == nil {
		t.Fatal("no question")
	}
	a.enterSession("session:b", &rexapi.View{SessionID: "session:b", ActiveWindowID: "w",
		Windows: []rexapi.Window{{WindowID: "w"}}})
	typeKeys(a, "y")
	if count(*log, "session.close_window") != 0 || count(*log, "session.detach") != 1 {
		t.Fatalf("sent %v", *log)
	}
}

// Tab and Shift+Tab move through a list, for a phone keyboard without arrows.
func TestTabMovesThroughList(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	p := &widget.Picker{Items: []string{"a", "b", "c"}}
	choice := ""
	a.open(p, func(ok bool) {
		if ok {
			choice = p.Choice()
		}
	})
	for _, k := range []input.Key{{Name: input.KeyTab}, {Name: input.KeyTab}, {Name: input.KeyTab, Mods: input.ModShift}, {Name: input.KeyEnter}} {
		a.handleInput(input.Event{Kind: input.EventKey, Key: k})
	}
	if choice != "b" {
		t.Fatalf("picked %q, want b", choice)
	}
}

// Down on the last item goes to the first, and Up on the first to the last.
func TestListWraps(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	p := &widget.Picker{Items: []string{"a", "b", "c"}}
	a.open(p, func(bool) {})
	key := func(k input.Key, want string) {
		t.Helper()
		a.handleInput(input.Event{Kind: input.EventKey, Key: k})
		if got := p.Choice(); got != want {
			t.Fatalf("after %v: %q, want %q", k, got, want)
		}
	}
	key(input.Key{Name: input.KeyUp}, "c")
	key(input.Key{Name: input.KeyTab}, "a")
	key(input.Key{Name: input.KeyDown}, "b")
	key(input.Key{Name: input.KeyDown}, "c")
	key(input.Key{Name: input.KeyDown}, "a")
	key(input.Key{Name: input.KeyTab, Mods: input.ModShift}, "c")
	key(input.Key{Rune: 'n', Mods: input.ModCtrl}, "a")
}
