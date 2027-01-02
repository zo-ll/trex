package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
)

func (a *app) handleInput(ev input.Event) {
	switch ev.Kind {
	case input.EventColor:
		a.hostColor(ev.Color)
		return
	case input.EventFocus:
		a.hostFocus(ev.Focused)
		return
	case input.EventStatus:
		a.startRelay(func() { a.relay.takes = true })
		return
	case input.EventTheme:
		term.QueryColors(a.out)
		return
	}
	if a.modal == nil && (ev.Kind == input.EventKey || ev.Kind == input.EventPaste) {
		a.typedAt = time.Now()
	}
	if isUse(ev) {
		a.takeBack()
	}
	if a.modal != nil { // it takes the keys, the mouse, and a paste for its text or filter
		switch m := ev.Mouse; {
		case ev.Kind == input.EventPaste:
			if p, ok := a.modal.w.(*widget.Prompt); ok {
				p.Paste(ev.Paste)
			} else if p := listOf(a.modal.w); p != nil {
				pasteLine(p, ev.Paste)
			}
			a.dirty = true
		case ev.Kind == input.EventKey:
			a.modalKey(ev.Key)
		case ev.Kind == input.EventMouse && a.held[m.Button].program && (m.Motion || !m.Press) && m.Wheel == 0 && m.WheelX == 0:
			a.handleMouse(m) // a program still gets the drag and release of its press
		case ev.Kind == input.EventMouse:
			a.modalMouse(m)
		}
		return
	}
	switch ev.Kind {
	case input.EventMouse:
		a.handleMouse(ev.Mouse)
		return
	case input.EventPaste:
		switch {
		case a.copy != nil && a.search.typing:
			a.searchPaste(ev.Paste)
			return
		case a.copy != nil || a.exclusive():
			return // as typed text
		}
		if b := a.focusedBlock(); b != "" && ev.Paste != "" {
			a.paste(b, ev.Paste)
		}
		return
	}
	k := ev.Key
	if a.msg != "" {
		a.msg = ""
		a.dirty = true
	}
	if a.passing {
		a.passKey(k)
		return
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

// paste gives text to the program in block b. A text that is too large for one
// request goes nowhere, and trex says so: in parts, it would be several pastes
// for the program, and a shell or an editor can act on each one.
func (a *app) paste(b, text string) {
	if a.msg != "" { // as for a key
		a.msg = ""
		a.dirty = true
	}
	err := a.send("block.event", map[string]any{"block_id": b,
		"event": map[string]any{"type": "paste", "payload": map[string]any{"text": text}}})
	var large *rexapi.TooLargeError
	if errors.As(err, &large) {
		a.status(fmt.Sprintf("not pasted: the text is too large (Rex takes at most %d KiB at once)", large.Limit>>10))
		return
	}
	a.typed = true
}

// sendKey sends a key to the focused pane, after the earlier keys of its
// sequence, which only Lua functions bound to the sequence see.
func (a *app) sendKey(k input.Key, prefix []string) {
	rk, ok := rexinput.Key(k)
	if !ok {
		return
	}
	if p := a.panes[a.focusedBlock()]; p != nil && p.Ready() {
		_ = p.Term.ScrollViewportBottom()
	}
	req := map[string]any{"key": rk}
	if len(prefix) > 0 {
		req["prefix"] = prefix
	}
	a.typed = true
	a.send("client.key", req)
}
