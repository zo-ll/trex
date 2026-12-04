//go:build integration

package main

import (
	"context"
	"regexp"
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
