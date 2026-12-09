package layout

import (
	"reflect"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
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
	got, _ := Place(window(split("horizontal", "a", "b")), 80, 24, Options{})
	want := []Placed{
		// a has a right border column at x 39; b reaches the edge.
		{BlockID: "a", R: Rect{0, 0, 39, 24}, Outer: Rect{0, 0, 40, 24}},
		{BlockID: "b", R: Rect{40, 0, 40, 24}, Outer: Rect{40, 0, 40, 24}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestPlaceWindowStacked(t *testing.T) {
	got, _ := Place(window(split("vertical", "top", "bottom")), 80, 24, Options{})
	want := []Placed{
		{BlockID: "top", R: Rect{0, 0, 80, 11}, Outer: Rect{0, 0, 80, 12}},
		{BlockID: "bottom", R: Rect{0, 12, 80, 12}, Outer: Rect{0, 12, 80, 12}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A zoomed block fills the window, and the others are not placed.
func TestPlaceWindowZoomed(t *testing.T) {
	w := window(split("horizontal", "a", "b"))
	w.TiledZoomedBlockID = "b"
	got, _ := Place(w, 80, 24, Options{})
	want := []Placed{{BlockID: "b", R: Rect{0, 0, 80, 24}, Outer: Rect{0, 0, 80, 24}}}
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
	got, boxes := Place(floatingWindow(), 80, 24, Options{})
	want := []Placed{
		{BlockID: "t", R: Rect{0, 0, 80, 24}, Outer: Rect{0, 0, 80, 24}},
		{BlockID: "a", R: Rect{9, 6, 18, 7}, Outer: Rect{9, 6, 19, 7}, Layer: 1},
		{BlockID: "b", R: Rect{28, 6, 19, 7}, Outer: Rect{28, 6, 19, 7}, Layer: 1},
		{BlockID: "c", R: Rect{41, 13, 30, 8}, Outer: Rect{41, 13, 30, 8}, Layer: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placed\n%+v\nwant\n%+v", got, want)
	}
	if want := []Box{{1, Rect{8, 5, 40, 9}}, {2, Rect{40, 12, 32, 10}}}; !reflect.DeepEqual(boxes, want) {
		t.Fatalf("boxes %+v, want %+v", boxes, want)
	}
	w := floatingWindow()
	w.Layers[1].State = "minimized"
	got, boxes = Place(w, 80, 24, Options{})
	if len(got) != 2 || got[1].BlockID != "c" || len(boxes) != 1 {
		t.Fatalf("with the first layer minimized: %+v %+v", got, boxes)
	}
}

// A zoom in a floating layer shows only that block, over the window. A
// zoom of the tiled layer stays behind the floating layers.
func TestPlaceWindowFloatingZoom(t *testing.T) {
	w := floatingWindow()
	w.ZoomedBlockID = "b"
	got, boxes := Place(w, 80, 24, Options{})
	if want := []Placed{{BlockID: "b", R: Rect{0, 0, 80, 24}, Outer: Rect{0, 0, 80, 24}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("floating zoom: %+v %+v", got, boxes)
	}
	w = floatingWindow()
	w.Layers[0].Layout = split("horizontal", "t", "u")
	w.TiledZoomedBlockID, w.ZoomedBlockID = "u", "u"
	got, _ = Place(w, 80, 24, Options{})
	if len(got) != 4 || got[0].BlockID != "u" || got[0].R != (Rect{0, 0, 80, 24}) || got[3].BlockID != "c" {
		t.Fatalf("tiled zoom behind the floating layers: %+v", got)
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
			got, boxes := Place(smallSplitWindow(), W, H, Options{})
			for _, pl := range got {
				if pl.Layer == 0 {
					continue
				}
				o := boxes[0].Outer
				in := Rect{o.X + 1, o.Y + 1, o.W - 2, o.H - 2}
				if pl.R.X < in.X || pl.R.Y < in.Y || pl.R.X+pl.R.W > in.X+in.W || pl.R.Y+pl.R.H > in.Y+in.H {
					t.Fatalf("%dx%d: pane %s at %+v is outside the frame interior %+v", W, H, pl.BlockID, pl.R, in)
				}
			}
		}
	}
}

// The focused pane gets the keys, so it must show: on a host too small
// for its floating layer's frame, it shows over the window, as a zoom.
func TestFocusedPaneShowsWhenItsLayerHasNoRoom(t *testing.T) {
	w := floatingWindow() // focus on "c"
	got, boxes := Place(w, 80, 5, Options{})
	if want := []Placed{{BlockID: "c", R: Rect{0, 0, 80, 5}, Outer: Rect{0, 0, 80, 5}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("focused pane in a layer with no room: %+v %+v", got, boxes)
	}
	w.FocusedBlockID = "t"
	if got, _ = Place(w, 80, 5, Options{}); len(got) != 1 || got[0].BlockID != "t" {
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
	got, _ := Place(w, 80, 19, Options{}) // an 80x20 host
	want := []Placed{
		{BlockID: "thin", R: Rect{0, 0, 80, 1}, Outer: Rect{0, 0, 80, 1}},
		{BlockID: "main", R: Rect{0, 1, 80, 18}, Outer: Rect{0, 1, 80, 18}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placed\n%+v\nwant\n%+v", got, want)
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
	got, _ := Place(w, 80, 19, Options{})
	want := []Placed{
		{BlockID: "tiny", R: Rect{0, 0, 80, 1}, Outer: Rect{0, 0, 80, 0}},
		{BlockID: "main", R: Rect{0, 0, 80, 19}, Outer: Rect{0, 0, 80, 19}},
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
	got, boxes := Place(w, 80, 24, Options{})
	if want := []Placed{{BlockID: "a", R: Rect{0, 0, 80, 24}, Outer: Rect{0, 0, 80, 24}}}; !reflect.DeepEqual(got, want) || boxes != nil {
		t.Fatalf("covered focused float: %+v %+v", got, boxes)
	}
	w = floatingWindow() // "c" covers part of "b" only
	w.FocusedBlockID = "b"
	if got, _ = Place(w, 80, 24, Options{}); len(got) != 4 {
		t.Fatalf("a partly covered focused float needs no fallback: %+v", got)
	}
}

// With framed, each tiled pane has its own frame on all four sides, also a
// zoomed pane, and a pane with no room for one keeps the shared border.
func TestPlaceFramed(t *testing.T) {
	got, _ := Place(window(split("horizontal", "a", "b")), 80, 24, Options{Framed: true})
	want := []Placed{
		{BlockID: "a", R: Rect{1, 1, 38, 22}, Outer: Rect{0, 0, 40, 24}, Framed: true},
		{BlockID: "b", R: Rect{41, 1, 38, 22}, Outer: Rect{40, 0, 40, 24}, Framed: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	w := window(split("horizontal", "a", "b"))
	w.TiledZoomedBlockID = "b"
	got, _ = Place(w, 80, 24, Options{Framed: true})
	if want := []Placed{{BlockID: "b", R: Rect{1, 1, 78, 22}, Outer: Rect{0, 0, 80, 24}, Framed: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("zoomed: got %+v\nwant %+v", got, want)
	}
	// 4 columns: each pane gets 2, too few for a frame and a cell.
	got, _ = Place(window(split("horizontal", "a", "b")), 4, 24, Options{Framed: true})
	for _, pl := range got {
		if pl.Framed {
			t.Errorf("a pane %d columns wide has a frame", pl.Outer.W)
		}
	}
	// A floating layer keeps its one frame.
	got, _ = Place(floatingWindow(), 80, 24, Options{Framed: true})
	for _, pl := range got {
		if pl.Layer > 0 && pl.Framed {
			t.Errorf("floating pane %s has a second frame", pl.BlockID)
		}
	}
}

// With gaps, a blank column or row comes between two framed panes, and none
// at the edge of the window. A pane with no room after its gap has no frame.
func TestPlaceGaps(t *testing.T) {
	gaps := Options{Framed: true, Gaps: true}
	got, _ := Place(window(split("horizontal", "a", "b")), 80, 24, gaps)
	want := []Placed{
		{BlockID: "a", R: Rect{1, 1, 37, 22}, Outer: Rect{0, 0, 39, 24}, Framed: true},
		{BlockID: "b", R: Rect{41, 1, 38, 22}, Outer: Rect{40, 0, 40, 24}, Framed: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("side by side: got %+v\nwant %+v", got, want)
	}
	got, _ = Place(window(split("vertical", "top", "bottom")), 80, 24, gaps)
	if got[0].Outer.H != 11 || got[1].Outer.Y != 12 || got[1].Outer.H != 12 {
		t.Fatalf("stacked: got %+v", got)
	}
	// Gaps alone, without frames, change nothing.
	plain, _ := Place(window(split("horizontal", "a", "b")), 80, 24, Options{})
	if alone, _ := Place(window(split("horizontal", "a", "b")), 80, 24, Options{Gaps: true}); !reflect.DeepEqual(alone, plain) {
		t.Fatalf("gaps without frames: got %+v\nwant %+v", alone, plain)
	}
	// 6 columns: each pane gets 3, and the gap leaves the first 2, too few.
	got, _ = Place(window(split("horizontal", "a", "b")), 6, 24, gaps)
	if got[0].Framed || !got[1].Framed {
		t.Fatalf("narrow: got %+v", got)
	}
}
