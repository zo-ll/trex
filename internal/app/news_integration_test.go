//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// The status line names a session that another client made while trex runs,
// when its program sends a notification. A click on the name goes there.
func TestNewsFromNewSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.laterCh = make(chan func())
	var out strings.Builder
	a.out = &out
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
	if out.Len() != 0 {
		t.Fatalf("trex wrote %q to the host terminal: the news goes only to the status line", out.String())
	}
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
