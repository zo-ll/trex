package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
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

// typeBinding types a binding's keys, as spelled in the keymap.
func typeBinding(a *app, keys []string) {
	for _, spelled := range keys {
		parts := strings.Split(spelled, "+")
		var k tide.Key
		for _, m := range parts[:len(parts)-1] {
			k.Mods |= map[string]tide.Mods{"ctrl": tide.ModCtrl, "alt": tide.ModAlt, "shift": tide.ModShift}[m]
		}
		if last := parts[len(parts)-1]; len([]rune(last)) == 1 {
			k.Rune = []rune(last)[0]
		} else {
			k.Name = last
		}
		a.handleInput(tide.Event{Kind: tide.EventKey, Key: k})
	}
}

func TestDefaultBindingsSendTheirRequests(t *testing.T) {
	want := map[string]string{
		"alt+h": "session.focus_direction left", "alt+j": "session.focus_direction down",
		"alt+k": "session.focus_direction up", "alt+l": "session.focus_direction right",
		"alt+left": "session.focus_direction left", "alt+down": "session.focus_direction down",
		"alt+up": "session.focus_direction up", "alt+right": "session.focus_direction right",
		"alt+shift+h": "session.focus_previous_window", "alt+shift+left": "session.focus_previous_window",
		"alt+shift+l": "session.focus_next_window", "alt+shift+right": "session.focus_next_window",
		"alt+q p 3": "session.new_split 0.7", "alt+q p 5": "session.new_split 0.5", "alt+q p 7": "session.new_split 0.3",
		"alt+q p n": "session.new_split vertical", "alt+q p k": "block.close", "alt+q p q": "block.close",
		"alt+q p z": "session.zoom_block", "alt+q w n": "session.new_window", "alt+q w k": "session.close_window",
		"alt+q w q": "session.close_window", "alt+q w r": "session.set_window_label",
		"alt+q s r": "session.set_label", "alt+q s k": "session.destroy", "alt+q s q": "session.destroy",
	}
	for _, b := range defaults {
		keys := strings.Join(b.Keys, " ")
		switch keys {
		case "alt+q d d", "alt+q [", "alt+q s s", "alt+q s n": // no request, or one that needs a server
			continue
		}
		t.Run(keys, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			typeBinding(a, b.Keys)
			if a.modal != nil { // answer the question or the prompt
				typeKeys(a, "y")
				if a.modal != nil {
					a.handleInput(tide.Event{Kind: tide.EventKey, Key: tide.Key{Name: tide.KeyEnter}})
				}
			}
			if len(*log) != 1 {
				t.Fatalf("sent %d requests, want 1", len(*log))
			}
			got, p := (*log)[0].method, (*log)[0].payload
			switch {
			case got == "session.new_split" && p["direction"] == "vertical":
				got += " vertical"
			case got == "session.new_split":
				got += fmt.Sprint(" ", p["ratio"])
			case got == "session.focus_direction":
				got += fmt.Sprint(" ", p["direction"])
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

// mouseHelp is prose, so each of its rows is the key of a check here that
// does what the row says through handleMouse. A changed or new row needs
// its check changed or added.
func TestMouseHelpMatchesBehavior(t *testing.T) {
	checks := map[[2]string]func(t *testing.T){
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

const keysStart, keysEnd = "<!-- keys: generated by go test -run Readme -update -->", "<!-- keys end -->"

func keysSection() string {
	var sb strings.Builder
	sb.WriteString(keysStart + "\n\n| Keys | Action |\n| --- | --- |\n")
	// rows writes the direct keys with prefix "", or the keys after
	// prefix, with one row for the keys of the same help.
	rows := func(prefix string) {
		in := func(b defaultBinding) bool {
			if prefix == "" {
				return len(b.Keys) == 1
			}
			return len(b.Keys) > 1 && b.Keys[0] == prefix
		}
		var keys []string
		for i, b := range defaults {
			if !in(b) {
				continue
			}
			k := b.Keys
			if prefix != "" {
				k = k[1:]
			}
			keys = append(keys, "`"+strings.Join(k, " ")+"`")
			if i+1 < len(defaults) && in(defaults[i+1]) && defaults[i+1].help == b.help {
				continue
			}
			fmt.Fprintf(&sb, "| %s | %s |\n", strings.Join(keys, ", "), b.help)
			keys = nil
		}
	}
	rows("")
	sb.WriteString("| `alt+q` | Start a key sequence from the table below |\n")
	for _, h := range mouseHelp {
		fmt.Fprintf(&sb, "| %s | %s |\n", h[0], h[1])
	}
	sb.WriteString("\nAfter `alt+q`:\n\n| Keys | Action |\n| --- | --- |\n")
	rows("alt+q")
	sb.WriteString("\nActions that `init.lua` can bind:\n\n| Action | What it does | Arguments |\n| --- | --- | --- |\n")
	for _, name := range slices.Sorted(maps.Keys(actions)) {
		fmt.Fprintf(&sb, "| `%s` | %s | %s |\n", name, actions[name].title, actionArgs[name])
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
