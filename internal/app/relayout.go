package app

import "github.com/zo-ll/trex/internal/layout"

// relayout places the active window's panes (layout.Place), claims new
// panes, and asks the server to size each pane to its rect.
func (a *app) relayout() {
	if a.view == nil {
		return
	}
	size := a.hostSize()
	W, H := size.Cols, a.paneRows(size.Rows)
	if W < 2 || H < 2 {
		return
	}
	w := a.view.Active()
	if w == nil {
		a.layout = nil
		return
	}
	before := a.layout
	a.layout, a.boxes = layout.Place(w, W, H, layout.Options{
		Framed: a.style().Setting("pane.boxes") == "true",
		Gaps:   a.style().Setting("pane.gaps") == "true",
	})
	if top := a.paneTop(); top > 0 { // under the status line
		for i := range a.layout {
			a.layout[i].R.Y += top
			a.layout[i].Outer.Y += top
		}
		for i := range a.boxes {
			a.boxes[i].Outer.Y += top
		}
	}
	opened := a.openedHere(w.WindowID, before)
	var claim []string
	for _, pl := range a.layout {
		if !a.owned[pl.BlockID] {
			a.owned[pl.BlockID] = true
			claim = append(claim, pl.BlockID)
		}
	}
	if len(claim) > 0 {
		// The client that opens a pane owns it from the start. The others
		// only get in line for it.
		mode := "request"
		if opened {
			mode = "take"
		}
		a.send("session.own_block", map[string]any{"block_ids": claim, "mode": mode})
	}
	a.laidOut = w.WindowID
	if opened {
		a.takeBack()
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
