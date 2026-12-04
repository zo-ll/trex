package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

type sent struct {
	method  string
	payload map[string]any
}

// testApp returns an app with one window of the given layout, a pane for
// every block that is already "open", and hooks that record sends.
func testApp(t *testing.T, layout *rexapi.Node, focused string) (*app, *[]sent) {
	t.Helper()
	var log []sent
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // ends the app's goroutines, as quitting does
	a := &app{
		ctx:     ctx,
		sid:     "session:test",
		panes:   map[string]*pane{},
		opening: map[string]pendingOpen{},
		owned:   map[string]bool{},
		sendHook: func(m string, p map[string]any) {
			log = append(log, sent{m, p})
		},
		// Requests sent with start are logged too, and confirmed at once.
		startHook: func(m string, p map[string]any) <-chan error {
			log = append(log, sent{m, p})
			res := make(chan error, 1)
			res <- nil
			return res
		},
		confirmCh: make(chan releaseConfirm, 64),
		sizeHook:  func() tide.Size { return tide.Size{Cols: 81, Rows: 25} },
	}
	for _, lf := range layout.Leaves() {
		a.panes[lf.BlockID] = &pane{blockID: lf.BlockID}
		a.owned[lf.BlockID] = true
	}
	a.view = &rexapi.View{SessionID: "session:test", ActiveWindowID: "w", Windows: []rexapi.Window{{
		WindowID: "w", FocusedBlockID: focused,
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: layout}},
	}}}
	return a, &log
}

func twoPanes() *rexapi.Node {
	return &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{
		Direction: "horizontal",
		Before:    &rexapi.Node{Rect: [4]float64{0, 0, 0.5, 1}, BlockID: "left"},
		After:     &rexapi.Node{Rect: [4]float64{0.5, 0, 0.5, 1}, BlockID: "right"},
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
	streamClosed := false
	a.handlePane(paneMsg{blockID: "right", worker: 7, opened: true, cancel: func() { streamClosed = true }})
	if !streamClosed {
		t.Error("late stream of a removed block was not closed")
	}
	if _, ok := a.panes["right"]; ok {
		t.Error("removed block got a pane")
	}
}

// Data from a cancelled worker must not reach the pane its successor
// feeds.
func TestDataFromOldWorkerIgnored(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	p := a.panes["left"]
	p.worker = 2
	p.snap = []byte{}
	a.handlePane(paneMsg{blockID: "left", worker: 1, data: []byte("GHOSTSNP")})
	if len(p.snap) != 0 {
		t.Fatal("data from an old worker reached the pane")
	}
	a.handlePane(paneMsg{blockID: "left", worker: 2, data: []byte("GHOSTSNP")})
	if string(p.snap) != "GHOSTSNP" {
		t.Fatal("data from the current worker did not reach the pane")
	}
}

// mouseApp has two panes; the program in "left" tracks the mouse.
func mouseApp(t *testing.T) (*app, *[]sent) {
	t.Helper()
	a, log := testApp(t, twoPanes(), "left")
	tracking := testPane(t, "\x1b[?1000h\x1b[?1002h\x1b[?1006h")
	tracking.blockID = "left"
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
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, Motion: true, X: 60, Y: 3}) // drag out of the pane
	a.handleMouse(tide.Mouse{X: 60, Y: 3})
	want := []string{"mouse:press", "mouse:motion", "mouse:release"}
	if got := events(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestShiftPressKeepsItsReleaseFromTheProgram(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2, Mods: tide.ModShift})
	a.handleMouse(tide.Mouse{X: 2, Y: 2}) // released after Shift was let go
	if got := events(*log); len(got) != 0 {
		t.Fatalf("program got %v for a press it never saw", got)
	}
}

func TestShiftWheelDuringDragStaysLocal(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, Wheel: 1, X: 2, Y: 2, Mods: tide.ModShift})
	a.handleMouse(tide.Mouse{Press: true, Wheel: 1, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	want := []string{"mouse:press", "wheel:<nil>", "mouse:release"}
	if got := events(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v (Shift+wheel must stay local)", got, want)
	}
}

func TestNoTrackingKeepsMouseLocal(t *testing.T) {
	a, log := mouseApp(t)
	a.panes["left"].term.VTWrite([]byte("\x1b[?1000l\x1b[?1002l"))
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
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
	a.handleMouse(tide.Mouse{Press: true, Button: 0, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Button: 2, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, Motion: true, Button: 0, X: 3, Y: 2})
	a.handleMouse(tide.Mouse{Button: 0, X: 3, Y: 2})
	want := []string{"press:left", "press:right", "release:right", "motion:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPressOutsidePanesIsNotDraggedIn(t *testing.T) {
	a, log := mouseApp(t)
	status := a.hostSize().Rows - 1
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: status})
	a.handleMouse(tide.Mouse{Press: true, Motion: true, X: 2, Y: 2}) // drag into the pane
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	if got := buttons(*log); len(got) != 0 {
		t.Fatalf("program got %v for a press on the status line", got)
	}
}

func statusLine(a *app, cols int) string {
	f := tide.NewFrame(cols, 3)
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
	a.table = "prefix"
	got := statusLine(a, 32)
	if !strings.Contains(got, "reconnecting… [M-q ]") {
		t.Fatalf("status %q lost the reconnect state", got)
	}
	if n := len([]rune(got)); n != 32 {
		t.Fatalf("status is %d cells, want 32", n)
	}
}

func TestStatusKeepsCombiningMarks(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.view.Windows[0].Label = "Café"
	f := tide.NewFrame(40, 3)
	a.drawStatus(f)
	var sb strings.Builder
	for x := 0; x < 40; x++ {
		sb.WriteString(f.At(x, 2).Ch)
	}
	if !strings.Contains(sb.String(), "Café") {
		t.Fatalf("status %q lost the combining mark", sb.String())
	}
	// Cut right after the base rune: the mark must come along with it.
	g := tide.NewFrame(10, 1)
	if end := textUpTo(g, 0, 0, 4, "Café!", ""); end != 4 || g.At(3, 0).Ch != "é" {
		t.Fatalf("cut at the base rune: end %d, cell %q", end, g.At(3, 0).Ch)
	}
}

// A release after a window switch still reaches the program that got the
// press, or it would stay in a drag.
func TestReleaseReachesProgramAfterWindowSwitch(t *testing.T) {
	a, log := mouseApp(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	// Switch to a second window; "left" is not shown any more.
	other := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "other"}
	a.panes["other"] = &pane{blockID: "other"}
	v := *a.view
	v.Windows = append(append([]rexapi.Window(nil), v.Windows...), rexapi.Window{WindowID: "w2", FocusedBlockID: "other",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: other}}})
	v.ActiveWindowID = "w2"
	a.applyView(&v)
	if _, shown := a.placedBlock("left"); shown {
		t.Fatal("test setup: left is still shown")
	}
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	want := []string{"press:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	last := (*log)[len(*log)-1].payload
	if last["block_id"] != "left" {
		t.Fatalf("release went to %v, want left", last["block_id"])
	}
}

// settle runs settleMouse with sends that fail while failCalls > 0, and
// applies each answer as the main loop would, until settling stops. It
// returns the releases confirmed in this round.
func settle(t *testing.T, a *app, failCalls *int) []string {
	t.Helper()
	var confirmed []string
	a.startHook = func(method string, p map[string]any) <-chan error {
		res := make(chan error, 1)
		if *failCalls > 0 {
			*failCalls--
			res <- errors.New("control connection closed")
		} else {
			confirmed = append(confirmed, buttons([]sent{{method, p}})...)
			res <- nil
		}
		return res
	}
	a.settleMouse()
	for a.settling {
		a.handleSettled(recv(t, a.settleCh, "a replay result"))
	}
	return confirmed
}

func mouseAppWithSettle(t *testing.T) (*app, *[]sent) {
	a, log := mouseApp(t)
	a.settleCh = make(chan settleResult, 1)
	return a, log
}

// Pressed before a control drop, released during it: the program must get
// the release once the connection is back.
func TestReleaseDuringOutageIsSentAfterRecovery(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.beginOutage()
	a.handleMouse(tide.Mouse{X: 3, Y: 2})
	if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left"}) {
		t.Fatalf("sent during the outage: %v", got)
	}
	a.reconnecting = false
	fail := 0
	if got := settle(t, a, &fail); !reflect.DeepEqual(got, []string{"release:left"}) {
		t.Fatalf("settled %v, want [release:left]", got)
	}
	if len(a.owed) != 0 {
		t.Fatalf("still owed: %v", a.owed)
	}
}

// Pressed during the drop, released after it: the program never saw the
// press, so it must not get the release.
func TestPressDuringOutageNeverReachesProgram(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.beginOutage()
	a.handleMouse(tide.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	a.reconnecting = false
	fail := 0
	settled := settle(t, a, &fail)
	a.handleMouse(tide.Mouse{Button: 2, X: 2, Y: 2})
	if got := append(buttons(*log), settled...); len(got) != 0 {
		t.Fatalf("program got %v for a press made during the outage", got)
	}
}

// Released and pressed again during one outage: the new local press must
// not erase the release the program is owed.
func TestSecondPressDuringOutageKeepsOwedRelease(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.beginOutage()
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2}) // a new click, same button
	a.reconnecting = false
	fail := 0
	if got := settle(t, a, &fail); !reflect.DeepEqual(got, []string{"release:left"}) {
		t.Fatalf("settled %v, want [release:left]", got)
	}
	a.handleMouse(tide.Mouse{X: 2, Y: 2}) // the new click's release stays local
	if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left"}) {
		t.Fatalf("sent %v, want only the first press", got)
	}
}

// The connection drops again while an owed release is on its way: it must
// stay owed and go out after the next recovery.
func TestOwedReleaseSurvivesSecondDrop(t *testing.T) {
	a, _ := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, Button: 2, X: 2, Y: 2})
	a.beginOutage()
	a.reconnecting = false
	fail := 1
	if got := settle(t, a, &fail); len(got) != 0 {
		t.Fatalf("confirmed %v on a dropped connection", got)
	}
	a.beginOutage() // the second drop
	a.reconnecting = false
	if got := settle(t, a, &fail); !reflect.DeepEqual(got, []string{"release:right"}) {
		t.Fatalf("settled %v after the second recovery, want [release:right]", got)
	}
	if len(a.owed) != 0 {
		t.Fatalf("still owed: %v", a.owed)
	}
}

// While owed releases are on their way, new presses stay with trex, so they
// cannot reach the program before the releases.
func TestNoNewProgramInputWhileSettling(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.settling = true
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	if got := buttons(*log); len(got) != 0 {
		t.Fatalf("sent %v while settling", got)
	}
}

// pendingStarts makes start requests wait for an answer that never comes,
// as when the connection drops while they are on their way.
func pendingStarts(a *app, log *[]sent) {
	a.startHook = func(m string, p map[string]any) <-chan error {
		*log = append(*log, sent{m, p})
		return make(chan error) // never answered
	}
}

// A release on its way when the connection drops must be sent again after
// recovery; the program may never have got it.
func TestReleaseInFlightIsResentAfterDrop(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	pendingStarts(a, log)
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 20, Y: 5})
	a.handleMouse(tide.Mouse{Button: 1, X: 21, Y: 5}) // sent, never confirmed
	a.beginOutage()
	a.reconnecting = false
	fail := 0
	if got := settle(t, a, &fail); !reflect.DeepEqual(got, []string{"release:middle"}) {
		t.Fatalf("settled %v, want [release:middle]", got)
	}
}

// A release the server confirmed is not sent again after a drop.
func TestConfirmedReleaseIsNotResent(t *testing.T) {
	a, _ := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	a.handleConfirm(recv(t, a.confirmCh, "a release confirmation"))
	a.beginOutage()
	a.reconnecting = false
	fail := 0
	if got := settle(t, a, &fail); len(got) != 0 {
		t.Fatalf("resent %v after it was confirmed", got)
	}
}

// Waiting for a release's confirmation must not hold back the next click,
// or a fast double-click would lose its second click.
func TestDoubleClickNotHeldBackByConfirmation(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	pendingStarts(a, log)
	for i := 0; i < 2; i++ {
		a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
		a.handleMouse(tide.Mouse{X: 2, Y: 2})
	}
	want := []string{"press:left", "release:left", "press:left", "release:left"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// controlledStarts lets a test answer each started request itself.
func controlledStarts(a *app, log *[]sent) *[]chan error {
	var answers []chan error
	a.startHook = func(m string, p map[string]any) <-chan error {
		*log = append(*log, sent{m, p})
		ch := make(chan error, 1)
		answers = append(answers, ch)
		return ch
	}
	return &answers
}

func releaseX(t *testing.T, got []sent) any {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("settled %d events, want 1", len(got))
	}
	return got[0].payload["event"].(map[string]any)["payload"].(map[string]any)["x"]
}

// settleLog is settle, but returns the full requests.
func settleLog(t *testing.T, a *app) []sent {
	t.Helper()
	var out []sent
	a.startHook = func(m string, p map[string]any) <-chan error {
		out = append(out, sent{m, p})
		res := make(chan error, 1)
		res <- nil
		return res
	}
	a.settleMouse()
	for a.settling {
		a.handleSettled(recv(t, a.settleCh, "a replay result"))
	}
	return out
}

// An unconfirmed release must not replace a newer held gesture of the same
// button: the recovery release goes where the newer gesture is.
func TestNewerGestureWinsOverUnconfirmedRelease(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	controlledStarts(a, log) // the first release is never answered
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 30, Y: 7})
	a.handleMouse(tide.Mouse{Button: 1, X: 30, Y: 7})
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 35, Y: 18})
	a.beginOutage()
	a.reconnecting = false
	if x := releaseX(t, settleLog(t, a)); x != 35 {
		t.Fatalf("recovery release at x=%v, want 35 (the newer press)", x)
	}
}

// A confirmation that arrived before the outage was handled must keep the
// release from being sent again.
func TestQueuedConfirmationPreventsReplay(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	answers := controlledStarts(a, log)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	(*answers)[0] <- nil // the server confirms ...
	deadline := time.Now().Add(2 * time.Second)
	for len(a.confirmCh) == 0 { // ... and the confirmation is queued
		if time.Now().After(deadline) {
			t.Fatal("the confirmation of the first release never arrived")
		}
		time.Sleep(time.Millisecond)
	}
	a.beginOutage() // the drop is handled first
	a.reconnecting = false
	if got := settleLog(t, a); len(got) != 0 {
		t.Fatalf("replayed a confirmed release: %v", got)
	}
}

// A confirmation that arrives after the drop moved its release to the
// owed list clears it; one for an older release leaves a newer gesture.
func TestLateConfirmationClearsOnlyItsRelease(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	answers := controlledStarts(a, log)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	a.beginOutage()
	(*answers)[0] <- nil
	a.handleConfirm(recv(t, a.confirmCh, "a release confirmation"))
	if len(a.owed) != 0 {
		t.Fatalf("late confirmation did not clear its release: %v", a.owed)
	}

	b, log2 := mouseAppWithSettle(t)
	answers2 := controlledStarts(b, log2)
	b.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	b.handleMouse(tide.Mouse{X: 2, Y: 2})
	b.handleMouse(tide.Mouse{Press: true, X: 4, Y: 2}) // newer, still held
	b.beginOutage()
	(*answers2)[0] <- nil // confirms the older release only
	b.handleConfirm(recv(t, b.confirmCh, "a release confirmation"))
	b.reconnecting = false
	if x := releaseX(t, settleLog(t, b)); x != 4 {
		t.Fatalf("recovery release at x=%v, want 4 (the newer press)", x)
	}
}

// A release for a block that was closed meanwhile is answered with
// not_found: that ends it, it must not wait for the next outage.
func TestReleaseForClosedBlockIsDropped(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	answers := controlledStarts(a, log)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})
	(*answers)[0] <- &rexapi.Error{Code: "not_found", Status: 404}
	a.handleConfirm(recv(t, a.confirmCh, "a release confirmation"))
	if len(a.unconfirmed) != 0 {
		t.Fatalf("release for a closed block kept: %v", a.unconfirmed)
	}
}

// A block that leaves the view may only be detached, with its program
// still running: the release it is owed must still reach it.
func TestDetachedBlockStillGetsItsRelease(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 25, Y: 7})
	only := &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: "right"}
	v := *a.view
	v.Windows = []rexapi.Window{{WindowID: "w", FocusedBlockID: "right",
		Layers: []rexapi.Layer{{Kind: "tiled", Layout: only}}}}
	a.applyView(&v) // "left" is detached: gone from the view, not closed
	a.handleMouse(tide.Mouse{Button: 1, X: 26, Y: 7})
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
	a, log := mouseAppWithSettle(t)
	controlledStarts(a, log)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.handleMouse(tide.Mouse{X: 2, Y: 2})                         // unconfirmed
	a.handleMouse(tide.Mouse{Press: true, Button: 2, X: 2, Y: 2}) // held
	a.fetchIn = true                                              // a view fetch is running, so none starts (no server here)
	a.handleEvent(rexapi.Event{SessionID: a.sid, Type: "block_closed",
		Payload: []byte(`{"block_id":"left"}`)})
	if len(a.held) != 0 || len(a.unconfirmed) != 0 {
		t.Fatalf("held=%v unconfirmed=%v after block_closed", a.held, a.unconfirmed)
	}
}

// A confirmation processed while an earlier replay waits for its answer
// must stop the replay of its own release.
func TestConfirmationStopsQueuedReplay(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	answers := controlledStarts(a, log)
	for _, b := range []int{0, 1} { // two releases, both on their way
		a.handleMouse(tide.Mouse{Press: true, Button: b, X: 2, Y: 2})
		a.handleMouse(tide.Mouse{Button: b, X: 2, Y: 2})
	}
	a.beginOutage()
	a.reconnecting = false
	before := len(*log)
	a.settleMouse() // replays the left release first; it waits
	if got := buttons((*log)[before:]); !reflect.DeepEqual(got, []string{"release:left"}) {
		t.Fatalf("first replay: %v", got)
	}
	(*answers)[1] <- nil // the original middle release is confirmed ...
	a.handleConfirm(recv(t, a.confirmCh, "a release confirmation"))
	(*answers)[len(*answers)-1] <- nil // ... then the left replay's answer
	a.handleSettled(recv(t, a.settleCh, "a replay result"))
	if got := buttons((*log)[before:]); !reflect.DeepEqual(got, []string{"release:left"}) {
		t.Fatalf("replays %v, want only the left one", got)
	}
	if a.settling || len(a.owed) != 0 {
		t.Fatalf("settling=%v owed=%v", a.settling, a.owed)
	}
}

// When trex quits, a program still holding a button gets its release, for
// example after detaching the last pane closed the last window.
func TestQuitReleasesHeldButtons(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 25, Y: 7})
	a.applyView(&rexapi.View{SessionID: a.sid}) // the last window closed
	if a.quit == "" {
		t.Fatal("trex did not quit with no windows")
	}
	a.releaseAll(time.Second)
	want := []string{"press:middle", "release:middle"}
	if got := buttons(*log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// recv receives from ch, or fails the test with what did not arrive.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not arrive within 2 s", what)
		var zero T
		return zero
	}
}

// On quit, a newer held gesture replaces an older unconfirmed release of
// the same button: one release, at the newer position.
func TestQuitSendsOneReleasePerButton(t *testing.T) {
	a, log := mouseAppWithSettle(t)
	controlledStarts(a, log) // the first release is never answered
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 30, Y: 7})
	a.handleMouse(tide.Mouse{Button: 1, X: 30, Y: 7})
	a.handleMouse(tide.Mouse{Press: true, Button: 1, X: 35, Y: 18})
	before := len(*log)
	a.releaseAll(10 * time.Millisecond)
	quit := (*log)[before:]
	if len(quit) != 1 {
		t.Fatalf("sent %d releases on quit, want 1: %v", len(quit), buttons(quit))
	}
	if x := quit[0].payload["event"].(map[string]any)["payload"].(map[string]any)["x"]; x != 35 {
		t.Fatalf("quit release at x=%v, want 35 (the newer press)", x)
	}
}

// A click on local scrollback must not reach the program: the program
// would act at that cell of its live screen, which the user cannot see.
func TestClickOnScrollbackStaysLocal(t *testing.T) {
	a, log := mouseApp(t)
	p := a.panes["left"]
	for i := 0; i < 80; i++ {
		p.term.VTWrite([]byte(fmt.Sprintf("HISTORY_%03d\r\n", i)))
	}
	a.handleMouse(tide.Mouse{Press: true, Wheel: -1, X: 2, Y: 2, Mods: tide.ModShift}) // into history
	if !p.showsHistory() {
		t.Fatal("test setup: the pane does not show history")
	}
	a.handleMouse(tide.Mouse{Press: true, X: 5, Y: 11})
	a.handleMouse(tide.Mouse{X: 5, Y: 11})
	a.handleMouse(tide.Mouse{Press: true, Wheel: 1, X: 2, Y: 2}) // scrolls history, too
	if got := events(*log); len(got) != 0 {
		t.Fatalf("sent %v while the pane showed history", got)
	}
	_ = p.term.ScrollViewportBottom()
	a.handleMouse(tide.Mouse{Press: true, X: 5, Y: 11})
	if got := buttons(*log); !reflect.DeepEqual(got, []string{"press:left"}) {
		t.Fatalf("back on the live screen: sent %v, want the press", got)
	}
}
