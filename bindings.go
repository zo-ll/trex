package main

import "strings"

// binding is a key sequence after the M-q prefix and what it does. The
// README's key section is generated from these tables (see
// TestReadmeKeysMatchBindings), so the code is the only source.
type binding struct {
	keys string // the keys after M-q, separated by spaces, such as "p 5"
	help string
	run  func(a *app)
}

// prefixBindings follow the user's tmux key tables.
var prefixBindings = []binding{
	{"p 3", "Split side by side; the new pane gets 30 %", func(a *app) { a.split("horizontal", 0.7) }},
	{"p 5", "Split side by side; the new pane gets 50 %", func(a *app) { a.split("horizontal", 0.5) }},
	{"p 7", "Split side by side; the new pane gets 70 %", func(a *app) { a.split("horizontal", 0.3) }},
	{"p n", "Split one above the other", func(a *app) { a.split("vertical", 0.5) }},
	{"p k", "Close the pane", (*app).closePane},
	{"p q", "Close the pane", (*app).closePane},
	{"p z", "Zoom the pane, or undo the zoom", func(a *app) { a.send("session.zoom_block", map[string]any{}) }},
	{"w n", "New window", func(a *app) { a.send("session.new_window", map[string]any{"layout": newBlock()}) }},
	{"w r", "Rename the window", (*app).renameWindow},
	{"w k", "Close the window, after a question", (*app).closeWindow},
	{"w q", "Close the window, after a question", (*app).closeWindow},
	{"s s", "Pick a session and switch to it", (*app).pickSession},
	{"s n", "New session", (*app).newSession},
	{"s r", "Rename the session", (*app).renameSession},
	{"s k", "Destroy the session, after a question", (*app).destroySession},
	{"s q", "Destroy the session, after a question", (*app).destroySession},
	{"[", "Copy mode: move with vi keys, `v` selects, `y` or Enter copies, `q` quits", (*app).enterCopy},
	{"d d", "Detach", func(a *app) { a.quit = "detached" }},
}

// directHelp describes the keys and mouse actions that need no prefix. They
// are matched in handleInput and handleMouse; TestDirectHelpMatchesBehavior
// checks each row against them.
var directHelp = [][2]string{
	{"`M-h/j/k/l`, `M-arrows`", "Focus the pane in that direction"},
	{"`M-H` / `M-L`", "Previous / next window"},
	{"`M-q`", "Start a key sequence from the table below"},
	{"Click", "Focus a pane"},
	{"Mouse in a program that asks for it (vim `mouse=a`, htop)", "Goes to the program"},
	{"Wheel elsewhere, Shift+mouse, or a pane scrolled back", "Local scrollback; trex keeps the mouse"},
	{"Left-button drag that trex keeps", "Select text; the release copies it"},
}

// prefixKey handles a key typed after M-q. A complete sequence runs its
// binding; the start of a longer one waits for the next key; anything else,
// and any named key such as Escape, cancels.
func (a *app) prefixKey(ch string) {
	seq := ch
	if a.seq != "" {
		seq = a.seq + " " + ch
	}
	a.prefix, a.seq = false, ""
	a.dirty = true
	for _, b := range prefixBindings {
		switch {
		case b.keys == seq:
			b.run(a)
			return
		case strings.HasPrefix(b.keys, seq+" "):
			a.prefix, a.seq = true, seq
		}
	}
}

func (a *app) split(dir string, ratio float64) {
	a.send("session.new_split", map[string]any{
		"direction": dir, "side": "after", "ratio": ratio,
		"layout": newBlock(), "focus": true,
	})
}

func (a *app) closePane() {
	if b := a.focusedBlock(); b != "" {
		a.send("block.close", map[string]any{"block_id": b})
	}
}

// closeWindow asks, then closes the window that was active when it asked,
// even if another client switched windows meanwhile.
func (a *app) closeWindow() {
	w := a.view.Active()
	if w == nil {
		return
	}
	id := w.WindowID
	a.confirm("Close window "+w.Label+"? Its programs end.", func() {
		a.send("session.close_window", map[string]any{"window_id": id})
	})
}
