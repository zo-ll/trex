package main

import (
	"unicode"

	"github.com/zo-ll/tide"
)

func (a *app) handleInput(ev tide.Event) {
	if a.modal != nil { // it takes the keys; new gestures and pastes wait
		switch m := ev.Mouse; {
		case ev.Kind == tide.EventKey:
			a.modalKey(ev.Key)
		case ev.Kind == tide.EventMouse && a.held[m.Button].program && (m.Motion || !m.Press) && m.Wheel == 0 && m.WheelX == 0:
			a.handleMouse(m) // a program still gets the drag and release of its press
		}
		return
	}
	switch ev.Kind {
	case tide.EventMouse:
		a.handleMouse(ev.Mouse)
		return
	case tide.EventPaste:
		if b := a.focusedBlock(); b != "" && ev.Paste != "" {
			a.send("block.event", map[string]any{"block_id": b,
				"event": map[string]any{"type": "paste", "payload": map[string]any{"text": ev.Paste}}})
		}
		return
	}
	k := ev.Key
	if a.msg != "" {
		a.msg = ""
		a.dirty = true
	}
	if a.prefix {
		if k.Name != "" {
			a.prefix, a.seq, a.dirty = false, "", true // Escape cancels
			return
		}
		a.prefixKey(string(unicode.ToLower(k.Rune)))
		return
	}
	// Bindings match the typed character, so they follow the keyboard
	// layout. Legacy terminals send alt+H as 'H'; kitty sends 'h' + shift.
	if k.Mods&(tide.ModCtrl|tide.ModSuper) == 0 && k.Mods&tide.ModAlt != 0 {
		r := unicode.ToLower(k.Rune)
		shift := k.Mods&tide.ModShift != 0 || unicode.IsUpper(k.Rune)
		dir := map[string]string{tide.KeyLeft: "left", tide.KeyDown: "down", tide.KeyUp: "up", tide.KeyRight: "right"}[k.Name]
		if k.Name == "" {
			dir = map[rune]string{'h': "left", 'j': "down", 'k': "up", 'l': "right"}[r]
		}
		switch {
		case k.Name == "" && r == 'q' && !shift:
			a.prefix, a.seq = true, ""
			a.dirty = true
			return
		case dir == "left" && shift:
			a.send("session.focus_previous_window", map[string]any{"wrap": true})
			return
		case dir == "right" && shift:
			a.send("session.focus_next_window", map[string]any{"wrap": true})
			return
		case dir != "" && !shift:
			a.send("session.focus_direction", map[string]any{"direction": dir})
			return
		}
	}
	if a.copy != nil {
		a.copyKey(k)
		return
	}
	rk, ok := rexKey(k)
	if !ok {
		return
	}
	if p := a.panes[a.focusedBlock()]; p != nil && p.ready() {
		_ = p.term.ScrollViewportBottom()
	}
	a.send("client.key", map[string]any{"key": rk})
}
