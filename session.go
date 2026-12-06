package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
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
	a.view = v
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
			p.close()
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

// pickSession lists the sessions in a picker and switches to the one the
// user picks.
func (a *app) pickSession() {
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var list struct {
			Sessions []struct {
				ID    string `json:"session_id"`
				Label string `json:"label"`
			} `json:"sessions"`
		}
		err := c.Call(ctx, "session.list", map[string]any{}, &list)
		return func() {
			if err != nil {
				a.status("sessions: " + err.Error())
				return
			}
			p := &tide.Picker{Title: "Sessions"}
			ids := map[string]string{}
			for i, s := range list.Sessions {
				item := fmt.Sprintf("%d  %s", i+1, s.Label)
				if s.ID == a.sid {
					item += "  (this one)"
				}
				p.Items = append(p.Items, item)
				ids[item] = s.ID
			}
			a.open(p, func(ok bool) {
				if ok {
					a.switchSession(ids[p.Choice()])
				}
			})
		}
	})
}

// newSession asks for a label, creates a session with one shell, and
// switches to it. An empty label lets the server choose one.
func (a *app) newSession() {
	a.prompt("New session", "", func(label string) {
		a.later(func(ctx context.Context, c *rexapi.Control) func() {
			req := map[string]any{"initial_windows": []any{map[string]any{"layout": newBlock()}}}
			if label = strings.TrimSpace(label); label != "" {
				req["label"] = label
			}
			var created struct {
				SessionID string `json:"session_id"`
			}
			err := c.Call(ctx, "session.create", req, &created)
			return func() {
				if err != nil {
					a.status("new session: " + err.Error())
					return
				}
				a.switchSession(created.SessionID)
			}
		})
	})
}

// switchSession attaches to session sid and then leaves the current one,
// which keeps running.
func (a *app) switchSession(sid string) {
	if sid == "" || sid == a.sid {
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var att struct {
			View rexapi.View `json:"view"`
		}
		err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, &att)
		return func() {
			if err != nil {
				a.status("attach: " + err.Error())
				return
			}
			a.enterSession(sid, &att.View)
		}
	})
}

// enterSession shows session sid, to which the connection is attached by
// now. Held mouse buttons get their releases while the old session is
// still attached; then the connection detaches from it. An open modal
// asked about the old session, so it closes without an answer.
func (a *app) enterSession(sid string, v *rexapi.View) {
	a.modal = nil
	a.releaseAll()
	a.held = nil
	if a.copy != nil {
		a.exitCopy()
	}
	old := a.sid
	a.sid = sid
	a.applyView(v)
	if old != sid {
		a.call("session.detach", map[string]any{"session_id": old}, func(error) {})
	}
}

// sessionEnded moves to another session after the current one closed or
// lost its last window. With no other session, trex quits with reason.
func (a *app) sessionEnded(reason string) {
	if a.ended == a.sid { // the server can report one end in two ways
		return
	}
	old := a.sid
	a.ended = old
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		sid, v := nextSession(ctx, c, old)
		return func() { a.leaveEnded(old, reason, sid, v) }
	})
}

// leaveEnded enters session sid, which nextSession found, or quits if v is
// nil. If the user switched sessions meanwhile, that choice stays.
func (a *app) leaveEnded(old, reason, sid string, v *rexapi.View) {
	if a.ended == old {
		a.ended = ""
	}
	switch {
	case a.sid != old:
		if v != nil && sid != a.sid {
			a.call("session.detach", map[string]any{"session_id": sid}, func(error) {})
		}
	case v == nil:
		a.quit = reason
	default:
		a.enterSession(sid, v)
	}
}

// nextSession attaches to the first session other than old that has a
// window. It returns a nil view if there is none.
func nextSession(ctx context.Context, c caller, old string) (string, *rexapi.View) {
	var list struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if c.Call(ctx, "session.list", map[string]any{}, &list) != nil {
		return "", nil
	}
	for _, s := range list.Sessions {
		if s.ID == old {
			continue
		}
		var att struct {
			View rexapi.View `json:"view"`
		}
		req := map[string]any{"session_id": s.ID}
		if c.Call(ctx, "session.attach", req, &att) != nil {
			continue // it may have closed meanwhile
		}
		if len(att.View.Windows) > 0 {
			return s.ID, &att.View
		}
		_ = c.Call(ctx, "session.detach", req, nil)
	}
	return "", nil
}

func (a *app) renameSession() {
	a.rename("Rename session", a.view.Label, "session.set_label", map[string]any{})
}

func (a *app) renameWindow() {
	if w := a.view.Active(); w != nil {
		label := w.Label
		if autoNamed(w) {
			label = "" // an empty label keeps the automatic name
		}
		a.rename("Rename window", label, "session.set_window_label", map[string]any{"window_id": w.WindowID})
	}
}

// rename asks for a label and sends it with method. If the server rejects
// it, for example because it is too long, the status line shows why and
// the prompt opens again with the text, so the user can correct it. A
// later success removes that notice, unless another one replaced it.
func (a *app) rename(title, label, method string, args map[string]any) {
	shown := "" // the rejection on the status line
	var ask func(text string)
	ask = func(text string) {
		a.prompt(title, text, func(text string) {
			req := map[string]any{"label": text}
			for k, v := range args {
				req[k] = v
			}
			sid := a.sid
			a.call(method, req, func(err error) {
				switch {
				case sid != a.sid:
				case err != nil:
					shown = err.Error()
					a.status(shown)
					ask(text)
				case shown != "" && a.msg == shown:
					a.status("")
				}
			})
		})
	}
	ask(label)
}

func (a *app) destroySession() {
	sid := a.sid
	a.confirm("Destroy session "+a.view.Label+"? Its programs end.", func() {
		if sid == a.sid { // never another session than the one named
			a.send("session.destroy", map[string]any{})
		}
	})
}

func (a *app) status(msg string) {
	a.msg = msg
	a.dirty = true
}
