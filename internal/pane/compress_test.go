package pane

import (
	"fmt"
	"strings"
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
	p.SetTerminal(term)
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
	if p.WantsCompress(false) {
		t.Error("wants to compress in a flood")
	}
	term.VTWrite([]byte("more\r\n"))
	if !p.WantsCompress(true) {
		t.Fatal("does not want to compress a pane with a lot of scrollback")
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
	if p.WantsCompress(true) || p.WantsCompress(true) {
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
	// A little new output waits until the pane is quiet again.
	term.VTWrite([]byte("more\r\n"))
	if p.WantsCompress(true) {
		t.Error("wants to compress right after a little output")
	}
	if !p.WantsCompress(true) {
		t.Error("does not want to compress a quiet pane")
	}
}

// Output that does not stop: the pane is never quiet between two ticks, and
// still does not keep its scrollback uncompressed. Every line stays.
func TestCompressWhileOutputGoesOn(t *testing.T) {
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(500<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := New("", 1, nil)
	p.SetTerminal(term)
	defer p.Close()
	if m, err := term.MemoryUsage(); err != nil || !m.CompressionSupported {
		t.Skip("no compression on this platform")
	}
	const ticks, perTick = 40, 2500
	var most uint64
	for tick := range ticks {
		work := false
		for i := range perTick {
			term.VTWrite(fmt.Appendf(nil, "line %06d\r\n", tick*perTick+i))
			if work && i%10 == 0 { // the free time between two messages
				work = p.CompressStep()
			}
			if i == 0 {
				work = p.WantsCompress(true)
			}
		}
		most = max(most, p.uncompressed())
	}
	t.Logf("at most %d KiB uncompressed", most>>10)
	if most > 4*busyLimit {
		t.Errorf("%d KiB uncompressed while the output goes on", most>>10)
	}
	f, err := libghostty.NewFormatter(term)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != ticks*perTick {
		t.Fatalf("%d lines, want %d", len(lines), ticks*perTick)
	}
	for i, l := range lines {
		if want := fmt.Sprintf("line %06d", i); strings.TrimSpace(l) != want {
			t.Fatalf("line %d is %q, want %q", i, l, want)
		}
	}
}
