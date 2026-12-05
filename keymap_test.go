package main

import (
	"reflect"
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

// trex asks for the keymap with its actions and its defaults layer, and
// again when the server loads another config file or comes back after a
// reconnect.
func TestKeymapRequestedAndRefreshed(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.loadKeymap()
	req := (*log)[0].payload
	layer := req["defaults"].([]any)[0].(map[string]any)
	if layer["name"] != "trex" || !reflect.DeepEqual(layer["bindings"], defaultBindings()) {
		t.Fatalf("defaults layer %v", layer)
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

// The keymap from the server replaces the defaults, and its first problem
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
