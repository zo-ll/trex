package main

// action is something trex does itself. Key bindings name it. The names
// are those of the Rex docs where they exist, such as pane.split.
type action struct {
	title string
	run   func(a *app, args map[string]any)
}

// actions is filled in init: some actions lead back to the key handling
// that looks them up, which a variable initializer may not.
var actions map[string]action

func init() {
	actions = map[string]action{
		"pane.split":          {"Split Pane", (*app).splitPane},
		"pane.close":          {"Close Pane", func(a *app, _ map[string]any) { a.closePane() }},
		"pane.zoom":           {"Zoom Pane", func(a *app, _ map[string]any) { a.send("session.zoom_block", map[string]any{}) }},
		"pane.focus":          {"Focus Pane", (*app).focusPane},
		"client.tab.previous": {"Previous Window", func(a *app, _ map[string]any) { a.send("session.focus_previous_window", map[string]any{"wrap": true}) }},
		"client.tab.next":     {"Next Window", func(a *app, _ map[string]any) { a.send("session.focus_next_window", map[string]any{"wrap": true}) }},
		"window.new":          {"New Window", func(a *app, _ map[string]any) { a.send("session.new_window", map[string]any{"layout": newBlock()}) }},
		"window.rename":       {"Rename Window…", func(a *app, _ map[string]any) { a.renameWindow() }},
		"window.close":        {"Close Window…", func(a *app, _ map[string]any) { a.closeWindow() }},
		"session.pick":        {"Switch Session…", func(a *app, _ map[string]any) { a.pickSession() }},
		"session.new":         {"New Session…", func(a *app, _ map[string]any) { a.newSession() }},
		"session.rename":      {"Rename Session…", func(a *app, _ map[string]any) { a.renameSession() }},
		"session.destroy":     {"Destroy Session…", func(a *app, _ map[string]any) { a.destroySession() }},
		"copy.enter":          {"Copy Mode", func(a *app, _ map[string]any) { a.enterCopy() }},
		"client.detach":       {"Detach", func(a *app, _ map[string]any) { a.quit = "detached" }},
	}
}

// actionArgs describes the arguments of the actions that take some, for
// the README.
var actionArgs = map[string]string{
	"pane.split": "`direction`: `right` or `down`; `size`: the new pane's share in percent, 50 if left out",
	"pane.focus": "`direction`: `left`, `down`, `up` or `right`",
}

// splitPane splits the focused pane. direction is right (side by side) or
// down; size is the new pane's share in percent, 50 if left out.
func (a *app) splitPane(args map[string]any) {
	dir := "horizontal"
	if args["direction"] == "down" {
		dir = "vertical"
	}
	size, ok := args["size"].(float64) // JSON numbers decode as float64
	if !ok || size <= 0 || size >= 100 {
		size = 50
	}
	a.send("session.new_split", map[string]any{
		"direction": dir, "side": "after", "ratio": (100 - size) / 100,
		"layout": newBlock(), "focus": true,
	})
}

// focusPane focuses the pane in direction left, down, up or right.
func (a *app) focusPane(args map[string]any) {
	if d, ok := args["direction"].(string); ok {
		a.send("session.focus_direction", map[string]any{"direction": d})
	}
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
