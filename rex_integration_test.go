//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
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
		{Rune: 'q', Mods: tide.ModAlt}, {Rune: '['}, {Rune: '3'}, {Rune: 'x', Mods: tide.ModCtrl | tide.ModAlt},
		{Rune: '\'', Mods: tide.ModAlt}, {Rune: ','}, {Rune: '-', Mods: tide.ModCtrl},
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
	// trex names no physical key for punctuation: on an Italian keyboard
	// the backslash key is not the US Backslash key, so a binding to
	// ctrl+[Backslash] must not take the backslash that trex sends.
	backslash := tide.Key{Rune: '\\', Mods: tide.ModCtrl}
	if handled("ctrl+[Backslash]", backslash) {
		t.Error("a binding to ctrl+[Backslash] takes ctrl and the backslash character")
	}
	if !handled("ctrl+\\", backslash) {
		t.Error("a binding to ctrl+\\ does not take ctrl and the backslash character")
	}
}

// scratchServer runs a Rex server of its own for the test, with config as
// its config file, so that the test never reads or changes the user's.
func scratchServer(t *testing.T, config string) string {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "init.lua")
	if err := os.WriteFile(cfg, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s.sock")
	cmd := exec.Command("rex", "server", "run", "--listen", sock,
		"--state-dir", filepath.Join(dir, "state"), "--restore=false")
	cmd.Env = append(os.Environ(), "REX_CONFIG="+cfg)
	if err := cmd.Start(); err != nil {
		t.Skipf("no rex: %v", err)
	}
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		cmd.Wait()
	})
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(sock); err == nil {
			return sock
		}
	}
	t.Fatal("the scratch server did not start")
	return ""
}

// TestConfigActionsAndLuaKeys is the specification of how trex runs what
// a config file binds: an action from rex.action runs with client.action,
// whose result lists the client actions it queued, and a key sequence
// bound to a Lua function reaches it through client.key with prefix.
func TestConfigActionsAndLuaKeys(t *testing.T) {
	sock := scratchServer(t, `
rex.action{ name = "zoomit", title = "Zoom It", run = function(ctx) rex.client.queue("pane.zoom", { n = 1 }) end }
rex.bind("alt+q>x", "zoomit")
rex.bind("alt+q>t", function(ctx) return true end)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var km rexapi.Keymap
	if err := c.Call(ctx, "client.keymap", keymapRequest(), &km); err != nil || len(km.Diagnostics) > 0 {
		t.Fatalf("keymap: %v %v", err, km.Diagnostics)
	}
	bound := map[string]string{}
	for _, b := range km.Bindings {
		bound[strings.Join(b.Keys, " ")] = b.Action
	}
	if bound["alt+q x"] != "zoomit" || bound["alt+q t"] != forward || !slices.ContainsFunc(km.Actions,
		func(a struct {
			Name string `json:"name"`
		}) bool {
			return a.Name == "zoomit"
		}) {
		t.Fatalf("keymap binds alt+q x to %q and alt+q t to %q; actions %v", bound["alt+q x"], bound["alt+q t"], km.Actions)
	}

	var r struct {
		ClientActions []rexapi.QueuedAction `json:"client_actions"`
	}
	if err := c.Call(ctx, "client.action", map[string]any{"action": "zoomit", "origin": "key"}, &r); err != nil {
		t.Fatal(err)
	}
	if want := []rexapi.QueuedAction{{Action: "pane.zoom", Args: map[string]any{"n": 1.0}}}; !reflect.DeepEqual(r.ClientActions, want) {
		t.Fatalf("queued %+v, want %+v", r.ClientActions, want)
	}

	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
		"flavor": shellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", "sleep 30"}},
	}}}}}, &created); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": created.SessionID}, nil); err != nil {
		t.Fatal(err)
	}
	ev, _ := rexKey(tide.Key{Rune: 't'})
	var k struct {
		Handled bool `json:"handled"`
	}
	if err := c.Call(ctx, "client.key", map[string]any{"session_id": created.SessionID, "key": ev, "prefix": []string{"alt+q"}}, &k); err != nil || !k.Handled {
		t.Fatalf("alt+q t did not reach the Lua function: %v", err)
	}
}

// TestUserConfigBindsTrexActions checks the user's Rex config file, such
// as the one in the Dotfiles repo, if there is one: a server reads it with
// no problems, and each of its bindings names a trex action.
func TestUserConfigBindsTrexActions(t *testing.T) {
	path := os.Getenv("REX_CONFIG")
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			t.Skip(err)
		}
		path = filepath.Join(dir, "rex", "init.lua")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no config file: %v", err)
	}
	sock := scratchServer(t, string(src))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var km rexapi.Keymap
	if err := c.Call(ctx, "client.keymap", keymapRequest(), &km); err != nil {
		t.Fatal(err)
	}
	for _, d := range km.Diagnostics {
		t.Errorf("%s: %s: %s", path, d.Source, d.Message)
	}
	if len(km.Bindings) == 0 {
		t.Fatalf("%s binds no keys", path)
	}
	for _, b := range km.Bindings {
		if _, ok := actions[b.Action]; !ok {
			t.Errorf("%s: %s binds %v to %s, which is not a trex action", path, b.Source, b.Keys, b.Action)
		}
	}
}

// TestActionPromptRefused is the specification of a config action that
// asks a question with rex.ui: the client gets client_prompt_requested,
// and when it answers not_supported, the action goes on without an
// answer and client.action ends at once, instead of waiting for the
// question to time out.
func TestActionPromptRefused(t *testing.T) {
	sock := scratchServer(t, `
rex.action{ name = "ask", title = "Ask", run = function(ctx)
  rex.ui.input{ title = "Branch" }
  rex.client.queue("pane.zoom")
end }
`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	var r struct {
		ClientActions []rexapi.QueuedAction `json:"client_actions"`
	}
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "client.action", map[string]any{"action": "ask", "origin": "key"}, &r) }()
	var p struct {
		CallID string `json:"call_id"`
	}
	for p.CallID == "" {
		select {
		case ev := <-c.Events:
			if ev.Type == "client_prompt_requested" {
				_ = json.Unmarshal(ev.Payload, &p)
			}
		case <-ctx.Done():
			t.Fatal("no client_prompt_requested event")
		}
	}
	if err := c.Call(ctx, "client.reply", map[string]any{"call_id": p.CallID,
		"error": map[string]any{"code": "not_supported", "message": "no prompts"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("client.action: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("client.action ended after %v, want at once", d)
	}
	if len(r.ClientActions) != 1 || r.ClientActions[0].Action != "pane.zoom" {
		t.Fatalf("queued %+v, want the action to go on after the question", r.ClientActions)
	}
}

// TestTypedTextArrivesUnchanged is the specification of how Rex types a
// key that trex sends as unidentified: the program reads its text
// unchanged, here every character of an Italian keyboard that is not a
// letter or a digit, and alt with punctuation reads as ESC and the
// character.
func TestTypedTextArrivesUnchanged(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	typed := "'?`ì^èé[+*]òç@à°#\\|ù§,;.:-_<>/"
	keys := []tide.Key{}
	for _, r := range typed {
		keys = append(keys, tide.Key{Rune: r})
	}
	keys = append(keys, tide.Key{Rune: '.', Mods: tide.ModAlt})
	var want []byte
	want = append(want, typed...)
	want = append(want, 0x1b, '.')
	// The program prints the bytes it reads once it has read them all.
	if err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor": shellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c",
				fmt.Sprintf("stty raw -echo; head -c %d | od -An -c", len(want))}},
		}}}},
	}, &created); err != nil {
		t.Fatal(err)
	}
	sid, bid := created.SessionID, created.InitialWindows[0].BlockIDs[0]
	defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	for _, k := range keys {
		ev, _ := rexKey(k)
		if err := c.Call(ctx, "client.key", map[string]any{"session_id": sid, "key": ev}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var got []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var screen struct {
			Content string `json:"content"`
		}
		if err := c.Call(ctx, rexapi.TerminalCreator+".format", map[string]any{"session_id": sid, "block_id": bid, "args": map[string]any{}}, &screen); err != nil {
			t.Fatal(err)
		}
		if got = odBytes(screen.Content); len(got) >= len(want) {
			break
		}
	}
	if string(got) != string(want) {
		t.Fatalf("the program read\n  %q\nwant\n  %q", got, want)
	}
}

// odBytes reads back the bytes that od -c printed.
func odBytes(out string) []byte {
	var b []byte
	for _, f := range strings.Fields(out) {
		switch {
		case f == `\\`:
			b = append(b, '\\')
		case f == "033":
			b = append(b, 0x1b)
		case len(f) == 3 && f[0] >= '0' && f[0] <= '3':
			n, _ := strconv.ParseUint(f, 8, 8)
			b = append(b, byte(n))
		case len(f) == 1:
			b = append(b, f[0])
		}
	}
	return b
}

// TestCtrlPunctuationBytes is the specification of ctrl chords on
// punctuation that trex sends as unidentified keys with their character
// as text, which the Rex API docs do not describe: Rex builds the legacy
// control byte from that text, so a program without the kitty keyboard
// protocol reads 0x1f for ctrl+/, 0x1d for ctrl+] and 0x1c for ctrl+\,
// and a program with it reads the CSI u of each. A chord with no legacy
// control byte, such as ctrl+. or ctrl+shift+/, reaches a program
// without the protocol as nothing.
func TestCtrlPunctuationBytes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	ctrl := func(r rune) tide.Key { return tide.Key{Rune: r, Mods: tide.ModCtrl} }
	bytesOf := []tide.Key{ctrl('/'), ctrl(']'), ctrl('\\')}
	for _, tc := range []struct {
		name, setup string
		keys        []tide.Key
		want        string
	}{
		{"no kitty", "", bytesOf, "1f 1d 1c"},
		{"kitty", `printf '\033[>1u'; `, bytesOf, "1b 5b 34 37 3b 35 75 1b 5b 39 33 3b 35 75 1b 5b 39 32 3b 35 75"},
		// Chords with no legacy control byte send nothing, then x.
		{"no byte", "", []tide.Key{ctrl('.'), ctrl('è'), {Rune: '/', Mods: tide.ModCtrl | tide.ModShift}, {Rune: 'x'}}, "78"},
	} {
		var created struct {
			SessionID      string `json:"session_id"`
			InitialWindows []struct {
				BlockIDs []string `json:"block_ids"`
			} `json:"initial_windows"`
		}
		n := len(strings.Fields(tc.want))
		if err := c.Call(ctx, "session.create", map[string]any{
			"label": "trex-integration",
			"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
				"flavor": shellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c",
					fmt.Sprintf("%sstty raw -echo; head -c %d | od -An -tx1; sleep 10", tc.setup, n)}},
			}}}},
		}, &created); err != nil {
			t.Fatal(err)
		}
		sid, bid := created.SessionID, created.InitialWindows[0].BlockIDs[0]
		defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
		if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		for _, k := range tc.keys {
			ev, _ := rexKey(k)
			if err := c.Call(ctx, "client.key", map[string]any{"session_id": sid, "key": ev}, nil); err != nil {
				t.Fatal(err)
			}
		}
		var got string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var screen struct {
				Content string `json:"content"`
			}
			if err := c.Call(ctx, rexapi.TerminalCreator+".format", map[string]any{"session_id": sid, "block_id": bid, "args": map[string]any{}}, &screen); err != nil {
				t.Fatal(err)
			}
			if got = strings.Join(strings.Fields(screen.Content), " "); got != "" {
				break
			}
		}
		if got != tc.want {
			t.Errorf("%s: the program read %q, want %q", tc.name, got, tc.want)
		}
	}
}
