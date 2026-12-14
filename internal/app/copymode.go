package app

import (
	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// copyMode is a vi-style cursor over a pane's screen and scrollback that
// selects text and copies it to the host clipboard. Positions are screen
// coordinates: rows count from the top of the scrollback.
type copyMode struct {
	blockID string
	x, y    int
	sel     bool // v was pressed; the selection runs from ax, ay to x, y
	ax, ay  int
	mouse   bool // a drag started it, and the focus may still be on its way
	size    [2]uint16
}

// copyPane returns the pane in copy mode, and ends copy mode if that pane
// lost the focus or went away. A resize reflows the lines, so the saved
// positions point at other text: keyboard copy mode then starts again at
// the terminal cursor, without a selection, and a drag ends.
func (a *app) copyPane() *pane.Pane {
	if a.copy == nil {
		return nil
	}
	p := a.panes[a.copy.blockID]
	if p == nil || !p.Ready() || !a.copy.mouse && a.copy.blockID != a.focusedBlock() {
		a.exitCopy()
		return nil
	}
	if termSize(p) != a.copy.size {
		mouse, typing := a.copy.mouse, a.search.typing
		a.exitCopy()
		a.status("selection cleared: the pane was resized")
		if mouse {
			return nil
		}
		a.enterCopy()
		a.search.typing = typing && a.copy != nil // the user types on
	}
	return p
}

func termSize(p *pane.Pane) [2]uint16 {
	cols, _ := p.Term.Cols()
	rows, _ := p.Term.Rows()
	return [2]uint16{cols, rows}
}

func (a *app) enterCopy() {
	p := a.panes[a.focusedBlock()]
	if p == nil || !p.Ready() {
		return
	}
	sb, err := p.Term.Scrollbar()
	if err != nil {
		return
	}
	rows, _ := p.Term.Rows()
	cx, _ := p.Term.CursorX()
	cy, _ := p.Term.CursorY()
	a.copy = &copyMode{blockID: p.BlockID, x: int(cx), y: int(sb.Total) - int(rows) + int(cy), size: termSize(p)}
	a.dirty = true
	a.moveCopy(p, 0, 0)
}

func (a *app) exitCopy() {
	a.closeSearch()
	if p := a.panes[a.copy.blockID]; p != nil && p.Ready() {
		_ = p.Term.SetSelection(nil)
		_ = p.Term.ScrollViewportBottom()
	}
	a.copy = nil
	a.dirty = true
}

// copyKey handles a key in copy mode and reports whether it took it.
// Keys with Alt or Super, and keys that mean nothing here, are left for
// the keymap.
func (a *app) copyKey(k input.Key) bool {
	p := a.copyPane()
	if p != nil && a.search.typing {
		a.searchKey(p, k)
		return true
	}
	if p == nil || k.Mods&(input.ModAlt|input.ModSuper) != 0 {
		return false
	}
	rows, _ := p.Term.Rows()
	page := int(rows)
	c := a.copy
	ctrl := k.Mods&input.ModCtrl != 0
	switch {
	case k.Name == input.KeyEscape || k.Rune == 'q' && !ctrl:
		a.exitCopy()
	case k.Name == input.KeyEnter || k.Rune == 'y' && !ctrl:
		a.copySelection(p)
		a.exitCopy()
	case k.Rune == 'v' && !ctrl:
		c.sel, c.ax, c.ay = !c.sel, c.x, c.y
		if !c.sel {
			_ = p.Term.SetSelection(nil)
		}
		a.moveCopy(p, 0, 0)
	case k.Rune == '/' && !ctrl:
		a.startSearch(false)
	case k.Rune == '?' && !ctrl:
		a.startSearch(true)
	case (k.Rune == 'n' || k.Rune == 'N') && !ctrl:
		a.find(p, k.Rune == 'N')
	case k.Name == input.KeyLeft || k.Rune == 'h' && !ctrl:
		a.moveCopy(p, -1, 0)
	case k.Name == input.KeyRight || k.Rune == 'l' && !ctrl:
		a.moveCopy(p, 1, 0)
	case k.Name == input.KeyUp || k.Rune == 'k' && !ctrl:
		a.moveCopy(p, 0, -1)
	case k.Name == input.KeyDown || k.Rune == 'j' && !ctrl:
		a.moveCopy(p, 0, 1)
	case k.Rune == '0' || k.Name == input.KeyHome:
		a.moveCopy(p, -c.x, 0)
	case k.Rune == '$' || k.Name == input.KeyEnd:
		cols, _ := p.Term.Cols()
		a.moveCopy(p, int(cols), 0)
	case k.Rune == 'g' && !ctrl:
		a.moveCopy(p, 0, -c.y)
	case k.Rune == 'G':
		sb, _ := p.Term.Scrollbar()
		a.moveCopy(p, 0, int(sb.Total))
	case ctrl && k.Rune == 'u':
		a.moveCopy(p, 0, -page/2)
	case ctrl && k.Rune == 'd':
		a.moveCopy(p, 0, page/2)
	case ctrl && k.Rune == 'b' || k.Name == input.KeyPageUp:
		a.moveCopy(p, 0, -page)
	case ctrl && k.Rune == 'f' || k.Name == input.KeyPageDown:
		a.moveCopy(p, 0, page)
	default:
		return false
	}
	return true
}

// moveCopy moves the cursor, clamped to the screen, scrolls the viewport
// to keep it in view, and updates the selection.
func (a *app) moveCopy(p *pane.Pane, dx, dy int) {
	c := a.copy
	cols, _ := p.Term.Cols()
	sb, err := p.Term.Scrollbar()
	if err != nil {
		return
	}
	c.x = min(max(c.x+dx, 0), int(cols)-1)
	c.y = min(max(c.y+dy, 0), int(sb.Total)-1)
	switch top := int(sb.Offset); {
	case c.y < top:
		_ = p.Term.ScrollViewportRow(uint(c.y))
	case c.y >= top+int(sb.Len):
		_ = p.Term.ScrollViewportRow(uint(c.y - int(sb.Len) + 1))
	}
	if c.sel {
		start, err1 := p.Term.GridRef(screenPoint(c.ax, c.ay))
		end, err2 := p.Term.GridRef(screenPoint(c.x, c.y))
		if err1 == nil && err2 == nil {
			_ = p.Term.SetSelection(&libghostty.Selection{Start: *start, End: *end})
		}
	}
	a.dirty = true
}

// dragSelect handles a left-button drag or release that trex kept, in a
// gesture that pressed at from: the drag selects text in the pane, as copy
// mode does, and the release copies it and ends copy mode.
func (a *app) dragSelect(d mouseDest, from, m input.Mouse) {
	p := a.panes[d.blockID]
	if p == nil || !p.Ready() {
		return
	}
	sb, err := p.Term.Scrollbar()
	if err != nil {
		return
	}
	r := a.place(d).R
	cell := func(m input.Mouse) (int, int) {
		return min(max(m.X-r.X, 0), r.W-1), int(sb.Offset) + min(max(m.Y-r.Y, 0), r.H-1)
	}
	x, y := cell(m)
	if a.copy == nil || !a.copy.mouse || a.copy.blockID != d.blockID {
		// A drag whose selection ended stays ended until the next press.
		if from.Motion {
			return
		}
		// A release in a different cell can complete a drag without a motion report.
		ax, ay := cell(from)
		if !m.Motion && x == ax && y == ay {
			return
		}
		switch { // a drag replaces a keyboard selection
		case a.copy != nil && a.copy.blockID == d.blockID:
			// Keep the viewport: the drag's cells are on it.
			_ = p.Term.SetSelection(nil)
			a.closeSearch()
			a.copy = nil
		case a.copy != nil:
			a.exitCopy()
		}
		a.copy = &copyMode{blockID: d.blockID, x: ax, y: ay, sel: true, ax: ax, ay: ay, mouse: true, size: termSize(p)}
	} else if a.copyPane() == nil {
		return // resized during the drag
	}
	a.moveCopy(p, x-a.copy.x, y-a.copy.y)
	if !m.Motion {
		a.copySelection(p)
		a.exitCopy()
	}
}

// copySelection puts the selected text on the host clipboard. Lines that
// the terminal wrapped are joined.
func (a *app) copySelection(p *pane.Pane) {
	sel, err := p.Term.Selection()
	if err != nil || sel == nil {
		return
	}
	f, err := libghostty.NewFormatter(p.Term, libghostty.WithFormatterUnwrap(true), libghostty.WithFormatterSelection(sel))
	if err != nil {
		return
	}
	defer f.Close()
	if text, err := f.FormatString(); err == nil && text != "" {
		a.copyToHost(text)
	}
}

// copyCursor returns where the copy mode cursor shows inside the pane at
// r, if it is in view.
func (a *app) copyCursor(p *pane.Pane, r layout.Rect) (screen.Cursor, bool) {
	sb, err := p.Term.Scrollbar()
	if err != nil {
		return screen.Cursor{}, false
	}
	vy := a.copy.y - int(sb.Offset)
	if vy < 0 || vy >= r.H || a.copy.x >= r.W {
		return screen.Cursor{}, false
	}
	return screen.Cursor{Visible: true, X: r.X + a.copy.x, Y: r.Y + vy, Shape: screen.CursorBlock}, true
}

func screenPoint(x, y int) libghostty.Point {
	return libghostty.Point{Tag: libghostty.PointTagScreen, X: uint16(x), Y: uint32(y)}
}
