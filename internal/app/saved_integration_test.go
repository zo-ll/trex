//go:build integration

package app

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// A restored session has the windows, layouts, folders, focus and zoom of the
// saved one. It replaces a session with its label, which an undo brings back.
func TestSaveAndRestoreSession(t *testing.T) {
	s := newStackServer(t)
	a := s.a
	a.savedFile = filepath.Join(t.TempDir(), "sessions.json")
	a.laterCh = make(chan func())
	a.quitting = make(chan struct{})
	a.sock = s.sock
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
			case <-time.After(10 * time.Millisecond): // ask done again
			case <-deadline:
				t.Fatalf("%s: timeout, notice %q", what, a.msg)
			}
		}
	}
	// restored runs the main loop until the restore is over.
	restored := func(what string) {
		t.Helper()
		over := make(chan struct{})
		go func() { a.restores.Wait(); close(over) }()
		run(what, func() bool {
			select {
			case <-over:
				return true
			case <-time.After(10 * time.Millisecond):
				return false
			}
		})
	}
	named := func(label string) (n int) {
		t.Helper()
		var list struct {
			Sessions []struct {
				Label string `json:"label"`
			} `json:"sessions"`
		}
		if err := a.c.Call(a.ctx, "session.list", map[string]any{}, &list); err != nil {
			t.Fatal(err)
		}
		for _, s := range list.Sessions {
			if s.Label == label {
				n++
			}
		}
		return n
	}
	enter := func() { a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}}) }

	dir, gone := t.TempDir(), "/no/such/folder"
	pane := func(cwd string) *session.SavedNode { return &session.SavedNode{Cwd: cwd} }
	focused := pane("/usr")
	focused.Focused, focused.Zoomed = true, true
	single := pane("/")
	single.Zoomed = true // the zoom of the layout stays while a floating pane has the focus
	floating := pane("/usr")
	floating.Focused = true
	zoomedFloating := pane("/usr")
	zoomedFloating.Focused, zoomedFloating.Zoomed = true, true
	// Both zooms of a window are on at once.
	zoomedTiled, bothFloating := pane("/etc"), pane("/usr")
	zoomedTiled.Zoomed = true
	bothFloating.Focused, bothFloating.Zoomed = true, true
	want := session.Saved{Windows: []session.SavedWindow{
		{Label: "code", Active: true, Layout: &session.SavedNode{Direction: "horizontal", Ratio: 0.6, Before: pane(dir),
			After: &session.SavedNode{Direction: "vertical", Ratio: 0.3, Before: focused, After: pane("/etc")}},
			Floating: []session.SavedLayer{{Bounds: [4]float64{0.125, 0.125, 0.75, 0.75}, State: minimized, Layout: pane("/usr")}}},
		{Layout: single, Floating: []session.SavedLayer{{Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Layout: floating}}},
		{Label: "float", Floating: []session.SavedLayer{
			{Bounds: [4]float64{0, 0, 0.5, 0.5}, Layout: &session.SavedNode{Direction: "vertical", Ratio: 0.25, After: pane("/etc"),
				Before: &session.SavedNode{Direction: "horizontal", Ratio: 0.75, Before: pane("/"), After: zoomedFloating}}},
			{Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Layout: pane("/usr")}}},
		{Label: "both", Layout: &session.SavedNode{Direction: "horizontal", Ratio: 0.5, Before: pane("/"), After: zoomedTiled},
			Floating: []session.SavedLayer{{Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Layout: bothFloating}}},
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
	restored("restore")
	if a.sid == first || named("work") != 1 {
		t.Fatalf("not restored, notice %q", a.msg)
	}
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
	restored("question")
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
		restored("question")
		if a.modal == nil {
			t.Fatalf("no question, notice %q", a.msg)
		}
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
	restored("restore beside the renamed session")
	if a.sid == work || named("work") != 1 {
		t.Fatalf("not restored, notice %q", a.msg)
	}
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
	count := func() int { return named("work") }
	restored("replace")
	if a.sid == work || count() != 1 {
		t.Fatalf("not replaced, notice %q", a.msg)
	}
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
	restored("two sessions")
	if a.modal != nil || count() != 2 {
		t.Errorf("notice %q, question %v, %d sessions", a.msg, a.modal != nil, count())
	}

	// The folder of a pane is gone.
	now := a.sid
	a.restoreSession()
	typeKeys(a, "gone")
	enter()
	restored("restore without the folder")
	if a.sid == now || named("gone") != 1 {
		t.Fatalf("not restored, notice %q", a.msg)
	}

	// A trusted program starts at once. trex asks about the others, and with no,
	// their panes get only a shell.
	ran := t.TempDir()
	program := func(name string, trusted bool, args ...string) *session.SavedNode {
		n := pane("/")
		n.Program = &session.SavedProgram{Name: name, Trusted: trusted,
			Command: append([]string{"sh", "-c", "echo ran > '" + filepath.Join(ran, name) + "'", "sh"}, args...)}
		return n
	}
	if err := a.changeSaved(func(m map[string]session.Saved) {
		m["programs"] = session.Saved{Windows: []session.SavedWindow{{Layout: &session.SavedNode{
			Direction: "horizontal", Ratio: 0.5, Before: program("trusted", true),
			After: &session.SavedNode{Direction: "vertical", Ratio: 0.5, Before: program("untrusted", false),
				After: program("tab", true, "a\tb")}}}}}
	}); err != nil {
		t.Fatal(err)
	}
	now = a.sid
	a.restoreSession()
	typeKeys(a, "programs")
	enter()
	if a.modal == nil {
		t.Fatalf("no question about the untrusted program, notice %q", a.msg)
	}
	typeKeys(a, "n")
	restored("restore with programs")
	if a.sid == now || named("programs") != 1 {
		t.Fatalf("not restored, notice %q", a.msg)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(ran, "trusted")); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("the trusted program did not run")
		}
	}
	time.Sleep(500 * time.Millisecond) // the other shell has the same time to start
	if _, err := os.Stat(filepath.Join(ran, "untrusted")); err == nil {
		t.Error("the untrusted program ran after no")
	}
	// A control character would reach the line editor of the shell.
	if _, err := os.Stat(filepath.Join(ran, "tab")); err == nil || !strings.Contains(a.msg, "control character in the command: tab") {
		t.Errorf("a program with a tab: ran %v, notice %q", err == nil, a.msg)
	}

	// Another trex restores at the same time.
	a.restores.Wait()
	lock, err := lockRestore(s.sock)
	if err != nil {
		t.Fatal(err)
	}
	a.msg = ""
	a.restoreSaved("later", want, "")
	restored("locked")
	lock.Close()
	if named("later") != 0 {
		t.Error("two restores at the same time")
	}

	// Others act while a restore runs, as soon as its session shows up.
	other, err := rexapi.Dial(a.ctx, s.sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	sessions := func() (ids []string) {
		var list struct {
			Sessions []struct {
				ID string `json:"session_id"`
			} `json:"sessions"`
		}
		if err := other.Call(a.ctx, "session.list", map[string]any{}, &list); err != nil {
			t.Error(err)
		}
		for _, s := range list.Sessions {
			ids = append(ids, s.ID)
		}
		return ids
	}
	during := func(s session.Saved, do func(sid string)) (before []string) {
		t.Helper()
		before = sessions()
		acted := make(chan struct{})
		a.msg = ""
		a.restoreSaved("later", s, "")
		go func() {
			defer close(acted)
			for ids := before; a.ctx.Err() == nil; time.Sleep(time.Millisecond) {
				if ids = sessions(); len(ids) > len(before) {
					do(ids[len(ids)-1])
					return
				}
			}
		}()
		restored("restore with others")
		run("the others", func() bool { // do can need the main loop after the restore
			select {
			case <-acted:
				return true
			default:
				return false
			}
		})
		return before
	}
	attach := func(sid string) {
		if err := other.Call(a.ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
			t.Error(err)
		}
	}

	// Another session gets the label. Both stay, and trex shows the new one.
	shown := a.sid
	attach(shown)
	before := during(want, func(string) {
		if err := other.Call(a.ctx, "session.set_label", map[string]any{"session_id": shown, "label": "later"}, nil); err != nil {
			t.Error(err)
		}
	})
	if a.sid == shown || a.view.Label == "later" || a.msg == "" || named("later") != 1 || len(sessions()) != len(before)+1 {
		t.Errorf("a label taken in a restore: notice %q, %d sessions with it", a.msg, named("later"))
	}
	if err := other.Call(a.ctx, "session.set_label", map[string]any{"session_id": shown, "label": "gone"}, nil); err != nil {
		t.Fatal(err)
	}

	// A restore fails. Another client used the unfinished session and left a
	// program there, so it stays, and the notice names it.
	bad := session.Saved{Windows: append(slices.Clone(want.Windows), want.Windows...)}
	bad.Windows = append(bad.Windows, session.SavedWindow{Layout: pane("/"),
		Floating: []session.SavedLayer{{Bounds: [4]float64{0, 0, 2, 2}, Layout: pane("/")}}})
	var unfinished string
	shown = a.sid
	before = during(bad, func(sid string) {
		unfinished = sid
		attach(sid)
		if err := other.Call(a.ctx, "session.new_window", map[string]any{"session_id": sid, "window_label": "mine", "layout": s.pane}, nil); err != nil {
			t.Error(err)
		}
		if err := other.Call(a.ctx, "session.detach", map[string]any{"session_id": sid}, nil); err != nil {
			t.Error(err)
		}
	})
	if len(sessions()) != len(before)+1 || a.sid != shown {
		t.Fatalf("a failed restore: notice %q, sessions %v, before %v", a.msg, sessions(), before)
	}
	var left struct {
		View rexapi.View `json:"view"`
	}
	if err := other.Call(a.ctx, "session.attach", map[string]any{"session_id": unfinished}, &left); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.msg, "restore session: "+left.View.Label+" stays unfinished") ||
		!slices.ContainsFunc(left.View.Windows, func(w rexapi.Window) bool { return w.Label == "mine" }) {
		t.Errorf("a failed restore: notice %q, left %+v", a.msg, left.View)
	}

	// The user enters the unfinished session before the restore fails. trex stays
	// attached to it, and a narrow terminal shows its name.
	before = during(bad, func(sid string) {
		a.onMain(func() { a.switchSession(sid) })
		for a.ctx.Err() == nil {
			here := false
			a.onMain(func() { here = a.sid == sid })
			if here {
				return
			}
		}
	})
	if a.sid == shown || len(sessions()) != len(before)+1 {
		t.Fatalf("not in the unfinished session, notice %q", a.msg)
	}
	if !strings.Contains(statusLine(a, 40), a.view.Label) {
		t.Errorf("a narrow status line %q does not name %s", statusLine(a, 40), a.view.Label)
	}
	if err := a.c.Call(a.ctx, "session.set_label", map[string]any{"session_id": a.sid, "label": "mine"}, nil); err != nil {
		t.Errorf("trex is not attached to the session that it shows: %v", err)
	}

	// The user detaches during a restore: it becomes complete.
	a.restores.Wait()
	a.restoreSaved("later", want, "")
	close(a.quitting) // as Run does
	a.restores.Wait()
	if named("later") != 1 {
		t.Error("the restore did not end after a detach")
	}
}

func roundRatios(n *session.SavedNode) {
	if n != nil {
		n.Ratio = math.Round(n.Ratio*1000) / 1000
		roundRatios(n.Before)
		roundRatios(n.After)
	}
}
