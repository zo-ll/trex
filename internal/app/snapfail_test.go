package app

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// badSnap is a snapshot header and FINISH record without contents, which the
// decoder refuses.
var badSnap = []byte("GHOSTSNP\x01\x00\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00")

// snapApp has two panes; "left" waits for its snapshot from worker 1. The
// workers it connects send their ID to stopped when trex stops them. The
// timers of after wait in waits.
type snapApp struct {
	*app
	log     *[]sent
	stopped chan int
	waits   []time.Duration
	then    []func()
}

func newSnapApp(t *testing.T) *snapApp {
	t.Helper()
	a, log := testApp(t, twoPanes(), "left")
	s := &snapApp{app: a, log: log, stopped: make(chan int, 16)}
	a.afterHook = func(d time.Duration, f func()) {
		s.waits = append(s.waits, d)
		s.then = append(s.then, f)
	}
	s.connect(1)
	return s
}

// connect gives "left" the new stream of worker w, as handlePane does.
func (s *snapApp) connect(w int) {
	s.opening["left"] = pendingOpen{worker: w, cancel: func() {}}
	s.handlePane(paneMsg{blockID: "left", worker: w, opened: true, nonce: 1, cancel: func() { s.stopped <- w }})
}

// stop returns the worker that trex stops next, or 0 after a second.
func (s *snapApp) stop() int {
	select {
	case w := <-s.stopped:
		return w
	case <-time.After(time.Second):
		return 0
	}
}

// fire runs the oldest timer.
func (s *snapApp) fire() {
	f := s.then[0]
	s.then = s.then[1:]
	f()
}

// The probe of #84: after a snapshot fails, the pane keeps nothing of what
// its stream still sends, and trex stops the stream.
func TestFailedSnapshotStopsTheStream(t *testing.T) {
	s := newSnapApp(t)
	p := s.panes["left"]
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: badSnap})
	if w := s.stop(); w != 1 {
		t.Errorf("worker %d stopped, want 1", w)
	}
	if p.Failed() == nil || s.msg == "" {
		t.Errorf("failure %v, status %q", p.Failed(), s.msg)
	}
	// Data that was on the way, and the end of the stream.
	chunk := make([]byte, 64<<10)
	for range 256 {
		s.handlePane(paneMsg{blockID: "left", worker: 1, data: chunk})
	}
	s.handlePane(paneMsg{blockID: "left", worker: 1, err: errors.New("context canceled")})
	if s.panes["left"] != p {
		t.Fatal("the end of the stopped stream removed the pane, so a view opens it at once")
	}
	if len(p.Snap) != 0 || cap(p.Snap) != 0 {
		t.Errorf("keeps %d bytes (capacity %d)", len(p.Snap), cap(p.Snap))
	}
	if len(s.waits) != 1 || s.waits[0] != snapWait {
		t.Errorf("retries after %v, want one after %v", s.waits, snapWait)
	}
	// A view meanwhile opens no stream.
	*s.log = nil
	v := *s.view
	s.applyView(&v)
	if n := count(*s.log, "data.connect"); n != 0 {
		t.Errorf("a view opened %d streams during the wait", n)
	}
}

// A new stream with a good snapshot restores the pane. Failures in a row
// wait longer each time, and stop after snapRetries.
func TestSnapshotRetries(t *testing.T) {
	good, err := os.ReadFile("../pane/testdata/hello.snap")
	if err != nil {
		t.Fatal(err)
	}
	s := newSnapApp(t)
	worker := 1
	fail := func() {
		s.handlePane(paneMsg{blockID: "left", worker: worker, data: badSnap})
	}
	retry := func() {
		*s.log = nil
		s.fire()
		if n := count(*s.log, "data.connect"); n != 1 {
			t.Fatalf("the retry opened %d streams, want 1", n)
		}
		worker = s.opening["left"].worker
		s.connect(worker)
	}
	fail()
	retry()
	s.handlePane(paneMsg{blockID: "left", worker: worker, data: good})
	s.finishRestores()
	if p := s.panes["left"]; !p.Ready() || p.Failed() != nil {
		t.Fatal("a good snapshot did not restore the pane")
	}
	if len(s.snapFails) != 0 {
		t.Errorf("failures %v after a good snapshot", s.snapFails)
	}
	// A pane that fails each time: 3 retries, then it stays failed.
	s.waits = nil
	worker += 100 // the stream drops, and its worker opens a new one
	s.connect(worker)
	for range snapRetries {
		fail()
		retry()
	}
	fail()
	want := []time.Duration{snapWait, 2 * snapWait, 4 * snapWait}
	if len(s.waits) != len(want) || len(s.then) != 0 {
		t.Fatalf("waits %v, %d timers left; want %v", s.waits, len(s.then), want)
	}
	for i := range want {
		if s.waits[i] != want[i] {
			t.Errorf("waits %v, want %v", s.waits, want)
		}
	}
	if p := s.panes["left"]; p == nil || p.Failed() == nil {
		t.Error("the pane does not show the failure")
	}
}

// A pane that leaves the view, or a session that trex leaves, during the
// wait gets no new stream.
func TestNoRetryAfterThePaneLeaves(t *testing.T) {
	for name, leave := range map[string]func(*snapApp){
		"block leaves": func(s *snapApp) {
			v := *s.view
			w := v.Windows[0]
			w.FocusedBlockID = "right"
			w.Layers = []rexapi.Layer{{Kind: "tiled", Layout: &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "right"}}}
			v.Windows = []rexapi.Window{w}
			s.applyView(&v)
		},
		"session ends": func(s *snapApp) { s.closePanes(nil) },
	} {
		s := newSnapApp(t)
		s.handlePane(paneMsg{blockID: "left", worker: 1, data: badSnap})
		leave(s)
		*s.log = nil
		s.fire()
		if n := count(*s.log, "data.connect"); n != 0 {
			t.Errorf("%s: %d streams opened", name, n)
		}
		if _, ok := s.opening["left"]; ok || s.panes["left"] != nil {
			t.Errorf("%s: trex still has the pane", name)
		}
		if len(s.snapFails) != 0 {
			t.Errorf("%s: failures %v kept", name, s.snapFails)
		}
	}
}

// A pane that leaves the view and comes back during the wait has a new
// stream: the old timer leaves it alone.
func TestOldRetryKeepsTheNewPane(t *testing.T) {
	s := newSnapApp(t)
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: badSnap})
	v := *s.view
	s.closePanes(map[string]bool{"right": true})
	s.applyView(&v) // "left" is back, with a new stream
	worker := s.opening["left"].worker
	s.connect(worker)
	p := s.panes["left"]
	*s.log = nil
	s.fire()
	if s.panes["left"] != p || p.Worker != worker {
		t.Error("the old timer replaced the new pane")
	}
	if n := count(*s.log, "data.connect"); n != 0 {
		t.Errorf("the old timer opened %d streams", n)
	}
}

// after runs its work in the main loop.
func TestAfter(t *testing.T) {
	a := &app{ctx: context.Background(), laterCh: make(chan func())}
	ran := false
	a.after(time.Millisecond, func() { ran = true })
	(<-a.laterCh)()
	if !ran {
		t.Error("the work did not come to the main loop")
	}
}

// A new stream that the failed worker opened before it saw the cancel is
// stale: trex closes it, keeps the failed pane, and the retry still comes.
func TestStaleOpenAfterFailedSnapshot(t *testing.T) {
	s := newSnapApp(t)
	failed := s.panes["left"]
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: badSnap})
	s.stop()
	s.handlePane(paneMsg{blockID: "left", worker: 1, opened: true, nonce: 2, cancel: func() { s.stopped <- 1 }})
	if w := s.stop(); w != 1 {
		t.Error("the stale stream was not closed")
	}
	s.handlePane(paneMsg{blockID: "left", worker: 1, data: []byte("live output")})
	s.handlePane(paneMsg{blockID: "left", worker: 1, err: errors.New("context canceled")})
	if s.panes["left"] != failed {
		t.Fatal("a stale message replaced or removed the failed pane")
	}
	*s.log = nil
	s.fire()
	if n := count(*s.log, "data.connect"); n != 1 {
		t.Errorf("the retry opened %d streams, want 1", n)
	}
}
