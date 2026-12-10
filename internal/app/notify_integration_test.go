//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// A program in a session that trex does not show asks for a notification, and
// trex sends exactly one, with the place of the program. When another trex
// shows that session, and the pane is in sight there, trex sends none (#73).
func TestNotifyFromOtherSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	a.notifyOthers = true
	var out strings.Builder
	a.out = &out
	a.c.SetFilter(hasRoutes)
	if err := session.WatchAll(a.ctx, a.c); err != nil {
		t.Fatal(err)
	}
	create := func(label, text string) string {
		t.Helper()
		var created struct {
			SessionID string `json:"session_id"`
		}
		script := `sleep 1; printf '\033]9;` + text + `\033\\'; sleep 60`
		if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": label,
			"initial_windows": []any{map[string]any{"window_label": "agent", "layout": map[string]any{"block": map[string]any{
				"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sh", "-c", script}},
			}}}}}, &created); err != nil {
			t.Fatal(err)
		}
		return created.SessionID
	}
	run := func(d time.Duration) {
		t.Helper()
		for deadline := time.After(d); ; {
			select {
			case f := <-a.laterCh:
				f()
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case <-deadline:
				return
			}
		}
	}

	create("other", "hello")
	run(3 * time.Second)
	want := "\x1b]777;notify;other 1:agent;hello\x1b\\"
	if got := out.String(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Another trex shows the next session. Its client only has the name.
	out.Reset()
	other, err := rexapi.Dial(a.ctx, s.sock, "trex", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	sid := create("watched", "unseen")
	if err := other.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	run(3 * time.Second)
	if got := out.String(); got != "" {
		t.Fatalf("a pane in sight in another trex: got %q", got)
	}
}
