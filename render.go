package main

import (
	"fmt"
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

// cursorState is where to put the host cursor after a frame.
type cursorState struct {
	visible bool
	x, y    int
	shape   int // DECSCUSR value
}

// drawPane copies a pane's visible screen into the frame at rect r.
func drawPane(f *tide.Frame, p *pane, r rect, ri *libghostty.RenderStateRowIterator, rc *libghostty.RenderStateRowCells, focused bool, cur *cursorState) {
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
				if wd, err := raw.Wide(); err == nil && (wd == libghostty.CellWideSpacerTail || wd == libghostty.CellWideSpacerHead) {
					if wd == libghostty.CellWideSpacerTail {
						c.Cont = true
					}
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
			if st, err := rc.Style(); err == nil {
				c.SGR = styleSGR(st)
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
	cur.visible = false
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
	shape := 2
	switch style {
	case libghostty.CursorStyleBar:
		shape = 6
	case libghostty.CursorStyleUnderline:
		shape = 4
	}
	if blink {
		shape--
	}
	*cur = cursorState{visible: true, x: r.x + int(cx), y: r.y + int(cy), shape: shape}
}
