package pane

import (
	"fmt"
	"testing"
	"time"

	"go.mitchellh.com/libghostty"
)

func TestCompressKeepsTheScrollback(t *testing.T) {
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(50<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := New("", 1, nil)
	if err := p.SetTerminal(term); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const lines = 50000
	for i := range lines {
		term.VTWrite(fmt.Appendf(nil, "line %d of the output\r\n", i))
	}
	before, err := term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	if !before.CompressionSupported {
		t.Skip("no compression on this platform")
	}
	if p.WantsCompress() {
		t.Error("wants to compress right after output")
	}
	if !p.WantsCompress() {
		t.Fatal("does not want to compress a quiet pane")
	}
	steps, longest := 1, time.Duration(0)
	for {
		t0 := time.Now()
		more := p.CompressStep()
		longest = max(longest, time.Since(t0))
		if !more {
			break
		}
		steps++
	}
	after, err := term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	was, is := before.Total().ResidentBytes, after.Total().ResidentBytes
	t.Logf("%d KiB to %d KiB in %d steps, the longest %v", was>>10, is>>10, steps, longest)
	if is > was/4 {
		t.Errorf("%d bytes before, %d after", was, is)
	}
	if p.WantsCompress() || p.WantsCompress() {
		t.Error("wants to compress again without a change")
	}
	// The first row of the scrollback is still there.
	ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: 0, Y: 0})
	if err != nil {
		t.Fatal(err)
	}
	if g, err := ref.Graphemes(); err != nil || len(g) != 1 || g[0] != 'l' {
		t.Errorf("the first cell is %v, %v", g, err)
	}
	// New output in a step ends the pass; a later one takes it up.
	term.VTWrite([]byte("more\r\n"))
	if p.CompressStep() {
		t.Error("goes on although the pane changed")
	}
}

// screenRow returns the text of row y of the whole screen, scrollback
// included.
func screenRow(t *testing.T, term *libghostty.Terminal, y uint32, cols int) string {
	t.Helper()
	var row []rune
	for x := range cols {
		ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: uint16(x), Y: y})
		if err != nil {
			t.Fatal(err)
		}
		g, _ := ref.Graphemes()
		if len(g) == 0 {
			break
		}
		for _, r := range g {
			row = append(row, rune(r))
		}
	}
	return string(row)
}

// A burst of output, fed in FeedChunk slices with CompressBusy after each,
// never holds much uncompressed scrollback, and the scrollback keeps every
// line. Without CompressBusy the same burst takes about 250 MiB.
func TestCompressBusyKeepsABurstSmall(t *testing.T) {
	burst := func(busy bool) (peak, end uint64, p *Pane) {
		term, err := libghostty.NewTerminal(libghostty.WithSize(160, 48), libghostty.WithMaxScrollbackBytes(1<<40))
		if err != nil {
			t.Fatal(err)
		}
		p = New("", 1, nil)
		if err := p.SetTerminal(term); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		var data []byte
		for i := 1; i <= 200000; i++ {
			data = fmt.Appendf(data, "%d\r\n", i)
		}
		for len(data) > 0 {
			n := min(len(data), FeedChunk)
			if _, err := p.Feed(data[:n]); err != nil {
				t.Fatal(err)
			}
			data = data[n:]
			m, err := term.MemoryUsage()
			if err != nil {
				t.Fatal(err)
			}
			if !m.CompressionSupported {
				t.Skip("no compression on this platform")
			}
			peak = max(peak, m.Total().ResidentBytes) // before the compression
			if busy {
				p.CompressBusy()
			}
		}
		m, _ := term.MemoryUsage()
		return peak, m.Total().ResidentBytes, p
	}
	plainPeak, _, plain := burst(false)
	busyPeak, busyEnd, busy := burst(true)
	t.Logf("peak without CompressBusy %d MiB; with it %d MiB, at the end %d MiB", plainPeak>>20, busyPeak>>20, busyEnd>>20)
	if busyPeak > 40<<20 || busyEnd > 30<<20 || plainPeak < 4*busyPeak {
		t.Errorf("peak without %d MiB, with %d MiB, at the end %d MiB", plainPeak>>20, busyPeak>>20, busyEnd>>20)
	}
	// The same lines, in the same places.
	rows, _ := busy.Term.ScrollbackRows()
	plainRows, _ := plain.Term.ScrollbackRows()
	if rows != plainRows {
		t.Fatalf("%d scrollback rows, want %d", rows, plainRows)
	}
	for _, y := range []uint32{0, 1, 99999, uint32(rows) - 1} {
		if got, want := screenRow(t, busy.Term, y, 160), screenRow(t, plain.Term, y, 160); got != want {
			t.Errorf("row %d is %q, want %q", y, got, want)
		}
	}
	if got := screenRow(t, busy.Term, 0, 160); got != "1" {
		t.Errorf("the first row is %q, want 1", got)
	}
}

// CompressBusy never takes much longer than busyBudget, brings a pane under
// busyLimit in calls, and costs little when there is nothing to do.
func TestCompressBusyIsCheap(t *testing.T) {
	term, err := libghostty.NewTerminal(libghostty.WithSize(160, 48), libghostty.WithMaxScrollbackBytes(1<<40))
	if err != nil {
		t.Fatal(err)
	}
	p := New("", 1, nil)
	if err := p.SetTerminal(term); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var data []byte
	for i := 1; i <= 200000; i++ {
		data = fmt.Appendf(data, "%d\r\n", i)
	}
	term.VTWrite(data) // all at once: much more than one call can compress
	t0 := time.Now()
	p.CompressBusy()
	if d := time.Since(t0); d > busyBudget+5*time.Millisecond {
		t.Errorf("one call took %v, the budget is %v", d, busyBudget)
	}
	for range 100 { // the rest, in calls
		p.CompressBusy()
	}
	m, err := term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	if loose := m.Total().ResidentBytes - m.Total().CompressedBytes; loose > busyLimit+FeedChunk*512 {
		t.Fatalf("%d MiB uncompressed after 100 calls", loose>>20)
	}
	t0 = time.Now()
	for range 1000 {
		p.CompressBusy()
	}
	if d := time.Since(t0); d > 200*time.Millisecond {
		t.Errorf("1000 calls with nothing to do took %v", d)
	}
}

// Output below busyLimit is not compressed while it arrives: the pass when the
// pane is quiet does that later, so the usual output of a command costs no
// time. A burst above the limit is compressed at once.
func TestCompressBusyLeavesSmallOutput(t *testing.T) {
	loose := func(term *libghostty.Terminal) uint64 {
		m, err := term.MemoryUsage()
		if err != nil {
			t.Fatal(err)
		}
		if !m.CompressionSupported {
			t.Skip("no compression on this platform")
		}
		return m.Total().ResidentBytes - m.Total().CompressedBytes
	}
	feed := func(lines int) (*Pane, uint64) {
		term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(1<<40))
		if err != nil {
			t.Fatal(err)
		}
		p := New("", 1, nil)
		if err := p.SetTerminal(term); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		var data []byte
		for i := range lines {
			data = fmt.Appendf(data, "line %d of the output\r\n", i)
		}
		var peak uint64
		for len(data) > 0 {
			n := min(len(data), FeedChunk)
			p.Feed(data[:n])
			data = data[n:]
			p.CompressBusy()
			peak = max(peak, loose(term))
		}
		return p, peak
	}
	small, _ := feed(5000)
	before := loose(small.Term)
	if before == 0 || before > busyLimit {
		t.Fatalf("5000 lines hold %d KiB uncompressed", before>>10)
	}
	small.WantsCompress()
	if !small.WantsCompress() {
		t.Fatal("the quiet pane does not want to compress")
	}
	for small.CompressStep() {
	}
	if after := loose(small.Term); after >= before/2 {
		t.Errorf("the quiet pass left %d KiB of %d KiB", after>>10, before>>10)
	}
	_, peak := feed(200000)
	if peak > busyLimit+16<<20 {
		t.Errorf("a large burst held %d MiB uncompressed", peak>>20)
	}
}
