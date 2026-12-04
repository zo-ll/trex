package main

import (
	"reflect"
	"testing"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

func TestModalTakesKeysUntilDone(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	answer := ""
	a.prompt("Rename", "ab", func(text string) { answer = text })
	typeKeys(a, "c")
	a.handleInput(tide.Event{Kind: tide.EventMouse, Mouse: tide.Mouse{Press: true, X: 2, Y: 2}})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Name: tide.KeyEnter}})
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
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	press(a, "w k")
	a.handleInput(tide.Event{Kind: tide.EventMouse, Mouse: tide.Mouse{X: 3, Y: 2}})
	a.handleInput(tide.Event{Kind: tide.EventMouse, Mouse: tide.Mouse{Press: true, X: 3, Y: 2}})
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
// must not destroy the new one.
func TestSessionSwitchClosesTheQuestion(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "s k")
	if a.modal == nil {
		t.Fatal("no question")
	}
	a.enterSession("session:b", &rexapi.View{SessionID: "session:b", ActiveWindowID: "w",
		Windows: []rexapi.Window{{WindowID: "w"}}})
	typeKeys(a, "y")
	if count(*log, "session.destroy") != 0 || count(*log, "session.detach") != 1 {
		t.Fatalf("sent %v", *log)
	}
}
