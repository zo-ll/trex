package app

import (
	"context"
	"errors"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

func (a *app) fetchView() {
	if a.fetchIn {
		a.fetchMore = true
		return
	}
	a.fetchIn = true
	c, sid := a.c, a.sid // read on the main loop, which is their only writer
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		var v rexapi.View
		err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, &v)
		var rerr *rexapi.Error
		if errors.As(err, &rerr) && rerr.Code == "session_not_found" {
			// Its session_destroyed event comes too, unless it was lost.
			a.onMain(func() {
				a.fetchIn, a.fetchMore, a.refreshing = false, false, false
				if sid == a.sid {
					a.sessionEnded("session closed")
				} else {
					a.fetchView() // as below
				}
			})
			return
		}
		if err != nil {
			a.viewCh <- nil
			return
		}
		if session.HasSelf(ctx, c, sid, &v) {
			a.onMain(func() {
				a.fetchIn, a.fetchMore = false, false
				if sid == a.sid {
					a.sessionEnded(session.ErrSelf.Error()) // go to another one
				} else {
					a.fetchView() // a fetch for the new session can have waited
				}
			})
			return
		}
		a.viewCh <- &v
	}()
}

// gotView takes a view that fetchView read, or nil if that failed.
func (a *app) gotView(v *rexapi.View) {
	a.fetchIn = false
	if v == nil && a.refreshing {
		a.lost = true // try again
	}
	a.refreshing = false
	// A view fetched before a session switch is of the old session.
	if v != nil && v.SessionID == a.sid && (a.view == nil || v.Revision >= a.view.Revision) {
		a.applyView(v)
	}
	more := a.fetchMore
	a.fetchMore = false
	if more || v != nil && a.viewIsOld() {
		a.fetchView()
	}
}

// viewIsOld reports whether the server told of a newer view. It sends a
// session_view_changed event with the new revision for each change of the view.
func (a *app) viewIsOld() bool {
	return a.view == nil || a.shownState().revision > a.view.Revision
}

func (a *app) applyView(v *rexapi.View) {
	old := a.view
	a.view, a.taking = v, nil
	a.indexBlocks(v) // before an empty view ends the session: no block stays
	if len(v.Windows) == 0 {
		// trex leaves this session, and the server then ends the streams of
		// its panes. The next session can show the same blocks again (#46).
		if a.copy != nil {
			a.exitCopy()
		}
		a.closePanes(nil)
		a.sessionEnded("session has no windows")
		return
	}
	inView := map[string]bool{}
	for _, w := range v.Windows {
		for _, l := range w.Layers {
			for _, lf := range l.Layout.Leaves() {
				inView[lf.BlockID] = true
			}
		}
	}
	a.closePanes(inView)
	// Every block streams, also in windows that are not shown, so a
	// window switch shows its panes at once and output marks activity.
	for id := range inView {
		_, pending := a.opening[id]
		if _, ok := a.panes[id]; !ok && !pending {
			a.openPane(id)
		}
	}
	a.trackView(inView)
	a.sendTheme(inView)
	a.followStacks(old)
	a.relayout()
	a.runSteps()
}

// closePanes closes the panes that are not in keep, and their streams.
func (a *app) closePanes(keep map[string]bool) {
	for id, p := range a.panes {
		if !keep[id] {
			if p.Cancel != nil { // its close can wait for the server
				stopLater(p.Cancel)
				p.Cancel = nil
			}
			p.Close()
			delete(a.panes, id)
			delete(a.owned, id)
		}
	}
	for id := range a.snapFails {
		if !keep[id] {
			delete(a.snapFails, id)
		}
	}
	for id, po := range a.opening { // also stop opens that are still pending
		if !keep[id] {
			po.cancel()
			delete(a.opening, id)
		}
	}
}

func (a *app) focusedBlock() string {
	if a.view == nil {
		return ""
	}
	if w := a.view.Active(); w != nil {
		return w.FocusedBlockID
	}
	return ""
}
