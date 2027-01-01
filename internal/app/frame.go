package app

import (
	"time"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
)

// frameInterval is the shortest time between two frames while the screen
// changes all the time.
const frameInterval = 16 * time.Millisecond

// frameWait returns how long the next frame must wait. A change after a
// quiet time shows at once, and so does an urgent one; other changes join
// the next frame, so heavy output does not spend its time on drawing.
func (a *app) frameWait(now time.Time) time.Duration {
	if a.urgent {
		return 0
	}
	return frameInterval - now.Sub(a.drawn)
}

// maxOutBuf is the most memory that render keeps for its output between
// frames. A full redraw of a large screen with many styles needs more; render
// then makes that buffer for the frame, and drops it after.
const maxOutBuf = 256 << 10

func (a *app) render() {
	a.dirty, a.urgent = false, false
	defer func() { a.drawn = time.Now() }()
	f := a.frame()
	// One write, between the sequences of BeginSync and EndSync, from a
	// buffer that the next frame uses again.
	buf := append(a.outBuf[:0], beginSync...)
	buf = f.AppendFlush(buf, a.prev)
	buf = append(buf, endSync...)
	a.out.Write(buf)
	if cap(buf) > maxOutBuf {
		buf = nil
	}
	a.outBuf = buf
	a.prev, a.spare = f, a.prev
}

// The sequences that term.BeginSync and term.EndSync write.
const (
	beginSync = "\x1b[?2026h"
	endSync   = "\x1b[?2026l"
)

// blankFrame returns an empty frame, in the memory of the frame before the
// last one if it has the same size.
func (a *app) blankFrame(cols, rows int) *screen.Frame {
	f := a.spare
	a.spare = nil
	if f == nil || f.Cols != cols || f.Rows != rows {
		return screen.NewFrame(cols, rows)
	}
	clear(f.Cells)
	f.Cursor = screen.Cursor{}
	return f
}

// frame draws the screen: the layers from back to front, each with its
// borders, the focus ring and its panes, then the status line and an
// open modal.
func (a *app) frame() *screen.Frame {
	size := a.hostSize()
	f := a.blankFrame(size.Cols, size.Rows)
	focused := a.focusedBlock()

	const dimBorder, hotBorder = "\x1b[38;5;238m", "\x1b[32m"
	drawBorder := func(pl layout.Placed, sgr string) {
		o := pl.Outer
		if pl.R.W < o.W { // right border
			for y := o.Y; y < o.Y+o.H; y++ {
				f.Set(o.X+o.W-1, y, screen.Cell{Ch: "┃", SGR: sgr})
			}
		}
		if pl.R.H < o.H { // bottom border
			for x := o.X; x < o.X+o.W; x++ {
				ch := "━"
				if x == o.X+o.W-1 && pl.R.W < o.W {
					ch = "┛"
				}
				f.Set(x, o.Y+o.H-1, screen.Cell{Ch: ch, SGR: sgr})
			}
		}
	}
	front := 0
	for _, pl := range a.layout {
		front = max(front, pl.Layer)
	}
	for layer := 0; layer <= front; layer++ {
		for _, b := range a.boxes {
			if b.Layer == layer {
				drawBox(f, b.Outer, dimBorder)
			}
		}
		for _, pl := range a.layout {
			if pl.Layer == layer {
				drawBorder(pl, dimBorder)
			}
		}
		if pl, ok := a.placedBlock(focused); ok && pl.Layer == layer && len(a.layout) > 1 {
			highlightRing(f, pl.R, hotBorder)
		}
		for _, pl := range a.layout {
			if pl.Layer != layer {
				continue
			}
			p := a.panes[pl.BlockID]
			if p == nil {
				f.Text(pl.R.X, pl.R.Y, "connecting…", "\x1b[2m")
				continue
			}
			a.renderer.Draw(f, p, pl.R, pl.BlockID == focused, &f.Cursor)
			if a.copy != nil && !a.copy.mouse && a.copy.blockID == pl.BlockID && a.search.s != nil {
				markMatches(f, pl.R, a.search.text, wraps(p))
			}
		}
	}
	cursorLayer := -1 // of the pane that gives the cursor
	if pl, ok := a.placedBlock(focused); ok {
		cursorLayer = pl.Layer
	}
	if p := a.copyPane(); p != nil { // in a mouse drag, maybe not the focused pane
		if pl, ok := a.placedBlock(p.BlockID); ok {
			f.Cursor, _ = a.copyCursor(p, pl.R)
			cursorLayer = pl.Layer
		}
	}
	// A floating layer in front of that pane hides the cursor too.
	if cursorLayer >= 0 && a.covered(cursorLayer, f.Cursor.X, f.Cursor.Y) {
		f.Cursor.Visible = false
	}
	a.barSpots = nil
	if a.passing {
		a.drawNotice(f)
	} else {
		a.drawStatus(f)
	}
	if len(a.pending) > 0 || a.modal != nil {
		f.Cursor.Visible = false
	}
	if a.modal != nil {
		a.modal.w.Draw(f) // a prompt shows its own cursor
	}
	return f
}

// drawBox clears the cells of a floating layer, which hide the layers
// behind it, and draws its frame.
func drawBox(f *screen.Frame, o layout.Rect, sgr string) {
	for y := o.Y; y < o.Y+o.H; y++ {
		for x := o.X; x < o.X+o.W; x++ {
			ch := ""
			switch {
			case y == o.Y && x == o.X:
				ch = "┏"
			case y == o.Y && x == o.X+o.W-1:
				ch = "┓"
			case y == o.Y+o.H-1 && x == o.X:
				ch = "┗"
			case y == o.Y+o.H-1 && x == o.X+o.W-1:
				ch = "┛"
			case y == o.Y || y == o.Y+o.H-1:
				ch = "━"
			case x == o.X || x == o.X+o.W-1:
				ch = "┃"
			}
			f.Set(x, y, screen.Cell{Ch: ch, SGR: sgr})
		}
	}
}

// highlightRing colors the border cells around rect r, on every side, so
// the focused pane stands out wherever it sits in the layout.
func highlightRing(f *screen.Frame, r layout.Rect, sgr string) {
	for y := r.Y - 1; y <= r.Y+r.H; y++ {
		for x := r.X - 1; x <= r.X+r.W; x++ {
			if x != r.X-1 && x != r.X+r.W && y != r.Y-1 && y != r.Y+r.H {
				continue
			}
			if c := f.At(x, y); c != nil && isBorder(c.Ch) {
				c.SGR = sgr
			}
		}
	}
}

func isBorder(ch string) bool {
	switch ch {
	case "┃", "━", "┛", "┏", "┓", "┗":
		return true
	}
	return false
}
