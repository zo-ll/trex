//go:build integration

package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// stackServer is an app whose requests for the layout go to a real server.
type stackServer struct {
	*testing.T
	a       *app
	sock    string
	call    func(method string, args map[string]any)
	pane    map[string]any // the layout of a new pane
	changes bool
}

func newStackServer(t *testing.T) *stackServer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	sock := scratchServer(t, "")
	c, err := rexapi.Dial(ctx, sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	a, _ := testApp(t, twoPanes(), "left")
	s := &stackServer{T: t, a: a, sock: sock, pane: map[string]any{"block": map[string]any{"flavor": session.ShellFlavor,
		"options": map[string]any{"shell": "none", "command": []string{"sleep", "60"}}}}}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{"initial_windows": []any{map[string]any{"layout": s.pane}}}, &created); err != nil {
		t.Fatal(err)
	}
	a.c, a.sid, a.view = c, created.SessionID, nil
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": a.sid}, nil); err != nil {
		t.Fatal(err)
	}
	s.call = func(method string, args map[string]any) {
		t.Helper()
		args["session_id"] = a.sid
		if args["layout"] != nil {
			args["layout"] = s.pane
		}
		var res struct {
			Revision int64 `json:"revision"`
		}
		if err := c.Call(ctx, method, args, &res); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if changesView[method] {
			a.changed = max(a.changed, res.Revision) // as sendChange does
		}
	}
	a.sendHook = func(method string, args map[string]any) {
		if changesView[method] || method == "session.resize_pane" {
			s.changes = true
			s.call(method, args)
		}
	}
	s.settle()
	return s
}

// settle reads the view until trex changes nothing more, as events do.
func (s *stackServer) settle() {
	s.Helper()
	for s.changes = true; s.changes; {
		s.changes = false
		var v rexapi.View
		if err := s.a.c.Call(s.a.ctx, "session.view", map[string]any{"session_id": s.a.sid}, &v); err != nil {
			s.Fatal(err)
		}
		s.a.applyView(&v)
	}
}

// split makes a pane without trex, as another client does.
func (s *stackServer) split(anchor, direction string, ratio float64) {
	s.Helper()
	s.call("session.new_split", map[string]any{"anchor_id": anchor, "direction": direction,
		"side": "after", "ratio": ratio, "layout": s.pane, "focus": true})
	s.settle()
}

func (s *stackServer) close(id string) {
	s.Helper()
	s.call("block.close", map[string]any{"block_id": id})
	s.settle()
}

// panes returns the tiled panes of window i.
func (s *stackServer) panes(i int) []string { return layout.Blocks(s.a.view.Windows[i].Tiled()) }

func (s *stackServer) newWindow() {
	s.Helper()
	s.call("session.new_window", map[string]any{"layout": s.pane})
	s.settle()
}

func (s *stackServer) focus(i int) {
	s.Helper()
	s.call("session.focus_window", map[string]any{"window_id": s.a.view.Windows[i].WindowID})
	s.settle()
}

// A master keeps the width that it has when trex starts: the user resized it
// before a detach, or in another client.
func TestStackKeepsWidthFromBefore(t *testing.T) {
	s := newStackServer(t)
	s.split(s.panes(0)[0], "horizontal", .7)
	s.a.stacks = map[string]*stack{} // a new trex
	s.settle()
	s.a.splitPane(nil)
	s.settle()
	if tiled := s.a.view.Windows[0].Tiled(); !layout.IsExact(tiled, .7) || len(s.panes(0)) != 3 {
		t.Errorf("the master has the share %v, want 0.7", tiled.Split.Ratio)
	}
}

// A layout that the user made by hand keeps its sizes when a pane closes.
func TestStackLeavesOtherLayouts(t *testing.T) {
	s := newStackServer(t)
	s.split(s.panes(0)[0], "horizontal", .5)
	s.split(s.panes(0)[1], "vertical", .7)
	s.split(s.panes(0)[2], "vertical", .5)
	s.close(s.panes(0)[3])
	if got := s.a.view.Windows[0].Tiled().Split.After.Split.Ratio; math.Abs(got-.7) > 1e-6 {
		t.Errorf("the upper pane has the share %v, want 0.7", got)
	}
}

// Several actions can run before the view has their effect. Each new pane
// goes to the window that is active then.
func TestStackWithOldView(t *testing.T) {
	s := newStackServer(t)
	s.newWindow()
	s.focus(0)
	s.a.splitPane(nil)
	s.a.focusWindow(map[string]any{"number": 2.0})
	s.a.splitPane(nil)
	s.a.splitPane(nil)
	s.settle()
	if a, b := len(s.panes(0)), len(s.panes(1)); a != 2 || b != 3 {
		t.Fatalf("%d and %d panes, want 2 and 3", a, b)
	}
	for i := range s.a.view.Windows {
		if !layout.IsExact(s.a.view.Windows[i].Tiled(), .5) {
			t.Errorf("window %d has another layout", i+1)
		}
	}
}

// In a window with only floating panes, each action makes a pane.
func TestStackInFloatingWindow(t *testing.T) {
	s := newStackServer(t)
	first := s.panes(0)[0]
	s.call("session.new_layer", map[string]any{"bounds": []float64{.1, .1, .8, .8}, "layout": s.pane, "focus": true})
	s.close(first)
	for n := 2; n <= 3; n++ {
		s.a.splitPane(nil)
		s.settle()
		if got := len(s.a.view.Windows[0].Blocks()); got != n {
			t.Fatalf("%d panes, want %d", got, n)
		}
	}
}

// A master that closes in another window does not take the user there, and the
// window gets its layout at once, whichever of its panes has the focus.
func TestStackRepairsOtherWindow(t *testing.T) {
	for focused := range 4 {
		s := newStackServer(t)
		for range 3 {
			s.a.splitPane(nil)
			s.settle()
		}
		old := s.panes(0)
		s.call("session.focus_block", map[string]any{"block_id": old[focused]})
		s.newWindow()
		s.close(old[0])
		if s.a.view.ActiveWindowID != s.a.view.Windows[1].WindowID {
			t.Fatalf("focus on pane %d: the active window changed", focused)
		}
		if !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) || !slices.Equal(s.panes(0), old[1:]) {
			t.Errorf("focus on pane %d: the panes are %v, want %v as master and stack", focused, s.panes(0), old[1:])
		}
	}
}

// A window that the user split in another way is left alone, also if its sizes
// are those of a master and a stack, until the user adds a pane to the stack.
func TestStackLeavesManualSplits(t *testing.T) {
	s := newStackServer(t)
	for _, lay := range []string{"horizontal", "vertical"} {
		s.a.splitPane(map[string]any{"layout": lay})
		s.settle()
	}
	if !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) {
		t.Fatal("the sizes are not those of a master and a stack")
	}
	s.close(s.panes(0)[0])
	if sp := s.a.view.Windows[0].Tiled().Split; sp.Direction != "vertical" {
		t.Error("trex arranged a window that the user split")
	}
	s.a.splitPane(nil)
	s.settle()
	if !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) {
		t.Error("no master and stack after a new pane")
	}
}

// The client that adds a pane arranges the window, also if another client owns
// the panes.
func TestStackArrangesOwnPane(t *testing.T) {
	s := newStackServer(t)
	for range 2 {
		s.a.splitPane(nil)
		s.settle()
	}
	other, err := rexapi.Dial(s.a.ctx, s.sock, "other", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, method := range []string{"session.attach", "session.own_block"} {
		if err := other.Call(s.a.ctx, method, map[string]any{"session_id": s.a.sid}, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.call("session.focus_block", map[string]any{"block_id": s.panes(0)[0]})
	s.settle()
	s.a.changed = math.MaxInt64 // the view is not current
	s.a.splitPane(nil)
	s.settle()
	if !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) || len(s.panes(0)) != 4 {
		t.Error("the new pane is not in the stack")
	}
}

// The user's width of the master stays when panes come and go. Other heights in
// the stack stay until then.
func TestStackKeepsResizedMaster(t *testing.T) {
	s := newStackServer(t)
	exact := func(step string, share float64, panes int) {
		t.Helper()
		s.settle()
		if tiled := s.a.view.Windows[0].Tiled(); !layout.IsExact(tiled, share) || len(tiled.Leaves()) != panes {
			t.Errorf("%s: %d panes, master %v", step, len(tiled.Leaves()), tiled.Split.Ratio)
		}
	}
	for range 3 {
		s.a.splitPane(nil)
		s.settle()
	}
	for range 3 { // without a new view in between
		s.a.resizePane(map[string]any{"direction": "right"})
	}
	exact("after the resize", .65, 4)
	s.a.splitPane(nil)
	exact("a new pane", .65, 5)
	s.a.resizePane(map[string]any{"direction": "up", "amount": 10.0})
	s.settle()
	s.a.stacks[s.a.view.Windows[0].WindowID].until = time.Time{} // some time later
	s.settle()
	if layout.IsExact(s.a.view.Windows[0].Tiled(), .65) {
		t.Error("the heights of the stack did not change")
	}
	next := s.panes(0)[1]
	s.close(s.panes(0)[0])
	exact("the master closed", .65, 4)
	if s.panes(0)[0] != next {
		t.Error("the top of the stack is not the master")
	}
}

// The same with a resize in another client.
func TestStackKeepsMasterOfOtherClient(t *testing.T) {
	s := newStackServer(t)
	for range 2 {
		s.a.splitPane(nil)
		s.settle()
	}
	s.a.stacks[s.a.view.Windows[0].WindowID].until = time.Time{} // some time later
	p := s.panes(0)
	s.call("session.resize_pane", map[string]any{"before_block_id": p[0], "after_block_id": p[1], "direction": "horizontal", "ratio": .65})
	s.settle()
	s.a.splitPane(nil)
	s.settle()
	if tiled := s.a.view.Windows[0].Tiled(); !layout.IsExact(tiled, .65) {
		t.Errorf("the master has the share %v, want 0.65", tiled.Split.Ratio)
	}
}

// TestMasterStackOnServer runs pane.split and closes panes on a real server,
// and checks the layout that the server has after each step.
func TestMasterStackOnServer(t *testing.T) {
	s := newStackServer(t)
	a, settle := s.a, s.settle
	check := func(step string, n int, master string) {
		t.Helper()
		settle()
		tiled := a.view.Active().Tiled()
		leaves := tiled.Leaves()
		if len(leaves) != n {
			t.Fatalf("%s: %d panes, want %d", step, len(leaves), n)
		}
		if master != "" && leaves[0].BlockID != master {
			t.Errorf("%s: the master is %s, want %s", step, leaves[0].BlockID, master)
		}
		if n == 1 {
			return
		}
		if !layout.IsMasterStack(tiled) {
			t.Fatalf("%s: not a master and a stack", step)
		}
		for i, lf := range leaves {
			want := [4]float64{0, 0, .5, 1}
			if i > 0 {
				h := 1 / float64(n-1)
				want = [4]float64{.5, float64(i-1) * h, .5, h}
			}
			for j := range want {
				if math.Abs(lf.Rect[j]-want[j]) > 1e-6 {
					t.Errorf("%s: pane %d is at %v, want %v", step, i, lf.Rect, want)
					break
				}
			}
		}
	}
	closeBlock := func(i int) {
		t.Helper()
		s.call("block.close", map[string]any{"block_id": layout.Blocks(a.view.Active().Tiled())[i]})
	}
	ids := func() []string { return layout.Blocks(a.view.Active().Tiled()) }

	check("start", 1, "")
	first := ids()[0]
	for n := 2; n <= 5; n++ {
		a.splitPane(nil)
		check(fmt.Sprintf("new pane %d", n), n, first)
		if got := a.focusedBlock(); got != ids()[n-1] {
			t.Errorf("new pane %d: the focus is not on the last pane", n)
		}
	}
	a.splitPane(nil) // twice, before the view has the first one
	a.splitPane(nil)
	check("two at once", 7, first)
	closeBlock(3)
	check("a stack pane closes", 6, first)
	closeBlock(2) // two at once
	closeBlock(3)
	a.splitPane(nil)
	settle()
	a.splitPane(nil)
	check("two close at once", 6, first)
	next := ids()[1]
	closeBlock(0)
	check("the master closes", 5, next)

	// Another layout becomes a master and a stack with the next new pane.
	for len(ids()) > 1 {
		closeBlock(len(ids()) - 1)
		settle()
	}
	for _, dir := range []string{"vertical", "horizontal", "vertical"} {
		s.call("session.new_split", map[string]any{"direction": dir, "side": "before", "focus": true, "layout": s.pane})
	}
	settle()
	if layout.IsMasterStack(a.view.Active().Tiled()) {
		t.Fatal("the other layout is a master and a stack")
	}
	top := ids()[0]
	a.splitPane(nil)
	check("from another layout", 5, top)
}

// When the keymap gives pane.split a layout, trex puts a pane added by
// another client in that layout.
func TestConfiguredSplitLayoutOnOtherClient(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "master-stack"}}}
	first := s.panes(0)[0]
	s.split(first, layout.Stacked, .5)
	if got := s.panes(0); len(got) != 2 || got[0] != first || !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) {
		t.Fatalf("after another client split: panes %v, layout %+v", got, s.a.view.Windows[0].Tiled())
	}
	s.split(s.panes(0)[1], layout.SideBySide, .5)
	if got := s.panes(0); len(got) != 3 || got[0] != first || !layout.IsExact(s.a.view.Windows[0].Tiled(), .5) {
		t.Fatalf("after another client split: panes %v, layout %+v", got, s.a.view.Windows[0].Tiled())
	}
}

// A horizontal or vertical layout in the keymap puts the new pane beside the
// old focus with that layout and size.
func TestConfiguredSplitLayoutSizeOnOtherClient(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "vertical", "size": 30.0}}}
	first := s.panes(0)[0]
	s.split(first, layout.SideBySide, .5)
	sp := s.a.view.Windows[0].Tiled().Split
	if sp == nil || sp.Direction != layout.Stacked || math.Abs(sp.Ratio-.7) > 1e-6 {
		t.Fatalf("after another client split: layout %+v", s.a.view.Windows[0].Tiled())
	}
}

// Without a layout in a pane.split binding, another client's split keeps its
// layout.
func TestNoConfiguredSplitLayoutLeavesOtherClient(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split"}}
	s.split(s.panes(0)[0], layout.Stacked, .5)
	sp := s.a.view.Windows[0].Tiled().Split
	if sp == nil || sp.Direction != layout.Stacked {
		t.Fatalf("after another client split: layout %+v", s.a.view.Windows[0].Tiled())
	}
}

// A direction in the binding is not a layout. Another client's split keeps its
// layout.
func TestDirectionOnlyBindingDoesNotChangeOtherClient(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"direction": "right"}}}
	s.split(s.panes(0)[0], layout.Stacked, .5)
	sp := s.a.view.Windows[0].Tiled().Split
	if sp == nil || sp.Direction != layout.Stacked {
		t.Fatalf("after another client split: layout %+v", s.a.view.Windows[0].Tiled())
	}
}

// The configured layout still applies after trex itself made a manual split in
// the window.
func TestConfiguredSplitLayoutAfterManualSplit(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "horizontal", "size": 30.0}}}
	s.a.splitPane(map[string]any{"layout": "horizontal", "size": 30.0})
	s.settle()
	first, focused := s.panes(0)[0], s.a.view.Windows[0].FocusedBlockID
	s.split(focused, layout.Stacked, .5)
	blocks := layout.Blocks(s.a.view.Windows[0].Tiled())
	var fresh string
	for _, id := range blocks {
		if id != first && id != focused {
			fresh = id
		}
	}
	leaves := s.a.view.Windows[0].Tiled().Leaves()
	pos := map[string][4]float64{}
	for _, lf := range leaves {
		pos[lf.BlockID] = lf.Rect
	}
	if fresh == "" || pos[fresh][0] <= pos[focused][0] || pos[fresh][1] != pos[focused][1] {
		t.Fatalf("after another client split: panes %v at %v", blocks, pos)
	}
}

// A manual split in one window does not suppress the configured layout for
// another client's split in another window.
func TestConfiguredSplitLayoutManualSplitOtherWindow(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "horizontal", "size": 30.0}}}
	s.newWindow()
	first := s.panes(0)[0]
	manualWin := s.a.view.ActiveWindowID
	s.a.splitPane(map[string]any{"layout": "vertical", "size": 50.0})
	s.call("session.new_split", map[string]any{"anchor_id": first, "direction": layout.Stacked, "side": "after", "ratio": .5, "layout": s.pane, "focus": true})
	s.settle()
	if sp := s.a.view.Windows[0].Tiled().Split; sp == nil || sp.Direction != layout.SideBySide || math.Abs(sp.Ratio-.7) > 1e-6 {
		t.Fatalf("other window after external split: layout %+v", s.a.view.Windows[0].Tiled())
	}
	for i := range s.a.view.Windows {
		if s.a.view.Windows[i].WindowID == manualWin {
			if sp := s.a.view.Windows[i].Tiled().Split; sp == nil || sp.Direction != layout.Stacked {
				t.Fatalf("manual split window: layout %+v", s.a.view.Windows[i].Tiled())
			}
		}
	}
}

// A manual split after a pending window focus goes to the new window, not the
// old one.
func TestConfiguredSplitLayoutPendingFocus(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "horizontal", "size": 30.0}}}
	s.newWindow()
	s.focus(0) // window 1 is active again
	s.a.focusWindow(map[string]any{"number": 2.0})
	s.a.splitPane(map[string]any{"layout": "vertical", "size": 50.0})
	s.settle()
	if sp := s.a.view.Windows[1].Tiled().Split; sp == nil || sp.Direction != layout.Stacked || math.Abs(sp.Ratio-.5) > 1e-6 {
		t.Fatalf("manual split window: layout %+v", s.a.view.Windows[1].Tiled())
	}
	s.split(s.panes(0)[0], layout.Stacked, .5)
	if sp := s.a.view.Windows[0].Tiled().Split; sp == nil || sp.Direction != layout.SideBySide || math.Abs(sp.Ratio-.7) > 1e-6 {
		t.Fatalf("first window after external split: layout %+v", s.a.view.Windows[0].Tiled())
	}
}

// A manual split after a pending new window goes to the new window, not the
// old one.
func TestConfiguredSplitLayoutPendingNewWindow(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "horizontal", "size": 30.0}}}
	s.a.send("session.new_window", map[string]any{"layout": s.pane})
	s.a.splitPane(map[string]any{"layout": "vertical", "size": 50.0})
	s.settle()
	if len(s.a.view.Windows) != 2 {
		t.Fatalf("%d windows, want 2", len(s.a.view.Windows))
	}
	if sp := s.a.view.Windows[1].Tiled().Split; sp == nil || sp.Direction != layout.Stacked || math.Abs(sp.Ratio-.5) > 1e-6 {
		t.Fatalf("new window: layout %+v", s.a.view.Windows[1].Tiled())
	}
	s.split(s.panes(0)[0], layout.Stacked, .5)
	if sp := s.a.view.Windows[0].Tiled().Split; sp == nil || sp.Direction != layout.SideBySide || math.Abs(sp.Ratio-.7) > 1e-6 {
		t.Fatalf("first window after external split: dir=%v ratio=%v layout=%+v", sp.Direction, sp.Ratio, s.a.view.Windows[0].Tiled())
	}
}

// A tab switch after a pending new window does not predict a window from the
// old list.
func TestConfiguredSplitLayoutNewWindowThenTabNext(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "horizontal", "size": 30.0}}}
	s.newWindow()
	s.focus(0)
	s.a.send("session.new_window", map[string]any{"layout": s.pane})
	s.a.send("session.focus_next_window", map[string]any{"wrap": true})
	s.a.splitPane(map[string]any{"layout": "vertical", "size": 50.0})
	s.settle()
	if len(s.a.view.Windows) != 3 {
		t.Fatalf("%d windows, want 3", len(s.a.view.Windows))
	}
	target := -1
	for i := range s.a.view.Windows {
		blocks := layout.Blocks(s.a.view.Windows[i].Tiled())
		if len(blocks) == 2 {
			target = i
			if sp := s.a.view.Windows[i].Tiled().Split; sp == nil || sp.Direction != layout.Stacked || math.Abs(sp.Ratio-.5) > 1e-6 {
				t.Fatalf("manual split window %d: layout %+v", i, s.a.view.Windows[i].Tiled())
			}
		}
	}
	if target < 0 {
		t.Fatal("no window has the manual split")
	}
	other := (target + 1) % len(s.a.view.Windows)
	s.split(s.panes(other)[0], layout.Stacked, .5)
	if sp := s.a.view.Windows[other].Tiled().Split; sp == nil || sp.Direction != layout.SideBySide || math.Abs(sp.Ratio-.7) > 1e-6 {
		t.Fatalf("other window after external split: layout %+v", s.a.view.Windows[other].Tiled())
	}
}

// Closing and undoing a pane in a configured vertical window keeps the vertical
// layout instead of converting it to master-stack.
func TestConfiguredVerticalCloseAndUndo(t *testing.T) {
	s := newStackServer(t)
	s.a.bindings = []rexapi.Binding{{Action: "pane.split", Args: map[string]any{"layout": "vertical", "size": 30.0}}}
	first := s.panes(0)[0]
	s.split(first, layout.SideBySide, .5)
	s.split(s.panes(0)[1], layout.SideBySide, .5)
	before := s.panes(0)
	last := before[len(before)-1]
	s.a.view.Windows[0].FocusedBlockID = last
	s.a.closePane()
	s.settle()
	if sp := s.a.view.Windows[0].Tiled().Split; sp == nil || sp.Direction != layout.Stacked {
		t.Fatalf("after close: layout %+v", s.a.view.Windows[0].Tiled())
	}
	s.a.send("client.undo_close", map[string]any{})
	s.settle()
	if sp := s.a.view.Windows[0].Tiled().Split; sp == nil || sp.Direction != layout.Stacked {
		t.Fatalf("after undo: layout %+v", s.a.view.Windows[0].Tiled())
	}
	if got := s.panes(0); !slices.Equal(got, before) {
		t.Fatalf("after undo: panes %v, want %v", got, before)
	}
}

// A pane that the user closed comes back to its place in the stack, also if trex
// arranged the window again after the close.
func TestUndoClosePane(t *testing.T) {
	s := newStackServer(t)
	for range 3 {
		s.a.splitPane(nil)
		s.settle()
	}
	want := s.panes(0)
	closeAt := func(i int) {
		s.call("session.focus_block", map[string]any{"block_id": want[i]})
		s.settle()
		s.a.closePane()
	}
	undo := func() { s.a.send("client.undo_close", map[string]any{}) }
	check := func(name, focused string) {
		t.Helper()
		s.settle()
		w := s.a.view.Windows[0]
		if len(s.a.view.Windows) != 1 || !slices.Equal(s.panes(0), want) || !layout.IsExact(w.Tiled(), .7) || w.FocusedBlockID != focused {
			t.Fatalf("%s: %d windows, panes %v of %v, focus %s, layout %+v", name, len(s.a.view.Windows), s.panes(0), want, w.FocusedBlockID, w.Tiled().Split)
		}
	}
	tiled := s.a.view.Windows[0].Tiled()
	s.call("session.resize_pane", map[string]any{"before_block_id": want[0], "after_block_id": layout.Blocks(tiled.Split.After)[0],
		"direction": layout.SideBySide, "ratio": .7})
	for _, st := range s.a.stacks {
		st.until = time.Time{} // the user resized it long after the last change
	}
	s.settle()
	for i := range want {
		for _, st := range s.a.stacks {
			st.until = time.Time{}
		}
		closeAt(i)
		s.settle()
		if len(s.panes(0)) != 3 {
			t.Fatalf("pane %d did not close", i)
		}
		for _, st := range s.a.stacks {
			st.until = time.Time{}
		}
		undo()
		check(fmt.Sprint("pane ", i), want[i])
		closeAt(i)
		undo() // before a view comes
		check(fmt.Sprint("pane ", i, " at once"), want[i])
	}
	for _, p := range [][2]int{{0, 1}, {1, 0}, {2, 3}, {3, 1}, {0, 3}} {
		closeAt(p[0])
		s.settle()
		closeAt(p[1])
		s.settle()
		undo()
		s.settle()
		undo()
		check(fmt.Sprint("panes ", p), want[p[0]])
		closeAt(p[0])
		s.settle()
		closeAt(p[1])
		s.settle()
		undo()
		undo()
		check(fmt.Sprint("panes ", p, " at once"), want[p[0]])
	}
}

// trex leaves the place to the server in a layout that the user made.
func TestUndoCloseInOtherLayout(t *testing.T) {
	s := newStackServer(t)
	s.split(s.panes(0)[0], "vertical", .3)
	s.split(s.panes(0)[1], "horizontal", .6)
	want, before := s.panes(0), s.a.view.Windows[0].Tiled().Leaves()
	s.a.closePane()
	s.settle()
	s.a.send("client.undo_close", map[string]any{})
	s.settle()
	if got := s.a.view.Windows[0].Tiled().Leaves(); !slices.Equal(s.panes(0), want) || !slices.Equal(got, before) {
		t.Errorf("got %v, want %v", got, before)
	}
}

// Three columns are no master and stack, also if two of them look like one after
// a close. trex does not know who made them after a new start.
func TestUndoCloseInColumns(t *testing.T) {
	s := newStackServer(t)
	s.split(s.panes(0)[0], "horizontal", .5)
	s.split(s.panes(0)[1], "horizontal", .5)
	s.a.stacks = map[string]*stack{} // a new trex
	s.settle()
	before := s.a.view.Windows[0].Tiled().Leaves()
	s.a.closePane()
	s.settle()
	s.a.send("client.undo_close", map[string]any{})
	s.settle()
	if got := s.a.view.Windows[0].Tiled().Leaves(); !slices.Equal(got, before) {
		t.Errorf("got %v, want %v", got, before)
	}
}
