package rexinput

import (
	"reflect"
	"testing"

	"github.com/zo-ll/tide/input"
)

func TestRexMouse(t *testing.T) {
	cases := []struct {
		m    input.Mouse
		typ  string
		want map[string]any
	}{
		{input.Mouse{Press: true}, "mouse", map[string]any{"action": "press", "button": "left", "x": 4, "y": 2}},
		{input.Mouse{}, "mouse", map[string]any{"action": "release", "button": "left", "x": 4, "y": 2}},
		{input.Mouse{Press: true, Motion: true}, "mouse", map[string]any{"action": "motion", "button": "left", "x": 4, "y": 2}},
		{input.Mouse{Press: true, Motion: true, Button: 3}, "mouse", map[string]any{"action": "motion", "x": 4, "y": 2}},
		{input.Mouse{Press: true, Button: 2, Mods: input.ModCtrl | input.ModAlt}, "mouse",
			map[string]any{"action": "press", "button": "right", "x": 4, "y": 2, "mods": "ctrl+alt"}},
		{input.Mouse{Press: true, Wheel: -1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": -1}},
		{input.Mouse{Press: true, Wheel: 1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": 1}},
		{input.Mouse{Press: true, Wheel: -1, Mods: input.ModCtrl}, "wheel", map[string]any{"x": 4, "y": 2, "delta_y": -1, "mods": "ctrl"}},
		{input.Mouse{Press: true, WheelX: 1}, "wheel", map[string]any{"x": 4, "y": 2, "delta_x": 1}},
		{input.Mouse{Press: true, Button: 8}, "mouse", map[string]any{"action": "press", "button": "eight", "x": 4, "y": 2}},
		{input.Mouse{Button: 9}, "mouse", map[string]any{"action": "release", "button": "nine", "x": 4, "y": 2}},
	}
	for _, c := range cases {
		typ, got, ok := Mouse(c.m, 4, 2)
		if !ok || typ != c.typ || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: got %s %v, want %s %v", c.m, typ, got, c.typ, c.want)
		}
	}
}

// A button Rex has no name for is dropped, never sent as a left click.
func TestRexMouseDropsUnknownButtons(t *testing.T) {
	for _, b := range []int{3, 4, 7, 10, 11, 12} {
		if _, _, ok := Mouse(input.Mouse{Press: true, Button: b}, 0, 0); ok {
			t.Errorf("button %d was sent", b)
		}
	}
	if _, _, ok := Mouse(input.Mouse{Press: true, Motion: true, Button: 3}, 0, 0); !ok {
		t.Error("motion with no button held was dropped")
	}
}
