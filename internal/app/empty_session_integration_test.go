//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/session"
)

// The user switches to a session that has no windows, such as one whose last
// pane closed. trex opens a window in it and stays there.
func TestSwitchToSessionWithNoWindows(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	var empty struct {
		SessionID string `json:"session_id"`
	}
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "empty"}, &empty); err != nil {
		t.Fatal(err)
	}
	a.switchSession(empty.SessionID)
	select {
	case f := <-a.laterCh:
		f()
	case <-time.After(10 * time.Second):
		t.Fatal("no answer to the switch")
	}
	if a.sid != empty.SessionID || a.ended != "" || len(a.view.Windows) != 1 || len(a.layout) != 1 {
		t.Fatalf("trex shows session %s with %d windows and %d panes, notice %q", a.sid, len(a.view.Windows), len(a.layout), a.msg)
	}
}

// trex comes to a session that loses its windows. It goes back to the other
// session, and the panes there show new output again (#46).
func TestBackFromSessionWithNoWindows(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	a.sendHook = nil // real streams and requests
	a.dataCh = make(chan paneMsg, 256)
	printer := map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
		"options": map[string]any{"shell": "none", "command": []string{"sh", "-c", "while :; do date +%s%N; sleep 0.1; done"}}}}
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "printer",
		"initial_windows": []any{map[string]any{"layout": printer}}}, &created); err != nil {
		t.Fatal(err)
	}
	shown, block := created.SessionID, created.InitialWindows[0].BlockIDs[0]
	var empty struct {
		SessionID string `json:"session_id"`
	}
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "empty"}, &empty); err != nil {
		t.Fatal(err)
	}

	fresh := false // output came for the pane that trex has now
	run := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(10 * time.Second); !done(); {
			select {
			case f := <-a.laterCh:
				f()
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case m := <-a.dataCh:
				a.handlePane(m)
				if p := a.panes[m.blockID]; m.blockID == block && m.data != nil && p != nil && p.Worker == m.worker {
					fresh = true
				}
			case <-time.After(10 * time.Millisecond):
			case <-deadline:
				t.Fatalf("%s: timeout, notice %q", what, a.msg)
			}
		}
	}

	first := a.sid
	a.switchSession(shown)
	run("the printer shows output", func() bool { return a.sid == shown && fresh })
	// The printer is then the only session with windows, so trex goes back to it.
	for _, m := range []string{"session.attach", "session.destroy"} {
		if err := a.c.Call(a.ctx, m, map[string]any{"session_id": first}, nil); err != nil {
			t.Fatal(err)
		}
	}
	v, err := session.Attach(a.ctx, a.c, empty.SessionID) // switchSession would open a window
	if err != nil {
		t.Fatal(err)
	}
	a.enterSession(empty.SessionID, v)
	run("trex leaves the empty session", func() bool { return a.sid == empty.SessionID })
	run("trex goes back", func() bool { return a.sid == shown && a.view != nil && len(a.view.Windows) == 1 })
	fresh = false
	run("the printer shows output again", func() bool { return fresh })
}
