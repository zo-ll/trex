package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

func (a *app) fetchView() {
	if a.fetchIn {
		a.fetchMore = true
		return
	}
	a.fetchIn = true
	c := a.c // read on the main loop, which is the only writer of a.c
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		defer cancel()
		var v rexapi.View
		if err := c.Call(ctx, "session.view", map[string]any{"session_id": a.sid}, &v); err != nil {
			a.viewCh <- nil
			return
		}
		a.viewCh <- &v
	}()
}

func (a *app) handleEvent(ev rexapi.Event) {
	switch {
	case ev.Type == "session_destroyed":
		var p struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		if p.SessionID == a.sid || ev.SessionID == a.sid {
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
		a.fetchView()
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
	case ev.SessionID == a.sid:
		a.fetchView()
	}
}

func (a *app) applyView(v *rexapi.View) {
	old := a.view
	a.view, a.taking = v, nil
	if len(v.Windows) == 0 {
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
	for id, p := range a.panes {
		if !inView[id] {
			p.Close()
			delete(a.panes, id)
			delete(a.owned, id)
		}
	}
	for id, po := range a.opening { // also stop opens that are still pending
		if !inView[id] {
			po.cancel()
			delete(a.opening, id)
		}
	}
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
