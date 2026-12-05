//go:build integration

package main

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

// TestRexEncodesMousePayloads is the specification of the block.event mouse
// and wheel payloads, which the Rex API docs do not describe: it sends what
// rexMouse builds to a real server and checks the bytes the program gets.
// It needs a running personal server (rex server start).
func TestRexEncodesMousePayloads(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()

	// A program that turns on button-event tracking with SGR reports and
	// prints everything it reads. It runs without a shell, so no shell
	// startup files run.
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor": shellFlavor,
			"options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c",
				`printf '\033[?1000h\033[?1002h\033[?1006h'; stty -icanon -echo; exec cat -v`}},
		}}}},
	}, &created); err != nil {
		t.Fatal(err)
	}
	sid, bid := created.SessionID, created.InitialWindows[0].BlockIDs[0]
	defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // let the program turn on tracking

	type step struct {
		m    tide.Mouse
		want string // the SGR report the program must read
	}
	at := func(m tide.Mouse) tide.Mouse { m.X, m.Y = 1, 1; return m }
	steps := []step{
		{at(tide.Mouse{Press: true}), "0;2;2M"},
		{tide.Mouse{Press: true, Motion: true, X: 2, Y: 1}, "32;3;2M"},
		{at(tide.Mouse{}), "0;2;2m"},
		{at(tide.Mouse{Press: true, Button: 2}), "2;2;2M"},
		{at(tide.Mouse{Button: 2}), "2;2;2m"},
		{at(tide.Mouse{Press: true, Button: 1}), "1;2;2M"},
		{at(tide.Mouse{Button: 1}), "1;2;2m"},
		{at(tide.Mouse{Press: true, Mods: tide.ModCtrl}), "16;2;2M"},
		{at(tide.Mouse{Mods: tide.ModCtrl}), "16;2;2m"},
		{at(tide.Mouse{Press: true, Mods: tide.ModAlt}), "8;2;2M"},
		{at(tide.Mouse{Mods: tide.ModAlt}), "8;2;2m"},
		{at(tide.Mouse{Press: true, Wheel: -1}), "64;2;2M"},
		{at(tide.Mouse{Press: true, Wheel: 1}), "65;2;2M"},
		{at(tide.Mouse{Press: true, Wheel: -1, Mods: tide.ModCtrl}), "80;2;2M"},
		{at(tide.Mouse{Press: true, WheelX: -1}), "66;2;2M"},
		{at(tide.Mouse{Press: true, WheelX: 1}), "67;2;2M"},
		{at(tide.Mouse{Press: true, Button: 8}), "128;2;2M"},
		{at(tide.Mouse{Button: 8}), "128;2;2m"},
		{at(tide.Mouse{Press: true, Button: 9}), "129;2;2M"},
		{at(tide.Mouse{Button: 9}), "129;2;2m"},
	}
	var want []string
	for _, s := range steps {
		typ, payload, ok := rexMouse(s.m, s.m.X, s.m.Y)
		if !ok {
			t.Fatalf("%+v: rexMouse dropped it", s.m)
		}
		if err := c.Call(ctx, "block.event", map[string]any{"session_id": sid, "block_id": bid,
			"event": map[string]any{"type": typ, "payload": payload}}, nil); err != nil {
			t.Fatalf("%+v: %v", s.m, err)
		}
		want = append(want, s.want)
	}

	report := regexp.MustCompile(`\^\[\[<([0-9;]+[Mm])`)
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var screen struct {
			Content string `json:"content"`
		}
		if err := c.Call(ctx, "com.superlogical.terminal.format", map[string]any{
			"session_id": sid, "block_id": bid, "args": map[string]any{}}, &screen); err != nil {
			t.Fatal(err)
		}
		got = got[:0]
		for _, m := range report.FindAllStringSubmatch(strings.ReplaceAll(screen.Content, "\n", ""), -1) {
			got = append(got, m[1])
		}
		if len(got) >= len(want) {
			break
		}
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("the program read\n  %v\nwant\n  %v", got, want)
	}
}

// TestKeymapMatchesLikeServer is the specification of how a binding's keys
// match a key press, which the Rex API docs do not describe: for each key,
// a Lua binding to each spelling that keySpellings gives takes the key that
// rexKey sends, and a binding to the same key with other modifiers does not.
func TestKeymapMatchesLikeServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor": shellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", "sleep 30"}},
		}}}},
	}, &created); err != nil {
		t.Fatal(err)
	}
	sid := created.SessionID
	defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	handled := func(binding string, k tide.Key) bool {
		t.Helper()
		var set struct {
			Diagnostics []any `json:"diagnostics"`
		}
		src := fmt.Sprintf("rex.bind(%q, function() return true end)", binding)
		if err := c.Call(ctx, "client.set_script", map[string]any{"scripts": []any{map[string]any{"name": "t.lua", "source": src}}}, &set); err != nil || len(set.Diagnostics) > 0 {
			t.Fatalf("bind %q: %v %v", binding, err, set.Diagnostics)
		}
		ev, _ := rexKey(k)
		var r struct {
			Handled bool `json:"handled"`
		}
		if err := c.Call(ctx, "client.key", map[string]any{"session_id": sid, "key": ev}, &r); err != nil {
			t.Fatal(err)
		}
		return r.Handled
	}
	for _, k := range []tide.Key{
		{Rune: 'h', Mods: tide.ModAlt}, {Rune: 'H', Mods: tide.ModAlt}, {Rune: 'l', Mods: tide.ModAlt | tide.ModShift},
		{Rune: 'q', Mods: tide.ModAlt}, {Rune: '?'}, {Rune: '['}, {Rune: '3'}, {Rune: 'x', Mods: tide.ModCtrl | tide.ModAlt},
		{Name: tide.KeyEscape}, {Name: tide.KeyEnter}, {Name: tide.KeySpace},
		{Name: tide.KeyLeft, Mods: tide.ModAlt}, {Name: tide.KeyRight, Mods: tide.ModAlt | tide.ModShift},
		{Name: tide.KeyPageUp}, {Name: tide.KeyDelete}, {Name: "f5"},
	} {
		spellings := keySpellings(k)
		for _, s := range spellings {
			if !handled(s, k) {
				t.Errorf("%+v: a binding to %q does not take it", k, s)
			}
		}
		if other := "ctrl+" + spellings[0]; k.Mods&tide.ModCtrl == 0 && handled(other, k) {
			t.Errorf("%+v: a binding to %q takes it", k, other)
		}
	}
}

// TestKeymapLayers is the specification of the keymap that trex gets: the
// server returns the defaults layer with its keys spelled as trex spells
// them and with no problems, and the user's bindings and unbinds, here in
// a client script, sit above it.
func TestKeymapLayers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	keymap := func() rexapi.Keymap {
		t.Helper()
		var km rexapi.Keymap
		if err := c.Call(ctx, "client.keymap", keymapRequest(), &km); err != nil {
			t.Fatal(err)
		}
		return km
	}
	km := keymap()
	var fromDefaults []rexapi.Binding
	for _, b := range km.Bindings {
		if b.Source == "trex" {
			b.Source = ""
			fromDefaults = append(fromDefaults, b)
		}
	}
	// Each key's stack puts a later binding above an earlier one, so
	// compare the bindings in the order of their keys.
	byKeys := func(x, y rexapi.Binding) int {
		return strings.Compare(strings.Join(x.Keys, " "), strings.Join(y.Keys, " "))
	}
	want := defaultBindings()
	slices.SortFunc(want, byKeys)
	slices.SortFunc(fromDefaults, byKeys)
	if !reflect.DeepEqual(fromDefaults, want) || len(km.Diagnostics) > 0 {
		t.Fatalf("the server changed the defaults: %v\nproblems: %v", fromDefaults, km.Diagnostics)
	}
	script := `rex.bind("alt+q>p>3", "pane.zoom")` + "\n" + `rex.unbind("alt+q>p>k")`
	if err := c.Call(ctx, "client.set_script", map[string]any{"scripts": []any{map[string]any{"name": "t.lua", "source": script}}}, nil); err != nil {
		t.Fatal(err)
	}
	var split3 []string
	for _, b := range keymap().Bindings {
		switch strings.Join(b.Keys, " ") {
		case "alt+q p 3":
			split3 = append(split3, b.Action)
		case "alt+q p k":
			t.Errorf("unbind left %v", b)
		}
	}
	if !reflect.DeepEqual(split3, []string{"pane.zoom", "pane.split"}) {
		t.Fatalf("alt+q p 3 runs %v, want the script's binding above the default", split3)
	}
}
