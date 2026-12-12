package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
)

type sent struct {
	method  string
	payload map[string]any
}

// testApp returns an app with one window of the given layout, a pane for
// every block that is already "open", and hooks that record sends.
func testApp(t testing.TB, layout *rexapi.Node, focused string) (*app, *[]sent) {
	t.Helper()
	var log []sent
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // ends the app's goroutines, as quitting does
	var a *app
	t.Cleanup(func() { // as the end of trex: the panes free their restores
		for _, p := range a.panes {
			p.Cancel = nil // the canceled context stops the workers
			p.Close()
		}
	})
	a = &app{
		ctx:     ctx,
		sid:     "session:test",
		out:     io.Discard,
		panes:   map[string]*pane.Pane{},
		opening: map[string]pendingOpen{},
		owned:   map[string]bool{},
		stacks:  map[string]*stack{},
		visited: map[string]time.Time{},
		colors:  map[int]input.Color{},
		themed:  map[string]bool{},
		sendHook: func(m string, p map[string]any) {
			log = append(log, sent{m, p})
		},
		sizeHook: func() term.Size { return term.Size{Cols: 81, Rows: 25} },
	}
	a.bindings = testKeymap
	for _, lf := range layout.Leaves() {
		a.panes[lf.BlockID] = &pane.Pane{BlockID: lf.BlockID}
		a.owned[lf.BlockID] = true
	}
	a.view = &rexapi.View{SessionID: "session:test", ActiveWindowID: "w", Windows: []rexapi.Window{{
		WindowID: "w", FocusedBlockID: focused,
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: layout}},
	}}}
	return a, &log
}

// testKeymap binds some keys as the user's init.lua does, for the tests
// that type them; press types alt+q first.
var testKeymap = []rexapi.Binding{
	{Keys: []string{"alt+q", "w", "k"}, Action: "window.close"},
	{Keys: []string{"alt+q", "s", "k"}, Action: "session.destroy"},
	{Keys: []string{"alt+q", "p", "z"}, Action: "pane.zoom"},
	{Keys: []string{"alt+q", "["}, Action: "copy.enter"},
	{Keys: []string{"alt+q", "d", "d"}, Action: "client.detach"},
}

func twoPanes() *rexapi.Node {
	return &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{
		Direction: "horizontal", Ratio: 0.5,
		Before: &rexapi.Node{Rect: [4]float64{0, 0, 0.5, 1}, BlockID: "left"},
		After:  &rexapi.Node{Rect: [4]float64{0.5, 0, 0.5, 1}, BlockID: "right"},
	}}
}

func count(log []sent, method string) int {
	n := 0
	for _, s := range log {
		if s.method == method {
			n++
		}
	}
	return n
}

// A resize made while the control connection was down is lost even when
// the server resumes the client; the next relayout must send it again.
func TestPaneSizesResentAfterReconnect(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.relayout()
	if n := count(*log, "com.superlogical.terminal.resize"); n != 2 {
		t.Fatalf("first relayout sent %d resizes, want 2", n)
	}
	*log = nil
	a.relayout()
	if n := count(*log, "com.superlogical.terminal.resize"); n != 0 {
		t.Fatalf("unchanged relayout sent %d resizes, want 0", n)
	}
	a.forgetPaneSizes() // what finishReconnect does
	a.relayout()
	if n := count(*log, "com.superlogical.terminal.resize"); n != 2 {
		t.Fatalf("relayout after a reconnect sent %d resizes, want 2", n)
	}
}

// A block that leaves the view while its stream is still opening must not
// get a pane, and the stream that opens late must be closed.
func TestPendingOpenCancelledWhenBlockLeaves(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	delete(a.panes, "right") // "right" is still opening
	workerCancelled := false
	a.workers = 7
	a.opening["right"] = pendingOpen{worker: 7, cancel: func() { workerCancelled = true }}

	// The view changes: "right" is gone.
	only := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "left"}
	v := *a.view
	v.Windows = []rexapi.Window{{WindowID: "w", FocusedBlockID: "left",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: only}}}}
	a.applyView(&v)
	if !workerCancelled {
		t.Error("pending worker not cancelled when its block left the view")
	}
	if _, ok := a.opening["right"]; ok {
		t.Error("pending open still tracked")
	}

	// The stream opens anyway, just after the cancel.
	streamClosed := make(chan struct{})
	a.handlePane(paneMsg{blockID: "right", worker: 7, opened: true, cancel: func() { close(streamClosed) }})
	select {
	case <-streamClosed: // off the main loop: the close can wait for the server
	case <-time.After(time.Second):
		t.Error("late stream of a removed block was not closed")
	}
	if _, ok := a.panes["right"]; ok {
		t.Error("removed block got a pane")
	}
}

// When the stream of a pane ends for good, the pane goes, and the next view
// opens it again if its block is still there (#46). The end of a worker that
// a newer one replaced changes nothing.
func TestEndedStreamOpensAgain(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	p := a.panes["right"]
	p.Worker = 3
	a.handlePane(paneMsg{blockID: "right", worker: 2, err: errors.New("old worker")})
	if a.panes["right"] != p {
		t.Fatal("the end of an old worker closed the pane")
	}
	a.handlePane(paneMsg{blockID: "right", worker: 3, err: errors.New("block not found")})
	if _, ok := a.panes["right"]; ok {
		t.Fatal("trex keeps a pane whose stream ended")
	}
	*log = nil
	v := *a.view
	a.applyView(&v)
	if n := count(*log, "data.connect"); n != 1 {
		t.Errorf("the next view opened %d streams, want 1", n)
	}
}

// Data from a cancelled worker must not reach the pane its successor
// feeds.
func TestDataFromOldWorkerIgnored(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	p := a.panes["left"]
	p.Worker = 2
	p.Snap = []byte{}
	a.handlePane(paneMsg{blockID: "left", worker: 1, data: []byte("GHOSTSNP")})
	if len(p.Snap) != 0 {
		t.Fatal("data from an old worker reached the pane")
	}
	a.handlePane(paneMsg{blockID: "left", worker: 2, data: []byte("GHOSTSNP")})
	if string(p.Snap) != "GHOSTSNP" {
		t.Fatal("data from the current worker did not reach the pane")
	}
}

// mouseApp has two panes; the program in "left" tracks the mouse.
func mouseApp(t *testing.T) (*app, *[]sent) {
	t.Helper()
	a, log := testApp(t, twoPanes(), "left")
	tracking := testPane(t, "\x1b[?1000h\x1b[?1002h\x1b[?1006h")
	tracking.BlockID = "left"
	a.panes["left"] = tracking
	a.relayout()
	*log = nil
	return a, log
}

// events returns the block.event types and actions sent, in order.
func events(log []sent) []string {
	var out []string
	for _, s := range log {
		if s.method != "block.event" {
			continue
		}
		ev := s.payload["event"].(map[string]any)
		p := ev["payload"].(map[string]any)
		out = append(out, fmt.Sprint(ev["type"], ":", p["action"]))
	}
	return out
}

func TestMouseGestureGoesToProgram(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 60, Y: 3}) // drag out of the pane
	a.handleMouse(input.Mouse{X: 60, Y: 3})
	want := []string{"mouse:press", "mouse:motion", "mouse:release"}
	if got := events(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestShiftPressKeepsItsReleaseFromTheProgram(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2, Mods: input.ModShift})
	a.handleMouse(input.Mouse{X: 2, Y: 2}) // released after Shift was let go
	if got := events(*log); len(got) != 0 {
		t.Fatalf("program got %v for a press it never saw", got)
	}
}

func TestShiftWheelDuringDragStaysLocal(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Wheel: 1, X: 2, Y: 2, Mods: input.ModShift})
	a.handleMouse(input.Mouse{Press: true, Wheel: 1, X: 2, Y: 2})
	a.handleMouse(input.Mouse{X: 2, Y: 2})
	want := []string{"mouse:press", "wheel:<nil>", "mouse:release"}
	if got := events(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v (Shift+wheel must stay local)", got, want)
	}
}

func TestNoTrackingKeepsMouseLocal(t *testing.T) {
	a, log := mouseApp(t)
	a.panes["left"].Term.VTWrite([]byte("\x1b[?1000l\x1b[?1002l"))
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(input.Mouse{X: 2, Y: 2})
	if got := events(*log); len(got) != 0 {
		t.Fatalf("got %v, want nothing sent", got)
	}
}

// buttons returns "action:button" for each mouse block.event sent.
func buttons(log []sent) []string {
	var out []string
	for _, s := range log {
		if s.method != "block.event" {
			continue
		}
		p := s.payload["event"].(map[string]any)["payload"].(map[string]any)
		out = append(out, fmt.Sprint(p["action"], ":", p["button"]))
	}
	return out
}

func TestOverlappingButtonsEachGetTheirRelease(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, Button: 0, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Button: 2, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Motion: true, Button: 0, X: 3, Y: 2})
	a.handleMouse(input.Mouse{Button: 0, X: 3, Y: 2})
	want := []string{"press:left", "press:right", "release:right", "motion:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPressOutsidePanesIsNotDraggedIn(t *testing.T) {
	a, log := mouseApp(t)
	status := a.hostSize().Rows - 1
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: status})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 2, Y: 2}) // drag into the pane
	a.handleMouse(input.Mouse{X: 2, Y: 2})
	if got := buttons(*log); len(got) != 0 {
		t.Fatalf("program got %v for a press on the status line", got)
	}
}

func statusLine(a *app, cols int) string {
	f := screen.NewFrame(cols, 3)
	a.drawStatus(f)
	var sb strings.Builder
	for x := 0; x < cols; x++ {
		c := f.At(x, 2)
		switch {
		case c.Cont:
		case c.Ch == "":
			sb.WriteByte(' ')
		default:
			sb.WriteString(c.Ch)
		}
	}
	return sb.String()
}

// On a narrow screen a long window list must not hide the reconnect state.
func TestStatusKeepsReconnectVisibleWhenNarrow(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.view.Label = "a-long-session-name"
	for i := 0; i < 6; i++ {
		a.view.Windows = append(a.view.Windows, rexapi.Window{WindowID: fmt.Sprint("x", i), Label: "window"})
	}
	a.reconnecting = true
	a.pending = []input.Key{{Rune: 'q', Mods: input.ModAlt}}
	got := statusLine(a, 32)
	if !strings.Contains(got, "reconnecting… [alt+q]") {
		t.Fatalf("status %q lost the reconnect state", got)
	}
	if n := len([]rune(got)); n != 32 {
		t.Fatalf("status is %d cells, want 32", n)
	}
}

// A notice is cut, not the mode: copy mode still takes the keys, so the
// status line must say so, also on a narrow screen.
func TestStatusKeepsModeWhenNarrow(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.copy = &copyMode{}
	a.msg = "selection cleared: the pane was resized"
	if got := statusLine(a, 36); !strings.HasPrefix(got, " copy ") || !strings.Contains(got, "selection cleared") {
		t.Fatalf("status %q: want the mode and the cut notice", got)
	}
	a.reconnecting = true
	if got := statusLine(a, 36); !strings.HasPrefix(got, " copy ") || !strings.Contains(got, "reconnecting… selection") {
		t.Fatalf("status %q: want the mode, the reconnect state and the cut notice", got)
	}
}

func TestStatusKeepsCombiningMarks(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.view.Windows[0].Label = "Café"
	f := screen.NewFrame(40, 3)
	a.drawStatus(f)
	var sb strings.Builder
	for x := 0; x < 40; x++ {
		sb.WriteString(f.At(x, 2).Ch)
	}
	if !strings.Contains(sb.String(), "Café") {
		t.Fatalf("status %q lost the combining mark", sb.String())
	}
	// Cut right after the base rune: the mark must come along with it.
	g := screen.NewFrame(10, 1)
	if end := textUpTo(g, 0, 0, 4, "Café!", ""); end != 4 || g.At(3, 0).Ch != "é" {
		t.Fatalf("cut at the base rune: end %d, cell %q", end, g.At(3, 0).Ch)
	}
}

// A release after a window switch still reaches the program that got the
// press, or it would stay in a drag.
func TestReleaseReachesProgramAfterWindowSwitch(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	// Switch to a second window; "left" is not shown any more.
	other := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "other"}
	a.panes["other"] = &pane.Pane{BlockID: "other"}
	v := *a.view
	v.Windows = append(append([]rexapi.Window(nil), v.Windows...), rexapi.Window{WindowID: "w2", FocusedBlockID: "other",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: other}}})
	v.ActiveWindowID = "w2"
	a.applyView(&v)
	if _, shown := a.placedBlock("left"); shown {
		t.Fatal("test setup: left is still shown")
	}
	a.handleMouse(input.Mouse{X: 2, Y: 2})
	want := []string{"press:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	last := (*log)[len(*log)-1].payload
	if last["block_id"] != "left" {
		t.Fatalf("release went to %v, want left", last["block_id"])
	}
}

// outage drops the connection and brings it back, as startReconnect and
// finishReconnect do around a reconnect.
func outage(a *app, during func()) {
	a.beginOutage()
	if during != nil {
		during()
	}
	a.reconnecting = false
	a.sendOwed()
}

// Pressed before a control drop, released during it: the program gets the
// release once the connection is back.
func TestReleaseDuringOutageIsSentAfterRecovery(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	outage(a, func() {
		a.handleMouse(input.Mouse{X: 3, Y: 2})
		if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left"}) {
			t.Fatalf("sent during the outage: %v", got)
		}
	})
	want := []string{"press:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Pressed during the drop, released after it: the program never saw the
// press, so it must not get the release.
func TestPressDuringOutageNeverReachesProgram(t *testing.T) {
	a, log := mouseApp(t)
	outage(a, func() {
		a.handleMouse(input.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	})
	a.handleMouse(input.Mouse{Button: 2, X: 2, Y: 2})
	if got := buttons(*log); len(got) != 0 {
		t.Fatalf("program got %v for a press made during the outage", got)
	}
}

// Released and pressed again during one outage: the program gets exactly
// one release for its press, and the new press stays with trex.
func TestSecondPressDuringOutageKeepsOwedRelease(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	outage(a, func() {
		a.handleMouse(input.Mouse{X: 2, Y: 2})
		a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	})
	a.handleMouse(input.Mouse{X: 2, Y: 2})
	want := []string{"press:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Still held when the connection comes back: the gesture ends with one
// release at its last position, and the real release later goes nowhere.
func TestHeldAcrossOutageIsReleasedOnce(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 4, Y: 2})
	outage(a, nil)
	a.handleMouse(input.Mouse{X: 9, Y: 2})
	want := []string{"press:left", "motion:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	last := (*log)[len(*log)-1].payload["event"].(map[string]any)["payload"].(map[string]any)
	if last["x"] != 4 {
		t.Fatalf("release at x=%v, want 4 (the last drag position)", last["x"])
	}
}

// A resize before or during the outage moves the pane: the release still
// goes to the last drag position in the pane, not to the old host position
// mapped into the new layout.
func TestOwedReleaseKeepsPositionAcrossResize(t *testing.T) {
	t.Run("during", func(t *testing.T) { testOwedReleaseAcrossResize(t, false) })
	t.Run("before", func(t *testing.T) { testOwedReleaseAcrossResize(t, true) })
}

func testOwedReleaseAcrossResize(t *testing.T, before bool) {
	a, log := testApp(t, twoPanes(), "right")
	resize := func() {
		a.sizeHook = func() term.Size { return term.Size{Cols: 121, Rows: 25} }
		a.relayout()
	}
	tracking := testPane(t, "\x1b[?1000h\x1b[?1002h\x1b[?1006h")
	tracking.BlockID = "right"
	a.panes["right"] = tracking
	a.relayout()
	*log = nil
	a.handleMouse(input.Mouse{Press: true, X: 50, Y: 2})
	a.handleMouse(input.Mouse{Press: true, Motion: true, X: 55, Y: 3})
	drag := (*log)[len(*log)-1].payload["event"].(map[string]any)["payload"].(map[string]any)
	if before {
		resize()
		outage(a, nil)
	} else {
		outage(a, resize)
	}
	want := []string{"press:left", "motion:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	rel := (*log)[len(*log)-1].payload["event"].(map[string]any)["payload"].(map[string]any)
	if rel["x"] != drag["x"] || rel["y"] != drag["y"] {
		t.Fatalf("release at %v,%v, want the last drag at %v,%v", rel["x"], rel["y"], drag["x"], drag["y"])
	}
}

// A block that leaves the view may only be detached, with its program
// still running: its release must still reach it.
func TestDetachedBlockStillGetsItsRelease(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, Button: 1, X: 25, Y: 7})
	only := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "right"}
	v := *a.view
	v.Windows = []rexapi.Window{{WindowID: "w", FocusedBlockID: "right",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: only}}}}
	a.applyView(&v) // "left" is detached: gone from the view, not closed
	a.handleMouse(input.Mouse{Button: 1, X: 26, Y: 7})
	want := []string{"press:middle", "release:middle"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := (*log)[len(*log)-1].payload["block_id"]; got != "left" {
		t.Fatalf("release went to %v, want left", got)
	}
}

// A closed block takes its mouse state with it.
func TestClosedBlockDropsMouseState(t *testing.T) {
	a, _ := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, X: 2, Y: 2})
	a.beginOutage() // owed
	a.handleMouse(input.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	a.fetchIn = true // a view fetch is running, so none starts (no server here)
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_closed",
		Payload: []byte(`{"block_id":"left"}`)})
	if len(a.held) != 0 || len(a.owed) != 0 {
		t.Fatalf("held=%v owed=%v after block_closed", a.held, a.owed)
	}
}

// When trex quits, a program still holding a button gets its release, for
// example after detaching the last pane closed the last window.
func TestQuitReleasesHeldButtons(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(input.Mouse{Press: true, Button: 1, X: 25, Y: 7})
	a.leaveEnded(a.sid, "session has no windows", "", nil) // the last window closed
	if a.quit == "" {
		t.Fatal("trex did not quit with no windows")
	}
	a.releaseAll()
	want := []string{"press:middle", "release:middle"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A click on local scrollback must not reach the program: the program
// would act at that cell of its live screen, which the user cannot see.
func TestClickOnScrollbackStaysLocal(t *testing.T) {
	a, log := mouseApp(t)
	p := a.panes["left"]
	for i := 0; i < 80; i++ {
		p.Term.VTWrite([]byte(fmt.Sprintf("HISTORY_%03d\r\n", i)))
	}
	a.handleMouse(input.Mouse{Press: true, Wheel: -1, X: 2, Y: 2, Mods: input.ModShift}) // into history
	if !p.ShowsHistory() {
		t.Fatal("test setup: the pane does not show history")
	}
	a.handleMouse(input.Mouse{Press: true, X: 5, Y: 11})
	a.handleMouse(input.Mouse{X: 5, Y: 11})
	a.handleMouse(input.Mouse{Press: true, Wheel: 1, X: 2, Y: 2}) // scrolls history, too
	if got := events(*log); len(got) != 0 {
		t.Fatalf("sent %v while the pane showed history", got)
	}
	_ = p.Term.ScrollViewportBottom()
	a.handleMouse(input.Mouse{Press: true, X: 5, Y: 11})
	if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left"}) {
		t.Fatalf("back on the live screen: sent %v, want the press", got)
	}
}
