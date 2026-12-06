package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// News that the user saw does not come back after a detach. News from while
// trex was away does.
func TestVisitsSurviveDetach(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trex", "visits.json")
	attach := func(records ...rexapi.StatusRecord) *app {
		a, _ := twoWindows(t)
		a.visitsFile, a.visited = file, loadVisits(file)
		a.applyView(a.view)
		a.applyStatus("other", records, true)
		return a
	}
	show := func(a *app, window string) {
		v := *a.view
		v.ActiveWindowID = window
		a.applyView(&v)
	}
	marked := func(a *app) bool { return strings.Contains(statusLine(a, 60), "agent✗") }

	seen := rexapi.StatusRecord{State: "error", UpdatedAt: time.Now()}
	a := attach(seen)
	if !marked(a) {
		t.Fatal("no mark for news")
	}
	show(a, "w2")
	show(a, "w")
	a.saveVisits() // as a detach does
	if marked(attach(seen)) {
		t.Error("the mark came back")
	}
	if !marked(attach(rexapi.StatusRecord{State: "error", UpdatedAt: time.Now()})) {
		t.Error("no mark for news from while trex was away")
	}

	// The terminal closes while the user looks at the news.
	a = attach()
	show(a, "w2")
	at := time.Now()
	statusEvent(a, "other", "program_status_changed", fmt.Sprintf(`{"id":"","record":{"state":"error","updated_at":%q}}`, at.Format(time.RFC3339Nano)))
	if marked(attach(rexapi.StatusRecord{State: "error", UpdatedAt: at})) {
		t.Error("the mark came back after the terminal closed")
	}
}

func TestVisitsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "visits.json")
	a, _ := testApp(t, twoPanes(), "left")
	b, _ := testApp(t, twoPanes(), "left")
	now := time.Now()
	a.visitsFile, b.visitsFile = file, file
	a.visited = map[string]time.Time{"a": now, "both": now, "old": now.Add(-100 * 24 * time.Hour)}
	b.visited = map[string]time.Time{"b": now, "both": now.Add(-time.Hour)}
	a.saveVisits()
	b.saveVisits()
	v := loadVisits(file)
	if len(v) != 3 || !v["both"].Equal(now) {
		t.Errorf("two clients saved %v", v)
	}
	if err := os.WriteFile(file, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := loadVisits(file); v == nil || len(v) != 0 {
		t.Errorf("a broken file has %v", v)
	}
}
