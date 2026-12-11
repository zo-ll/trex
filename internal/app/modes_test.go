package app

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// modeApp has the keymap of a resize mode and of a mode that is not exclusive.
func modeApp(t *testing.T, once bool) (*app, *[]sent) {
	a, log := testApp(t, twoPanes(), "left")
	in := func(mode, keys, action string, args map[string]any) rexapi.Binding {
		return rexapi.Binding{Mode: mode, Keys: strings.Fields(keys), Action: action, Args: args}
	}
	dir := func(d string) map[string]any { return map[string]any{"direction": d} }
	a.applyKeymap(&rexapi.Keymap{
		Bindings: []rexapi.Binding{
			in("", "alt+r", "client.mode.enter", map[string]any{"name": "resize", "once": once}),
			in("", "alt+w", "client.mode.enter", map[string]any{"name": "more"}),
			in("", "alt+z", "pane.zoom", nil),
			in("", "alt+x", "pane.zoom", nil),
			in("resize", "l", "pane.resize", dir("right")),
			in("resize", "g g", "pane.resize", dir("left")),
			in("resize", "w", "client.mode.enter", map[string]any{"name": "more"}),
			in("more", "n", "window.new", nil),
		},
		Modes: []rexapi.Mode{{Name: "more", Blocked: [][]string{{"alt+x"}}}, {Name: "resize", Exclusive: true}},
	})
	*log = nil
	return a, log
}

func typed(a *app, log *[]sent, keys ...input.Key) string {
	*log = nil
	for _, k := range keys {
		a.handleInput(input.Event{Kind: input.EventKey, Key: k})
	}
	return methods(*log)
}

func r(c rune) input.Key   { return input.Key{Rune: c} }
func alt(c rune) input.Key { return input.Key{Rune: c, Mods: input.ModAlt} }

var esc = input.Key{Name: input.KeyEscape}

func TestExclusiveMode(t *testing.T) {
	a, log := modeApp(t, false)
	if got := typed(a, log, r('l')); got != "client.key" {
		t.Fatalf("l outside the mode: %q", got)
	}
	typed(a, log, alt('r'))
	a.view.Label = "work"
	if got := statusLine(a, 60); !strings.HasPrefix(got, " resize  1 ") || strings.Contains(got, "work") {
		t.Errorf("status %q does not show the mode in place of the session", got)
	}
	if got := typed(a, log, r('l'), r('l')); strings.Count(got, "session.resize_pane") != 2 {
		t.Errorf("l twice: %q", got)
	}
	if got := typed(a, log, r('g'), r('g')); got != "session.resize_pane" {
		t.Errorf("a sequence in the mode: %q", got)
	}
	if got := typed(a, log, r('x'), alt('z'), r('g'), r('x')); got != "" {
		t.Errorf("other keys: %q", got)
	}
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "text"})
	if len(*log) != 0 {
		t.Errorf("a paste in the mode: %q", methods(*log))
	}
	if got := typed(a, log, esc, r('l')); got != "client.key" || a.modeName() != "" {
		t.Errorf("after Escape: %q in mode %q", got, a.modeName())
	}
	if got := statusLine(a, 60); !strings.HasPrefix(got, " work  1 ") {
		t.Errorf("status %q does not show the session after the mode", got)
	}
}

func TestOtherModes(t *testing.T) {
	a, log := modeApp(t, false)
	typed(a, log, alt('w'))
	if got := typed(a, log, r('x'), alt('z'), alt('x')); got != "client.key session.zoom_block" {
		t.Errorf("keys outside a mode that is not exclusive: %q", got)
	}
	typed(a, log, esc, alt('r'), r('w')) // more, entered from resize
	if got := typed(a, log, r('n'), r('l'), r('x')); got != "session.new_window session.resize_pane" {
		t.Errorf("a mode in a mode: %q", got)
	}
	typed(a, log, esc)
	if a.modeName() != "resize" {
		t.Errorf("Escape went to mode %q", a.modeName())
	}
	actions["client.mode.exit_all"].run(a, nil)
	if a.modeName() != "" {
		t.Error("still in a mode")
	}

	a, log = modeApp(t, true)
	if got := typed(a, log, alt('r'), r('x'), r('l'), r('l')); got != "session.resize_pane client.key" {
		t.Errorf("once: %q", got)
	}
	a.enterMode(map[string]any{"name": "unknown"})
	if a.modeName() != "" || a.msg == "" {
		t.Errorf("an unknown mode: %q, notice %q", a.modeName(), a.msg)
	}
}

// A reload ends the active modes that the new keymap does not have.
func TestReloadEndsMode(t *testing.T) {
	a, log := modeApp(t, false)
	typed(a, log, alt('r'))
	a.applyKeymap(&rexapi.Keymap{Modes: []rexapi.Mode{{Name: "resize", Exclusive: true}}})
	if a.modeName() != "resize" {
		t.Error("the mode ended, but it is still there")
	}
	a.applyKeymap(&rexapi.Keymap{})
	if a.modeName() != "" {
		t.Error("the mode is gone, but still active")
	}
	if got := typed(a, log, r('l')); got != "client.key" {
		t.Errorf("after the reload: %q", got)
	}
}

// client.mode.exit in a mode for one key leaves only that mode. An action that
// enters a mode there still does.
func TestExitInOnceMode(t *testing.T) {
	a, log := modeApp(t, false)
	a.bindings = append(a.bindings,
		rexapi.Binding{Mode: "more", Keys: []string{"q"}, Action: "client.mode.exit"},
		rexapi.Binding{Mode: "more", Keys: []string{"r"}, Action: "client.mode.enter", Args: map[string]any{"name": "resize"}})
	typed(a, log, alt('r'))
	a.enterMode(map[string]any{"name": "more", "once": true})
	if got := typed(a, log, r('q'), r('x')); got != "" || a.modeName() != "resize" {
		t.Errorf("after the exit: mode %q, sent %q", a.modeName(), got)
	}
	a.exitAllModes()
	a.enterMode(map[string]any{"name": "more", "once": true})
	typed(a, log, r('r'))
	if a.modeName() != "resize" || len(a.modes) != 1 {
		t.Errorf("after the enter: modes %v", a.modes)
	}
}

func TestBlockedSequence(t *testing.T) {
	a, log := modeApp(t, false)
	info := a.modeInfo["more"]
	info.Blocked = [][]string{{"d", "d"}}
	a.modeInfo["more"] = info
	typed(a, log, alt('w'))
	if got := typed(a, log, r('d'), r('d')); got != "" || len(a.pending) != 0 {
		t.Errorf("the blocked keys sent %q", got)
	}
	if got := typed(a, log, r('x')); got != "client.key" {
		t.Errorf("another key sent %q", got)
	}
}
