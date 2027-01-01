//go:build integration

package app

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

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/rexinput"
	"github.com/zo-ll/trex/internal/session"
)

// TestRexEncodesMousePayloads is the specification of the block.event mouse
// and wheel payloads, which the Rex API docs do not describe: it sends what
// rexinput.Mouse builds to a real server and checks the bytes the program gets.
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
			"flavor": session.ShellFlavor,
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
		m    input.Mouse
		want string // the SGR report the program must read
	}
	at := func(m input.Mouse) input.Mouse { m.X, m.Y = 1, 1; return m }
	steps := []step{
		{at(input.Mouse{Press: true}), "0;2;2M"},
		{input.Mouse{Press: true, Motion: true, X: 2, Y: 1}, "32;3;2M"},
		{at(input.Mouse{}), "0;2;2m"},
		{at(input.Mouse{Press: true, Button: 2}), "2;2;2M"},
		{at(input.Mouse{Button: 2}), "2;2;2m"},
		{at(input.Mouse{Press: true, Button: 1}), "1;2;2M"},
		{at(input.Mouse{Button: 1}), "1;2;2m"},
		{at(input.Mouse{Press: true, Mods: input.ModCtrl}), "16;2;2M"},
		{at(input.Mouse{Mods: input.ModCtrl}), "16;2;2m"},
		{at(input.Mouse{Press: true, Mods: input.ModAlt}), "8;2;2M"},
		{at(input.Mouse{Mods: input.ModAlt}), "8;2;2m"},
		{at(input.Mouse{Press: true, Wheel: -1}), "64;2;2M"},
		{at(input.Mouse{Press: true, Wheel: 1}), "65;2;2M"},
		{at(input.Mouse{Press: true, Wheel: -1, Mods: input.ModCtrl}), "80;2;2M"},
		{at(input.Mouse{Press: true, WheelX: -1}), "66;2;2M"},
		{at(input.Mouse{Press: true, WheelX: 1}), "67;2;2M"},
		{at(input.Mouse{Press: true, Button: 8}), "128;2;2M"},
		{at(input.Mouse{Button: 8}), "128;2;2m"},
		{at(input.Mouse{Press: true, Button: 9}), "129;2;2M"},
		{at(input.Mouse{Button: 9}), "129;2;2m"},
	}
	var want []string
	for _, s := range steps {
		typ, payload, ok := rexinput.Mouse(s.m, s.m.X, s.m.Y)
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
// a Lua binding to each spelling that rexinput.Spellings gives takes the key that
// rexinput.Key sends, and a binding to the same key with other modifiers does not.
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
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", "sleep 30"}},
		}}}},
	}, &created); err != nil {
		t.Fatal(err)
	}
	sid := created.SessionID
	defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	handled := func(binding string, k input.Key) bool {
		t.Helper()
		var set struct {
			Diagnostics []any `json:"diagnostics"`
		}
		src := fmt.Sprintf("rex.bind(%q, function() return true end)", binding)
		if err := c.Call(ctx, "client.set_script", map[string]any{"scripts": []any{map[string]any{"name": "t.lua", "source": src}}}, &set); err != nil || len(set.Diagnostics) > 0 {
			t.Fatalf("bind %q: %v %v", binding, err, set.Diagnostics)
		}
		ev, _ := rexinput.Key(k)
		var r struct {
			Handled bool `json:"handled"`
		}
		if err := c.Call(ctx, "client.key", map[string]any{"session_id": sid, "key": ev}, &r); err != nil {
			t.Fatal(err)
		}
		return r.Handled
	}
	for _, k := range []input.Key{
		{Rune: 'h', Mods: input.ModAlt}, {Rune: 'H', Mods: input.ModAlt}, {Rune: 'l', Mods: input.ModAlt | input.ModShift},
		{Rune: 'q', Mods: input.ModAlt}, {Rune: '['}, {Rune: '3'}, {Rune: 'x', Mods: input.ModCtrl | input.ModAlt},
		{Rune: '\'', Mods: input.ModAlt}, {Rune: ','}, {Rune: '-', Mods: input.ModCtrl},
		{Name: input.KeyEscape}, {Name: input.KeyEnter}, {Name: input.KeySpace},
		{Name: input.KeyLeft, Mods: input.ModAlt}, {Name: input.KeyRight, Mods: input.ModAlt | input.ModShift},
		{Name: input.KeyPageUp}, {Name: input.KeyDelete}, {Name: "f5"},
	} {
		spellings := rexinput.Spellings(k)
		for _, s := range spellings {
			if !handled(s, k) {
				t.Errorf("%+v: a binding to %q does not take it", k, s)
			}
		}
		if other := "ctrl+" + spellings[0]; k.Mods&input.ModCtrl == 0 && handled(other, k) {
			t.Errorf("%+v: a binding to %q takes it", k, other)
		}
	}
	// trex names no physical key for punctuation: on an Italian keyboard
	// the backslash key is not the US Backslash key, so a binding to
	// ctrl+[Backslash] must not take the backslash that trex sends.
	backslash := input.Key{Rune: '\\', Mods: input.ModCtrl}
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
		func(a rexapi.Action) bool {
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
		"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", "sleep 30"}},
	}}}}}, &created); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": created.SessionID}, nil); err != nil {
		t.Fatal(err)
	}
	ev, _ := rexinput.Key(input.Key{Rune: 't'})
	var k struct {
		Handled bool `json:"handled"`
	}
	if err := c.Call(ctx, "client.key", map[string]any{"session_id": created.SessionID, "key": ev, "prefix": []string{"alt+q"}}, &k); err != nil || !k.Handled {
		t.Fatalf("alt+q t did not reach the Lua function: %v", err)
	}
}

// TestUserConfigBindsTrexActions checks the user's Rex config file, if
// there is one: a server reads it with
// no problems, and trex can perform each of its bindings: an action of trex, or
// one that the file defines.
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
	a, _ := testApp(t, twoPanes(), "left")
	a.applyKeymap(&km)
	for _, b := range km.Bindings {
		if !a.canPerform(b.Action) {
			t.Errorf("%s: %s binds %v to %s, which trex cannot perform", path, b.Source, b.Keys, b.Action)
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

// TestActionPromptAnswers is the specification of the answers that trex gives to
// the questions of a config action, and of client_prompt_ended, which the other
// clients get.
func TestActionPromptAnswers(t *testing.T) {
	sock := scratchServer(t, `
local function out(r, why) rex.client.queue(tostring(r) .. "/" .. tostring(why)) end
rex.action{ name = "text", title = "Text", run = function() out(rex.ui.input{ title = "T" }) end }
rex.action{ name = "pick", title = "Pick", run = function()
  out(rex.ui.pick{ title = "P", items = { { id = "1", title = "same" }, { id = "2", title = "same" } } })
end }
rex.action{ name = "several", title = "Several", run = function()
  local r, why = rex.ui.pick{ title = "P", multiple = true, items = { "1", { id = "2", selected = true }, "3" } }
  out(r and "got " .. table.concat(r, ","), why)
end }
rex.action{ name = "other", title = "Other", run = function()
  local r, why = rex.ui.pick{ title = "P", allow_other = true, items = { "1" } }
  out(type(r) == "table" and "text " .. r.text or r, why)
end }
`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dial := func() *rexapi.Control {
		c, err := rexapi.Dial(ctx, sock, "trex-test", "0", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	next := func(c *rexapi.Control, typ string, v any) {
		t.Helper()
		for {
			select {
			case ev := <-c.Events:
				if ev.Type == typ {
					if err := json.Unmarshal(ev.Payload, v); err != nil {
						t.Fatal(err)
					}
					return
				}
			case <-ctx.Done():
				t.Fatalf("no %s event", typ)
			}
		}
	}
	c, other := dial(), dial()
	for _, tc := range []struct {
		action string
		result map[string]any
		want   string
	}{
		{"text", map[string]any{"text": "ab"}, "ab/nil"},
		{"text", map[string]any{"text": ""}, "/nil"},
		{"text", map[string]any{"cancelled": true}, "nil/cancelled"},
		{"pick", map[string]any{"ids": []string{"2"}}, "2/nil"},
		{"pick", map[string]any{"cancelled": true}, "nil/cancelled"},
		{"several", map[string]any{"ids": []string{"1", "3"}}, "got 1,3/nil"},
		{"several", map[string]any{"ids": []string{}}, "got /nil"},
		{"other", map[string]any{"ids": []string{"1"}}, "1/nil"},
		{"other", map[string]any{"text": " a "}, "text  a /nil"},
	} {
		var r struct {
			ClientActions []rexapi.QueuedAction `json:"client_actions"`
		}
		done := make(chan error, 1)
		go func() {
			done <- c.Call(ctx, "client.action", map[string]any{"action": tc.action, "origin": "key"}, &r)
		}()
		var p rexapi.PromptRequest
		next(c, "client_prompt_requested", &p)
		if p.Action != tc.action || p.TimeoutMS <= 0 || tc.action == "pick" && (len(p.Prompt.Items) != 2 || p.Prompt.Items[1].ID != "2") ||
			p.Prompt.Multiple != (tc.action == "several") || p.Prompt.AllowOther != (tc.action == "other") ||
			tc.action == "several" && !p.Prompt.Items[1].Selected {
			t.Errorf("%s: request %+v", tc.action, p)
		}
		if err := c.Call(ctx, "client.reply", map[string]any{"call_id": p.CallID, "result": tc.result}, nil); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("%s: %v", tc.action, err)
		}
		if len(r.ClientActions) != 1 || r.ClientActions[0].Action != tc.want {
			t.Errorf("%s with %v: the action got %+v, want %q", tc.action, tc.result, r.ClientActions, tc.want)
		}
		var end struct {
			CallID string `json:"call_id"`
			Reason string `json:"reason"`
		}
		next(other, "client_prompt_ended", &end)
		if end.CallID != p.CallID || end.Reason != "answered" {
			t.Errorf("%s: the other client got %+v", tc.action, end)
		}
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
	keys := []input.Key{}
	for _, r := range typed {
		keys = append(keys, input.Key{Rune: r})
	}
	keys = append(keys, input.Key{Rune: '.', Mods: input.ModAlt})
	var want []byte
	want = append(want, typed...)
	want = append(want, 0x1b, '.')
	// The program prints the bytes it reads once it has read them all,
	// and then stays: when it exits, Rex closes its block, and the screen
	// can no longer be read.
	if err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c",
				fmt.Sprintf("stty raw -echo; head -c %d | od -An -c; sleep 10", len(want))}},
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
		ev, _ := rexinput.Key(k)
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

// TestCtrlChordBytes is the specification of every ctrl chord on ASCII
// punctuation, with and without alt and shift, as trex sends it: the
// bytes that a program without the kitty keyboard protocol reads, and the
// bytes that a program with its flag 1 reads. The table is a measurement
// on the real server; where it differs from what trex sent before #8, the
// old bytes came from a US key that is another key on other layouts.
func TestCtrlChordBytes(t *testing.T) {
	want := []struct{ mods, ch, legacy, kitty string }{
		// Not ASCII, so with no legacy control byte: it sends nothing.
		{"ctrl", "è", "", "\x1b[232;5u"},
		// The same bytes as before #8, when trex sent US keys.
		{"ctrl", "'", "", "\x1b[39;5u"},
		{"ctrl", ",", "", "\x1b[44;5u"},
		{"ctrl", "-", "", "\x1b[45;5u"},
		{"ctrl", ".", "", "\x1b[46;5u"},
		{"ctrl", "/", "\x1f", "\x1b[47;5u"},
		{"ctrl", ";", "", "\x1b[59;5u"},
		{"ctrl", "=", "", "\x1b[61;5u"},
		{"ctrl", "[", "", "\x1b[91;5u"},
		{"ctrl", "\\", "\x1c", "\x1b[92;5u"},
		{"ctrl", "]", "\x1d", "\x1b[93;5u"},
		{"ctrl", "`", "", "\x1b[96;5u"},
		{"ctrl+alt", "'", "\x1b'", "\x1b[39;7u"},
		{"ctrl+alt", ",", "\x1b,", "\x1b[44;7u"},
		{"ctrl+alt", "-", "\x1b-", "\x1b[45;7u"},
		{"ctrl+alt", ".", "\x1b.", "\x1b[46;7u"},
		{"ctrl+alt", "/", "\x1b\x1f", "\x1b[47;7u"},
		{"ctrl+alt", ";", "\x1b;", "\x1b[59;7u"},
		{"ctrl+alt", "=", "\x1b=", "\x1b[61;7u"},
		{"ctrl+alt", "[", "\x1b[", "\x1b[91;7u"},
		{"ctrl+alt", "\\", "\x1b\x1c", "\x1b[92;7u"},
		{"ctrl+alt", "]", "\x1b\x1d", "\x1b[93;7u"},
		{"ctrl+alt", "`", "\x1b`", "\x1b[96;7u"},
		{"shift+ctrl", "'", "", "\x1b[39;6u"},
		{"shift+ctrl", ",", "", "\x1b[44;6u"},
		{"shift+ctrl", "-", "", "\x1b[45;6u"},
		{"shift+ctrl", ".", "", "\x1b[46;6u"},
		{"shift+ctrl", "/", "", "\x1b[47;6u"},
		{"shift+ctrl", ";", "", "\x1b[59;6u"},
		{"shift+ctrl", "=", "", "\x1b[61;6u"},
		{"shift+ctrl", "[", "", "\x1b[91;6u"},
		{"shift+ctrl", "\\", "", "\x1b[92;6u"},
		{"shift+ctrl", "]", "", "\x1b[93;6u"},
		{"shift+ctrl", "`", "", "\x1b[96;6u"},
		{"shift+ctrl+alt", "'", "\x1b'", "\x1b[39;8u"},
		{"shift+ctrl+alt", ",", "\x1b,", "\x1b[44;8u"},
		{"shift+ctrl+alt", "-", "\x1b-", "\x1b[45;8u"},
		{"shift+ctrl+alt", ".", "\x1b.", "\x1b[46;8u"},
		{"shift+ctrl+alt", "/", "\x1b/", "\x1b[47;8u"},
		{"shift+ctrl+alt", ";", "\x1b;", "\x1b[59;8u"},
		{"shift+ctrl+alt", "=", "\x1b=", "\x1b[61;8u"},
		{"shift+ctrl+alt", "[", "\x1b[", "\x1b[91;8u"},
		{"shift+ctrl+alt", "\\", "\x1b\\", "\x1b[92;8u"},
		{"shift+ctrl+alt", "]", "\x1b]", "\x1b[93;8u"},
		{"shift+ctrl+alt", "`", "\x1b`", "\x1b[96;8u"},
		// Different from before #8: trex sent the US key and shift of a
		// shifted character, such as 1 for !, which is another key on other
		// layouts. Now programs get the character itself.
		{"ctrl", "!", "", "\x1b[33;5u"},
		{"ctrl", "\"", "", "\x1b[34;5u"},
		{"ctrl", "#", "", "\x1b[35;5u"},
		{"ctrl", "$", "", "\x1b[36;5u"},
		{"ctrl", "%", "", "\x1b[37;5u"},
		{"ctrl", "&", "", "\x1b[38;5u"},
		{"ctrl", "(", "", "\x1b[40;5u"},
		{"ctrl", ")", "", "\x1b[41;5u"},
		{"ctrl", "*", "", "\x1b[42;5u"},
		{"ctrl", "+", "", "\x1b[43;5u"},
		{"ctrl", ":", "", "\x1b[58;5u"},
		{"ctrl", "<", "", "\x1b[60;5u"},
		{"ctrl", ">", "", "\x1b[62;5u"},
		{"ctrl", "?", "", "\x1b[63;5u"},
		{"ctrl", "@", "", "\x1b[64;5u"},
		{"ctrl", "^", "", "\x1b[94;5u"},
		{"ctrl", "_", "", "\x1b[95;5u"},
		{"ctrl", "{", "", "\x1b[123;5u"},
		{"ctrl", "|", "", "\x1b[124;5u"},
		{"ctrl", "}", "", "\x1b[125;5u"},
		{"ctrl", "~", "", "\x1b[126;5u"},
		{"shift+ctrl", "!", "", "\x1b[33;6u"},
		{"shift+ctrl", "\"", "", "\x1b[34;6u"},
		{"shift+ctrl", "#", "", "\x1b[35;6u"},
		{"shift+ctrl", "$", "", "\x1b[36;6u"},
		{"shift+ctrl", "%", "", "\x1b[37;6u"},
		{"shift+ctrl", "&", "", "\x1b[38;6u"},
		{"shift+ctrl", "(", "", "\x1b[40;6u"},
		{"shift+ctrl", ")", "", "\x1b[41;6u"},
		{"shift+ctrl", "*", "", "\x1b[42;6u"},
		{"shift+ctrl", "+", "", "\x1b[43;6u"},
		{"shift+ctrl", ":", "", "\x1b[58;6u"},
		{"shift+ctrl", "<", "", "\x1b[60;6u"},
		{"shift+ctrl", ">", "", "\x1b[62;6u"},
		{"shift+ctrl", "?", "", "\x1b[63;6u"},
		{"shift+ctrl", "@", "", "\x1b[64;6u"},
		{"shift+ctrl", "^", "", "\x1b[94;6u"},
		{"shift+ctrl", "_", "", "\x1b[95;6u"},
		{"shift+ctrl", "{", "", "\x1b[123;6u"},
		{"shift+ctrl", "|", "", "\x1b[124;6u"},
		{"shift+ctrl", "}", "", "\x1b[125;6u"},
		{"shift+ctrl", "~", "", "\x1b[126;6u"},
		// Dropped: ctrl+alt on a shifted character reached programs as ESC
		// and the character, which runs another command, such as readline's
		// ESC < (start of history) or ESC # (comment out and submit the line).
		// Before #8 it was ESC and its US key, which trex cannot know on other
		// layouts, so trex sends nothing.
		{"ctrl+alt", "!", "", ""},
		{"ctrl+alt", "\"", "", ""},
		{"ctrl+alt", "#", "", ""},
		{"ctrl+alt", "$", "", ""},
		{"ctrl+alt", "%", "", ""},
		{"ctrl+alt", "&", "", ""},
		{"ctrl+alt", "(", "", ""},
		{"ctrl+alt", ")", "", ""},
		{"ctrl+alt", "*", "", ""},
		{"ctrl+alt", "+", "", ""},
		{"ctrl+alt", ":", "", ""},
		{"ctrl+alt", "<", "", ""},
		{"ctrl+alt", ">", "", ""},
		{"ctrl+alt", "?", "", ""},
		{"ctrl+alt", "@", "", ""},
		{"ctrl+alt", "^", "", ""},
		{"ctrl+alt", "_", "", ""},
		{"ctrl+alt", "{", "", ""},
		{"ctrl+alt", "|", "", ""},
		{"ctrl+alt", "}", "", ""},
		{"ctrl+alt", "~", "", ""},
		{"shift+ctrl+alt", "!", "", ""},
		{"shift+ctrl+alt", "\"", "", ""},
		{"shift+ctrl+alt", "#", "", ""},
		{"shift+ctrl+alt", "$", "", ""},
		{"shift+ctrl+alt", "%", "", ""},
		{"shift+ctrl+alt", "&", "", ""},
		{"shift+ctrl+alt", "(", "", ""},
		{"shift+ctrl+alt", ")", "", ""},
		{"shift+ctrl+alt", "*", "", ""},
		{"shift+ctrl+alt", "+", "", ""},
		{"shift+ctrl+alt", ":", "", ""},
		{"shift+ctrl+alt", "<", "", ""},
		{"shift+ctrl+alt", ">", "", ""},
		{"shift+ctrl+alt", "?", "", ""},
		{"shift+ctrl+alt", "@", "", ""},
		{"shift+ctrl+alt", "^", "", ""},
		{"shift+ctrl+alt", "_", "", ""},
		{"shift+ctrl+alt", "{", "", ""},
		{"shift+ctrl+alt", "|", "", ""},
		{"shift+ctrl+alt", "}", "", ""},
		{"shift+ctrl+alt", "~", "", ""},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := rexapi.Dial(ctx, rexapi.DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	mods := map[string]input.Mods{"ctrl": input.ModCtrl, "ctrl+alt": input.ModCtrl | input.ModAlt,
		"shift+ctrl": input.ModShift | input.ModCtrl, "shift+ctrl+alt": input.ModShift | input.ModCtrl | input.ModAlt}
	for _, kitty := range []bool{false, true} {
		setup := ""
		if kitty {
			setup = `printf '\033[>1u'; `
		}
		out := filepath.Join(t.TempDir(), "read")
		var created struct {
			SessionID string `json:"session_id"`
		}
		if err := c.Call(ctx, "session.create", map[string]any{
			"label": "trex-integration",
			"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
				"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c",
					setup + "stty raw -echo; timeout --foreground 5 cat > " + out + "; sleep 10"}},
			}}}},
		}, &created); err != nil {
			t.Fatal(err)
		}
		sid := created.SessionID
		defer c.Call(context.Background(), "session.destroy", map[string]any{"session_id": sid}, nil)
		if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		// Each chord, then Z, which tells the bytes of one chord from the next.
		for _, w := range want {
			for _, k := range []input.Key{{Rune: []rune(w.ch)[0], Mods: mods[w.mods]}, {Rune: 'Z'}} {
				ev, ok := rexinput.Key(k)
				if !ok {
					continue // trex sends nothing for it
				}
				if err := c.Call(ctx, "client.key", map[string]any{"session_id": sid, "key": ev}, nil); err != nil {
					t.Fatal(err)
				}
			}
		}
		var got []string
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if b, err := os.ReadFile(out); err == nil && strings.Count(string(b), "Z") == len(want) {
				got = strings.Split(string(b), "Z")
				break
			}
		}
		if got == nil {
			t.Fatalf("kitty %v: the program did not read every chord", kitty)
		}
		for i, w := range want {
			exp := w.legacy
			if kitty {
				exp = w.kitty
			}
			if got[i] != exp {
				t.Errorf("kitty %v: %s+%s: the program read %q, want %q", kitty, w.mods, w.ch, got[i], exp)
			}
		}
	}
}
