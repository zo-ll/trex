package app

import (
	"bytes"
	"unicode/utf8"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// A search in copy mode reads the text of the pane itself, a part of the rows
// at a time, from the copy cursor in its direction, and stops at the first
// match. A part takes well under a millisecond, also in a compressed history,
// so the main loop goes on between the parts. It finds the matches that the
// search of libghostty finds: in the text of the plain formatter with the
// lines that wrap joined, the ASCII letters in any case, and overlapping.
//
// The search of libghostty finds all matches of all the history, and gives
// them all at once: with a million matches, its parts and its list stop the
// main loop for tens of milliseconds each.

// scanRows is about how many rows one part of a scan reads at most. A part
// ends at the end of a line, so one that wraps over more rows makes it longer.
// The first part reads firstRows, and each next one twice as many, so that n
// reads little where the next match is near.
const (
	scanRows  = 512
	firstRows = 32
)

// scan is a search that goes on in parts.
type scan struct {
	p      *pane.Pane
	term   *libghostty.Terminal
	text   string // what it finds, as the user typed it
	needle []byte // the same, in lower case
	back   bool
	cx, cy int // the copy cursor when it began: the match must be after it, or before
	next   int // forward: the first row of the next part; back: the row after it
	size   int // the rows of the next part
	turned bool
	gen    uint64 // the Gen of the pane when it began
	end    int    // the rows when it began: forward, it reads no further
}

// newScan begins a search from the copy cursor at cx, cy. Forward, the first
// part begins in the row of the cursor: a match that begins before it is not
// after the cursor. Back, it ends some rows below it, so that it holds a match
// that begins before the cursor and goes on after it.
func newScan(p *pane.Pane, text string, back bool, cx, cy int) *scan {
	s := &scan{p: p, term: p.Term, text: text, needle: appendLowerASCII(nil, text), back: back, cx: cx, cy: cy, size: firstRows, gen: p.Gen()}
	s.end = s.rows()
	s.size = max(s.size, 2*s.overlap())
	if back {
		s.next = min(cy+s.overlap()+1, s.rows())
	} else {
		s.next = cy
	}
	return s
}

// overlap is the rows by which the parts of a long line overlap, so that a
// match across the edge of a part is whole in one of them.
func (s *scan) overlap() int {
	cols, err := s.term.Cols()
	if err != nil || cols == 0 {
		return 1
	}
	return (len(s.needle)+int(cols)-1)/int(cols) + 1
}

// rows returns the number of rows of the screen and its scrollback.
func (s *scan) rows() int {
	sb, err := s.term.Scrollbar()
	if err != nil {
		return 0
	}
	return int(sb.Total)
}

// wraps reports whether row y goes on in the next one.
func (s *scan) wraps(y int) bool {
	ref, err := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, Y: uint32(y)})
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

// lineStart returns the first row of the line that row y is part of, but
// not one before limit.
func (s *scan) lineStart(y, limit int) int {
	for y > max(limit, 0) && s.wraps(y-1) {
		y--
	}
	return y
}

// lineEnd returns the last row of the line that row y is part of, but not one
// after limit.
func (s *scan) lineEnd(y, limit int) int {
	for last := min(s.rows()-1, limit); y < last && s.wraps(y); {
		y++
	}
	return y
}

// lines returns the plain text of rows from through to, with the lines that
// wrap joined, one line of the terminal per line.
func (s *scan) lines(from, to int) [][]byte {
	cols, err := s.term.Cols()
	if err != nil || to < from {
		return nil
	}
	a, err1 := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, Y: uint32(from)})
	z, err2 := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: cols - 1, Y: uint32(to)})
	if err1 != nil || err2 != nil {
		return nil
	}
	f, err := libghostty.NewFormatter(s.term, libghostty.WithFormatterSelection(&libghostty.Selection{Start: *a, End: *z}), libghostty.WithFormatterUnwrap(true))
	if err != nil {
		return nil
	}
	defer f.Close()
	text, err := f.Format()
	if err != nil {
		return nil
	}
	lines := bytes.Split(text, []byte("\n"))
	for _, l := range lines {
		for i, c := range l {
			if c >= 'A' && c <= 'Z' {
				l[i] = c + 'a' - 'A'
			}
		}
	}
	return lines
}

// cell returns where byte off of the line that starts in row y is: the cell
// whose text holds it. The plain formatter writes a cell's characters, a space
// for an empty cell, and nothing for the cells that a wide character fills.
func (s *scan) cell(y, off int) (matchAt, bool) {
	cols, err := s.term.Cols()
	if err != nil {
		return matchAt{}, false
	}
	n := 0
	for last := s.rows() - 1; y <= last; y++ {
		for x := range int(cols) {
			ref, err := s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: uint16(x), Y: uint32(y)})
			if err != nil {
				return matchAt{}, false
			}
			c, err := ref.Cell()
			if err != nil {
				return matchAt{}, false
			}
			if w, _ := c.Wide(); w == libghostty.CellWideSpacerTail || w == libghostty.CellWideSpacerHead {
				continue
			}
			size := 1
			if cps, _ := ref.Graphemes(); len(cps) > 0 {
				size = 0
				for _, cp := range cps {
					size += utf8.RuneLen(rune(cp))
				}
			}
			if off < n+size {
				return matchAt{int32(x), int32(y)}, true
			}
			n += size
		}
		if !s.wraps(y) {
			break
		}
	}
	return matchAt{}, false
}

// after reports whether m comes after the copy cursor where the scan began.
func (s *scan) after(m matchAt) bool {
	return int(m.y) > s.cy || int(m.y) == s.cy && int(m.x) > s.cx
}

// step reads one part, of read rows. It returns the match it found, or done
// if there is none; else the scan goes on with the next step. s.turned tells
// that it went on at the other end.
func (s *scan) step() (m matchAt, found, done bool, read int) {
	next := s.next
	if s.back {
		m, found, done = s.stepBack()
	} else {
		m, found, done = s.stepForward()
	}
	if d := s.next - next; d > 0 && !s.back || d < 0 && s.back {
		read = max(d, -d)
	}
	return m, found, done, read
}

func (s *scan) stepForward() (matchAt, bool, bool) {
	// Output that comes all the time does not keep it from the top: it reads
	// to the bottom as it was when it began.
	rows := min(s.rows(), s.end)
	if s.next >= rows || s.turned && s.next > s.cy {
		if s.turned {
			return matchAt{}, false, true
		}
		s.turned, s.next = true, 0 // on at the top
		return matchAt{}, false, false
	}
	// A part ends at the end of a line, if that comes within one more part;
	// else the next part begins some rows before its end.
	from := s.next
	to := s.lineEnd(min(from+s.size, rows)-1, from+2*s.size)
	s.next = to + 1
	if to < rows-1 && s.wraps(to) {
		s.next = to + 1 - s.overlap()
	}
	s.size = max(min(2*s.size, scanRows), 2*s.overlap())
	y := from
	for _, line := range s.lines(from, to) {
		start := y
		for off := 0; ; off++ {
			i := bytes.Index(line[off:], s.needle)
			if i < 0 {
				break
			}
			off += i
			m, ok := s.cell(start, off)
			if !ok {
				break
			}
			switch {
			case !s.turned && s.after(m):
				return m, true, false
			case s.turned && !s.after(m):
				return m, true, false
			case s.turned:
				return matchAt{}, false, true // past the cursor again
			}
		}
		if y = s.lineEnd(start, to) + 1; y > to {
			break
		}
	}
	return matchAt{}, false, false
}

func (s *scan) stepBack() (matchAt, bool, bool) {
	rows := s.rows()
	if s.next <= 0 || s.turned && s.next <= s.cy {
		if s.turned {
			return matchAt{}, false, true
		}
		s.turned, s.next = true, rows // on at the bottom
		return matchAt{}, false, false
	}
	// A part begins at the start of a line, if that comes within one more
	// part; else the next part ends some rows after its start.
	to := min(s.next, rows) - 1
	from := s.lineStart(max(to-s.size+1, 0), to-2*s.size)
	s.next = from
	if from > 0 && s.wraps(from-1) {
		s.next = from + s.overlap()
	}
	s.size = max(min(2*s.size, scanRows), 2*s.overlap())
	// The lines of the part, with their first rows, from the last.
	var starts []int
	for y := from; y <= to; y = s.lineEnd(y, to) + 1 {
		starts = append(starts, y)
	}
	lines := s.lines(from, to)
	for i := min(len(lines), len(starts)) - 1; i >= 0; i-- {
		line, start := lines[i], starts[i]
		var offs []int
		for off := 0; ; off++ {
			j := bytes.Index(line[off:], s.needle)
			if j < 0 {
				break
			}
			off += j
			offs = append(offs, off)
		}
		for k := len(offs) - 1; k >= 0; k-- {
			m, ok := s.cell(start, offs[k])
			if !ok {
				continue
			}
			before := !s.after(m) && !(int(m.y) == s.cy && int(m.x) == s.cx)
			switch {
			case !s.turned && before:
				return m, true, false
			case s.turned && !before:
				return m, true, false
			case s.turned:
				return matchAt{}, false, true // past the cursor again
			}
		}
	}
	return matchAt{}, false, false
}
