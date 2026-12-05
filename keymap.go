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
// actions afterwards, such as a focus change. Keys typed meanwhile wait
// (see hold), so they reach the pane that the action leaves focused; the
// screen still redraws.
func (a *app) serverAction(name string, args map[string]any) {
	req := map[string]any{"action": name, "origin": "key", "session_id": a.sid}
	if args != nil {
		req["args"] = args
	}
	a.hold()
	if a.sendHook != nil {
		a.sendHook("client.action", req)
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var r struct {
			ClientActions []rexapi.QueuedAction `json:"client_actions"`
		}
		err := c.Call(ctx, "client.action", req, &r)
		return func() { a.finishAction(name, r.ClientActions, err) }
	})
}

// finishAction performs what a server action queued, or shows its
// error. The held input goes on when that has taken effect.
func (a *app) finishAction(name string, queued []rexapi.QueuedAction, err error) {
	switch {
	case err != nil:
		a.status(name + ": " + err.Error())
	case len(queued) > 0:
		a.performQueued(queued)
		a.settle()
	}
	a.release()
}

// hold makes keyboard input wait, in typeAhead, until release.
func (a *app) hold() { a.waits++ }

// release ends one hold. When none is left, the held input goes on, in
// order, unless an action quit trex, such as a detach: then the rest
// must not reach the pane.
func (a *app) release() {
	if a.waits--; a.waits > 0 {
		return
	}
	held := a.typeAhead
	a.typeAhead = nil
	for i, ev := range held {
		switch {
		case a.quit != "":
			return
		case a.waits > 0: // the input made trex wait again
			a.typeAhead = held[i:]
			return
		}
		a.handleInput(ev)
	}
}

// settle holds the input until the view shows what trex's actions just
// did, such as a focus change, because a paste names the focused block.
// The view is read after an ordered request that changes nothing (trex
// owns its focused block already): the server answers it only after the
// ordered requests before it, such as session.focus_direction.
func (a *app) settle() {
	a.hold()
	sid, b := a.sid, a.focusedBlock()
	if a.sendHook != nil {
		a.sendHook("session.view", map[string]any{"session_id": sid})
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		if b != "" {
			_ = c.Call(ctx, "session.own_block", map[string]any{"session_id": sid, "block_ids": []string{b}, "mode": "take"}, nil)
		}
		v := &rexapi.View{}
		if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v); err != nil {
			v = nil
		}
		return func() { a.settled(v) }
	})
}

// settled applies the view that settle read, and lets the input go on.
func (a *app) settled(v *rexapi.View) {
	if v != nil && v.SessionID == a.sid && (a.view == nil || v.Revision >= a.view.Revision) {
		a.applyView(v)
	}
	a.release()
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

// keymapRequest asks for the keymap of the user's config file, with
// trex's actions, so that the server checks the bindings to them. trex has
// no bindings of its own: the keys come from the config file.
func keymapRequest() map[string]any {
	var decl []map[string]any
	for _, name := range slices.Sorted(maps.Keys(actions)) {
		decl = append(decl, map[string]any{"name": name, "kind": "client", "title": actions[name].title})
	}
	return map[string]any{"actions": decl}
}

// loadKeymap reads the keymap from the server. Until it comes, and when
// it fails, the keys keep the bindings they have: none at start, so every
// key goes to the pane.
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
				a.keymapNotice("keymap: " + err.Error())
				return
			}
			a.applyKeymap(&km)
		}
	})
}

// applyKeymap uses a keymap from the server. It ends a key sequence that
// the old keymap opened, and shows the keymap's first problem in place of
// the last one, or clears that.
func (a *app) applyKeymap(km *rexapi.Keymap) {
	a.bindings, a.keymapHash = km.Bindings, km.Config.Hash
	a.serverActions = map[string]bool{}
	for _, act := range km.Actions {
		a.serverActions[act.Name] = true
	}
	a.pending = nil
	a.dirty = true
	msg := ""
	if len(km.Diagnostics) > 0 {
		d := km.Diagnostics[0]
		msg = strings.TrimPrefix(d.Source+": "+d.Message, ": ")
		if n := len(km.Diagnostics) - 1; n > 0 {
			msg += fmt.Sprintf(" (+%d more)", n)
		}
	}
	a.keymapNotice(msg)
}

// keymapNotice shows msg in place of the keymap's last notice. An empty
// msg clears that notice, but not a notice that replaced it.
func (a *app) keymapNotice(msg string) {
	if msg != "" || a.msg == a.keymapMsg {
		a.status(msg)
	}
	a.keymapMsg = msg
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
