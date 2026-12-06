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
// be the same as that of a new render state, which reads every row.
func TestDrawMatchesFullRead(t *testing.T) {
	ri, err := libghostty.NewRenderStateRowIterator()
	if err != nil {
		t.Fatal(err)
	}
	defer ri.Close()
	rc, err := libghostty.NewRenderStateRowCells()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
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
		draw := func(p *Pane) (*screen.Frame, screen.Cursor) {
			f := screen.NewFrame(r.W+2, r.H+2)
			var cur screen.Cursor
			Draw(f, p, r, ri, rc, true, &cur)
			return f, cur
		}
		got, gotCur := draw(p)
		rs, err := libghostty.NewRenderState()
		if err != nil {
			t.Fatal(err)
		}
		want, wantCur := draw(&Pane{Term: term, rs: rs})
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
