package app

import (
	"slices"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

// client.keys lists the bindings that work, and Enter runs the selected one.
func TestShowKeys(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	with := func(b rexapi.Binding, mode string, args map[string]any) rexapi.Binding {
		b.Mode, b.Args = mode, args
		return b
	}
	lua := bind("alt+x", forward)
	lua.Source = "init.lua:7"
	km := &rexapi.Keymap{
		Bindings: []rexapi.Binding{
			with(bind("h", "pane.resize"), "resize", map[string]any{"direction": "left"}),
			bind("alt+q p z", "pane.zoom"),
			bind("alt+q p z", "pane.close"), // below another binding
			bind("alt+q", "pane.close"),     // a sequence above it starts with the key
			bind("alt+b", "other.client"),   // trex does not have it
			bind("alt+b", "greet"),          // so this one runs
			with(bind("alt+h", "pane.focus"), "", map[string]any{"direction": "left"}),
			with(bind("alt+q p n", "pane.split"), "", map[string]any{"layout": "vertical", "size": 30.0}),
			lua,
		},
		Modes:   []rexapi.Mode{{Name: "resize"}},
		Actions: []rexapi.Action{{Name: "greet", Title: "Say Hello"}},
	}
	a.applyKeymap(km)
	open := func() *keyList {
		actions["client.keys"].run(a, nil)
		return a.modal.w.(*keyList)
	}
	want := []string{
		"alt+b      Say Hello",
		"alt+h      Focus Pane (left)",
		"alt+q p n  Split Pane (layout vertical, size 30)",
		"alt+q p z  Zoom Pane",
		"alt+x      Lua function at init.lua:7",
		"resize/h   Resize Pane (left)",
	}
	if got := open().Items; !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	enter := input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}}
	typeKeys(a, "zoom")
	a.handleInput(enter)
	if got := methods(*log); got != "session.zoom_block" || a.modal != nil {
		t.Errorf("Enter sent %q", got)
	}
	*log = nil
	open()
	typeKeys(a, "lua")
	a.handleInput(enter)
	if len(*log) != 0 || a.msg != "press alt+x to run it" {
		t.Errorf("a Lua function: sent %q, notice %q", methods(*log), a.msg)
	}

	// Enter in the list of an old keymap runs nothing and reaches no pane. The
	// user picks again from the new one, also if nothing matched the filter.
	open()
	typeKeys(a, "no such key")
	a.applyKeymap(&rexapi.Keymap{Bindings: []rexapi.Binding{
		bind("alt+x", "pane.zoom"), bind("alt+[KeyX]", "pane.close"), // the same key
		bind("alt+y [BracketLeft]", "pane.zoom"), bind("alt+y", "pane.close"), // trex waits after alt+y
		bind("alt+[BracketLeft]", "pane.close"),
	}})
	a.handleInput(enter)
	if a.modal == nil || len(*log) != 0 {
		t.Fatalf("Enter in an old list sent %q", methods(*log))
	}
	if got := a.modal.w.(*keyList).Items; !slices.Equal(got, []string{"alt+x  Zoom Pane"}) {
		t.Errorf("the new list: %q", got)
	}
	a.handleInput(enter)
	if got := methods(*log); got != "session.zoom_block" {
		t.Errorf("Enter in the new list sent %q", got)
	}
}

// A move that waits for a change of the focus does not run after a key that can
// do anything on the server: trex does not know its pane any more.
func TestServerKeyDropsWaitingMove(t *testing.T) {
	for _, action := range []string{forward, "named"} {
		a, log := testApp(t, twoPanes(), "left")
		a.runSteps() // the view is current
		run := func(b rexapi.Binding) { a.perform(b, []input.Key{{Rune: 'z', Mods: input.ModAlt}}) }
		window := map[string]any{"number": 1.0}
		run(bind("alt+z", action))
		a.focusPane(map[string]any{"direction": "right"})
		a.changed = a.view.Revision + 1 // the answer came, and the view did not
		a.movePane(map[string]any{"direction": "right"})
		a.focusWindow(window) // the server key may have left this window
		a.changed = a.view.Revision
		a.runSteps()
		if n := count(*log, "session.swap_blocks"); n != 0 || len(a.steps) != 0 {
			t.Errorf("%s: %d moves, %d waiting", action, n, len(a.steps))
		}
		*log = nil
		a.focusPane(map[string]any{"direction": "right"})
		a.changed = a.view.Revision + 1
		a.movePane(map[string]any{"direction": "right"})
		a.focusWindow(window) // the active one
		a.changed = a.view.Revision
		a.runSteps()
		if n := count(*log, "session.swap_blocks"); n != 1 {
			t.Errorf("without a server key: %d moves, want 1", n)
		}
	}
}
