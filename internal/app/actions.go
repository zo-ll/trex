package app

import (
	"strconv"

	"github.com/zo-ll/trex/internal/layout"
)

// action is something trex does itself. Key bindings name it. The names
// are those of the Rex docs where they exist, such as pane.split.
type action struct {
	title string
	run   func(a *app, args map[string]any)
}

var actions = map[string]action{
	"pane.split":             {"Split Pane", (*app).splitPane},
	"pane.close":             {"Close Pane", func(a *app, _ map[string]any) { a.closePane() }},
	"pane.zoom":              {"Zoom Pane", func(a *app, _ map[string]any) { a.send("session.zoom_block", map[string]any{}) }},
	"pane.resize":            {"Resize Pane", (*app).resizePane},
	"pane.move":              {"Move Pane", (*app).movePane},
	"pane.toggle_floating":   {"Toggle Floating Pane", (*app).toggleFloating},
	"pane.new_floating":      {"New Floating Pane", (*app).newFloating},
	"pane.minimize_floating": {"Minimize Floating Pane", func(a *app, _ map[string]any) { a.minimizeFloating() }},
	"pane.focus":             {"Focus Pane", (*app).focusPane},
	"pane.focus_waiting":     {"Go to a Waiting Pane", func(a *app, _ map[string]any) { a.goToWaiting() }},
	"client.tab.previous":    {"Previous Window", func(a *app, _ map[string]any) { a.send("session.focus_previous_window", map[string]any{"wrap": true}) }},
	"client.tab.next":        {"Next Window", func(a *app, _ map[string]any) { a.send("session.focus_next_window", map[string]any{"wrap": true}) }},
	"window.new": {"New Window", func(a *app, _ map[string]any) {
		a.send("session.new_window", map[string]any{"layout": a.newShell()})
	}},
	"window.focus":         {"Focus Window", (*app).focusWindow},
	"window.rename":        {"Rename Window…", func(a *app, _ map[string]any) { a.renameWindow() }},
	"window.send":          {"Send Window to Session…", func(a *app, _ map[string]any) { a.sendWindow() }},
	"window.close":         {"Close Window…", func(a *app, _ map[string]any) { a.closeWindow() }},
	"session.pick":         {"Switch Session…", func(a *app, _ map[string]any) { a.pickSession() }},
	"session.new":          {"New Session…", func(a *app, _ map[string]any) { a.newSession() }},
	"session.rename":       {"Rename Session…", func(a *app, _ map[string]any) { a.renameSession() }},
	"session.destroy":      {"Destroy Session…", func(a *app, _ map[string]any) { a.destroySession() }},
	"session.save":         {"Save Session", func(a *app, _ map[string]any) { a.saveSession() }},
	"session.restore":      {"Restore Session…", func(a *app, _ map[string]any) { a.restoreSession() }},
	"session.delete_saved": {"Delete Saved Session…", func(a *app, _ map[string]any) { a.deleteSaved() }},
	"session.undo_close":   {"Undo Close", func(a *app, _ map[string]any) { a.send("client.undo_close", map[string]any{}) }},
	"copy.enter":           {"Copy Mode", func(a *app, _ map[string]any) { a.enterCopy() }},
	"client.mode.enter":    {"Enter Mode", (*app).enterMode},
	"client.mode.exit":     {"Exit Mode", func(a *app, _ map[string]any) { a.exitMode() }},
	"client.mode.exit_all": {"Exit All Modes", func(a *app, _ map[string]any) { a.exitAllModes() }},
	"client.detach":        {"Detach", func(a *app, _ map[string]any) { a.quit = "detached" }},
	"client.pass_keys":     {"Pass Keys to the Pane", func(a *app, _ map[string]any) { a.passKeys(!a.passing) }},
}

// actionArgs describes the arguments of the actions that take some, for
// the README.
var actionArgs = map[string]string{
	"pane.split":           "`layout`: `master-stack` (the default), `horizontal` (side by side) or `vertical` (one above the other); `size`: for the last two, the new pane's share in percent, 50 if left out. `direction`, `right` or `down`, works as in other Rex clients",
	"pane.focus":           "`direction`: `left`, `down`, `up` or `right`",
	"pane.toggle_floating": "`width` and `height`: the size of a new one in percent of the window, 80 and 70 if left out",
	"pane.new_floating":    "`width` and `height`: the size in percent of the window, 80 and 70 if left out",
	"pane.resize":          "`direction`: `left`, `down`, `up` or `right`; `amount`: how far to move the border, in percent of the split, 5 if left out. A floating pane gets larger with `right` and `down`, and smaller with `left` and `up`, in percent of the window",
	"pane.move":            "`direction`: `left`, `down`, `up` or `right`; `amount`: how far to move a floating pane, in percent of the window, 5 if left out",
	"client.mode.enter":    "`name`: the mode; `once`: leave it after one key, `false` if left out",
	openURLAction:          "`url`: the link, which starts with `http:`, `https:` or `mailto:`",
	"window.focus":         "`number`: the window's number on the status line, from 1",
}

// splitPane makes a new pane. The layout says where it goes: master-stack, the
// default, puts it in the stack (newPane); horizontal and vertical split the
// focused pane, with the new one on the right or below. size is then the new
// pane's share in percent, 50 if left out.
//
// Other Rex clients have no layout but a direction, right or down, which
// stands for horizontal or vertical.
func (a *app) splitPane(args map[string]any) {
	lay, ok := args["layout"].(string)
	if !ok {
		switch args["direction"] {
		case "right":
			lay = layout.SideBySide
		case "down":
			lay = layout.Stacked
		default:
			lay = masterStack
		}
	}
	switch lay {
	case masterStack:
		a.newPane()
		return
	case layout.SideBySide, layout.Stacked:
	default:
		a.status("pane.split: no layout " + strconv.Quote(lay))
		return
	}
	size, ok := args["size"].(float64) // JSON numbers decode as float64
	if !ok || size <= 0 || size >= 100 {
		size = 50
	}
	target := ""
	if a.viewIsCurrent() {
		if w := a.view.Active(); w != nil {
			target = w.WindowID
			a.stacks[target] = &stack{manual: true}
		}
	} else {
		target = a.nextWindow
	}
	if target == "" {
		a.manualSplitLoose++
	} else {
		if a.manualSplits == nil {
			a.manualSplits = map[string]int{}
		}
		a.manualSplits[target]++
	}
	a.send("session.new_split", map[string]any{
		"direction": lay, "side": "after", "ratio": (100 - size) / 100,
		"layout": a.newShell(), "focus": true,
	})
}

// focusPane focuses the pane in direction left, down, up or right.
func (a *app) focusPane(args map[string]any) {
	if d, ok := args["direction"].(string); ok {
		a.send("session.focus_direction", map[string]any{"direction": d})
	}
}

// focusWindow shows the window with the given number on the status line.
// A number that no window has does nothing.
func (a *app) focusWindow(args map[string]any) {
	n, _ := args["number"].(float64) // JSON numbers decode as float64
	if i := int(n) - 1; i >= 0 && i < len(a.view.Windows) {
		a.send("session.focus_window", map[string]any{"window_id": a.view.Windows[i].WindowID})
	}
}

func (a *app) closePane() {
	if b := a.focusedBlock(); b != "" {
		a.rememberPlace(b)
		a.send("block.close", undoable(map[string]any{"block_id": b}))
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
	a.confirm("Close window "+a.windowName(w)+"? Its programs end.", func() {
		a.send("session.close_window", undoable(map[string]any{"window_id": id}))
	})
}
