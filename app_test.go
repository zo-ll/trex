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
