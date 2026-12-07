package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/session"
)

func TestDeleteSavedSession(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.savedFile = filepath.Join(t.TempDir(), "trex", "sessions.json")
	a.deleteSaved()
	if a.modal != nil || a.msg != "no saved sessions" {
		t.Fatalf("with no file: open %v, notice %q", a.modal != nil, a.msg)
	}
	one := session.Saved{Windows: []session.SavedWindow{{Layout: &session.SavedNode{Cwd: "/"}}}}
	if err := a.changeSaved(func(m map[string]session.Saved) { m["a/b"], m["work"] = one, one }); err != nil {
		t.Fatal(err)
	}
	a.deleteSaved()
	typeKeys(a, "work")
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
	saved, err := loadSaved(a.savedFile)
	if _, ok := saved["a/b"]; err != nil || !ok || len(saved) != 1 {
		t.Fatalf("left %v, %v", saved, err)
	}
}

// A save does not replace a file that trex cannot read.
func TestBrokenSavedFileStays(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.savedFile = filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(a.savedFile, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.changeSaved(func(m map[string]session.Saved) { m["work"] = session.Saved{} }); err == nil {
		t.Error("no error")
	}
	if b, _ := os.ReadFile(a.savedFile); string(b) != "{broken" {
		t.Errorf("the file has %q", b)
	}
}

// Several clients save at the same time, and no save is lost.
func TestSavesOfSeveralClients(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sessions.json")
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			a := &app{savedFile: file}
			if err := a.changeSaved(func(m map[string]session.Saved) { m[fmt.Sprint(i)] = session.Saved{} }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if saved, err := loadSaved(file); err != nil || len(saved) != 20 {
		t.Errorf("%d saves, %v", len(saved), err)
	}
}
