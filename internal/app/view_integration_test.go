//go:build integration

package app

import (
	"reflect"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// trex reads the view once for a change, and not for each event about it, and
// has the newest view in the end.
func TestReadViewForNewRevision(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.viewCh = make(chan *rexapi.View, 4)
	other, err := rexapi.Dial(a.ctx, s.sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Call(a.ctx, "session.attach", map[string]any{"session_id": a.sid}, nil); err != nil {
		t.Fatal(err)
	}
	a.sendHook = func(string, map[string]any) {} // only the test changes the session
	events, reads := 0, 0
	run := func() {
		for {
			select {
			case ev := <-a.c.Events:
				events++
				a.handleEvent(ev)
			case v := <-a.viewCh:
				reads++
				a.gotView(v)
			case <-time.After(300 * time.Millisecond):
				return
			}
		}
	}
	run()
	block, window := s.panes(0)[0], a.view.Windows[0].WindowID
	step := func(name string, most int, do func()) {
		t.Helper()
		events, reads = 0, 0
		do()
		run()
		var now rexapi.View
		if err := a.c.Call(a.ctx, "session.view", map[string]any{"session_id": a.sid}, &now); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*a.view, now) {
			t.Errorf("%s: trex has an old view:\n%+v\nnot\n%+v", name, *a.view, now)
		}
		if reads > most {
			t.Errorf("%s: %d reads for %d events, want at most %d", name, reads, events, most)
		}
		t.Logf("%s: %d events, %d reads", name, events, reads)
	}
	call := func(c *rexapi.Control, method string, args map[string]any) func() {
		return func() {
			t.Helper()
			args["session_id"] = a.sid
			if err := c.Call(a.ctx, method, args, nil); err != nil {
				t.Fatalf("%s: %v", method, err)
			}
		}
	}
	step("new window", 1, call(a.c, "session.new_window", map[string]any{"layout": s.pane}))
	step("session label", 1, call(other, "session.set_label", map[string]any{"label": "new name"}))
	step("window label", 1, call(other, "session.set_window_label", map[string]any{"window_id": window, "label": "new name"}))
	step("owner", 1, call(other, "session.own_block", map[string]any{"block_ids": []string{block}, "mode": "take"}))
	step("another client leaves", 1, call(other, "session.detach", map[string]any{}))
	step("focus", 1, call(a.c, "session.focus_window", map[string]any{"window_id": window}))
	step("nothing", 0, call(a.c, "session.focus_window", map[string]any{"window_id": window}))
	step("many at once", 12, func() {
		for range 10 {
			call(a.c, "session.new_split", map[string]any{"anchor_id": block, "direction": "vertical", "side": "after",
				"ratio": .5, "layout": s.pane, "focus": true})()
		}
	})
	step("close", 1, call(a.c, "session.close_window", map[string]any{"window_id": window}))

	// A view read before the last event: trex reads again.
	a.shownState().revision = a.view.Revision
	old := *a.view
	call(a.c, "session.set_label", map[string]any{"label": "newer"})()
	a.fetchIn = true
	for a.shownState().revision == old.Revision {
		a.handleEvent(<-a.c.Events)
	}
	a.gotView(&old)
	run()
	if a.view.Label != "newer" {
		t.Errorf("the label is %q", a.view.Label)
	}
}
