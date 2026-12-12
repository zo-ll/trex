package app

import (
	"slices"
	"sort"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// longFind is the search for a text longer than maxScanText, such as a long
// paste: a scan would need work for each step that grows with the text. The
// search of libghostty finds all matches at once, which costs one turn of
// the main loop: about 20 ms for a text of 1 MiB in 50,000 lines. A long
// text has few matches, so their list is short. It is kept while the
// contents of the pane stay the same, for n and N.
type longFind struct {
	term  *libghostty.Terminal
	gen   uint64
	text  string
	found []matchAt // in order from the top
}

// findLong finds the next match of a long text from x, y, as find does.
func (a *app) findLong(p *pane.Pane, back bool, x, y int) (m matchAt, found, turned bool, err error) {
	l := &a.search.long
	if l.term != p.Term || l.gen != p.Gen() || l.text != a.search.text {
		s, err := libghostty.NewSearch(p.Term)
		if err != nil {
			return m, false, false, err
		}
		defer s.Close() // an open search reads each output
		if err := s.SetNeedle([]byte(a.search.text)); err != nil {
			return m, false, false, err
		}
		if err := s.Run(); err != nil {
			return m, false, false, err
		}
		ms, err := s.Matches()
		if err != nil {
			return m, false, false, err
		}
		*l = longFind{term: p.Term, gen: p.Gen(), text: a.search.text, found: l.found[:0]}
		for i := range ms {
			if pt, err := p.Term.PointFromGridRef(&ms[i].Start, libghostty.PointTagScreen); err == nil {
				l.found = append(l.found, matchAt{int32(pt.X), int32(pt.Y)})
			}
		}
		slices.SortFunc(l.found, func(a, b matchAt) int {
			if a.y != b.y {
				return int(a.y - b.y)
			}
			return int(a.x - b.x)
		})
	}
	n := len(l.found)
	if n == 0 {
		return m, false, false, nil
	}
	after := func(i int) bool { // the match i is after the cursor
		return int(l.found[i].y) > y || int(l.found[i].y) == y && int(l.found[i].x) > x
	}
	if !back {
		if i := sort.Search(n, after); i < n {
			return l.found[i], true, false, nil
		}
		return l.found[0], true, true, nil
	}
	atOrAfter := func(i int) bool {
		return int(l.found[i].y) > y || int(l.found[i].y) == y && int(l.found[i].x) >= x
	}
	if i := sort.Search(n, atOrAfter); i > 0 {
		return l.found[i-1], true, false, nil
	}
	return l.found[n-1], true, true, nil
}
