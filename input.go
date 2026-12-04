package main

import (
	"unicode"

	"github.com/zo-ll/tide"
)

func (a *app) handleInput(ev tide.Event) {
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
	if a.table != "" {
		a.handleTable(k)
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
			a.table = "prefix"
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
	rk, ok := rexKey(k)
	if !ok {
		return
	}
	if p := a.panes[a.focusedBlock()]; p != nil && p.ready() {
		_ = p.term.ScrollViewportBottom()
	}
	a.send("client.key", map[string]any{"key": rk})
}

// handleTable runs the key after the M-q prefix, following the user's tmux
// key tables.
func (a *app) handleTable(k tide.Key) {
	t := a.table
	a.table = ""
	a.dirty = true
	if k.Name != "" {
		return // escape or any other named key cancels
	}
	ch := string(unicode.ToLower(k.Rune))
	focused := a.focusedBlock()
	split := func(dir string, ratio float64) {
		a.send("session.new_split", map[string]any{
			"direction": dir, "side": "after", "ratio": ratio,
			"layout": newBlock(), "focus": true,
		})
	}
	switch t {
	case "prefix":
		switch ch {
		case "p", "w", "d":
			a.table = ch
		}
	case "p":
		switch ch {
		case "3":
			split("horizontal", 0.7)
		case "5":
			split("horizontal", 0.5)
		case "7":
			split("horizontal", 0.3)
		case "n":
			split("vertical", 0.5)
		case "k", "q":
			if focused != "" {
				a.send("block.close", map[string]any{"block_id": focused})
			}
		case "z":
			a.send("session.zoom_block", map[string]any{})
		}
	case "w":
		switch ch {
		case "n":
			a.send("session.new_window", map[string]any{"layout": newBlock()})
		case "k", "q":
			a.send("session.close_window", map[string]any{})
		}
	case "d":
		if ch == "d" {
			a.quit = "detached"
		}
	}
}
