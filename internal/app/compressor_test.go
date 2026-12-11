package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// bigPane is a pane with room for a large scrollback.
func bigPane(t *testing.T) *pane.Pane {
	t.Helper()
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(500<<20))
	if err != nil {
		t.Fatal(err)
	}
	if m, err := term.MemoryUsage(); err != nil || !m.CompressionSupported {
		term.Close()
		t.Skip("no compression on this platform")
	}
	p := pane.New("", 1, nil)
	p.SetTerminal(term)
	return p
}

// The compressor compresses a pane while output arrives, as handlePane gives
// it: in slices, with the lock of the pane for each. With -race, this also
// checks that the two goroutines share the pane only through its lock. At the
// end the scrollback keeps every line.
func TestCompressorWhileOutputArrives(t *testing.T) {
	p := bigPane(t)
	defer p.Close()
	c := startCompressor()
	const lines = 200000
	for i := 0; i < lines; {
		var chunk []byte
		for ; i < lines && len(chunk) < pane.FeedChunk; i++ {
			chunk = fmt.Appendf(chunk, "line %d of the output\r\n", i)
		}
		p.Lock()
		if _, err := p.Feed(chunk); err != nil {
			t.Fatal(err)
		}
		busy := p.Busy()
		p.Unlock()
		if busy {
			c.want(p)
		}
	}
	// The compressor ends its work on the pane soon after the output.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p.Lock()
		busy := p.Busy()
		p.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still busy 10 s after the output")
		}
	}
	c.stop()

	m, err := p.Term.MemoryUsage()
	if err != nil {
		t.Fatal(err)
	}
	tot := m.Total()
	t.Logf("%d KiB resident, %d KiB of it compressed", tot.ResidentBytes>>10, tot.CompressedBytes>>10)
	f, err := libghostty.NewFormatter(p.Term)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"line 0 of the output", fmt.Sprintf("line %d of the output", lines/2), fmt.Sprintf("line %d of the output", lines-1)} {
		if !strings.Contains(text, want) {
			t.Errorf("the scrollback lost %q", want)
		}
	}
}

// A pane can close while the compressor has it: the compressor then leaves
// its terminal alone, which Close freed.
func TestCompressorSkipsClosedPane(t *testing.T) {
	p := bigPane(t)
	for i := range 100000 {
		p.Term.VTWrite(fmt.Appendf(nil, "line %d of the output\r\n", i))
	}
	c := startCompressor()
	c.want(p)
	p.Lock()
	p.Close()
	p.Unlock()
	c.want(p)
	c.stop()
}
