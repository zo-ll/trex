package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// The palette runs actions, so it cannot be in their table from the start.
func init() {
	actions["client.palette"] = action{"Command Palette…", func(a *app, _ map[string]any) { a.showPalette() }}
}

// needsArgs holds the actions of trex that do nothing without arguments. The
// palette shows them only with the arguments of a binding.
var needsArgs = map[string]bool{
	"pane.focus": true, "pane.resize": true, "pane.move": true,
	"client.mode.enter": true, "window.focus": true,
}

// notInPalette holds the actions that are not commands: the palette itself,
// and what trex calls only for itself.
var notInPalette = map[string]bool{"client.palette": true, idleAction: true, "trex_style": true}

// paletteEntry is a line of the palette: an action with the arguments of a
// binding, or with none, and the keys that run it.
type paletteEntry struct {
	title string
	keys  []string
	run   rexapi.Binding
}

// paletteEntries returns the lines of the palette, sorted by title. Each
// action that runs without arguments has one line, with the keys of its
// bindings without arguments. Each binding with arguments, and each key of a
// Lua function, has its own line.
func (a *app) paletteEntries() []paletteEntry {
	byName := map[string]*paletteEntry{}
	var out []*paletteEntry
	add := func(name, title string) {
		if notInPalette[name] || needsArgs[name] || title == "" || byName[name] != nil {
			return
		}
		e := &paletteEntry{title: title, run: rexapi.Binding{Action: name}}
		byName[name] = e
		out = append(out, e)
	}
	for name, act := range actions {
		add(name, act.title)
	}
	// A server action without a title is a method of a block, which needs
	// arguments.
	for name, title := range a.serverActions {
		add(name, title)
	}
	for _, b := range a.workingBindings() {
		if notInPalette[b.Action] {
			continue
		}
		keys := keysText(b)
		if e := byName[b.Action]; e != nil && len(b.Args) == 0 && b.Action != forward {
			e.keys = append(e.keys, keys)
			continue
		}
		out = append(out, &paletteEntry{title: a.bindingText(b), keys: []string{keys}, run: b})
	}
	slices.SortStableFunc(out, func(x, y *paletteEntry) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.title), strings.ToLower(y.title)), cmp.Compare(x.title, y.title))
	})
	entries := make([]paletteEntry, len(out))
	for i, e := range out {
		entries[i] = *e
	}
	return entries
}

// showPalette lists every action that trex can run, by title, with its keys,
// and runs the one that the user picks.
func (a *app) showPalette() {
	entries := a.paletteEntries()
	width := 0
	for _, e := range entries {
		width = max(width, len([]rune(e.title)))
	}
	keymap := a.keymaps
	p := &keyList{Picker: widget.Picker{Title: "Commands"}, old: func() bool { return keymap != a.keymaps }}
	picked := map[string]paletteEntry{}
	// The picker is at most 92 columns wide, inside a margin of 4, with a
	// marker of 2 before each line. In a narrow terminal the keys come right
	// after the title, so the picker does not cut them for padding.
	room := min(92, a.hostSize().Cols-4) - 2
	for _, e := range entries {
		keys := strings.Join(e.keys, ", ")
		pad := min(width, room-2-len([]rune(keys)))
		item := strings.TrimRight(fmt.Sprintf("%-*s  %s", pad, e.title, keys), " ")
		p.Items = append(p.Items, item)
		picked[item] = e
	}
	a.open(p, func(ok bool) {
		if !ok {
			return
		}
		e := picked[p.Choice()]
		switch {
		case p.old(): // the list is old, so the user picks again
			a.showPalette()
			a.status("the keys changed")
		case e.run.Action == forward:
			a.status("press " + e.keys[0] + " to run it")
		case actions[e.run.Action].run != nil:
			actions[e.run.Action].run(a, e.run.Args)
		default:
			a.serverAction(e.run.Action, e.run.Args, "palette")
		}
	})
}
