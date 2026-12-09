//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
)

// The user destroys another session than the one that trex shows, and then the
// one that it shows. An undo brings a session back.
func TestDestroyPickedSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	create := func(label string) string {
		t.Helper()
		var created struct {
			SessionID string `json:"session_id"`
		}
		if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": label,
			"initial_windows": []any{map[string]any{"layout": s.pane}}}, &created); err != nil {
			t.Fatal(err)
		}
		return created.SessionID
	}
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
	runs := func(label string) bool {
		t.Helper()
		id, err := labeled(a.ctx, a.c, label)
		if err != nil {
			t.Fatal(err)
		}
		return id != ""
	}
	destroy := func(label, answer string) {
		t.Helper()
		a.destroySession()
		run("picker", func() bool { return a.modal != nil })
		typeKeys(a, label)
		a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
		if a.modal == nil {
			t.Fatal("no question")
		}
		typeKeys(a, answer)
	}

	shown := a.sid
	if err := a.c.Call(a.ctx, "session.set_label", map[string]any{"session_id": shown, "label": "shown"}, nil); err != nil {
		t.Fatal(err)
	}
	other := create("other")

	destroy("other", "n")
	if !runs("other") {
		t.Fatal("no destroyed the session")
	}
	destroy("other", "y")
	run("destroy another session", func() bool { return !runs("other") })
	if a.sid != shown || !runs("shown") {
		t.Fatal("trex left its own session")
	}
	var undo struct {
		SessionID string `json:"session_id"`
	}
	if err := a.c.Call(a.ctx, "client.undo_close", map[string]any{}, &undo); err != nil || undo.SessionID != other {
		t.Fatalf("the undo brought back %q: %v", undo.SessionID, err)
	}

	// Two sessions have one label: the question has the end of the ID, before
	// the label, which can be too long for the terminal.
	twin := create("other")
	destroy(twin[len(twin)-6:], "")
	if q := a.modal.w.(*widget.Confirm).Question; !strings.Contains(q, twin[len(twin)-6:]+" other") {
		t.Errorf("the question is %q", q)
	}
	typeKeys(a, "y")
	run("destroy the twin", func() bool {
		id, err := labeled(a.ctx, a.c, "other")
		return err == nil && id == other
	})

	destroy("shown", "y")
	run("destroy the shown session", func() bool { return a.sid == other })
	if runs("shown") {
		t.Error("the shown session still runs")
	}
}

// A new session without a name gets the lowest free number from 0.
func TestNewSessionGetsNumber(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	for _, want := range []string{"0", "1"} {
		old := a.sid
		a.newSession()
		if a.modal == nil {
			t.Fatal("no prompt")
		}
		a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
		for deadline := time.After(10 * time.Second); a.sid == old; {
			select {
			case f := <-a.laterCh:
				f()
			case <-deadline:
				t.Fatalf("no new session, notice %q", a.msg)
			}
		}
		if id, err := labeled(a.ctx, a.c, want); err != nil || id != a.sid {
			t.Fatalf("the new session is not %q: %q, %v", want, id, err)
		}
	}
}
