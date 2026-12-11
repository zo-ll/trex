package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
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
	text              string // what the program said, or ""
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

// noteNotification marks a block whose program sent a notification. trex can
// run in a pane itself: its own notifications then come back as those of that
// pane, and are no news.
func (a *app) noteNotification(sid, id string, n rexapi.Notification) {
	if id == session.SelfBlock() {
		return
	}
	b := a.session(sid).block(id)
	b.notified, b.notice = time.Now(), n.Title
	if n.Title == "" || n.Body != "" {
		b.notice = strings.TrimPrefix(n.Title+": "+n.Body, ": ")
	}
	if sid == a.sid {
		a.dirty = true
	}
}

// notifiedIn reports whether a program in window w sent a notification since
// the user was last there. s and active are as for programStateIn.
func (a *app) notifiedIn(s *sessionState, active string, w *rexapi.Window) bool {
	return w.WindowID != active && slices.ContainsFunc(w.Blocks(), func(id string) bool {
		b := s.blocks[id]
		return b != nil && b.notified.After(a.visited[w.WindowID])
	})
}

// sessionNotified is notifiedIn for all windows of session sid.
func (a *app) sessionNotified(sid string) bool {
	v, s, active := a.sessionView(sid)
	return v != nil && slices.ContainsFunc(v.Windows, func(w rexapi.Window) bool { return a.notifiedIn(s, active, &w) })
}

// otherNews returns the news of the other sessions, the most urgent first.
func (a *app) otherNews() []news {
	var all []news
	for sid, s := range a.sessions {
		if sid == a.sid || s.view == nil {
			continue
		}
		n := news{sid: sid, label: s.view.Label}
		for _, w := range s.view.Windows {
			for _, id := range w.Blocks() {
				b := s.blocks[id]
				if b == nil {
					continue
				}
				if st, said := b.news(a.visited[w.WindowID]); newsUrgency[st] > newsUrgency[n.state] {
					n.state, n.text, n.window, n.block = st, said, w.WindowID, id
				}
			}
		}
		if n.state != "" {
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

// news returns the most urgent news of the block for a user who was last in its
// window at visited, or "", and what the program said about it.
func (b *blockInfo) news(visited time.Time) (state, said string) {
	if b.notified.After(visited) {
		state, said = "notified", b.notice
	}
	for _, id := range slices.Sorted(maps.Keys(b.states)) { // the same one each time
		r := b.states[id]
		if r.State != "blocked" && !r.UpdatedAt.After(visited) {
			continue
		}
		if newsUrgency[r.State] > newsUrgency[state] {
			state, said = r.State, r.Msg
			if said == "" {
				said = r.Title
			}
		}
	}
	return state, plain(said, 100)
}

// checkNews redraws the status line if the news of the other sessions changed.
func (a *app) checkNews() {
	if !slices.Equal(a.otherNews(), a.drawnNews) {
		a.dirty = true
	}
}

// newsPieces returns the news for the right end of the status line. Without
// names, it is only the most urgent mark, with the number of sessions if there
// are more. The text of the most urgent news comes too, if enough of it fits in
// free columns.
func (a *app) newsPieces(names bool, free int) []piece {
	const enough = 10
	var ps []piece
	for i, n := range a.drawnNews {
		m := newsMarks[n.state]
		click := func() { a.goTo(n.sid, n.window, n.block) }
		label := " " + plain(n.label, 24)
		if !names && len(a.drawnNews) > 1 {
			label = fmt.Sprintf(" %d", len(a.drawnNews))
		}
		ps = append(ps, piece{text: "  "}, piece{m.text, m.sgr, click}, piece{label, brightText, click})
		if !names {
			break
		}
		if i == 0 && n.text != "" {
			t := " " + n.text
			if text.DisplayWidth(t) > free {
				t = fit(t, free-1) + "…"
			}
			if free >= enough {
				ps = append(ps, piece{t, quietText, click})
			}
		}
	}
	return ps
}
