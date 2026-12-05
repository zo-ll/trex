package main

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/zo-ll/tide"
)

var update = flag.Bool("update", false, "rewrite generated files, such as the README key section")

// press types M-q and then each key of seq.
func press(a *app, seq string) {
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'q', Mods: tide.ModAlt}})
	for _, r := range strings.ReplaceAll(seq, " ", "") {
		a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: r}})
	}
}

func TestPrefixBindingsSendTheirRequests(t *testing.T) {
	want := map[string]string{
		"p 3": "session.new_split 0.7", "p 5": "session.new_split 0.5", "p 7": "session.new_split 0.3",
		"p n": "session.new_split vertical", "p k": "block.close", "p q": "block.close",
		"p z": "session.zoom_block", "w n": "session.new_window", "w k": "session.close_window",
		"w q": "session.close_window", "w r": "session.set_window_label",
		"s r": "session.set_label", "s k": "session.destroy", "s q": "session.destroy",
	}
	for _, b := range defaults {
		keys := strings.Join(b.Keys[1:], " ")
		switch {
		case b.Keys[0] != "alt+q":
			continue
		case keys == "d d", keys == "[", keys == "s s", keys == "s n": // no request, or one that needs a server
			continue
		}
		t.Run(keys, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			press(a, keys)
			if a.modal != nil { // answer the question or the prompt
				typeKeys(a, "y")
				if a.modal != nil {
					a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Name: tide.KeyEnter}})
				}
			}
			if len(*log) != 1 {
				t.Fatalf("sent %d requests, want 1", len(*log))
			}
			got := (*log)[0].method
			switch got {
			case "session.new_split":
				p := (*log)[0].payload
				if p["direction"] == "vertical" {
					got += " vertical"
				} else {
					got += fmt.Sprint(" ", p["ratio"])
				}
			}
			if got != want[keys] {
				t.Fatalf("got %q, want %q", got, want[keys])
			}
			if len(a.pending) > 0 {
				t.Fatal("the sequence is still open after it ran")
			}
		})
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
	b.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'a'}})
	if len(b.pending) > 0 || len(*log) != 0 {
		t.Fatalf("unknown key did not cancel: pending=%v", b.pending)
	}
	c, clog := testApp(t, twoPanes(), "left")
	press(c, "p")
	c.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Name: tide.KeyEscape}})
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
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: '\u00a0'}})
	a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: 'k'}})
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

// directHelp is prose, so each of its rows, keys and action text, is the
// key of a check here that does what the row says through handleInput or
// handleMouse. A changed or new row needs its check changed or added.
func TestDirectHelpMatchesBehavior(t *testing.T) {
	key := func(a *app, r rune, name string, mods tide.Mods) {
		a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Rune: r, Name: name, Mods: mods}})
	}
	methods := func(log []sent) []string {
		var out []string
		for _, s := range log {
			out = append(out, s.method+" "+fmt.Sprint(s.payload["direction"]))
		}
		return out
	}
	checks := map[[2]string]func(t *testing.T){
		{"`M-h/j/k/l`, `M-arrows`", "Focus the pane in that direction"}: func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			for _, r := range "hjkl" {
				key(a, r, "", tide.ModAlt)
			}
			for _, n := range []string{tide.KeyLeft, tide.KeyDown, tide.KeyUp, tide.KeyRight} {
				key(a, 0, n, tide.ModAlt)
			}
			d := []string{"left", "down", "up", "right"}
			var want []string
			for _, dir := range append(d, d...) {
				want = append(want, "session.focus_direction "+dir)
			}
			if got := methods(*log); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		},
		{"`M-H` / `M-L`", "Previous / next window"}: func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			key(a, 'H', "", tide.ModAlt)
			key(a, 'l', "", tide.ModAlt|tide.ModShift)
			want := []string{"session.focus_previous_window <nil>", "session.focus_next_window <nil>"}
			if got := methods(*log); !reflect.DeepEqual(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		},
		{"`M-q`", "Start a key sequence from the table below"}: func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			key(a, 'q', "", tide.ModAlt)
			if len(a.pending) == 0 || len(*log) != 0 {
				t.Fatalf("pending=%v sent=%v", a.pending, *log)
			}
		},
		{"Click", "Focus a pane"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(tide.Mouse{Press: true, X: 50, Y: 2}) // "right", not focused
			if count(*log, "session.focus_block") != 1 || (*log)[0].payload["block_id"] != "right" {
				t.Fatalf("sent %v, want session.focus_block right", *log)
			}
		},
		{"Mouse in a program that asks for it (vim `mouse=a`, htop)", "Goes to the program"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
			a.handleMouse(tide.Mouse{Press: true, Wheel: 1, X: 2, Y: 2})
			if got := events(*log); !reflect.DeepEqual(got, []string{"mouse:press", "wheel:<nil>"}) {
				t.Fatalf("got %v", got)
			}
		},
		{"Wheel elsewhere, Shift+mouse, or a pane scrolled back", "Local scrollback; trex keeps the mouse"}: func(t *testing.T) {
			a, log := mouseApp(t)
			a.handleMouse(tide.Mouse{Press: true, Wheel: 1, X: 50, Y: 2}) // "right" does not track
			a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2, Mods: tide.ModShift})
			a.handleMouse(tide.Mouse{X: 2, Y: 2})
			p := a.panes["left"]
			for i := 0; i < 80; i++ {
				p.term.VTWrite([]byte("line\r\n"))
			}
			a.handleMouse(tide.Mouse{Press: true, Wheel: -1, X: 2, Y: 2, Mods: tide.ModShift})
			if !p.showsHistory() {
				t.Fatal("Shift+wheel did not scroll back locally")
			}
			a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
			a.handleMouse(tide.Mouse{X: 2, Y: 2})
			if got := events(*log); len(got) != 0 {
				t.Fatalf("sent %v, want everything local", got)
			}
		},
		{"Left-button drag that trex keeps", "Select text; the release copies it"}: func(t *testing.T) {
			a, out := copyApp(t)
			a.panes["left"].term.VTWrite([]byte("\x1b[?1000h")) // the program tracks the mouse
			dragLines(a, tide.ModShift)
			if !strings.HasPrefix(out.String(), "\x1b]52;") {
				t.Fatalf("Shift+drag did not copy: %q", out.String())
			}
		},
	}
	for _, h := range directHelp {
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

const keysStart, keysEnd = "<!-- keys: generated by go test -run Readme -update -->", "<!-- keys end -->"

func keysSection() string {
	var sb strings.Builder
	sb.WriteString(keysStart + "\n\n| Keys | Action |\n| --- | --- |\n")
	for _, h := range directHelp {
		fmt.Fprintf(&sb, "| %s | %s |\n", h[0], h[1])
	}
	sb.WriteString("\nAfter `M-q`:\n\n| Keys | Action |\n| --- | --- |\n")
	for _, b := range defaults {
		if b.Keys[0] == "alt+q" {
			fmt.Fprintf(&sb, "| `%s` | %s |\n", strings.Join(b.Keys[1:], " "), b.help)
		}
	}
	sb.WriteString("\n" + keysEnd)
	return sb.String()
}

// The README key section is generated from the binding tables, so it cannot
// drift from the code. Run `go test -run Readme -update` after changing them.
func TestReadmeKeysMatchBindings(t *testing.T) {
	b, err := os.ReadFile("README.md")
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
		if err := os.WriteFile("README.md", []byte(readme[:i]+want+readme[j+len(keysEnd):]), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("README key section is out of date; run: go test -run Readme -update\n--- got\n%s\n--- want\n%s", got, want)
}
