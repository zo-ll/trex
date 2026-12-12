package app

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// finishSearch runs the steps of a search that goes on, as the main loop.
func (a *app) finishSearch() {
	for a.searchWork() != nil {
		a.scanStep()
	}
}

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
	for _, first := range []bool{false, true} {
		for _, after := range []string{"", resizeAPC(80, 24) + "output"} {
			restoreFailsLate(t, first, after)
		}
	}
}

// resizeAPC is the message of Rex that resizes a pane, with the nonce 1 of
// the test panes.
func resizeAPC(cols, rows int) string {
	return fmt.Sprintf("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":%d,\"rows\":%d}\x1b\\", cols, rows)
}

// restoreFailsLate is TestRestoreFailsLate with the first history page bad,
// which fails already in Feed, or the last one, and with the bytes after the
// snapshot in the same message: they never reach the terminal, and do not
// count as a success.
func restoreFailsLate(t *testing.T, first bool, after string) {
	snap := bigSnapshot(t, 20000)
	var last int
	afterScreen := false // the pages before tag 4 are of the screen, for Ready
	for off := 10; off+10 <= len(snap); off += 10 + int(binary.LittleEndian.Uint32(snap[off+2:])) {
		switch tag := binary.LittleEndian.Uint16(snap[off:]); {
		case tag == 4:
			afterScreen = true
		case tag == 3 && afterScreen && (last == 0 || !first):
			last = off // a history page: the first one, which Feed reads, or the last
		}
	}
	snap[last+15] ^= 0xff
	snap = append(snap, after...)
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
	if want := []time.Duration{snapWait, 2 * snapWait, 4 * snapWait}; !slices.Equal(s.waits, want) || len(s.then) != 0 {
		t.Errorf("first page bad %v, %q after: waits %v, %d timers left; want %v", first, after, s.waits, len(s.then), want)
	}
	if *freed != snapRetries+1 {
		t.Errorf("freed %d times for %d snapshots", *freed, snapRetries+1)
	}
	if strings.Contains(paneText(t, s.panes["left"]), "output") {
		t.Errorf("%q: the output after a bad snapshot reached the terminal", after)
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
	s.finishSearch()
	if got := charAt(); got != "l" || s.copy.y != 0 {
		t.Errorf("the oldest line is at row %d, the cursor on %q", s.copy.y, got)
	}
	typeKeys(s.app, "/SCREEN")
	enter(s.app)
	s.finishSearch()
	if got := charAt(); got != "S" {
		t.Errorf("the search after the restore puts the cursor on %q", got)
	}
}

// paneText returns the text of the terminal of p.
func paneText(t *testing.T, p *pane.Pane) string {
	t.Helper()
	if p == nil || p.Term == nil {
		return ""
	}
	f, err := libghostty.NewFormatter(p.Term)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// A resize of the same size in its own message, during the restore of a pane
// in copy mode with a selection: it waits for the history, the cursor and the
// anchor move down with the rows, the selection keeps its text, and the end
// of the restore resets the count of tries.
func TestRestoreSeparateResizeKeepsCopyMode(t *testing.T) {
	s, _ := snapshotApp(t, bigSnapshot(t, 20000))
	s.snapFails = map[string]int{"left": 2}
	s.relayout()
	p := s.panes["left"]
	press(s.app, "[")
	typeKeys(s.app, "?SCREEN")
	enter(s.app)
	typeKeys(s.app, "vll")
	selected := func() string {
		sel, err := p.Term.Selection()
		if err != nil || sel == nil {
			t.Fatalf("no selection: %v", err)
		}
		f, err := libghostty.NewFormatter(p.Term, libghostty.WithFormatterSelection(sel))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		text, _ := f.FormatString()
		return text
	}
	before, y := selected(), s.copy.y
	sb, _ := p.Term.Scrollbar()
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: []byte(resizeAPC(80, 24))})
	s.finishRestores()
	end, _ := p.Term.Scrollbar()
	if s.copy == nil {
		t.Fatal("the restore ended copy mode")
	}
	if want := y + int(end.Total-sb.Total); s.copy.y != want || s.copy.ay != want {
		t.Errorf("cursor in row %d, anchor in row %d, want %d", s.copy.y, s.copy.ay, want)
	}
	if got := selected(); got != before || before != "SCR" {
		t.Errorf("the selection was %q and is %q", before, got)
	}
	if n, ok := s.snapFails["left"]; ok {
		t.Errorf("%d tries counted after a good restore", n)
	}
}

// Output that waited for the restore is the answer to a key, as when it comes
// at once: the frame comes at once, and the key is answered.
func TestHeldAnswerIsUrgent(t *testing.T) {
	s, _ := snapshotApp(t, bigSnapshot(t, 20000))
	s.relayout()
	s.dirty, s.urgent, s.typed = false, false, true // a key went to the focused pane
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: []byte("echo")})
	if !s.typed || s.urgent {
		t.Fatal("the answer that waits counts as shown")
	}
	s.finishRestores()
	if !s.urgent || s.typed || !s.dirty {
		t.Errorf("after the restore: dirty %v, urgent %v, typed %v", s.dirty, s.urgent, s.typed)
	}
}
