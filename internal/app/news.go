package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/zo-ll/tide/text"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// The right end of the status line names the other sessions that have news for
// the user: a program waits, failed, is done, or sent a notification. Without
// news, it is empty.

// news is what the status line tells about one other session: its most urgent
// news, and the pane that has it.
type news struct {
	sid, label, state string
	window, block     string
}

// newsMarks are the marks of the news, and newsUrgency their order: the higher,
// the more the user must know. A program that works is no news.
var (
	newsMarks = map[string]mark{
		"blocked":  {"?", "\x1b[1;31m"},
		"error":    {"✗", "\x1b[1;31m"},
		"done":     {"✓", "\x1b[1;32m"},
		"notified": {"●", "\x1b[1;33m"},
	}
	newsUrgency = map[string]int{"notified": 1, "done": 2, "error": 3, "blocked": 4}
)

// findInPane finds out whether trex runs in a pane of its server. Then the
// notifications of its own pane are no news.
func (a *app) findInPane() {
	if a.c == nil || a.c.Done == nil { // tests without a server
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		in := session.InPane(ctx, c)
		server := session.ServerMark(ctx, c)
		return func() {
			a.startRelay(func() {
				a.inPane, a.relay.placed = in, true
				if server != "" && !slices.Contains(a.relay.servers, server) {
					a.relay.servers = append(a.relay.servers, server)
				}
			})
		}
	})
}

// noteNotification marks a block whose program sent a notification. trex can
// run in a pane itself: its own notifications then come back as those of that
// pane, and are no news. Nor is one of the window that the user is in.
func (a *app) noteNotification(sid, id string) {
	w := a.view.Active()
	if a.inPane && id == session.SelfBlock() || sid == a.sid && w != nil && slices.Contains(w.Blocks(), id) {
		return
	}
	a.forgetNotified(time.Now())
	if a.notified == nil {
		a.notified = map[string]time.Time{}
	}
	a.notified[id] = time.Now()
	if sid == a.sid {
		a.dirty = true
	}
}

// seeNotified drops the notifications of the window that the user is in now.
func (a *app) seeNotified() {
	if w := a.view.Active(); w != nil {
		for _, id := range w.Blocks() {
			delete(a.notified, id)
		}
	}
}

// forgetNotified drops the notifications of blocks that are gone. The server
// reports a block as closed also when its window moves to another session, so
// trex waits until no session has had the block for a while.
func (a *app) forgetNotified(now time.Time) {
	there := map[string]bool{}
	views := []*rexapi.View{a.view}
	for sid, s := range a.sessions {
		if sid != a.sid {
			views = append(views, s.view)
		}
	}
	for _, v := range views {
		if v == nil {
			continue
		}
		for _, w := range v.Windows {
			for _, id := range w.Blocks() {
				there[id] = true
			}
		}
	}
	maps.DeleteFunc(a.notified, func(id string, at time.Time) bool { return !there[id] && now.Sub(at) > time.Hour })
}

// notifiedIn reports whether a program in window w sent a notification that the
// user did not see yet.
func (a *app) notifiedIn(w *rexapi.Window) bool {
	for id := range w.EachBlock() {
		if !a.notified[id].IsZero() {
			return true
		}
	}
	return false
}

// sessionNotified is notifiedIn for all windows of session sid.
func (a *app) sessionNotified(sid string) bool {
	v, _, _ := a.sessionView(sid)
	return v != nil && slices.ContainsFunc(v.Windows, func(w rexapi.Window) bool { return a.notifiedIn(&w) })
}

// otherNews returns the news of the other sessions, the most urgent first.
func (a *app) otherNews() []news {
	var all []news
	for sid := range a.sessions {
		if n := a.sessionNews(sid); n.state != "" {
			all = append(all, n)
		}
	}
	place := func(sid string) int { // a session that is not in the list yet is new
		if i := slices.Index(a.order, sid); i >= 0 {
			return i
		}
		return len(a.order)
	}
	slices.SortFunc(all, func(x, y news) int {
		if d := newsUrgency[y.state] - newsUrgency[x.state]; d != 0 {
			return d
		}
		if d := place(x.sid) - place(y.sid); d != 0 {
			return d
		}
		if x.sid < y.sid {
			return -1
		}
		return 1
	})
	return all
}

// sessionNews returns the most urgent news of the other session sid, with its
// state "" if it has none, or trex shows it or does not know its view.
func (a *app) sessionNews(sid string) news {
	s := a.sessions[sid]
	if sid == a.sid || s == nil || s.view == nil {
		return news{}
	}
	n := news{sid: sid, label: s.view.Label}
	for _, w := range s.view.Windows {
		for id := range w.EachBlock() {
			if st := a.blockNews(s, id, a.visited[w.WindowID]); newsUrgency[st] > newsUrgency[n.state] {
				n.state, n.window, n.block = st, w.WindowID, id
			}
		}
	}
	if n.state == "" {
		return news{}
	}
	return n
}

// blockNews returns the most urgent news of block id of session s for a user who
// was last in its window at visited, or "".
func (a *app) blockNews(s *sessionState, id string, visited time.Time) string {
	state := ""
	if !a.notified[id].IsZero() {
		state = "notified"
	}
	b := s.blocks[id]
	if b == nil {
		return state
	}
	for _, r := range b.states {
		if r.State != "blocked" && !r.UpdatedAt.After(visited) {
			continue
		}
		if newsUrgency[r.State] > newsUrgency[state] {
			state = r.State
		}
	}
	return state
}

// checkNews redraws the status line if the news of the other sessions changed.
func (a *app) checkNews() {
	if !slices.Equal(a.otherNews(), a.drawnNews) {
		a.dirty = true
	}
}

// newsWidth is piecesWidth(a.newsPieces(names)), without the pieces.
func (a *app) newsWidth(names bool) int {
	w := 0
	for _, n := range a.drawnNews {
		w += 2 + text.DisplayWidth(newsMarks[n.state].text)
		switch {
		case names:
			w += 1 + text.DisplayWidth(plain(n.label, 24))
		case len(a.drawnNews) > 1:
			w += 1 + numWidth(len(a.drawnNews)) - 2 // " 3": a space and the digits
		}
		if !names {
			break
		}
	}
	return w
}

// newsPieces returns the news for the right end of the status line. Without
// names, it is only the most urgent mark, with the number of sessions if there
// are more, so that a long name cannot push the mark off the line.
func (a *app) newsPieces(names bool) []piece {
	var ps []piece
	for _, n := range a.drawnNews {
		m := newsMarks[n.state]
		click := func() { a.goTo(n.sid, n.window, n.block) }
		label := " " + plain(n.label, 24)
		if !names {
			label = ""
			if len(a.drawnNews) > 1 {
				label = fmt.Sprintf(" %d", len(a.drawnNews))
			}
		}
		ps = append(ps, piece{text: "  "}, piece{text: m.text, sgr: m.sgr, click: click}, piece{text: label, sgr: brightText, click: click})
		if !names {
			break
		}
	}
	return ps
}
