package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// With TREX_NOTIFY=1, trex also sends the news of all sessions to its terminal
// as notifications (OSC 777). It is for a terminal on a phone, which the user
// does not look at. Such a terminal shows none while it is on the screen, so
// trex also sends the news of a pane that is in sight.

// notices holds the notifications of the last noticeWindow, at most noticeLimit.
type notices []notice

type notice struct {
	at    time.Time
	block string
	state string // of the program, or "" if the program asked for the notification
	body  string
}

const (
	noticeLimit  = 5 // notifications in noticeWindow
	noticeWindow = 30 * time.Second
	sameNews     = 2 * time.Second // a program can tell one thing in two ways
)

// notifyStatus tells the user about a new status of a program in block id of
// session sid. old is the state before, or "".
func (a *app) notifyStatus(sid, id, old string, r rexapi.StatusRecord) {
	state := r.State
	// OpenCode is idle after its work, and reports done only as an experiment.
	// Another agent can be idle because the user stopped it.
	if r.App == "opencode" && r.ID == "" && old == "working" && state == "idle" {
		state = "done"
	}
	what := map[string]string{"blocked": "needs an answer", "error": "has an error", "done": "is done"}[state]
	// A part of some work that is done, such as build/test, is no news.
	if what == "" || old == state || state == "done" && strings.Contains(r.ID, "/") {
		return
	}
	if k := kinds[r.Kind]; r.State == "blocked" && k.notice != "" {
		what = k.notice
	}
	body := r.Msg
	if body == "" {
		body = r.Title
	}
	a.notify(sid, id, r.App, state, what, body)
}

// notifyProgram passes on a notification that a program in block id of session
// sid asked for.
func (a *app) notifyProgram(sid, id string, n rexapi.Notification) {
	a.notify(sid, id, "", "", n.Title, n.Body)
}

// notify sends a notification about block id of session sid. The title starts
// with the place of the block, so no program can speak for another one. program
// is the name of the program, or "" if it is not known, and state its new state,
// or "" if the program asked for the notification.
func (a *app) notify(sid, id, program, state, title, body string) {
	// trex can run in a pane itself. Its own notifications then come back as
	// those of that pane, and must not go round again.
	if !a.notifies || a.inPane && id == session.SelfBlock() {
		return
	}
	body = plain(body, 300)
	if !a.notices.allow(id, state, body, time.Now()) {
		return
	}
	place := a.placeOf(sid, id, program)
	if state == "" && title != "" {
		place += ":"
	}
	_ = term.Notify(a.out, plain(place+" "+title, 100), body)
}

// placeOf names the place of block id of session sid: the session, the number
// of the window and its name, such as "main 2:claude". Without a view that has
// the block, as in a new session, it is less. In a session that trex does not
// show, it does not follow the programs that give most windows their names.
// Then the name is program, or none.
func (a *app) placeOf(sid, id, program string) string {
	v, name := a.view, a.windowName
	if sid != a.sid {
		s := a.session(sid)
		v, name = s.view, s.windowName
	}
	if v == nil {
		return "trex"
	}
	label := plain(v.Label, 40)
	for i := range v.Windows {
		if w := &v.Windows[i]; slices.Contains(w.Blocks(), id) {
			n := name(w)
			if w.AutoNamed() && n == w.Label {
				n = program
			}
			place := fmt.Sprintf("%s %d", label, i+1)
			if n != "" {
				place += ":" + plain(n, 40)
			}
			return place
		}
	}
	return label
}

// allow reports whether a notification of a block can come now, and counts it.
// It refuses the same news in another form: a status after a notification with
// the same text, or the same state in two records, as OpenCode reports it for
// the program and for its session.
func (n *notices) allow(block, state, body string, now time.Time) bool {
	*n = slices.DeleteFunc(*n, func(o notice) bool { return now.Sub(o.at) >= noticeWindow })
	same := func(o notice) bool {
		if now.Sub(o.at) >= sameNews || o.block != block {
			return false
		}
		if o.state == state {
			return state != ""
		}
		return (o.state == "" || state == "") && body != "" && o.body == body
	}
	if len(*n) >= noticeLimit || slices.ContainsFunc(*n, same) {
		return false
	}
	*n = append(*n, notice{now, block, state, body})
	return true
}
