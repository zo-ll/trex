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

// mouseDest is where a button press went.
type mouseDest struct {
	blockID string // "" when the press was outside any pane
	program bool   // the program got the press; false: trex kept it
	at      placed // where the pane was at the press
	last    tide.Mouse
}

// owedKey names a program gesture that still needs its release.
type owedKey struct {
	blockID string
	button  int
}

// handleMouse routes a mouse event. A press decides where that button's
// gesture goes: to the program in the pane, if it tracks the mouse and
// Shift is up, or to trex. Each button's drag and release follow its own
// press, even outside the pane, and a release or drag with no press we saw
// goes nowhere. The wheel is routed on its own, by position, so Shift+wheel
// always scrolls locally, also during a drag.
func (a *app) handleMouse(m tide.Mouse) {
	if a.held == nil {
		a.held = map[int]mouseDest{}
	}
	pl, inPane := a.paneAt(m.X, m.Y)
	var p *pane
	if inPane {
		p = a.panes[pl.blockID]
	}
	// While the pane shows local scrollback, new gestures stay with trex:
	// the program would act at the same cell of its live screen, which the
	// user cannot see. The wheel then scrolls the scrollback, also back down.
	toProgram := p != nil && p.mouseTracking() && m.Mods&tide.ModShift == 0 && !p.showsHistory()
	if a.reconnecting {
		toProgram = false // nothing reaches a program while the connection is down
	}

	switch {
	case m.Wheel != 0 || m.WheelX != 0:
		if toProgram {
			a.forwardMouse(pl, m)
		} else if p != nil && p.ready() && m.Wheel != 0 {
			_ = p.term.ScrollViewportDelta(3 * m.Wheel)
			a.dirty = true
		}
	case m.Press && !m.Motion:
		d := mouseDest{}
		if inPane {
			d = mouseDest{blockID: pl.blockID, program: toProgram, at: pl, last: m}
			if m.Button == 0 && pl.blockID != a.focusedBlock() {
				a.send("session.focus_block", map[string]any{"block_id": pl.blockID})
			}
		}
		a.held[m.Button] = d
		a.toDest(d, m)
	case m.Motion && m.Button == 3: // hover, no button held
		if toProgram {
			a.forwardMouse(pl, m)
		}
	default: // a drag or a release of a held button
		d, ok := a.held[m.Button]
		if !ok {
			return
		}
		if !m.Motion {
			delete(a.held, m.Button)
		}
		d.last = m
		if m.Motion {
			a.held[m.Button] = d
		}
		a.toDest(d, m)
	}
}

// destRequest builds the block.event for a gesture's event, at the pane's
// current position, or at its position from the press if it is hidden.
// It fails if the program did not get the press. A block that left the
// view may only be detached, with its program still running, so the event
// goes out even without a pane; a closed block answers not_found, and
// block_closed clears its state.
func (a *app) destRequest(d mouseDest, m tide.Mouse) (map[string]any, bool) {
	if !d.program {
		return nil, false
	}
	pl, ok := a.placedBlock(d.blockID)
	if !ok {
		pl = d.at
	}
	return mouseRequest(pl, m)
}

// forgetMouseFor drops the mouse state of a block that closed: its program
// is gone. A block that only left the view keeps its state, because it may
// be detached, with its program still running.
func (a *app) forgetMouseFor(blockID string) {
	for b, d := range a.held {
		if d.blockID == blockID {
			delete(a.held, b)
		}
	}
	for k := range a.owed {
		if k.blockID == blockID {
			delete(a.owed, k)
		}
	}
}

// beginOutage marks the control connection as down.
func (a *app) beginOutage() {
	a.reconnecting = true
	a.dirty = true
	a.oweReleases()
}

// oweReleases runs when the control connection drops. A gesture that went
// to a program cannot go on: its drags and release would be lost. Move it
// to the owed releases, which sendOwed sends once the connection is back.
// Its physical release, if it comes during the outage, then goes nowhere,
// and a new press of the same button stays with trex.
func (a *app) oweReleases() {
	if a.owed == nil {
		a.owed = map[owedKey]mouseDest{}
	}
	for b, d := range a.held {
		if d.program {
			a.owed[owedKey{d.blockID, b}] = d
			delete(a.held, b)
		}
	}
}

// sendOwed sends one release for each gesture cut off by an outage, at its
// last position, and forgets them. A release that was already on its way
// before the drop may arrive twice; a repeated release is harmless, while
// a missing one leaves the program in a drag until the next click.
func (a *app) sendOwed() {
	for k, d := range a.owed {
		a.toDest(d, release(d.last, k.button))
	}
	a.owed = nil
}

// releaseAll runs when trex quits, while the connection is up. Programs
// may keep running, for example when detaching the last pane closed the
// last window: give every held or owed gesture its release.
func (a *app) releaseAll() {
	a.sendOwed()
	for b, d := range a.held {
		a.toDest(d, release(d.last, b))
	}
}

// release returns a release of button at the position of m.
func release(m tide.Mouse, button int) tide.Mouse {
	m.Button, m.Press, m.Motion, m.Wheel, m.WheelX = button, false, false, 0, 0
	return m
}

// toDest forwards m to the program a press went to, if it went to one. The
// pane may be hidden by now, after a window switch, a zoom or a detach: its
// block still gets the event, at the pane's position from the press, so a
// program never keeps a button down that was released.
func (a *app) toDest(d mouseDest, m tide.Mouse) {
	if req, ok := a.destRequest(d, m); ok {
		a.send("block.event", req)
	}
}

// paneAt returns the pane whose content area holds host cell x, y.
func (a *app) paneAt(x, y int) (placed, bool) {
	for _, pl := range a.layout {
		r := pl.r
		if x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h {
			return pl, true
		}
	}
	return placed{}, false
}

// forwardMouse sends a mouse event to the program in a pane. block.event
// runs in order with keys and focus changes, and the server encodes the
// event for the program's tracking mode. Positions outside the pane are
// clamped to its edge.
func (a *app) forwardMouse(pl placed, m tide.Mouse) {
	if req, ok := mouseRequest(pl, m); ok {
		a.send("block.event", req)
	}
}

// mouseRequest builds the block.event arguments (without session_id) for
// a mouse event, relative to the pane, clamped to its edge.
func mouseRequest(pl placed, m tide.Mouse) (map[string]any, bool) {
	x := min(max(m.X-pl.r.x, 0), pl.r.w-1)
	y := min(max(m.Y-pl.r.y, 0), pl.r.h-1)
	typ, payload, ok := rexMouse(m, x, y)
	if !ok {
		return nil, false
	}
	return map[string]any{
		"block_id": pl.blockID, "event": map[string]any{"type": typ, "payload": payload},
	}, true
}
