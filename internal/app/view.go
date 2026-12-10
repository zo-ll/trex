package app

import (
	"context"
	"encoding/json"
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
		if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, &v); err != nil {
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

func (a *app) handleEvent(ev rexapi.Event) {
	switch {
	case ev.Type == "session_view_changed":
		var p struct {
			Revision int64 `json:"revision"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil {
			return
		}
		// Also for a session that trex enters now.
		s := a.session(ev.SessionID)
		s.revision = max(s.revision, p.Revision)
		if ev.SessionID == a.sid && !a.fetchIn && a.viewIsOld() {
			a.fetchView() // else gotView compares the revisions
		}
	case ev.Type == "session_destroyed":
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		ended := p.SessionID == a.sid || ev.SessionID == a.sid
		delete(a.sessions, p.SessionID)
		delete(a.sessions, ev.SessionID)
		if ended {
			a.sessionEnded("session closed")
		}
	case ev.Type == "keymap_changed":
		a.keymapChanged(ev.Payload)
	case ev.Type == "client_perform_requested":
		a.performRequested(ev.Payload)
	case ev.Type == "client_prompt_requested":
		a.promptRequested(ev.Payload)
	case ev.SessionID == a.sid && ev.Type == "block_closed":
		var p struct {
			BlockID string `json:"block_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil {
			a.forgetMouseFor(p.BlockID)
		}
	case ev.SessionID == a.sid && ev.Type == "block_event":
		var be rexapi.BlockEvent
		if json.Unmarshal(ev.Payload, &be) != nil || be.Creator != rexapi.TerminalCreator {
			return
		}
		if be.Name == "clipboard_written" {
			a.clipboardWritten(be)
		} else {
			a.handleStatusEvent(be)
		}
	}
}

func (a *app) applyView(v *rexapi.View) {
	old := a.view
	a.view, a.taking = v, nil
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
			p.Close()
			delete(a.panes, id)
			delete(a.owned, id)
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
