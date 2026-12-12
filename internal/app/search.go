package app

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// search is a search in copy mode. Like vi, it goes forward with / and backward
// with ?, n repeats it, and N repeats it in the other direction. Upper and lower
// case are the same.
type search struct {
	text string // what to find; it stays for the next copy mode
	back bool   // the last search started with ?

	typing    bool // the user types the text to find
	typed     []rune
	typedBack bool // it started with ?

	on    bool     // a search ran in this copy mode: its matches have marks
	scan  *scan    // the search that goes on, or nil
	queue []repeat // the n and N that came while it went on, in runs
	keyed bool     // the last turn of the main loop took a key (see searchTurn)
	nd    *needle  // the text to find, ready for a scan
	memo  memo     // what the searches found
	long  longFind // what the search of a long text found
}

// repeat is n (other false) or N, n times in a row.
type repeat struct {
	other bool
	n     int
}

// matchAt is where a match starts on the screen, scrollback included.
type matchAt struct {
	x, y int32
}

// startSearch lets the user type the text to find. A search that goes on
// ends: what the user types next replaces it.
func (a *app) startSearch(back bool) {
	a.cancelScan()
	a.search.typing, a.search.typed, a.search.typedBack = true, nil, back
	a.dirty = true
}

// searchKey takes a key while the user types. Enter searches, and with no text
// it repeats the last search. Escape goes back to copy mode.
func (a *app) searchKey(p *pane.Pane, k input.Key) {
	s := &a.search
	a.dirty = true
	switch ctrl := k.Mods == input.ModCtrl; {
	case k.Name == input.KeyEnter:
		s.typing = false
		if len(s.typed) > 0 {
			s.text = string(s.typed)
		}
		s.back = s.typedBack
		a.find(p, false)
	case k.Name == input.KeyEscape || ctrl && k.Rune == 'c':
		s.typing = false
	case k.Name == input.KeyBackspace:
		if len(s.typed) == 0 {
			s.typing = false
			return
		}
		n, _ := lastChar(s.typed)
		s.typed = s.typed[:len(s.typed)-n]
	case ctrl && k.Rune == 'u':
		s.typed = nil
	case k.Text() != "":
		s.typed = append(s.typed, []rune(k.Text())...)
	}
}

// lastChar returns the number of runes and cells of the last character of t. It
// can be several runes, such as an emoji with a skin tone. It reads only the end
// of t, because a paste can be long. The number of runes that it reads is even,
// so it does not start between the two runes of a flag in a row of flags.
func lastChar(t []rune) (runes, cells int) {
	end := string(t[max(0, len(t)-64):])
	for {
		ch, w := text.Grapheme(end)
		if len(ch) == len(end) {
			return utf8.RuneCountInString(ch), w
		}
		end = end[len(ch):]
	}
}

// searchPaste adds the first line of a paste to the text.
func (a *app) searchPaste(paste string) {
	line, _, _ := strings.Cut(strings.ReplaceAll(paste, "\r", "\n"), "\n")
	a.search.typed = append(a.search.typed, []rune(line)...)
	a.dirty = true
}

// searchText is what the status line shows while the user types: the end of the
// text, if all of it needs more than width cells.
func (a *app) searchText(width int) string {
	sign := "/"
	if a.search.typedBack {
		sign = "?"
	}
	t := a.search.typed
	from := len(t)
	for from > 0 {
		n, w := lastChar(t[:from])
		if width -= w; width < 0 {
			break
		}
		from -= n
	}
	return sign + string(t[from:]) + "▏"
}

// find moves the copy cursor to the next match, or with other in the other
// direction. After the last match it goes on at the other end. It reads the
// first parts of the pane at once, and the main loop the others (see scan).
// While a search goes on, an n or N waits for it, in its order.
func (a *app) find(p *pane.Pane, other bool) {
	s := &a.search
	if s.text == "" {
		a.status("no search yet")
		return
	}
	s.on = true
	if s.scan != nil && a.stale(s.scan, p) {
		a.cancelScan() // the cursor moved: this one begins from there
	}
	if s.scan != nil {
		if n := len(s.queue); n > 0 && s.queue[n-1].other == other {
			s.queue[n-1].n++
		} else {
			s.queue = append(s.queue, repeat{other, 1})
		}
		return
	}
	a.startScan(p, other)
	for read := 0; s.scan != nil && read < partCells/2; { // a small pane at once
		read += a.scanStep()
	}
	if s.scan != nil {
		a.status(searching + s.text)
	}
}

// startScan begins a search from the copy cursor. A long text needs no scan
// (see findLong).
func (a *app) startScan(p *pane.Pane, other bool) {
	s, c := &a.search, a.copy
	back := s.back != other
	if len(s.text) > maxScanText {
		m, found, turned, err := a.findLong(p, back, c.x, c.y)
		if err != nil {
			a.status("search: " + err.Error())
			return
		}
		a.foundAt(p, m, found, turned, back)
		return
	}
	if s.nd == nil || s.nd.text != s.text {
		s.nd = newNeedle(s.text)
	}
	s.scan = newScan(p, s.nd, back, c.x, c.y)
}

// searching is the notice while a search goes on.
const searching = "searching "

// foundAt moves the copy cursor to the match at m, or tells that there is
// none.
func (a *app) foundAt(p *pane.Pane, m matchAt, found, turned, back bool) {
	if !found {
		a.status("not found: " + a.search.text)
		return
	}
	notice := ""
	if turned {
		notice = "search went on at the top"
		if back {
			notice = "search went on at the bottom"
		}
	}
	a.moveCopy(p, int(m.x)-a.copy.x, int(m.y)-a.copy.y)
	a.status(notice)
}

// searchWork returns a channel that is ready while a search goes on.
func (a *app) searchWork() <-chan struct{} {
	if a.search.scan == nil {
		return nil
	}
	return idleReady
}

// scanStep reads the next part of the search, and returns how many cells it
// read. It drops a search whose pane, terminal, text or copy cursor changed,
// or whose copy mode ended; output does not stop it. At its end, the next n
// or N that waits begins.
func (a *app) scanStep() int {
	sc := a.search.scan
	if sc == nil {
		return 0
	}
	// copyPane ends copy mode after a resize, or when its pane went away, and
	// with it the search.
	p := a.copyPane()
	if a.search.scan != sc {
		return 0
	}
	if a.stale(sc, p) {
		a.cancelScan()
		return 0
	}
	m, found, done, handled := sc.skip(&a.search.memo)
	read := 0
	if !handled {
		m, found, done, read = sc.step()
	}
	if !found && !done {
		return read
	}
	a.search.scan = nil
	if p.Gen() == sc.gen { // the contents are as when it began
		a.search.memo.add(p, sc, m, found)
	}
	a.foundAt(p, m, found, sc.turned, sc.back)
	for a.search.scan == nil && len(a.search.queue) > 0 && a.copy != nil {
		other := a.search.queue[0].other
		if a.search.queue[0].n--; a.search.queue[0].n == 0 {
			a.search.queue = a.search.queue[1:]
		}
		a.startScan(p, other)
		a.status(searching + a.search.text)
	}
	return read
}

// stale reports whether scan sc is not for the copy cursor in pane p.
func (a *app) stale(sc *scan, p *pane.Pane) bool {
	c := a.copy
	return p == nil || c == nil || p != sc.p || p.Term != sc.term || a.search.text != sc.text || c.x != sc.cx || c.y != sc.cy
}

// cancelScan ends the search that goes on, and the n and N that wait for it.
func (a *app) cancelScan() {
	if sc := a.search.scan; sc != nil && strings.HasPrefix(a.msg, searching) && a.msg[len(searching):] == sc.text {
		a.status("")
	}
	a.search.scan, a.search.queue = nil, nil
}

// closeSearch ends a search when copy mode ends. Its text stays.
func (a *app) closeSearch() {
	a.cancelScan()
	a.search.on, a.search.typing = false, false
}

// matchSGR marks the matches: the text in the color of the background, so it is
// readable in any theme.
const matchSGR = "\x1b[0;7;33m"

// markMatches marks the matches in the cells at r. It finds them in what the
// user sees, so a match over two rows has no mark. wraps reports whether the line
// in a row goes on in the next one.
//
// It runs for each frame in copy mode with a search, so it reads the rows into
// the same two buffers, which it keeps only while it runs. It makes the lower
// case copy of find only for a row that has its bytes: a long pasted search
// text costs nothing in a frame where no row can hold it.
func markMatches(f *screen.Frame, r layout.Rect, find string, wraps func(row int) bool) {
	if find == "" {
		return
	}
	var needle []byte                   // find in lower case, which has the same bytes
	row := make([]byte, 0, max(r.W, 0)) // the text of a row, lower case
	cells := make([]int, 0, cap(row))   // the column of each byte in row
	for y := r.Y; y < r.Y+r.H; y++ {
		row, cells = row[:0], cells[:0]
		end := 0     // the length of row up to its last character
		written := 0 // the same, with the spaces that a program wrote
		for x := r.X; x < r.X+r.W; x++ {
			c := f.At(x, y)
			if c == nil || c.Cont {
				continue
			}
			ch := c.Ch
			if ch == "" {
				ch = " "
			}
			row = appendLowerASCII(row, ch)
			for range len(ch) {
				cells = append(cells, x)
			}
			if ch != " " {
				end = len(row)
			}
			if c.Ch != "" {
				written = len(row)
			}
		}
		// The search ignores the spaces at the end of a line. Before a wrap
		// they count, but not the cell that a wide character left empty.
		// Only spaces that a program wrote can make a difference.
		if written != end && wraps(y-r.Y) {
			end = written
		}
		line := row[:end]
		if len(line) < len(find) {
			continue
		}
		if needle == nil {
			needle = appendLowerASCII(make([]byte, 0, len(find)), find)
		}
		for from := 0; ; {
			i := bytes.Index(line[from:], needle)
			if i < 0 {
				break
			}
			from += i
			for x := cells[from]; x <= cells[from+len(needle)-1]; x++ {
				f.At(x, y).SGR = matchSGR
			}
			from += len(needle)
		}
	}
}

// appendLowerASCII appends s to b with its ASCII letters in lower case, as the
// search of libghostty compares them. The bytes of other characters are never
// ASCII letters.
func appendLowerASCII(b []byte, s string) []byte {
	for i := range len(s) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b = append(b, c)
	}
	return b
}

// wraps reports whether the line in a row of the viewport goes on in the next.
func wraps(p *pane.Pane) func(row int) bool {
	return func(row int) bool {
		ref, err := p.Term.GridRef(libghostty.Point{Tag: libghostty.PointTagViewport, Y: uint32(row)})
		if err != nil {
			return false
		}
		r, err := ref.Row()
		if err != nil {
			return false
		}
		w, err := r.Wrap()
		return err == nil && w
	}
}
