package app

import (
	"testing"

	"github.com/zo-ll/tide/input"
)

// A window that leaves the session gives its programs the release of a held
// button, and only those. The physical release then goes nowhere.
func TestReleaseInWindow(t *testing.T) {
	a, log := twoWindows(t)
	a.relayout()
	a.panes["left"] = testPane(t, "\x1b[?1002h\x1b[?1006h")
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{X: 2, Y: 2, Press: true}})
	*log = nil
	a.releaseIn(&a.view.Windows[1])
	if len(*log) != 0 || len(a.held) != 1 {
		t.Fatalf("another window: sent %q, held %v", methods(*log), a.held)
	}
	a.releaseIn(&a.view.Windows[0])
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{X: 2, Y: 2}})
	if got := methods(*log); got != "block.event" || len(a.held) != 0 {
		t.Fatalf("sent %q, held %v: want one release", got, a.held)
	}
}
