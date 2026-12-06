package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
	"go.mitchellh.com/libghostty"
)

// floatingWindow has the tiled block "t" and two floating layers: "a"
// and "b" side by side at [0.1 0.2 0.5 0.4], and "c" in front at
// [0.5 0.5 0.4 0.4]. Leaf rects are window fractions, as Rex sends them.
func floatingWindow() *rexapi.Window {
	return &rexapi.Window{FocusedBlockID: "c", Layers: []rexapi.Layer{
		{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "t"}},
		{Kind: "floating", Bounds: [4]float64{0.1, 0.2, 0.5, 0.4}, Layout: &rexapi.Node{Rect: [4]float64{0.1, 0.2, 0.5, 0.4},
			Split: &rexapi.Split{Direction: "horizontal",
				Before: &rexapi.Node{Rect: [4]float64{0.1, 0.2, 0.25, 0.4}, BlockID: "a"},
				After:  &rexapi.Node{Rect: [4]float64{0.35, 0.2, 0.25, 0.4}, BlockID: "b"}}}},
		{Kind: "floating", Bounds: [4]float64{0.5, 0.5, 0.4, 0.4}, Layout: &rexapi.Node{Rect: [4]float64{0.5, 0.5, 0.4, 0.4}, BlockID: "c"}},
	}}
}

// smallSplitWindow has a floating layer at [0.2 0.2 0.45 0.23] split
// 80/20 one above the other, as the critic's real layer: on a short host
// the lower pane rounds to no row.
func smallSplitWindow() *rexapi.Window {
	return &rexapi.Window{FocusedBlockID: "top", Layers: []rexapi.Layer{
		{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "t"}},
		{Kind: "floating", Bounds: [4]float64{0.2, 0.2, 0.45, 0.23}, Layout: &rexapi.Node{Rect: [4]float64{0.2, 0.2, 0.45, 0.23},
			Split: &rexapi.Split{Direction: "vertical", Ratio: 0.8,
				Before: &rexapi.Node{Rect: [4]float64{0.2, 0.2, 0.45, 0.184}, BlockID: "top"},
				After:  &rexapi.Node{Rect: [4]float64{0.2, 0.384, 0.45, 0.046}, BlockID: "bottom"}}}},
	}}
}

// The mouse finds the pane of the frontmost layer under the pointer; a
// cell on a frame hides the panes behind it.
func TestPaneAtFrontmostLayer(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 80, Rows: 25} } // panes as in TestPlaceWindowFloating
	a.view.Windows[0] = *floatingWindow()
	a.view.Windows[0].WindowID = "w"
	a.relayout()
	for _, c := range []struct {
		x, y int
		want string
	}{{2, 2, "t"}, {10, 7, "a"}, {30, 7, "b"}, {45, 10, "b"}, {45, 15, "c"}, {8, 5, ""}, {40, 12, ""}, {27, 7, ""}} {
		pl, ok := a.paneAt(c.x, c.y)
		if got := pl.BlockID; !ok && got != "" || got != c.want {
			t.Errorf("at %d,%d: %q, want %q", c.x, c.y, got, c.want)
		}
	}
}

// The screen shows each floating layer in its frame, in front of the
// layers behind it.
func TestFrameDrawsFloatingLayers(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 80, Rows: 25} } // panes as in TestPlaceWindowFloating
	a.view.Windows[0] = *floatingWindow()
	a.view.Windows[0].WindowID = "w"
	a.relayout()
	f := a.frame()
	at := func(x, y int) string { return f.At(x, y).Ch }
	for _, c := range []struct {
		x, y int
		want string
	}{{8, 5, "┏"}, {8, 13, "┗"}, {9, 6, "c"}, {28, 6, "c"}, {40, 12, "┏"}, {47, 12, "━"}, {41, 13, "c"}, {0, 0, "c"}} {
		if got := at(c.x, c.y); got != c.want {
			t.Errorf("at %d,%d: %q, want %q", c.x, c.y, got, c.want)
		}
	}
}

// floatingApp shows floatingWindow on an 80x25 host, with the focus on
// block focused.
func floatingApp(t *testing.T, focused string) *app {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 80, Rows: 25} }
	a.view.Windows[0] = *floatingWindow()
	a.view.Windows[0].WindowID = "w"
	a.view.Windows[0].FocusedBlockID = focused
	a.relayout()
	withRenderer(t, a)
	return a
}

// withRenderer gives a test app what frame needs to draw panes.
func withRenderer(t *testing.T, a *app) {
	t.Helper()
	var err error
	if a.renderer, err = pane.NewRenderer(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.renderer.Close)
}

// screenRow writes a frame to a terminal, as the host gets it, and
// returns what that terminal shows in row y, one string per cell.
func screenRow(t *testing.T, f *screen.Frame, y int) []string {
	t.Helper()
	var sb strings.Builder
	f.Flush(&sb, nil)
	term, err := libghostty.NewTerminal(libghostty.WithSize(uint16(f.Cols), uint16(f.Rows)))
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.VTWrite([]byte(sb.String()))
	var row []string
	for x := range f.Cols {
		ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagActive, X: uint16(x), Y: uint32(y)})
		if err != nil {
			t.Fatal(err)
		}
		g, err := ref.Graphemes()
		if err != nil {
			t.Fatal(err)
		}
		var cell strings.Builder
		for _, cp := range g {
			cell.WriteRune(rune(cp))
		}
		row = append(row, cell.String())
	}
	return row
}

// A floating layer in front of the focused pane hides the pane's cursor,
// and the copy-mode cursor, where it covers them.
func TestFloatingLayerHidesCursorBehindIt(t *testing.T) {
	for _, c := range []struct {
		name, at string
		copy     bool
		visible  bool
	}{
		{"cursor in the open", "\x1b[2;2H", false, true},
		{"cursor under the layer", "\x1b[8;12H", false, false},
		{"copy cursor under the layer", "\x1b[8;12H", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := floatingApp(t, "t")
			p := testPane(t, c.at)
			p.BlockID = "t"
			a.panes["t"] = p
			if c.copy {
				a.enterCopy()
			}
			if got := a.frame().Cursor.Visible; got != c.visible {
				t.Fatalf("cursor visible %v, want %v", got, c.visible)
			}
		})
	}
}

// After a resize to a short host, a click on the frame below the small
// pane reaches no pane: the critic clicked at 20,7 on an 80x20 host.
func TestFrameClickAfterNarrowResize(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 80, Rows: 20} }
	a.view.Windows[0] = *smallSplitWindow()
	a.view.Windows[0].WindowID = "w"
	a.relayout()
	if pl, ok := a.paneAt(20, 7); ok {
		t.Fatalf("a click on the frame reached %s at %+v", pl.BlockID, pl.R)
	}
}

// A mouse selection keeps its pane while another client moves the focus
// to a floating layer: the copy cursor under that layer stays hidden.
func TestDragCursorHiddenWhileFocusMoves(t *testing.T) {
	a := floatingApp(t, "t")
	p := testPane(t, "")
	p.BlockID = "t"
	a.panes["t"] = p
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 12, Y: 7}) // under the first layer
	if a.copy == nil || !a.copy.mouse {
		t.Fatal("the drag did not start a selection")
	}
	if a.frame().Cursor.Visible {
		t.Fatal("the copy cursor shows through the layer")
	}
	a.view.Windows[0].FocusedBlockID = "c" // another client focuses the front layer
	a.relayout()
	if a.copy == nil {
		t.Fatal("the selection ended")
	}
	if a.frame().Cursor.Visible {
		t.Fatal("after the focus moved, the copy cursor shows through the layer")
	}
}

// A wide glyph whose second cell is past the pane's right edge is not
// drawn, so the border next to the pane stays in its column on the host.
func TestWideGlyphAtPaneEdgeKeepsTheBorder(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 80, Rows: 25} }
	a.relayout()
	withRenderer(t, a)
	edge := a.layout[0].R.W // the border column right of "left"
	p := testPane(t, fmt.Sprintf("\x1b[1;%dH界", edge))
	p.BlockID = "left"
	a.panes["left"] = p
	row := screenRow(t, a.frame(), 0)
	if row[edge] != "┃" {
		t.Fatalf("host row 0 has %q at the border column %d: %q", row[edge], edge, row[edge-2:edge+3])
	}
}

// In a window that is too small for its panes, the mouse goes to the pane that
// the user sees in a cell.
func TestMouseGoesToTheVisiblePane(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	r := layout.Rect{X: 0, Y: 5, W: 10, H: 1}
	a.layout = []layout.Placed{{BlockID: "left", R: r}, {BlockID: "right", R: r}}
	withRenderer(t, a)
	a.panes["left"], a.panes["right"] = testPane(t, "LLLL"), testPane(t, "RRRR")
	seen := a.frame().At(0, 5).Ch
	pl, ok := a.paneAt(0, 5)
	if !ok || seen != "R" || pl.BlockID != "right" {
		t.Errorf("the user sees %q, and the mouse goes to %q", seen, pl.BlockID)
	}
}
