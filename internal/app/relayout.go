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
	before := a.layout
	if w == nil {
		a.layout = nil
		a.releaseHidden(before)
		a.snaps.setVisible(nil)
		return
	}
	a.layout, a.boxes = layout.Place(w, W, H)
	a.releaseHidden(before)
	shown := make(map[string]bool, len(a.layout))
	for _, pl := range a.layout {
		shown[pl.BlockID] = true
	}
	a.snaps.setVisible(shown) // their snapshots come first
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

// releaseHidden frees what the panes that left the screen keep to draw: they
// were in before and are not in a.layout now. trex draws only the panes in
// a.layout, so they need nothing to draw until they are in it again; then
// the first draw reads their screens again, which is about 1.5 ms for a
// full pane of colored text.
func (a *app) releaseHidden(before []layout.Placed) {
	shown := make(map[string]bool, len(a.layout))
	for _, pl := range a.layout {
		shown[pl.BlockID] = true
	}
	for _, pl := range before {
		if p := a.panes[pl.BlockID]; p != nil && !shown[pl.BlockID] {
			p.Release()
		}
	}
}
