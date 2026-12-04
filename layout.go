package main

import (
	"math"

	"github.com/zo-ll/trex/rexapi"
)

type rect struct{ x, y, w, h int }

type placed struct {
	blockID string
	r       rect // the pane's content area
	outer   rect // content plus the right and bottom border
}

// relayout places the active window's panes (placeWindow), claims and
// opens streams for new panes, and asks the server to size each pane to
// its rect.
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
	a.layout = placeWindow(w, W, H)
	var claim []string
	for _, pl := range a.layout {
		if !a.owned[pl.blockID] {
			a.owned[pl.blockID] = true
			claim = append(claim, pl.blockID)
		}
		_, pending := a.opening[pl.blockID]
		if _, ok := a.panes[pl.blockID]; !ok && !pending {
			a.openPane(pl.blockID)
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

// placeWindow maps a window's tiled layout, or its zoomed block, to host
// cells in a W x H area. Each pane gets a right and a bottom border column
// or row, except at the edge of the area.
func placeWindow(w *rexapi.Window, W, H int) []placed {
	var leaves []rexapi.Leaf
	if w.TiledZoomedBlockID != "" {
		leaves = []rexapi.Leaf{{BlockID: w.TiledZoomedBlockID, Rect: [4]float64{0, 0, 1, 1}}}
	} else {
		leaves = w.Tiled().Leaves()
	}
	var out []placed
	for _, lf := range leaves {
		c0 := int(math.Round(lf.Rect[0] * float64(W)))
		c1 := int(math.Round((lf.Rect[0] + lf.Rect[2]) * float64(W)))
		r0 := int(math.Round(lf.Rect[1] * float64(H)))
		r1 := int(math.Round((lf.Rect[1] + lf.Rect[3]) * float64(H)))
		outer := rect{c0, r0, c1 - c0, r1 - r0}
		cw, ch := outer.w, outer.h
		if c1 < W {
			cw--
		}
		if r1 < H {
			ch--
		}
		cw, ch = max(cw, 1), max(ch, 1)
		out = append(out, placed{blockID: lf.BlockID, r: rect{c0, r0, cw, ch}, outer: outer})
	}
	return out
}
