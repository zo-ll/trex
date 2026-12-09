package pane

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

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

// Renderer reads the screens of panes and draws them. One Renderer serves all
// panes. Like them, it belongs to the main loop.
type Renderer struct {
	ri *libghostty.RenderStateRowIterator
	rc *libghostty.RenderStateRowCells
	// plain holds the cells without a style that were read, and styled those
	// with a style in the row that is being read, by their packed value.
	// Equal values look the same, so each needs its calls into C only once.
	// A style is a number that has a meaning only near its row.
	plain, styled map[uint64]cell
	text          []byte // scratch space for the text of a cell
	// The look of the text of a pane that is not ready, and of the selection:
	// its SGR, and whether it flips the reverse video of each cell.
	connecting, selection string
	flip                  bool
}

// SetLooks sets the look of the text of a pane that is not ready, and of the
// selection: its SGR, and whether it flips the reverse video of each cell.
// A pane shows the new look of its selection after Pane.Reread.
func (d *Renderer) SetLooks(connecting, selection string, flip bool) {
	if d != nil {
		d.connecting, d.selection, d.flip = connecting, selection, flip
	}
}

// cell is a cell as it looks without a selection.
type cell struct {
	screen.Cell
	inverse bool
	linked  bool // it has a hyperlink, which is not part of the packed value
	spacer  bool // no character of its own: it belongs to a wide one
}

// maxPlain limits the memory of Renderer.plain.
const maxPlain = 4096

// NewRenderer returns a Renderer, which the caller must close.
func NewRenderer() (*Renderer, error) {
	ri, err := libghostty.NewRenderStateRowIterator()
	if err != nil {
		return nil, err
	}
	rc, err := libghostty.NewRenderStateRowCells()
	if err != nil {
		ri.Close()
		return nil, err
	}
	return &Renderer{ri: ri, rc: rc, plain: map[uint64]cell{}, styled: map[uint64]cell{}, flip: true}, nil
}

// Close frees the state in libghostty.
func (d *Renderer) Close() {
	d.ri.Close()
	d.rc.Close()
}

// update brings p.rows up to date with the terminal. It reads only the rows
// that changed since the last update: a key often changes one row.
func (d *Renderer) update(p *Pane) error {
	if err := p.rs.Update(p.Term); err != nil {
		return err
	}
	if p.reread {
		if err := p.rs.SetDirty(libghostty.RenderStateDirtyFull); err != nil {
			return err
		}
		p.reread = false
	}
	if err := p.rs.RowIterator(d.ri); err != nil {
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
		y, ok := d.ri.NextDirty()
		if !ok {
			break
		}
		if int(y) >= len(p.rows) {
			continue
		}
		// After an error the rows stay dirty, so the next update reads them.
		if p.rows[y], err = d.readRow(p, int(y), p.rows[y][:0]); err != nil {
			return err
		}
	}
	return p.rs.Clean()
}

// readRow appends the cells of the current row, row y of the viewport, to row.
func (d *Renderer) readRow(p *Pane, y int, row []screen.Cell) ([]screen.Cell, error) {
	raw, err := d.ri.CellsRaw()
	if err != nil {
		return row, err
	}
	if err := d.ri.Cells(d.rc); err != nil {
		return row, err
	}
	sel, err := d.ri.Selection()
	if err != nil {
		return row, err
	}
	clear(d.styled)
	for x := range raw.Len() {
		v := raw.Cell(x).PackedValue()
		c, ok := d.plain[v]
		if !ok {
			c, ok = d.styled[v]
		}
		if !ok {
			if c, err = d.readCell(x, v); err != nil {
				return row, err
			}
		}
		if sel != nil && x >= int(sel.StartX) && x <= int(sel.EndX) && !c.spacer {
			// A selection that flips inverse video also shows on text
			// that is already inverse.
			c.SGR += d.selection
			if d.flip && c.inverse {
				c.SGR += "\x1b[27m"
			} else if d.flip {
				c.SGR += "\x1b[7m"
			}
		}
		if c.linked && !c.spacer {
			c.Link = link(p.Term, x, y)
		}
		row = append(row, c.Cell)
	}
	return row, nil
}

// link returns the hyperlink of a cell in the viewport, or "".
func link(t *libghostty.Terminal, x, y int) string {
	ref, err := t.GridRef(libghostty.Point{Tag: libghostty.PointTagViewport, X: uint16(x), Y: uint32(y)})
	if err != nil {
		return ""
	}
	uri, _ := ref.HyperlinkURI()
	return uri
}

// readCell reads the cell in column x of the current row, whose packed value
// is v, and remembers it.
func (d *Renderer) readCell(x int, v uint64) (c cell, err error) {
	if err := d.rc.Select(uint16(x)); err != nil {
		return c, err
	}
	raw, err := d.rc.Raw()
	if err != nil {
		return c, err
	}
	wide, err := raw.Wide()
	if err != nil {
		return c, err
	}
	styled := false
	switch wide {
	case libghostty.CellWideSpacerTail:
		c.Cont, c.spacer = true, true
	case libghostty.CellWideSpacerHead:
		c.spacer = true
	default:
		if d.text, err = d.rc.AppendGraphemes(d.text[:0]); err != nil {
			return c, err
		}
		c.Ch = string(d.text)
		st, err := d.rc.Style()
		if err != nil {
			return c, err
		}
		c.SGR, c.inverse = styleSGR(st), st.Inverse()
		if c.linked, err = raw.HasHyperlink(); err != nil {
			return c, err
		}
		if styled, err = d.rc.HasStyling(); err != nil {
			return c, err
		}
		if utf8.RuneCount(d.text) > 1 {
			return c, nil // the value has only the first rune of the text
		}
	}
	if styled {
		d.styled[v] = c
		return c, nil
	}
	if len(d.plain) >= maxPlain {
		clear(d.plain)
	}
	d.plain[v] = c
	return c, nil
}

// Draw draws pane p at r. For the focused pane, it sets cur to its cursor.
func (d *Renderer) Draw(f *screen.Frame, p *Pane, r layout.Rect, focused bool, cur *screen.Cursor) {
	if !p.Ready() {
		f.Text(r.X, r.Y, "connecting…", d.connecting)
		return
	}
	if err := d.update(p); err != nil {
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
