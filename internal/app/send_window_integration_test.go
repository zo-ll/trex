//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// window.send moves a window to another session, and follows only the last one.
func TestSendWindow(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh, a.viewCh = make(chan func()), make(chan *rexapi.View, 4)
	run := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(10 * time.Second); !done(); {
			select {
			case f := <-a.laterCh:
				f()
			case v := <-a.viewCh:
				a.gotView(v)
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case <-time.After(10 * time.Millisecond):
			case <-deadline:
				t.Fatalf("%s: timeout, notice %q", what, a.msg)
			}
		}
	}
	other, err := rexapi.Dial(a.ctx, s.sock, "other", "0", "") // looks at all sessions
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	call := func(method string, args map[string]any, out any) {
		t.Helper()
		if err := other.Call(a.ctx, method, args, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	windows := func(sid string) (ids []string) {
		t.Helper()
		var v rexapi.View
		call("session.attach", map[string]any{"session_id": sid}, nil)
		call("session.view", map[string]any{"session_id": sid}, &v)
		for _, w := range v.Windows {
			ids = append(ids, w.WindowID)
		}
		return ids
	}
	send := func(label string) {
		t.Helper()
		a.sendWindow()
		run("picker", func() bool { return a.modal != nil })
		typeKeys(a, label)
		a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
	}

	first := a.sid
	call("session.attach", map[string]any{"session_id": first}, nil)
	call("session.set_label", map[string]any{"session_id": first, "label": "first"}, nil)
	a.sendWindow()
	run("no other session", func() bool { return a.msg == "there is no other session" })

	var created struct {
		SessionID string `json:"session_id"`
	}
	// Another session comes first in the list: trex must not go there.
	call("session.create", map[string]any{"label": "decoy", "initial_windows": []any{map[string]any{"layout": s.pane}}}, &created)
	call("session.create", map[string]any{"label": "second", "initial_windows": []any{map[string]any{"layout": s.pane}}}, &created)
	second := created.SessionID
	s.newWindow()
	one, two := a.view.Windows[0].WindowID, a.view.ActiveWindowID

	// The user goes to the first window, and trex has no new view yet.
	call("session.set_window_label", map[string]any{"session_id": first, "window_id": one, "label": "one"}, nil)
	run("the label", func() bool { return a.view.Window(one).Label == "one" })
	a.send("session.focus_window", map[string]any{"window_id": one})
	a.sendWindow()
	run("picker for the new window", func() bool { return a.modal != nil })
	if got := a.modal.w.(*widget.Picker).Title; got != "Send window one to" {
		t.Errorf("the title is %q, but the first window is active", got)
	}
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEscape}})
	a.send("session.focus_window", map[string]any{"window_id": two})
	run("the second window", func() bool { return a.view.ActiveWindowID == two })

	send("second")
	run("the window leaves", func() bool { return len(a.view.Windows) == 1 })
	if got := windows(second); a.sid != first || a.view.ActiveWindowID != one || len(got) != 2 || got[1] != two {
		t.Fatalf("trex shows %s with %s, and the other session has %v", a.sid, a.view.ActiveWindowID, got)
	}

	stale := testPane(t, "")
	block := a.focusedBlock()
	a.panes[block] = stale
	send("second")
	run("trex follows the last window", func() bool { return a.sid == second && a.view.ActiveWindowID == one })
	if got := windows(first); len(got) != 0 || a.ended != "" {
		t.Fatalf("the old session has %v, ended is %q", got, a.ended)
	}

	if a.panes[block] == stale {
		t.Error("trex keeps a pane whose stream ended with the move")
	}

	// Another client takes the last window first.
	a.sendWindow()
	run("picker", func() bool { return a.modal != nil })
	for _, w := range a.view.Windows {
		if w.WindowID != one {
			call("session.close_window", map[string]any{"session_id": second, "window_id": w.WindowID}, nil)
		}
	}
	run("one window", func() bool { return len(a.view.Windows) == 1 })
	call("session.transfer_window", map[string]any{"session_id": second, "window_id": one, "to_session_id": first}, nil)
	typeKeys(a, "first") // before trex knows
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
	run("trex leaves the empty session", func() bool { return a.sid != second && len(a.view.Windows) > 0 })
	call("session.transfer_window", map[string]any{"session_id": first, "window_id": one, "to_session_id": second}, nil)
	a.switchSession(second)
	run("back in the second session", func() bool { return a.sid == second && a.view.ActiveWindowID == one })
	s.newWindow()
	a.send("session.focus_window", map[string]any{"window_id": one})

	// Back to the session that is empty now.
	send("first")
	run("the window goes back", func() bool { return len(a.view.Windows) == 1 })
	if got := windows(first); a.sid != second || len(got) != 1 || got[0] != one {
		t.Errorf("trex shows %s, and the first session has %v", a.sid, got)
	}
}
