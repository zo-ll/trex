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
		t.Fatal(Run(sock, os.Getenv("TREX_TEST_LABEL")))
	}
	s := newStackServer(t)
	a := s.a
	call := func(method string, args map[string]any, out any) {
		t.Helper()
		if err := a.c.Call(a.ctx, method, args, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	// start runs trex in a new pane of the session, for the session label.
	start := func(label string) string {
		t.Helper()
		var made struct {
			BlockIDs []string `json:"block_ids"`
		}
		call("session.new_window", map[string]any{"session_id": a.sid, "layout": map[string]any{"block": map[string]any{
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none",
				"env":     map[string]any{"TREX_TEST_SELF": s.sock, "TREX_TEST_LABEL": label},
				"command": []string{"/bin/sh", "-c", `"$0" -test.run '^TestDoesNotShowItself$'; exec sleep 60`, os.Args[0]}}}}}, &made)
		return made.BlockIDs[0]
	}
	shows := func(block, want string) {
		t.Helper()
		var screen struct {
			Content string `json:"content"`
		}
		for range 50 {
			call(rexapi.TerminalCreator+".format", map[string]any{"session_id": a.sid, "block_id": block, "args": map[string]any{}}, &screen)
			if strings.Contains(strings.ReplaceAll(screen.Content, "\n", ""), want) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the pane shows %q, want %q", screen.Content, want)
	}
	viewed := func() string {
		t.Helper()
		id, err := labeled(a.ctx, a.c, "viewed")
		if err != nil || id == "" {
			t.Fatalf("session viewed: %q, %v", id, err)
		}
		return id
	}
	self := session.ErrSelf.Error()

	block := start("")
	shows(block, "attach: "+self)

	// The session that it shows ends, and only that of its pane is left.
	block = start("viewed")
	shows(block, "viewed  1 ")
	id := viewed()
	call("session.attach", map[string]any{"session_id": id}, nil)
	call("session.destroy", map[string]any{"session_id": id}, nil)
	shows(block, "[session closed; "+self+"]")

	// The same while its pane is closed. An undo then brings the pane back.
	block = start("viewed")
	shows(block, "viewed  1 ")
	call("block.close", undoable(map[string]any{"session_id": a.sid, "block_id": block}), nil)
	id = viewed()
	call("session.attach", map[string]any{"session_id": id}, nil)
	call("session.destroy", map[string]any{"session_id": id}, nil)
	time.Sleep(time.Second) // trex enters the session without its pane
	call("client.undo_close", map[string]any{}, nil)
	shows(block, "["+self+"]")

	// This test has the REX_BLOCK of the pane, but not its terminal.
	t.Setenv("REX_BLOCK", block)
	if _, err := session.Attach(a.ctx, a.c, a.sid); err != nil {
		t.Errorf("another terminal: %v", err)
	}
}
