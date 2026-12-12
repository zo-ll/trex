package app

import (
	"bytes"
	"slices"
	"sort"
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

	// s searches term for needle. It stays open in copy mode, so a repeated
	// search reads only what is new.
	s      *libghostty.Search
	term   *libghostty.Terminal
	needle string
	// found holds where the matches start, from the newest to the oldest, as
	// of the pane's Gen gen. n and N read it again only after a change.
	found []matchAt
	gen   uint64
	fresh bool // found is for term, needle and gen
}

// matchAt is where a match starts on the screen, scrollback included. The
// points stay true while the contents stay the same, unlike the grid
// references of libghostty, which any terminal call can make invalid.
type matchAt struct {
	x, y int32 // small: there can be a million matches
}

// startSearch lets the user type the text to find.
func (a *app) startSearch(back bool) {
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
// direction. After the last match it goes on at the other end.
func (a *app) find(p *pane.Pane, other bool) {
	s, c := &a.search, a.copy
	if s.text == "" {
		a.status("no search yet")
		return
	}
	matches, err := a.matches(p)
	if err != nil {
		a.status("search: " + err.Error())
		return
	}
	if len(matches) == 0 {
		a.status("not found: " + s.text)
		return
	}
	// The matches run from the newest, at the bottom, to the oldest.
	at := func(i int) (x, y int) { return int(matches[i].x), int(matches[i].y) }
	// compare is negative for a match above the cursor, and 0 at the cursor.
	compare := func(i int) int {
		x, y := at(i)
		if y != c.y {
			return y - c.y
		}
		return x - c.x
	}
	i, notice := 0, ""
	if s.back != other { // up
		if i = sort.Search(len(matches), func(i int) bool { return compare(i) < 0 }); i == len(matches) {
			i, notice = 0, "search went on at the bottom"
		}
	} else if i = sort.Search(len(matches), func(i int) bool { return compare(i) <= 0 }) - 1; i < 0 {
		i, notice = len(matches)-1, "search went on at the top"
	}
	x, y := at(i)
	a.moveCopy(p, x-c.x, y-c.y)
	a.status(notice)
}

// matches returns where all matches in the pane start, from the newest to
// the oldest. While the contents of the pane stay the same, it returns what it
// found before: the list of libghostty is a copy of all matches.
func (a *app) matches(p *pane.Pane) ([]matchAt, error) {
	s := &a.search
	if s.s == nil || s.term != p.Term {
		a.closeSearch()
		n, err := libghostty.NewSearch(p.Term)
		if err != nil {
			return nil, err
		}
		s.s, s.term, s.needle = n, p.Term, ""
	}
	if s.needle != s.text {
		if err := s.s.SetNeedle([]byte(s.text)); err != nil {
			return nil, err
		}
		s.needle, s.fresh = s.text, false
	}
	if s.fresh && s.gen == p.Gen() {
		return s.found, nil
	}
	s.fresh = false
	if err := s.s.Run(); err != nil {
		return nil, err
	}
	matches, err := s.s.Matches()
	if err != nil {
		return nil, err
	}
	s.found = slices.Grow(s.found[:0], len(matches))
	for i := range matches {
		var m matchAt
		if pt, err := p.Term.PointFromGridRef(&matches[i].Start, libghostty.PointTagScreen); err == nil {
			m = matchAt{int32(pt.X), int32(pt.Y)}
		}
		s.found = append(s.found, m)
	}
	s.gen, s.fresh = p.Gen(), true
	return s.found, nil
}

// closeSearch ends a search when copy mode ends. Its text stays.
func (a *app) closeSearch() {
	if a.search.s != nil {
		a.search.s.Close()
	}
	a.search.s, a.search.term, a.search.typing = nil, nil, false
	a.search.found, a.search.fresh = nil, false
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
