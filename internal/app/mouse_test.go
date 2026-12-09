package app

import (
	"testing"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

func testPane(t testing.TB, setup string) *pane.Pane {
	t.Helper()
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24))
	if err != nil {
		t.Fatal(err)
	}
	term.VTWrite([]byte(setup))
	p := pane.New("", 1, nil) // with a stream marker, so handlePane can feed it
	if err := p.SetTerminal(term); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestMouseTracking(t *testing.T) {
	if testPane(t, "").MouseTracking() {
		t.Error("tracking reported without the program asking")
	}
	if !testPane(t, "\x1b[?1000h\x1b[?1006h").MouseTracking() {
		t.Error("tracking not detected after CSI ?1000h")
	}
}
