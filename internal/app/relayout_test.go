package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/screen"
)

// A pane keeps what it needs to draw only while it is on the screen. A
// window that leaves the screen releases its panes at once, and shows them
// again in full when it comes back.
func TestHiddenPanesAreReleased(t *testing.T) {
	a, _ := twoWindows(t)
	for _, id := range []string{"left", "right", "other"} {
		a.panes[id] = testPane(t, "text-"+id)
	}
	withRenderer(t, a)
	drawable := func(want map[string]bool) {
		t.Helper()
		for id, w := range want {
			if got := a.panes[id].Drawable(); got != w {
				t.Errorf("pane %s: drawable %v, want %v", id, got, w)
			}
		}
	}
	show := func(window string) {
		a.view.ActiveWindowID = window
		a.relayout()
	}

	show("w")
	a.frame()
	// "other" was never shown, so it has nothing to release.
	drawable(map[string]bool{"left": true, "right": true, "other": false})

	show("w2")
	drawable(map[string]bool{"left": false, "right": false}) // before any draw
	if f := a.frame(); !frameHas(t, f, "text-other") {
		t.Error("window w2 does not show its pane")
	}
	drawable(map[string]bool{"left": false, "right": false, "other": true})

	show("w")
	drawable(map[string]bool{"other": false})
	f := a.frame()
	for _, s := range []string{"text-left", "text-right"} {
		if !frameHas(t, f, s) {
			t.Errorf("window w shows no %q after it came back", s)
		}
	}
	drawable(map[string]bool{"left": true, "right": true, "other": false})
}

// frameHas reports whether a row of the frame, as the host shows it, has s.
func frameHas(t *testing.T, f *screen.Frame, s string) bool {
	t.Helper()
	for y := range f.Rows {
		if strings.Contains(strings.Join(screenRow(t, f, y), ""), s) {
			return true
		}
	}
	return false
}
