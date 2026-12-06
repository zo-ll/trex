package app

import (
	"errors"
	"slices"
	"time"

	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
)

// The server keeps what the user closes for a minute, with its programs running,
// and client.undo_close brings it back. It ends at once when trex leaves the
// session or quits.

// undoable adds to a request that closes something that the user can undo it.
// Servers know one or the other name, and ignore the one that they do not know.
func undoable(payload map[string]any) map[string]any {
	payload["undoable"], payload["undoable_for_secs"] = true, 60
	return payload
}

// closedPane is where a pane was when the user closed it. trex arranges a master
// and stack again after that. The server then finds the place no more, and opens
// the pane in a window of its own.
type closedPane struct {
	id     string
	window string
	blocks []string // the tiled panes of the window, with this one
	gone   bool     // a view came without the pane
}

// rememberPlace keeps the place of a pane that closes now in a master and stack.
// In another layout, trex does not move the other panes, and the server finds the
// place.
func (a *app) rememberPlace(id string) {
	w := a.view.Active()
	if w == nil {
		return
	}
	if st := a.stacks[w.WindowID]; st == nil || st.manual {
		return
	}
	if blocks := layout.Blocks(w.Tiled()); slices.Contains(blocks, id) {
		a.closed = slices.DeleteFunc(a.closed, func(c *closedPane) bool { return c.id == id })
		a.closed = append(a.closed, &closedPane{id: id, window: w.WindowID, blocks: blocks})
		a.closed = a.closed[max(0, len(a.closed)-maxClosed):]
	}
}

// maxClosed is how many places trex remembers. The server keeps a pane for a
// minute, so more are of no use.
const maxClosed = 50

// putBack runs for each new view, and brings the panes that came back to their
// place in a master and stack. It returns the panes that came back.
func (a *app) putBack() []string {
	a.returning = false
	var back []string
	windows := map[string][]*closedPane{} // to arrange, the last closed pane first
	for _, c := range slices.Backward(a.closed) {
		if a.windowOf(c.id) == nil {
			c.gone = true
		} else if c.gone {
			back = append(back, c.id)
			windows[c.window] = append(windows[c.window], c)
		}
	}
	for id, panes := range windows {
		w, st := a.view.Window(id), a.stacks[id]
		if w != nil && st != nil && !st.manual {
			st.until = time.Now().Add(settleTime)
			if !a.viewIsCurrent() {
				a.returning = true // the last changes of the layout come first
				continue
			}
			a.putBackIn(w, panes)
		} // else the place that the server chose is right
		a.closed = slices.DeleteFunc(a.closed, func(c *closedPane) bool { return slices.Contains(panes, c) })
	}
	return back
}

// putBackIn arranges window w with panes at their places.
func (a *app) putBackIn(w *rexapi.Window, panes []*closedPane) {
	tiled := layout.Blocks(w.Tiled())
	var ids []string
	for _, c := range panes {
		ids = append(ids, c.id)
	}
	others := layout.Missing(tiled, ids)
	if len(others) == 0 {
		return
	}
	blocks := others
	for _, c := range panes {
		blocks = layout.Insert(blocks, c.id, c.blocks)
	}
	share := a.masterShare(w.WindowID)
	if slices.Equal(tiled, blocks) && layout.IsExact(w.Tiled(), share) {
		return
	}
	// The panes come to this window, and not the others to theirs.
	fixed := w.FocusedBlockID
	if !slices.Contains(tiled, fixed) {
		fixed = others[0]
	}
	focused := a.focusedBlock()
	a.expectChange(w.WindowID)
	a.arrange(layout.Arrange(blocks, fixed, share, 0))
	if slices.Contains(ids, focused) && fixed != focused {
		a.send("session.focus_block", map[string]any{"block_id": focused}) // the moves can change it
	}
}

// windowOf returns the window with block id, or nil.
func (a *app) windowOf(id string) *rexapi.Window {
	for i := range a.view.Windows {
		if w := &a.view.Windows[i]; slices.Contains(w.Blocks(), id) {
			return w
		}
	}
	return nil
}

// undone handles the answer of client.undo_close. What came back can be in
// another session: one that the user destroyed, or whose last pane they closed.
func (a *app) undone(sid string, err error) {
	var e *rexapi.Error
	switch {
	case errors.As(err, &e) && e.Code == "not_found":
		a.status("nothing to bring back")
	case err != nil:
		a.status("undo close: " + err.Error())
	case sid != a.sid:
		a.switchSession(sid)
	default:
		a.fetchView()
	}
}
