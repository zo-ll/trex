package pane

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
	"go.mitchellh.com/libghostty"
)

// Draw reads only the rows that changed. After any activity, its result must
// be the same as that of a new Renderer and render state, which read every row.
func TestDrawMatchesFullRead(t *testing.T) {
	d, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	term, err := libghostty.NewTerminal(libghostty.WithSize(20, 8), libghostty.WithMaxScrollbackLines(1000))
	if err != nil {
		t.Fatal(err)
	}
	p := New("", 1, nil)
	if err := p.SetTerminal(term); err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	rnd := rand.New(rand.NewSource(1))
	writes := []string{
		"a", "plain text", "\r\n", "漢字", "e\u0301", "\x1b[1;31mred\x1b[0m", "\x1b[7minverse\x1b[0m",
		"\x1b[2J", "\x1b[K", "\x1b[L", "\x1b[M", "\x1b[2;6r", "\x1b[r", "\x1b[S", "\x1b[T", "\x1bM",
		"\x1b[?1049h", "\x1b[?1049l", "\x1b[44mblue", "\x1b[0m", "\x1b[3P", "\x1b[3@", "\x1b[?5h", "\x1b[?5l",
		"\x1b]4;1;#123456\a", "\x1bc",
		"\x1b]8;;https://a.org\x1b\\link\x1b]8;;\x1b\\", "\x1b]8;;https://b.org\x1b\\link", "\x1b]8;;\x1b\\",
	}
	w, h := 20, 8
	for i := 0; i < 20000; i++ {
		var op string
		switch n := rnd.Intn(20); {
		case n == 0:
			w, h = 5+rnd.Intn(30), 2+rnd.Intn(12)
			op = fmt.Sprint("resize ", w, h)
			if err := term.Resize(uint16(w), uint16(h), 8, 16); err != nil {
				t.Fatal(err)
			}
		case n == 1:
			op = "scroll"
			_ = term.ScrollViewportDelta(rnd.Intn(9) - 4)
		case n == 2:
			op = "bottom"
			_ = term.ScrollViewportBottom()
		case n == 3:
			op = "select"
			selectCells(t, term, rnd, w, h)
		case n == 4:
			op = "unselect"
			_ = term.SetSelection(nil)
		case n < 8:
			op = "move"
			term.VTWrite(fmt.Appendf(nil, "\x1b[%d;%dH", 1+rnd.Intn(h), 1+rnd.Intn(w)))
		default:
			op = writes[rnd.Intn(len(writes))]
			term.VTWrite([]byte(op))
		}
		if rnd.Intn(3) == 0 {
			continue // several changes before a frame
		}
		// The area can be smaller or larger than the terminal, as during a
		// resize.
		r := layout.Rect{X: 1, Y: 1, W: max(1, w+rnd.Intn(5)-2), H: max(1, h+rnd.Intn(3)-1)}
		draw := func(d *Renderer, p *Pane) (*screen.Frame, screen.Cursor) {
			f := screen.NewFrame(r.W+2, r.H+2)
			var cur screen.Cursor
			d.Draw(f, p, r, true, &cur)
			return f, cur
		}
		got, gotCur := draw(d, p)
		rs, err := libghostty.NewRenderState()
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := NewRenderer()
		if err != nil {
			t.Fatal(err)
		}
		want, wantCur := draw(fresh, &Pane{Term: term, rs: rs})
		fresh.Close()
		rs.Close()
		if !slices.Equal(got.Cells, want.Cells) || gotCur != wantCur {
			t.Fatalf("step %d, after %q: the frame differs from a full read", i, op)
		}
	}
}

func selectCells(t *testing.T, term *libghostty.Terminal, rnd *rand.Rand, w, h int) {
	t.Helper()
	at := func() *libghostty.GridRef {
		ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen,
			X: uint16(rnd.Intn(w)), Y: uint32(rnd.Intn(h))})
		if err != nil {
			return nil
		}
		return ref
	}
	if a, b := at(), at(); a != nil && b != nil {
		_ = term.SetSelection(&libghostty.Selection{Start: *a, End: *b})
	}
}

// BenchmarkDraw draws a full 120x40 screen after one key, and after a change
// of every row.
func BenchmarkDraw(b *testing.B) {
	for _, c := range []struct {
		name  string
		write func(i int) string
	}{
		{"one row", func(i int) string { return "\r" + string(rune('a'+i%26)) }},
		{"all rows", func(i int) string { return fmt.Sprintf("\r\n%06d \x1b[%dmsome more text in color\x1b[0m", i, 31+i%7) }},
	} {
		b.Run(c.name, func(b *testing.B) {
			d, err := NewRenderer()
			if err != nil {
				b.Fatal(err)
			}
			defer d.Close()
			term, err := libghostty.NewTerminal(libghostty.WithSize(120, 40))
			if err != nil {
				b.Fatal(err)
			}
			p := New("", 1, nil)
			if err := p.SetTerminal(term); err != nil {
				b.Fatal(err)
			}
			defer p.Close()
			for i := range 60 {
				term.VTWrite(fmt.Appendf(nil, "\r\n%06d the quick brown fox jumps over the lazy dog, again and again", i))
			}
			f := screen.NewFrame(120, 40)
			var cur screen.Cursor
			for i := range b.N {
				term.VTWrite([]byte(c.write(i)))
				d.Draw(f, p, layout.Rect{W: 120, H: 40}, true, &cur)
			}
		})
	}
}

// Links that look the same keep their own targets, also in the scrollback.
func TestDrawLinks(t *testing.T) {
	d, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	term, err := libghostty.NewTerminal(libghostty.WithSize(12, 2), libghostty.WithMaxScrollbackLines(100))
	if err != nil {
		t.Fatal(err)
	}
	p := New("", 1, nil)
	if err := p.SetTerminal(term); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	link := func(uri string) string { return "\x1b]8;;" + uri + "\x1b\\x\x1b]8;;\x1b\\" }
	term.VTWrite([]byte(link("https://a.org") + "x" + link("https://b.org") + "\r\n1\r\n2"))
	row := func() (out []string) {
		f := screen.NewFrame(12, 2)
		var cur screen.Cursor
		d.Draw(f, p, layout.Rect{W: 12, H: 2}, true, &cur)
		for x := range 4 {
			out = append(out, f.At(x, 0).Link)
		}
		return out
	}
	if got := row(); !slices.Equal(got, make([]string, 4)) {
		t.Errorf("links %q in a row without any", got)
	}
	_ = term.ScrollViewportDelta(-1)
	if got, want := row(), []string{"https://a.org", "", "https://b.org", ""}; !slices.Equal(got, want) {
		t.Errorf("links %q, want %q", got, want)
	}
}

// A new look of the selection shows after Reread, also in rows that did not
// change since the last draw.
func TestSelectionTakesANewLookAfterReread(t *testing.T) {
	d, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	term, err := libghostty.NewTerminal(libghostty.WithSize(20, 3))
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.VTWrite([]byte("selected text"))
	p := &Pane{Term: term}
	if p.rs, err = libghostty.NewRenderState(); err != nil {
		t.Fatal(err)
	}
	defer p.rs.Close()
	a, _ := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: 0, Y: 0})
	b, _ := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: 7, Y: 0})
	if err := term.SetSelection(&libghostty.Selection{Start: *a, End: *b}); err != nil {
		t.Fatal(err)
	}
	r := layout.Rect{W: 20, H: 3}
	draw := func() string {
		f := screen.NewFrame(20, 3)
		var cur screen.Cursor
		d.Draw(f, p, r, true, &cur)
		return f.At(0, 0).SGR
	}
	d.SetLooks("", "\x1b[31m", true)
	if got := draw(); got != "\x1b[31m\x1b[7m" {
		t.Fatalf("first look %q", got)
	}
	d.SetLooks("", "\x1b[34m", false)
	if got := draw(); got != "\x1b[31m\x1b[7m" {
		t.Fatalf("before Reread the row is the same: %q", got)
	}
	p.Reread()
	if got := draw(); got != "\x1b[34m" {
		t.Errorf("after Reread: %q, want the new look without the flip", got)
	}
}
