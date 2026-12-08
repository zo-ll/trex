package app

import (
	"slices"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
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
	if len(*log) != 0 || a.msg != "press alt+x to run it" {
		t.Errorf("a Lua function: sent %q, notice %q", methods(*log), a.msg)
	}
}
