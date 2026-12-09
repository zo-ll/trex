package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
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

// paletteList is the list of the palette. It lays out its lines for the
// width of the frame on each draw, so that a resize keeps the keys in view.
type paletteList struct {
	keyList
	entries []paletteEntry
	width   int // of the longest title
	cols    int // the frame width of the current lines
	picked  map[string]paletteEntry
}

// layout makes the lines for a frame cols wide: the title, padded so that the
// keys line up, then the keys. The picker is at most 92 columns wide, inside
// a margin of 4, with a marker of 2 before each line. When a line does not
// fit, the padding goes first. A line that still does not fit puts its keys
// first, so the picker cuts the end of the title, never the keys, and the
// filter still sees the whole title.
func (l *paletteList) layout(cols int) {
	if cols == l.cols && l.picked != nil {
		return
	}
	l.cols = cols
	room := min(92, cols-4) - 2
	l.Items, l.picked = nil, map[string]paletteEntry{}
	for _, e := range l.entries {
		keys := strings.Join(e.keys, ", ")
		item := e.title
		if keys != "" {
			left := room - 2 - text.DisplayWidth(keys) // for the title and its padding
			if tw := text.DisplayWidth(e.title); tw <= left {
				item = e.title + strings.Repeat(" ", min(l.width, left)-tw) + "  " + keys
			} else {
				item = keys + "  " + e.title
			}
		}
		l.Items = append(l.Items, item)
		l.picked[item] = e
	}
}

func (l *paletteList) Draw(f *screen.Frame) {
	l.layout(f.Cols)
	l.Picker.Draw(f)
}

// showPalette lists every action that trex can run, by title, with its keys,
// and runs the one that the user picks.
func (a *app) showPalette() {
	keymap := a.keymaps
	p := &paletteList{
		keyList: keyList{Picker: widget.Picker{Title: "Commands"}, old: func() bool { return keymap != a.keymaps }},
		entries: a.paletteEntries(),
	}
	for _, e := range p.entries {
		p.width = max(p.width, text.DisplayWidth(e.title))
	}
	p.layout(a.hostSize().Cols) // Enter can come before the first draw
	a.open(p, func(ok bool) {
		if !ok {
			return
		}
		e := p.picked[p.Choice()]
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
