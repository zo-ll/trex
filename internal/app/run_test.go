package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
)

// At the end, trex drops the reports that come before the last answer of the
// terminal: the shell would show them as text.
func TestEndReports(t *testing.T) {
	report := input.Event{Kind: input.EventMouse}
	answer := input.Event{Kind: input.EventColor, Color: input.Color{Index: input.ColorBackground}}
	known := map[int]input.Color{input.ColorBackground: answer.Color}
	for _, c := range []struct {
		name     string
		colors   map[int]input.Color
		asked    int
		askedAgo time.Duration
		events   []input.Event
		question bool
	}{
		{"normal", known, 0, time.Minute, []input.Event{report, answer}, true},
		{"after a theme change", known, 1, time.Minute, []input.Event{report, answer, report, answer}, true},
		{"just after the start", nil, 1, 0, []input.Event{report, answer, report, answer}, true},
		{"a terminal that does not answer", nil, 1, time.Minute, []input.Event{report}, false},
	} {
		var out strings.Builder
		a := &app{tt: &term.Terminal{}, out: &out, colors: c.colors, asked: c.asked, askedAt: time.Now().Add(-c.askedAgo)}
		events := make(chan input.Event)
		ended := make(chan struct{})
		go func() {
			a.endReports(events)
			close(ended)
		}()
		for i, ev := range c.events {
			select {
			case events <- ev:
			case <-ended:
				t.Errorf("%s: trex did not wait for event %d", c.name, i)
			}
		}
		select {
		case <-ended:
		case <-time.After(time.Second):
			t.Errorf("%s: trex still waits", c.name)
		}
		if got := strings.Contains(out.String(), "\x1b]11;?"); got != c.question {
			t.Errorf("%s: trex wrote %q", c.name, out.String())
		}
	}
}
