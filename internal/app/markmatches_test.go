package app

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
)

// markMatchesBefore is markMatches before #99, which made a new row and a new
// list of columns for each row: the reference for TestMarkMatchesAsBefore.
func markMatchesBefore(f *screen.Frame, r layout.Rect, find string, wraps func(row int) bool) {
	lower := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + 'a' - 'A'
			}
			return r
		}, s)
	}
	find = lower(find)
	if find == "" {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		var row strings.Builder
		var cells []int
		end, written := 0, 0
		for x := r.X; x < r.X+r.W; x++ {
			c := f.At(x, y)
			if c == nil || c.Cont {
				continue
			}
			ch := c.Ch
			if ch == "" {
				ch = " "
			}
			row.WriteString(lower(ch))
			for range len(ch) {
				cells = append(cells, x)
			}
			if ch != " " {
				end = row.Len()
			}
			if c.Ch != "" {
				written = row.Len()
			}
		}
		if wraps(y - r.Y) {
			end = written
		}
		line := row.String()[:end]
		for from := 0; ; {
			i := strings.Index(line[from:], find)
			if i < 0 {
				break
			}
			from += i
			for x := cells[from]; x <= cells[from+len(find)-1]; x++ {
				f.At(x, y).SGR = matchSGR
			}
			from += len(find)
		}
	}
}

// The marks are those of markMatches before #99, in random frames: ASCII
// letters in both cases, written and unwritten spaces, characters of several
// bytes, combining marks, wide characters with their second cells, cells in
// the style of a selection, lines that wrap, and pane rectangles that are
// narrow, offset, or past the edge of the frame.
func TestMarkMatchesAsBefore(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 9))
	narrow := []string{"", "", " ", " ", "a", "A", "b", "B", "e", "E", "x", "1", "-", "é", "e\u0301", "ß", "λ"}
	wide := []string{"漢", "字", "👍🏽", "🇩🇪", "㩀"} // 㩀 starts with the bytes of é, but 0x20 higher
	styles := []string{"", "", "\x1b[7m", "\x1b[31m", "\x1b[1;4m"}
	for range 5000 {
		f := screen.NewFrame(1+rng.IntN(30), 1+rng.IntN(5))
		var texts []string
		for y := range f.Rows {
			var row strings.Builder
			for x := 0; x < f.Cols; x++ {
				sgr := styles[rng.IntN(len(styles))]
				if rng.IntN(5) == 0 && x+1 < f.Cols {
					ch := wide[rng.IntN(len(wide))]
					f.Set(x, y, screen.Cell{Ch: ch, SGR: sgr})
					f.Set(x+1, y, screen.Cell{SGR: sgr, Cont: true})
					row.WriteString(ch)
					x++
					continue
				}
				ch := narrow[rng.IntN(len(narrow))]
				f.Set(x, y, screen.Cell{Ch: ch, SGR: sgr})
				row.WriteString(ch)
			}
			texts = append(texts, row.String())
		}
		// Text of the frame, so that most searches find something.
		find := texts[rng.IntN(len(texts))]
		if rs := []rune(find); len(rs) > 0 {
			from := rng.IntN(len(rs))
			find = string(rs[from:min(len(rs), from+1+rng.IntN(4))])
		}
		switch rng.IntN(6) {
		case 0:
			find = strings.ToUpper(find)
		case 1:
			find = "  "
		case 2:
			find = strings.Repeat("a", 1+rng.IntN(40)) // longer than a row
		}
		r := layout.Rect{X: rng.IntN(f.Cols+2) - 1, Y: rng.IntN(f.Rows+1) - 1, W: rng.IntN(f.Cols + 3), H: rng.IntN(f.Rows + 2)}
		wrapped := map[int]bool{}
		for y := range r.H {
			wrapped[y] = rng.IntN(2) == 0
		}
		wraps := func(row int) bool { return wrapped[row] }
		want := screen.NewFrame(f.Cols, f.Rows)
		copy(want.Cells, f.Cells)
		markMatchesBefore(want, r, find, wraps)
		markMatches(f, r, find, wraps)
		if !slices.Equal(f.Cells, want.Cells) {
			t.Fatalf("find %q in %q at %+v, wraps %v:\n got %v\nwant %v", find, texts, r, wrapped, f.Cells, want.Cells)
		}
	}
}

// One call makes its two buffers once, for all rows, and asks about a wrap
// only for a row that ends in spaces that a program wrote.
func TestMarkMatchesAllocatesOnce(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the allocations")
	}
	f := screen.NewFrame(120, 40)
	for i := range f.Cells {
		f.Cells[i] = screen.Cell{Ch: string("Eeq"[i%3])}
	}
	asked := 0
	wraps := func(int) bool { asked++; return false }
	r := layout.Rect{W: 120, H: 40}
	if n := testing.AllocsPerRun(20, func() { markMatches(f, r, "e", wraps) }); n > 3 {
		t.Errorf("%v allocations for a frame", n)
	}
	if asked != 0 {
		t.Errorf("asked about %d wraps of rows without written spaces at their end", asked)
	}
	for y := range 40 {
		f.Set(119, y, screen.Cell{Ch: " "})
	}
	markMatches(f, r, "e", wraps)
	if asked != 40 {
		t.Errorf("asked about %d wraps, want 40", asked)
	}
}

// bytesPerCall returns the bytes that f allocates on average.
func bytesPerCall(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range 20 {
		f()
	}
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) / 20
}

// A search text longer than any row costs no copy of it, however long it is.
// A text with more bytes than a row has columns still matches, when the row
// has its bytes: here 30 é of two bytes each in 40 columns.
func TestMarkMatchesLongSearchText(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector changes the allocations")
	}
	f := screen.NewFrame(120, 40)
	for i := range f.Cells {
		f.Cells[i] = screen.Cell{Ch: "e"}
	}
	r := layout.Rect{W: 120, H: 40}
	noWrap := func(int) bool { return false }
	for _, n := range []int{1 << 10, 1 << 16, 1 << 20} {
		for _, c := range []string{"e", "E"} {
			find := strings.Repeat(c, n)
			if b := bytesPerCall(func() { markMatches(f, r, find, noWrap) }); b > 2048 { // the two buffers of a row
				t.Errorf("%d × %s: %d bytes for each frame", n, c, b)
			}
		}
	}
	g := screen.NewFrame(40, 1)
	for x := range 40 {
		g.Set(x, 0, screen.Cell{Ch: "é"})
	}
	markMatches(g, layout.Rect{W: 40, H: 1}, strings.Repeat("é", 30), noWrap)
	if g.At(0, 0).SGR != matchSGR || g.At(29, 0).SGR != matchSGR || g.At(30, 0).SGR == matchSGR {
		t.Error("30 é in a row of 40 é have no mark, or a wrong one")
	}
}
