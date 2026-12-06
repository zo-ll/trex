package rexinput

import "github.com/zo-ll/tide/input"

// rexButtons names the buttons Rex encodes, by tide button number. Rex
// 1.0.1 accepts "ten" and "eleven" but sends nothing for them.
var rexButtons = map[int]string{
	0: "left", 1: "middle", 2: "right",
	8: "eight", 9: "nine",
}

// Mouse converts a mouse event at pane cell x, y (0-based) to a Rex
// block.event, which the server encodes for the program's tracking mode.
// ok is false for a button Rex has no name for. The Rex API docs do not
// describe these payloads; TestRexEncodesMousePayloads (integration) is
// their specification, checked against a real server.
func Mouse(m input.Mouse, x, y int) (typ string, payload map[string]any, ok bool) {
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
