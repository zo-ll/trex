package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// pickSession switches to the session that the user picks.
func (a *app) pickSession() {
	a.chooseSession("Sessions", false, func(sid, _, _ string) { a.switchSession(sid) })
}

// chooseSession lists the sessions in a picker, with others only those that trex
// does not show, and runs then with the one that the user picks. Labels can repeat; name then starts with the end of the ID,
// as rex ls shows it. trex reads the status of the other sessions first, for
// their marks.
func (a *app) chooseSession(title string, others bool, then func(sid, label, name string)) {
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var list struct {
			Sessions []sessionItem `json:"sessions"`
		}
		err := c.Call(ctx, "session.list", map[string]any{}, &list)
		return func() {
			if err != nil {
				a.status("sessions: " + err.Error())
				return
			}
			a.readOthers(func() { a.openSessionPicker(title, others, list.Sessions, then) })
		}
	})
}

// openSessionPicker shows the sessions in a picker, each with the mark of its
// most urgent program status.
func (a *app) openSessionPicker(title string, others bool, sessions []sessionItem, then func(sid, label, name string)) {
	p := &widget.Picker{Title: title}
	labels := map[string]int{}
	for _, s := range sessions {
		labels[s.Label]++ // also of this one, so a name is the same in each list
	}
	if others {
		sessions = slices.DeleteFunc(sessions, func(s sessionItem) bool { return s.ID == a.sid })
		if len(sessions) == 0 {
			a.status("there is no other session")
			return
		}
	}
	picked := map[string]int{}
	names := make([]string, len(sessions))
	for i, s := range sessions {
		names[i] = s.Label
		if labels[s.Label] > 1 {
			names[i] = s.ID[max(0, len(s.ID)-6):] + " " + s.Label // a long label is cut
		}
		item := fmt.Sprintf("%d  %s", i+1, names[i])
		if m := a.sessionMark(s.ID); m != "" {
			item += "  " + m
		}
		if a.sessionNotified(s.ID) {
			item += "  " + newsMarks["notified"].text
		}
		if s.ID == a.sid {
			item += "  (this one)"
		}
		p.Items = append(p.Items, item)
		picked[item] = i
	}
	a.open(p, func(ok bool) {
		if ok {
			i := picked[p.Choice()]
			then(sessions[i].ID, sessions[i].Label, names[i])
		}
	})
}

type sessionItem struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// sendWindow moves the window that is active now to the session that the user
// picks. Its programs run on. trex stays in this session, but follows the last
// window, because the session is then empty.
//
// It waits for a current view: the user may have changed the window just before.
func (a *app) sendWindow() {
	a.whenCurrent(a.sendWindowOf)
}

func (a *app) sendWindowOf(w *rexapi.Window) {
	id := w.WindowID
	a.chooseSession("Send window "+a.windowName(w)+" to", true, func(to, _, _ string) {
		req := map[string]any{"window_id": id, "to_session_id": to}
		if w := a.view.Window(id); w != nil {
			a.releaseIn(w) // the mouse cannot reach its programs in the other session
		}
		if len(a.view.Windows) > 1 || a.view.Window(id) == nil {
			a.send("session.transfer_window", req)
			return
		}
		old := a.sid
		a.ended = old // so sessionEnded does not look for another one
		req["session_id"], req["focus"] = old, true
		a.later(func(ctx context.Context, c *rexapi.Control) func() {
			var v *rexapi.View
			gone := false
			err := c.Call(ctx, "session.transfer_window", req, nil)
			if err != nil {
				// Another client can have moved or closed the window.
				var now *rexapi.View
				now, gone, _ = session.Recover(ctx, c, old, false)
				if gone || now != nil && len(now.Windows) == 0 {
					gone, err = true, errors.New("the window is gone")
				}
			} else if v, err = session.Attach(ctx, c, to); err != nil {
				gone = true // the window is there, but trex cannot follow it
			}
			return func() {
				if err != nil {
					a.status("send window: " + err.Error())
				}
				if v != nil && a.sid == old {
					// The same blocks come again, but the server ended their
					// streams in the old session.
					if a.copy != nil {
						a.exitCopy()
					}
					a.closePanes(nil)
				}
				if v != nil || a.sid != old {
					a.leaveEnded(old, "", to, v)
					return
				}
				a.ended = ""
				if gone {
					a.sessionEnded("session has no windows")
				}
			}
		})
	})
}

// newSession asks for a label, creates a session with one shell, and
// switches to it. An empty label lets the server choose one.
func (a *app) newSession() {
	a.prompt("New session", "", func(label string) {
		a.later(func(ctx context.Context, c *rexapi.Control) func() {
			var err error
			if label = strings.TrimSpace(label); label == "" {
				label, err = session.NumberName(ctx, c)
			}
			var created struct {
				SessionID string `json:"session_id"`
			}
			if err == nil {
				err = c.Call(ctx, "session.create", map[string]any{"label": label,
					"initial_windows": []any{map[string]any{"layout": session.NewShell("", a.theme)}}}, &created)
			}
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
// which keeps running. A session can have no windows: the server keeps one
// whose last pane closed, also over a restart. It gets a new window then,
// because the user asked for that session.
func (a *app) switchSession(sid string) {
	if sid == "" || sid == a.sid {
		return
	}
	theme := a.theme // read on the main loop
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		v, err := session.Attach(ctx, c, sid)
		if err == nil && len(v.Windows) == 0 {
			v, err = session.AddWindow(ctx, c, sid, theme)
		}
		return func() {
			if err != nil {
				a.status("attach: " + err.Error())
				return
			}
			a.enterSession(sid, v)
		}
	})
}

// enterSession shows session sid, to which the connection is attached by
// now. Held mouse buttons get their releases while the old session is
// still attached; then the connection detaches from it. An open modal
// asked about the old session, so it closes without an answer.
func (a *app) enterSession(sid string, v *rexapi.View) {
	if old := a.showSession(sid, v); old != "" {
		a.leaveSession(old)
	}
}

func (a *app) leaveSession(sid string) {
	a.call("session.detach", map[string]any{"session_id": sid}, func(error) {})
}

// showSession is enterSession without the detach. It returns the session to
// detach from, or "".
func (a *app) showSession(sid string, v *rexapi.View) string {
	a.modal = nil
	a.releaseAll()
	a.held = nil
	if a.copy != nil {
		a.exitCopy()
	}
	old := a.sid
	// trex stays attached to a session that lost its last pane. The server ends
	// that pane for good when trex leaves, and the user may want it back.
	empty := a.view != nil && len(a.view.Windows) == 0
	a.emptied = slices.DeleteFunc(a.emptied, func(id string) bool { return id == sid || id == old })
	if empty && old != sid {
		a.emptied = append(a.emptied, old)
	}
	if old != sid {
		a.leftSession(old)
	}
	a.sid = sid
	a.splitting, a.changed = 0, 0 // revisions belong to one session
	a.actedAt = time.Now()
	a.applyView(v)
	if a.viewIsOld() {
		a.fetchView()
	}
	a.tellFocus()
	if old == sid || empty {
		return ""
	}
	return old
}

// sessionEnded moves to another session after the current one closed or
// lost its last window. With no other session, trex quits with reason.
func (a *app) sessionEnded(reason string) {
	if a.ended == a.sid { // the server can report one end in two ways
		return
	}
	old := a.sid
	a.ended = old
	keep := slices.Clone(a.emptied)
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		sid, v, err := session.Next(ctx, c, old, keep...)
		if err != nil {
			reason += "; " + err.Error()
		}
		return func() { a.leaveEnded(old, reason, sid, v) }
	})
}

// leaveEnded enters session sid, which session.Next found, or quits if v is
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

func (a *app) renameSession() {
	a.rename("Rename session", a.view.Label, "session.set_label", map[string]any{})
}

func (a *app) renameWindow() {
	if w := a.view.Active(); w != nil {
		label := w.Label
		if w.AutoNamed() {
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

// destroySession destroys the session that the user picks, after a question.
func (a *app) destroySession() {
	a.chooseSession("Destroy session", false, func(sid, label, name string) {
		a.confirm("Destroy session "+name+"? Its programs end.", func() {
			a.later(func(ctx context.Context, c *rexapi.Control) func() {
				err := destroyLabeled(ctx, c, sid, label)
				return func() {
					if err == nil {
						return // if it was this one, an event tells
					}
					a.status("destroy session: " + err.Error())
					if sid != a.sid && !slices.Contains(a.emptied, sid) {
						a.leaveSession(sid) // destroyLabeled attached to it
					}
				}
			})
		})
	})
}

func (a *app) status(msg string) {
	a.msg = msg
	a.dirty = true
}
