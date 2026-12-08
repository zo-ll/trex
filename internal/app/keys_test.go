package app

import (
	"slices"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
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
	open := func() *widget.Picker {
		actions["client.keys"].run(a, nil)
		return a.modal.w.(*widget.Picker)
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
	if got := methods(*log); got != "client.key" || (*log)[0].payload["key"].(*rexinput.KeyEvent).Key != "key_x" {
		t.Errorf("a Lua function: sent %v", *log)
	}

	// A new keymap closes the list: its bindings are old.
	*log = nil
	open()
	a.applyKeymap(&rexapi.Keymap{Bindings: []rexapi.Binding{bind("alt+x", "pane.zoom"), bind("alt+[KeyX]", "pane.close"), bind("alt+[BracketLeft]", "pane.close")}})
	if a.modal != nil || len(*log) != 0 {
		t.Error("the list stays open with a new keymap")
	}
	if got := open().Items; !slices.Equal(got, []string{"alt+x  Zoom Pane"}) {
		t.Errorf("another spelling of a key: %q", got)
	}
}
