package app

import (
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/style"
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

func (a *app) render() {
	a.dirty, a.urgent = false, false
	defer func() { a.drawn = time.Now() }()
	f := a.frame()
	var sb strings.Builder
	term.BeginSync(&sb)
	f.Flush(&sb, a.prev)
	term.EndSync(&sb)
	io.WriteString(a.out, sb.String())
	a.prev, a.spare = f, a.prev
}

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

	tiled, floating := a.look("pane.border"), a.look("floating.border")
	drawBorder := func(pl layout.Placed) {
		o, g, sgr := pl.Outer, tiled.Box(), tiled.SGR
		if pl.Framed {
			f.Box(o.X, o.Y, o.W, o.H, g, sgr)
			return
		}
		if pl.R.W < o.W { // right border
			for y := o.Y; y < o.Y+o.H; y++ {
				f.Set(o.X+o.W-1, y, screen.Cell{Ch: g.Vertical, SGR: sgr})
			}
		}
		if pl.R.H < o.H { // bottom border
			for x := o.X; x < o.X+o.W; x++ {
				ch := g.Horizontal
				if x == o.X+o.W-1 && pl.R.W < o.W {
					ch = g.BottomRight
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
		boxed := false // a floating layer
		for _, b := range a.boxes {
			if b.Layer == layer {
				boxed = true
				drawBox(f, b.Outer, floating.Box(), floating.SGR)
			}
		}
		// The panes first: a pane whose share rounds to no cell gets one of
		// its neighbor, and the borders and titles after it keep theirs.
		for _, pl := range a.layout {
			if pl.Layer != layer {
				continue
			}
			p := a.panes[pl.BlockID]
			if p == nil {
				f.Text(pl.R.X, pl.R.Y, "connecting…", a.look("pane.connecting").SGR)
				continue
			}
			a.renderer.Draw(f, p, pl.R, pl.BlockID == focused, &f.Cursor)
			if pl.BlockID != focused && len(a.layout) > 1 {
				a.overInactive(f, pl.R)
			}
			if a.copy != nil && !a.copy.mouse && a.copy.blockID == pl.BlockID && a.search.s != nil {
				markMatches(f, pl.R, a.search.text, a.look("copy.match").SGR, wraps(p))
			}
		}
		for _, pl := range a.layout {
			if pl.Layer == layer {
				drawBorder(pl)
			}
		}
		if pl, ok := a.placedBlock(focused); ok && pl.Layer == layer && (len(a.layout) > 1 || pl.Framed) {
			if boxed {
				highlightRing(f, pl.R, floating.Box(), a.look("floating.border.focused"))
			} else {
				highlightRing(f, pl.R, tiled.Box(), a.look("pane.border.focused"))
			}
		}
		for _, pl := range a.layout {
			if pl.Layer == layer && pl.Framed {
				a.drawTitle(f, pl, pl.BlockID == focused)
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
	if !a.passing {
		a.drawStatus(f)
	}
	if len(a.pending) > 0 || a.modal != nil {
		f.Cursor.Visible = false
	}
	if a.modal != nil {
		a.styleDialog(a.modal.w)
		a.modal.w.Draw(f) // a prompt shows its own cursor
	}
	return f
}

// drawBox clears the cells of a floating layer, which hide the layers
// behind it, and draws its frame with glyphs g.
func drawBox(f *screen.Frame, o layout.Rect, g screen.BoxGlyphs, sgr string) {
	f.Fill(o.X, o.Y, o.W, o.H, screen.Cell{})
	f.Box(o.X, o.Y, o.W, o.H, g, sgr)
}

// highlightRing gives the focused look to the border cells around rect r,
// on every side, so the focused pane stands out wherever it sits in the
// layout. A cell with a glyph of the line set g gets the glyph at the same
// place in the focused set.
func highlightRing(f *screen.Frame, r layout.Rect, g screen.BoxGlyphs, focused style.Look) {
	from, to := boxGlyphs(g), boxGlyphs(focused.Box())
	for y := r.Y - 1; y <= r.Y+r.H; y++ {
		for x := r.X - 1; x <= r.X+r.W; x++ {
			if x != r.X-1 && x != r.X+r.W && y != r.Y-1 && y != r.Y+r.H {
				continue
			}
			c := f.At(x, y)
			if c == nil {
				continue
			}
			if i := slices.Index(from, c.Ch); i >= 0 && c.Ch != "" {
				c.Ch, c.SGR = to[i], focused.SGR
			}
		}
	}
}

// boxGlyphs returns the glyphs of a line set in a fixed order.
func boxGlyphs(g screen.BoxGlyphs) []string {
	return []string{g.Horizontal, g.Vertical, g.TopLeft, g.TopRight, g.BottomLeft, g.BottomRight, g.LeftJoin, g.RightJoin}
}

// overInactive gives the cells at r the look of pane.inactive, over their
// own: what the part does not set keeps the look of the cell.
func (a *app) overInactive(f *screen.Frame, r layout.Rect) {
	over := a.look("pane.inactive").SGR
	if over == "" {
		return
	}
	if a.inactiveOver != over || len(a.inactiveSGR) > 4096 {
		a.inactiveOver, a.inactiveSGR = over, map[string]string{}
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			c := f.At(x, y)
			if c == nil || c.Cont {
				continue
			}
			sgr, ok := a.inactiveSGR[c.SGR]
			if !ok {
				sgr = c.SGR + over
				a.inactiveSGR[c.SGR] = sgr
			}
			c.SGR = sgr
		}
	}
}

// drawTitle writes the title of a pane with its own frame in the top line of
// the frame, as pane.title says: none, the program in the foreground, or the
// name of its folder.
func (a *app) drawTitle(f *screen.Frame, pl layout.Placed, focused bool) {
	b := a.blocks[pl.BlockID]
	if b == nil {
		return
	}
	title := ""
	switch a.style().Setting("pane.title") {
	case "program":
		title = b.program
	case "folder":
		if title = path.Base(b.cwd); b.cwd == "" {
			title = ""
		}
	}
	if title == "" {
		return
	}
	look := a.look("pane.title.text")
	if focused {
		look = a.look("pane.title.text.focused")
	}
	o := pl.Outer
	textUpTo(f, o.X+2, o.Y, o.X+o.W-2, " "+title+" ", look.SGR)
}
