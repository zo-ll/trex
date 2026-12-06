package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/zo-ll/tide"
	"go.mitchellh.com/libghostty"
)

// colorSGR returns SGR parameters for a style color. Palette colors 0-15 use
// the host's own theme, so panes match the rest of the desktop.
func colorSGR(c libghostty.StyleColor, bg bool) string {
	switch c.Tag {
	case libghostty.StyleColorPalette:
		i := int(c.Palette)
		switch {
		case i < 8 && !bg:
			return strconv.Itoa(30 + i)
		case i < 8:
			return strconv.Itoa(40 + i)
		case i < 16 && !bg:
			return strconv.Itoa(90 + i - 8)
		case i < 16:
			return strconv.Itoa(100 + i - 8)
		case bg:
			return "48;5;" + strconv.Itoa(i)
		default:
			return "38;5;" + strconv.Itoa(i)
		}
	case libghostty.StyleColorRGB:
		p := "38;2;"
		if bg {
			p = "48;2;"
		}
		return fmt.Sprintf("%s%d;%d;%d", p, c.RGB.R, c.RGB.G, c.RGB.B)
	}
	return ""
}

func styleSGR(s *libghostty.Style) string {
	if s == nil || s.IsDefault() {
		return ""
	}
	var ps []string
	if s.Bold() {
		ps = append(ps, "1")
	}
	if s.Faint() {
		ps = append(ps, "2")
	}
	if s.Italic() {
		ps = append(ps, "3")
	}
	if s.Underline() != libghostty.UnderlineNone {
		ps = append(ps, "4")
	}
	if s.Blink() {
		ps = append(ps, "5")
	}
	if s.Inverse() {
		ps = append(ps, "7")
	}
	if s.Invisible() {
		ps = append(ps, "8")
	}
	if s.Strikethrough() {
		ps = append(ps, "9")
	}
	if v := colorSGR(s.FgColor(), false); v != "" {
		ps = append(ps, v)
	}
	if v := colorSGR(s.BgColor(), true); v != "" {
		ps = append(ps, v)
	}
	if len(ps) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(ps, ";") + "m"
}

func drawPane(f *tide.Frame, p *pane, r rect, ri *libghostty.RenderStateRowIterator, rc *libghostty.RenderStateRowCells, focused bool, cur *tide.Cursor) {
	if !p.ready() {
		f.Text(r.x, r.y, "connecting…", "\x1b[2m")
		return
	}
	if err := p.rs.Update(p.term); err != nil {
		return
	}
	if err := p.rs.RowIterator(ri); err != nil {
		return
	}
	y := 0
	for ri.Next() && y < r.h {
		if err := ri.Cells(rc); err != nil {
			break
		}
		x := 0
		for rc.Next() && x < r.w {
			var c tide.Cell
			if raw, err := rc.Raw(); err == nil {
				wd, err := raw.Wide()
				switch {
				case err != nil:
				case wd == libghostty.CellWideSpacerTail || wd == libghostty.CellWideSpacerHead:
					c.Cont = wd == libghostty.CellWideSpacerTail
					f.Set(r.x+x, r.y+y, c)
					x++
					continue
				case wd == libghostty.CellWideWide && x == r.w-1:
					// Its second cell is past the pane's edge. Drawn, it
					// would push the cells after it, such as a border.
					f.Set(r.x+x, r.y+y, c)
					x++
					continue
				}
			}
			if g, err := rc.Graphemes(); err == nil && len(g) > 0 {
				var sb strings.Builder
				for _, cp := range g {
					sb.WriteRune(rune(cp))
				}
				c.Ch = sb.String()
			}
			inverse := false
			if st, err := rc.Style(); err == nil {
				c.SGR = styleSGR(st)
				inverse = st.Inverse()
			}
			if sel, err := rc.Selected(); err == nil && sel {
				// The selection flips inverse video, so it also shows on
				// text that is already inverse.
				if inverse {
					c.SGR += "\x1b[27m"
				} else {
					c.SGR += "\x1b[7m"
				}
			}
			f.Set(r.x+x, r.y+y, c)
			x++
		}
		y++
	}
	_ = p.rs.SetDirty(libghostty.RenderStateDirtyFalse)

	if !focused {
		return
	}
	cur.Visible = false
	vis, _ := p.rs.CursorVisible()
	has, _ := p.rs.CursorViewportHasValue()
	if !vis || !has {
		return
	}
	cx, _ := p.rs.CursorViewportX()
	cy, _ := p.rs.CursorViewportY()
	if int(cx) >= r.w || int(cy) >= r.h {
		return
	}
	blink, _ := p.rs.CursorBlinking()
	style, _ := p.rs.CursorVisualStyle()
	shape := tide.CursorBlock
	switch style {
	case libghostty.CursorStyleBar:
		shape = tide.CursorBar
	case libghostty.CursorStyleUnderline:
		shape = tide.CursorUnderline
	}
	if blink {
		shape-- // each blinking shape comes just before its steady one
	}
	*cur = tide.Cursor{Visible: true, X: r.x + int(cx), Y: r.y + int(cy), Shape: shape}
}

func (a *app) render() {
	a.dirty = false
	f := a.frame()
	var sb strings.Builder
	tide.BeginSync(&sb)
	f.Flush(&sb, a.prev)
	tide.EndSync(&sb)
	io.WriteString(a.out, sb.String())
	a.prev = f
}

// frame draws the screen: the layers from back to front, each with its
// borders, the focus ring and its panes, then the status line and an
// open modal.
func (a *app) frame() *tide.Frame {
	size := a.hostSize()
	f := tide.NewFrame(size.Cols, size.Rows)
	focused := a.focusedBlock()

	const dimBorder, hotBorder = "\x1b[38;5;238m", "\x1b[32m"
	drawBorder := func(pl placed, sgr string) {
		o := pl.outer
		if pl.r.w < o.w { // right border
			for y := o.y; y < o.y+o.h; y++ {
				f.Set(o.x+o.w-1, y, tide.Cell{Ch: "┃", SGR: sgr})
			}
		}
		if pl.r.h < o.h { // bottom border
			for x := o.x; x < o.x+o.w; x++ {
				ch := "━"
				if x == o.x+o.w-1 && pl.r.w < o.w {
					ch = "┛"
				}
				f.Set(x, o.y+o.h-1, tide.Cell{Ch: ch, SGR: sgr})
			}
		}
	}
	front := 0
	for _, pl := range a.layout {
		front = max(front, pl.layer)
	}
	for layer := 0; layer <= front; layer++ {
		for _, b := range a.boxes {
			if b.layer == layer {
				drawBox(f, b.outer, dimBorder)
			}
		}
		for _, pl := range a.layout {
			if pl.layer == layer {
				drawBorder(pl, dimBorder)
			}
		}
		if pl, ok := a.placedBlock(focused); ok && pl.layer == layer && len(a.layout) > 1 {
			highlightRing(f, pl.r, hotBorder)
		}
		for _, pl := range a.layout {
			if pl.layer != layer {
				continue
			}
			p := a.panes[pl.blockID]
			if p == nil {
				f.Text(pl.r.x, pl.r.y, "connecting…", "\x1b[2m")
				continue
			}
			drawPane(f, p, pl.r, a.ri, a.rc, pl.blockID == focused, &f.Cursor)
		}
	}
	cursorLayer := -1 // of the pane that gives the cursor
	if pl, ok := a.placedBlock(focused); ok {
		cursorLayer = pl.layer
	}
	if p := a.copyPane(); p != nil { // in a mouse drag, maybe not the focused pane
		if pl, ok := a.placedBlock(p.blockID); ok {
			f.Cursor, _ = a.copyCursor(p, pl.r)
			cursorLayer = pl.layer
		}
	}
	// A floating layer in front of that pane hides the cursor too.
	if cursorLayer >= 0 && a.covered(cursorLayer, f.Cursor.X, f.Cursor.Y) {
		f.Cursor.Visible = false
	}
	a.drawStatus(f)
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
func drawBox(f *tide.Frame, o rect, sgr string) {
	for y := o.y; y < o.y+o.h; y++ {
		for x := o.x; x < o.x+o.w; x++ {
			ch := ""
			switch {
			case y == o.y && x == o.x:
				ch = "┏"
			case y == o.y && x == o.x+o.w-1:
				ch = "┓"
			case y == o.y+o.h-1 && x == o.x:
				ch = "┗"
			case y == o.y+o.h-1 && x == o.x+o.w-1:
				ch = "┛"
			case y == o.y || y == o.y+o.h-1:
				ch = "━"
			case x == o.x || x == o.x+o.w-1:
				ch = "┃"
			}
			f.Set(x, y, tide.Cell{Ch: ch, SGR: sgr})
		}
	}
}

// highlightRing colors the border cells around rect r, on every side, so
// the focused pane stands out wherever it sits in the layout.
func highlightRing(f *tide.Frame, r rect, sgr string) {
	for y := r.y - 1; y <= r.y+r.h; y++ {
		for x := r.x - 1; x <= r.x+r.w; x++ {
			if x != r.x-1 && x != r.x+r.w && y != r.y-1 && y != r.y+r.h {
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

func (a *app) drawStatus(f *tide.Frame) {
	y := f.Rows - 1
	base := "\x1b[38;5;245m"
	for x := 0; x < f.Cols; x++ {
		f.Set(x, y, tide.Cell{SGR: base})
	}
	// The right side gets its space first, so a long window list cannot
	// push it off a narrow screen. In it, the indicators (reconnect state,
	// key sequence, [copy]) say what the keys do now, so a notice gets
	// only the space that they leave. The notice comes before [copy]: it
	// may say why a selection ended.
	var lead, mode string
	notice := a.msg
	if a.reconnecting { // from the state, so no key or table can hide it
		lead = "reconnecting…"
	}
	switch {
	case len(a.pending) > 0:
		mode, notice = "["+a.pendingText()+"]", ""
	case a.copy != nil:
		mode = "[copy]"
	}
	room := f.Cols - 1 - tide.DisplayWidth(lead) - tide.DisplayWidth(mode)
	for _, s := range []string{lead, mode} {
		if s != "" {
			room-- // the space after it, or before it
		}
	}
	var parts []string
	for _, s := range []string{lead, strings.TrimRight(fit(notice, room), " "), mode} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	right := strings.Join(parts, " ")
	limit := f.Cols
	if right != "" {
		start := max(0, f.Cols-tide.DisplayWidth(right)-1)
		f.Text(start, y, right, "\x1b[33m")
		limit = start - 1
	}
	// Reverse video takes the text color from the host's background, so
	// the label is as readable as green text in any theme.
	x := textUpTo(f, 0, y, limit, " "+a.view.Label+" ", "\x1b[7;32m")
	x = textUpTo(f, x, y, limit, "│ ", base)
	for i, w := range a.view.Windows {
		label := w.Label
		if label == "" {
			label = "win"
		}
		sgr, num := base, fmt.Sprintf(" %d:", i+1)
		if w.WindowID == a.view.ActiveWindowID {
			sgr, num = "\x1b[1;37m", " •"+num
		}
		// A label and its marks fit as one: the label is cut first, so a
		// whole label never shows without its marks. Marks need their
		// window number: where the number does not fit with them, the
		// list ends, so no mark shows beside another window's label.
		marks := a.windowMarks(&w)
		mw := 0
		for _, m := range marks {
			mw += tide.DisplayWidth(m.text)
		}
		if x+tide.DisplayWidth(num)+mw > limit {
			break
		}
		x = textUpTo(f, x, y, limit-mw, num+label, sgr)
		for _, m := range marks {
			x = textUpTo(f, x, y, limit, m.text, m.sgr)
		}
		x = textUpTo(f, x, y, limit, " ", sgr)
	}
	// The focused pane's title gets the space that is left, if any.
	if p := a.panes[a.focusedBlock()]; p != nil {
		if t := p.title(); t != "" {
			textUpTo(f, max(x+1, limit-1-tide.DisplayWidth(t)), y, limit-1, t, base)
		}
	}
}

// textUpTo writes the longest prefix of s that ends before column limit,
// from column x, and returns the column after it. It writes the prefix in
// one Frame.Text call, so combining marks stay on their base rune.
func textUpTo(f *tide.Frame, x, y, limit int, s, sgr string) int {
	if s = fit(s, limit-x); s == "" {
		return x
	}
	return f.Text(x, y, s, sgr)
}

// fit returns the longest prefix of s that is at most w cells wide. A
// combining mark stays with its base rune.
func fit(s string, w int) string {
	n := 0
	for i, r := range s {
		if n += tide.DisplayWidth(string(r)); n > w {
			return s[:i]
		}
	}
	return s
}
