package app

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
)

func (a *app) drawStatus(f *screen.Frame) {
	a.barSpots = nil
	y := f.Rows - 1
	if y < 0 || f.Cols < 1 {
		return
	}
	// Only the color of the text tells things apart: the session is
	// green, and the window that the user is in is white. The name of a mode
	// takes the place of the session's, in another color.
	label, labelSGR := " "+a.view.Label+" ", "\x1b[32m"
	if a.host != "" { // a trex in a pane of another trex shows its own status line
		label, labelSGR = " "+a.host+":"+a.view.Label+" ", "\x1b[35m"
	}
	mode := a.modeName()
	if a.copy != nil {
		mode = "copy" // it takes the keys before a key mode does
	}
	if mode != "" {
		label, labelSGR = " "+mode+" ", "\x1b[1;33m"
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
	question := cut(a.questionNotice(), f.Cols/2)
	if question != "" { // also from the state: it waits for the user
		lead = question
	}
	switch {
	case len(a.pending) > 0:
		keys = "[" + a.pendingText() + "]"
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
	a.drawnNews = a.otherNews()

	// What the line shows comes from these alone. When they are the same as
	// for the last frame, so are its cells and the places that take a click.
	b := &a.bar
	b.drawnIn = a.view.ActiveWindowID
	now := &b.now
	now.head = barHead{cols: f.Cols, y: y, label: label, labelSGR: labelSGR, right: right, keep: mode != ""}
	if b.scrolledIn != "" && b.scrolledIn == a.view.ActiveWindowID { // a window switch shows the new window again
		now.head.scrolled, now.head.offset = true, b.offset
	} else {
		b.scrolledIn = ""
	}
	now.windows, now.marks = now.windows[:0], now.marks[:0]
	for i := range a.view.Windows {
		w := &a.view.Windows[i]
		from := len(now.marks)
		now.marks = a.windowMarks(now.marks, w)
		name := a.windowName(w)
		now.windows = append(now.windows, barWindow{
			id: w.WindowID, name: name, width: text.DisplayWidth(name),
			active: w.WindowID == a.view.ActiveWindowID, marks: len(now.marks) - from,
		})
	}
	now.news = append(now.news[:0], a.drawnNews...)
	row := f.Cells[y*f.Cols : (y+1)*f.Cols]
	if b.drawn && now.equal(&b.last) {
		copy(row, b.row)
		a.barSpots = b.spots
		return
	}

	for x := range row {
		row[x] = screen.Cell{SGR: quietText}
	}
	limit := f.Cols
	if right != "" {
		start := max(0, f.Cols-text.DisplayWidth(right)-1)
		f.Text(start, y, right, "\x1b[33m")
		if question != "" {
			a.barSpots = append(a.barSpots, barSpot{start, start + text.DisplayWidth(question), y, a.showQuestion})
		}
		limit = start - 1
	}
	first := piece{text: label, sgr: labelSGR}
	if mode == "" {
		first.click = a.pickSession
	}
	a.drawLine(f, y, limit, first, now)
	b.row = append(b.row[:0], row...)
	b.spots = a.barSpots
	b.last, b.now = b.now, b.last
	b.drawn = true
}

// drawNotice shows the notice at the end of the last row, over the pane, while
// trex passes the keys and has no status line. The next key clears it.
func (a *app) drawNotice(f *screen.Frame) {
	notice := strings.TrimRight(fit(cmp.Or(a.msg, a.questionNotice()), f.Cols-2), " ")
	if f.Rows < 1 || notice == "" {
		return
	}
	notice = " " + notice + " "
	f.Text(f.Cols-text.DisplayWidth(notice), f.Rows-1, notice, "\x1b[33m")
}

// statusBar keeps the status line of the last frame and what it came from.
// The windows that it holds are copies, not those of a view.
type statusBar struct {
	now, last barState
	drawn     bool          // last, row and spots are valid
	row       []screen.Cell // the cells of the line
	spots     []barSpot

	// scrolledIn is the window that was active when the user scrolled the
	// line by offset columns, or "". width is that of the full line, room is the
	// part of it that shows, and start is where the part of the last draw began.
	// These are for drawnIn, the active window of the last draw.
	scrolledIn, drawnIn        string
	offset, width, room, start int
}

// barState is all that the status line shows.
type barState struct {
	head    barHead
	windows []barWindow
	marks   []mark // of all windows, in their order
	news    []news
}

// barHead is what the line shows apart from the windows and the news. keep
// tells that the label is the name of a mode, which must stay.
type barHead struct {
	cols, y                int
	label, labelSGR, right string
	keep                   bool
	scrolled               bool
	offset                 int
}

// barWindow is a window as the status line shows it, with its next marks
// marks of barState.
type barWindow struct {
	id, name     string
	width, marks int
	active       bool
}

func (s *barState) equal(o *barState) bool {
	return s.head == o.head && slices.Equal(s.windows, o.windows) &&
		slices.Equal(s.marks, o.marks) && slices.Equal(s.news, o.news)
}

// The colors of the status line. Bright text is the host's own text color, so
// it is easy to read on a light background too.
const (
	quietText  = "\x1b[38;5;245m"
	brightText = "\x1b[39m"
	hereText   = "\x1b[1;37m"
)

// piece is some text of the status line, in one color. click is what a click on
// it does, or nil. fixed is the length of the start of text that a cut must
// leave, with some text after it.
type piece struct {
	text, sgr string
	click     func()
	fixed     int
}

func piecesWidth(ps []piece) int {
	w := 0
	for _, p := range ps {
		w += text.DisplayWidth(p.text)
	}
	return w
}

// barSpot is a place on the status line that takes a click: the columns
// from <= x < to of row y.
type barSpot struct {
	from, to, y int
	click       func()
}

// drawLine draws the label, the windows and the news of other sessions before
// column limit of row y. What does not fit goes in steps, the least important
// first: the names of the news, and the label, unless it must stay. Then the
// longest names of the other windows become shorter. st holds the windows and
// the news.
func (a *app) drawLine(f *screen.Frame, y, limit int, label piece, st *barState) {
	keep := st.head.keep
	if limit > 0 && limit == f.Cols {
		limit-- // as the space before the label
	}
	a.measureBar(limit, label, st)
	if st.head.scrolled {
		a.drawScrolled(f, y, limit, label, st)
		return
	}
	labelWidth := text.DisplayWidth(label.text)
	fits := func(withLabel, news bool, longest int) bool {
		w := a.windowsWidth(st, longest) + a.newsWidth(news)
		if withLabel || keep {
			w += labelWidth
		}
		return w <= limit
	}
	longest := 0
	for _, w := range st.windows {
		longest = max(longest, w.width)
	}
	longest = min(longest, max(limit, shortName)) // a longer name cannot fit
	withLabel, news := true, true
	switch {
	case fits(true, true, longest):
	case fits(true, false, longest):
		news = false
	default:
		withLabel, news = false, false
		for !fits(false, false, longest) && longest > shortName {
			longest--
		}
	}
	left, right := a.windowPieces(st, longest), a.newsPieces(news)
	if withLabel || keep {
		left = append([][]piece{{label}}, left...)
	}
	at := len(left) - len(st.windows) + slices.IndexFunc(st.windows, func(w barWindow) bool { return w.active })
	// The news shows if the window that the user is in keeps some of its name.
	need := 0
	if keep {
		need = piecesWidth(left[0])
	}
	if at >= 0 && at < len(left) && len(left[at]) > 1 {
		ps := left[at]
		char := 1
		if fit(ps[0].text[ps[0].fixed:], 1) == "" {
			char = 2 // the name starts with a wide character
		}
		need += ps[0].fixed + char + piecesWidth(ps[1:len(ps)-1])
	}
	if w := piecesWidth(right); w+min(need, groupsWidth(left)) <= limit {
		a.drawPieces(f, limit-w, y, limit, right)
		limit -= w
	}
	// The window that the user is in must show: those before it go first.
	from := 0
	if keep {
		from = 1
	}
	if from < at && at < len(left) {
		for w := groupsWidth(left[:at+1]); from < at && w > limit; at-- {
			w -= piecesWidth(left[from])
			left = slices.Delete(left, from, from+1)
		}
	}
	// In the last resort the space before the window goes too.
	if at == 0 && len(left[0]) > 1 && need > limit {
		left[0][0].text = left[0][0].text[1:]
		left[0][0].fixed--
	}
	// A scroll starts at the first window that shows.
	if b := &a.bar; keep || !withLabel {
		skipped := len(st.windows) - (len(left) - from)
		b.start = a.windowsWidth(&barState{windows: st.windows[:skipped], marks: st.marks}, math.MaxInt)
		if !keep {
			b.start += labelWidth
		}
	}
	x := 0
	for _, ps := range left {
		// A window and its marks fit as one: the name is cut first, so a whole
		// name never shows without its marks. Marks need their window number and
		// some of its name: where these do not fit with them, the line ends. The
		// space after a window can go.
		if over := x + piecesWidth(ps[:len(ps)-1]) - limit; over > 0 && len(ps) > 1 {
			whole := ps[0].text
			ps[0].text = fit(whole, text.DisplayWidth(whole)-over)
			if len(ps[0].text) <= ps[0].fixed {
				break
			}
		}
		x = a.drawPieces(f, x, y, limit, ps)
	}
}

// measureBar sets the width of the full line, with whole names, and the room
// for it. The name of a mode does not scroll.
func (a *app) measureBar(limit int, label piece, st *barState) {
	b := &a.bar
	w := text.DisplayWidth(label.text)
	b.width, b.room, b.start = a.windowsWidth(st, math.MaxInt)+a.newsWidth(true), limit, 0
	if st.head.keep {
		b.room -= w
	} else {
		b.width += w
	}
}

// drawScrolled draws the part of the full line that the user scrolled to: the
// label, the windows with whole names, and the news. An arrow at an end tells
// that there is more, and a click on it scrolls there.
func (a *app) drawScrolled(f *screen.Frame, y, limit int, label piece, st *barState) {
	b := &a.bar
	x0 := 0
	if st.head.keep {
		x0 = a.drawPieces(f, 0, y, limit, []piece{label})
	}
	if b.room < 1 || b.width < 1 {
		return
	}
	before := len(a.barSpots)
	line := screen.NewFrame(b.width, 1)
	for x := range line.Cells {
		line.Cells[x] = screen.Cell{SGR: quietText}
	}
	x := 0
	if !st.head.keep {
		x = a.drawPieces(line, x, 0, b.width, []piece{label})
	}
	for _, ps := range append(a.windowPieces(st, math.MaxInt), a.newsPieces(true)) {
		x = a.drawPieces(line, x, 0, b.width, ps)
	}
	b.start = min(max(st.head.offset, 0), max(b.width-b.room, 0))
	n := min(b.room, b.width-b.start)
	part := f.Cells[y*f.Cols+x0:][:n]
	copy(part, line.Cells[b.start:])
	if part[0].Cont { // half of a wide character
		part[0] = screen.Cell{SGR: quietText}
	}
	more := b.start+n < b.width
	if more && line.Cells[b.start+n].Cont {
		part[n-1] = screen.Cell{SGR: quietText}
	}
	moved := slices.Clone(a.barSpots[before:])
	spots := a.barSpots[:before]
	from, to := 0, n // without the arrows, which hide what is under them
	if b.start > 0 {
		f.Text(x0, y, "‹", brightText)
		spots = append(spots, barSpot{x0, x0 + 1, y, func() { a.scrollBar(-max(b.room/2, 1)) }})
		from = 1
	}
	if more {
		f.Text(x0+n-1, y, "›", brightText)
		spots = append(spots, barSpot{x0 + n - 1, x0 + n, y, func() { a.scrollBar(max(b.room/2, 1)) }})
		to = n - 1
	}
	for _, s := range moved {
		s.from, s.to, s.y = max(s.from-b.start, from)+x0, min(s.to-b.start, to)+x0, y
		if s.from < s.to {
			spots = append(spots, s)
		}
	}
	a.barSpots = spots
}

// onBar reports whether row y is the status line.
func (a *app) onBar(y int) bool { return len(a.barSpots) > 0 && a.barSpots[0].y == y }

// scrollBar scrolls the status line by some columns, if it does not fit. It
// stays there until the user goes to another window.
func (a *app) scrollBar(columns int) {
	b := &a.bar
	// After a window switch, the next draw shows the new window first.
	if b.width <= b.room || b.drawnIn != a.view.ActiveWindowID {
		return
	}
	b.scrolledIn = a.view.ActiveWindowID
	b.offset = min(max(b.start+columns, 0), b.width-b.room)
	b.start = b.offset // more events can come before the next draw
	a.dirty = true
}

// groupsWidth is piecesWidth of all pieces of groups.
func groupsWidth(groups [][]piece) int {
	w := 0
	for _, ps := range groups {
		w += piecesWidth(ps)
	}
	return w
}

// drawPieces draws pieces from column x, up to column limit, and returns the
// column after them.
func (a *app) drawPieces(f *screen.Frame, x, y, limit int, ps []piece) int {
	for _, p := range ps {
		to := textUpTo(f, x, y, limit, p.text, p.sgr)
		if p.click != nil && to > x {
			a.barSpots = append(a.barSpots, barSpot{x, to, y, p.click})
		}
		x = to
	}
	return x
}

// shortName is the width to which the line can shorten the name of a window.
const shortName = 4

// windowPieces returns the pieces of each window: its number, its name, and its
// marks. A name wider than longest is cut, but not that of the active window.
func (a *app) windowPieces(st *barState, longest int) [][]piece {
	all := make([][]piece, 0, len(st.windows))
	marks := st.marks
	for i, w := range st.windows {
		sgr := quietText
		if w.active {
			sgr = hereText
		}
		name := shownName(w, longest)
		num := fmt.Sprintf(" %d ", i+1)
		id := w.id
		click := func() { a.send("session.focus_window", map[string]any{"window_id": id}) }
		ps := []piece{{num + name, sgr, click, len(num)}}
		for _, m := range marks[:w.marks] {
			ps = append(ps, piece{text: m.text, sgr: m.sgr, click: click})
		}
		marks = marks[w.marks:]
		all = append(all, append(ps, piece{text: " ", sgr: quietText}))
	}
	return all
}

// shownName returns the name of window w as the line shows it with longest.
func shownName(w barWindow, longest int) string {
	if w.active || w.width <= longest {
		return w.name
	}
	return fit(w.name, longest-1) + "…"
}

// shownWidth is the width of shownName, without the string.
func shownWidth(w barWindow, longest int) int {
	if w.active || w.width <= longest {
		return w.width
	}
	return text.DisplayWidth(fit(w.name, longest-1)) + 1
}

// windowsWidth is groupsWidth of windowPieces(st, longest), without the pieces.
func (a *app) windowsWidth(st *barState, longest int) int {
	total := 0
	marks := st.marks
	for i, w := range st.windows {
		total += numWidth(i+1) + shownWidth(w, longest) + 1 // the space after the window
		for _, m := range marks[:w.marks] {
			total += text.DisplayWidth(m.text)
		}
		marks = marks[w.marks:]
	}
	return total
}

// numWidth is the width of the number n of a window, with its spaces.
func numWidth(n int) int {
	w := 3
	for ; n >= 10; n /= 10 {
		w++
	}
	return w
}

// clickBar does what a click at x, y on the status line does. It reports
// whether there is something.
func (a *app) clickBar(x, y int) bool {
	for _, s := range a.barSpots {
		if y == s.y && x >= s.from && x < s.to {
			if !a.reconnecting {
				s.click()
			}
			return true
		}
	}
	return false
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
