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

// resizePane moves a border of the focused pane in a direction, by amount
// percent of the split, 5 if left out.
func (a *app) resizePane(args map[string]any) {
	dir, _ := args["direction"].(string)
	if !slices.Contains([]string{"left", "right", "up", "down"}, dir) {
		return
	}
	amount, ok := args["amount"].(float64)
	if !ok || amount <= 0 {
		amount = 5
	}
	w := a.view.Active()
	if w == nil || w.ZoomedBlockID != "" {
		return // a zoomed pane has no border
	}
	size := a.hostSize()
	for _, l := range w.Layers {
		r, split := layout.MoveDivider(l.Layout, w.FocusedBlockID, dir, amount, size.Cols, size.Rows-1)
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
