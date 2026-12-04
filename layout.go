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

// relayout maps the active window's layout to host cells, opens streams for
// new panes and asks the server to size each pane to its rect.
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
	a.layout = a.layout[:0]
	if w == nil {
		return
	}
	var leaves []rexapi.Leaf
	if w.TiledZoomedBlockID != "" {
		leaves = []rexapi.Leaf{{BlockID: w.TiledZoomedBlockID, Rect: [4]float64{0, 0, 1, 1}}}
	} else {
		leaves = w.Tiled().Leaves()
	}
	var claim []string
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
		a.layout = append(a.layout, placed{blockID: lf.BlockID, r: rect{c0, r0, cw, ch}, outer: outer})

		if !a.owned[lf.BlockID] {
			a.owned[lf.BlockID] = true
			claim = append(claim, lf.BlockID)
		}
		_, pending := a.opening[lf.BlockID]
		if _, ok := a.panes[lf.BlockID]; !ok && !pending {
			a.openPane(lf.BlockID)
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
