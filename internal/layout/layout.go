// Package layout places the panes of a Rex window on the screen.
package layout

import (
	"math"
	"slices"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Rect is a rectangle of screen cells.
type Rect struct{ X, Y, W, H int }

// Has reports whether the cell x, y is in r.
func (r Rect) Has(x, y int) bool { return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H }

// Placed is a pane and its place on the screen.
type Placed struct {
	BlockID string
	R       Rect // the pane's content area
	Outer   Rect // content plus the right and bottom border, or its frame
	Layer   int  // its layer's index in the window; later layers are in front
	Framed  bool // the pane has its own frame on all four sides of R
}

// Options say how panes look in the tiled layer. Framed gives each pane its
// own frame, if it has room for one. Gaps leaves a blank column and row
// between two framed panes.
type Options struct{ Framed, Gaps bool }

// Box is the frame of a floating layer on the screen.
type Box struct {
	Layer int
	Outer Rect // the frame; the layer's panes are inside it
}

// Place maps a window's layers to host cells in a W x H area, from
// back to front. The tiled layer fills the area, or shows its zoomed
// block. Each floating layer that is not minimized gets a frame at its
// bounds, with its panes inside. A zoom in a floating layer shows only
// that block, over the whole area, and so does a focused floating pane
// that cannot be seen. Each pane gets a right and a bottom
// border column or row, except at the edge of its area. With opt.Framed, each
// pane of the tiled layer, and a pane that shows over the window, gets its
// own frame instead, if it has room for one, and with opt.Gaps a blank
// column and row before its neighbor.
func Place(w *rexapi.Window, W, H int, opt Options) ([]Placed, []Box) {
	whole, all := Rect{0, 0, W, H}, [4]float64{0, 0, 1, 1}
	if z := w.ZoomedBlockID; z != "" && z != w.TiledZoomedBlockID {
		return placeTiled([]rexapi.Leaf{{BlockID: z, Rect: all}}, whole, opt), nil
	}
	var out []Placed
	var boxes []Box
	for i, l := range w.Layers {
		switch {
		case l.Kind == "tiled":
			leaves := l.Layout.Leaves()
			if w.TiledZoomedBlockID != "" {
				leaves = []rexapi.Leaf{{BlockID: w.TiledZoomedBlockID, Rect: all}}
			}
			out = append(out, placeTiled(leaves, whole, opt)...)
		case l.State == "minimized": // hidden
		default: // floating, or a kind that this trex does not know
			o := cells(l.Bounds, whole, all)
			if o.W < 3 || o.H < 3 {
				continue // no room inside a frame
			}
			boxes = append(boxes, Box{i, o})
			out = append(out, placeFloating(l.Layout.Leaves(), Rect{o.X + 1, o.Y + 1, o.W - 2, o.H - 2}, l.Bounds, i)...)
		}
	}
	// The focused pane gets the keys, so it must show. A focused pane of
	// a floating layer with no cell in sight, because its layer has no
	// room at this size or layers in front cover it, shows over the
	// window, as a zoom does.
	if f := w.FocusedBlockID; f != "" && floats(w, f) && !InSight(out, boxes, f) {
		return placeTiled([]rexapi.Leaf{{BlockID: f, Rect: all}}, whole, opt), nil
	}
	return out, boxes
}

// floats reports whether block id is in a floating layer of w.
func floats(w *rexapi.Window, id string) bool {
	for _, l := range w.Layers {
		if l.Kind != "tiled" && slices.ContainsFunc(l.Layout.Leaves(), func(lf rexapi.Leaf) bool { return lf.BlockID == id }) {
			return true
		}
	}
	return false
}

// InSight reports whether the pane of block id is placed and has a cell
// that no frame of a layer in front covers.
func InSight(out []Placed, boxes []Box, id string) bool {
	for _, pl := range out {
		if pl.BlockID != id {
			continue
		}
		for y := pl.R.Y; y < pl.R.Y+pl.R.H; y++ {
			for x := pl.R.X; x < pl.R.X+pl.R.W; x++ {
				if !CoveredBy(boxes, pl.Layer, x, y) {
					return true
				}
			}
		}
	}
	return false
}

// CoveredBy reports whether the frame of a layer in front of layer
// covers the cell x, y.
func CoveredBy(boxes []Box, layer, x, y int) bool {
	for _, b := range boxes {
		if b.Layer > layer && b.Outer.Has(x, y) {
			return true
		}
	}
	return false
}

// cells maps f, as fractions of the window, to the cells of area, which
// shows the part of the window at frame (fractions too).
func cells(f [4]float64, area Rect, frame [4]float64) Rect {
	at := func(v, from, size float64, n int) int {
		return int(math.Round((v - from) / size * float64(n)))
	}
	c0, c1 := at(f[0], frame[0], frame[2], area.W), at(f[0]+f[2], frame[0], frame[2], area.W)
	r0, r1 := at(f[1], frame[1], frame[3], area.H), at(f[1]+f[3], frame[1], frame[3], area.H)
	return Rect{area.X + c0, area.Y + r0, c1 - c0, r1 - r0}
}

// placeTiled places the leaves of the tiled layer in area, which is the
// whole window, as trex always has: a pane keeps at least one cell, even
// where its share rounds to none. With opt.Framed, a pane with room for a
// frame and a cell inside it, after the gap of opt.Gaps, gets its own frame.
func placeTiled(leaves []rexapi.Leaf, area Rect, opt Options) []Placed {
	var out []Placed
	for _, lf := range leaves {
		outer := cells(lf.Rect, area, [4]float64{0, 0, 1, 1})
		frame := outer
		if opt.Gaps { // a blank column and row before the next pane
			if frame.X+frame.W < area.X+area.W {
				frame.W--
			}
			if frame.Y+frame.H < area.Y+area.H {
				frame.H--
			}
		}
		if opt.Framed && frame.W >= 3 && frame.H >= 3 {
			r := Rect{frame.X + 1, frame.Y + 1, frame.W - 2, frame.H - 2}
			out = append(out, Placed{BlockID: lf.BlockID, R: r, Outer: frame, Framed: true})
			continue
		}
		cw, ch := outer.W, outer.H
		if outer.X+outer.W < area.X+area.W {
			cw--
		}
		if outer.Y+outer.H < area.Y+area.H {
			ch--
		}
		cw, ch = max(cw, 1), max(ch, 1)
		out = append(out, Placed{BlockID: lf.BlockID, R: Rect{outer.X, outer.Y, cw, ch}, Outer: outer})
	}
	return out
}

// placeFloating places the leaves of a floating layer in area, the inside
// of its frame, which shows the part of the window at frame. A leaf whose
// share rounds to no cell is left out, so no pane reaches past the frame.
func placeFloating(leaves []rexapi.Leaf, area Rect, frame [4]float64, layer int) []Placed {
	var out []Placed
	for _, lf := range leaves {
		outer := cells(lf.Rect, area, frame)
		if outer.W < 1 || outer.H < 1 {
			continue // no cell at all at this size: not placed
		}
		// A pane gives its last column and row to the border with its
		// neighbor, unless that would leave it no content: then the
		// border goes.
		cw, ch := outer.W, outer.H
		if outer.X+outer.W < area.X+area.W && cw > 1 {
			cw--
		}
		if outer.Y+outer.H < area.Y+area.H && ch > 1 {
			ch--
		}
		out = append(out, Placed{BlockID: lf.BlockID, R: Rect{outer.X, outer.Y, cw, ch}, Outer: outer, Layer: layer})
	}
	return out
}
