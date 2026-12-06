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
