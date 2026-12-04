package main

import "github.com/zo-ll/tide"

// rexMouse converts a mouse event at pane cell x, y (0-based) to a Rex
// block.event. The server encodes it for the program's own tracking mode
// and format, and runs it in order with key events.
//
// The payloads are not in the server's API docs (revision 31). They were
// found by sending events to a pane that echoes its input:
//
//	mouse: {"action": "press"|"release"|"motion", "button": "left"|"middle"|
//	        "right"|"four"|"five", "x": col, "y": row, "mods": "ctrl+alt"}
//	wheel: {"x": col, "y": row, "delta_y": -1 (up) | 1 (down), "mods": "ctrl"}
//
// A motion event leaves out "button" when no button is held.
func rexMouse(m tide.Mouse, x, y int) (typ string, payload map[string]any) {
	mods := m.Mods.String()
	if m.Wheel != 0 {
		p := map[string]any{"x": x, "y": y, "delta_y": m.Wheel}
		if mods != "" {
			p["mods"] = mods
		}
		return "wheel", p
	}
	p := map[string]any{"x": x, "y": y, "action": "press"}
	switch {
	case m.Motion:
		p["action"] = "motion"
	case !m.Press:
		p["action"] = "release"
	}
	switch m.Button {
	case 0:
		p["button"] = "left"
	case 1:
		p["button"] = "middle"
	case 2:
		p["button"] = "right"
	} // 3: motion with no button held
	if mods != "" {
		p["mods"] = mods
	}
	return "mouse", p
}
