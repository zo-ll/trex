package app

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/widget"
)

const readmePath = "../../README.md"

var update = flag.Bool("update", false, "rewrite generated files, such as the README key section")

// press types M-q and then each key of seq.
func press(a *app, seq string) {
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'q', Mods: input.ModAlt}})
	for _, r := range strings.ReplaceAll(seq, " ", "") {
		a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: r}})
	}
}

// Each action sends its request, with its arguments.
func TestActionsSendTheirRequests(t *testing.T) {
	cases := []struct {
		action string
		args   map[string]any
		want   string
	}{
		{"pane.split", map[string]any{"direction": "right", "size": 30.0}, "session.new_split horizontal 0.7"},
		{"pane.split", map[string]any{"direction": "down"}, "session.new_split vertical 0.5"},
		{"pane.split", nil, "session.new_split vertical 0.5"}, // to the stack
		{"pane.split", map[string]any{"layout": "master-stack"}, "session.new_split vertical 0.5"},
		{"pane.split", map[string]any{"layout": "horizontal", "size": 30.0}, "session.new_split horizontal 0.7"},
		{"pane.split", map[string]any{"layout": "vertical"}, "session.new_split vertical 0.5"},
		{"pane.resize", map[string]any{"direction": "right"}, "session.resize_pane horizontal 0.55"},
		{"pane.resize", map[string]any{"direction": "left", "amount": 20.0}, "session.resize_pane horizontal 0.3"},
		{"pane.move", map[string]any{"direction": "right"}, "session.swap_blocks left right"},
		{"client.keys", nil, ""},       // see TestShowKeys
		{"client.palette", nil, ""},    // see TestPalette
		{"client.question", nil, ""},   // see question_test.go
		{"client.mode.enter", nil, ""}, // see the mode tests
		{"client.mode.exit", nil, ""},
		{"client.mode.exit_all", nil, ""},
		{"pane.toggle_floating", nil, "session.new_layer"},
		{"pane.new_floating", nil, "session.new_layer"},
		{"pane.minimize_floating", nil, ""}, // see TestToggleFloating
		{"pane.close", nil, "block.close"},
		{"pane.zoom", nil, "session.zoom_block"},
		{"pane.focus", map[string]any{"direction": "up"}, "session.focus_direction up"},
		{"client.tab.previous", nil, "session.focus_previous_window"},
		{"client.tab.next", nil, "session.focus_next_window"},
		{"window.focus", map[string]any{"number": 1.0}, "session.focus_window w"},
		{"window.new", nil, "session.new_window"},
		{"window.rename", nil, "session.set_window_label"},
		{"window.close", nil, "session.close_window"},
		{"session.rename", nil, "session.set_label"},
		{"session.undo_close", nil, "client.undo_close"},
		{"session.pick", nil, ""},       // needs a server: see the session tests
		{"pane.focus_waiting", nil, ""}, // see TestGoToWaiting
		{"session.new", nil, ""},
		{"window.send", nil, ""},
		{"session.destroy", nil, ""},
		{"session.save", nil, ""},
		{"session.restore", nil, ""},
		{"session.delete_saved", nil, ""},
		{"copy.enter", nil, "copy mode"},
		{"client.detach", nil, "quit detached"},
		{"client.pass_keys", nil, ""}, // see TestPassKeys
		{openURLAction, nil, ""},      // see TestOpenURLRequests
	}
	tested := map[string]bool{}
	for _, c := range cases {
		tested[c.action] = true
		if c.want == "" {
			continue
		}
		t.Run(c.action, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			a.panes["left"] = testPane(t, "") // copy mode needs a terminal
			actions[c.action].run(a, c.args)
			if a.modal != nil { // answer the question or the prompt
				typeKeys(a, "y")
				if a.modal != nil {
					a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
				}
			}
			var got []string
			for _, s := range *log {
				g := s.method
				switch g {
				case "session.new_split", "session.resize_pane":
					g += fmt.Sprint(" ", s.payload["direction"], " ", s.payload["ratio"])
				case "session.swap_blocks":
					g += fmt.Sprint(" ", s.payload["block_id"], " ", s.payload["other_block_id"])
				case "session.focus_direction":
					g += fmt.Sprint(" ", s.payload["direction"])
				case "session.focus_window":
					g += fmt.Sprint(" ", s.payload["window_id"])
				}
				got = append(got, g)
			}
			if a.copy != nil {
				got = append(got, "copy mode")
			}
			if a.quit != "" {
				got = append(got, "quit "+a.quit)
			}
			if strings.Join(got, ", ") != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	for name := range actions {
		if !tested[name] {
			t.Errorf("action %s has no case", name)
		}
	}
}

func TestPrefixDetachAndCancel(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "d d")
	if a.quit != "detached" {
		t.Fatalf("quit = %q", a.quit)
	}
	b, _ := testApp(t, twoPanes(), "left")
	press(b, "p x") // no such binding
	b.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'a'}})
	if len(b.pending) > 0 || len(*log) != 0 {
		t.Fatalf("unknown key did not cancel: pending=%v", b.pending)
	}
	c, clog := testApp(t, twoPanes(), "left")
	press(c, "p")
	c.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEscape}})
	if len(c.pending) > 0 || len(*clog) != 0 {
		t.Fatal("Escape did not cancel the sequence")
	}
}

// A key that only looks like a separator, such as a no-break space, must
// cancel the sequence like any other key, and the next key goes to the
// program.
func TestPrefixNoBreakSpaceCancels(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	press(a, "w")
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: '\u00a0'}})
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'k'}})
	if len(a.pending) > 0 {
		t.Fatal("the sequence is still open")
	}
	for _, s := range *log {
		if s.method != "client.key" {
			t.Fatalf("sent %s, want only client.key", s.method)
		}
	}
	if len(*log) != 1 {
		t.Fatalf("sent %d requests, want 1 client.key", len(*log))
	}
}

// mouseHelp is prose, so each of its rows is the key of a check here that
// does what the row says through handleMouse. A changed or new row needs
// its check changed or added.
func TestMouseHelpMatchesBehavior(t *testing.T) {
	checks := map[[2]string]func(t *testing.T){
		{"Click", "Focus a pane"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(input.Mouse{Press: true, X: 50, Y: 2}) // "right", not focused
			if count(*log, "session.focus_block") != 1 || (*log)[0].payload["block_id"] != "right" {
				t.Fatalf("sent %v, want session.focus_block right", *log)
			}
		},
		{"Mouse in a program that asks for it (vim `mouse=a`, htop)", "Goes to the program"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
			a.handleMouse(input.Mouse{Press: true, Wheel: 1, X: 2, Y: 2})
			if got := events(*log); !reflect.DeepEqual(got, []string{"mouse:press", "wheel:<nil>"}) {
				t.Fatalf("got %v", got)
			}
		},
		{"Wheel elsewhere, Shift+mouse, or a pane scrolled back", "Local scrollback; trex keeps the mouse"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(input.Mouse{Press: true, Wheel: 1, X: 50, Y: 2}) // "right" does not track
			a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2, Mods: input.ModShift})
			a.handleMouse(input.Mouse{X: 2, Y: 2})
			p := a.panes["left"]
			for i := 0; i < 80; i++ {
				p.Term.VTWrite([]byte("line\r\n"))
			}
			a.handleMouse(input.Mouse{Press: true, Wheel: -1, X: 2, Y: 2, Mods: input.ModShift})
			if !p.ShowsHistory() {
				t.Fatal("Shift+wheel did not scroll back locally")
			}
			a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
			a.handleMouse(input.Mouse{X: 2, Y: 2})
			if got := events(*log); len(got) != 0 {
				t.Fatalf("sent %v, want everything local", got)
			}
		},
		{"Click on the status line", "Go to the window, the list of sessions, the news or the question there"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.barSpots = nil
			statusLine(a, 80)
			s := a.barSpots[len(a.barSpots)-1]
			a.handleMouse(input.Mouse{Press: true, X: s.from, Y: s.y})
			if count(*log, "session.focus_window") != 1 {
				t.Fatalf("sent %v, want session.focus_window", *log)
			}
		},
		{"Wheel on the status line, also sideways", "Scroll the windows, when they do not fit"}: func(t *testing.T) {
			a := barApp(12, "backend-services")
			before := statusLine(a, 40)
			a.handleMouse(input.Mouse{Press: true, WheelX: -1, X: 3, Y: 2})
			if got := statusLine(a, 40); got == before {
				t.Fatalf("no scroll: %q", got)
			}
		},
		{"Click and wheel in a list", "Pick a line and move in the list; a click outside closes it"}: func(t *testing.T) {
			a, _ := mouseApp(t)
			pick := func(events ...input.Mouse) (choice string, closed bool) {
				p := &widget.Picker{Items: []string{"one", "two", "three"}}
				a.open(p, func(ok bool) {
					if closed = true; ok {
						choice = p.Choice()
					}
				})
				p.Draw(screen.NewFrame(40, 20)) // the items are on the lines 9 to 11
				for _, m := range events {
					a.handleInput(input.Event{Kind: input.EventMouse, Mouse: m})
				}
				return
			}
			if got, closed := pick(input.Mouse{Press: true, X: 5, Y: 10}); got != "two" || !closed || a.modal != nil {
				t.Fatalf("a click picked %q, closed %v", got, closed)
			}
			if got, closed := pick(input.Mouse{Press: true, X: 5, Y: 0}); got != "" || !closed {
				t.Fatalf("a click outside picked %q, closed %v", got, closed)
			}
			if _, closed := pick(input.Mouse{Press: true, Wheel: 1, X: 5, Y: 10}); closed || a.modal.w.(*widget.Picker).Choice() != "two" {
				t.Fatal("the wheel did not move the selection")
			}
		},
		{"Left-button drag that trex keeps", "Select text; the release copies it"}: func(t *testing.T) {
			a, out := copyApp(t)
			a.panes["left"].Term.VTWrite([]byte("\x1b[?1000h")) // the program tracks the mouse
			dragLines(a, input.ModShift)
			if !strings.HasPrefix(out.String(), "\x1b]52;") {
				t.Fatalf("Shift+drag did not copy: %q", out.String())
			}
		},
	}
	for _, h := range mouseHelp {
		check, ok := checks[h]
		if !ok {
			t.Errorf("README row %q has no check", h)
			continue
		}
		delete(checks, h)
		t.Run(h[0], check)
	}
	for k := range checks {
		t.Errorf("check %q has no README row", k)
	}
}

const keysStart, keysEnd = "<!-- keys: generated by go test ./internal/app -run Readme -update -->", "<!-- keys end -->"

func keysSection() string {
	var sb strings.Builder
	sb.WriteString(keysStart + "\n\n| Mouse | Action |\n| --- | --- |\n")
	for _, h := range mouseHelp {
		fmt.Fprintf(&sb, "| %s | %s |\n", h[0], h[1])
	}
	sb.WriteString("\nActions that `init.lua` can bind:\n\n| Action | What it does | Arguments |\n| --- | --- | --- |\n")
	for _, name := range slices.Sorted(maps.Keys(actions)) {
		fmt.Fprintf(&sb, "| `%s` | %s | %s |\n", name, actions[name].title, actionArgs[name])
	}
	sb.WriteString("\n" + keysEnd)
	return sb.String()
}

// The README key section is generated from the binding tables, so it cannot
// drift from the code. Run `go test ./internal/app -run Readme -update` after changing them.
func TestReadmeKeysMatchBindings(t *testing.T) {
	b, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	i, j := strings.Index(readme, keysStart), strings.Index(readme, keysEnd)
	if i < 0 || j < i {
		t.Fatalf("README.md has no generated key section (%q ... %q)", keysStart, keysEnd)
	}
	want := keysSection()
	got := readme[i : j+len(keysEnd)]
	if got == want {
		return
	}
	if *update {
		if err := os.WriteFile(readmePath, []byte(readme[:i]+want+readme[j+len(keysEnd):]), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("README key section is out of date; run: go test ./internal/app -run Readme -update\n--- got\n%s\n--- want\n%s", got, want)
}

func TestFocusWindowByNumber(t *testing.T) {
	a, log := twoWindows(t)
	for _, n := range []any{0.0, 3.0, -1.0, nil, "2"} {
		a.focusWindow(map[string]any{"number": n})
	}
	if count(*log, "session.focus_window") != 0 {
		t.Fatalf("sent %v for numbers that no window has", *log)
	}
	a.focusWindow(map[string]any{"number": 2.0})
	if got := (*log)[len(*log)-1]; got.method != "session.focus_window" || got.payload["window_id"] != a.view.Windows[1].WindowID {
		t.Fatalf("sent %v, want the second window", got)
	}
}

// The layouts differ in the pane that they split: master-stack takes the last
// pane of the stack, and the others take the focused pane.
func TestSplitLayouts(t *testing.T) {
	for _, c := range []struct {
		args   map[string]any
		anchor any
	}{
		{nil, "right"},
		{map[string]any{"direction": "auto"}, "right"},
		{map[string]any{"layout": "horizontal"}, nil},
		{map[string]any{"layout": "vertical"}, nil},
		{map[string]any{"direction": "down"}, nil},
	} {
		a, log := testApp(t, twoPanes(), "left")
		a.splitPane(c.args)
		if n := len(*log); n == 0 || (*log)[n-1].method != "session.new_split" || (*log)[n-1].payload["anchor_id"] != c.anchor {
			t.Errorf("%v: sent %v, want a split of %v", c.args, *log, c.anchor)
		}
	}
	a, log := testApp(t, twoPanes(), "left")
	a.splitPane(map[string]any{"layout": "circle"})
	if len(*log) != 0 || a.msg == "" {
		t.Errorf("an unknown layout sent %v, with the notice %q", *log, a.msg)
	}
}
