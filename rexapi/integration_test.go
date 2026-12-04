//go:build integration

// Integration tests need a running personal Rex server:
//
//	rex server start
//	go test -tags integration ./rexapi
package rexapi

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// counterSession creates a throwaway session whose only block prints
// increasing numbers. It runs sh directly, so no shell startup files run.
func counterSession(t *testing.T, ctx context.Context, c *Control) (sid, bid string) {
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
			"flavor": "com.superlogical.terminal.shell",
			"options": map[string]any{"shell": "none", "command": []string{
				"/bin/sh", "-c", "i=0; while :; do echo n$i; i=$((i+1)); sleep 0.01; done",
			}},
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

func TestStreamResumeLosesNoBytes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := counterSession(t, ctx, c)

	var tk struct{ Ticket string }
	if err := c.Call(ctx, "data.connect", map[string]any{
		"session_id": sid, "block_id": bid, "data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1",
	}, &tk); err != nil {
		t.Fatal(err)
	}
	s, err := c.OpenTerminal(ctx, tk.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nonce := s.Nonce

	var all []byte
	read := func(until int) {
		for bytes.Count(all, []byte("\r\n")) < until {
			b, err := s.Read(ctx)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			all = append(all, b...)
		}
	}
	read(20)
	// Resume closes the WebSocket without a close frame, as a dropped
	// connection would, then continues on a new one.
	if err := s.Resume(ctx); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if s.Nonce != nonce {
		t.Fatalf("nonce changed on resume: %d != %d", s.Nonce, nonce)
	}
	time.Sleep(300 * time.Millisecond) // let output pile up on the server
	read(80)

	// The counter lines must be consecutive: none lost, none repeated.
	nums := regexp.MustCompile(`n(\d+)\r\n`).FindAllSubmatch(all, -1)
	if len(nums) < 60 {
		t.Fatalf("only %d counter lines", len(nums))
	}
	for i := 1; i < len(nums); i++ {
		a, _ := strconv.Atoi(string(nums[i-1][1]))
		b, _ := strconv.Atoi(string(nums[i][1]))
		if b != a+1 {
			t.Fatalf("gap or repeat across resume: n%d then n%d", a, b)
		}
	}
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

// Close from another goroutine while Resume runs, as trex does when a pane
// leaves the view during a reconnect. Run with -race.
func TestCloseDuringResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, DefaultSocket(), "trex-test", "0", "")
	if err != nil {
		t.Skipf("no server: %v", err)
	}
	defer c.Close()
	sid, bid := counterSession(t, ctx, c)

	var tk struct{ Ticket string }
	if err := c.Call(ctx, "data.connect", map[string]any{
		"session_id": sid, "block_id": bid, "data_ref_id": "terminal", "subprotocol": "rex.data.terminal.v1",
	}, &tk); err != nil {
		t.Fatal(err)
	}
	s, err := c.OpenTerminal(ctx, tk.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		// Resume in a loop. The server may reject some of these RESUMEs
		// (0x03); only Close may end the loop.
		for ctx.Err() == nil {
			if err := s.Resume(ctx); errors.Is(err, ErrStreamClosed) {
				done <- err
				return
			}
		}
		done <- ctx.Err()
	}()
	time.Sleep(200 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Logf("close: %v", err) // the socket may be mid-replacement
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrStreamClosed) {
			t.Fatalf("Resume after Close: %v, want ErrStreamClosed", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Resume kept running after Close")
	}
}
