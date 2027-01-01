package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
)

// bindKey gives a key to the key bindings, with the keys of the sequence
// that is open before it. It reports whether the bindings took the key:
// it ran a binding, opened or continued a sequence, or ended a sequence
// that it does not continue. Among the bindings that start with the keys,
// the first that trex can perform decides, as client.keymap orders them.
func (a *app) bindKey(k input.Key) bool {
	keys := append(a.pending, k)
	a.pending = nil
	if len(keys) > 1 {
		a.dirty = true
	}
	t := typedKeys(keys)
	if a.bindInModes(t) {
		return true
	}
	if b := a.findBinding("", t); b != nil {
		a.runBinding(b, keys)
		return true
	}
	return len(keys) > 1 // a key that no sequence continues ends it, and goes nowhere
}

// keySeq is a sequence of typed keys, with the spellings of each key. One
// lookup of the keys reads the spellings once, for all bindings that it
// tries.
type keySeq struct {
	keys      []input.Key
	spellings [][]string
}

func typedKeys(keys []input.Key) keySeq {
	t := keySeq{keys: keys, spellings: make([][]string, len(keys))}
	for i, k := range keys {
		t.spellings[i] = rexinput.Spellings(k)
	}
	return t
}

// findBinding returns the binding of a mode, or outside every mode for "", that
// decides about the typed keys: they are its keys, or the first of them.
func (a *app) findBinding(mode string, t keySeq) *rexapi.Binding {
	for i := range a.bindings {
		b := &a.bindings[i]
		if b.Mode == mode && t.prefixOf(b.Keys) && a.canPerform(b.Action) {
			return b
		}
	}
	return nil
}

// runBinding performs a binding, or waits for the rest of its keys.
func (a *app) runBinding(b *rexapi.Binding, keys []input.Key) {
	if len(b.Keys) > len(keys) {
		a.pending = keys
		a.dirty = true
		return
	}
	a.perform(*b, keys)
}

// prefixOf reports whether the bound keys start with the typed keys.
func (t keySeq) prefixOf(bound []string) bool {
	if len(bound) < len(t.keys) {
		return false
	}
	for i, spellings := range t.spellings {
		if !slices.Contains(spellings, bound[i]) {
			return false
		}
	}
	return true
}

// forward names a key that a Lua function in the config file or a
// client script takes: the server runs it when trex sends it the key.
const forward = "client.key.forward"

func (a *app) canPerform(name string) bool {
	_, own := actions[name]
	_, server := a.serverActions[name]
	return own || name == forward || server
}

// perform runs the binding of the typed keys: trex's own action, a key for
// a Lua function, or an action of the config file or a block.
func (a *app) perform(b rexapi.Binding, keys []input.Key) {
	switch act, ok := actions[b.Action]; {
	case ok:
		act.run(a, b.Args)
	case b.Action == forward:
		a.mayChangeAll()
		a.sendKey(keys[len(keys)-1], b.Keys[:len(b.Keys)-1])
	default:
		a.serverAction(b.Action, b.Args, "key")
	}
}

// mayChangeAll notes that the user runs something on the server that can do
// anything, such as change the window and the focus.
func (a *app) mayChangeAll() {
	a.actedAt, a.changedAt = time.Now(), time.Now()
	a.focuses++
	a.nextWindow = ""
}

// serverAction runs an action of the config file or a block on the
// focused block. origin tells the action what ran it: key or palette. A
// config file action may ask trex to perform its own actions afterwards.
func (a *app) serverAction(name string, args map[string]any, origin string) {
	a.mayChangeAll()
	req := map[string]any{"action": name, "origin": origin, "session_id": a.sid}
	if args != nil {
		req["args"] = args
	}
	if a.sendHook != nil {
		a.sendHook("client.action", req)
		return
	}
	run := a.startRun(name)
	// It can ask the user questions, each for up to an hour.
	a.laterWithin(0, func(ctx context.Context, c *rexapi.Control) func() {
		var r struct {
			ClientActions []rexapi.QueuedAction `json:"client_actions"`
		}
		err := c.Call(ctx, "client.action", req, &r)
		return func() {
			moved := a.endRun(run)
			if err != nil {
				a.status(name + ": " + err.Error())
				return
			}
			a.performQueued(r.ClientActions, run.sid, moved)
		}
	})
}

// performQueued performs the actions that a config file action queued
// for trex, when it ran in session sid. It skips names that trex does not know.
// Meanwhile trex can have gone to another session, or another pane can have the
// focus (moved, see endRun). What is about the session, or the focused pane, does
// not run then.
func (a *app) performQueued(queued []rexapi.QueuedAction, sid string, moved bool) {
	for _, q := range queued {
		act, ok := actions[q.Action]
		switch {
		case !ok:
		case sid != a.sid && !anySession[q.Action]:
			a.status(q.Action + " not run: trex shows another session now")
		case moved && !anySession[q.Action] && !anyPane[q.Action]:
			a.status(q.Action + " not run: another pane has the focus now")
		default:
			act.run(a, q.Args)
		}
	}
}

// actionRun is a server action that the user ran here.
type actionRun struct {
	name, sid string
	at        time.Time
	asksBy    time.Time // until then, the user expects a question
	// block is the focused pane at the start, or "" while trex waits for the view
	// or when it cannot know the pane.
	block   string
	unsure  bool // trex cannot know it
	focuses int  // a.focuses at the start
}

func (a *app) startRun(name string) *actionRun {
	now := time.Now()
	run := &actionRun{name: name, sid: a.sid, at: now, asksBy: now.Add(userWaits), focuses: a.focuses}
	if a.view != nil && a.viewIsCurrent() {
		run.block = a.focusedBlock()
	}
	a.runs = append(a.runs, run)
	return run
}

// noteStarts notes the focused pane for the runs that began while a request to
// move the focus was on its way. Only the view right after that request shows it:
// a later one can have the effect of the action itself, or of a later request.
func (a *app) noteStarts() {
	if a.view == nil || !a.viewIsCurrent() {
		return
	}
	for _, run := range a.runs {
		if run.block != "" || run.unsure || run.sid != a.sid {
			continue
		}
		if a.view.Revision == a.changed && a.focuses == run.focuses {
			run.block = a.focusedBlock()
		} else {
			run.unsure = true
		}
	}
}

// endRun ends a run. moved tells that the focus is on another pane than at its
// start, or can be. Another client or the user can have moved it while the action worked or
// waited for an answer, and a question can have named the pane from before. An
// action that ends at once can only have moved the focus itself, on purpose.
func (a *app) endRun(run *actionRun) (moved bool) {
	a.runs = slices.DeleteFunc(a.runs, func(r *actionRun) bool { return r == run })
	return time.Since(run.at) > quickRun && a.focusedBlock() != run.block
}

// quickRun is longer than an action takes that does not wait for anything, and
// shorter than the time in which somebody answers a question.
const quickRun = 300 * time.Millisecond

// expectsQuestion reports whether the user ran the action here just now, or
// answered its last question, and typed nothing for a program since.
func (a *app) expectsQuestion(name string) bool {
	return slices.ContainsFunc(a.runs, func(r *actionRun) bool {
		return r.name == name && time.Now().Before(r.asksBy) && !a.typedAt.After(r.asksBy.Add(-userWaits))
	})
}

// runsHere reports whether the user ran the action here, and it still works.
func (a *app) runsHere(name string) bool {
	return slices.ContainsFunc(a.runs, func(r *actionRun) bool { return r.name == name })
}

// anyPane holds the actions that depend on the session, but not on the focused
// pane or window.
var anyPane = map[string]bool{
	"window.new": true, "window.focus": true,
	"session.rename": true, "session.destroy": true, "session.save": true,
}

// anySession holds the actions that do not depend on the session that trex shows.
var anySession = map[string]bool{
	"session.pick": true, "session.new": true, "session.restore": true, "session.delete_saved": true,
	"session.undo_close": true, "pane.focus_waiting": true,
	"client.palette": true, "client.keys": true, "client.detach": true, openURLAction: true, questionAction: true,
	"client.mode.enter": true, "client.mode.exit": true, "client.mode.exit_all": true,
}

// pendingText shows the keys of the open sequence, such as "alt+q p".
func (a *app) pendingText() string {
	var s []string
	for _, k := range a.pending {
		s = append(s, rexinput.Spellings(k)[0])
	}
	return strings.Join(s, " ")
}

// keymapRequest asks for the keymap of the user's config file, with
// trex's actions, so that the server checks the bindings to them. trex has
// no bindings of its own: the keys come from the config file.
func keymapRequest() map[string]any {
	var decl []map[string]any
	for _, name := range slices.Sorted(maps.Keys(actions)) {
		d := map[string]any{"name": name, "kind": "client", "title": actions[name].title}
		if name == openURLAction { // as in other Rex clients
			d["args"] = map[string]any{
				"type":       "object",
				"properties": map[string]any{"url": map[string]any{"type": "string"}},
				"required":   []string{"url"},
			}
		}
		decl = append(decl, d)
	}
	return map[string]any{"actions": decl}
}

// loadKeymap reads the keymap from the server. Until it comes, and when
// it fails, the keys keep the bindings they have: none at start, so every
// key goes to the pane.
func (a *app) loadKeymap() { a.readKeymap(false) }

// readKeymap is loadKeymap. With onlyNew, it changes nothing if the keymap is
// that of the same config file, so that an open key sequence goes on.
func (a *app) readKeymap(onlyNew bool) {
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
			if !onlyNew || km.Config.Hash != a.keymapHash {
				a.applyKeymap(&km)
			}
		}
	})
}

// applyKeymap uses a keymap from the server. It ends a key sequence that
// the old keymap opened, and shows the keymap's first problem in place of
// the last one, or clears that.
func (a *app) applyKeymap(km *rexapi.Keymap) {
	a.bindings, a.keymapHash = km.Bindings, km.Config.Hash
	a.keymaps++
	a.setModes(km.Modes)
	a.serverActions = map[string]string{}
	for _, act := range km.Actions {
		a.serverActions[act.Name] = act.Title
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
