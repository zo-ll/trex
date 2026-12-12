package app

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// nativeFind is find before #102: all matches from the search of libghostty,
// as points, and the next one after or before the cursor, with the points in
// order. It returns the match and the notice, or found false. A match that
// starts in a run of blank cells is at its real cell (see correctBlank).
func nativeFind(t *testing.T, term *libghostty.Terminal, text string, back bool, cx, cy int) (m matchAt, notice string, found bool) {
	return nativeFindIn(t, term, text, back, cx, cy, true)
}

func nativeFindIn(t *testing.T, term *libghostty.Terminal, text string, back bool, cx, cy int, correct bool) (m matchAt, notice string, found bool) {
	t.Helper()
	s, err := libghostty.NewSearch(term)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetNeedle([]byte(text))
	s.Run()
	ms, _ := s.Matches()
	if len(ms) == 0 {
		return m, "", false
	}
	pts := make([]matchAt, len(ms)) // from the newest to the oldest
	for i := range ms {
		pt, _ := term.PointFromGridRef(&ms[i].Start, libghostty.PointTagScreen)
		pts[i] = matchAt{int32(pt.X), int32(pt.Y)}
		if correct {
			pts[i] = correctBlank(t, term, pts[i])
		}
	}
	// Sorted from the bottom: the list of libghostty is not always in that
	// order within a row, as for the spaces of a run.
	slices.SortFunc(pts, func(a, b matchAt) int {
		if a.y != b.y {
			return int(b.y - a.y)
		}
		return int(b.x - a.x)
	})
	compare := func(i int) int {
		if int(pts[i].y) != cy {
			return int(pts[i].y) - cy
		}
		return int(pts[i].x) - cx
	}
	i := 0
	if back {
		if i = sort.Search(len(pts), func(i int) bool { return compare(i) < 0 }); i == len(pts) {
			i, notice = 0, "search went on at the bottom"
		}
	} else if i = sort.Search(len(pts), func(i int) bool { return compare(i) <= 0 }) - 1; i < 0 {
		i, notice = len(pts)-1, "search went on at the top"
	}
	return pts[i], notice, true
}

// correctBlank returns the real cell of a match that libghostty puts at m.
// Its formatter writes a run of k blank cells as k spaces before the next
// cell with text, at c, but its point map gives the j-th space the cell j
// before c (appendBlankPoints walks back from c): the first space gets the
// last cell of the run. The real cell of the j-th space is the j-th cell of
// the run.
func correctBlank(t *testing.T, term *libghostty.Terminal, m matchAt) matchAt {
	t.Helper()
	cols16, _ := term.Cols()
	cols := int(cols16)
	type cellKind int
	const (
		text cellKind = iota
		blank
		spacer
	)
	kind := func(i int) cellKind {
		ref, err := term.GridRef(screenPoint(i%cols, i/cols))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := ref.Cell()
		if w, _ := c.Wide(); w == libghostty.CellWideSpacerHead || w == libghostty.CellWideSpacerTail {
			return spacer
		}
		if has, _ := c.HasText(); !has {
			return blank
		}
		if cp, _ := c.Codepoint(); cp == ' ' {
			return blank
		}
		return text
	}
	wraps := func(y int) bool {
		ref, err := term.GridRef(screenPoint(0, y))
		if err != nil {
			return false
		}
		r, _ := ref.Row()
		w, _ := r.Wrap()
		return w
	}
	at := int(m.y)*cols + int(m.x)
	if kind(at) != blank {
		return m
	}
	c := at // the cell with text after the run
	for kind(c) != text {
		if c++; c%cols == 0 && !wraps(c/cols-1) {
			t.Fatalf("no text after the blank cell at %v", m)
		}
	}
	var run []int // the blank cells before c, in order
	for i := c - 1; i >= 0; i-- {
		if k := kind(i); k == text {
			break
		} else if k == blank {
			run = append(run, i)
		}
		if i%cols == 0 && (i == 0 || !wraps(i/cols-1)) {
			break // the start of the line
		}
	}
	slices.Reverse(run)
	j := c - at
	if j < 1 || j > len(run) {
		t.Fatalf("the blank cell at %v is not in the run before %d,%d", m, c%cols, c/cols)
	}
	r := run[j-1]
	return matchAt{int32(r % cols), int32(r / cols)}
}

// scanFind runs a scan to its end.
func scanFind(p *pane.Pane, text string, back bool, cx, cy int) (m matchAt, notice string, found bool, steps int) {
	sc := newScan(p, newNeedle(text), back, cx, cy)
	for {
		steps++
		m, found, done, _ := sc.step()
		if found || done {
			if found && sc.turned {
				notice = "search went on at the top"
				if back {
					notice = "search went on at the bottom"
				}
			}
			return m, notice, found, steps
		}
	}
}

// scanCorpora are outputs for the parity tests: case, lines that wrap, wide
// characters and the cell that one leaves at the end of a row, emoji and
// marks, written spaces at the ends, overlapping matches, styles, blank lines.
var scanCorpora = map[string]string{
	"mixed":     strings.Repeat("Error: Request failed; RETRYING error\r\n", 60),
	"wrapped":   strings.Repeat(strings.Repeat("abcdefghij", 20)+"\r\n", 40),
	"wide":      strings.Repeat("漢字x漢字 "+strings.Repeat("漢", 39)+"zz\r\n", 30),
	"emoji":     strings.Repeat("👍🏽 ok é é 🇮🇹 ok\r\n", 40),
	"trailing":  strings.Repeat("end   \r\n"+strings.Repeat("y", 77)+"   end\r\n", 30),
	"overlap":   strings.Repeat("aaaa ab aaa\r\n", 40),
	"colored":   strings.Repeat("\x1b[31mre\x1b[32md\x1b[0m red\r\n", 40),
	"blank":     strings.Repeat("\r\n\r\nx  y\r\n", 30),
	"tabs":      strings.Repeat("\tX\t Y  \tZ\r\n", 40),
	"tabstop":   strings.Repeat("a\tB  \tFOO\r\n", 40),
	"gap":       strings.Repeat("\x1b[15CZK\r\n\x1b[10C字p\r\n", 40),
	"spaces":    strings.Repeat("a  bc  \r\n\x1b[5C FOO\r\n", 40),
	"complex":   strings.Repeat("\x1b[8msecret\x1b[0m\r\nx👏🏽y👩‍👩‍👦‍👦Z\r\n", 40),
	"unwritten": strings.Repeat("X\x1b[15C a\r\n"+strings.Repeat("x", 77)+"  X漢z\r\n", 40),
	"long":      strings.Repeat("q", 2000) + "needle" + strings.Repeat("q", 2000) + "\r\n", // a line of 50 rows
	"widewrap":  strings.Repeat("x"+strings.Repeat("漢", 40)+"zz\r\n", 20),                  // the last cell of a row stays empty
}

var scanNeedles = []string{" x", "x ", "  ", "   ", " b", " a", " 字", "x  x", "secret", "👏", "🏽", "y", "c d", "foo", "e", "ok", "aa", "a a", "d r", "end", "y   e", "zz", "ij", "jabc", "red", "x  y", " ", "needle", "absent", "É", "漢x"}

// The scan finds the match that the search of libghostty finds, from many
// places of the copy cursor, in both directions, with the same notice, and
// none where it finds none.
func TestScanFindsAsLibghostty(t *testing.T) {
	rng := rand.New(rand.NewPCG(10, 2))
	for name, out := range scanCorpora {
		term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(8<<20))
		if err != nil {
			t.Fatal(err)
		}
		p := pane.New("p", 1, nil)
		p.SetTerminal(term)
		term.VTWrite([]byte(out))
		sb, _ := term.Scrollbar()
		last := int(sb.Total) - 1
		for _, text := range scanNeedles {
			cursors := [][2]int{{1, 0}, {1, 1}, {1, 2}, {1, 10}, {1, last}, {79, last}, {0, 0}}
			for range 8 {
				cursors = append(cursors, [2]int{rng.IntN(80), rng.IntN(last + 1)})
			}
			for _, cur := range cursors {
				cx, cy := cur[0], cur[1]
				for _, back := range []bool{false, true} {
					wm, wn, wf := nativeFind(t, term, text, back, cx, cy)
					gm, gn, gf, _ := scanFind(p, text, back, cx, cy)
					if gm != wm || gn != wn || gf != wf {
						t.Errorf("%s, %q, back %v from %d,%d: got %v %q %v, want %v %q %v", name, text, back, cx, cy, gm, gn, gf, wm, wn, wf)
					}
				}
			}
		}
		p.Close()
	}
}

// For a match that starts in a run of blank cells, libghostty gives a cell
// of the run in the reverse order (see correctBlank); the search goes to the
// cell where the match starts.
func TestScanGoesToTheFirstCellOfAMatchInBlankCells(t *testing.T) {
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("p", 1, nil)
	p.SetTerminal(term)
	defer p.Close()
	term.VTWrite([]byte(strings.Repeat("a\tB  \tFOO\r\n", 40)))
	// The tab leaves cells 1 through 7 blank: " B" starts at 7.
	raw, _, _ := nativeFindIn(t, term, " B", false, 1, 0, false)
	fixed, _, _ := nativeFind(t, term, " B", false, 1, 0)
	got, _, _, _ := scanFind(p, " B", false, 1, 0)
	if raw != (matchAt{1, 1}) || fixed != (matchAt{7, 0}) || got != fixed {
		t.Errorf("libghostty %v, its real cell %v, the search %v", raw, fixed, got)
	}
}

// The same in a large compressed history, where the scan reads many parts.
func TestScanFindsAsLibghosttyInCompressedHistory(t *testing.T) {
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("p", 1, nil)
	p.SetTerminal(term)
	defer p.Close()
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, "line %05d of output%s\r\n", i, map[bool]string{true: " MARK", false: ""}[i%7919 == 0])
	}
	term.VTWrite([]byte(b.String()))
	for p.CompressStep() {
	}
	sb, _ := term.Scrollbar()
	for _, text := range []string{"mark", "line 1", "absent", "of output"} {
		for _, cy := range []int{0, 5000, 7919, int(sb.Total) - 1} {
			for _, back := range []bool{false, true} {
				wm, wn, wf := nativeFind(t, term, text, back, 3, cy)
				gm, gn, gf, steps := scanFind(p, text, back, 3, cy)
				if gm != wm || gn != wn || gf != wf {
					t.Errorf("%q, back %v from row %d: got %v %q %v, want %v %q %v", text, back, cy, gm, gn, gf, wm, wn, wf)
				}
				if text == "absent" && steps < 20 {
					t.Errorf("no match in %d rows took %d steps: the parts are too large", sb.Total, steps)
				}
			}
		}
	}
}

// scanApp is copyApp with a pane of 20,000 lines of history, which a search
// reads in many steps, and copy mode at its bottom.
func scanApp(t *testing.T) (*app, *pane.Pane) {
	t.Helper()
	a, _ := copyApp(t)
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("left", 1, nil)
	p.SetTerminal(term)
	t.Cleanup(p.Close)
	a.panes["left"] = p
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, "line %05d\r\n", i)
	}
	term.VTWrite([]byte(b.String()))
	press(a, "[")
	return a, p
}

// A search for text that is not there reads in many steps, between the other
// work of the main loop, and ends with its notice.
func TestSearchGoesOnInSteps(t *testing.T) {
	a, _ := scanApp(t)
	x, y := a.copy.x, a.copy.y
	typeKeys(a, "?absent")
	enter(a)
	if a.search.scan == nil || a.msg != "searching absent" {
		t.Fatalf("the search did not go on: %v, %q", a.search.scan, a.msg)
	}
	steps := 0
	for a.searchWork() != nil {
		a.scanStep()
		steps++
	}
	if steps < 20 || a.msg != "not found: absent" || a.copy.x != x || a.copy.y != y {
		t.Errorf("%d steps, notice %q, cursor %d,%d", steps, a.msg, a.copy.x, a.copy.y)
	}
}

// A search that goes on stops when what it is for changes: another text,
// a key that moves the cursor, the end of copy mode, a new terminal, and a
// resize. Output does not stop it, and with output all the time it still
// ends.
func TestSearchStopsWhenItIsStale(t *testing.T) {
	for name, change := range map[string]func(a *app, p *pane.Pane){
		"new text":  func(a *app, _ *pane.Pane) { typeKeys(a, "?line 1"); enter(a) },
		"move":      func(a *app, _ *pane.Pane) { typeKeys(a, "k") },
		"copy ends": func(a *app, _ *pane.Pane) { typeKeys(a, "q") },
		"new terminal": func(a *app, _ *pane.Pane) {
			np := testPane(t, "")
			np.BlockID = "left"
			a.panes["left"] = np
		},
		"resize": func(a *app, _ *pane.Pane) {
			feedLeft(a, "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":60,\"rows\":24}\x1b\\")
		},
	} {
		a, _ := scanApp(t)
		typeKeys(a, "?absent")
		enter(a)
		change(a, nil)
		for a.searchWork() != nil {
			a.scanStep()
		}
		if a.msg == "not found: absent" {
			t.Errorf("%s: the old search went on to its end", name)
		}
	}

	a, _ := scanApp(t)
	typeKeys(a, "?absent")
	enter(a)
	steps := 0
	for a.searchWork() != nil && steps < 10000 {
		feedLeft(a, "more output\r\n")
		a.scanStep()
		steps++
	}
	if a.msg != "not found: absent" {
		t.Errorf("with output in each step: %d steps, notice %q", steps, a.msg)
	}

	// Forward, with more lines of output in each step than a step reads.
	a, _ = scanApp(t)
	typeKeys(a, "gg/absent")
	enter(a)
	more := strings.Repeat("more output\r\n", 2*partCells/80)
	for steps = 0; a.searchWork() != nil && steps < 200; steps++ {
		feedLeft(a, more)
		a.scanStep()
	}
	// 20,000 rows at 512 a step: about 40 steps. A scan that also reads the
	// new rows goes on until the history is full.
	if a.msg != "not found: absent" || steps > 60 {
		t.Errorf("forward with much output in each step: %d steps, notice %q", steps, a.msg)
	}
}

// The marks of the matches show while a search ran in copy mode, and go with
// it.
func TestSearchMarks(t *testing.T) {
	a, _ := scanApp(t)
	typeKeys(a, "?line 19")
	enter(a)
	if !a.search.on {
		t.Fatal("no marks after a search")
	}
	typeKeys(a, "q")
	if a.search.on || a.search.scan != nil {
		t.Error("the search stays after copy mode")
	}
}

// The same search that found nothing knows that at once while the contents
// stay the same; after output it reads again.
func TestSearchKnowsNothingIsThere(t *testing.T) {
	a, _ := scanApp(t)
	typeKeys(a, "?absent")
	enter(a)
	a.finishSearch()
	typeKeys(a, "n")
	if a.search.scan != nil || a.msg != "not found: absent" {
		t.Errorf("the repeat reads again: %v, %q", a.search.scan, a.msg)
	}
	feedLeft(a, "absent at last\r\n")
	typeKeys(a, "N")
	a.finishSearch()
	if a.msg == "not found: absent" {
		t.Error("after output the search knows the old result")
	}
}

// A search that found nothing while output came does not know that for the
// contents after it: the same search reads again.
func TestSearchWithOutputKnowsNothing(t *testing.T) {
	a, _ := scanApp(t)
	typeKeys(a, "?absent")
	enter(a)
	feedLeft(a, "other output\r\n")
	a.finishSearch()
	typeKeys(a, "n")
	if a.search.scan == nil {
		t.Error("the repeat knows a result from before the output")
	}
}

// BenchmarkSearch runs a search to its result, with the steps that the main
// loop runs, and reports the longest step (longest-ns). In 50,000 compressed
// lines from the bottom: a text that is not there, one in each line, one in
// each pair of cells, and one match in the first line (sparse); its repeat
// (sparse-repeat), which the memo answers. In lines that wrap over 1,000
// rows, from the middle, both ways: one match in each cell, at 80 and 320
// columns. A pasted text of 1 MiB that is not there.
func BenchmarkSearch(b *testing.B) {
	lines := func(line string) string { return strings.Repeat(line+"\r\n", 50000) }
	log := lines("error: request failed; retrying")
	for _, c := range []struct {
		name   string
		cols   uint16
		out    string
		text   string
		back   bool
		cx, cy int
		repeat bool
	}{
		{"rare", 80, log, "absent", true, 0, 50000, false},
		{"common", 80, log, "e", true, 0, 50000, false},
		{"dense", 80, lines(strings.Repeat("x ", 21)), "x", true, 0, 50000, false},
		{"sparse", 80, "MARK\r\n" + log, "MARK", true, 0, 50001, false},
		{"sparse-repeat", 80, "MARK\r\n" + log, "MARK", true, 0, 0, true},
		{"wrapped-back", 80, strings.Repeat("x", 80*1000), "x", true, 40, 500, false},
		{"wrapped-forward", 80, strings.Repeat("x", 80*1000), "x", false, 40, 500, false},
		{"wrapped320-back", 320, strings.Repeat("q", 320*1000), "q", true, 160, 500, false},
		{"wrapped320-forward", 320, strings.Repeat("q", 320*1000), "q", false, 160, 500, false},
		{"paste", 80, log, strings.Repeat("q", 1<<20), true, 0, 50000, false}, // findLong: one turn
	} {
		b.Run(c.name, func(b *testing.B) {
			a, _ := copyApp(b)
			p := widePane(b, c.cols, c.out)
			a.panes["left"] = p
			press(a, "[")
			a.search.text, a.search.back = c.text, c.back
			run := func() time.Duration {
				a.copy.x, a.copy.y = c.cx, c.cy
				start := time.Now()
				a.find(p, false)
				longest := time.Since(start)
				for a.searchWork() != nil {
					start = time.Now()
					a.scanStep()
					longest = max(longest, time.Since(start))
				}
				return longest
			}
			if c.repeat {
				run() // what the repeats know
			}
			var longest time.Duration
			b.ReportAllocs()
			for b.Loop() {
				if !c.repeat {
					a.search.memo = memo{} // not what the last one knows
				}
				longest = max(longest, run())
			}
			b.ReportMetric(float64(longest.Nanoseconds()), "longest-ns")
		})
	}
}

// BenchmarkKeyDuringSearch sends keys to the main loop of searchTurn while a
// search for a text that is not there reads 50,000 compressed lines, and
// reports the longest time from a send to the dispatch of its key
// (dispatch-ns).
func BenchmarkKeyDuringSearch(b *testing.B) {
	a, _ := copyApp(b)
	p := widePane(b, 80, strings.Repeat("error: request failed; retrying\r\n", 50000))
	a.panes["left"] = p
	press(a, "[")
	var longest time.Duration
	for b.Loop() {
		a.search.memo = memo{}
		typeKeys(a, "G?absent")
		enter(a)
		events := make(chan input.Event, 1)
		sent := make(chan time.Time, 1)
		go func() {
			time.Sleep(time.Duration(rand.IntN(5000)) * time.Microsecond)
			sent <- time.Now()
			events <- input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'k'}}
		}()
		y := a.copy.y
		for a.searchWork() != nil && a.copy.y == y {
			a.searchTurn(events)
		}
		at := <-sent
		if a.copy.y == y { // the search ended first: no part was in the way
			a.handleInput(<-events)
			continue
		}
		longest = max(longest, time.Since(at))
	}
	b.ReportMetric(float64(longest.Nanoseconds()), "dispatch-ns")
}

// A match across the edge of two parts of a long line is found: the parts
// overlap. The edges are where the scan cuts a line that goes on: forward
// from row 0, after row 64 (the first part, and one more); back from row
// 3999, before row 3937. Back, the first part also holds the rows after the
// cursor that a match before it can go on in.
func TestScanFindsAcrossTheEdgeOfAPart(t *testing.T) {
	line := []byte(strings.Repeat("q", 4000*80))
	at := func(row, col int) { copy(line[row*80+col:], "needle") }
	at(64, 77)   // rows 64 and 65
	at(3936, 77) // rows 3936 and 3937
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("p", 1, nil)
	p.SetTerminal(term)
	defer p.Close()
	term.VTWrite(append(line, "\r\nend\r\n"...))
	for _, c := range []struct {
		back   bool
		cx, cy int
		wantAt matchAt
	}{
		{false, 0, 0, matchAt{77, 64}},
		{true, 0, 3999, matchAt{77, 3936}},
		{true, 79, 64, matchAt{77, 64}}, // before the cursor, and on after its row
	} {
		gm, _, gf, _ := scanFind(p, "needle", c.back, c.cx, c.cy)
		wm, _, wf := nativeFind(t, term, "needle", c.back, c.cx, c.cy)
		if gm != wm || gf != wf || gm != c.wantAt {
			t.Errorf("back %v from %d,%d: got %v %v, libghostty %v %v, want %v", c.back, c.cx, c.cy, gm, gf, wm, wf, c.wantAt)
		}
	}
}

// widePane is a pane cols wide with out in a compressed history of 64 MiB,
// for a scan.
func widePane(t testing.TB, cols uint16, out string) *pane.Pane {
	t.Helper()
	term, err := libghostty.NewTerminal(libghostty.WithSize(cols, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("left", 1, nil)
	p.SetTerminal(term)
	t.Cleanup(p.Close)
	term.VTWrite([]byte(out))
	for p.CompressStep() {
	}
	return p
}

// scanWork runs a scan to its end, as scanFind, and returns the most cells
// that one step formatted and read one by one.
func scanWork(p *pane.Pane, text string, back bool, cx, cy int) (m matchAt, found bool, formatted, reads, fed, steps int) {
	sc := newScan(p, newNeedle(text), back, cx, cy)
	for {
		steps++
		m, found, done, _ := sc.step()
		if found || done {
			return m, found, sc.maxFormatted, sc.maxReads, sc.maxFed, steps
		}
	}
}

// A step of a scan does work that does not depend on how many matches there
// are, how long a line is, or how long the text is: it formats a part and
// some of it again to find the cell of a match, and reads some cells of a
// few rows. Dense matches in a line that wraps over many rows, with the
// cursor in the middle, in both directions; a text of 1 MiB; one match at
// the end of a line of 20,000 rows.
func TestScanStepsAreBounded(t *testing.T) {
	for _, c := range []struct {
		name   string
		cols   uint16
		out    string
		text   string
		cx, cy int
	}{
		{"wrapped 80", 80, strings.Repeat("x", 80*1000), "x", 0, 500},
		{"wrapped 320", 320, strings.Repeat("q", 320*200), "q", 0, 100},
		{"wrapped pairs", 80, strings.Repeat("x ", 40*1000), "x x", 3, 500},
		{"lines 300", 300, strings.Repeat(strings.Repeat("q", 299)+"\r\n", 1000), "q", 299, 990},
		{"long text", 80, strings.Repeat("error: request failed; retrying\r\n", 5000), strings.Repeat("q", maxScanText), 0, 5000},
		{"long blank text", 80, "Z" + strings.Repeat(" ", 80*3000) + "Y", strings.Repeat(" ", maxScanText-1) + "y", 0, 0},
		{"far match", 80, strings.Repeat("x", 80*20000) + "MARK", "MARK", 0, 0},
		{"blank run", 80, "x" + strings.Repeat(" ", 80*20000) + "y", " y", 0, 0},
	} {
		p := widePane(t, c.cols, c.out)
		cols := int(c.cols)
		// A part, then the formats that find the row and the cell of the
		// match and of the cursor: each is no larger than the part.
		maxFormatted := (partCells + (2*cutRows+1)*cols) * 20
		maxReads := 6*cols + 8*cutRows + 16
		for _, back := range []bool{false, true} {
			cx, cy := c.cx, c.cy
			for round := range 2 { // a first search, and a repeat from its match
				got, gotFound, formatted, reads, fed, steps := scanWork(p, c.text, back, cx, cy)
				real := map[string]matchAt{"blank run": {0, 20000}, "long blank text": {66, 2948}}
				want, wantFound := real[c.name], true
				if _, ok := real[c.name]; !ok {
					// For a run of blank cells over pages, libghostty gives a
					// cell of the page where the run ends: its point map
					// stops at the first cell of the page.
					want, _, wantFound = nativeFind(t, p.Term, c.text, back, cx, cy)
				}
				if got != want || gotFound != wantFound {
					t.Errorf("%s, back %v, round %d: got %v %v, want %v %v", c.name, back, round, got, gotFound, want, wantFound)
				}
				t.Logf("%s back %v round %d: formatted %d reads %d steps %d", c.name, back, round, formatted, reads, steps)
				// The text of a part, with its blank cells, and the spaces
				// for the blank cells before it.
				if maxFed := 4*(partCells+(2*cutRows+1)*cols) + 2*len(c.text) + 1; fed > maxFed {
					t.Errorf("%s, back %v, round %d: a step fed %d bytes (at most %d)", c.name, back, round, fed, maxFed)
				}
				if formatted > maxFormatted || reads > maxReads {
					t.Errorf("%s, back %v, round %d: a step formatted %d cells and read %d (at most %d and %d), in %d steps", c.name, back, round, formatted, reads, maxFormatted, maxReads, steps)
				}
				cx, cy = int(got.x), int(got.y)
			}
		}
	}
}

// markedApp is copyApp with a pane of lines of x and MARK at the rows in marks,
// and copy mode at its bottom.
func markedApp(t *testing.T, rows int, marks ...int) *app {
	t.Helper()
	a, _ := copyApp(t)
	var b strings.Builder
	for y := range rows {
		if slices.Contains(marks, y) {
			b.WriteString("MARK\r\n")
		} else {
			b.WriteString("x\r\n")
		}
	}
	a.panes["left"] = widePane(t, 80, b.String())
	press(a, "[")
	return a
}

// The search that goes on does not move the cursor once the user begins to
// type another, also after Escape, and its "searching" notice goes.
func TestSearchStopsWhenTheUserTypesAnother(t *testing.T) {
	for _, keys := range []string{"?NEW", "?NEW\x1b", "/"} {
		a := markedApp(t, 15000, 3000, 7001, 11002)
		typeKeys(a, "?MARK")
		enter(a)
		a.finishSearch() // to 11002
		typeKeys(a, "n")
		if a.search.scan == nil {
			t.Fatal("the search did not go on")
		}
		y := a.copy.y
		typeKeys(a, keys)
		a.finishSearch()
		if a.copy.y != y || strings.HasPrefix(a.msg, "searching") {
			t.Errorf("%q: the cursor went from row %d to %d, notice %q", keys, y, a.copy.y, a.msg)
		}
	}
}

// After a resize, copy mode begins again at the same place: the old search
// ends, and does not move the cursor or take the notice of the resize.
func TestSearchStopsAtAResize(t *testing.T) {
	a := markedApp(t, 20001, 18750)
	typeKeys(a, "?MARK")
	enter(a)
	if a.search.scan == nil {
		t.Fatal("the search did not go on")
	}
	y := a.copy.y
	feedLeft(a, "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":79,\"rows\":24}\x1b\\")
	a.finishSearch()
	if a.copy == nil || a.copy.y != y || a.msg != "selection cleared: the pane was resized" {
		t.Errorf("cursor %v (was row %d), notice %q", a.copy, y, a.msg)
	}

	// The same when the next step of the search is the first to see the
	// new size, and would find the match.
	a = markedApp(t, 20001, 19100)
	typeKeys(a, "?MARK")
	enter(a)
	if a.search.scan == nil {
		t.Fatal("the search did not go on")
	}
	y = a.copy.y
	if err := a.panes["left"].Term.Resize(100, 24, 8, 16); err != nil {
		t.Fatal(err)
	}
	a.finishSearch()
	if a.copy == nil || a.copy.y != y || a.msg != "selection cleared: the pane was resized" {
		t.Errorf("resized before a step: cursor %v (was row %d), notice %q", a.copy, y, a.msg)
	}
}

// A restore that moves the rows of copy mode ends the search, and its
// notice.
func TestSearchStopsWhenARestoreMovesTheRows(t *testing.T) {
	s, _ := snapshotApp(t, bigSnapshot(t, 20000))
	s.relayout()
	press(s.app, "[")
	typeKeys(s.app, "?absent")
	enter(s.app)
	if s.search.scan == nil {
		t.Skip("the search ended in the first step") // nothing to test
	}
	y := s.copy.y
	for s.copy.y == y && len(s.restoring) > 0 {
		s.restoreStep()
	}
	if s.copy.y == y {
		t.Fatal("the restore did not move the rows")
	}
	if s.search.scan != nil || strings.HasPrefix(s.msg, "searching") {
		t.Errorf("the search goes on after the rows moved: notice %q", s.msg)
	}
}

// Each n or N that comes while a search goes on waits for it, in its order.
// A key that moves the cursor ends them.
func TestSearchKeepsTheRepeats(t *testing.T) {
	for _, c := range []struct {
		keys string
		want int
	}{
		{"nn", 3000},
		{"nnn", 15003}, // on at the bottom: the cursor line
		{"nNn", 7001},
		{"nnN", 7001},
	} {
		a := markedApp(t, 15000, 3000, 7001, 11002)
		typeKeys(a, "?MARK")
		enter(a)
		a.finishSearch()
		if a.copy.y != 11002 {
			t.Fatalf("the first search went to row %d", a.copy.y)
		}
		a.search.memo = memo{} // each n reads the pane
		typeKeys(a, c.keys)
		a.finishSearch()
		if want := c.want; c.keys == "nnn" {
			if a.copy.y != 11002 || a.msg != "search went on at the bottom" {
				t.Errorf("%q: row %d, notice %q", c.keys, a.copy.y, a.msg)
			}
		} else if a.copy.y != want {
			t.Errorf("%q: row %d, want %d", c.keys, a.copy.y, want)
		}
	}

	// 501 n with one step after each: the searches go on, and all of them
	// end.
	a := markedApp(t, 15000, 5000, 10001)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	a.search.memo = memo{}
	for range 501 {
		typeKeys(a, "n")
		a.scanStep()
	}
	a.finishSearch()
	if a.copy.y != 5000 || len(a.search.queue) != 0 {
		t.Errorf("after 501 n: row %d, %d wait", a.copy.y, len(a.search.queue))
	}

	// Many n and N in turns wait in their order: pairs go back and forth,
	// and the last two go on.
	a = markedApp(t, 15000, 3000, 7001, 11002)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	a.search.memo = memo{}
	typeKeys(a, strings.Repeat("nN", 1500)+"nn")
	a.finishSearch()
	if a.copy.y != 3000 || len(a.search.queue) != 0 {
		t.Errorf("1,500 nN and nn: row %d, %d wait", a.copy.y, len(a.search.queue))
	}

	// An n right after a move begins from there.
	a = markedApp(t, 15000, 3000, 7001, 11002)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	a.search.memo = memo{}
	typeKeys(a, "nnkn")
	a.finishSearch()
	if a.copy.y != 7001 || len(a.search.queue) != 0 {
		t.Errorf("n n k n: row %d, %d wait", a.copy.y, len(a.search.queue))
	}

	// A move ends the search and the n that wait.
	a = markedApp(t, 15000, 3000, 7001, 11002)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	a.search.memo = memo{}
	typeKeys(a, "nnk")
	a.finishSearch()
	if a.copy.y != 11001 || len(a.search.queue) != 0 {
		t.Errorf("n n k: row %d, %d wait", a.copy.y, len(a.search.queue))
	}
}

// n among matches that the searches found before needs no scan while the
// contents stay the same, also for one match in a long history. After
// output, it reads again.
func TestSearchRepeatsWhatItFound(t *testing.T) {
	a := markedApp(t, 50000, 0)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	typeKeys(a, "n") // on at the bottom, and back to the same match
	a.finishSearch()
	for i := range 10 {
		typeKeys(a, "n")
		if a.search.scan != nil || a.copy.y != 0 || a.msg != "search went on at the bottom" {
			t.Fatalf("repeat %d: a scan %v, row %d, notice %q", i, a.search.scan != nil, a.copy.y, a.msg)
		}
	}
	typeKeys(a, "N")
	if a.search.scan != nil || a.copy.y != 0 || a.msg != "search went on at the top" {
		t.Errorf("N: a scan %v, row %d, notice %q", a.search.scan != nil, a.copy.y, a.msg)
	}
	feedLeft(a, "MARK\r\n")
	typeKeys(a, "n")
	if a.search.scan == nil && a.copy.y == 0 {
		t.Error("after output the repeat used what it knew")
	}
	a.finishSearch()
	if a.copy.y == 0 {
		t.Errorf("the new match is not found: row %d, notice %q", a.copy.y, a.msg)
	}
}

// A scan goes past what the memo knows: the second search from the match
// reads only the rows that the first did not.
func TestScanSkipsWhatTheMemoKnows(t *testing.T) {
	a := markedApp(t, 50000, 0)
	typeKeys(a, "?MARK")
	enter(a)
	a.finishSearch()
	typeKeys(a, "n")
	steps := 0
	for a.searchWork() != nil {
		a.scanStep()
		steps++
	}
	if steps > 6 || a.copy.y != 0 {
		t.Errorf("the second search took %d steps, to row %d", steps, a.copy.y)
	}
}

// A key that waits goes before the next part of a search.
func TestKeyGoesBeforeASearchPart(t *testing.T) {
	a, _ := scanApp(t)
	typeKeys(a, "?absent")
	enter(a)
	sc := a.search.scan
	if sc == nil {
		t.Fatal("the search did not go on")
	}
	next, y := sc.next, a.copy.y
	events := make(chan input.Event, 1)
	events <- input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'k'}}
	a.searchTurn(events)
	if sc.next != next || a.copy.y != y-1 {
		t.Errorf("the search read a part before the key, or the key did not move the cursor")
	}
	a.searchTurn(events) // no key: the next part, where the search sees the move
	if a.search.scan != nil {
		t.Error("the search went on after the key moved the cursor")
	}
}

// A part ends at a row that ends in text: the formatter writes the blank
// cells at the end of a row only before the text of the next row, so a part
// that ended there would lose them. In a line of 400 rows, rows 24 and 77
// end in "Z " and the next ones begin with "Y": the first parts forward from
// the top and back from row 100 would end there.
func TestScanEndsPartsWhereTheTextGoesOn(t *testing.T) {
	var line strings.Builder
	for y := range 400 {
		row := strings.Repeat("x", 80)
		if y == 24 || y == 77 {
			row = row[:78] + "Z "
		}
		if y == 25 || y == 78 {
			row = "Y" + row[1:]
		}
		line.WriteString(row)
	}
	p := widePane(t, 80, line.String()+"\r\nend\r\n")
	for _, c := range []struct {
		back bool
		cy   int
		want matchAt
	}{{false, 0, matchAt{78, 24}}, {true, 100, matchAt{78, 77}}} {
		got, _, _, _ := scanFind(p, "z y", c.back, 0, c.cy)
		native, _, _ := nativeFind(t, p.Term, "z y", c.back, 0, c.cy)
		if got != c.want || native != c.want {
			t.Errorf("back %v from row %d: got %v, libghostty %v, want %v", c.back, c.cy, got, native, c.want)
		}
	}
}

// A scan jumps over the cells where the memo knows no match starts: from a
// cursor in them, to the next match after them, forward and back.
func TestScanJumpsOverWhatTheMemoKnows(t *testing.T) {
	for _, c := range []struct {
		first, search string
		from, then    int
		want          int
	}{
		// Back from 25000 to 20000: none in 20000-25000; then forward from
		// 21000 the scan begins again at 25000.
		{"?MARK", "N", 25000, 21000, 26000},
		// Forward from 21000 to 26000: none in 21000-26000; then back from
		// 25000 the scan begins again at 21000.
		{"/MARK", "N", 21000, 25000, 20000},
	} {
		a := markedApp(t, 30000, 20000, 26000)
		p := a.panes["left"]
		move := func(y int) { a.moveCopy(p, 0, y-a.copy.y) }
		move(c.from)
		typeKeys(a, c.first)
		enter(a)
		a.finishSearch()
		move(c.then)
		typeKeys(a, c.search)
		steps := 0
		for ; a.searchWork() != nil; steps++ {
			a.scanStep()
		}
		// Without the jump, the 4000 rows after the cursor take 8 steps more.
		if a.copy.y != c.want || a.msg != "" || steps > 4 {
			t.Errorf("%s from %d, then %s from %d: row %d, notice %q, %d steps; want row %d", c.first, c.from, c.search, c.then, a.copy.y, a.msg, steps, c.want)
		}
	}
}

// uncached returns where a search for text from x, y goes, with a scan that
// knows no search before it.
func uncached(p *pane.Pane, text string, back bool, x, y int) (matchAt, string, bool) {
	m, notice, found, _ := scanFind(p, text, back, x, y)
	return m, notice, found
}

// A jump over cells that the memo knows always moves the scan on, also when
// a long text needs more rows before a cell than the cells it jumps over: a
// line of x with 8,192 M at rows 100 and 1202.
func TestScanJumpsMakeProgress(t *testing.T) {
	text := strings.Repeat("M", 8192)
	row := strings.Repeat("x", 80)
	out := strings.Repeat(row, 100) + text + strings.Repeat(row, 1000) + text + strings.Repeat(row, 200)
	for _, back := range []bool{false, true} {
		a, _ := copyApp(t)
		p := widePane(t, 80, out)
		a.panes["left"] = p
		press(a, "[")
		a.moveCopy(p, -a.copy.x, 500-a.copy.y)
		a.search.text, a.search.back = text, back
		a.find(p, false)
		a.finishSearch()
		then := 400 // in the cells that the first search knows
		if !back {
			then = 800
		}
		a.moveCopy(p, -a.copy.x, then-a.copy.y)
		want, notice, _ := uncached(p, text, !back, a.copy.x, a.copy.y)
		a.find(p, true)
		steps := 0
		for ; a.searchWork() != nil && steps < 200; steps++ {
			a.scanStep()
		}
		if a.search.scan != nil || a.copy.x != int(want.x) || a.copy.y != int(want.y) || a.msg != notice {
			t.Errorf("first back %v: after %d steps a scan %v, cursor %d,%d %q; want %v %q", back, steps, a.search.scan != nil, a.copy.x, a.copy.y, a.msg, want, notice)
		}
	}
}

// The blank cells at the end of a part, in a line where no row near ends in
// text, are in the stream before the next text: a line of 400 rows of 79 x
// and a space, where row 24 ends in "Z " and rows 25 to 30 are spaces, and
// row 31 begins with "Y". Forward from the top and back from row 47, the
// first part ends at row 24; with many blank cells, only the ends of them go
// in the stream.
func TestScanKeepsTheBlankCellsAtTheEndOfAPart(t *testing.T) {
	var line strings.Builder
	for y := range 400 {
		row := strings.Repeat("x", 79) + " "
		switch {
		case y == 24:
			row = row[:78] + "Z "
		case y > 24 && y <= 30:
			row = strings.Repeat(" ", 80)
		case y == 31:
			row = "Y" + row[1:]
		}
		line.WriteString(row)
	}
	p := widePane(t, 80, line.String()+"\r\nend\r\n")
	long := "z" + strings.Repeat(" ", 1+6*80) + "y"
	rng := rand.New(rand.NewPCG(7, 3))
	for _, text := range []string{"zy", "z y", long, "z  ", "    y", " y", "x x", "z", "x  ", " " + long[:200], strings.Repeat(" ", 85) + "y"} {
		// From row 5 forward and row 53 back, a part ends in the blank rows
		// before row 31, with more blank cells than go in the stream.
		cursors := [][3]int{{0, 0, 0}, {1, 0, 47}, {1, 79, 27}, {0, 79, 24}, {1, 0, 31}, {0, 0, 31}, {0, 0, 5}, {1, 0, 53}}
		for range 12 {
			cursors = append(cursors, [3]int{rng.IntN(2), rng.IntN(80), rng.IntN(60)})
		}
		for _, c := range cursors {
			back, x, y := c[0] == 1, c[1], c[2]
			got, gotNotice, gotFound, _ := scanFind(p, text, back, x, y)
			want, notice, found := nativeFind(t, p.Term, text, back, x, y)
			if got != want || gotFound != found || gotNotice != notice {
				t.Errorf("%.12q back %v from %d,%d: got %v %v %q, want %v %v %q", text, back, x, y, got, gotFound, gotNotice, want, found, notice)
			}
		}
	}
}

// Output can change only the rows of the screen; the scan reads them in one
// part, so a match never joins text from before and after an output. The
// screen ends with AB at the end of row 381 of 393; output turns it to xx
// and writes CD at the start of row 382, after each step of a search for
// ABCD, both ways. A match the search reports is in the text as it is.
func TestScanHasNoTextFromBeforeAnOutput(t *testing.T) {
	// Back, on a screen of 100 rows, which a first part does not hold:
	// xx ends row 381 and CD begins row 382; output after each step of a
	// scan turns them to AB and xx. From row 406, the first part of 25 rows
	// would begin at row 382.
	tall := []byte(strings.Repeat("x", 80*392))
	copy(tall[382*80:], "CD")
	for k := 1; ; k++ {
		term, err := libghostty.NewTerminal(libghostty.WithSize(80, 100), libghostty.WithMaxScrollbackBytes(64<<20))
		if err != nil {
			t.Fatal(err)
		}
		p := pane.New("left", 1, nil)
		p.SetTerminal(term)
		t.Cleanup(p.Close)
		term.VTWrite(append(tall, "\r\n"+strings.Repeat("e\r\n", 14)...))
		sb, _ := term.Scrollbar()
		sc := newScan(p, newNeedle("ABCD"), true, 0, int(sb.Total)-1)
		var m matchAt
		found, done := false, false
		for i := 0; !found && !done; i++ {
			if i == k {
				y := 381 - int(sb.Total) + 101
				term.VTWrite(fmt.Appendf(nil, "\x1b[%d;79HAB\x1b[%d;1Hxx", y, y+1))
			}
			m, found, done, _ = sc.step()
		}
		if found {
			t.Errorf("back on a tall screen, output after %d steps: a match at %v", k, m)
		}
		if k > 4 {
			break
		}
	}

	data := []byte(strings.Repeat("x", 80*392))
	copy(data[382*80-2:], "AB")
	for _, back := range []bool{false, true} {
		for k := 0; ; k++ {
			a, _ := copyApp(t)
			p := widePane(t, 80, string(data)+"\r\n")
			a.panes["left"] = p
			press(a, "[")
			if !back {
				a.moveCopy(p, -a.copy.x, -a.copy.y)
			}
			a.search.text, a.search.back = "ABCD", back
			a.find(p, false)
			for range k {
				if a.searchWork() != nil {
					a.scanStep()
				}
			}
			going := a.search.scan != nil
			sb, _ := p.Term.Scrollbar()
			y := 381 - int(sb.Total) + 25 // row 381 on the screen
			feedLeft(a, fmt.Sprintf("\x1b[%d;79Hxx\x1b[%d;1HCD", y, y+1))
			a.finishSearch()
			if a.msg != "not found: ABCD" {
				m, _, found := nativeFind(t, p.Term, "ABCD", false, a.copy.x, a.copy.y)
				if !found || m != (matchAt{0, 382}) {
					t.Errorf("back %v, output after %d steps: a match at %d,%d, %q", back, k, a.copy.x, a.copy.y, a.msg)
				}
			}
			if !going {
				break
			}
		}
	}
}

// Keys and parts of a search take turns in searchTurn: with keys that wait
// all the time, the search goes on, and every n and N is kept. 1,100 n from
// the match at 2000 go round the three matches to 0; n and N mixed; a move
// among them ends the search and its n, and the n after it begins from where
// the move went.
func TestSearchTurnGoesOnWithKeysThatWait(t *testing.T) {
	for _, c := range []struct {
		keys string
		want int // -1: as a search from where k went
	}{
		{strings.Repeat("n", 1100), 0},
		{strings.Repeat("nN", 300) + "n", 1000},
		{strings.Repeat("n", 50) + "kn", -1},
		{strings.Repeat("n", 7) + "kn", -1},
	} {
		a := markedApp(t, 6000, 0, 1000, 2000)
		p := a.panes["left"]
		typeKeys(a, "?MARK")
		enter(a)
		a.finishSearch()
		if a.copy.y != 2000 {
			t.Fatalf("the first search went to row %d", a.copy.y)
		}
		a.search.memo = memo{} // each n reads the pane
		events := make(chan input.Event, len(c.keys))
		for _, r := range c.keys {
			events <- input.Event{Kind: input.EventKey, Key: input.Key{Rune: r}}
		}
		parts, want := 0, matchAt{0, int32(c.want)} // the searches that ended while keys waited
		for len(events) > 0 {
			y := a.copy.y
			a.searchTurn(events)
			if a.copy.y != y && len(events) > 0 && a.search.keyed == false {
				parts++ // a part moved the cursor
			}
			if c.want < 0 && len(events) == 1 { // k went
				want, _, _ = uncached(p, "MARK", true, a.copy.x, a.copy.y)
			}
		}
		for a.searchWork() != nil {
			a.searchTurn(events)
		}
		if parts == 0 || a.copy.x != int(want.x) || a.copy.y != int(want.y) || len(a.search.queue) != 0 {
			t.Errorf("%.20q: %d searches ended while keys waited, cursor %d,%d, %d wait; want %v", c.keys, parts, a.copy.x, a.copy.y, len(a.search.queue), want)
		}
	}
}

// Blank cells at the end of a part do not go before the text of the next
// line: 25 rows of 79 x and a space, then 75 rows of spaces to the end of
// the line, and a line of Y. From row 30 a part ends in the spaces, and the
// next part begins with them and the Y line.
func TestScanKeepsBlankCellsInTheirLine(t *testing.T) {
	out := strings.Repeat(strings.Repeat("x", 79)+" ", 25) + strings.Repeat(" ", 75*80) + "\r\nYxxx\r\nend\r\n"
	p := widePane(t, 80, out)
	for _, text := range []string{" y", "  y", "x  "} {
		for _, c := range [][3]int{{0, 0, 30}, {1, 0, 101}, {0, 0, 0}, {1, 40, 99}} {
			back, x, y := c[0] == 1, c[1], c[2]
			got, gotNotice, gotFound, _ := scanFind(p, text, back, x, y)
			want, notice, found := nativeFind(t, p.Term, text, back, x, y)
			if got != want || gotFound != found || gotNotice != notice {
				t.Errorf("%q back %v from %d,%d: got %v %v %q, want %v %v %q", text, back, x, y, got, gotFound, gotNotice, want, found, notice)
			}
		}
	}
}

// The copy cursor can be in blank cells that come in the stream only with
// the text after them: those before it are before it. 25 rows of x, then
// spaces, and Y in the same line. The only match of a text of spaces and y
// starts at 20,60, before the cursor at 40,60, or at 50,60, after it. With
// 275 rows of spaces, parts with no text come between the cursor and Y.
func TestScanWithTheCursorInBlankCells(t *testing.T) {
	for _, blank := range []int{75, 275} {
		out := strings.Repeat(strings.Repeat("x", 79)+" ", 25) + strings.Repeat(" ", blank*80) + "Yxxx\r\nend\r\n"
		p := widePane(t, 80, out)
		y := (25 + blank) * 80 // where Y is
		for _, start := range []int{60*80 + 20, 60*80 + 50} {
			text := strings.Repeat(" ", y-start) + "y"
			for _, back := range []bool{false, true} {
				got, gotNotice, gotFound, _ := scanFind(p, text, back, 40, 60)
				want, notice, found := nativeFind(t, p.Term, text, back, 40, 60)
				if got != want || gotFound != found || gotNotice != notice || want != (matchAt{int32(start % 80), 60}) {
					t.Errorf("%d blank rows, match at %d, back %v: got %v %v %q, want %v %v %q", blank, start%80, back, got, gotFound, gotNotice, want, found, notice)
				}
			}
		}
	}
}

// A match never joins bytes from two states of the terminal: one with bytes
// from before an output is checked in the text as it is now. Forward, with
// rows 365-382 that end in a space, a part ends past the first row of the
// screen; then output turns AB into xx and writes CD. Also after an erase of
// all of the history and the screen, and after a reset, which bring new rows
// where the scan reads on. Back: a part ends at row 382, which begins with
// CD; then an erase writes AB above it and xx in it.
func TestScanJoinsNoBytesOfTwoStates(t *testing.T) {
	for _, mode := range []string{"cut", "erase", "reset"} {
		rows, y := 500, 381
		if mode == "cut" {
			rows, y = 406, 383
		}
		b := []byte(strings.Repeat("x", rows*80))
		if mode == "cut" {
			for i := 365; i < 383; i++ {
				b[i*80+79] = ' '
			}
		}
		copy(b[(y+1)*80-2:], "AB")
		a, _ := copyApp(t)
		p := widePane(t, 80, string(b)+"\r\n")
		a.panes["left"] = p
		press(a, "[")
		a.moveCopy(p, -a.copy.x, -a.copy.y)
		a.search.text = "ABCD"
		a.find(p, false)
		if a.search.scan == nil || a.search.scan.next <= y {
			t.Fatalf("%s: the search did not stop after row %d", mode, y)
		}
		sb, _ := p.Term.Scrollbar()
		switch mode {
		case "cut":
			row := y - int(sb.Total) + 25
			feedLeft(a, fmt.Sprintf("\x1b[%d;79Hxx\x1b[%d;1HCD", row, row+1))
		case "erase", "reset":
			clear := "\x1b[3J\x1b[2J\x1b[H"
			if mode == "reset" {
				clear = "\x1bc"
			}
			feedLeft(a, clear+strings.Repeat("x", (y+1)*80)+"CD"+strings.Repeat("x", 100*80))
		}
		a.finishSearch()
		if _, _, found := nativeFind(t, p.Term, "ABCD", false, 0, 0); found || a.msg != "not found: ABCD" {
			t.Errorf("%s: libghostty found %v; the search: %d,%d %q", mode, found, a.copy.x, a.copy.y, a.msg)
		}
	}

	// After the part with the old bytes, the search reads it again: a real
	// match later in it is found. After the erase, the new text has ABCD at
	// row 390 too.
	b0 := []byte(strings.Repeat("x", 500*80))
	copy(b0[382*80-2:], "AB")
	a, _ := copyApp(t)
	p0 := widePane(t, 80, string(b0)+"\r\n")
	a.panes["left"] = p0
	press(a, "[")
	a.moveCopy(p0, -a.copy.x, -a.copy.y)
	a.search.text = "ABCD"
	a.find(p0, false)
	if a.search.scan == nil || a.search.scan.next != 382 {
		t.Fatal("the search did not stop at row 382")
	}
	text := []byte(strings.Repeat("x", 482*80))
	copy(text[382*80:], "CD")
	copy(text[390*80+10:], "ABCD")
	feedLeft(a, "\x1b[3J\x1b[2J\x1b[H"+string(text))
	a.finishSearch()
	if want, _, _ := nativeFind(t, p0.Term, "ABCD", false, 0, 0); a.copy.x != int(want.x) || a.copy.y != int(want.y) || want != (matchAt{10, 390}) {
		t.Errorf("a match after the old bytes: the search at %d,%d %q, libghostty %v", a.copy.x, a.copy.y, a.msg, want)
	}

	b := []byte(strings.Repeat("x", 500*80))
	copy(b[382*80:], "CD")
	p := widePane(t, 80, string(b)+"\r\n")
	sc := newScan(p, newNeedle("ABCD"), true, 0, 404)
	if _, found, done, _ := sc.step(); found || done || sc.next != 382 {
		t.Fatalf("back: the first part ends at row %d", sc.next)
	}
	content := []byte(strings.Repeat("x", 500*80))
	copy(content[382*80-2:], "ABxx")
	copy(content[370*80+10:], "ABCD")                          // a real match, above in the same part
	p.Feed(append([]byte("\x1b[3J\x1b[2J\x1b[H"), content...)) // through the pane: a new Gen
	for {
		m, found, done, _ := sc.step()
		if found && m != (matchAt{10, 370}) || done {
			t.Errorf("back after an erase: %v %v, want the match at 10,370", m, found)
		}
		if found || done {
			break
		}
	}
}

// For a text of spaces, the cells in the middle of a long run of blank
// cells are matches, with their real cells: from Z, n goes one cell on, and
// N one back, also with a run of 64,000 cells and from a cursor in it.
func TestScanFindsSpacesInLongBlankRuns(t *testing.T) {
	for _, run := range []int{4800, 64000} {
		p := widePane(t, 80, "Z"+strings.Repeat(" ", run)+"Y")
		cell := func(i int) matchAt { return matchAt{int32(i % 80), int32(i / 80)} }
		if run == 4800 { // more text before the run
			p = widePane(t, 80, "abcdefghiZ"+strings.Repeat(" ", run)+"Y")
			cell = func(i int) matchAt { return matchAt{int32((i + 9) % 80), int32((i + 9) / 80)} }
		}
		for _, text := range []string{" ", "  ", "   "} {
			// Forward from Z, and on from each match; back from Y.
			for _, c := range []struct {
				back  bool
				from  int
				steps []int
			}{
				{false, 0, []int{1, 2, 3, 4}},
				{false, run / 2, []int{run/2 + 1, run/2 + 2}},
				{true, run + 1, []int{run + 1 - len(text), run - len(text), run - 1 - len(text)}},
				{true, run / 2, []int{run/2 - 1, run/2 - 2}},
			} {
				at := c.from
				for _, want := range c.steps {
					from := cell(at)
					got, _, found, _ := scanFind(p, text, c.back, int(from.x), int(from.y))
					if !found || got != cell(want) {
						t.Errorf("run %d, %q, back %v from %v: got %v %v, want %v", run, text, c.back, cell(at), got, found, cell(want))
						break
					}
					at = want
				}
			}
		}
		if run == 4800 { // libghostty's cells are right in one page
			for _, x := range [][3]int{{0, 1, 0}, {1, 79, 30}, {0, 40, 59}} {
				for _, text := range []string{" y", "z "} { // one match each: correctBlank walks the run for each
					got, gotNotice, gotFound, _ := scanFind(p, text, x[0] == 1, x[1], x[2])
					want, notice, found := nativeFind(t, p.Term, text, x[0] == 1, x[1], x[2])
					if got != want || gotFound != found || gotNotice != notice {
						t.Errorf("%q from %v: got %v %v %q, want %v %v %q", text, x, got, gotFound, gotNotice, want, found, notice)
					}
				}
			}
		}
	}
}

// A text longer than maxScanText goes to the search of libghostty, in one
// turn, with no scan; n and N use the list it found while the contents stay
// the same.
func TestSearchFindsALongTextWithLibghostty(t *testing.T) {
	a, _ := copyApp(t)
	text := strings.Repeat("ab", maxScanText)
	p := widePane(t, 80, strings.Repeat("x\r\n", 100)+text+"\r\n"+strings.Repeat("x\r\n", 100)+text+"\r\n")
	a.panes["left"] = p
	press(a, "[")
	a.search.text, a.search.back = text, true
	var rows []int
	for range 3 {
		a.find(p, false)
		if a.search.scan != nil {
			t.Fatal("a scan for a long text")
		}
		rows = append(rows, a.copy.y)
	}
	second := 100 + len(text)/80 + 1 + 100
	if rows[0] != second || rows[1] != 100 || rows[2] != second || a.msg != "search went on at the bottom" {
		t.Errorf("rows %v, notice %q", rows, a.msg)
	}
}
