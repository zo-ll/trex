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
// that session with ? (#73).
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
	// The pane that waits is in the second window, and the first is active.
	if err := a.c.Call(a.ctx, "session.create", map[string]any{"label": "other", "initial_windows": []any{
		map[string]any{"layout": quiet}, map[string]any{"layout": waits}}}, nil); err != nil {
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
	if !slices.ContainsFunc(items, func(s string) bool { return strings.HasSuffix(s, "other  ?") }) {
		t.Fatalf("items %q", items)
	}
}
