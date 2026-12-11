package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/zo-ll/tide/screen"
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

// newsSpot is where the status line shows news, for the mouse.
type newsSpot struct {
	from, to, y int // the columns from <= x < to of row y
	news        news
}

// noteNotification marks a block whose program sent a notification. trex can
// run in a pane itself: its own notifications then come back as those of that
// pane, and are no news.
func (a *app) noteNotification(sid, id string) {
	if id == session.SelfBlock() {
		return
	}
	a.session(sid).block(id).notified = time.Now()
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
				if st := b.news(a.visited[w.WindowID]); newsUrgency[st] > newsUrgency[n.state] {
					n.state, n.window, n.block = st, w.WindowID, id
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
// window at visited, or "".
func (b *blockInfo) news(visited time.Time) string {
	state := ""
	if b.notified.After(visited) {
		state = "notified"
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

// drawNews draws the news so that it ends before column limit of row y, and
// returns the column where the rest of the line must end. windows is the space
// that the session and its windows need. If the names do not fit beside them,
// it shows only the most urgent mark and the number of sessions.
func (a *app) drawNews(f *screen.Frame, y, limit, windows int) int {
	a.newsSpots = nil
	a.drawnNews = a.otherNews()
	if len(a.drawnNews) == 0 {
		return limit
	}
	const gap = 2 // between two sessions, and before the first one
	labels := make([]string, len(a.drawnNews))
	width := 0
	for i, n := range a.drawnNews {
		labels[i] = " " + plain(n.label, 24)
		width += gap + text.DisplayWidth(newsMarks[n.state].text+labels[i])
	}
	shown := a.drawnNews
	if windows+width > limit-1 {
		shown, labels = shown[:1], []string{fmt.Sprintf(" %d", len(shown))}
		width = gap + text.DisplayWidth(newsMarks[shown[0].state].text+labels[0])
		if width > limit/2 { // there is hardly a status line
			return limit
		}
	}
	start := limit - 1 - width
	x := start
	for i, n := range shown {
		x += gap
		m := newsMarks[n.state]
		from := x
		x = f.Text(x, y, m.text, m.sgr)
		x = f.Text(x, y, labels[i], "\x1b[37m")
		a.newsSpots = append(a.newsSpots, newsSpot{from, x, y, n})
	}
	return start
}

// clickNews goes to the pane whose news the status line shows at x, y. It
// reports whether there is one.
func (a *app) clickNews(x, y int) bool {
	for _, s := range a.newsSpots {
		if y == s.y && x >= s.from && x < s.to {
			if !a.reconnecting {
				a.goTo(s.news.sid, s.news.window, s.news.block)
			}
			return true
		}
	}
	return false
}
