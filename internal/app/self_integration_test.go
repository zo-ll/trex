//go:build integration

package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// trex in a pane does not show the session of that pane. The test runs itself in
// the pane, where it is trex.
func TestDoesNotShowItself(t *testing.T) {
	if sock := os.Getenv("TREX_TEST_SELF"); sock != "" {
		t.Fatal(Run(sock, ""))
	}
	s := newStackServer(t)
	a := s.a
	var made struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := a.c.Call(a.ctx, "session.new_window", map[string]any{"session_id": a.sid, "layout": map[string]any{"block": map[string]any{
		"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none",
			"env":     map[string]any{"TREX_TEST_SELF": s.sock},
			"command": []string{"/bin/sh", "-c", `"$0" -test.run '^TestDoesNotShowItself$'; exec sleep 60`, os.Args[0]}}}}}, &made); err != nil {
		t.Fatal(err)
	}
	block := made.BlockIDs[0]
	var screen struct {
		Content string `json:"content"`
	}
	for range 50 {
		if err := a.c.Call(a.ctx, rexapi.TerminalCreator+".format",
			map[string]any{"session_id": a.sid, "block_id": block, "args": map[string]any{}}, &screen); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ReplaceAll(screen.Content, "\n", ""), session.ErrSelf.Error()) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(strings.ReplaceAll(screen.Content, "\n", ""), session.ErrSelf.Error()) {
		t.Fatalf("the pane shows %q", screen.Content)
	}

	// This test has the REX_BLOCK of the pane, but not its terminal.
	t.Setenv("REX_BLOCK", block)
	if _, err := session.Attach(a.ctx, a.c, a.sid); err != nil {
		t.Errorf("another terminal: %v", err)
	}
}
