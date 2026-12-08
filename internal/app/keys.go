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

// keyList is a picker that takes Enter also without a match if a new keymap came,
// so that Enter then always leads to the new list.
type keyList struct {
	widget.Picker
	old func() bool
}

func (l *keyList) Key(k input.Key) (done, ok bool) {
	if k.Name == input.KeyEnter && l.old() {
		return true, true
	}
	return l.Picker.Key(k)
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
	keymap := a.keymaps
	p := &keyList{Picker: widget.Picker{Title: "Keys"}, old: func() bool { return keymap != a.keymaps }}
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
		switch {
		case p.old(): // the list is old, so the user picks again
			a.showKeys()
			a.status("the keys changed")
		case b.Action == forward:
			// The server runs a Lua function only for its key, and types the key
			// into the pane if the function does not take it.
			a.status("press " + keysText(b) + " to run it")
		default:
			a.perform(b, nil)
		}
	})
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
		if !a.canPerform(b.Action) {
			continue
		}
		keys, known := oneSpelling(b.Keys)
		if slices.ContainsFunc(above, func(u used) bool {
			n := min(len(u.keys), len(keys))
			return u.mode == b.Mode && slices.Equal(u.keys[:n], keys[:n])
		}) {
			continue
		}
		above = append(above, used{b.Mode, keys}) // trex waits for the rest, also if it cannot know it
		if known {
			out = append(out, b)
		}
	}
	return out
}

// oneSpelling spells the keys of a binding in one way: alt+[KeyX] as alt+x. known
// is false if trex cannot know one of them. That one stays as it is.
func oneSpelling(keys []string) (out []string, known bool) {
	known = true
	for _, s := range keys {
		if k, ok := rexinput.Parse(s); ok {
			s = rexinput.Spellings(k)[0]
		} else {
			known = false
		}
		out = append(out, s)
	}
	return out, known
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
