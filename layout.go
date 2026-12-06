package main

import (
	"math"
	"slices"

	"github.com/zo-ll/trex/rexapi"
)

type rect struct{ x, y, w, h int }

func (r rect) has(x, y int) bool { return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h }

type placed struct {
	blockID string
	r       rect // the pane's content area
	outer   rect // content plus the right and bottom border
	layer   int  // its layer's index in the window; later layers are in front
}

// box is the frame of a floating layer on the screen.
type box struct {
	layer int
	outer rect // the frame; the layer's panes are inside it
}

// relayout places the active window's panes (placeWindow), claims new
// panes, and asks the server to size each pane to its rect.
func (a *app) relayout() {
	if a.view == nil {
		return
	}
	size := a.hostSize()
	W, H := size.Cols, size.Rows-1 // last row is the status line
	if W < 2 || H < 2 {
		return
	}
	w := a.view.Active()
	if w == nil {
		a.layout = nil
		return
	}
	a.layout, a.boxes = placeWindow(w, W, H)
	var claim []string
	for _, pl := range a.layout {
		if !a.owned[pl.blockID] {
			a.owned[pl.blockID] = true
			claim = append(claim, pl.blockID)
		}
	}
	if len(claim) > 0 {
		a.send("session.own_block", map[string]any{"block_ids": claim, "mode": "take"})
	}
	for _, pl := range a.layout {
		p := a.panes[pl.blockID]
		if p != nil && p.reqCols == pl.r.w && p.reqRows == pl.r.h {
			continue
		}
		if p != nil {
			p.reqCols, p.reqRows = pl.r.w, pl.r.h
		}
		a.send("com.superlogical.terminal.resize", map[string]any{
			"block_id": pl.blockID,
			"args":     map[string]any{"columns": pl.r.w, "rows": pl.r.h},
		})
	}
	a.prev = nil // full redraw
	a.dirty = true
}

func (a *app) placedBlock(id string) (placed, bool) {
	for _, pl := range a.layout {
		if pl.blockID == id {
			return pl, true
		}
	}
	return placed{}, false
}

// placeWindow maps a window's layers to host cells in a W x H area, from
// back to front. The tiled layer fills the area, or shows its zoomed
// block. Each floating layer that is not minimized gets a frame at its
// bounds, with its panes inside. A zoom in a floating layer shows only
// that block, over the whole area, and so does a focused pane that has no
// room in its layer. Each pane gets a right and a bottom
// border column or row, except at the edge of its area.
func placeWindow(w *rexapi.Window, W, H int) ([]placed, []box) {
	whole, all := rect{0, 0, W, H}, [4]float64{0, 0, 1, 1}
	if z := w.ZoomedBlockID; z != "" && z != w.TiledZoomedBlockID {
		return placeTiled([]rexapi.Leaf{{BlockID: z, Rect: all}}, whole), nil
	}
	var out []placed
	var boxes []box
	for i, l := range w.Layers {
		switch {
		case l.Kind == "tiled":
			leaves := l.Layout.Leaves()
			if w.TiledZoomedBlockID != "" {
				leaves = []rexapi.Leaf{{BlockID: w.TiledZoomedBlockID, Rect: all}}
			}
			out = append(out, placeTiled(leaves, whole)...)
		case l.State == "minimized":
		default: // floating, or a kind that this trex does not know
			o := cells(l.Bounds, whole, all)
			if o.w < 3 || o.h < 3 {
				continue // no room inside a frame
			}
			boxes = append(boxes, box{i, o})
			out = append(out, placeFloating(l.Layout.Leaves(), rect{o.x + 1, o.y + 1, o.w - 2, o.h - 2}, l.Bounds, i)...)
		}
	}
	// The focused pane gets the keys, so it must show: where its layer
	// has no room for it at this size, it shows over the window, as a
	// zoom does.
	if f := w.FocusedBlockID; f != "" && !slices.ContainsFunc(out, func(pl placed) bool { return pl.blockID == f }) {
		return placeTiled([]rexapi.Leaf{{BlockID: f, Rect: all}}, whole), nil
	}
	return out, boxes
}

// cells maps f, as fractions of the window, to the cells of area, which
// shows the part of the window at frame (fractions too).
func cells(f [4]float64, area rect, frame [4]float64) rect {
	at := func(v, from, size float64, n int) int {
		return int(math.Round((v - from) / size * float64(n)))
	}
	c0, c1 := at(f[0], frame[0], frame[2], area.w), at(f[0]+f[2], frame[0], frame[2], area.w)
	r0, r1 := at(f[1], frame[1], frame[3], area.h), at(f[1]+f[3], frame[1], frame[3], area.h)
	return rect{area.x + c0, area.y + r0, c1 - c0, r1 - r0}
}

// placeTiled places the leaves of the tiled layer in area, which is the
// whole window, as trex always has: a pane keeps at least one cell, even
// where its share rounds to none.
func placeTiled(leaves []rexapi.Leaf, area rect) []placed {
	var out []placed
	for _, lf := range leaves {
		outer := cells(lf.Rect, area, [4]float64{0, 0, 1, 1})
		cw, ch := outer.w, outer.h
		if outer.x+outer.w < area.x+area.w {
			cw--
		}
		if outer.y+outer.h < area.y+area.h {
			ch--
		}
		cw, ch = max(cw, 1), max(ch, 1)
		out = append(out, placed{blockID: lf.BlockID, r: rect{outer.x, outer.y, cw, ch}, outer: outer})
	}
	return out
}

// placeFloating places the leaves of a floating layer in area, the inside
// of its frame, which shows the part of the window at frame. A leaf whose
// share rounds to no cell is left out, so no pane reaches past the frame.
func placeFloating(leaves []rexapi.Leaf, area rect, frame [4]float64, layer int) []placed {
	var out []placed
	for _, lf := range leaves {
		outer := cells(lf.Rect, area, frame)
		if outer.w < 1 || outer.h < 1 {
			continue // no cell at all at this size: not placed
		}
		// A pane gives its last column and row to the border with its
		// neighbor, unless that would leave it no content: then the
		// border goes.
		cw, ch := outer.w, outer.h
		if outer.x+outer.w < area.x+area.w && cw > 1 {
			cw--
		}
		if outer.y+outer.h < area.y+area.h && ch > 1 {
			ch--
		}
		out = append(out, placed{blockID: lf.BlockID, r: rect{outer.x, outer.y, cw, ch}, outer: outer, layer: layer})
	}
	return out
}
