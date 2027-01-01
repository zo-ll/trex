package app

import (
	"slices"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
)

type mouseDest struct {
	blockID string        // "" when the press was outside any pane
	program bool          // the program got the press; false: trex kept it
	at      layout.Placed // where the pane was at the last event sent to it
	last    input.Mouse
}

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
func (a *app) handleMouse(m input.Mouse) {
	if a.held == nil {
		a.held = map[int]mouseDest{}
	}
	pl, inPane := a.paneAt(m.X, m.Y)
	var p *pane.Pane
	if inPane {
		p = a.panes[pl.BlockID]
	}
	// While the pane shows local scrollback, new gestures stay with trex:
	// the program would act at the same cell of its live screen, which the
	// user cannot see. The wheel then scrolls the scrollback, also back down.
	toProgram := p != nil && p.MouseTracking() && m.Mods&input.ModShift == 0 && !p.ShowsHistory()
	if a.reconnecting {
		toProgram = false // nothing reaches a program while the connection is down
	}

	switch {
	case (m.Wheel != 0 || m.WheelX != 0) && a.onBar(m.Y):
		a.scrollBar(2*m.WheelX + 8*m.Wheel)
	case m.Wheel != 0 || m.WheelX != 0:
		if toProgram {
			a.forwardMouse(pl, m)
		} else if p != nil && p.Ready() && m.Wheel != 0 {
			_ = p.Term.ScrollViewportDelta(3 * m.Wheel)
			a.dirty = true
		}
	case m.Press && !m.Motion:
		d := mouseDest{}
		if m.Button == 0 && a.clickBar(m.X, m.Y) {
			return
		}
		if inPane {
			d = mouseDest{blockID: pl.BlockID, program: toProgram, at: pl, last: m}
			if m.Button == 0 && pl.BlockID != a.focusedBlock() {
				a.send("session.focus_block", map[string]any{"block_id": pl.BlockID})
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
		if !d.program && d.blockID != "" && m.Button == 0 {
			a.dragSelect(d, d.last, m)
		}
		d.last = m
		d.at = a.place(d)
		if m.Motion {
			a.held[m.Button] = d
		}
		a.toDest(d, m)
	}
}

// place returns where a gesture's pane is now, or, if it is hidden, where
// it was at the gesture's last event.
func (a *app) place(d mouseDest) layout.Placed {
	if pl, ok := a.placedBlock(d.blockID); ok {
		return pl
	}
	return d.at
}

// destRequest builds the block.event for a gesture's event, at the pane's
// current position, or at its last known position if it is hidden.
// It fails if the program did not get the press. A block that left the
// view may only be detached, with its program still running, so the event
// goes out even without a pane; a closed block answers not_found, and
// block_closed clears its state.
func (a *app) destRequest(d mouseDest, m input.Mouse) (map[string]any, bool) {
	if !d.program {
		return nil, false
	}
	return mouseRequest(a.place(d), m)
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

func (a *app) beginOutage() {
	a.reconnecting = true
	a.dirty = true
	a.closeQuestion("the connection dropped, and the question ended") // also on the server
	a.oweReleases()
}

// oweReleases runs when the control connection drops. A gesture that went
// to a program cannot go on: its drags and release would be lost. Move it
// to the owed releases, which sendOwed sends once the connection is back.
// The release is built in the pane's place at the last event the program
// got, so a resize before or during the outage cannot move the release
// away from the last drag position.
// The physical release, if it comes during the outage, then goes nowhere,
// and a new press of the same button stays with trex.
func (a *app) oweReleases() {
	if a.owed == nil {
		a.owed = map[owedKey]map[string]any{}
	}
	for b, d := range a.held {
		if !d.program {
			continue
		}
		if req, ok := mouseRequest(d.at, release(d.last, b)); ok {
			a.owed[owedKey{d.blockID, b}] = req
		}
		delete(a.held, b)
	}
}

// sendOwed sends one release for each gesture cut off by an outage, at its
// last position, and forgets them. A release that was already on its way
// before the drop may arrive twice; a repeated release is harmless, while
// a missing one leaves the program in a drag until the next click.
func (a *app) sendOwed() {
	for _, req := range a.owed {
		a.send("block.event", req)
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

// releaseIn gives the programs in window w the release of each held button.
func (a *app) releaseIn(w *rexapi.Window) {
	blocks := w.Blocks()
	for b, d := range a.held {
		if d.program && slices.Contains(blocks, d.blockID) {
			a.toDest(d, release(d.last, b))
			delete(a.held, b)
		}
	}
}

func release(m input.Mouse, button int) input.Mouse {
	m.Button, m.Press, m.Motion, m.Wheel, m.WheelX = button, false, false, 0, 0
	return m
}

// toDest forwards m to the program a press went to, if it went to one. The
// pane may be hidden by now, after a window switch, a zoom or a detach: its
// block still gets the event, at the pane's position from the press, so a
// program never keeps a button down that was released.
func (a *app) toDest(d mouseDest, m input.Mouse) {
	if req, ok := a.destRequest(d, m); ok {
		a.send("block.event", req)
	}
}

// paneAt returns the pane at a cell, in the frontmost layer there. A
// floating layer's frame hides the panes behind it, so a cell on the
// frame or on a border between panes has no pane. In a small window, panes of
// one layer can share a cell: the last one is drawn over the others, so it gets
// the mouse.
func (a *app) paneAt(x, y int) (layout.Placed, bool) {
	for _, pl := range slices.Backward(a.layout) {
		if pl.R.Has(x, y) && !a.covered(pl.Layer, x, y) {
			return pl, true
		}
	}
	return layout.Placed{}, false
}

// covered reports whether the frame of a floating layer in front of
// layer covers the cell x, y.
func (a *app) covered(layer, x, y int) bool { return layout.CoveredBy(a.boxes, layer, x, y) }

// forwardMouse sends a mouse event to the program in a pane. block.event
// runs in order with keys and focus changes, and the server encodes the
// event for the program's tracking mode. Positions outside the pane are
// clamped to its edge.
func (a *app) forwardMouse(pl layout.Placed, m input.Mouse) {
	if req, ok := mouseRequest(pl, m); ok {
		a.send("block.event", req)
	}
}

// mouseRequest builds the block.event arguments (without session_id) for
// a mouse event, relative to the pane, clamped to its edge.
func mouseRequest(pl layout.Placed, m input.Mouse) (map[string]any, bool) {
	x := min(max(m.X-pl.R.X, 0), pl.R.W-1)
	y := min(max(m.Y-pl.R.Y, 0), pl.R.H-1)
	typ, payload, ok := rexinput.Mouse(m, x, y)
	if !ok {
		return nil, false
	}
	return map[string]any{
		"block_id": pl.BlockID, "event": map[string]any{"type": typ, "payload": payload},
	}, true
}

// mouseHelp describes what the mouse does, for the README.
// TestMouseHelpMatchesBehavior checks each row against handleMouse.
var mouseHelp = [][2]string{
	{"Click", "Focus a pane"},
	{"Mouse in a program that asks for it (vim `mouse=a`, htop)", "Goes to the program"},
	{"Wheel elsewhere, Shift+mouse, or a pane scrolled back", "Local scrollback; trex keeps the mouse"},
	{"Click on the status line", "Go to the window, the list of sessions, the news or the question there"},
	{"Wheel on the status line, also sideways", "Scroll the windows, when they do not fit"},
	{"Click and wheel in a list", "Pick a line and move in the list; a click outside closes it"},
	{"Left-button drag that trex keeps", "Select text; the release copies it"},
}
