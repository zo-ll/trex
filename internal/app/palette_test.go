package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
)

// client.palette lists every action by title, with its keys, and Enter runs
// the selected one.
func TestPalette(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	with := func(b rexapi.Binding, mode string, args map[string]any) rexapi.Binding {
		b.Mode, b.Args = mode, args
		return b
	}
	lua := bind("alt+x", forward)
	lua.Source = "init.lua:7"
	a.applyKeymap(&rexapi.Keymap{
		Bindings: []rexapi.Binding{
			bind("alt+q p k", "pane.close"),
			bind("alt+q p q", "pane.close"),
			bind("alt+q c l", "client.palette"),
			with(bind("alt+h", "pane.focus"), "", map[string]any{"direction": "left"}),
			with(bind("h", "pane.resize"), "resize", map[string]any{"direction": "left"}),
			with(bind("alt+q p n", "pane.split"), "", map[string]any{"layout": "vertical"}),
			bind("alt+g", "greet"),
			lua,
		},
		Modes: []rexapi.Mode{{Name: "resize"}},
		Actions: []rexapi.Action{
			{Name: "greet", Title: "Say Hello"},
			{Name: "trex_style", Title: "trex Style"},
			{Name: "com.superlogical.terminal.reset", Title: "Reset Terminal"},
			{Name: "com.superlogical.terminal.write"}, // a method: no title
		},
	})
	actions["client.palette"].run(a, nil)
	items := a.modal.w.(*keyList).Items
	titles := make([]string, len(items))
	for i, item := range items {
		titles[i] = strings.ToLower(strings.TrimSpace(item))
	}
	if !slices.IsSorted(titles) {
		t.Errorf("not sorted by title: %q", items)
	}
	line := func(title string) string {
		for _, item := range items {
			if strings.HasPrefix(item, title+"  ") || item == title {
				return strings.Join(strings.Fields(strings.TrimPrefix(item, title)), " ")
			}
		}
		return "missing"
	}
	for title, keys := range map[string]string{
		"Close Pane":                 "alt+q p k, alt+q p q",
		"Split Pane":                 "",          // without arguments, and no key
		"Split Pane (vertical)":      "alt+q p n", // a binding with arguments
		"Focus Pane (left)":          "alt+h",
		"Resize Pane (left)":         "resize/h",
		"New Floating Pane":          "", // no key
		"Say Hello":                  "alt+g",
		"Reset Terminal":             "",
		"Lua function at init.lua:7": "alt+x",
		"Show Keys…":                 "",
	} {
		if got := line(title); got != keys {
			t.Errorf("%s: keys %q, want %q", title, got, keys)
		}
	}
	for _, title := range []string{"Focus Pane", "Resize Pane", "Enter Mode", "Command Palette…", "trex Style", "Time Since Last Use"} {
		if got := line(title); got != "missing" {
			t.Errorf("%s is in the palette: %q", title, got)
		}
	}
	if slices.ContainsFunc(items, func(s string) bool { return s == "" || strings.Contains(s, "com.superlogical") }) {
		t.Errorf("a method in the palette: %q", items)
	}

	enter := input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}}
	pick := func(filter string) {
		*log = nil
		actions["client.palette"].run(a, nil)
		typeKeys(a, filter)
		a.handleInput(enter)
	}
	pick("zoom pane")
	if got := methods(*log); got != "session.zoom_block" || a.modal != nil {
		t.Errorf("Zoom Pane sent %q", got)
	}
	pick("split pane (vertical)")
	if len(*log) != 1 || (*log)[0].method != "session.new_split" || (*log)[0].payload["direction"] != "vertical" {
		t.Errorf("Split Pane (vertical) sent %v", *log)
	}
	pick("say hello")
	if len(*log) != 1 || (*log)[0].method != "client.action" || (*log)[0].payload["action"] != "greet" || (*log)[0].payload["origin"] != "palette" {
		t.Errorf("Say Hello sent %v", *log)
	}
	pick("lua function")
	if len(*log) != 0 || a.msg != "press alt+x to run it" {
		t.Errorf("a Lua function: sent %q, notice %q", methods(*log), a.msg)
	}

	// Enter in the list of an old keymap runs nothing: the user picks again.
	*log = nil
	actions["client.palette"].run(a, nil)
	typeKeys(a, "zoom pane")
	a.applyKeymap(&rexapi.Keymap{})
	a.handleInput(enter)
	if a.modal == nil || len(*log) != 0 {
		t.Errorf("Enter in an old list sent %q", methods(*log))
	}
}

// In a narrow terminal the keys come right after the title, so the picker
// does not cut them for padding.
func TestPaletteKeysFitANarrowTerminal(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.sizeHook = func() term.Size { return term.Size{Cols: 40, Rows: 20} }
	a.applyKeymap(&rexapi.Keymap{Bindings: []rexapi.Binding{bind("alt+q p c c c", "pane.close")}})
	actions["client.palette"].run(a, nil)
	room := 40 - 4 - 2 // the margin of the picker, and the marker
	for _, item := range a.modal.w.(*keyList).Items {
		if strings.HasPrefix(item, "Close Pane") && (!strings.HasSuffix(item, "alt+q p c c c") || len([]rune(item)) > room) {
			t.Errorf("%q does not fit in %d columns with its keys", item, room)
		}
	}
}
