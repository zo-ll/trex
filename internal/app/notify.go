package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// trex passes desktop notifications on to the host terminal: those that a
// program asks for, and one when a program such as an agent needs an answer, has
// an error or is done. Only for a pane that is not in sight, and only from the
// client that the user used last.

// notices holds the notifications of the last noticeWindow, at most noticeLimit.
type notices []notice

type notice struct {
	at    time.Time
	block string
	asked bool // the program asked for it, and it is no status
	body  string
}

const (
	noticeLimit  = 5 // notifications in noticeWindow
	noticeWindow = 30 * time.Second
	sameNews     = 2 * time.Second // a program can tell one thing in two ways
)

// hostFocus handles a report of the host terminal. The program in the focused
// pane gets it too, as it does when the user changes the pane.
func (a *app) hostFocus(focused bool) {
	a.unfocused = !focused
	a.tellFocus()
}

// tellFocus tells the focused program whether the host terminal has the focus.
// trex does it also when it enters a session: the program can have lost the focus
// with a trex that ended. If another client owns the pane, the user may be there,
// so trex does not take the focus from the program then.
func (a *app) tellFocus() {
	b := a.focusedBlock()
	if b == "" || a.unfocused && a.otherOwner(b) {
		return
	}
	action := "in"
	if a.unfocused {
		action = "out"
	}
	a.send("block.event", map[string]any{"block_id": b,
		"event": map[string]any{"type": "focus", "payload": map[string]any{"action": action}}})
}

// looksAt reports whether the user can see the block: its pane is in sight.
// The host terminal can be on the screen also when it does not have the
// focus, and it cannot tell whether other windows cover it (#48). Other
// clients show the same window, which is part of the session.
func (a *app) looksAt(id string) bool {
	return layout.InSight(a.layout, a.boxes, id)
}

// notifyStatus tells the user about a new status of a program in block id of
// session sid. old is the state before, or "".
func (a *app) notifyStatus(sid, id, old string, r rexapi.StatusRecord) {
	what := map[string]string{"blocked": "needs an answer", "error": "has an error", "done": "is done"}[r.State]
	// A part of some work that is done, such as build/test, is no news.
	if what == "" || old == r.State || r.State == "done" && strings.Contains(r.ID, "/") {
		return
	}
	text := r.Msg
	if text == "" {
		text = r.Title
	}
	a.notify(sid, id, false, what, text)
}

// notifyProgram passes on a notification that a program in block id of
// session sid asked for.
func (a *app) notifyProgram(sid, id string, n rexapi.Notification) {
	if n.Title == "" && n.Body == "" {
		return
	}
	a.notify(sid, id, true, n.Title, n.Body)
}

// notify shows a notification about block id of session sid. The title starts
// with the place of the block, so no program can speak for another one.
func (a *app) notify(sid, id string, asked bool, title, body string) {
	body = plain(body, 300)
	if sid != a.sid {
		a.notifyOther(sid, id, asked, title, body)
		return
	}
	w := a.windowOf(id)
	if w == nil || a.looksAt(id) || !a.notices.allow(id, asked, body, time.Now()) {
		return
	}
	title = a.noticeTitle(a.view, a.shownState(), w, asked, title)
	a.ifUsedLast(sid, func() { _ = term.Notify(a.out, title, body) })
}

// noticeTitle puts the place of window w of view v in front of a title: the
// session, the number of the window and its name.
func (a *app) noticeTitle(v *rexapi.View, s *sessionState, w *rexapi.Window, asked bool, title string) string {
	n := slices.IndexFunc(v.Windows, func(o rexapi.Window) bool { return o.WindowID == w.WindowID }) + 1
	place := fmt.Sprintf("%s %d:%s", v.Label, n, s.windowName(w))
	if asked && title != "" {
		place += ":"
	}
	return plain(place+" "+title, 100)
}

// notifyOther notifies about block id of session sid, which trex does not
// show. trex needs the view of that session, and must know whether a trex shows
// it, so it reads them off the main loop.
func (a *app) notifyOther(sid, id string, asked bool, title, body string) {
	if !a.notifyOthers {
		return
	}
	if a.c == nil { // tests without a server: the view that trex has
		if v := a.session(sid).view; v != nil {
			a.notifyIn(sid, v, false, "", id, asked, title, body)
		}
		return
	}
	// The checks below ask the server. When the limit refuses the
	// notification anyway, they are work for nothing, and a busy session can
	// cause many of them.
	if a.notices.full(id, asked, body, time.Now(), a.othersPending) {
		return
	}
	v := a.session(sid).view
	if v != nil && a.sessions[sid].revision > v.Revision {
		v = nil // old
	}
	me := a.c.ClientID
	a.othersPending++
	a.later(func(ctx context.Context, c *rexapi.Control) (then func()) {
		defer func() {
			next := then
			then = func() {
				a.othersPending--
				next()
			}
		}()
		// trex can run in a pane of the server. Its own notifications then
		// come back as those of that pane, and must not go round again.
		if id == session.SelfBlock() && session.IsSelf(ctx, c, sid, id) {
			return func() {}
		}
		var err error
		if v == nil {
			v = &rexapi.View{}
			err = c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v)
		}
		if err != nil {
			return func() {}
		}
		shown, older := trexShows(ctx, c, me, sid)
		if older {
			return func() {} // that trex notifies for its session itself
		}
		// The name of a window that the user did not name is the program
		// of its focused pane, which trex does not follow in other sessions.
		program := ""
		if w := windowIn(v, id); w != nil && w.AutoNamed() {
			var p rexapi.ProcessChanged
			args := map[string]any{"session_id": sid, "block_id": w.FocusedBlockID, "args": map[string]any{}}
			if c.Call(ctx, rexapi.TerminalCreator+".process", args, &p) == nil && p.Foreground != nil {
				program = programName(p.Foreground)
			}
		}
		return func() { a.notifyIn(sid, v, shown, program, id, asked, title, body) }
	})
}

// trexShows reports whether a trex other than client me shows session sid, and
// whether one of them is an older trex, which does not know serverIdleAction.
func trexShows(ctx context.Context, c *rexapi.Control, me, sid string) (shown, older bool) {
	ids := otherTrex(ctx, c, me, map[string]any{"session_id": sid})
	for _, id := range ids {
		err := c.Call(ctx, "client.perform", map[string]any{"client_id": id, "action": serverIdleAction,
			"session_id": sid, "timeout_ms": 1000}, nil)
		var rerr *rexapi.Error
		if errors.As(err, &rerr) && rerr.Code == "not_supported" {
			return true, true
		}
	}
	return len(ids) > 0, false
}

// notifyIn ends notifyOther on the main loop, with v, the view of session sid.
// shown tells whether a trex shows the session. If one does, and the block is
// in sight there, there is no notification. That trex has the same layout of
// the panes, but maybe another size: trex uses its own. program is the program
// in the focused pane of a window that the user did not name, if trex read it.
func (a *app) notifyIn(sid string, v *rexapi.View, shown bool, program, id string, asked bool, title, body string) {
	s := a.sessions[sid]
	if s == nil || sid == a.sid { // the session ended, or trex shows it by now
		return
	}
	if s.view == nil || v.Revision >= s.view.Revision {
		s.view = v
	}
	w := windowIn(v, id)
	if w == nil || shown && a.inSightOf(v, id) || !a.notices.allow(id, asked, body, time.Now()) {
		return
	}
	if program != "" {
		s.block(w.FocusedBlockID).program = program
	}
	title = a.noticeTitle(v, s, w, asked, title)
	a.ifUsedLast(sid, func() { _ = term.Notify(a.out, title, body) })
}

// inSightOf reports whether block id is in sight in the active window of view
// v, at the size of this trex.
func (a *app) inSightOf(v *rexapi.View, id string) bool {
	w := v.Active()
	if w == nil {
		return false
	}
	size := a.hostSize()
	placed, boxes := layout.Place(w, size.Cols, a.paneRows(size.Rows))
	return layout.InSight(placed, boxes, id)
}

// windowIn returns the window of view v with block id, or nil.
func windowIn(v *rexapi.View, id string) *rexapi.Window {
	for i := range v.Windows {
		if w := &v.Windows[i]; slices.Contains(w.Blocks(), id) {
			return w
		}
	}
	return nil
}

// allow reports whether a notification of a block can come now, and counts it.
// full reports whether allow would refuse a notification now, with pending
// more that are not yet recorded.
func (n notices) full(block string, asked bool, body string, now time.Time, pending int) bool {
	count := pending
	for _, o := range n {
		if now.Sub(o.at) >= noticeWindow {
			continue
		}
		count++
		if now.Sub(o.at) < sameNews && o.block == block && o.asked != asked && body != "" && o.body == body {
			return true
		}
	}
	return count >= noticeLimit
}

func (n *notices) allow(block string, asked bool, body string, now time.Time) bool {
	*n = slices.DeleteFunc(*n, func(o notice) bool { return now.Sub(o.at) >= noticeWindow })
	if n.full(block, asked, body, now, 0) {
		return false
	}
	*n = append(*n, notice{now, block, asked, body})
	return true
}

// plain returns at most limit characters of s, on one line, without characters
// that do not show or change the direction of the text.
func plain(s string, limit int) string {
	const joiner = 0x200d // in emoji
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case r == unicode.ReplacementChar || unicode.Is(unicode.C, r) && r != joiner:
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit-1]) + "…"
	}
	return s
}
