package app

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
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
		last, _ := rexinput.Parse(b.Keys[len(b.Keys)-1]) // a Lua function gets the key
		a.perform(b, []input.Key{last})
	})
	a.modal.keys = true
}

// workingBindings returns the bindings that a key can run. One never runs if
// another above it has the same keys, or the first of them, or goes on from them.
func (a *app) workingBindings() []rexapi.Binding {
	type used struct {
		mode string
		keys []string
	}
	var out []rexapi.Binding
	var above []used
	for _, b := range a.bindings {
		keys, ok := oneSpelling(b.Keys)
		if !ok || !a.canPerform(b.Action) {
			continue
		}
		if !slices.ContainsFunc(above, func(u used) bool {
			n := min(len(u.keys), len(keys))
			return u.mode == b.Mode && slices.Equal(u.keys[:n], keys[:n])
		}) {
			out = append(out, b)
			above = append(above, used{b.Mode, keys})
		}
	}
	return out
}

// oneSpelling spells the keys of a binding in one way: alt+[KeyX] as alt+x. ok is
// false if trex cannot know one of them.
func oneSpelling(keys []string) (out []string, ok bool) {
	for _, s := range keys {
		k, ok := rexinput.Parse(s)
		if !ok {
			return nil, false
		}
		out = append(out, rexinput.Spellings(k)[0])
	}
	return out, true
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
