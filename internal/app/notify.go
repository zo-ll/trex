package app

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/rexapi"
)

// trex passes desktop notifications on to the host terminal: those that a
// program asks for, and one when a program such as an agent needs an answer, has
// an error or is done. Only for a pane that the user does not look at.

// notices limits the notifications.
type notices struct {
	sent []time.Time // the last ones, at most noticeLimit
	last map[string]notice
}

// notice is the last notification of a block.
type notice struct {
	at    time.Time
	state string // the program status, or "" for one that the program asked for
}

const (
	noticeLimit  = 5                // notifications in noticeWindow
	noticeWindow = 30 * time.Second //
	sameNews     = 2 * time.Second  // a program can tell one thing in two ways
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

// looksAt reports whether the user sees the block.
func (a *app) looksAt(id string) bool {
	return !a.unfocused && slices.ContainsFunc(a.layout, func(pl layout.Placed) bool { return pl.BlockID == id })
}

// notifyStatus tells the user about a new status of a program. old is the state
// before, or "".
func (a *app) notifyStatus(id, old string, r rexapi.StatusRecord) {
	what := map[string]string{"blocked": "needs an answer", "error": "has an error", "done": "is done"}[r.State]
	// A part of some work that is done, such as build/test, is no news.
	if what == "" || old == r.State || r.State == "done" && strings.Contains(r.ID, "/") {
		return
	}
	text := r.Msg
	if text == "" {
		text = r.Title
	}
	a.notify(id, r.State, what, text)
}

// notifyProgram passes on a notification that a program asked for.
func (a *app) notifyProgram(id string, n rexapi.Notification) {
	if n.Title == "" && n.Body == "" {
		return
	}
	a.notify(id, "", n.Title, n.Body)
}

// notify shows a notification about a block. The title starts with the place of
// the block, so no program can speak for another one.
func (a *app) notify(id, state, title, body string) {
	w := a.windowOf(id)
	if w == nil || a.looksAt(id) || !a.notices.allow(id, state, time.Now()) {
		return
	}
	n := slices.IndexFunc(a.view.Windows, func(o rexapi.Window) bool { return o.WindowID == w.WindowID }) + 1
	place := fmt.Sprintf("%s %d:%s", a.view.Label, n, a.windowName(w))
	if state == "" && title != "" {
		place += ":"
	}
	_ = term.Notify(a.out, plain(place+" "+title, 100), plain(body, 300))
}

// allow reports whether a notification of a block can come now, and counts it.
func (n *notices) allow(id, state string, now time.Time) bool {
	rank := map[string]int{"done": 1, "error": 2, "blocked": 3}
	if l, ok := n.last[id]; ok && now.Sub(l.at) < sameNews {
		one := (l.state == "") != (state == "")                 // asked for, and reported
		if one || state != "" && rank[state] <= rank[l.state] { // or less urgent
			return false
		}
	}
	n.sent = slices.DeleteFunc(n.sent, func(t time.Time) bool { return now.Sub(t) >= noticeWindow })
	if len(n.sent) >= noticeLimit {
		return false
	}
	n.sent = append(n.sent, now)
	if n.last == nil {
		n.last = map[string]notice{}
	}
	for b, l := range n.last {
		if now.Sub(l.at) >= sameNews {
			delete(n.last, b)
		}
	}
	n.last[id] = notice{now, state}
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
