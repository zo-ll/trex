package main

import "github.com/zo-ll/tide"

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
	if a.bindKey(k) {
		return
	}
	if a.copy != nil {
		a.copyKey(k)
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
