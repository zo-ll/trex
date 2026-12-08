//go:build integration

package app

import (
	"math"
	"slices"
	"testing"

	"github.com/zo-ll/trex/internal/layout"
)

func (s *stackServer) move(dir string) {
	s.Helper()
	s.a.movePane(map[string]any{"direction": dir})
	s.settle()
}

// pane.move swaps the focused pane, which keeps the focus, and leaves the
// master and stack layout as it is.
func TestMovePane(t *testing.T) {
	s := newStackServer(t)
	for range 3 {
		s.a.splitPane(nil)
		s.settle()
	}
	p := slices.Clone(s.panes(0)) // the focus is on p[3], the last one
	for _, c := range []struct {
		dir  string
		want []string
	}{
		{"down", p},
		{"up", []string{p[0], p[1], p[3], p[2]}},
		{"left", []string{p[3], p[1], p[0], p[2]}},
		{"right", []string{p[1], p[3], p[0], p[2]}},
	} {
		s.move(c.dir)
		w := &s.a.view.Windows[0]
		if got := s.panes(0); !slices.Equal(got, c.want) {
			t.Fatalf("%s: panes %v, want %v", c.dir, got, c.want)
		}
		if w.FocusedBlockID != p[3] || !layout.IsExact(w.Tiled(), .5) {
			t.Errorf("%s: the focus or the layout changed", c.dir)
		}
	}
	// Keys that come faster than the views count from each other.
	for _, dir := range []string{"down", "down", "up", "left"} {
		s.a.movePane(map[string]any{"direction": dir})
	}
	s.settle()
	if got, want := s.panes(0), []string{p[3], p[0], p[1], p[2]}; !slices.Equal(got, want) {
		t.Errorf("after four keys at once: panes %v, want %v", got, want)
	}
	// They do not move a pane that gets the focus meanwhile.
	s.a.movePane(map[string]any{"direction": "right"})
	s.a.movePane(map[string]any{"direction": "down"})
	s.call("session.focus_block", map[string]any{"block_id": p[2]})
	s.settle()
	if got, want := s.panes(0), []string{p[0], p[3], p[1], p[2]}; !slices.Equal(got, want) {
		t.Errorf("after a change of the focus: panes %v, want %v", got, want)
	}
	s.call("session.focus_block", map[string]any{"block_id": p[3]})
	s.settle()
	// A key for the window that is active already does not stop them.
	s.call("session.focus_block", map[string]any{"block_id": p[2]})
	s.settle()
	s.a.movePane(map[string]any{"direction": "up"})
	s.a.movePane(map[string]any{"direction": "up"})
	s.a.focusWindow(map[string]any{"number": 1.0})
	s.settle()
	if got, want := s.panes(0), []string{p[0], p[2], p[3], p[1]}; !slices.Equal(got, want) {
		t.Errorf("two moves and the same window: panes %v, want %v", got, want)
	}
	s.move("down")
	s.move("down")
	// Keys after a change of the focus move the new pane: from the bottom of the
	// stack up to p[1], and that one up and to the left.
	s.a.send("session.focus_block", map[string]any{"block_id": p[2]})
	s.settle()
	s.a.focusPane(map[string]any{"direction": "up"})
	s.a.movePane(map[string]any{"direction": "up"})
	s.a.movePane(map[string]any{"direction": "left"})
	s.a.focusWindow(map[string]any{"number": 1.0}) // it is active already
	s.settle()
	if got, want := s.panes(0), []string{p[1], p[0], p[3], p[2]}; !slices.Equal(got, want) {
		t.Errorf("moves after a focus key: panes %v, want %v", got, want)
	}
	s.call("session.focus_block", map[string]any{"block_id": p[3]})
	s.settle()
	// A zoomed pane does not move.
	s.call("session.zoom_block", map[string]any{})
	s.settle()
	before := s.panes(0)
	s.move("down")
	if w := &s.a.view.Windows[0]; !slices.Equal(s.panes(0), before) || w.ZoomedBlockID != p[3] {
		t.Error("a zoomed pane moved, or its zoom ended")
	}
}

// A floating pane moves and changes its size, and stays inside the window.
func TestMoveAndResizeFloatingPane(t *testing.T) {
	s := newStackServer(t)
	s.a.newFloating(nil)
	s.settle()
	tiled := s.panes(0)
	bounds := func() [4]float64 { return focusedFloating(&s.a.view.Windows[0]).Bounds }
	check := func(step string, want [4]float64) {
		t.Helper()
		got := bounds()
		for i := range got {
			if math.Abs(got[i]-want[i]) > 1e-6 {
				t.Fatalf("%s: bounds %v, want %v", step, got, want)
			}
		}
	}
	resize := func(dir string) {
		s.a.resizePane(map[string]any{"direction": dir})
		s.settle()
	}
	check("new", [4]float64{.1, .15, .8, .7})
	s.move("right")
	check("right", [4]float64{.15, .15, .8, .7})
	for range 5 {
		s.move("right")
		s.move("up")
	}
	check("the corner", [4]float64{.2, 0, .8, .7})
	resize("left")
	check("narrower", [4]float64{.2, 0, .75, .7})
	for range 2 {
		resize("right")
	}
	check("wider, at the edge", [4]float64{.15, 0, .85, .7})
	for range 30 {
		resize("right")
		resize("down")
	}
	check("the whole window", [4]float64{0, 0, 1, 1})
	for range 30 {
		resize("left")
		resize("up")
	}
	size := s.a.hostSize()
	check("the smallest", [4]float64{0, 0, minFloatingCols / float64(size.Cols), minFloatingRows / float64(size.Rows-1)})
	if !slices.Equal(s.panes(0), tiled) {
		t.Error("the tiled panes changed")
	}
}
