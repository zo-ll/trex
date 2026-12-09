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

// usedElsewhere reports whether the user used another client last. All clients of
// a session get its events, so each would notify. A client takes the panes that
// it shows when the user works there (takeBack), so the owner of the focused
// pane is the client that the user used last.
func (a *app) usedElsewhere() bool {
	b := a.focusedBlock()
	return b != "" && a.otherOwner(b)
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
	a.notify(id, false, what, text)
}

// notifyProgram passes on a notification that a program asked for.
func (a *app) notifyProgram(id string, n rexapi.Notification) {
	if n.Title == "" && n.Body == "" {
		return
	}
	a.notify(id, true, n.Title, n.Body)
}

// notify shows a notification about a block. The title starts with the place of
// the block, so no program can speak for another one.
func (a *app) notify(id string, asked bool, title, body string) {
	w := a.windowOf(id)
	body = plain(body, 300)
	if w == nil || a.looksAt(id) || a.usedElsewhere() || !a.notices.allow(id, asked, body, time.Now()) {
		return
	}
	n := slices.IndexFunc(a.view.Windows, func(o rexapi.Window) bool { return o.WindowID == w.WindowID }) + 1
	place := fmt.Sprintf("%s %d:%s", a.view.Label, n, a.windowName(w))
	if asked && title != "" {
		place += ":"
	}
	_ = term.Notify(a.out, plain(place+" "+title, 100), body)
}

// allow reports whether a notification of a block can come now, and counts it.
func (n *notices) allow(block string, asked bool, body string, now time.Time) bool {
	*n = slices.DeleteFunc(*n, func(o notice) bool { return now.Sub(o.at) >= noticeWindow })
	same := func(o notice) bool {
		return now.Sub(o.at) < sameNews && o.block == block && o.asked != asked && body != "" && o.body == body
	}
	if len(*n) >= noticeLimit || slices.ContainsFunc(*n, same) {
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
