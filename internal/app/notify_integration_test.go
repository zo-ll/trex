//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// A program in a session that trex does not show asks for a notification, and
// trex sends exactly one, with the place of the program. When another trex
// shows that session, and the pane is in sight there, trex sends none. When an
// older trex shows it, that trex notifies, and this one sends none (#73).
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
	// make creates a session with windows: an agent that notifies with text,
	// after a quiet one if hidden.
	make := func(label, text string, hidden bool) string {
		t.Helper()
		var created struct {
			SessionID      string `json:"session_id"`
			InitialWindows []struct {
				WindowID string `json:"window_id"`
			} `json:"initial_windows"`
		}
		script := `sleep 1; printf '\033]9;` + text + `\033\\'; sleep 60`
		agent := map[string]any{"window_label": "agent", "layout": map[string]any{"block": map[string]any{
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sh", "-c", script}},
		}}}
		windows := []any{agent}
		if hidden {
			quiet := map[string]any{"window_label": "front", "layout": map[string]any{"block": map[string]any{
				"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sleep", "60"}},
			}}}
			windows = []any{quiet, agent}
		}
		if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": label, "initial_windows": windows}, &created); err != nil {
			t.Fatal(err)
		}
		// The last new window is active: make the quiet one active.
		if hidden {
			if err := a.c.Call(a.ctx, "session.focus_window", map[string]any{"session_id": created.SessionID,
				"window_id": created.InitialWindows[0].WindowID}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return created.SessionID
	}
	create := func(label, text string) string { return make(label, text, false) }
	createHidden := func(label, text string) string { return make(label, text, true) }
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

	a.usedAt = time.Now() // the user uses this trex: it wins each election

	// A trex of this version shows the next session, and the pane is in sight
	// there.
	out.Reset()
	newer := fakeTrex(t, s.sock, true)
	sid := create("watched", "unseen")
	if err := newer.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	run(3 * time.Second)
	if got := out.String(); got != "" {
		t.Fatalf("a pane in sight in another trex: got %q", got)
	}

	// An older trex shows a session, and the pane is out of sight there: the
	// older trex notifies itself, so this one must not.
	older := fakeTrex(t, s.sock, false)
	sid = createHidden("old", "twice")
	if err := older.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	run(3 * time.Second)
	if got := out.String(); got != "" {
		t.Fatalf("a session of an older trex: got %q", got)
	}

	// The same with a trex of this version: it can lose the election.
	sid = createHidden("new", "once")
	if err := newer.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	run(3 * time.Second)
	if want := "\x1b]777;notify;new 2:agent;once\x1b\\"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}

	// Two notifications of other sessions come together, and the limit has
	// one place. The first is in sight in another trex, so it takes no place:
	// the second must arrive. The panes wait for the same clock time.
	out.Reset()
	a.notices = nil
	for i := range noticeLimit - 1 {
		a.notices.allow(fmt.Sprint("block:full", i), true, "x", time.Now())
	}
	at := time.Now().Add(1500 * time.Millisecond).UnixNano()
	at2 := at + int64(2*time.Millisecond)
	timed := func(label string, when int64, text string, hidden bool) string {
		t.Helper()
		script := fmt.Sprintf(`while [ "$(date +%%s%%N)" -lt %d ]; do :; done; printf '\033]9;%s\033\\'; sleep 60`, when, text)
		agent := map[string]any{"window_label": "agent", "layout": map[string]any{"block": map[string]any{
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sh", "-c", script}},
		}}}
		quiet := map[string]any{"window_label": "front", "layout": map[string]any{"block": map[string]any{
			"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sleep", "60"}},
		}}}
		windows := []any{agent}
		if hidden {
			windows = []any{quiet, agent}
		}
		var created struct {
			SessionID      string `json:"session_id"`
			InitialWindows []struct {
				WindowID string `json:"window_id"`
			} `json:"initial_windows"`
		}
		if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": label, "initial_windows": windows}, &created); err != nil {
			t.Fatal(err)
		}
		if hidden {
			if err := a.c.Call(a.ctx, "session.focus_window", map[string]any{"session_id": created.SessionID,
				"window_id": created.InitialWindows[0].WindowID}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return created.SessionID
	}
	sid = timed("seen", at, "in sight", false)
	if err := newer.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		t.Fatal(err)
	}
	timed("last", at2, "place", true)
	run(3 * time.Second)
	if want := "\x1b]777;notify;last 2:agent;place\x1b\\"; out.String() != want {
		t.Fatalf("a place of the limit: got %q, want %q", out.String(), want)
	}
	a.notices = nil

	// An older trex shows the session of this trex too. It sends for a pane out
	// of sight, and it does not know of the other trex clients: so this trex
	// refuses the election, and stays silent though the user used it last.
	if err := older.Call(a.ctx, "session.attach", map[string]any{"session_id": a.sid}, nil); err != nil {
		t.Fatal(err)
	}
	decl := []map[string]any{{"name": idleAction, "kind": "client", "title": "idle"},
		{"name": serverIdleAction, "kind": "client", "title": "idle"}}
	if err := a.c.Call(a.ctx, "client.keymap", map[string]any{"actions": decl}, nil); err != nil {
		t.Fatal(err)
	}
	hook := a.sendHook // it does not send replies
	var reply map[string]any
	a.sendHook = func(method string, args map[string]any) {
		if method == "client.reply" {
			reply = args
		}
		hook(method, args)
	}
	go older.Call(a.ctx, "client.perform", map[string]any{"client_id": a.c.ClientID, "action": idleAction,
		"session_id": a.sid, "timeout_ms": 2000}, nil)
	run(time.Second)
	a.sendHook = hook
	if reply == nil || reply["error"] == nil {
		t.Fatalf("the election of an older trex: this trex answered %v", reply)
	}
	var v rexapi.View
	if err := a.c.Call(a.ctx, "session.view", map[string]any{"session_id": a.sid}, &v); err != nil {
		t.Fatal(err)
	}
	script := `sleep 1; printf '\033]9;older\033\\'; sleep 60`
	if err := a.c.Call(a.ctx, "session.new_window", map[string]any{"session_id": a.sid, "layout": map[string]any{"block": map[string]any{
		"flavor": session.ShellFlavor, "options": map[string]any{"shell": "none", "command": []string{"sh", "-c", script}},
	}}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.c.Call(a.ctx, "session.focus_window", map[string]any{"session_id": a.sid, "window_id": v.ActiveWindowID}, nil); err != nil {
		t.Fatal(err)
	}
	s.settle() // this trex knows the new window
	out.Reset()
	run(3 * time.Second)
	if got := out.String(); got != "" {
		t.Fatalf("an older trex shows this session: got %q", got)
	}
	if err := older.Call(a.ctx, "session.detach", map[string]any{"session_id": a.sid}, nil); err != nil {
		t.Fatal(err)
	}

	// In a pane of the server, this trex leaves the notification to the other
	// trex clients, though the user used it last: its own would go to its pane.
	a.inPane = true
	out.Reset()
	create("inpane", "lost")
	run(3 * time.Second)
	if got := out.String(); got != "" {
		t.Fatalf("a trex in a pane: got %q", got)
	}
}

// fakeTrex is a client with the name of trex that answers that it was never
// used. As this version, it declares serverIdleAction. As an older trex, it
// declares only idleAction, so the server refuses serverIdleAction.
func fakeTrex(t *testing.T, sock string, current bool) *rexapi.Control {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	c, err := rexapi.Dial(ctx, sock, "trex", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); c.Close() })
	decl := []map[string]any{{"name": idleAction, "kind": "client", "title": "idle"}}
	if current {
		decl = append(decl, map[string]any{"name": serverIdleAction, "kind": "client", "title": "idle"})
	}
	if err := c.Call(ctx, "client.keymap", map[string]any{"actions": decl}, nil); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			select {
			case ev := <-c.Events:
				var r rexapi.PerformRequest
				if ev.Type == "client_perform_requested" && json.Unmarshal(ev.Payload, &r) == nil {
					c.Send(ctx, "client.reply", map[string]any{"call_id": r.CallID, "result": -1})
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return c
}

// The status line names a session that another client made while trex runs,
// when its program sends a notification. A click on the name goes there.
func TestNewsFromNewSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	a.out = &strings.Builder{}
	a.c.SetFilter(hasRoutes)
	if err := session.WatchAll(a.ctx, a.c); err != nil {
		t.Fatal(err)
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "jobs", "initial_windows": []any{map[string]any{
		"window_label": "job", "layout": map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
			"options": map[string]any{"shell": "none", "command": []string{"sh", "-c", `sleep 1; printf '\033]9;done\033\\'; sleep 60`}}}}}}}, &created)
	if err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		end := time.After(10 * time.Second)
		for !ok() {
			select {
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case then := <-a.laterCh:
				then()
			case <-a.dataCh:
			case v := <-a.viewCh:
				a.gotView(v)
			case <-end:
				t.Fatalf("not in time: %s", what)
			}
		}
	}
	until("the news", func() bool { return strings.Contains(statusLine(a, 100), "● jobs") })
	// The notification goes along when another client moves the window.
	var v rexapi.View
	if err := a.c.Call(a.ctx, "session.view", map[string]any{"session_id": created.SessionID}, &v); err != nil {
		t.Fatal(err)
	}
	var dest struct {
		SessionID string `json:"session_id"`
	}
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "dest", "initial_windows": []any{map[string]any{"layout": s.pane}}}, &dest); err != nil {
		t.Fatal(err)
	}
	// A session that loses its last window ends, so it gets another one first.
	for _, r := range []struct {
		method string
		req    map[string]any
	}{
		{"session.new_window", map[string]any{"session_id": created.SessionID, "layout": s.pane}},
		{"session.transfer_window", map[string]any{"session_id": created.SessionID, "to_session_id": dest.SessionID, "window_id": v.Windows[0].WindowID}},
	} {
		if err := a.c.Call(a.ctx, r.method, r.req, nil); err != nil {
			t.Fatal(r.method, err)
		}
	}
	until("the news in the other session", func() bool { return strings.Contains(statusLine(a, 100), "● dest") })
	created.SessionID = dest.SessionID
	spot := a.barSpots[0] // the line draws its right end first
	if !a.clickBar(spot.from, spot.y) {
		t.Fatal("no news at its place")
	}
	until("the switch", func() bool { return a.sid == created.SessionID })
}
