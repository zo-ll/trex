package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
)

// At the end, trex drops the reports that come before the answer of the
// terminal: the shell would show them as text.
func TestEndReports(t *testing.T) {
	var out strings.Builder
	background := input.Color{Index: input.ColorBackground}
	a := &app{tt: &term.Terminal{}, out: &out, colors: map[int]input.Color{input.ColorBackground: background}}
	events := make(chan input.Event, 4)
	events <- input.Event{Kind: input.EventMouse}
	events <- input.Event{Kind: input.EventFocus}
	events <- input.Event{Kind: input.EventColor, Color: background}
	a.endReports(events)
	if len(events) != 0 || !strings.Contains(out.String(), "\x1b]11;?") {
		t.Errorf("%d events stay, and trex wrote %q", len(events), out.String())
	}
	// A terminal that does not answer gets no question, and trex ends soon.
	out.Reset()
	a.colors = nil
	events <- input.Event{Kind: input.EventMouse}
	a.endReports(events)
	if len(events) != 0 || out.Len() != 0 {
		t.Errorf("%d events stay, and trex wrote %q", len(events), out.String())
	}
}
