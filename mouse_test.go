package main

import (
	"testing"

	"github.com/zo-ll/tide"
	"go.mitchellh.com/libghostty"
)

func testPane(t *testing.T, setup string) *pane {
	t.Helper()
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24))
	if err != nil {
		t.Fatal(err)
	}
	term.VTWrite([]byte(setup))
	p := &pane{term: term}
	t.Cleanup(p.close)
	return p
}

func TestEncodeMouseSGR(t *testing.T) {
	// Normal tracking (1000) with SGR reports (1006), as vim mouse=a uses.
	p := testPane(t, "\x1b[?1000h\x1b[?1006h")
	if !p.mouseTracking() {
		t.Fatal("tracking not detected")
	}
	cases := []struct {
		m    tide.Mouse
		want string
	}{
		{tide.Mouse{Press: true, X: 99, Y: 99}, "\x1b[<0;5;3M"},
		{tide.Mouse{Press: false}, "\x1b[<0;5;3m"},
		{tide.Mouse{Press: true, Wheel: 1}, "\x1b[<65;5;3M"},
		{tide.Mouse{Press: true, Button: 2}, "\x1b[<2;5;3M"},
	}
	for _, c := range cases {
		got, err := p.encodeMouse(c.m, 4, 2) // pane cell 4,2 is 5;3 one-based
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%+v: got %q, want %q", c.m, got, c.want)
		}
	}
}

func TestNoTrackingByDefault(t *testing.T) {
	if testPane(t, "").mouseTracking() {
		t.Fatal("tracking reported without the program asking")
	}
}
