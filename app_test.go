package main

import (
	"context"
	"testing"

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
	a := &app{
		ctx:     context.Background(),
		sid:     "session:test",
		panes:   map[string]*pane{},
		opening: map[string]pendingOpen{},
		owned:   map[string]bool{},
		sendHook: func(m string, p map[string]any) {
			log = append(log, sent{m, p})
		},
		sizeHook: func() tide.Size { return tide.Size{Cols: 81, Rows: 25} },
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
