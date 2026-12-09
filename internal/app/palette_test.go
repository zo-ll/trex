package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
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
	items := a.modal.w.(*paletteList).Items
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

// The keys of a line are always whole: in a narrow terminal the padding goes
// first, then the keys move before the title. A resize while the list is open lays out
// the lines again, and Enter still runs the selected one.
func TestPaletteKeysStayWhole(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	cols := 110
	a.sizeHook = func() term.Size { return term.Size{Cols: cols, Rows: 20} }
	lua := bind("alt+q t", forward)
	lua.Source = "init.lua:6"
	a.applyKeymap(&rexapi.Keymap{Bindings: []rexapi.Binding{bind("alt+q p c c c", "pane.close"), lua}})
	actions["client.palette"].run(a, nil)
	p := a.modal.w.(*paletteList)
	check := func(cols int) {
		t.Helper()
		room := min(92, cols-4) - 2 // the margin of the picker, and the marker
		for _, c := range []struct{ title, keys string }{
			{"Close Pane", "alt+q p c c c"},
			{"Lua function at init.lua:6", "alt+q t"},
		} {
			i := slices.IndexFunc(p.Items, func(s string) bool { return strings.Contains(s, c.title) })
			if i < 0 {
				t.Fatalf("%d columns: no line has the whole title %q: %q", cols, c.title, p.Items)
			}
			item := p.Items[i]
			shown := string([]rune(item)[:min(room, len([]rune(item)))]) // what the picker shows
			if !strings.Contains(shown, c.keys) {
				t.Errorf("%d columns: %q shows %q, without the whole keys %q", cols, item, shown, c.keys)
			}
		}
	}
	check(110)
	if wide := p.Items[slices.IndexFunc(p.Items, func(s string) bool { return strings.HasPrefix(s, "Close Pane") })]; !strings.HasPrefix(wide, "Close Pane    ") {
		t.Errorf("no padding in a wide terminal: %q", wide)
	}
	for _, cols = range []int{40, 30} {
		p.Draw(screen.NewFrame(cols, 20)) // a resize while the list is open
		check(cols)
	}
	typeKeys(a, "close pane")
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
	if got := methods(*log); got != "block.close" {
		t.Errorf("Enter after a resize sent %q", got)
	}
}
