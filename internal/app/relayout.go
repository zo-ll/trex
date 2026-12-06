package app

import "github.com/zo-ll/trex/internal/layout"

// relayout places the active window's panes (layout.Place), claims new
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
	a.layout, a.boxes = layout.Place(w, W, H)
	var claim []string
	for _, pl := range a.layout {
		if !a.owned[pl.BlockID] {
			a.owned[pl.BlockID] = true
			claim = append(claim, pl.BlockID)
		}
	}
	if len(claim) > 0 {
		// A pane that the user opens in another client belongs to that one.
		// This client then only gets in line for it.
		mode := "request"
		if a.acted() {
			mode = "take"
		}
		a.send("session.own_block", map[string]any{"block_ids": claim, "mode": mode})
	}
	if w.WindowID != a.laidOut {
		a.laidOut = w.WindowID
		if a.acted() {
			a.takeBack() // the user switched to this window
		}
	}
	for _, pl := range a.layout {
		p := a.panes[pl.BlockID]
		if p != nil && p.ReqCols == pl.R.W && p.ReqRows == pl.R.H {
			continue
		}
		if p != nil {
			p.ReqCols, p.ReqRows = pl.R.W, pl.R.H
		}
		a.send("com.superlogical.terminal.resize", map[string]any{
			"block_id": pl.BlockID,
			"args":     map[string]any{"columns": pl.R.W, "rows": pl.R.H},
		})
	}
	a.prev = nil // full redraw
	a.dirty = true
}

func (a *app) placedBlock(id string) (layout.Placed, bool) {
	for _, pl := range a.layout {
		if pl.BlockID == id {
			return pl, true
		}
	}
	return layout.Placed{}, false
}
