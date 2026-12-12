package app

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// nativeFind is find before #102: all matches from the search of libghostty,
// as points, and the next one after or before the cursor, with the points in
// order. It returns the
// match and the notice, or found false.
func nativeFind(t *testing.T, term *libghostty.Terminal, text string, back bool, cx, cy int) (m matchAt, notice string, found bool) {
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
	}
	// Sorted from the bottom: the list of libghostty is not always in that
	// order within a row, as for the spaces of a run, where the old find
	// went to the last one.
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

// scanFind runs a scan to its end.
func scanFind(p *pane.Pane, text string, back bool, cx, cy int) (m matchAt, notice string, found bool, steps int) {
	sc := newScan(p, text, back, cx, cy)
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
	"mixed":    strings.Repeat("Error: Request failed; RETRYING error\r\n", 60),
	"wrapped":  strings.Repeat(strings.Repeat("abcdefghij", 20)+"\r\n", 40),
	"wide":     strings.Repeat("漢字x漢字 "+strings.Repeat("漢", 39)+"zz\r\n", 30),
	"emoji":    strings.Repeat("👍🏽 ok é é 🇮🇹 ok\r\n", 40),
	"trailing": strings.Repeat("end   \r\n"+strings.Repeat("y", 77)+"   end\r\n", 30),
	"overlap":  strings.Repeat("aaaa ab aaa\r\n", 40),
	"colored":  strings.Repeat("\x1b[31mre\x1b[32md\x1b[0m red\r\n", 40),
	"blank":    strings.Repeat("\r\n\r\nx  y\r\n", 30),
	"long":     strings.Repeat("q", 2000) + "needle" + strings.Repeat("q", 2000) + "\r\n", // a line of 50 rows
	"widewrap": strings.Repeat("x"+strings.Repeat("漢", 40)+"zz\r\n", 20),                  // the last cell of a row stays empty
}

var scanNeedles = []string{"e", "ok", "aa", "a a", "d r", "end", "y   e", "zz", "ij", "jabc", "red", "x  y", " ", "needle", "absent", "É", "漢x"}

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
		for _, text := range scanNeedles {
			for range 8 {
				cx, cy := rng.IntN(80), rng.IntN(int(sb.Total))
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
	more := strings.Repeat("more output\r\n", 2*scanRows)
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

// BenchmarkSearch runs a search from the bottom of 50,000 compressed lines to
// its result, with the steps that the main loop runs: for a text that is not
// there, one in each line, and one in each pair of cells. longest-ns is the
// longest piece of work that the main loop does at a time.
func BenchmarkSearch(b *testing.B) {
	for _, c := range []struct{ name, line, find string }{
		{"rare", "error: request failed; retrying", "absent"},
		{"common", "error: request failed; retrying", "e"},
		{"dense", strings.Repeat("x ", 21), "x"},
	} {
		b.Run(c.name, func(b *testing.B) {
			a, _ := copyApp(b)
			term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
			if err != nil {
				b.Fatal(err)
			}
			p := pane.New("left", 1, nil)
			p.SetTerminal(term)
			b.Cleanup(p.Close)
			a.panes["left"] = p
			term.VTWrite([]byte(strings.Repeat(c.line+"\r\n", 50000)))
			for p.CompressStep() {
			}
			press(a, "[")
			a.search.text, a.search.back = c.find, true
			x, y := a.copy.x, a.copy.y
			var longest time.Duration
			b.ReportAllocs()
			for b.Loop() {
				a.copy.x, a.copy.y = x, y
				a.search.none.term = nil // not what the last one knows
				start := time.Now()
				a.find(p, false)
				longest = max(longest, time.Since(start))
				for a.searchWork() != nil {
					start = time.Now()
					a.scanStep()
					longest = max(longest, time.Since(start))
				}
			}
			b.ReportMetric(float64(longest.Nanoseconds()), "longest-ns")
		})
	}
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
