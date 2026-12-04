package main

import "github.com/zo-ll/tide"

// rexButtons names the buttons Rex encodes, by tide button number. Rex
// 1.0.1 also accepts "ten" and "eleven" but sends nothing to the program
// for them, so buttons 10 and 11 are dropped like unknown ones.
var rexButtons = map[int]string{
	0: "left", 1: "middle", 2: "right",
	8: "eight", 9: "nine",
}

// rexMouse converts a mouse event at pane cell x, y (0-based) to a Rex
// block.event. The server encodes it for the program's own tracking mode
// and format, and runs it in order with key events. ok is false for a
// button Rex has no name for; such events are dropped, not guessed.
//
// The payloads are not in the server's API docs (revision 31). They were
// found by sending events to a pane that echoes its input:
//
//	mouse: {"action": "press"|"release"|"motion", "button": "left"|"middle"|
//	        "right"|"four"|"five"|"eight"|"nine", "x": col, "y": row,
//	        "mods": "ctrl+alt"}
//	wheel: {"x": col, "y": row, "delta_y": -1 (up) | 1 (down),
//	        "delta_x": -1 (left) | 1 (right), "mods": "ctrl"}
//
// A motion event leaves out "button" when no button is held.
func rexMouse(m tide.Mouse, x, y int) (typ string, payload map[string]any, ok bool) {
	mods := m.Mods.String()
	if m.Wheel != 0 || m.WheelX != 0 {
		p := map[string]any{"x": x, "y": y}
		if m.Wheel != 0 {
			p["delta_y"] = m.Wheel
		}
		if m.WheelX != 0 {
			p["delta_x"] = m.WheelX
		}
		if mods != "" {
			p["mods"] = mods
		}
		return "wheel", p, true
	}
	p := map[string]any{"x": x, "y": y, "action": "press"}
	switch {
	case m.Motion:
		p["action"] = "motion"
	case !m.Press:
		p["action"] = "release"
	}
	if name, known := rexButtons[m.Button]; known {
		p["button"] = name
	} else if !(m.Motion && m.Button == 3) { // 3 in motion: no button held
		return "", nil, false
	}
	if mods != "" {
		p["mods"] = mods
	}
	return "mouse", p, true
}
