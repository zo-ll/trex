package main

import "github.com/zo-ll/tide"

func (a *app) handleInput(ev tide.Event) {
	if a.acting && (ev.Kind == tide.EventKey || ev.Kind == tide.EventPaste) {
		a.typeAhead = append(a.typeAhead, ev) // behind the server action
		return
	}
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
	// Copy mode gets its keys before the keymap, so a global binding
	// cannot take them, except inside an open key sequence. Other keys
	// in copy mode never reach the program.
	if a.copy != nil && len(a.pending) == 0 && a.copyKey(k) {
		return
	}
	if a.bindKey(k) || a.copy != nil {
		return
	}
	a.sendKey(k, nil)
}

// sendKey sends a key to the focused pane, after the earlier keys of its
// sequence, which only Lua functions bound to the sequence see.
func (a *app) sendKey(k tide.Key, prefix []string) {
	rk, ok := rexKey(k)
	if !ok {
		return
	}
	if p := a.panes[a.focusedBlock()]; p != nil && p.ready() {
		_ = p.term.ScrollViewportBottom()
	}
	req := map[string]any{"key": rk}
	if len(prefix) > 0 {
		req["prefix"] = prefix
	}
	a.send("client.key", req)
}
