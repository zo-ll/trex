package app

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// A search in copy mode reads the text of the pane itself, a part of the rows
// at a time, from the copy cursor in its direction, and stops at the first
// match. The main loop goes on between the parts (see scanStep).
//
// The text is that of the plain formatter with the lines that wrap joined,
// which the search of libghostty reads too, with the ASCII letters in lower
// case. The parts follow one another as a stream, in which a rolling hash
// (Rabin-Karp) finds the text: a match can go over the edge of two parts,
// and the work for each byte does not depend on how long the text is. Only
// the match that the search takes is found in the grid again, with a few
// short formats of its part and of its row: that work does not depend on how
// many matches there are.
//
// The search of libghostty finds all matches of all the history, and gives
// them all at once: with a million matches, its parts and its list stop the
// main loop for tens of milliseconds each.
//
// The search moves to the cell where the match starts. For a match that
// starts in a run of blank cells, libghostty gives another cell of the run:
// its point map has the spaces of a run in the reverse order. The search here
// does not copy that.

const (
	partCells  = 32 << 10 // the most cells that one part reads
	firstCells = 2 << 10  // the cells of the first part: each next one reads twice as many
	cutRows    = 16       // how far a part looks for a row where it can end
)

// scan is a search that goes on in parts.
type scan struct {
	p      *pane.Pane
	term   *libghostty.Terminal
	text   string // what it finds, as the user typed it
	nd     *needle
	back   bool
	cx, cy int // the copy cursor when it began: the match must be after it, or before
	cols   int
	gen    uint64 // the Gen of the pane when it began
	end    int    // the rows when it began: forward, the first pass reads no further
	turned bool   // it went on at the other end

	next  int  // forward: the first row of the next part; back: the row after it
	cells int  // the cells of the next part
	sep   bool // the last part ended at the end of a line: a newline comes first
	// Forward: the blank cells at the end of the parts so far, from carryAt
	// on, which come before the next text of their line. Back: the blank
	// cells of parts with no text below the part that comes, and whether
	// the text below goes on the line of that part.
	carry   int
	carryAt int64
	takes   bool
	// The cursor is in blank cells that the stream does not have yet.
	// Forward: bound is at the end of the last part with text. Back: bound
	// waits for a part with text above.
	boundAtEnd bool
	deferred   bool

	// The stream has bytes from lastGen of the pane from offset genSince
	// on. A match with older bytes is checked in the text as it is now.
	lastGen  uint64
	genSince int

	begun bool // the stream has its first part
	roll  *roller
	parts []part // forward: the parts that can hold the start of the next match

	// bound is where the copy cursor is in the stream, once a part with its
	// row came. Forward, the offset of the first byte after the cursor; back,
	// the offset of the first byte at or after it (the stream goes back).
	bound int
	known bool

	// The work of the step that runs, and the most of one step so far: the
	// cells that it formats, and the cells and rows that it reads one by one.
	formatted, reads, fed          int
	maxFormatted, maxReads, maxFed int
}

// part is a part of the stream: rows from through to, n bytes from stream
// offset g0. Of these, own are its text, and ins are at insAt for the blank
// cells, blanks of them from cell run on, at the end of the text before:
// the formatter writes them as spaces before the next text of the line. A
// match has len(needle) bytes, so for many blank cells only the spaces at
// their two ends go in, with a newline between, which no match has.
type part struct {
	from, to, g0, n int
	own, ins, insAt int
	blanks          int
	run             int64
}

// needle is the text to find, once for each text: in lower case, and the
// hashes and buffers of both directions. It is at most maxScanText bytes.
type needle struct {
	text     string
	fwd, rev roller
	spaces   bool   // it has only spaces
	buf      []byte // the text of a part
	join     []byte // the same, with spaces for blank cells
	ahead    []byte // the text after the first part back
	check    []byte // the text of a match, to check it
}

// maxScanText is the longest text that a scan finds. Its work for each step
// grows with the length of the text: a longer one goes to the search of
// libghostty (see findLong).
const maxScanText = 4 << 10

func newNeedle(text string) *needle {
	nd := &needle{text: text, spaces: strings.Trim(text, " ") == ""}
	nd.fwd.init(len(text))
	nd.rev.init(len(text))
	for i := range len(text) {
		nd.fwd.add(lowerASCII(text[i]))
		nd.rev.add(lowerASCII(text[len(text)-1-i]))
	}
	return nd
}

func lowerASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}

// newScan begins a search from the copy cursor at cx, cy.
func newScan(p *pane.Pane, nd *needle, back bool, cx, cy int) *scan {
	cols, _ := p.Term.Cols()
	s := &scan{p: p, term: p.Term, text: nd.text, nd: nd, back: back, cx: cx, cy: cy, cols: max(int(cols), 2), gen: p.Gen()}
	s.end = s.rows()
	s.start()
	return s
}

// start begins a pass: forward from the row of the cursor, then from the
// top; back from below the cursor, as far as a match before it can go on,
// then from the bottom.
func (s *scan) start() {
	s.roll = &s.nd.fwd
	if s.back {
		s.roll = &s.nd.rev
	}
	s.roll.reset()
	s.parts, s.sep, s.known, s.cells = s.parts[:0], false, false, firstCells
	s.carry, s.takes, s.boundAtEnd, s.deferred = 0, false, false, false
	s.lastGen, s.genSince, s.begun = s.p.Gen(), 0, false
	switch {
	case !s.back && !s.turned:
		s.next = s.cy
	case !s.back:
		s.next = 0
	case !s.turned:
		// A match of n bytes covers no more than n cells, and in each row
		// the cell that a wide character can leave empty at its end.
		n := len(s.roll.needle)
		s.next = min(s.rows(), s.cy+(n+s.cols-3)/(s.cols-1)+2)
	default:
		s.next = s.rows()
	}
}

// rows returns the number of rows of the screen and its scrollback.
func (s *scan) rows() int {
	sb, err := s.term.Scrollbar()
	if err != nil {
		return 0
	}
	return int(sb.Total)
}

func (s *scan) ref(x, y int) (*libghostty.GridRef, error) {
	s.reads++
	return s.term.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, X: uint16(x), Y: uint32(y)})
}

// wraps reports whether row y goes on in the next one.
func (s *scan) wraps(y int) bool {
	ref, err := s.ref(0, y)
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

// cell tells of the cell at x, y what the plain formatter writes for it:
// size bytes; for a blank one (no text, or a space) a space, but only when
// more text of its line comes after it.
func (s *scan) cell(x, y int) (wide libghostty.CellWide, blank bool, size int) {
	ref, err := s.ref(x, y)
	if err != nil {
		return libghostty.CellWideNarrow, true, 1
	}
	c, err := ref.Cell()
	if err != nil {
		return libghostty.CellWideNarrow, true, 1
	}
	wide, _ = c.Wide()
	if wide == libghostty.CellWideSpacerTail || wide == libghostty.CellWideSpacerHead {
		return wide, false, 0
	}
	if text, _ := c.HasText(); !text {
		return wide, true, 1
	}
	if tag, _ := c.ContentTag(); tag == libghostty.CellContentCodepointGrapheme {
		cps, _ := ref.Graphemes()
		for _, cp := range cps {
			size += utf8.RuneLen(rune(cp))
		}
		return wide, len(cps) > 0 && cps[0] == ' ', size
	}
	cp, _ := c.Codepoint()
	return wide, cp == ' ', utf8.RuneLen(rune(cp))
}

// formatter formats the cells from 0, y0 through x1, y1.
func (s *scan) formatter(y0, x1, y1 int) (*libghostty.Formatter, error) {
	return s.formatterAt(0, y0, x1, y1)
}

// formatterAt formats the cells from x0, y0 through x1, y1.
func (s *scan) formatterAt(x0, y0, x1, y1 int) (*libghostty.Formatter, error) {
	s.formatted += (y1-y0)*s.cols + x1 + 1 - x0
	s.reads -= 2 // the ends of the selection
	a, err := s.ref(x0, y0)
	if err != nil {
		return nil, err
	}
	z, err := s.ref(x1, y1)
	if err != nil {
		return nil, err
	}
	return libghostty.NewFormatter(s.term, libghostty.WithFormatterSelection(&libghostty.Selection{Start: *a, End: *z}), libghostty.WithFormatterUnwrap(true))
}

// length returns the length of the text from 0, y0 through x1, y1.
func (s *scan) length(y0, x1, y1 int) int {
	f, err := s.formatter(y0, x1, y1)
	if err != nil {
		return 0
	}
	defer f.Close()
	n, _ := f.FormatBuf(nil) // the size, with no buffer
	return n
}

// format returns the text of rows from through to, in lower case.
func (s *scan) format(from, to int) []byte {
	return s.formatIn(&s.nd.buf, from, to)
}

// formatIn is format in the buffer at buf.
func (s *scan) formatIn(buf *[]byte, from, to int) []byte {
	f, err := s.formatter(from, s.cols-1, to)
	if err != nil {
		return nil
	}
	defer f.Close()
	n, err := f.FormatBuf((*buf)[:cap(*buf)])
	if n > cap(*buf) {
		*buf = make([]byte, n+n/4)
		n, err = f.FormatBuf((*buf)[:cap(*buf)])
	}
	if err != nil {
		return nil
	}
	t := (*buf)[:n]
	for i, c := range t {
		if c >= 'A' && c <= 'Z' {
			t[i] = c + 'a' - 'A'
		}
	}
	return t
}

// cut reports whether a part can end at row y, so that the stream of the
// parts is the text of all of them. At the end of a line a newline goes
// between. In a line that goes on, the formatter writes the blank cells at
// the end of a row only before the text of the next one, so the row must
// end in text.
func (s *scan) cut(y int) bool {
	if !s.wraps(y) {
		return true
	}
	x := s.cols - 1
	w, blank, _ := s.cell(x, y)
	if w == libghostty.CellWideSpacerHead {
		w, blank, _ = s.cell(x-1, y)
	}
	return w == libghostty.CellWideSpacerTail || !blank && w != libghostty.CellWideSpacerHead
}

// cutNear returns a row near y, from lo through hi, where a part can end.
// With none near, it returns y: the blank cells at its end are then not in
// the stream, so a match over them is not found.
func (s *scan) cutNear(y, lo, hi int) int {
	for d := 0; d <= cutRows; d++ {
		if y+d <= hi && s.cut(y+d) {
			return y + d
		}
		if d > 0 && y-d >= lo && s.cut(y-d) {
			return y - d
		}
	}
	return y
}

// firstByte returns where in the text t of part pt the cells from qx, qy on
// begin. A blank cell before them counts only if text comes after it.
func (s *scan) firstByte(pt part, t []byte, qx, qy int) int {
	if qx >= s.cols {
		if qy >= pt.to {
			return pt.n
		}
		qx, qy = 0, qy+1
	}
	end := s.length(pt.from, s.cols-1, qy) // through the row
	own := s.length(qy, s.cols-1, qy)      // the row by itself
	before := 0                            // the row up to qx
	if qx > 0 {
		before = s.length(qy, qx-1, qy)
	}
	blanks := 0 // the blank cells right before qx
	for x := qx - 1; x >= 0; x-- {
		w, blank, _ := s.cell(x, qy)
		if w == libghostty.CellWideSpacerHead {
			continue
		}
		if !blank {
			break
		}
		blanks++
	}
	if own > before { // text after qx in the row
		return end - own + before + blanks
	}
	if end < len(t) && t[end] == ' ' {
		// Text of the line comes after it: all blank cells from the last
		// text before qx come before that text.
		last := s.lin(0, pt.from) - 1
		if end > 0 {
			m := s.at(pt, end-1)
			last = s.lin(int(m.x), int(m.y))
			if w, _, _ := s.cell(int(m.x), int(m.y)); w == libghostty.CellWideWide {
				last++ // and its second cell
			}
		}
		return end + int(s.lin(qx, qy)-last-1)
	}
	return end
}

// at returns the cell where byte off of the text of part pt is.
func (s *scan) at(pt part, off int) matchAt {
	// The row: the first one whose text ends after off. Each format of the
	// rows before it costs as much as they are long, so the search guesses
	// from how long the text of the rows is, and halves the rows every other
	// time, for a part where the rows are not alike.
	lo, hi := pt.from, pt.to
	short, long := 0, pt.own // the text through row lo-1, and through row hi
	for i := 0; lo < hi; i++ {
		mid := (lo + hi) / 2
		if i%2 == 0 && long > short {
			mid = lo + (off-short)*(hi-lo+1)/(long-short)
			mid = min(max(mid, lo), hi-1)
		}
		if n := s.length(pt.from, s.cols-1, mid); n > off {
			hi, long = mid, n
		} else {
			lo, short = mid+1, n
		}
	}
	y := lo
	end := long
	own := s.length(y, s.cols-1, y)
	if rel := off - (end - own); rel >= 0 {
		// The cell: the first one whose text ends after rel.
		lo, hi := 0, s.cols-1
		for lo < hi {
			if mid := (lo + hi) / 2; s.length(y, mid, y) > rel {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		x := lo
		upTo := s.length(y, x, y)
		_, _, size := s.cell(x, y)
		if rel >= upTo-size {
			return matchAt{int32(x), int32(y)}
		}
		// A blank cell: the blanks come right before x.
		before := 0
		if x > 0 {
			before = s.length(y, x-1, y)
		}
		blanks := upTo - size - before
		return matchAt{int32(x - blanks + rel - before), int32(y)}
	}
	// A blank cell at the end of a row before, which the formatter writes
	// before the text of row y.
	d := (end - own) - off
	for x := s.cols - 1; x >= 0 && y > pt.from; x-- {
		w, blank, _ := s.cell(x, y-1)
		if w == libghostty.CellWideSpacerHead {
			continue
		}
		if !blank {
			break
		}
		if d--; d == 0 {
			return matchAt{int32(x), int32(y - 1)}
		}
	}
	// Rows of blank cells before that: they have no empty cell at their end.
	d--
	return matchAt{int32(s.cols - 1 - d%s.cols), int32(max(y-2-d/s.cols, 0))}
}

// cellOf returns the cell of byte o of part pt in the stream.
func (s *scan) cellOf(pt part, o int) matchAt {
	if pt.ins > 0 && o >= pt.insAt {
		if j := o - pt.insAt; j < pt.ins {
			if size := len(s.roll.needle); pt.ins != pt.blanks && j > size {
				j += pt.blanks - pt.ins // a space at the end
			}
			return s.pos(pt.run + int64(j))
		}
		o -= pt.ins
	}
	return s.at(pt, o)
}

// spaces returns the bytes that go in for n blank cells, and where the
// first k of them end.
func (s *scan) spaces(n, k int) (size, end int) {
	if size := len(s.roll.needle); n > 2*size+1 {
		switch {
		case k <= size:
			return 2*size + 1, k
		case k >= n-size:
			return 2*size + 1, k - (n - 2*size - 1)
		default:
			return 2*size + 1, size + 1 // in the middle, which has no match
		}
	}
	return n, k
}

func (s *scan) pos(c int64) matchAt {
	return matchAt{int32(c % int64(s.cols)), int32(c / int64(s.cols))}
}

// lin is the cell at x, y as one number.
func (s *scan) lin(x, y int) int64 { return int64(y)*int64(s.cols) + int64(x) }

// pending returns the blank cells at the end of part pt, after its last
// cell with text, and the first of them. The formatter writes them only
// before more text of the line. Rows with no text count as blank cells.
func (s *scan) pending(pt part) (int, int64) {
	if pt.own == 0 {
		return (pt.to - pt.from + 1) * s.cols, s.lin(0, pt.from)
	}
	m := s.at(pt, pt.own-1) // the last cell with text
	n, run := 0, s.lin(0, int(m.y)+1)
	for x := int(m.x) + 1; x < s.cols; x++ {
		if w, _, _ := s.cell(x, int(m.y)); w == libghostty.CellWideSpacerTail || w == libghostty.CellWideSpacerHead {
			continue
		}
		if n == 0 {
			run = s.lin(x, int(m.y))
		}
		n++
	}
	return n + (pt.to-int(m.y))*s.cols, run
}

// follows reports whether text of the line of row y comes in the rows after
// it, as far as one part: the blank cells at the end of row y then come
// before it. Further text is not looked for.
func (s *scan) follows(y, rows int) bool {
	end := min(y+max(partCells/s.cols, 1), rows-1)
	if end <= y || !s.wraps(y) || s.cut(y) {
		return false
	}
	t := s.formatIn(&s.nd.ahead, y+1, end)
	return len(t) > 0 && t[0] != '\n'
}

// continues reports whether row y goes on the line of the row before.
func (s *scan) continues(y int) bool {
	ref, err := s.ref(0, y)
	if err != nil {
		return false
	}
	r, err := ref.Row()
	if err != nil {
		return false
	}
	c, err := r.WrapContinuation()
	return err == nil && c
}

// activeTop returns the first row of the screen, which output can change.
// The rows above it, the scrollback, stay as they are.
func (s *scan) activeTop(rows int) int {
	n, err := s.term.Rows()
	if err != nil {
		return 0
	}
	return max(rows-int(n), 0)
}

// skip goes past what memo k knows: at once to a match it knows, or to the
// next pass, or past cells where no match starts. It reports a result as
// step does, with handled true, or that the scan goes on.
func (s *scan) skip(k *memo) (m matchAt, found, done, handled bool) {
	if k.at(s.p, s.text) == nil || k.gen != s.gen || k.cols != s.cols {
		return m, false, false, false
	}
	cols := int64(s.cols)
	c := int64(s.cy)*cols + int64(s.cx)
	last := k.size - 1
	// The rows that a match can go over.
	span := int64((len(s.roll.needle)+s.cols-3)/(s.cols-1) + 2)
	if !s.back {
		lo, hi := c+1, last
		if s.turned {
			lo, hi = 0, c
		}
		f := max(lo, (int64(s.next)-span)*cols) // no match before it is still to come
		if f > hi {
			return m, false, false, false
		}
		r := k.reachUp(f) // no match from f through r
		switch {
		case r+1 <= hi && k.hit(r+1):
			return matchAt{int32((r + 1) % cols), int32((r + 1) / cols)}, true, false, true
		case r >= hi && !s.turned:
			s.turned = true
			s.start()
			return m, false, false, false
		case r >= hi:
			return m, false, true, true
		case r-f >= firstCells && int((r+1)/cols) > s.next:
			// Only on: with a long text, the rows it needs before a cell
			// can be where the scan already is.
			next := int((r + 1) / cols)
			s.start()
			s.next = next
			if !s.turned && s.next > s.cy {
				s.bound, s.known = -1, true // all of it is after the cursor
			}
		}
		return m, false, false, false
	}
	lo, hi := int64(0), c-1
	if s.turned {
		lo, hi = c, last
	}
	f := min(hi, int64(s.next)*cols-1) // no match after it is still to come
	if f < lo {
		return m, false, false, false
	}
	r := k.reachDown(f) // no match from r through f
	switch {
	case r-1 >= lo && k.hit(r-1):
		return matchAt{int32((r - 1) % cols), int32((r - 1) / cols)}, true, false, true
	case r <= lo && !s.turned:
		s.turned = true
		s.start()
		return m, false, false, false
	case r <= lo:
		return m, false, true, true
	case f-r >= firstCells && int(min(int64(s.rows()), (r-1)/cols+span+1)) < s.next:
		next := int(min(int64(s.rows()), (r-1)/cols+span+1))
		s.start()
		s.next = next
		if !s.turned && s.next <= s.cy {
			s.bound, s.known = -1, true // all of it is before the cursor
		}
	}
	return m, false, false, false
}

// step reads one part, of read cells. It returns the match it found, or done
// if there is none; else the scan goes on with the next step. s.turned tells
// that it went on at the other end.
func (s *scan) step() (m matchAt, found, done bool, read int) {
	s.formatted, s.reads, s.fed = 0, 0, 0
	defer func() {
		s.maxFormatted, s.maxReads = max(s.maxFormatted, s.formatted), max(s.maxReads, s.reads)
		s.maxFed = max(s.maxFed, s.fed)
	}()
	if s.back {
		return s.stepBack()
	}
	return s.stepForward()
}

func (s *scan) stepForward() (matchAt, bool, bool, int) {
	rows := s.rows()
	last := rows - 1
	if !s.turned {
		// Output that comes all the time does not keep it from the top: it
		// reads to the bottom as it was when it began.
		last = min(last, s.end-1)
	}
	if s.next > last {
		if s.turned {
			return matchAt{}, false, true, 0
		}
		s.turned = true // on at the top
		s.start()
		return matchAt{}, false, false, 0
	}
	from := s.next
	to := min(from+max(s.cells/s.cols, 1)-1, last)
	if to < last {
		to = s.cutNear(to, from, last)
	}
	if to >= s.activeTop(rows) {
		// The rows that output can change most come in one part, with the
		// rows after them, so a match in them needs no check (see feedPart).
		to = last
	}
	s.cells = min(2*s.cells, partCells)
	t := s.format(from, to)
	pt := part{from: from, to: to, own: len(t)}
	if s.sep {
		s.roll.feed([]byte{'\n'}, nil)
		s.carry = 0
	}
	feed := t
	if s.carry > 0 && len(t) > 0 && t[0] != '\n' {
		// The blank cells at the end of the parts before come before the
		// text of their line. A newline first is the end of the line: the
		// formatter does not write them then. (It is also what the formatter
		// writes for a row with no text in the line, which is rare: then the
		// blank cells are not in the stream.)
		pt.blanks, pt.insAt, pt.run = s.carry, 0, s.carryAt
		pt.ins, _ = s.spaces(s.carry, 0)
		feed = s.withSpaces(t, 0, s.carry)
	}
	pt.g0, pt.n = s.roll.n, len(feed)
	if s.boundAtEnd && pt.ins > 0 {
		// The cursor is in the blank cells: those up to it are before it.
		c := s.lin(s.cx, s.cy)
		_, j := s.spaces(pt.blanks, int(min(max(c+1-pt.run, 0), int64(pt.blanks))))
		s.bound = pt.g0 + pt.insAt + j
	}
	if len(t) > 0 {
		s.boundAtEnd = false
	}
	if !s.known && from <= s.cy && s.cy <= to {
		b := s.firstByte(pt, t, s.cx+1, s.cy)
		if pt.ins > 0 && b >= pt.insAt {
			b += pt.ins
		}
		s.bound, s.known = pt.g0+b, true
		s.boundAtEnd = b == pt.n
	}
	// Forget the parts where no match that is still to come can start.
	keep := s.roll.n - len(s.roll.needle) + 1
	for len(s.parts) > 0 && s.parts[0].g0+s.parts[0].n <= keep {
		s.parts = s.parts[1:]
	}
	s.parts = append(s.parts, pt)
	full := len(feed)
	if s.turned && s.known {
		// All matches that start before the cursor end before this.
		stop := s.bound + len(s.roll.needle) - 1
		feed = feed[:max(min(len(feed), stop-pt.g0), 0)]
	}
	s.fed += len(feed)
	s.markGen(pt, pt.insAt+pt.ins)
	read := (to - from + 1) * s.cols
	m, ok, again := s.feedPart(pt, feed, func(first, _ int) bool {
		if !s.turned {
			return first >= s.bound
		}
		return !s.known || first < s.bound
	})
	switch {
	case ok:
		return m, true, false, read
	case again:
		s.restream(from, to)
		return matchAt{}, false, false, read
	}
	s.next, s.sep = to+1, !s.wraps(to)
	switch {
	case s.sep:
		s.carry = 0
	case len(t) == 0: // the blank cells go on
		if s.carry == 0 {
			s.carryAt = s.lin(0, from)
		}
		s.carry += read
	case s.cut(to):
		s.carry = 0
	default:
		s.carry, s.carryAt = s.pending(pt)
	}
	return matchAt{}, false, s.turned && s.known && len(feed) < full, read
}

func (s *scan) stepBack() (matchAt, bool, bool, int) {
	if s.next <= 0 {
		if s.turned {
			return matchAt{}, false, true, 0
		}
		s.turned = true // on at the bottom
		s.start()
		return matchAt{}, false, false, 0
	}
	rows := s.rows()
	to := min(s.next, rows) - 1
	from := max(to-max(s.cells/s.cols, 1)+1, 0)
	if from > 0 && to > 0 {
		from = s.cutNear(from-1, 0, to-1) + 1
	}
	if top := s.activeTop(rows); to >= top {
		// The rows that output can change come in one part (see
		// stepForward).
		from = min(from, top)
	}
	s.cells = min(2*s.cells, partCells)
	t := s.format(from, to)
	pt := part{from: from, to: to, own: len(t)}
	cursor := -1
	if !s.known && from <= s.cy && s.cy <= to {
		cursor = s.firstByte(pt, t, s.cx, s.cy)
	}
	read := (to - from + 1) * s.cols
	feed := t
	if !s.begun {
		// The first part: the blank cells at its end come before the text
		// below it, if that goes on its line.
		s.takes, s.carry, s.begun = s.follows(to, rows), 0, true
	}
	switch {
	case s.sep:
		s.carry = 0
	case len(t) == 0: // blank cells, for the text above
		s.carry += read
	case s.takes:
		// The blank cells at the end of this part, and those of the parts
		// with no text below it, come before the text below.
		n, run := 0, s.lin(0, to+1)
		if !s.cut(to) {
			n, run = s.pending(pt)
		}
		if n += s.carry; n > 0 {
			pt.blanks, pt.insAt, pt.run = n, len(t), run
			pt.ins, _ = s.spaces(n, 0)
			feed = s.withSpaces(t, len(t), n)
		}
		s.carry = 0
	default:
		s.carry = 0
	}
	if len(t) > 0 {
		s.takes = t[0] != '\n' && from > 0 && s.continues(from)
	}
	if cursor >= 0 && len(t) == 0 && s.takes {
		// The cursor is in blank cells that come in the stream with the
		// text above, if any.
		cursor, s.deferred = -1, true
	}
	if s.deferred && len(t) > 0 {
		cursor, s.deferred = pt.own, false // the text above is before it
	}
	if cursor == pt.own && pt.ins > 0 {
		// The cursor is in the blank cells: those before it are before it.
		_, j := s.spaces(pt.blanks, int(min(max(s.lin(s.cx, s.cy)-pt.run, 0), int64(pt.blanks))))
		cursor += j
	}
	slices.Reverse(feed)
	if s.sep {
		s.roll.feed([]byte{'\n'}, nil)
	}
	pt.g0, pt.n = s.roll.n, len(feed)
	if cursor >= 0 {
		s.bound, s.known = pt.g0+pt.n-1-cursor, true
	}
	s.fed += len(feed)
	s.markGen(pt, pt.ins)
	// Back, the last byte of a window is where its match starts.
	m, ok, again := s.feedPart(pt, feed, func(_, last int) bool {
		if !s.turned {
			return s.known && last > s.bound
		}
		return !s.known || last <= s.bound
	})
	switch {
	case ok:
		return m, true, false, read
	case again:
		s.restream(from, to)
		return matchAt{}, false, false, read
	}
	s.next, s.sep = from, from > 0 && !s.wraps(from-1)
	return matchAt{}, false, s.turned && s.known, read
}

// markGen notes the Gen of the pane for part pt, whose first carried bytes
// come from the parts before it.
func (s *scan) markGen(pt part, carried int) {
	if g := s.p.Gen(); g != s.lastGen {
		s.lastGen, s.genSince = g, pt.g0+carried
	}
}

// feedPart feeds b, the bytes of part pt, and returns the cell of the first
// match that take takes. A match with bytes from before an output (see
// genSince) is checked in the text as it is now. If it is not there, the
// stream has old bytes: feedPart returns again, and the scan begins a new
// stream at this part, which has only bytes from now.
func (s *scan) feedPart(pt part, b []byte, take func(first, last int) bool) (m matchAt, ok, again bool) {
	try := func(b []byte) (matchAt, bool, bool) {
		first, last, ok := s.roll.feed(b, take)
		if !ok {
			return matchAt{}, false, false
		}
		var m matchAt
		if s.back {
			m = s.cellOf(pt, pt.n-1-(last-pt.g0))
		} else {
			for _, q := range s.parts {
				if first >= q.g0 && first < q.g0+q.n {
					m = s.cellOf(q, first-q.g0)
				}
			}
		}
		if first >= s.genSince || s.check(m) {
			return m, true, false
		}
		return matchAt{}, false, true
	}
	// For a text of spaces, the cells in the middle of many blank cells,
	// which are not in the stream (see part), are matches too. They come
	// after the spaces of the first end of the stream.
	split := len(b)
	if s.nd.spaces && pt.ins > 0 && pt.ins != pt.blanks {
		split = pt.insAt + len(s.roll.needle) // forward: after the first end
		if s.back {
			split = len(s.roll.needle) // back: after the last end, which comes first
		}
	}
	if split >= len(b) {
		return try(b)
	}
	if m, ok, again := try(b[:split]); ok || again {
		return m, ok, again
	}
	if m, ok := s.middle(pt); ok {
		if s.genSince <= pt.g0 || s.check(m) {
			return m, true, false
		}
		return matchAt{}, false, true
	}
	return try(b[split:])
}

// middle returns the match in the middle of the blank cells of part pt, for
// a text of spaces: the first one after the cursor (forward), or before it
// (back), or at the other end.
func (s *scan) middle(pt part) (matchAt, bool) {
	size, run, n, c := int64(len(s.roll.needle)), pt.run, int64(pt.blanks), s.lin(s.cx, s.cy)
	lo, hi := int64(1), n-size-1 // after the first end, and before the last
	var j int64
	switch {
	case !s.back && !s.turned:
		j = max(lo, c-run+1)
	case !s.back:
		if j = lo; run+j > c {
			return matchAt{}, false
		}
	case !s.turned:
		j = min(hi, c-run-1)
	default:
		if j = hi; run+j < c {
			return matchAt{}, false
		}
	}
	if j < lo || j > hi {
		return matchAt{}, false
	}
	return s.pos(run + j), true
}

// check reports whether the text as it is now has a match at m that the
// scan takes, on its side of the cursor.
func (s *scan) check(m matchAt) bool {
	c, h := s.lin(s.cx, s.cy), s.lin(int(m.x), int(m.y))
	switch {
	case !s.back && !s.turned && h <= c, !s.back && s.turned && h > c,
		s.back && !s.turned && h >= c, s.back && s.turned && h < c:
		return false
	}
	size := len(s.roll.needle)
	end := min(s.rows()-1, int(m.y)+(size+s.cols-3)/(s.cols-1)+1)
	f, err := s.formatterAt(int(m.x), int(m.y), s.cols-1, end)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := &s.nd.check
	n, err := f.FormatBuf((*buf)[:cap(*buf)])
	if n > cap(*buf) {
		*buf = make([]byte, n+n/4)
		n, err = f.FormatBuf((*buf)[:cap(*buf)])
	}
	if err != nil || n < size {
		return false
	}
	for i, c := range (*buf)[:size] {
		want := s.roll.needle[i]
		if s.back {
			want = s.roll.needle[size-1-i]
		}
		if lowerASCII(c) != want {
			return false
		}
	}
	return true
}

// restream begins a new stream at the part from through to, which the scan
// reads again: it has no bytes from before.
func (s *scan) restream(from, to int) {
	s.start()
	if !s.back {
		s.next = from
		if s.next > s.cy {
			s.bound, s.known = -1, true // all of it is after the cursor
		}
		return
	}
	s.next = to + 1
	if to < s.cy {
		s.bound, s.known = -1, true // all of it is before the cursor
	}
}

// withSpaces returns t with the spaces for n blank cells at k (see part), in
// a buffer of its own.
func (s *scan) withSpaces(t []byte, k, n int) []byte {
	b := append(s.nd.join[:0], t[:k]...)
	size, _ := s.spaces(n, 0)
	for i := range size {
		if size != n && i == len(s.roll.needle) {
			b = append(b, '\n')
		} else {
			b = append(b, ' ')
		}
	}
	b = append(b, t[k:]...)
	s.nd.join = b
	return b
}

// roller finds a text in a stream of bytes with a rolling hash.
type roller struct {
	needle    []byte
	hash, pow uint64 // of the needle; rollBase to the power of its length - 1
	ring      []byte // the last bytes of the stream
	h         uint64 // of the last len(needle) bytes
	n         int    // the bytes of the stream so far
}

const rollBase = 1099511628211

// init makes a roller for a needle of size bytes, which add gives.
func (r *roller) init(size int) {
	*r = roller{needle: make([]byte, 0, size), pow: 1}
}

// add adds a byte to the needle.
func (r *roller) add(c byte) {
	if len(r.needle) > 0 {
		r.pow *= rollBase
	}
	r.needle = append(r.needle, c)
	r.hash = r.hash*rollBase + uint64(c)
}

func (r *roller) reset() {
	r.h, r.n = 0, 0
	if len(r.ring) != len(r.needle) {
		r.ring = make([]byte, len(r.needle))
	}
}

// feed adds b to the stream. For each window of the stream that holds the
// needle, take gets the stream offsets of its first and last bytes. feed stops
// at the first window that take takes, and returns its offsets.
func (r *roller) feed(b []byte, take func(first, last int) bool) (first, last int, ok bool) {
	size := len(r.needle)
	if size == 0 {
		r.n += len(b)
		return 0, 0, false
	}
	h, n, pos := r.h, r.n, r.n%size
	for _, c := range b {
		if n >= size {
			h -= uint64(r.ring[pos]) * r.pow
		}
		h = h*rollBase + uint64(c)
		r.ring[pos] = c
		n++
		if pos++; pos == size {
			pos = 0
		}
		if h == r.hash && n >= size && take != nil && take(n-size, n-1) &&
			bytes.Equal(r.ring[pos:], r.needle[:size-pos]) && bytes.Equal(r.ring[:pos], r.needle[size-pos:]) {
			r.h, r.n = h, n
			return n - size, n - 1, true
		}
	}
	r.h, r.n = h, n
	return 0, 0, false
}
