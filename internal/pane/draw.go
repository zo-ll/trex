package pane

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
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

// update brings p.rows up to date with the terminal. It reads only the rows
// that changed since the last update: each cell takes several calls into C,
// and a key often changes one row.
func (p *Pane) update(ri *libghostty.RenderStateRowIterator, rc *libghostty.RenderStateRowCells) error {
	if err := p.rs.Update(p.Term); err != nil {
		return err
	}
	if err := p.rs.RowIterator(ri); err != nil {
		return err
	}
	n, err := p.rs.Rows()
	if err != nil {
		return err
	}
	for len(p.rows) < int(n) {
		p.rows = append(p.rows, nil)
	}
	p.rows = p.rows[:n]
	for {
		y, ok := ri.NextDirty()
		if !ok {
			break
		}
		if int(y) >= len(p.rows) {
			continue
		}
		if err := ri.Cells(rc); err != nil {
			return err // the rows stay dirty, so the next update reads them
		}
		p.rows[y] = p.readRow(p.rows[y][:0], rc)
	}
	return p.rs.Clean()
}

// ascii holds the text of the ASCII cells, so that they need no allocation.
var ascii = func() (a [128]string) {
	for i := range a {
		a[i] = string(rune(i))
	}
	return a
}()

// readRow appends the cells of a row to row.
func (p *Pane) readRow(row []screen.Cell, rc *libghostty.RenderStateRowCells) []screen.Cell {
	for rc.Next() {
		var c screen.Cell
		if raw, err := rc.Raw(); err == nil {
			wd, err := raw.Wide()
			if err == nil && (wd == libghostty.CellWideSpacerTail || wd == libghostty.CellWideSpacerHead) {
				c.Cont = wd == libghostty.CellWideSpacerTail
				row = append(row, c)
				continue
			}
		}
		if b, err := rc.AppendGraphemes(p.text[:0]); err == nil {
			p.text = b
			if len(b) == 1 && b[0] < 128 {
				c.Ch = ascii[b[0]]
			} else {
				c.Ch = string(b)
			}
		}
		inverse := false
		if styled, err := rc.HasStyling(); err != nil || styled {
			if st, err := rc.Style(); err == nil {
				c.SGR = styleSGR(st)
				inverse = st.Inverse()
			}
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
		row = append(row, c)
	}
	return row
}

// Draw draws pane p at r. For the focused pane, it sets cur to its cursor.
func Draw(f *screen.Frame, p *Pane, r layout.Rect, ri *libghostty.RenderStateRowIterator, rc *libghostty.RenderStateRowCells, focused bool, cur *screen.Cursor) {
	if !p.Ready() {
		f.Text(r.X, r.Y, "connecting…", "\x1b[2m")
		return
	}
	if err := p.update(ri, rc); err != nil {
		return
	}
	for y := 0; y < min(r.H, len(p.rows)); y++ {
		row := p.rows[y]
		for x := 0; x < min(r.W, len(row)); x++ {
			c := row[x]
			if x == r.W-1 && x+1 < len(row) && row[x+1].Cont {
				// The second cell of a wide character is past the pane's
				// edge. Drawn, it would push the cells after it, such as a
				// border.
				c = screen.Cell{}
			}
			f.Set(r.X+x, r.Y+y, c)
		}
	}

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
	if int(cx) >= r.W || int(cy) >= r.H {
		return
	}
	blink, _ := p.rs.CursorBlinking()
	style, _ := p.rs.CursorVisualStyle()
	shape := screen.CursorBlock
	switch style {
	case libghostty.CursorStyleBar:
		shape = screen.CursorBar
	case libghostty.CursorStyleUnderline:
		shape = screen.CursorUnderline
	}
	if blink {
		shape-- // each blinking shape comes just before its steady one
	}
	*cur = screen.Cursor{Visible: true, X: r.X + int(cx), Y: r.Y + int(cy), Shape: shape}
}
