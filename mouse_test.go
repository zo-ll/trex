package main

import (
	"reflect"
	"testing"

	"github.com/zo-ll/tide"
	"go.mitchellh.com/libghostty"
)

func TestRexMouse(t *testing.T) {
	cases := []struct {
		m    tide.Mouse
		typ  string
		want map[string]any
	}{
		{tide.Mouse{Press: true}, "mouse", map[string]any{"action": "press", "button": "left", "x": 4, "y": 2}},
		{tide.Mouse{}, "mouse", map[string]any{"action": "release", "button": "left", "x": 4, "y": 2}},
		{tide.Mouse{Press: true, Motion: true}, "mouse", map[string]any{"action": "motion", "button": "left", "x": 4, "y": 2}},
		{tide.Mouse{Press: true, Motion: true, Button: 3}, "mouse", map[string]any{"action": "motion", "x": 4, "y": 2}},
		{tide.Mouse{Press: true, Button: 2, Mods: tide.ModCtrl | tide.ModAlt}, "mouse",
			map[string]any{"action": "press", "button": "right", "x": 4, "y": 2, "mods": "ctrl+alt"}},
		{tide.Mouse{Press: true, Wheel: -1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": -1}},
		{tide.Mouse{Press: true, Wheel: 1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": 1}},
		{tide.Mouse{Press: true, Wheel: -1, Mods: tide.ModCtrl}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": -1, "mods": "ctrl"}},
		{tide.Mouse{Press: true, WheelX: 1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_x": 1}},
		{tide.Mouse{Press: true, Button: 8}, "mouse", map[string]any{"action": "press", "button": "eight", "x": 4, "y": 2}},
		{tide.Mouse{Button: 9}, "mouse", map[string]any{"action": "release", "button": "nine", "x": 4, "y": 2}},
	}
	for _, c := range cases {
		typ, got, ok := rexMouse(c.m, 4, 2)
		if !ok || typ != c.typ || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: got %s %v, want %s %v", c.m, typ, got, c.typ, c.want)
		}
	}
}

// A button Rex has no name for is dropped, never sent as a left click.
func TestRexMouseDropsUnknownButtons(t *testing.T) {
	for _, b := range []int{3, 4, 7, 10, 11, 12} {
		if _, _, ok := rexMouse(tide.Mouse{Press: true, Button: b}, 0, 0); ok {
			t.Errorf("button %d was sent", b)
		}
	}
	if _, _, ok := rexMouse(tide.Mouse{Press: true, Motion: true, Button: 3}, 0, 0); !ok {
		t.Error("motion with no button held was dropped")
	}
}

func testPane(t *testing.T, setup string) *pane {
	t.Helper()
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24))
	if err != nil {
		t.Fatal(err)
	}
	term.VTWrite([]byte(setup))
	p := newPane("", 1, nil) // with a stream marker, so handlePane can feed it
	p.term = term
	if p.rs, err = libghostty.NewRenderState(); err != nil { // so frame can draw it
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

func TestMouseTracking(t *testing.T) {
	if testPane(t, "").mouseTracking() {
		t.Error("tracking reported without the program asking")
	}
	if !testPane(t, "\x1b[?1000h\x1b[?1006h").mouseTracking() {
		t.Error("tracking not detected after CSI ?1000h")
	}
}
