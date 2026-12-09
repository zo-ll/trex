package app

import (
	"slices"

	"github.com/zo-ll/trex/internal/rexapi"
)

// A floating terminal is a pane in a layer over the others. Each window has its
// own. Hidden, its programs keep running.

// toggleFloating is one key for the floating terminal of the active window: it
// opens the first one, and after that hides it and shows it again. One that is
// shown without the focus gets the focus.
func (a *app) toggleFloating(args map[string]any) {
	if !a.viewIsCurrent() {
		return // it is still opening or hiding
	}
	w := a.view.Active()
	if w == nil {
		return
	}
	if top := topLayer(w, false); top != nil && !hasBlock(top, w.FocusedBlockID) {
		a.showLayer(top)
	} else if top != nil {
		a.minimizeFloating()
	} else if hidden := topLayer(w, true); hidden != nil {
		a.showLayer(hidden)
	} else {
		a.newFloating(args)
	}
}

// newFloating opens a floating terminal in the middle of the window. width and
// height are its share of the window in percent, 80 and 70 if left out.
func (a *app) newFloating(args map[string]any) {
	share := func(name string, def float64) float64 {
		if v, ok := args[name].(float64); ok && v > 0 && v <= 100 {
			return v / 100
		}
		return def
	}
	w, h := share("width", .8), share("height", .7)
	a.send("session.new_layer", map[string]any{
		"bounds": []float64{(1 - w) / 2, (1 - h) / 2, w, h},
		"layout": a.newShell(), "focus": true,
	})
}

// minimizeFloating hides the floating layer with the focus. If none has it, it
// shows the front one of the hidden layers, or with none hidden, hides the front
// one that is shown.
func (a *app) minimizeFloating() {
	w := a.view.Active()
	if w == nil {
		return
	}
	top := focusedFloating(w)
	if top == nil {
		if hidden := topLayer(w, true); hidden != nil {
			a.showLayer(hidden)
			return
		}
		top = topLayer(w, false)
	}
	switch {
	case top == nil:
	case !a.hasOtherPane(w, top):
		a.status("the window has no other pane to show")
	default:
		a.send("session.set_layer_state", map[string]any{"layer_id": top.LayerID, "state": minimized})
	}
}

// The smallest size that resizeFloating makes, in cells with the frame.
const (
	minFloatingCols = 12
	minFloatingRows = 4
)

// moveFloating moves a floating layer by amount percent of the window, up to the
// edge of the window.
func (a *app) moveFloating(l *rexapi.Layer, dir string, amount float64) {
	i, by, _ := a.floatingStep(dir, amount)
	b := l.Bounds
	b[i] = min(max(b[i]+by, 0), 1-b[i+2])
	a.setBounds(l, b)
}

// resizeFloating makes a floating layer larger (right, down) or smaller (left,
// up) by amount percent of the window. Its left and upper edges stay, until the
// other ones are at the edge of the window.
func (a *app) resizeFloating(l *rexapi.Layer, dir string, amount float64) {
	i, by, least := a.floatingStep(dir, amount)
	b := l.Bounds
	if by < 0 {
		least = min(least, b[i+2]) // a smaller one does not grow
	}
	b[i+2] = min(max(b[i+2]+by, least), 1)
	b[i] = max(min(b[i], 1-b[i+2]), 0)
	a.setBounds(l, b)
}

// floatingStep returns the index in the bounds that a direction changes, by how
// much, at least one cell, and the smallest size, as fractions of the window.
func (a *app) floatingStep(dir string, amount float64) (i int, by, least float64) {
	size := a.hostSize()
	cells, smallest := size.Cols, minFloatingCols
	if dir == "up" || dir == "down" {
		i, cells, smallest = 1, a.paneRows(size.Rows), minFloatingRows
	}
	cell := 1 / float64(max(cells, 1))
	by = max(amount/100, cell)
	if dir == "left" || dir == "up" {
		by = -by
	}
	return i, by, min(float64(smallest)*cell, 1)
}

func (a *app) setBounds(l *rexapi.Layer, b [4]float64) {
	if b != l.Bounds {
		a.send("session.resize_layer", map[string]any{"layer_id": l.LayerID, "bounds": b})
	}
}

// focusedFloating returns the floating layer of w that has the focus, or nil.
func focusedFloating(w *rexapi.Window) *rexapi.Layer {
	for i := range w.Layers {
		if l := &w.Layers[i]; l.Kind != "tiled" && hasBlock(l, w.FocusedBlockID) {
			return l
		}
	}
	return nil
}

const minimized = "minimized"

func (a *app) showLayer(l *rexapi.Layer) {
	a.send("session.set_layer_state", map[string]any{"layer_id": l.LayerID, "state": "normal", "focus": true})
}

// topLayer returns the front floating layer of w that is hidden or not, or nil.
func topLayer(w *rexapi.Window, hidden bool) *rexapi.Layer {
	for i := len(w.Layers) - 1; i >= 0; i-- {
		if l := &w.Layers[i]; l.Kind != "tiled" && l.Layout != nil && (l.State == minimized) == hidden {
			return l
		}
	}
	return nil
}

func hasBlock(l *rexapi.Layer, id string) bool {
	return slices.ContainsFunc(l.Layout.Leaves(), func(lf rexapi.Leaf) bool { return lf.BlockID == id })
}

// hasOtherPane reports whether w shows a pane without the layer l. The server
// hides no layer with the last one.
func (a *app) hasOtherPane(w *rexapi.Window, l *rexapi.Layer) bool {
	return slices.ContainsFunc(w.Layers, func(o rexapi.Layer) bool {
		return o.LayerID != l.LayerID && o.State != minimized && len(o.Layout.Leaves()) > 0
	})
}
