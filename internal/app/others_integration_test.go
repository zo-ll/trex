//go:build integration

package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/session"
)

// A program in another session waits for the user. The session picker marks
// that session with ?, and pane.focus_waiting goes to that pane (#73).
func TestWaitingInOtherSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	a.c.SetFilter(hasRoutes)
	if err := session.WatchAll(a.ctx, a.c); err != nil {
		t.Fatal(err)
	}
	quiet := map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
		"options": map[string]any{"shell": "none", "command": []string{"sleep", "60"}}}}
	waits := map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
		"options": map[string]any{"shell": "none", "command": []string{"sh", "-c",
			`printf '\033]7501;id=q:state=blocked:kind=question\033\\'; sleep 60`}}}}
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			WindowID string   `json:"window_id"`
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	// The pane that waits is in the second window. The last new window is
	// active, so trex makes the first one active.
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "other", "initial_windows": []any{
		map[string]any{"layout": quiet}, map[string]any{"layout": waits}}}, &created); err != nil {
		t.Fatal(err)
	}
	other, block := created.SessionID, created.InitialWindows[1].BlockIDs[0]
	if err := a.c.Call(a.ctx, "session.focus_window", map[string]any{"session_id": other,
		"window_id": created.InitialWindows[0].WindowID}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // the program reports its status

	run := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(10 * time.Second); !done(); {
			select {
			case f := <-a.laterCh:
				f()
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case <-time.After(10 * time.Millisecond):
			case <-deadline:
				t.Fatalf("%s: timeout, notice %q", what, a.msg)
			}
		}
	}

	a.pickSession()
	run("picker", func() bool { return a.modal != nil })
	items := a.modal.w.(*widget.Picker).Items
	if !slices.ContainsFunc(items, func(s string) bool { return strings.HasSuffix(s, "other  ? question") }) {
		t.Fatalf("items %q", items)
	}
	a.modal = nil

	// trex reads the view of the new session from the server, so the focus
	// is there, not only in trex.
	a.goToWaiting()
	run("switch", func() bool { return a.sid == other && a.view != nil && a.focusedBlock() == block })
	if !strings.HasSuffix(a.msg, " asks a question") {
		t.Errorf("notice %q", a.msg)
	}
}
