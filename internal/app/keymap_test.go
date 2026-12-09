package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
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
	altX := input.Key{Rune: 'x', Mods: input.ModAlt}
	for _, c := range []struct {
		name     string
		bindings []rexapi.Binding
		keys     []input.Key
		want     string
	}{
		{"unknown action skipped", []rexapi.Binding{bind("alt+x", "no.such"), bind("alt+x", "pane.zoom")},
			[]input.Key{altX}, "session.zoom_block"},
		{"sequence above single key", []rexapi.Binding{bind("alt+x y", "pane.zoom"), bind("alt+x", "pane.close")},
			[]input.Key{altX, {Rune: 'y'}}, "session.zoom_block"},
		{"single key above sequence", []rexapi.Binding{bind("alt+x", "pane.close"), bind("alt+x y", "pane.zoom")},
			[]input.Key{altX, {Rune: 'y'}}, "block.close client.key"},
		{"shift is another key", []rexapi.Binding{bind("alt+x shift+p", "pane.zoom")},
			[]input.Key{altX, {Rune: 'p'}, altX, {Rune: 'P'}}, "session.zoom_block"},
		{"mode waits", []rexapi.Binding{{Keys: []string{"alt+x"}, Action: "pane.zoom", Mode: "resize"}},
			[]input.Key{altX}, "client.key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.bindings = c.bindings
			for _, k := range c.keys {
				a.handleInput(input.Event{Kind: input.EventKey, Key: k})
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
	if got := methods(*log); got != "client.action client.keymap" || (*log)[0].payload["action"] != "trex_style" {
		t.Fatalf("sent %q, want the style and the keymap", got)
	}
	req := (*log)[1].payload
	if _, ok := req["defaults"]; ok {
		t.Fatalf("trex sent bindings of its own: %v", req["defaults"])
	}
	// And client.idle, which another trex asks for (see lastused.go).
	if n := len(req["actions"].([]map[string]any)); n != len(actions)+1 {
		t.Fatalf("declared %d actions, want %d", n, len(actions)+1)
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
	if n := count(*log, "client.action"); n != 2 {
		t.Fatalf("read the style %d times, want 2, as the keymap", n)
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
		Actions: []rexapi.Action{{Name: "zoomit"}},
	})
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'h', Mods: input.ModAlt}})
	press(a, "t")
	press(a, "x")
	press(a, "y")
	if got := methods(*log); got != "client.key client.key client.action" {
		t.Fatalf("sent %q", got)
	}
	if k := (*log)[0].payload; k["prefix"] != nil || k["key"].(*rexinput.KeyEvent).Key != "key_h" {
		t.Fatalf("alt+h: %v", k)
	}
	if k := (*log)[1].payload; !reflect.DeepEqual(k["prefix"], []string{"alt+q"}) || k["key"].(*rexinput.KeyEvent).Key != "key_t" {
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
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'h', Mods: input.ModAlt}})
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'q', Mods: input.ModAlt}})
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'p'}})
	if got := methods(*log); got != "client.key client.key client.key" {
		t.Fatalf("sent %q, want three keys to the pane", got)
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
