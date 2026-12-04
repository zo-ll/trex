//go:build integration

// Integration tests need a running personal Rex server:
//
//	rex server start
//	go test -tags integration ./rexapi
package rexapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// counterSession creates a throwaway session whose only block prints
// increasing numbers.
func counterSession(t *testing.T, ctx context.Context, c *Control) (sid, bid string) {
	t.Helper()
	return scriptSession(t, ctx, c, "i=0; while :; do echo n$i; i=$((i+1)); sleep 0.01; done")
}

// scriptSession creates a throwaway session whose only block runs script
// with sh directly, so no shell startup files run, and attaches c to it.
func scriptSession(t *testing.T, ctx context.Context, c *Control, script string) (sid, bid string) {
	t.Helper()
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	err := c.Call(ctx, "session.create", map[string]any{
		"label": "trex-integration",
		"initial_windows": []any{map[string]any{"layout": map[string]any{"block": map[string]any{
			"flavor":  "com.superlogical.terminal.shell",
			"options": map[string]any{"shell": "none", "command": []string{"/bin/sh", "-c", script}},
		}}}},
	}, &created)
	if err != nil {
		t.Fatal(err)
	}
	sid, bid = created.SessionID, created.InitialWindows[0].BlockIDs[0]
	t.Cleanup(func() {
		// The test may have closed or dropped c by now: use a new connection.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if c2, err := Dial(ctx, DefaultSocket(), "trex-test-cleanup", "0", ""); err == nil {
			if err := c2.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err == nil {
				if err := c2.Call(ctx, "session.destroy", map[string]any{"session_id": sid}, nil); err != nil {
					t.Logf("destroy test session: %v", err)
				}
			}
			c2.Close()
		}
	})
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	return sid, bid
}

func TestDialResumesClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	counterSession(t, ctx, c) // an attached client is kept after a drop
	if c.Token == "" {
		t.Fatal("no reconnect token in the welcome")
	}
	c.ws.CloseNow() // drop without a close frame

	c2, err := Dial(ctx, DefaultSocket(), "trex-test", "0", c.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if !c2.Resumed || c2.ClientID != c.ClientID {
		t.Fatalf("resumed=%v client %s, want resumed client %s", c2.Resumed, c2.ClientID, c.ClientID)
	}
}

// TestClipboardWritten is the specification of the clipboard_written block
// event, which the Rex API docs do not describe: a small copy carries its
// text, and a large one is read with ReadClipboard.
func TestClipboardWritten(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := scriptSession(t, ctx, c, `sleep 0.5; printf '\033]52;c;aGk=\a'; `+
		`printf '\033]52;c;%s\a' $(head -c 200000 /dev/zero | tr '\0' x | base64 -w0); sleep 10`)
	var got []Clipboard
	for len(got) < 2 {
		select {
		case ev := <-c.Events:
			var be BlockEvent
			if ev.Type != "block_event" || ev.SessionID != sid || json.Unmarshal(ev.Payload, &be) != nil ||
				be.BlockID != bid || be.Creator != TerminalCreator || be.Name != "clipboard_written" {
				continue
			}
			var cb Clipboard
			if err := json.Unmarshal(be.Payload, &cb); err != nil {
				t.Fatal(err)
			}
			got = append(got, cb)
		case <-ctx.Done():
			t.Fatalf("got %d clipboard events, want 2", len(got))
		}
	}
	if got[0].Text == nil || *got[0].Text != "hi" {
		t.Fatalf("small copy: %+v", got[0])
	}
	if got[1].Text != nil || got[1].Bytes != 200000 {
		t.Fatalf("large copy: text=%v bytes=%d", got[1].Text != nil, got[1].Bytes)
	}
	text, err := c.ReadClipboard(ctx, sid, bid, got[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if text != strings.Repeat("x", 200000) {
		t.Fatalf("read %d bytes", len(text))
	}
}
