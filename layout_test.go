package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/zo-ll/tide"
	"go.mitchellh.com/libghostty"

	"github.com/zo-ll/trex/rexapi"
)

func window(layout *rexapi.Node) *rexapi.Window {
	return &rexapi.Window{Layers: []rexapi.Layer{{Kind: "tiled", Layout: layout}}}
}

func split(dir string, a, b string) *rexapi.Node {
	before := [4]float64{0, 0, 0.5, 1}
	after := [4]float64{0.5, 0, 0.5, 1}
	if dir == "vertical" {
		before = [4]float64{0, 0, 1, 0.5}
		after = [4]float64{0, 0.5, 1, 0.5}
	}
	return &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{
		Direction: dir,
		Before:    &rexapi.Node{Rect: before, BlockID: a},
		After:     &rexapi.Node{Rect: after, BlockID: b},
	}}
}

func TestPlaceWindowSideBySide(t *testing.T) {
	got, _ := placeWindow(window(split("horizontal", "a", "b")), 80, 24)
	want := []placed{
		// a has a right border column at x 39; b reaches the edge.
		{blockID: "a", r: rect{0, 0, 39, 24}, outer: rect{0, 0, 40, 24}},
		{blockID: "b", r: rect{40, 0, 40, 24}, outer: rect{40, 0, 40, 24}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestPlaceWindowStacked(t *testing.T) {
	got, _ := placeWindow(window(split("vertical", "top", "bottom")), 80, 24)
	want := []placed{
		{blockID: "top", r: rect{0, 0, 80, 11}, outer: rect{0, 0, 80, 12}},
		{blockID: "bottom", r: rect{0, 12, 80, 12}, outer: rect{0, 12, 80, 12}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A zoomed block fills the window, and the others are not placed.
func TestPlaceWindowZoomed(t *testing.T) {
	w := window(split("horizontal", "a", "b"))
	w.TiledZoomedBlockID = "b"
	got, _ := placeWindow(w, 80, 24)
	want := []placed{{blockID: "b", r: rect{0, 0, 80, 24}, outer: rect{0, 0, 80, 24}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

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

// Floating layers sit in a frame at their bounds, in front of the tiled
// layer and in layer order. A minimized layer is not placed.
func TestPlaceWindowFloating(t *testing.T) {
	got, boxes := placeWindow(floatingWindow(), 80, 24)
	want := []placed{
		{blockID: "t", r: rect{0, 0, 80, 24}, outer: rect{0, 0, 80, 24}},
		{blockID: "a", r: rect{9, 6, 18, 7}, outer: rect{9, 6, 19, 7}, layer: 1},
		{blockID: "b", r: rect{28, 6, 19, 7}, outer: rect{28, 6, 19, 7}, layer: 1},
		{blockID: "c", r: rect{41, 13, 30, 8}, outer: rect{41, 13, 30, 8}, layer: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placed\n%+v\nwant\n%+v", got, want)
	}
	if want := []box{{1, rect{8, 5, 40, 9}}, {2, rect{40, 12, 32, 10}}}; !reflect.DeepEqual(boxes, want) {
		t.Fatalf("boxes %+v, want %+v", boxes, want)
	}
	w := floatingWindow()
	w.Layers[1].State = "minimized"
	got, boxes = placeWindow(w, 80, 24)
	if len(got) != 2 || got[1].blockID != "c" || len(boxes) != 1 {
		t.Fatalf("with the first layer minimized: %+v %+v", got, boxes)
	}
}

// A zoom in a floating layer shows only that block, over the window. A
// zoom of the tiled layer stays behind the floating layers.
func TestPlaceWindowFloatingZoom(t *testing.T) {
	w := floatingWindow()
	w.ZoomedBlockID = "b"
	got, boxes := placeWindow(w, 80, 24)
	if want := []placed{{blockID: "b", r: rect{0, 0, 80, 24}, outer: rect{0, 0, 80, 24}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("floating zoom: %+v %+v", got, boxes)
	}
	w = floatingWindow()
	w.Layers[0].Layout = split("horizontal", "t", "u")
	w.TiledZoomedBlockID, w.ZoomedBlockID = "u", "u"
	got, _ = placeWindow(w, 80, 24)
	if len(got) != 4 || got[0].blockID != "u" || got[0].r != (rect{0, 0, 80, 24}) || got[3].blockID != "c" {
		t.Fatalf("tiled zoom behind the floating layers: %+v", got)
	}
}

// The mouse finds the pane of the frontmost layer under the pointer; a
// cell on a frame hides the panes behind it.
func TestPaneAtFrontmostLayer(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() tide.Size { return tide.Size{Cols: 80, Rows: 25} } // panes as in TestPlaceWindowFloating
	a.view.Windows[0] = *floatingWindow()
	a.view.Windows[0].WindowID = "w"
	a.relayout()
	for _, c := range []struct {
		x, y int
		want string
	}{{2, 2, "t"}, {10, 7, "a"}, {30, 7, "b"}, {45, 10, "b"}, {45, 15, "c"}, {8, 5, ""}, {40, 12, ""}, {27, 7, ""}} {
		pl, ok := a.paneAt(c.x, c.y)
		if got := pl.blockID; !ok && got != "" || got != c.want {
			t.Errorf("at %d,%d: %q, want %q", c.x, c.y, got, c.want)
		}
	}
}

// The screen shows each floating layer in its frame, in front of the
// layers behind it.
func TestFrameDrawsFloatingLayers(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() tide.Size { return tide.Size{Cols: 80, Rows: 25} } // panes as in TestPlaceWindowFloating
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
	a.sizeHook = func() tide.Size { return tide.Size{Cols: 80, Rows: 25} }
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
	if a.ri, err = libghostty.NewRenderStateRowIterator(); err != nil {
		t.Fatal(err)
	}
	if a.rc, err = libghostty.NewRenderStateRowCells(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.ri.Close(); a.rc.Close() })
}

// screenRow writes a frame to a terminal, as the host gets it, and
// returns what that terminal shows in row y, one string per cell.
func screenRow(t *testing.T, f *tide.Frame, y int) []string {
	t.Helper()
	var sb strings.Builder
	f.Flush(&sb, nil)
	term, err := libghostty.NewTerminal(libghostty.WithSize(uint16(f.Cols), uint16(f.Rows)))
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.VTWrite([]byte(sb.String()))
	rs, err := libghostty.NewRenderState()
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	a := &app{}
	withRenderer(t, a)
	if err := rs.Update(term); err != nil {
		t.Fatal(err)
	}
	if err := rs.RowIterator(a.ri); err != nil {
		t.Fatal(err)
	}
	var row []string
	for i := 0; a.ri.Next(); i++ {
		if i != y {
			continue
		}
		if err := a.ri.Cells(a.rc); err != nil {
			t.Fatal(err)
		}
		for a.rc.Next() {
			g, _ := a.rc.Graphemes()
			var cell strings.Builder
			for _, cp := range g {
				cell.WriteRune(rune(cp))
			}
			row = append(row, cell.String())
		}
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
			p.blockID = "t"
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

// At every host size, each pane of a floating layer stays inside the
// layer's frame, so it can neither draw over the frame nor take clicks
// on it.
func TestFloatingPanesStayInsideTheirFrame(t *testing.T) {
	for W := 10; W <= 100; W++ {
		for H := 4; H <= 40; H++ {
			got, boxes := placeWindow(smallSplitWindow(), W, H)
			for _, pl := range got {
				if pl.layer == 0 {
					continue
				}
				o := boxes[0].outer
				in := rect{o.x + 1, o.y + 1, o.w - 2, o.h - 2}
				if pl.r.x < in.x || pl.r.y < in.y || pl.r.x+pl.r.w > in.x+in.w || pl.r.y+pl.r.h > in.y+in.h {
					t.Fatalf("%dx%d: pane %s at %+v is outside the frame interior %+v", W, H, pl.blockID, pl.r, in)
				}
			}
		}
	}
}

// After a resize to a short host, a click on the frame below the small
// pane reaches no pane: the critic clicked at 20,7 on an 80x20 host.
func TestFrameClickAfterNarrowResize(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() tide.Size { return tide.Size{Cols: 80, Rows: 20} }
	a.view.Windows[0] = *smallSplitWindow()
	a.view.Windows[0].WindowID = "w"
	a.relayout()
	if pl, ok := a.paneAt(20, 7); ok {
		t.Fatalf("a click on the frame reached %s at %+v", pl.blockID, pl.r)
	}
}

// The focused pane gets the keys, so it must show: on a host too small
// for its floating layer's frame, it shows over the window, as a zoom.
func TestFocusedPaneShowsWhenItsLayerHasNoRoom(t *testing.T) {
	w := floatingWindow() // focus on "c"
	got, boxes := placeWindow(w, 80, 5)
	if want := []placed{{blockID: "c", r: rect{0, 0, 80, 5}, outer: rect{0, 0, 80, 5}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("focused pane in a layer with no room: %+v %+v", got, boxes)
	}
	w.FocusedBlockID = "t"
	if got, _ = placeWindow(w, 80, 5); len(got) != 1 || got[0].blockID != "t" {
		t.Fatalf("a placed focused pane needs no fallback: %+v", got)
	}
}

// A thin tiled pane that rounds to one row keeps that row for its content
// and gives up its border, as before floating layers came: it must not
// vanish, or make the focused pane replace the window.
func TestThinTiledPaneKeepsItsRow(t *testing.T) {
	w := &rexapi.Window{FocusedBlockID: "thin", Layers: []rexapi.Layer{{Kind: "tiled",
		Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{Direction: "vertical",
			Before: &rexapi.Node{Rect: [4]float64{0, 0, 1, 0.06}, BlockID: "thin"},
			After:  &rexapi.Node{Rect: [4]float64{0, 0.06, 1, 0.94}, BlockID: "main"}}}}}}
	got, _ := placeWindow(w, 80, 19) // an 80x20 host
	want := []placed{
		{blockID: "thin", r: rect{0, 0, 80, 1}, outer: rect{0, 0, 80, 1}},
		{blockID: "main", r: rect{0, 1, 80, 18}, outer: rect{0, 1, 80, 18}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placed\n%+v\nwant\n%+v", got, want)
	}
}

// A mouse selection keeps its pane while another client moves the focus
// to a floating layer: the copy cursor under that layer stays hidden.
func TestDragCursorHiddenWhileFocusMoves(t *testing.T) {
	a := floatingApp(t, "t")
	p := testPane(t, "")
	p.blockID = "t"
	a.panes["t"] = p
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, Motion: true, X: 12, Y: 7}) // under the first layer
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
	a.sizeHook = func() tide.Size { return tide.Size{Cols: 80, Rows: 25} }
	a.relayout()
	withRenderer(t, a)
	edge := a.layout[0].r.w // the border column right of "left"
	p := testPane(t, fmt.Sprintf("\x1b[1;%dH界", edge))
	p.blockID = "left"
	a.panes["left"] = p
	row := screenRow(t, a.frame(), 0)
	if row[edge] != "┃" {
		t.Fatalf("host row 0 has %q at the border column %d: %q", row[edge], edge, row[edge-2:edge+3])
	}
}

// The tiled layer places its panes as trex always has, also a split that
// rounds to no row: that pane keeps one row (over its neighbor), and no
// fallback replaces the window. The values are those of 16377f5.
func TestTiledSplitRoundingToZeroAsBefore(t *testing.T) {
	w := &rexapi.Window{FocusedBlockID: "tiny", Layers: []rexapi.Layer{{Kind: "tiled",
		Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{Direction: "vertical",
			Before: &rexapi.Node{Rect: [4]float64{0, 0, 1, 0.02}, BlockID: "tiny"},
			After:  &rexapi.Node{Rect: [4]float64{0, 0.02, 1, 0.98}, BlockID: "main"}}}}}}
	got, _ := placeWindow(w, 80, 19)
	want := []placed{
		{blockID: "tiny", r: rect{0, 0, 80, 1}, outer: rect{0, 0, 80, 0}},
		{blockID: "main", r: rect{0, 0, 80, 19}, outer: rect{0, 0, 80, 19}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placed\n%+v\nwant\n%+v", got, want)
	}
}

// A focused floating pane that layers in front cover completely cannot be
// seen, so it shows over the window, like one that has no room; a pane
// with one cell in sight stays in its layer.
func TestCoveredFocusedFloatShowsOverTheWindow(t *testing.T) {
	w := floatingWindow()
	w.Layers[2].Bounds = [4]float64{0, 0, 1, 1} // "c" covers the whole window
	w.Layers[2].Layout.Rect = w.Layers[2].Bounds
	w.FocusedBlockID = "a"
	got, boxes := placeWindow(w, 80, 24)
	if want := []placed{{blockID: "a", r: rect{0, 0, 80, 24}, outer: rect{0, 0, 80, 24}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("covered focused float: %+v %+v", got, boxes)
	}
	w = floatingWindow() // "c" covers part of "b" only
	w.FocusedBlockID = "b"
	if got, _ = placeWindow(w, 80, 24); len(got) != 4 {
		t.Fatalf("a partly covered focused float needs no fallback: %+v", got)
	}
}
