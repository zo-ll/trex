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

// trex ends without an error when its session ends, also after it gave the
// terminal back: a panic there comes after the last line that it shows. The
// test runs itself in a pane, where it is trex.
func TestExitsCleanly(t *testing.T) {
	if sock := os.Getenv("TREX_TEST_EXIT"); sock != "" {
		if err := Run(sock, "viewed"); err != nil {
			t.Fatal(err)
		}
		return
	}
	s := newStackServer(t)
	a := s.a
	call := func(method string, args map[string]any, out any) {
		t.Helper()
		if err := a.c.Call(a.ctx, method, args, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	var made struct {
		BlockIDs []string `json:"block_ids"`
	}
	call("session.new_window", map[string]any{"session_id": a.sid, "layout": map[string]any{"block": map[string]any{
		"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none",
			"env":     map[string]any{"TREX_TEST_EXIT": s.sock},
			"command": []string{"/bin/sh", "-c", `"$0" -test.run '^TestExitsCleanly$'; echo "status=$?."; exec sleep 60`, os.Args[0]}}}}}, &made)
	var screen struct {
		Content string `json:"content"`
	}
	waitFor := func(want string) {
		t.Helper()
		for range 100 {
			call(rexapi.TerminalCreator+".format", map[string]any{"session_id": a.sid, "block_id": made.BlockIDs[0], "args": map[string]any{}}, &screen)
			if strings.Contains(strings.ReplaceAll(screen.Content, "\n", ""), want) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("the pane does not show %q:\n%s", want, screen.Content)
	}
	waitFor("viewed │")
	id, err := labeled(a.ctx, a.c, "viewed")
	if err != nil || id == "" {
		t.Fatalf("session viewed: %q, %v", id, err)
	}
	call("session.attach", map[string]any{"session_id": id}, nil)
	call("session.destroy", map[string]any{"session_id": id}, nil)
	waitFor("status=")
	if !strings.Contains(screen.Content, "status=0.") {
		t.Errorf("trex did not end cleanly:\n%s", screen.Content)
	}
}
