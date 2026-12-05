package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

// defaultBinding is a binding of trex's defaults layer, with its text for
// the README key section.
type defaultBinding struct {
	rexapi.Binding
	help string
}

func def(keys, action string, args map[string]any, help string) defaultBinding {
	return defaultBinding{rexapi.Binding{Keys: strings.Fields(keys), Action: action, Args: args}, help}
}

func dir(d string) map[string]any { return map[string]any{"direction": d} }

// defaults is trex's defaults layer. It follows the user's tmux key
// tables, with alt+q as the prefix. The README's key section is generated
// from it (see TestReadmeKeysMatchBindings), so the code is the only
// source.
var defaults = []defaultBinding{
	def("alt+h", "pane.focus", dir("left"), "Focus the pane in that direction"),
	def("alt+j", "pane.focus", dir("down"), "Focus the pane in that direction"),
	def("alt+k", "pane.focus", dir("up"), "Focus the pane in that direction"),
	def("alt+l", "pane.focus", dir("right"), "Focus the pane in that direction"),
	def("alt+left", "pane.focus", dir("left"), "Focus the pane in that direction"),
	def("alt+down", "pane.focus", dir("down"), "Focus the pane in that direction"),
	def("alt+up", "pane.focus", dir("up"), "Focus the pane in that direction"),
	def("alt+right", "pane.focus", dir("right"), "Focus the pane in that direction"),
	def("alt+shift+h", "client.tab.previous", nil, "Previous window"),
	def("alt+shift+left", "client.tab.previous", nil, "Previous window"),
	def("alt+shift+l", "client.tab.next", nil, "Next window"),
	def("alt+shift+right", "client.tab.next", nil, "Next window"),
	def("alt+q p 3", "pane.split", map[string]any{"direction": "right", "size": 30.0}, "Split side by side; the new pane gets 30 %"),
	def("alt+q p 5", "pane.split", map[string]any{"direction": "right", "size": 50.0}, "Split side by side; the new pane gets 50 %"),
	def("alt+q p 7", "pane.split", map[string]any{"direction": "right", "size": 70.0}, "Split side by side; the new pane gets 70 %"),
	def("alt+q p n", "pane.split", dir("down"), "Split one above the other"),
	def("alt+q p k", "pane.close", nil, "Close the pane"),
	def("alt+q p q", "pane.close", nil, "Close the pane"),
	def("alt+q p z", "pane.zoom", nil, "Zoom the pane, or undo the zoom"),
	def("alt+q w n", "window.new", nil, "New window"),
	def("alt+q w r", "window.rename", nil, "Rename the window"),
	def("alt+q w k", "window.close", nil, "Close the window, after a question"),
	def("alt+q w q", "window.close", nil, "Close the window, after a question"),
	def("alt+q s s", "session.pick", nil, "Pick a session and switch to it"),
	def("alt+q s n", "session.new", nil, "New session"),
	def("alt+q s r", "session.rename", nil, "Rename the session"),
	def("alt+q s k", "session.destroy", nil, "Destroy the session, after a question"),
	def("alt+q s q", "session.destroy", nil, "Destroy the session, after a question"),
	def("alt+q [", "copy.enter", nil, "Copy mode: move with vi keys, `v` selects, `y` or Enter copies, `q` quits"),
	def("alt+q d d", "client.detach", nil, "Detach"),
}

// defaultBindings returns the defaults layer without its README text.
func defaultBindings() []rexapi.Binding {
	out := make([]rexapi.Binding, len(defaults))
	for i, d := range defaults {
		out[i] = d.Binding
	}
	return out
}

// bindKey gives a key to the key bindings, with the keys of the sequence
// that is open before it. It reports whether the bindings took the key:
// it ran a binding, opened or continued a sequence, or ended a sequence
// that it does not continue. Among the bindings that start with the keys,
// the first that trex can perform decides, as client.keymap orders them.
func (a *app) bindKey(k tide.Key) bool {
	keys := append(a.pending, k)
	a.pending = nil
	if len(keys) > 1 {
		a.dirty = true
	}
	for _, b := range a.bindings {
		if b.Mode != "" || len(b.Keys) < len(keys) || !startsWith(b.Keys, keys) || !a.canPerform(b.Action) {
			continue
		}
		if len(b.Keys) > len(keys) {
			a.pending = keys
			a.dirty = true
			return true
		}
		a.perform(b, keys)
		return true
	}
	return len(keys) > 1 // a key that no sequence continues ends it, and goes nowhere
}

// startsWith reports whether the binding keys start with the typed keys.
func startsWith(bound []string, typed []tide.Key) bool {
	for i, k := range typed {
		if !slices.Contains(keySpellings(k), bound[i]) {
			return false
		}
	}
	return true
}

// forward names a key that a Lua function in the config file or a
// client script takes: the server runs it when trex sends it the key.
const forward = "client.key.forward"

func (a *app) canPerform(name string) bool {
	_, ok := actions[name]
	return ok || name == forward || a.serverActions[name]
}

// perform runs the binding of the typed keys: trex's own action, a key for
// a Lua function, or an action of the config file or a block.
func (a *app) perform(b rexapi.Binding, keys []tide.Key) {
	switch act, ok := actions[b.Action]; {
	case ok:
		act.run(a, b.Args)
	case b.Action == forward:
		a.sendKey(keys[len(keys)-1], b.Keys[:len(b.Keys)-1])
	default:
		a.serverAction(b.Action, b.Args)
	}
}

// serverAction runs an action of the config file or a block on the
// focused block. A config file action may ask trex to perform its own
// actions afterwards.
func (a *app) serverAction(name string, args map[string]any) {
	req := map[string]any{"action": name, "origin": "key", "session_id": a.sid}
	if args != nil {
		req["args"] = args
	}
	if a.sendHook != nil {
		a.sendHook("client.action", req)
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var r struct {
			ClientActions []rexapi.QueuedAction `json:"client_actions"`
		}
		err := c.Call(ctx, "client.action", req, &r)
		return func() {
			if err != nil {
				a.status(name + ": " + err.Error())
				return
			}
			a.performQueued(r.ClientActions)
		}
	})
}

// performQueued performs the actions that a config file action queued
// for trex. It skips names that trex does not know.
func (a *app) performQueued(queued []rexapi.QueuedAction) {
	for _, q := range queued {
		if act, ok := actions[q.Action]; ok {
			act.run(a, q.Args)
		}
	}
}

// pendingText shows the keys of the open sequence, such as "alt+q p".
func (a *app) pendingText() string {
	var s []string
	for _, k := range a.pending {
		s = append(s, keySpellings(k)[0])
	}
	return strings.Join(s, " ")
}

// keymapRequest asks for the keymap with trex's actions and its defaults
// layer, beneath the user's config file.
func keymapRequest() map[string]any {
	var decl []map[string]any
	for _, name := range slices.Sorted(maps.Keys(actions)) {
		decl = append(decl, map[string]any{"name": name, "kind": "client", "title": actions[name].title})
	}
	return map[string]any{
		"actions":  decl,
		"defaults": []any{map[string]any{"name": "trex", "bindings": defaultBindings()}},
	}
}

// loadKeymap reads the keymap from the server. The keys keep the bindings
// they have until it comes, and when it fails.
func (a *app) loadKeymap() {
	req := keymapRequest()
	if a.sendHook != nil {
		a.sendHook("client.keymap", req)
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var km rexapi.Keymap
		err := c.Call(ctx, "client.keymap", req, &km)
		return func() {
			if err != nil {
				a.status("keymap: " + err.Error())
				return
			}
			a.applyKeymap(&km)
		}
	})
}

// applyKeymap uses a keymap from the server and shows its first problem.
func (a *app) applyKeymap(km *rexapi.Keymap) {
	a.bindings, a.keymapHash = km.Bindings, km.Config.Hash
	a.serverActions = map[string]bool{}
	for _, act := range km.Actions {
		a.serverActions[act.Name] = true
	}
	if len(km.Diagnostics) == 0 {
		return
	}
	d := km.Diagnostics[0]
	msg := strings.TrimPrefix(d.Source+": "+d.Message, ": ")
	if n := len(km.Diagnostics) - 1; n > 0 {
		msg += fmt.Sprintf(" (+%d more)", n)
	}
	a.status(msg)
}

// keymapChanged reads the keymap again when the server loaded a config
// file that differs from the one the keymap came from.
func (a *app) keymapChanged(payload json.RawMessage) {
	var p struct {
		Hash string `json:"hash"`
	}
	if json.Unmarshal(payload, &p) == nil && p.Hash != a.keymapHash {
		a.loadKeymap()
	}
}
