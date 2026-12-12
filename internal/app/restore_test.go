package app

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

// finishRestores runs the restore steps that the main loop runs between its
// other work, until no pane restores.
func (a *app) finishRestores() {
	for a.restoreWork() != nil {
		a.restoreStep()
	}
}

// bigSnapshot returns the snapshot of a terminal of 80×24 with lines of
// history: "line 0" to "line <lines-1>", and the screen.
func bigSnapshot(t *testing.T, lines int) []byte {
	t.Helper()
	src, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var b strings.Builder
	for i := range lines {
		fmt.Fprintf(&b, "line %d of the history\r\n", i)
	}
	src.VTWrite([]byte(b.String() + "THE SCREEN"))
	snap, err := src.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// snapshotApp is a snapApp whose "left" got snap from its worker; release
// counts the frees of its budget.
func snapshotApp(t *testing.T, snap []byte) (*snapApp, *int) {
	t.Helper()
	s := newSnapApp(t)
	freed := new(int)
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: snap, release: func() { *freed++ }})
	return s, freed
}

// The screen shows at once; the history comes in steps, and its budget is
// freed once, when the last step is done.
func TestRestoreFreesTheBudgetAtItsEnd(t *testing.T) {
	s, freed := snapshotApp(t, bigSnapshot(t, 20000))
	p := s.panes["left"]
	if !p.Ready() || !p.Restoring() || *freed != 0 {
		t.Fatalf("ready %v, restoring %v, freed %d", p.Ready(), p.Restoring(), *freed)
	}
	steps := 0
	for s.restoreWork() != nil {
		s.restoreStep()
		steps++
	}
	if *freed != 1 || p.Restoring() || steps < 5 {
		t.Errorf("freed %d times after %d steps, restoring %v", *freed, steps, p.Restoring())
	}
	if sb, _ := p.Term.Scrollbar(); sb.Total < 20000 {
		t.Errorf("%d rows after the restore", sb.Total)
	}
}

// A pane that goes away in the middle of its restore frees its budget once:
// replaced by a new stream, removed from the view, or at the end of trex.
func TestRestoreStopsWithItsPane(t *testing.T) {
	snap := bigSnapshot(t, 20000)
	for name, stop := range map[string]func(s *snapApp){
		"replaced": func(s *snapApp) { s.connect(2) },
		"removed":  func(s *snapApp) { s.closePanes(map[string]bool{"right": true}) },
		"trex ends": func(s *snapApp) {
			for _, p := range s.panes {
				p.Cancel = nil
				p.Close()
			}
		},
	} {
		s, freed := snapshotApp(t, snap)
		s.restoreStep()
		stop(s)
		if *freed != 1 {
			t.Errorf("%s: freed %d times", name, *freed)
		}
		for s.restoreWork() != nil { // the main loop drops the old pane
			s.restoreStep()
		}
		if *freed != 1 || len(s.restoring) != 0 {
			t.Errorf("%s: freed %d times, %d restores left", name, *freed, len(s.restoring))
		}
	}
}

// A page that is not valid fails the pane late, as a snapshot that is not
// valid: trex tries again, and a screen that comes each time does not reset
// the number of tries.
func TestRestoreFailsLate(t *testing.T) {
	snap := bigSnapshot(t, 20000)
	var last int
	for off := 10; off+10 <= len(snap); off += 10 + int(binary.LittleEndian.Uint32(snap[off+2:])) {
		if binary.LittleEndian.Uint16(snap[off:]) == 3 {
			last = off // a history page
		}
	}
	snap[last+15] ^= 0xff
	s, freed := snapshotApp(t, snap)
	worker := 1
	for try := range snapRetries + 1 {
		s.finishRestores()
		p := s.panes["left"]
		if p.Failed() == nil {
			t.Fatalf("try %d: the bad page did not fail the pane", try)
		}
		if try < snapRetries {
			s.fire() // the retry
			worker = s.opening["left"].worker
			s.connect(worker)
			s.handlePane(paneMsg{blockID: "left", worker: worker, data: snap, release: func() { *freed++ }})
		}
	}
	if len(s.waits) != snapRetries || len(s.then) != 0 {
		t.Errorf("waits %v, %d timers left: the tries do not end", s.waits, len(s.then))
	}
	if *freed != snapRetries+1 {
		t.Errorf("freed %d times for %d snapshots", *freed, snapRetries+1)
	}
}

// The copy cursor stays on its text while the history comes above it, and a
// search during the restore finds its matches at their places after it.
func TestRestoreKeepsCopyModeOnItsText(t *testing.T) {
	s, _ := snapshotApp(t, bigSnapshot(t, 20000))
	s.relayout()
	p := s.panes["left"]
	press(s.app, "[")
	if s.copy == nil {
		t.Fatal("no copy mode")
	}
	typeKeys(s.app, "?SCREEN")
	enter(s.app)
	charAt := func() string {
		ref, err := p.Term.GridRef(screenPoint(s.copy.x, s.copy.y))
		if err != nil {
			t.Fatal(err)
		}
		g, _ := ref.Graphemes()
		return string(rune(g[0]))
	}
	if got := charAt(); got != "S" {
		t.Fatalf("the cursor is on %q before the restore", got)
	}
	y := s.copy.y
	s.finishRestores()
	if got := charAt(); got != "S" || s.copy.y <= y {
		t.Errorf("after the restore the cursor is on %q in row %d (was %d)", got, s.copy.y, y)
	}
	typeKeys(s.app, "n") // the same search: its matches moved with the rows
	if got := charAt(); got != "S" {
		t.Errorf("n after the restore puts the cursor on %q in row %d", got, s.copy.y)
	}
	typeKeys(s.app, "?line 0 ")
	enter(s.app)
	if got := charAt(); got != "l" || s.copy.y != 0 {
		t.Errorf("the oldest line is at row %d, the cursor on %q", s.copy.y, got)
	}
	typeKeys(s.app, "/SCREEN")
	enter(s.app)
	if got := charAt(); got != "S" {
		t.Errorf("the search after the restore puts the cursor on %q", got)
	}
}
