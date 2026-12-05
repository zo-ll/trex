package main

import (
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
