package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// The compression waits while output waits, so it does not slow a burst down.
func TestIdleWorkWaitsForOutput(t *testing.T) {
	a := &app{dataCh: make(chan paneMsg, 1), idle: []string{"b"}}
	if a.idleWork() == nil {
		t.Error("no work although nothing waits")
	}
	a.dataCh <- paneMsg{}
	if a.idleWork() != nil {
		t.Error("work although output waits")
	}
}

// compressible returns a ready pane, or skips the test where libghostty cannot
// compress.
func compressible(t *testing.T) *pane.Pane {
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
	t.Cleanup(p.Close)
	return p
}

// In a flood of output, the panes with output wait until it is over.
func TestNoCompressionInAFlood(t *testing.T) {
	a, _ := twoWindows(t)
	a.panes = map[string]*pane.Pane{"other": compressible(t)}
	line := strings.Repeat("a line of output\r\n", 4000)
	feed := func(bytes int) {
		for n := 0; n < bytes; n += len(line) {
			a.handlePane(paneMsg{blockID: "other", data: []byte(line)})
		}
	}
	feed(pane.Flood)
	if a.findIdle(); len(a.idle) != 0 {
		t.Error("compresses during a flood")
	}
	feed(pane.Flood / 2)
	if a.findIdle(); len(a.idle) != 1 {
		t.Error("does not compress steady output")
	}
}

// Several panes with moderate output are no flood, although their output
// together is more than one: the panes that hold a lot are compressed, and
// their scrollback keeps every line.
func TestModerateWritersAreNoFlood(t *testing.T) {
	a, _ := twoWindows(t)
	ids := []string{"w0", "w1", "w2", "w3"}
	a.panes = map[string]*pane.Pane{}
	for _, id := range ids {
		a.panes[id] = compressible(t)
	}
	// Two ticks, each below a flood per pane, fill each pane beyond the
	// uncompressed limit: a cell takes much more memory than a byte of output.
	const perTick = pane.Flood * 3 / 4 // 4 panes: 3 floods a tick together
	lines := 0
	for range 2 {
		var b strings.Builder
		for ; b.Len() < perTick; lines++ {
			fmt.Fprintf(&b, "line %07d of the output\r\n", lines)
		}
		for _, id := range ids {
			a.handlePane(paneMsg{blockID: id, data: []byte(b.String())})
		}
		a.findIdle()
	}
	if len(a.idle) != len(ids) {
		t.Fatalf("%d of %d panes to compress", len(a.idle), len(ids))
	}
	for len(a.idle) > 0 {
		a.idleStep()
	}
	for _, id := range ids {
		if n := countLines(t, a.panes[id]); n != lines {
			t.Errorf("%s: %d lines after the compression, want %d", id, n, lines)
		}
	}
	// A flood in one pane does not keep the others from the compression.
	big := strings.Repeat("a line of output\r\n", pane.Flood/18+1)
	a.handlePane(paneMsg{blockID: "w0", data: []byte(big)})
	for _, id := range ids[1:] {
		a.handlePane(paneMsg{blockID: id, data: []byte(big[:perTick])})
	}
	a.findIdle()
	if slices.Contains(a.idle, "w0") {
		t.Error("compresses the pane with a flood")
	}
	if len(a.idle) != len(ids)-1 {
		t.Errorf("compresses %v, want the 3 panes without a flood", a.idle)
	}
}

// countLines returns how many lines the scrollback and screen of p hold.
func countLines(t *testing.T, p *pane.Pane) int {
	t.Helper()
	f, err := libghostty.NewFormatter(p.Term)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Split(strings.TrimSpace(text), "\n"))
}
