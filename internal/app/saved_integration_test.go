//go:build integration

package app

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// A restored session has the windows, layouts, folders and focus of the saved
// one. It replaces a session with its label, which an undo brings back.
func TestSaveAndRestoreSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.savedFile = filepath.Join(t.TempDir(), "sessions.json")
	a.laterCh = make(chan func(), 16)
	a.viewCh = make(chan *rexapi.View, 4)
	a.sendHook = func(string, map[string]any) {} // trex changes no layout here

	// run is the main loop, until done.
	run := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(10 * time.Second); !done(); {
			select {
			case f := <-a.laterCh:
				f()
			case ev := <-a.c.Events:
				a.handleEvent(ev)
			case v := <-a.viewCh:
				a.gotView(v)
			case <-deadline:
				t.Fatalf("%s: timeout, notice %q", what, a.msg)
			}
		}
	}
	enter := func() { a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}}) }

	dir, gone := t.TempDir(), "/no/such/folder"
	pane := func(cwd string) *session.SavedNode { return &session.SavedNode{Cwd: cwd} }
	focused := pane("/usr")
	focused.Focused = true
	single := pane("/")
	single.Focused = true
	want := session.Saved{Windows: []session.SavedWindow{
		{Label: "code", Active: true, Layout: &session.SavedNode{Direction: "horizontal", Ratio: 0.6, Before: pane(dir),
			After: &session.SavedNode{Direction: "vertical", Ratio: 0.3, Before: focused, After: pane("/etc")}}},
		{Layout: single},
	}}
	if err := a.changeSaved(func(m map[string]session.Saved) {
		m["work"] = want
		m["gone"] = session.Saved{Windows: []session.SavedWindow{{Layout: pane(gone)}}}
	}); err != nil {
		t.Fatal(err)
	}

	first := a.sid
	a.restoreSession()
	typeKeys(a, "work")
	enter()
	run("restore", func() bool { return a.sid != first })
	work := a.sid
	if a.view.Label != "work" {
		t.Fatalf("the label is %q", a.view.Label)
	}

	// The save of the restored session is the same again. The shells need a
	// moment to start.
	var got session.Saved
	for range 20 {
		a.msg = ""
		a.saveSession()
		run("save", func() bool { return a.msg != "" })
		if a.msg != "saved session work" {
			t.Fatalf("notice %q", a.msg)
		}
		saved, err := loadSaved(a.savedFile)
		if err != nil {
			t.Fatal(err)
		}
		got = saved["work"]
		for _, w := range got.Windows {
			roundRatios(w.Layout)
		}
		if reflect.DeepEqual(got, want) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v, want %+v", got, want)
	}

	// No keeps the session that runs; yes replaces it.
	a.restoreSession()
	typeKeys(a, "work")
	enter()
	run("question", func() bool { return a.modal != nil })
	typeKeys(a, "n")
	if a.sid != work || a.modal != nil {
		t.Fatal("no did not keep the session")
	}
	a.restoreSession()
	typeKeys(a, "work")
	enter()
	run("question", func() bool { return a.modal != nil })
	typeKeys(a, "y")
	count := func() (n int) {
		var list struct {
			Sessions []struct {
				Label string `json:"label"`
			} `json:"sessions"`
		}
		if err := a.c.Call(a.ctx, "session.list", map[string]any{}, &list); err != nil {
			t.Fatal(err)
		}
		for _, s := range list.Sessions {
			if s.Label == "work" {
				n++
			}
		}
		return n
	}
	run("replace", func() bool { return a.sid != work && count() == 1 })
	var undo struct {
		SessionID string `json:"session_id"`
	}
	if err := a.c.Call(a.ctx, "client.undo_close", map[string]any{}, &undo); err != nil || undo.SessionID != work {
		t.Errorf("the undo brought back %q: %v", undo.SessionID, err)
	}

	// The folder of a pane is gone.
	now := a.sid
	a.restoreSession()
	typeKeys(a, "gone")
	enter()
	run("restore without the folder", func() bool { return a.sid != now })
}

func roundRatios(n *session.SavedNode) {
	if n != nil {
		n.Ratio = math.Round(n.Ratio*1000) / 1000
		roundRatios(n.Before)
		roundRatios(n.After)
	}
}
