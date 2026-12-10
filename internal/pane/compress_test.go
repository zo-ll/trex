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
	// A little new output waits until the pane is quiet again.
	term.VTWrite([]byte("more\r\n"))
	if p.Busy() {
		t.Error("busy after a little output")
	}
	if p.WantsCompress() {
		t.Error("wants to compress right after new output")
	}
}

// A burst of output makes a pane busy: then the compressor compresses it while
// output still arrives, and the scrollback keeps every line.
func TestCompressWhileOutputArrives(t *testing.T) {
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
	const lines = 100000
	written, steps := 0, 0
	for written < lines {
		var chunk []byte
		for ; written < lines && len(chunk) < FeedChunk; written++ {
			chunk = fmt.Appendf(chunk, "line %d of the output\r\n", written)
		}
		term.VTWrite(chunk)
		// What the compressor does between two slices of output: some steps.
		for i := 0; i < 8 && p.Busy() && p.CompressStep(); i++ {
			steps++
		}
	}
	m, err := term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	tot := m.Total()
	t.Logf("%d steps, %d KiB resident, %d KiB of it compressed", steps, tot.ResidentBytes>>10, tot.CompressedBytes>>10)
	if steps == 0 {
		t.Fatal("never busy during the burst")
	}
	if un := tot.ResidentBytes - tot.CompressedBytes; un > 4*busyLimit {
		t.Errorf("%d KiB uncompressed after the burst", un>>10)
	}
	// The first and the last line are still there.
	ref, err := term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: 0, Y: 0})
	if err != nil {
		t.Fatal(err)
	}
	if g, err := ref.Graphemes(); err != nil || len(g) != 1 || g[0] != 'l' {
		t.Errorf("the first cell is %v, %v", g, err)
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
	if want := fmt.Sprintf("line %d of the output", lines-1); !strings.Contains(text, want) {
		t.Errorf("the screen does not show %q", want)
	}
}
