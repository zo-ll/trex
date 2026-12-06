package app

import (
	"time"

	"github.com/zo-ll/tide/input"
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

// recentUse is how long after a key a pane or window that shows up counts as the
// user's choice. All clients of a session show the same window.
const recentUse = 300 * time.Millisecond

// inUse reports whether the user worked here just now. The start counts too.
func (a *app) inUse() bool { return time.Since(a.used) < recentUse }
