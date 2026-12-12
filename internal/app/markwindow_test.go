package app

import (
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// leaf is a layout of one block.
func leaf(id string) *rexapi.Node {
	return &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, BlockID: id}
}

// window is a window whose layers have the given layouts: the first is
// tiled, the others float, and a "min:" prefix minimizes one.
func window(id string, blocks ...string) rexapi.Window {
	w := rexapi.Window{WindowID: id, FocusedBlockID: blocks[0]}
	for i, b := range blocks {
		l := rexapi.Layer{Kind: "tiled", Layout: leaf(b)}
		if i > 0 {
			l.Kind = "floating"
		}
		if len(b) > 4 && b[:4] == "min:" {
			l.Layout, l.State = leaf(b[4:]), "minimized"
		}
		w.Layers = append(w.Layers, l)
	}
	return w
}

// markApp shows view v of session sid, as a new view from the server.
func markApp(t *testing.T, sid string, v *rexapi.View) *app {
	t.Helper()
	a, _ := testApp(t, leaf("x"), "x")
	a.sid = sid
	a.applyView(v)
	return a
}

// output marks the window of block id as output in it does, and reports
// whether that wants a redraw.
func output(a *app, id string) bool {
	a.dirty = false
	a.markWindow(id, func(m winMarks) winMarks { m.activity = true; return m })
	return a.dirty
}

// The windows of all panes of a window are found: tiled, floating,
// minimized and zoomed ones. Output in the active window, or of a block that
// the view does not have, marks nothing.
func TestMarkFindsEveryPane(t *testing.T) {
	zoomed := window("w2", "tiled", "float", "min:hidden")
	zoomed.ZoomedBlockID = "tiled"
	v := &rexapi.View{SessionID: "s", ActiveWindowID: "w1", Windows: []rexapi.Window{window("w1", "here"), zoomed}}
	a := markApp(t, "s", v)
	for _, id := range []string{"tiled", "float", "hidden"} {
		delete(a.shownState().marks, "w2")
		if !output(a, id) || !a.shownState().marks["w2"].activity {
			t.Errorf("output of %s does not mark its window", id)
		}
		if output(a, id) {
			t.Errorf("output of %s redraws for a mark that is there", id)
		}
	}
	for _, id := range []string{"here", "gone"} {
		if output(a, id) || len(a.shownState().marks) != 1 {
			t.Errorf("output of %s: marks %v", id, a.shownState().marks)
		}
	}
	// The user goes to the window: its mark goes, and its output sets none.
	v2 := *v
	v2.ActiveWindowID = "w2"
	a.applyView(&v2)
	if output(a, "float") || a.shownState().marks["w2"].activity {
		t.Error("the active window has a mark")
	}
}

// A block that moves marks its new window, and one that closes, or that is
// in the session that trex left, marks nothing.
func TestMarkFollowsTheView(t *testing.T) {
	v := &rexapi.View{SessionID: "s", ActiveWindowID: "w1", Windows: []rexapi.Window{window("w1", "a"), window("w2", "b", "m"), window("w3", "c")}}
	a := markApp(t, "s", v)
	moved := &rexapi.View{SessionID: "s", ActiveWindowID: "w1", Windows: []rexapi.Window{window("w1", "a"), window("w2", "b"), window("w3", "c", "m")}}
	a.applyView(moved)
	if output(a, "m"); !a.shownState().marks["w3"].activity || a.shownState().marks["w2"].activity {
		t.Errorf("after the move: marks %v", a.shownState().marks)
	}
	closed := &rexapi.View{SessionID: "s", ActiveWindowID: "w1", Windows: []rexapi.Window{window("w1", "a"), window("w2", "b")}}
	a.applyView(closed)
	if output(a, "m") || output(a, "c") {
		t.Errorf("a closed block marks: %v", a.shownState().marks)
	}
	// Another session, with its own windows.
	a.sid = "s2"
	a.applyView(&rexapi.View{SessionID: "s2", ActiveWindowID: "v1", Windows: []rexapi.Window{window("v1", "p"), window("v2", "q")}})
	if output(a, "b") || len(a.shownState().marks) != 0 {
		t.Errorf("a block of the old session marks: %v", a.shownState().marks)
	}
	if !output(a, "q") || !a.shownState().marks["v2"].activity {
		t.Error("a block of the new session does not mark")
	}
	if len(a.blockWindow) != 2 {
		t.Errorf("the index holds %v", a.blockWindow)
	}
}

// A view without windows leaves no block in the index. (applyView of such a
// view also ends the session, which needs a server.)
func TestMarkAfterAnEmptySession(t *testing.T) {
	a := markApp(t, "s", &rexapi.View{SessionID: "s", ActiveWindowID: "w1", Windows: []rexapi.Window{window("w1", "a"), window("w2", "b")}})
	if a.blocksOf != a.view {
		t.Error("applyView did not make the index")
	}
	a.view = &rexapi.View{SessionID: "s"}
	if output(a, "b") || a.windowOf("b") != nil || len(a.blockWindow) != 0 {
		t.Errorf("the index holds %v", a.blockWindow)
	}
}
