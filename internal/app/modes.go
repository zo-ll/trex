package app

import (
	"slices"
	"strconv"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
)

// activeMode is a key mode that the user entered. Its bindings come before
// those of the modes entered earlier, and those outside every mode.
type activeMode struct {
	name string
	once bool // leave it after one of its bindings ran
}

// enterMode enters the key mode name; with once, only for one binding.
func (a *app) enterMode(args map[string]any) {
	name, _ := args["name"].(string)
	once, _ := args["once"].(bool)
	if _, ok := a.modeInfo[name]; !ok {
		a.status("client.mode.enter: no mode " + strconv.Quote(name))
		return
	}
	if n := len(a.modes); n > 0 && a.modes[n-1].name == name {
		a.modes = a.modes[:n-1] // it is there already
	}
	a.modes = append(a.modes, activeMode{name, once})
	a.dirty = true
}

// exitMode leaves the mode that was entered last.
func (a *app) exitMode() {
	if n := len(a.modes); n > 0 {
		a.modes = a.modes[:n-1]
		a.dirty = true
	}
}

func (a *app) exitAllModes() {
	a.modes = nil
	a.dirty = true
}

// modeName is the name of the mode that was entered last, or "".
func (a *app) modeName() string {
	if n := len(a.modes); n > 0 {
		return a.modes[n-1].name
	}
	return ""
}

// exclusive reports whether a mode keeps unbound keys from the pane.
func (a *app) exclusive() bool {
	return slices.ContainsFunc(a.modes, func(m activeMode) bool { return a.modeInfo[m.name].Exclusive })
}

// bindInModes gives the typed keys to the active modes, the last one first. It
// reports whether one of them took the keys.
func (a *app) bindInModes(keys []input.Key) bool {
	for i := len(a.modes) - 1; i >= 0; i-- {
		m := a.modes[i]
		if b := a.findBinding(m.name, keys); b != nil {
			// client.mode.exit leaves this mode by itself, if it is the last one.
			exits := b.Action == "client.mode.exit" && i == len(a.modes)-1
			if m.once && len(b.Keys) == len(keys) && !exits {
				a.modes = slices.Delete(a.modes, i, i+1) // before its action enters another one
				a.dirty = true
			}
			a.runBinding(b, keys)
			return true
		}
		if i == len(a.modes)-1 && len(keys) == 1 && keys[0].Name == input.KeyEscape && keys[0].Mods == 0 {
			a.exitMode()
			return true
		}
		info := a.modeInfo[m.name]
		for _, b := range info.Blocked {
			if len(b) >= len(keys) && startsWith(b, keys) {
				if len(b) > len(keys) { // wait for the rest, as for a binding
					a.pending = keys
					a.dirty = true
				}
				return true
			}
		}
		if info.Exclusive {
			return true
		}
	}
	return false
}

// setModes takes over the modes of a keymap. Active ones that are gone end.
func (a *app) setModes(modes []rexapi.Mode) {
	a.modeInfo = map[string]rexapi.Mode{}
	for _, m := range modes {
		a.modeInfo[m.Name] = m
	}
	a.modes = slices.DeleteFunc(a.modes, func(m activeMode) bool { _, ok := a.modeInfo[m.name]; return !ok })
}

// step reads the arguments of pane.resize and pane.move: a direction, or "" if
// it is none, and an amount in percent, 5 if left out.
func step(args map[string]any) (dir string, amount float64) {
	dir, _ = args["direction"].(string)
	if !slices.Contains([]string{"left", "right", "up", "down"}, dir) {
		return "", 0
	}
	amount, ok := args["amount"].(float64)
	if !ok || amount <= 0 {
		amount = 5
	}
	return dir, amount
}

// movePane swaps the focused pane with its neighbor in a direction. A floating
// pane moves over the window instead.
func (a *app) movePane(args map[string]any) {
	dir, amount := step(args)
	if dir == "" {
		return
	}
	a.whenCurrent(func(w *rexapi.Window) {
		if w.ZoomedBlockID != "" {
			return
		}
		if l := focusedFloating(w); l != nil {
			a.moveFloating(l, dir, amount)
		} else if other := layout.Neighbor(w.Tiled(), w.FocusedBlockID, dir); other != "" {
			a.send("session.swap_blocks", map[string]any{"block_id": w.FocusedBlockID, "other_block_id": other})
		}
	})
}

// paneStep is an action on the focused pane or the active window that waits for
// a current view.
type paneStep struct {
	block   string // the focused pane, or "" while a change of the focus is open
	focuses int    // a.focuses when the user asked for it
	do      func(w *rexapi.Window)
}

// whenCurrent runs do with the active window once the view has the effect of
// the requests before it: each step of a held key counts from the one before,
// and a step after a change of the focus is for the new pane.
func (a *app) whenCurrent(do func(w *rexapi.Window)) {
	s := paneStep{focuses: a.focuses, do: do}
	if a.viewIsCurrent() {
		a.settled = a.focuses
	}
	if a.settled == a.focuses {
		s.block = a.focusedBlock()
	}
	a.steps = append(a.steps, s)
	a.runSteps()
}

// runSteps runs the waiting steps while the view is current. It drops those of
// a pane that lost the focus after the user asked for them.
func (a *app) runSteps() {
	for a.viewIsCurrent() {
		a.settled = a.focuses
		a.nextWindow = a.view.ActiveWindowID
		if len(a.steps) == 0 {
			return
		}
		s := a.steps[0]
		a.steps = a.steps[1:]
		w := a.view.Active()
		if w == nil || s.block == "" && s.focuses != a.focuses {
			continue // the focus changed again, so its pane is not known
		}
		if s.block == "" { // the change of the focus is done: the rest is for this pane too
			s.block = w.FocusedBlockID
			for i := range a.steps {
				if a.steps[i].focuses == s.focuses {
					a.steps[i].block = s.block
				}
			}
		}
		if w.FocusedBlockID == s.block {
			s.do(w)
		}
	}
}

// resizePane moves a border of the focused pane in a direction, by amount
// percent of the split. A floating pane that is alone in its layer changes its
// size instead.
func (a *app) resizePane(args map[string]any) {
	dir, amount := step(args)
	if dir == "" {
		return
	}
	w := a.view.Active()
	if w == nil || w.ZoomedBlockID != "" {
		return // a zoomed pane has no border
	}
	if l := focusedFloating(w); l != nil && len(l.Layout.Leaves()) == 1 {
		a.whenCurrent(func(w *rexapi.Window) {
			if l := focusedFloating(w); l != nil {
				a.resizeFloating(l, dir, amount)
			}
		})
		return
	}
	size := a.hostSize()
	for _, l := range w.Layers {
		r, split := layout.MoveDivider(l.Layout, w.FocusedBlockID, dir, amount, size.Cols, a.paneRows(size.Rows))
		if split == nil {
			continue
		}
		split.Ratio = r.Ratio // the next key counts from here, also before the new view
		a.resizeSplits([]layout.Resize{r})
		if st := a.stacks[w.WindowID]; st != nil && !st.manual && l.Kind == "tiled" {
			st.until = time.Now().Add(settleTime)
			if split == l.Layout.Split {
				st.share = r.Ratio
			} else {
				st.resized = true
			}
		}
		return
	}
}
