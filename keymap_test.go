package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

func bind(keys, action string) rexapi.Binding {
	return rexapi.Binding{Keys: strings.Fields(keys), Action: action}
}

func methods(log []sent) string {
	var m []string
	for _, s := range log {
		m = append(m, s.method)
	}
	return strings.Join(m, " ")
}

// The keymap orders the bindings of a key; the first one that trex can
// perform decides, whether it runs or opens a sequence. Shift makes
// another key, and bindings in a mode wait for the mode.
func TestBindKeyFollowsTheKeymapOrder(t *testing.T) {
	altX := tide.Key{Rune: 'x', Mods: tide.ModAlt}
	for _, c := range []struct {
		name     string
		bindings []rexapi.Binding
		keys     []tide.Key
		want     string
	}{
		{"unknown action skipped", []rexapi.Binding{bind("alt+x", "no.such"), bind("alt+x", "pane.zoom")},
			[]tide.Key{altX}, "session.zoom_block"},
		{"sequence above single key", []rexapi.Binding{bind("alt+x y", "pane.zoom"), bind("alt+x", "pane.close")},
			[]tide.Key{altX, {Rune: 'y'}}, "session.zoom_block"},
		{"single key above sequence", []rexapi.Binding{bind("alt+x", "pane.close"), bind("alt+x y", "pane.zoom")},
			[]tide.Key{altX, {Rune: 'y'}}, "block.close client.key"},
		{"shift is another key", []rexapi.Binding{bind("alt+x shift+p", "pane.zoom")},
			[]tide.Key{altX, {Rune: 'p'}, altX, {Rune: 'P'}}, "session.zoom_block"},
		{"mode waits", []rexapi.Binding{{Keys: []string{"alt+x"}, Action: "pane.zoom", Mode: "resize"}},
			[]tide.Key{altX}, "client.key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.bindings = c.bindings
			for _, k := range c.keys {
				a.handleInput(tide.Event{Kind: tide.EventKey, Key: k})
			}
			if got := methods(*log); got != c.want {
				t.Fatalf("sent %q, want %q", got, c.want)
			}
		})
	}
}

// trex asks for the keymap with its actions and no bindings of its own,
// and again when the server loads another config file or comes back after
// a reconnect.
func TestKeymapRequestedAndRefreshed(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.loadKeymap()
	req := (*log)[0].payload
	if _, ok := req["defaults"]; ok {
		t.Fatalf("trex sent bindings of its own: %v", req["defaults"])
	}
	if n := len(req["actions"].([]map[string]any)); n != len(actions) {
		t.Fatalf("declared %d actions, want %d", n, len(actions))
	}
	*log = nil
	a.keymapHash = "h1"
	keymapChanged := func(hash string) {
		a.handleEvent(rexapi.Event{Type: "keymap_changed", Payload: []byte(`{"generation":2,"hash":"` + hash + `"}`)})
	}
	keymapChanged("h1")
	if n := count(*log, "client.keymap"); n != 0 {
		t.Fatalf("same config file: read the keymap %d times", n)
	}
	keymapChanged("h2")
	a.reconnecting = true
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, view: a.view})
	if n := count(*log, "client.keymap"); n != 2 {
		t.Fatalf("read the keymap %d times, want 2: for a new config file and after a reconnect", n)
	}
}

// The keymap from the server replaces the bindings, and its first problem
// shows on the status line.
func TestKeymapFromServerRuns(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.applyKeymap(&rexapi.Keymap{
		Bindings: []rexapi.Binding{bind("alt+q p 3", "pane.zoom")},
		Diagnostics: []rexapi.Diagnostic{{Source: "init.lua:3", Message: `unknown key "hoem"`},
			{Message: "another problem"}},
	})
	if got := statusLine(a, 80); !strings.Contains(got, `init.lua:3: unknown key "hoem" (+1 more)`) {
		t.Fatalf("status %q does not show the problem", got)
	}
	press(a, "p 3")
	if got := methods(*log); got != "session.zoom_block" {
		t.Fatalf("sent %q, want the binding from the server", got)
	}
}

// A key bound to a Lua function goes to the server, with the earlier keys
// of its sequence, even above a binding of trex. An action of the config
// file runs on the server, and trex performs what it queues.
func TestKeymapRunsServerActionsAndForwards(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.applyKeymap(&rexapi.Keymap{
		Bindings: []rexapi.Binding{bind("alt+h", forward), bind("alt+h", "pane.focus"),
			bind("alt+q t", forward), bind("alt+q x", "zoomit"), bind("alt+q y", "unknown")},
		Actions: []struct {
			Name string `json:"name"`
		}{{"zoomit"}},
	})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'h', Mods: tide.ModAlt}})
	press(a, "t")
	press(a, "x")
	press(a, "y")
	if got := methods(*log); got != "client.key client.key client.action" {
		t.Fatalf("sent %q", got)
	}
	if k := (*log)[0].payload; k["prefix"] != nil || k["key"].(*keyEvent).Key != "key_h" {
		t.Fatalf("alt+h: %v", k)
	}
	if k := (*log)[1].payload; !reflect.DeepEqual(k["prefix"], []string{"alt+q"}) || k["key"].(*keyEvent).Key != "key_t" {
		t.Fatalf("alt+q t: %v", k)
	}
	if act := (*log)[2].payload; act["action"] != "zoomit" || act["origin"] != "key" {
		t.Fatalf("alt+q x: %v", act)
	}
	*log = nil
	a.performQueued([]rexapi.QueuedAction{{Action: "pane.zoom"}, {Action: "no.such"}})
	if got := methods(*log); got != "session.zoom_block" {
		t.Fatalf("queued actions sent %q", got)
	}
}

// With no config file, trex binds no keys: each one goes to the pane.
func TestNoConfigSendsEveryKeyToThePane(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.bindings = nil
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'h', Mods: tide.ModAlt}})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'q', Mods: tide.ModAlt}})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'p'}})
	if got := methods(*log); got != "client.key client.key client.key" {
		t.Fatalf("sent %q, want three keys to the pane", got)
	}
}

// serverActionApp binds alt+x to the config action "act".
func serverActionApp(t *testing.T) (*app, *[]sent) {
	a, log := testApp(t, twoPanes(), "left")
	a.applyView(a.view) // its first reads and sizes are not part of the test
	*log = nil
	a.applyKeymap(&rexapi.Keymap{
		Bindings: []rexapi.Binding{bind("alt+x", "act")},
		Actions: []struct {
			Name string `json:"name"`
		}{{"act"}},
	})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'x', Mods: tide.ModAlt}})
	return a, log
}

// Keys and pastes typed after a config action wait until it ends and
// until the view shows what it queued, such as a focus change: then a
// paste, which names its block, goes to the newly focused pane.
func TestKeysWaitBehindAServerAction(t *testing.T) {
	a, log := serverActionApp(t)
	typeKeys(a, "ab")
	a.handleInput(tide.Event{Kind: tide.EventPaste, Paste: "pasted"})
	a.finishAction("act", []rexapi.QueuedAction{{Action: "pane.focus", Args: map[string]any{"direction": "right"}}}, nil)
	if got := methods(*log); got != "client.action session.focus_direction session.view" {
		t.Fatalf("sent %q before the view came, want no keys yet", got)
	}
	v := *a.view
	v.Windows = slices.Clone(v.Windows)
	v.Windows[0].FocusedBlockID = "right"
	a.settled(&v)
	if got := methods(*log); got != "client.action session.focus_direction session.view client.key client.key block.event" {
		t.Fatalf("sent %q", got)
	}
	if paste := (*log)[len(*log)-1].payload; paste["block_id"] != "right" {
		t.Fatalf("the paste went to %v, want the newly focused pane", paste["block_id"])
	}
}

// A new keymap ends a sequence that the old one opened, so the next key
// is not lost, and its notice shows. A good keymap clears the notice of
// a bad one, but not another notice.
func TestReloadEndsSequenceAndReplacesNotice(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	bad := &rexapi.Keymap{Diagnostics: []rexapi.Diagnostic{{Source: "init.lua:1", Message: `unknown key "hoem"`}}}
	press(a, "")
	a.dirty = false
	a.applyKeymap(bad)
	if len(a.pending) > 0 || !a.dirty {
		t.Fatalf("pending %v, redraw %v: the old sequence stays", a.pending, a.dirty)
	}
	if got := statusLine(a, 80); !strings.Contains(got, `init.lua:1: unknown key "hoem"`) {
		t.Fatalf("status %q does not show the problem", got)
	}
	typeKeys(a, "a")
	if got := methods(*log); got != "client.key" {
		t.Fatalf("sent %q, want the key in the pane", got)
	}
	a.applyKeymap(bad)
	a.applyKeymap(&rexapi.Keymap{})
	if a.msg != "" {
		t.Fatalf("notice %q stays after a good keymap", a.msg)
	}
	a.applyKeymap(bad)
	a.status("a program's copy was lost")
	a.applyKeymap(&rexapi.Keymap{})
	if a.msg != "a program's copy was lost" {
		t.Fatalf("a good keymap cleared another notice: %q", a.msg)
	}
}

// When an action that trex performs after a config action quits, such as
// a detach, the keys typed after it never reach the pane.
func TestHeldKeysDroppedAfterDetach(t *testing.T) {
	a, log := serverActionApp(t)
	typeKeys(a, "AFTER")
	a.finishAction("act", []rexapi.QueuedAction{{Action: "client.detach"}}, nil)
	a.settled(nil)
	if a.quit != "detached" {
		t.Fatalf("quit %q", a.quit)
	}
	if got := methods(*log); got != "client.action session.view" {
		t.Fatalf("sent %q after the detach, want no keys", got)
	}
}

// Keys typed while a config action opens the session picker go into the
// picker, not to the pane.
func TestHeldKeysGoIntoThePicker(t *testing.T) {
	a, log := serverActionApp(t)
	typeKeys(a, "oth")
	a.finishAction("act", []rexapi.QueuedAction{{Action: "session.pick"}}, nil)
	a.settled(nil)
	if a.modal != nil || strings.Contains(methods(*log), "client.key") {
		t.Fatalf("keys went on before the picker opened: %q", methods(*log))
	}
	a.showSessions([]sessionInfo{{ID: a.sid, Label: "work"}, {ID: "session:other", Label: "other"}}, nil)
	p, ok := a.modal.w.(*tide.Picker)
	if !ok {
		t.Fatal("no picker")
	}
	if got := p.Choice(); got != "2  other" {
		t.Fatalf("picker choice %q, want the session that the held keys searched for", got)
	}
	if strings.Contains(methods(*log), "client.key") {
		t.Fatalf("held keys reached the pane: %q", methods(*log))
	}
}
