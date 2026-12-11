package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
)

// At the end, trex drops all that comes before the position of the cursor: the
// shell would show it as text. Answers about colors and the key F3 can come before it.
func TestEndReports(t *testing.T) {
	var out strings.Builder
	a := &app{tt: &term.Terminal{}, out: &out}
	src := make(chan byte)
	ended := make(chan struct{})
	go func() {
		a.endReports(input.Decode(src))
		close(ended)
	}()
	color := "\x1b]11;rgb:cccc/cccc/cccc\x1b\\"
	for _, b := range []byte("\x1b[<32;5;5M" + color + "\x1b[I" + color + "x\x1bOR\x1b[1;2R\x1b[?997;2n") {
		src <- b
	}
	select {
	case <-ended:
		t.Fatal("trex did not wait for the position")
	case <-time.After(50 * time.Millisecond):
	}
	for _, b := range []byte("\x1b[1;16R") {
		src <- b
	}
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Error("trex still waits")
	}
	if !strings.HasSuffix(out.String(), "\x1b[6n") {
		t.Errorf("trex wrote %q", out.String())
	}
}
