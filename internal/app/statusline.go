package app

import (
	"fmt"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
)

func (a *app) drawStatus(f *screen.Frame) {
	y := f.Rows - 1
	base := "\x1b[38;5;245m"
	for x := 0; x < f.Cols; x++ {
		f.Set(x, y, screen.Cell{SGR: base})
	}
	// The right side gets its space first, so a long window list cannot
	// push it off a narrow screen. In it, the indicators (reconnect state,
	// key sequence, [copy]) say what the keys do now, so a notice gets
	// only the space that they leave. The notice comes before [copy]: it
	// may say why a selection ended.
	var lead, mode string
	notice := a.msg
	if a.reconnecting { // from the state, so no key or table can hide it
		lead = "reconnecting…"
	}
	switch {
	case len(a.pending) > 0:
		mode, notice = "["+a.pendingText()+"]", ""
	case a.copy != nil && a.search.typing:
		mode = a.searchText(max(f.Cols-20, f.Cols/2))
	case a.copy != nil:
		mode = "[copy]"
	case a.modeName() != "":
		mode = "[" + a.modeName() + "]"
	}
	room := f.Cols - 1 - text.DisplayWidth(lead) - text.DisplayWidth(mode)
	for _, s := range []string{lead, mode} {
		if s != "" {
			room-- // the space after it, or before it
		}
	}
	var parts []string
	for _, s := range []string{lead, strings.TrimRight(fit(notice, room), " "), mode} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	right := strings.Join(parts, " ")
	limit := f.Cols
	if right != "" {
		start := max(0, f.Cols-text.DisplayWidth(right)-1)
		f.Text(start, y, right, "\x1b[33m")
		limit = start - 1
	}
	// Reverse video takes the text color from the host's background, so
	// the label is as readable as green text in any theme.
	x := textUpTo(f, 0, y, limit, " "+a.view.Label+" ", "\x1b[7;32m")
	x = textUpTo(f, x, y, limit, "│ ", base)
	for i, w := range a.view.Windows {
		label := a.windowName(&w)
		sgr, num := base, fmt.Sprintf(" %d:", i+1)
		if w.WindowID == a.view.ActiveWindowID {
			sgr, num = "\x1b[1;37m", " •"+num
		}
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
		x = textUpTo(f, x, y, limit-mw, num+label, sgr)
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

// fit returns the longest prefix of s that is at most w cells wide. A
// combining mark stays with its base rune.
func fit(s string, w int) string {
	n := 0
	for i, r := range s {
		if n += text.DisplayWidth(string(r)); n > w {
			return s[:i]
		}
	}
	return s
}
