package app

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// The list runs actions, so it cannot be in their table from the start.
func init() {
	actions["client.keys"] = action{"Show Keys…", func(a *app, _ map[string]any) { a.showKeys() }}
}

// showKeys lists the key bindings, and runs the one that the user picks.
func (a *app) showKeys() {
	bindings := a.workingBindings()
	// Those outside the modes first. A sequence is next to those that start
	// with the same keys.
	slices.SortStableFunc(bindings, func(x, y rexapi.Binding) int {
		return cmp.Or(cmp.Compare(x.Mode, y.Mode), slices.Compare(x.Keys, y.Keys))
	})
	width := 0
	for _, b := range bindings {
		width = max(width, len([]rune(keysText(b))))
	}
	p := &widget.Picker{Title: "Keys"}
	picked := map[string]rexapi.Binding{}
	for _, b := range bindings {
		item := fmt.Sprintf("%-*s  %s", width, keysText(b), a.bindingText(b))
		p.Items = append(p.Items, item)
		picked[item] = b
	}
	a.open(p, func(ok bool) {
		if !ok {
			return
		}
		b := picked[p.Choice()]
		if b.Action == forward { // the server needs the key itself
			a.status("press " + keysText(b) + " to run it")
			return
		}
		a.perform(b, nil)
	})
}

// workingBindings returns the bindings that a key can run. One never runs if
// another above it has the same keys, or the first of them, or goes on from them.
func (a *app) workingBindings() []rexapi.Binding {
	var out []rexapi.Binding
	for _, b := range a.bindings {
		hidden := slices.ContainsFunc(out, func(above rexapi.Binding) bool {
			n := min(len(above.Keys), len(b.Keys))
			return above.Mode == b.Mode && slices.Equal(above.Keys[:n], b.Keys[:n])
		})
		if !hidden && a.canPerform(b.Action) {
			out = append(out, b)
		}
	}
	return out
}

// keysText shows the keys of a binding, such as "alt+q p n" or "resize/h".
func keysText(b rexapi.Binding) string {
	s := strings.Join(b.Keys, " ")
	if b.Mode != "" {
		s = b.Mode + "/" + s
	}
	return s
}

// bindingText shows what a binding does, such as "Focus Pane (left)".
func (a *app) bindingText(b rexapi.Binding) string {
	title := cmp.Or(actions[b.Action].title, a.serverActions[b.Action], b.Action)
	if b.Action == forward {
		title = "Lua function at " + b.Source
	}
	var args []string
	for _, name := range slices.Sorted(maps.Keys(b.Args)) {
		arg := fmt.Sprint(b.Args[name])
		if len(b.Args) > 1 {
			arg = name + " " + arg
		}
		args = append(args, arg)
	}
	if len(args) > 0 {
		title += " (" + strings.Join(args, ", ") + ")"
	}
	return title
}
