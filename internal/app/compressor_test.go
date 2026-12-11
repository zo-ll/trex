package app

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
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

// Copy mode, search and a mouse selection work on the right lines while output
// arrives in the pane and the compressor works on it.
func TestCopyModeDuringBurst(t *testing.T) {
	a, out := copyApp(t)
	p := bigPane(t)
	t.Cleanup(p.Close)
	p.BlockID = "left"
	a.panes["left"] = p
	a.relayout()
	a.compressor = startCompressor()
	defer a.compressor.stop()
	lines, busy := 0, 0
	feed := func(chunks int) {
		t.Helper()
		for range chunks {
			var chunk []byte
			for len(chunk) < pane.FeedChunk-8 {
				chunk = fmt.Appendf(chunk, "L%06d\r\n", lines)
				lines++
			}
			a.handlePane(paneMsg{blockID: "left", data: chunk})
			p.Lock()
			if p.Busy() {
				busy++
			}
			p.Unlock()
		}
	}
	// do runs f as the main loop runs a handler.
	do := func(f func()) {
		a.lockPanes()
		f()
		a.unlockPanes()
	}
	copied := func(what, want string) {
		t.Helper()
		if want = "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(want)) + "\x1b\\"; out.String() != want || a.copy != nil {
			t.Fatalf("%s: host got %q, want %q; copy mode on: %v", what, out.String(), want, a.copy != nil)
		}
		out.Reset()
	}
	feed(5)
	for i := range 5 {
		// Find an old line, which the compressor had time to compress, and
		// copy it and the next one with output between the keys.
		do(func() { press(a, "[") })
		feed(1)
		find := fmt.Sprintf("L%06d", 100+i*5000)
		do(func() { typeKeys(a, "?"+find); enter(a) })
		feed(1)
		do(func() {
			if got := lineAt(t, a); got != find {
				t.Fatalf("the search for %s went to %q", find, got)
			}
			typeKeys(a, "v")
		})
		feed(1)
		do(func() { typeKeys(a, "j$") })
		feed(1)
		do(func() { typeKeys(a, "y") })
		copied("keys", fmt.Sprintf("%s\nL%06d", find, 101+i*5000))

		// A drag over the two newest lines.
		feed(1)
		do(func() {
			_ = p.Term.ScrollViewportBottom()
			y := a.layout[0].R.Y + 21
			a.handleMouse(input.Mouse{Press: true, X: 0, Y: y})
			a.handleMouse(input.Mouse{Press: true, Motion: true, X: 1, Y: y + 1})
			a.handleMouse(input.Mouse{X: 6, Y: y + 1})
		})
		copied("mouse", fmt.Sprintf("L%06d\nL%06d", lines-2, lines-1))
	}
	if busy == 0 {
		t.Error("the pane was never busy, so the compressor had no work")
	}
}
