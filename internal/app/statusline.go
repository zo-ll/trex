package app

import (
	"fmt"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
)

func (a *app) drawStatus(f *screen.Frame) {
	y := a.statusRow(f.Rows)
	base := a.look("status").SGR
	for x := 0; x < f.Cols; x++ {
		f.Set(x, y, screen.Cell{SGR: base})
	}
	// Reverse video takes the text color from the host's background, so
	// the label is as readable as green text in any theme. The name of a
	// mode takes the place of the session's, in another color.
	label, labelSGR := " "+a.view.Label+" ", a.look("status.session").SGR
	if a.host != "" { // a trex in a pane of another trex shows its own status line
		label, labelSGR = " "+a.host+":"+a.view.Label+" ", a.look("status.session.remote").SGR
	}
	mode := a.modeName()
	if a.copy != nil {
		mode = "copy" // it takes the keys before a key mode does
	}
	if mode != "" {
		label, labelSGR = " "+mode+" ", a.look("status.mode").SGR
	}
	// The right side gets its space first, so a long window list cannot
	// push it off a narrow screen. The indicators (mode, reconnect state,
	// key sequence, search) say what the keys do now, so a notice gets
	// only the space that they leave.
	var lead, keys string
	notice := a.msg
	if a.reconnecting { // from the state, so no key or table can hide it
		lead = "reconnecting…"
	}
	switch {
	case len(a.pending) > 0:
		keys, notice = "["+a.pendingText()+"]", ""
	case a.copy != nil && a.search.typing:
		keys = a.searchText(max(f.Cols-20, f.Cols/2))
	}
	room := f.Cols - 1 - text.DisplayWidth(lead) - text.DisplayWidth(keys)
	if mode != "" {
		room -= text.DisplayWidth(label) + 1
	}
	for _, s := range []string{lead, keys} {
		if s != "" {
			room-- // the space after it, or before it
		}
	}
	var parts []string
	for _, s := range []string{lead, strings.TrimRight(fit(notice, room), " "), keys} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	right := strings.Join(parts, " ")
	limit := f.Cols
	if right != "" {
		start := max(0, f.Cols-text.DisplayWidth(right)-1)
		f.Text(start, y, right, a.look("status.notice").SGR)
		limit = start - 1
	}
	x := textUpTo(f, 0, y, limit, label, labelSGR)
	sep := a.look("status.separator")
	x = textUpTo(f, x, y, limit, sep.Glyphs, sep.SGR)
	for i, w := range a.view.Windows {
		name := a.windowName(&w)
		win := a.look("status.window")
		if w.WindowID == a.view.ActiveWindowID {
			win = a.look("status.window.focused")
		}
		sgr, num := win.SGR, win.Glyphs+fmt.Sprintf(" %d:", i+1)
		// A label and its marks fit as one: the label is cut first, so a
		// whole label never shows without its marks. Marks need their
		// window number: where the number does not fit with them, the
		// list ends, so no mark shows beside another window's label.
		marks := a.windowMarks(&w)
		mw := 0
		for _, m := range marks {
			mw += text.DisplayWidth(m.text)
		}
		if x+text.DisplayWidth(num)+mw > limit {
			break
		}
		x = textUpTo(f, x, y, limit-mw, num+name, sgr)
		for _, m := range marks {
			x = textUpTo(f, x, y, limit, m.text, m.sgr)
		}
		x = textUpTo(f, x, y, limit, " ", sgr)
	}
}

// textUpTo writes the longest prefix of s that ends before column limit,
// from column x, and returns the column after it. It writes the prefix in
// one Frame.Text call, so combining marks stay on their base rune.
func textUpTo(f *screen.Frame, x, y, limit int, s, sgr string) int {
	if s = fit(s, limit-x); s == "" {
		return x
	}
	return f.Text(x, y, s, sgr)
}

// fit returns the longest prefix of s that is at most w cells wide. It cuts no
// character in two, such as an emoji with a skin tone.
func fit(s string, w int) string { return text.Clip(s, w) }
