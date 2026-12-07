package app

import (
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
	at := func(i int) (x, y int) {
		pt, err := p.Term.PointFromGridRef(&matches[i].Start, libghostty.PointTagScreen)
		if err != nil {
			return 0, 0
		}
		return int(pt.X), int(pt.Y)
	}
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

// matches returns all matches in the pane, from the newest to the oldest.
func (a *app) matches(p *pane.Pane) ([]libghostty.Selection, error) {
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
		s.needle = s.text
	}
	if err := s.s.Run(); err != nil {
		return nil, err
	}
	return s.s.Matches()
}

// closeSearch ends a search when copy mode ends. Its text stays.
func (a *app) closeSearch() {
	if a.search.s != nil {
		a.search.s.Close()
	}
	a.search.s, a.search.term, a.search.typing = nil, nil, false
}

// matchSGR marks the matches: the text in the color of the background, so it is
// readable in any theme.
const matchSGR = "\x1b[0;7;33m"

// markMatches marks the matches in the cells at r. It finds them in what the
// user sees, so a match over two rows has no mark. wraps reports whether the line
// in a row goes on in the next one.
func markMatches(f *screen.Frame, r layout.Rect, find string, wraps func(row int) bool) {
	find = lowerASCII(find)
	if find == "" {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		var row strings.Builder
		var cells []int // the column of each byte in row
		end := 0        // the length of row up to its last character
		written := 0    // the same, with the spaces that a program wrote
		for x := r.X; x < r.X+r.W; x++ {
			c := f.At(x, y)
			if c == nil || c.Cont {
				continue
			}
			ch := c.Ch
			if ch == "" {
				ch = " "
			}
			row.WriteString(lowerASCII(ch))
			for range len(ch) {
				cells = append(cells, x)
			}
			if ch != " " {
				end = row.Len()
			}
			if c.Ch != "" {
				written = row.Len()
			}
		}
		// The search ignores the spaces at the end of a line. Before a wrap
		// they count, but not the cell that a wide character left empty.
		if wraps(y - r.Y) {
			end = written
		}
		line := row.String()[:end]
		for from := 0; ; {
			i := strings.Index(line[from:], find)
			if i < 0 {
				break
			}
			from += i
			for x := cells[from]; x <= cells[from+len(find)-1]; x++ {
				f.At(x, y).SGR = matchSGR
			}
			from += len(find)
		}
	}
}

// lowerASCII makes only ASCII letters lower case, as the search of libghostty.
func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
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
