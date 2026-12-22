package app

import (
	"context"
	"slices"
	"time"

	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
)

// masterStack is the name of the default layout of pane.split.
const masterStack = "master-stack"

// stack is the state of a window with the master and stack layout. trex keeps
// the layout of such a window when its panes change. A window gets a stack
// when it has an even layout, also one that trex made before a detach, or when
// trex adds a pane to it.
type stack struct {
	// manual: the user split a pane in another way, so trex leaves the window
	// alone until newPane adds a pane to it, also if the sizes are the same.
	manual bool
	// until is how long other layouts can show up, because trex's own changes
	// arrive one by one. After that, another layout is someone's choice.
	until time.Time
	// share is the width of the master, or 0 for layout.MasterShare.
	// resized: the panes of the stack have other heights, until a pane comes or
	// goes.
	share   float64
	resized bool
}

// masterShare is the share of the master in window id.
func (a *app) masterShare(id string) float64 {
	if st := a.stacks[id]; st != nil && !st.manual && st.share != 0 {
		return st.share
	}
	return layout.MasterShare
}

// expectChange marks a window as a master and stack that trex changes now.
func (a *app) expectChange(id string) {
	a.stacks[id] = &stack{until: time.Now().Add(settleTime), share: a.masterShare(id)}
}

const settleTime = 2 * time.Second

// newPane adds a pane to the stack of the active window, and focuses it.
//
// If the view is current, it puts the pane in its place at once. Otherwise
// trex cannot know the active window or its panes: several actions can run
// one after the other. Then the server splits the focused pane, in order with
// those actions, and followStacks moves the new pane when it appears.
func (a *app) newPane() {
	split := map[string]any{"direction": layout.Stacked, "side": "after", "ratio": 0.5,
		"layout": a.newShell(), "focus": true}
	if w := a.view.Active(); w != nil && a.viewIsCurrent() {
		tiled := w.Tiled()
		if blocks := layout.Blocks(tiled); len(blocks) > 0 {
			split["anchor_id"] = blocks[len(blocks)-1]
			share := a.masterShare(w.WindowID)
			switch {
			case len(blocks) == 1:
				split["direction"], split["ratio"] = layout.SideBySide, share
			case layout.IsMasterStack(tiled):
				a.resizeSplits(layout.Resizes(tiled, share, 1))
			default:
				a.arrange(layout.Arrange(blocks, w.FocusedBlockID, share, 1))
			}
			a.expectChange(w.WindowID)
		}
	}
	a.splitting++
	a.send("session.new_split", split)
}

// followStacks runs for each new view. It arranges the windows where newPane
// added a pane and those that lost a pane: the top of the stack takes the
// place of a lost master, and the stack shares the space of a lost pane.
func (a *app) followStacks(old *rexapi.View) {
	for id := range a.stacks {
		if a.view.Window(id) == nil {
			delete(a.stacks, id)
		}
	}
	back := a.putBack()
	for i := range a.view.Windows {
		w := &a.view.Windows[i]
		tiled := w.Tiled()
		blocks := layout.Blocks(tiled)
		var gained, lost []string
		newWindow := false
		if old != nil && old.SessionID == a.view.SessionID {
			if was := old.Window(w.WindowID); was != nil {
				gained = layout.Missing(layout.Missing(w.Blocks(), was.Blocks()), back)
				lost = layout.Missing(layout.Blocks(was.Tiled()), blocks)
			} else {
				newWindow = true
			}
		}
		st := a.stacks[w.WindowID]
		added := a.splitting > 0 && len(gained) > 0
		if added {
			a.splitting = max(0, a.splitting-len(gained))
			added = len(layout.Missing(gained, blocks)) == 0 // not beside a floating pane
		}
		ownManual := false
		if n := a.manualSplits[w.WindowID]; n > 0 && len(gained) > 0 {
			ownManual = n >= len(gained)
			n = max(0, n-len(gained))
			if n == 0 {
				delete(a.manualSplits, w.WindowID)
			} else {
				a.manualSplits[w.WindowID] = n
			}
		}
		if !ownManual && a.manualSplitLoose > 0 && w.WindowID == a.view.ActiveWindowID {
			n := len(gained)
			if newWindow && len(blocks) > 1 {
				n = len(blocks) - 1
			}
			if n > 0 {
				ownManual = true
				a.manualSplitLoose = max(0, a.manualSplitLoose-n)
			}
		}
		if ownManual {
			a.stacks[w.WindowID] = &stack{manual: true}
		}
		if !added && !ownManual && len(gained) > 0 && len(blocks) > 1 && a.mayArrange(w.Owner(blocks[0])) {
			if lay, size := a.configuredSplit(); lay != "" {
				var fresh []string
				for _, id := range gained {
					if slices.Contains(blocks, id) {
						fresh = append(fresh, id)
					}
				}
				if len(fresh) > 0 {
					if lay == masterStack {
						a.expectChange(w.WindowID)
					} else {
						// A configured horizontal or vertical layout is not a
						// master-stack: closing a pane must not repair it.
						a.stacks[w.WindowID] = &stack{manual: true}
					}
					a.applySplitLayout(w, old, fresh, lay, size)
					continue
				}
			}
		}
		switch {
		case added:
			a.expectChange(w.WindowID)
			a.repairStack(w, gained)
		case st != nil && st.manual:
		case layout.IsEven(tiled):
			// The width of the master is the user's, also from another
			// client or from before a detach.
			if st == nil {
				st = &stack{}
				a.stacks[w.WindowID] = st
			}
			if time.Now().After(st.until) {
				st.share, st.resized = tiled.Split.Ratio, false
			}
		case st != nil && len(lost) > 0:
			// Of several clients, only the one that owns the panes does it.
			if len(blocks) > 1 && a.mayArrange(w.Owner(blocks[0])) {
				a.expectChange(w.WindowID)
				a.repairStack(w, nil)
			}
		case st != nil && time.Now().After(st.until) && len(gained)+len(lost) == 0 && layout.IsMasterStack(tiled):
			// The same panes with other sizes: the user resized the stack in
			// another client.
			st.share, st.resized = tiled.Split.Ratio, true
		case st != nil && !st.resized && len(blocks) > 1 && time.Now().After(st.until):
			delete(a.stacks, w.WindowID) // someone chose another layout
		}
	}
}

// configuredSplit returns the layout and size that the keymap gives to
// pane.split, when a binding names a layout. A binding with no layout defines
// no layout, also when it has a direction. Then a pane added by another client
// keeps its layout, as before.
func (a *app) configuredSplit() (string, float64) {
	for _, b := range a.bindings {
		if b.Action != "pane.split" {
			continue
		}
		lay, _ := b.Args["layout"].(string)
		if lay == "" {
			continue
		}
		switch lay {
		case masterStack, layout.SideBySide, layout.Stacked:
		default:
			continue
		}
		size := 50.0
		if v, ok := b.Args["size"].(float64); ok && v > 0 && v < 100 {
			size = v
		}
		return lay, size
	}
	return "", 0
}

// applySplitLayout puts the new panes of window w in the layout that the
// config gives to pane.split. The anchor of a side-by-side or stacked split is
// the block that had the focus before the other client split it.
func (a *app) applySplitLayout(w *rexapi.Window, old *rexapi.View, fresh []string, lay string, size float64) {
	if lay == masterStack {
		a.repairStack(w, fresh)
		return
	}
	blocks := layout.Blocks(w.Tiled())
	anchor := ""
	if old != nil {
		if was := old.Window(w.WindowID); was != nil && slices.Contains(blocks, was.FocusedBlockID) {
			anchor = was.FocusedBlockID
		}
	}
	if anchor == "" || slices.Contains(fresh, anchor) {
		for _, id := range blocks {
			if !slices.Contains(fresh, id) {
				anchor = id
				break
			}
		}
	}
	if anchor == "" {
		anchor = blocks[0]
	}
	ratio := (100 - size) / 100
	for _, id := range fresh {
		if id == anchor {
			continue
		}
		a.send("session.move_block", map[string]any{
			"block_id": id, "anchor_block_id": anchor,
			"direction": lay, "side": "after", "ratio": ratio,
		})
		anchor = id
	}
}

// repairStack arranges window w again, with the blocks last at the bottom of
// the stack.
func (a *app) repairStack(w *rexapi.Window, last []string) {
	tiled := w.Tiled()
	blocks := append(layout.Missing(layout.Blocks(tiled), last), last...)
	switch {
	case len(blocks) < 2:
	case layout.IsMasterStack(tiled) && slices.Equal(layout.Blocks(tiled), blocks):
		a.resizeSplits(layout.Resizes(tiled, a.masterShare(w.WindowID), 0))
	default:
		a.arrange(layout.Arrange(blocks, w.FocusedBlockID, a.masterShare(w.WindowID), 0))
	}
}

// mayArrange reports whether owner, of a block, is no other client.
func (a *app) mayArrange(owner string) bool {
	return owner == "" || a.c != nil && owner == a.c.ClientID
}

func (a *app) arrange(moves []layout.Move) {
	for _, m := range moves {
		side := "after"
		if m.Before {
			side = "before"
		}
		a.send("session.move_block", map[string]any{"block_id": m.Block, "anchor_block_id": m.Anchor,
			"direction": m.Direction, "side": side, "ratio": m.Ratio})
	}
}

func (a *app) resizeSplits(rs []layout.Resize) {
	for _, r := range rs {
		a.send("session.resize_pane", map[string]any{"before_block_id": r.Before, "after_block_id": r.After,
			"direction": r.Direction, "ratio": r.Ratio})
	}
}

// changesView names the requests of trex that change the active window, the
// focus or the panes. Their answers have the revision of the view after them.
var changesView = map[string]bool{
	"session.transfer_window": true,
	"block.close":             true, "client.undo_close": true, "session.close_window": true, "session.focus_block": true,
	"session.focus_direction": true, "session.focus_next_window": true,
	"session.focus_previous_window": true, "session.focus_window": true,
	"session.move_block": true, "session.new_layer": true, "session.new_split": true,
	"session.new_window": true, "session.resize_layer": true, "session.set_layer_state": true,
	"session.swap_blocks": true, "session.zoom_block": true,
}

// keepsFocus names those of them that do not change the focus.
var keepsFocus = map[string]bool{
	"session.move_block": true, "session.resize_layer": true, "session.swap_blocks": true, "session.zoom_block": true,
}

// viewIsCurrent reports whether the view has the effect of all requests that
// trex sent.
func (a *app) viewIsCurrent() bool { return a.changing == 0 && a.view.Revision >= a.changed }

// sendChange sends a request that changes the view, and follows its answer for
// viewIsCurrent.
func (a *app) sendChange(method string, payload map[string]any) {
	wait, err := a.c.Start(a.ctx, method, payload)
	if err != nil {
		return // the connection is down; the reconnect reads the view again
	}
	a.changing++
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var res struct {
			Revision  int64  `json:"revision"`
			SessionID string `json:"session_id"`
		}
		err := wait(ctx, &res)
		if method == "client.undo_close" && err == nil && res.SessionID == sid {
			// This answer has no revision, so ask for one.
			_ = c.Call(ctx, "session.view", map[string]any{"session_id": sid}, &res)
		}
		return func() {
			a.changing--
			if sid != a.sid {
				return
			}
			a.changed = max(a.changed, res.Revision)
			defer a.runSteps() // after an error, no new view comes
			if a.returning && a.changing == 0 {
				a.fetchView()
			}
			if method == "client.undo_close" {
				a.undone(res.SessionID, err)
				return
			}
			if err == nil {
				return
			}
			switch method {
			case "session.new_split":
				a.splitting = max(0, a.splitting-1)
				a.status("new pane: " + err.Error())
			case "session.transfer_window":
				a.status("send window: " + err.Error())
			case "session.new_layer":
				a.status("new floating pane: " + err.Error())
			}
		}
	})
}
