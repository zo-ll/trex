package app

import (
	"slices"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/layout"
)

// A terminal has the size and the colors of the client that owns it. trex takes
// the panes that it shows when it starts, and those that the user opens here
// (relayout). Another client can take them then. trex takes them back when the
// user works here: a key, a paste, a click or the wheel. Never without that, or
// two clients would take the panes from each other without end.

// isUse reports whether an input event shows that the user works here. The
// mouse that only moves over the window does not.
func isUse(ev input.Event) bool {
	switch ev.Kind {
	case input.EventKey, input.EventPaste:
		return true
	case input.EventMouse:
		return ev.Mouse.Press && !ev.Mouse.Motion
	}
	return false
}

// otherOwner reports whether another client owns the block.
func (a *app) otherOwner(id string) bool {
	if w := a.view.Active(); w != nil {
		return !a.mayArrange(w.Owner(id))
	}
	return false
}

// takeBack takes the shown panes that another client owns.
func (a *app) takeBack() {
	if a.view == nil {
		return
	}
	var ids []string
	for _, pl := range a.layout {
		if a.otherOwner(pl.BlockID) && !a.taking[pl.BlockID] {
			if a.taking == nil {
				a.taking = map[string]bool{}
			}
			a.taking[pl.BlockID] = true // until the next view
			ids = append(ids, pl.BlockID)
		}
	}
	if len(ids) > 0 {
		a.send("session.own_block", map[string]any{"block_ids": ids, "mode": "take"})
	}
}

// changesWindow names the requests of trex that can change the active window.
var changesWindow = map[string]bool{
	"block.close": true, "client.undo_close": true, "session.close_window": true, "session.focus_next_window": true,
	"session.focus_previous_window": true, "session.focus_window": true, "session.new_window": true,
}

// recentAction is how long after an action of the user a change of the view
// counts as its effect. All clients of a session show the same windows.
const recentAction = 300 * time.Millisecond

// openedHere reports whether the user just made panes appear in this client:
// another window, for an action that can change the window, or panes that were
// not among before in the same window, such as after a zoom, for any action that
// changes the view. The start of trex counts. Typed text does not, and neither
// does a click for another window: those changes come from another client.
func (a *app) openedHere(window string, before []layout.Placed) bool {
	if window != a.laidOut {
		return time.Since(a.actedAt) < recentAction
	}
	return time.Since(a.changedAt) < recentAction && slices.ContainsFunc(a.layout, func(pl layout.Placed) bool {
		return !slices.ContainsFunc(before, func(b layout.Placed) bool { return b.BlockID == pl.BlockID })
	})
}
