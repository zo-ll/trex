package app

import (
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

// In a flood of output, the panes with output wait until it is over.
func TestNoCompressionInAFlood(t *testing.T) {
	a, _ := twoWindows(t)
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
	a.panes = map[string]*pane.Pane{"other": p}
	line := strings.Repeat("a line of output\r\n", 4000)
	feed := func(bytes int) {
		for n := 0; n < bytes; n += len(line) {
			a.handlePane(paneMsg{blockID: "other", data: []byte(line)})
		}
	}
	feed(flood)
	if a.findIdle(); len(a.idle) != 0 {
		t.Error("compresses during a flood")
	}
	feed(flood / 2)
	if a.findIdle(); len(a.idle) != 1 {
		t.Error("does not compress steady output")
	}
}
