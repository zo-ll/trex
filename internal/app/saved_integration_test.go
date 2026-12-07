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
	a.sendHook = func(method string, args map[string]any) { // trex changes no layout here
		if method == "session.detach" {
			if err := a.c.Call(a.ctx, method, args, nil); err != nil {
				t.Errorf("detach: %v", err)
			}
		}
	}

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
	floating := pane("/usr")
	floating.Focused = true
	want := session.Saved{Windows: []session.SavedWindow{
		{Label: "code", Active: true, Layout: &session.SavedNode{Direction: "horizontal", Ratio: 0.6, Before: pane(dir),
			After: &session.SavedNode{Direction: "vertical", Ratio: 0.3, Before: focused, After: pane("/etc")}},
			Floating: []session.SavedLayer{{Bounds: [4]float64{0.125, 0.125, 0.75, 0.75}, State: minimized, Layout: pane("/usr")}}},
		{Layout: single, Floating: []session.SavedLayer{{Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Layout: floating}}},
		{Label: "float", Floating: []session.SavedLayer{{Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Layout: floating}}},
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
			for _, l := range w.Floating {
				roundRatios(l.Layout)
			}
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
	// Another client renames the session while the question is open: it stays.
	ask := func() {
		t.Helper()
		a.restoreSession()
		typeKeys(a, "work")
		enter()
		run("question", func() bool { return a.modal != nil })
	}
	label := func(sid, label string) {
		t.Helper()
		if err := a.c.Call(a.ctx, "session.set_label", map[string]any{"session_id": sid, "label": label}, nil); err != nil {
			t.Fatal(err)
		}
	}
	ask()
	label(work, "renamed")
	typeKeys(a, "y")
	run("restore beside the renamed session", func() bool { return a.sid != work })
	var att struct {
		View rexapi.View `json:"view"`
	}
	if err := a.c.Call(a.ctx, "session.attach", map[string]any{"session_id": work}, &att); err != nil || att.View.Label != "renamed" {
		t.Fatalf("the renamed session: %q, %v", att.View.Label, err)
	}
	work = a.sid

	// A pane that the user closed before the replace.
	if err := a.c.Call(a.ctx, "block.close", undoable(map[string]any{"session_id": work, "block_id": s.panes(0)[2]}), nil); err != nil {
		t.Fatal(err)
	}
	ask()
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
	if err := a.c.Call(a.ctx, "client.undo_close", map[string]any{}, &undo); err != nil || undo.SessionID != work {
		t.Errorf("the undo of the earlier close brought back %q: %v", undo.SessionID, err)
	}

	// Two sessions have the label now: trex does not choose one.
	a.msg = ""
	a.restoreSession()
	typeKeys(a, "work")
	enter()
	run("two sessions", func() bool { return a.msg != "" })
	if a.modal != nil || count() != 2 {
		t.Errorf("notice %q, question %v, %d sessions", a.msg, a.modal != nil, count())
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
