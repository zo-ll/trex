package app

import (
	"bytes"
	"slices"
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
	p        *pane.Pane
	term     *libghostty.Terminal
	text     string // what it finds, as the user typed it
	nd       *needle
	back     bool
	cx, cy   int // the copy cursor when it began: the match must be after it, or before
	cols     int
	gen      uint64 // the Gen of the pane when it began
	end      int    // the rows when it began: forward, the first pass reads no further
	turned   bool   // it went on at the other end
	prepared bool   // its needle is ready, and its first pass began

	next  int  // forward: the first row of the next part; back: the row after it
	cells int  // the cells of the next part
	sep   bool // the last part ended at the end of a line: a newline comes first
	roll  *roller
	parts []part // forward: the parts that can hold the start of the next match

	// bound is where the copy cursor is in the stream, once a part with its
	// row came. Forward, the offset of the first byte after the cursor; back,
	// the offset of the first byte at or after it (the stream goes back).
	bound int
	known bool

	// The work of the step that runs, and the most of one step so far: the
	// cells that it formats, and the cells and rows that it reads one by one.
	formatted, reads       int
	maxFormatted, maxReads int
}

// part is a part of the stream: rows from through to, n bytes from stream
// offset g0.
type part struct{ from, to, g0, n int }

// needle is the text to find, once for each text: in lower case, and the
// hashes and buffers of both directions. A long one gets ready in parts.
type needle struct {
	text     string
	fwd, rev roller
	buf      []byte // the text of a part
}

func newNeedle(text string) *needle {
	nd := &needle{text: text}
	nd.fwd.init(len(text))
	nd.rev.init(len(text))
	return nd
}

// needleBytes is the most bytes of the text that a step makes ready.
const needleBytes = 64 << 10

// ready makes the next part of the needle for a direction ready, and reports
// whether all of it is.
func (nd *needle) ready(back bool) bool {
	r := &nd.fwd
	if back {
		r = &nd.rev
	}
	n := len(r.needle)
	if n == len(nd.text) {
		return true
	}
	end := min(n+needleBytes, len(nd.text))
	for i := n; i < end; i++ {
		c := nd.text[i]
		if back {
			c = nd.text[len(nd.text)-1-i]
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		r.add(c)
	}
	return end == len(nd.text)
}

// newScan begins a search from the copy cursor at cx, cy.
func newScan(p *pane.Pane, nd *needle, back bool, cx, cy int) *scan {
	cols, _ := p.Term.Cols()
	s := &scan{p: p, term: p.Term, text: nd.text, nd: nd, back: back, cx: cx, cy: cy, cols: max(int(cols), 2), gen: p.Gen()}
	s.end = s.rows()
	if s.prepared = nd.ready(back); s.prepared {
		s.start()
	}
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
	s.formatted += (y1-y0)*s.cols + x1 + 1
	s.reads -= 2 // the ends of the selection
	a, err := s.ref(0, y0)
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
	f, err := s.formatter(from, s.cols-1, to)
	if err != nil {
		return nil
	}
	defer f.Close()
	n, err := f.FormatBuf(s.nd.buf[:cap(s.nd.buf)])
	if n > cap(s.nd.buf) {
		s.nd.buf = make([]byte, n+n/4)
		n, err = f.FormatBuf(s.nd.buf[:cap(s.nd.buf)])
	}
	if err != nil {
		return nil
	}
	t := s.nd.buf[:n]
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
	if end < len(t) && t[end] == ' ' { // text after it in the next row
		return end + blanks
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
	short, long := 0, pt.n // the text through row lo-1, and through row hi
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

// skip goes past what memo k knows: at once to a match it knows, or to the
// next pass, or past cells where no match starts. It reports a result as
// step does, with handled true, or that the scan goes on.
func (s *scan) skip(k *memo) (m matchAt, found, done, handled bool) {
	if !s.prepared || k.at(s.p, s.text) == nil || k.gen != s.gen || k.cols != s.cols {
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
		case r-f >= firstCells:
			q := r + 1
			s.start()
			s.next = int(q / cols)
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
	case f-r >= firstCells:
		s.start()
		s.next = int(min(int64(s.rows()), (r-1)/cols+span+1))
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
	s.formatted, s.reads = 0, 0
	defer func() {
		s.maxFormatted, s.maxReads = max(s.maxFormatted, s.formatted), max(s.maxReads, s.reads)
	}()
	if !s.prepared {
		if !s.nd.ready(s.back) {
			return matchAt{}, false, false, partCells
		}
		s.prepared = true
		s.start()
		return matchAt{}, false, false, 0
	}
	if s.back {
		return s.stepBack()
	}
	return s.stepForward()
}

func (s *scan) stepForward() (matchAt, bool, bool, int) {
	last := s.rows() - 1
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
	s.cells = min(2*s.cells, partCells)
	t := s.format(from, to)
	if s.sep {
		s.roll.feed([]byte{'\n'}, nil)
	}
	pt := part{from, to, s.roll.n, len(t)}
	if !s.known && from <= s.cy && s.cy <= to {
		s.bound, s.known = pt.g0+s.firstByte(pt, t, s.cx+1, s.cy), true
	}
	// Forget the parts where no match that is still to come can start.
	keep := s.roll.n - len(s.roll.needle) + 1
	for len(s.parts) > 0 && s.parts[0].g0+s.parts[0].n <= keep {
		s.parts = s.parts[1:]
	}
	s.parts = append(s.parts, pt)
	feed := t
	if s.turned && s.known {
		// All matches that start before the cursor end before this.
		stop := s.bound + len(s.roll.needle) - 1
		feed = t[:max(min(len(t), stop-pt.g0), 0)]
	}
	first, _, ok := s.roll.feed(feed, func(first, _ int) bool {
		if !s.turned {
			return first >= s.bound
		}
		return !s.known || first < s.bound
	})
	read := (to - from + 1) * s.cols
	if ok {
		for _, q := range s.parts {
			if first >= q.g0 && first < q.g0+q.n {
				return s.at(q, first-q.g0), true, false, read
			}
		}
	}
	s.next, s.sep = to+1, !s.wraps(to)
	return matchAt{}, false, s.turned && s.known && len(feed) < len(t), read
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
	to := min(s.next, s.rows()) - 1
	from := max(to-max(s.cells/s.cols, 1)+1, 0)
	if from > 0 && to > 0 {
		from = s.cutNear(from-1, 0, to-1) + 1
	}
	s.cells = min(2*s.cells, partCells)
	t := s.format(from, to)
	pt := part{from, to, 0, len(t)}
	cursor := -1
	if !s.known && from <= s.cy && s.cy <= to {
		cursor = s.firstByte(pt, t, s.cx, s.cy)
	}
	slices.Reverse(t)
	if s.sep {
		s.roll.feed([]byte{'\n'}, nil)
	}
	pt.g0 = s.roll.n
	if cursor >= 0 {
		s.bound, s.known = pt.g0+pt.n-1-cursor, true
	}
	// Back, the last byte of a window is where its match starts.
	_, last, ok := s.roll.feed(t, func(_, last int) bool {
		if !s.turned {
			return s.known && last > s.bound
		}
		return !s.known || last <= s.bound
	})
	read := (to - from + 1) * s.cols
	if ok {
		return s.at(pt, pt.n-1-(last-pt.g0)), true, false, read
	}
	s.next, s.sep = from, from > 0 && !s.wraps(from-1)
	return matchAt{}, false, s.turned && s.known, read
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
