package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

const setTheme = rexapi.TerminalCreator + ".set_theme"

// trex asks the host for its colors, and gives them to each block once, to new
// blocks and shells too, and to all blocks again after a change.
func TestHostColorsReachTheServer(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	var out strings.Builder
	a.out = &out
	color := func(i int, v uint8) {
		a.handleInput(input.Event{Kind: input.EventColor, Color: input.Color{Index: i, R: v, G: v, B: v}})
	}
	color(2, 0x2e)
	color(input.ColorForeground, 0)
	if n := count(*log, setTheme); n != 0 {
		t.Fatalf("%d themes before the last answer", n)
	}
	color(input.ColorBackground, 0xc0)
	want := map[string]any{"foreground": "000000", "background": "c0c0c0", "palette": []string{"2=2e2e2e"}}
	blocks := map[any]bool{}
	for _, s := range *log {
		if s.method == setTheme {
			blocks[s.payload["block_id"]] = true
			if !reflect.DeepEqual(s.payload["args"], want) {
				t.Errorf("theme %v, want %v", s.payload["args"], want)
			}
		}
	}
	if len(blocks) != 2 {
		t.Errorf("the theme went to %v", blocks)
	}
	if got := a.newShell()["block"].(map[string]any)["options"].(map[string]any)["theme"]; !reflect.DeepEqual(got, want) {
		t.Errorf("a new shell gets the theme %v", got)
	}
	a.applyView(a.view)
	if n := count(*log, setTheme); n != 2 {
		t.Errorf("%d themes after the same view, want 2", n)
	}
	a.handleInput(input.Event{Kind: input.EventTheme})
	if !strings.Contains(out.String(), "\x1b]11;?") {
		t.Error("no question after a change of the colors")
	}
	color(input.ColorBackground, 0)
	if n := count(*log, setTheme); n != 4 {
		t.Errorf("%d themes after a change, want 4", n)
	}
}

// An open question does not take the answers, and they do not end it.
func TestHostColorsBehindAModal(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.confirm("Sure?", func() {})
	a.handleInput(input.Event{Kind: input.EventColor, Color: input.Color{Index: input.ColorBackground}})
	if a.modal == nil || count(*log, setTheme) != 2 {
		t.Error("the modal took the answer")
	}
}

// A host that does not answer gets the built-in colors, not those of the last
// host. A late answer still counts.
func TestHostWithoutColors(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.noHostColors()
	for _, s := range *log {
		if s.method == setTheme && len(s.payload["args"].(map[string]any)) != 0 {
			t.Errorf("sent the theme %v", s.payload["args"])
		}
	}
	if n := count(*log, setTheme); n != 2 {
		t.Errorf("%d themes, want 2", n)
	}
	a.handleInput(input.Event{Kind: input.EventColor, Color: input.Color{Index: input.ColorBackground}})
	if n := count(*log, setTheme); n != 4 {
		t.Errorf("%d themes after a late answer, want 4", n)
	}
	a.noHostColors()
	if n := count(*log, setTheme); n != 4 {
		t.Error("the colors of the host were removed")
	}
}
