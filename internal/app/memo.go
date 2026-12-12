package app

import (
	"slices"
	"sort"

	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// memo keeps what the searches for one text found in the contents of a
// terminal at one Gen of its pane: the matches they went to, and the spans
// where they found none. A scan goes past what it knows (see scan.skip), so
// n among a few matches that the searches found before reads nothing. Any
// output, resize or new terminal makes a new Gen, and the memo starts again.
type memo struct {
	term *libghostty.Terminal
	gen  uint64
	text string
	cols int
	size int64 // the cells of the screen and its scrollback

	empty []span  // in order, apart, with no match in them
	hits  []int64 // in order: where matches start
}

// span is the cells from a through b, as y*cols+x.
type span struct{ a, b int64 }

// maxMemo is the most spans and matches that a memo keeps.
const maxMemo = 4096

// at returns the memo for the text in p as it is now, or nil.
func (k *memo) at(p *pane.Pane, text string) *memo {
	if k.term != p.Term || k.gen != p.Gen() || k.text != text {
		return nil
	}
	return k
}

// add keeps what scan sc found: the match at m, or none, and no match from
// its cursor to there.
func (k *memo) add(p *pane.Pane, sc *scan, m matchAt, found bool) {
	if k.at(p, sc.text) == nil {
		*k = memo{term: p.Term, gen: p.Gen(), text: sc.text, cols: sc.cols, size: int64(sc.end) * int64(sc.cols)}
	}
	if len(k.empty) >= maxMemo || len(k.hits) >= maxMemo {
		k.empty, k.hits = k.empty[:0], k.hits[:0]
	}
	cols := int64(k.cols)
	c := int64(sc.cy)*cols + int64(sc.cx)
	h := int64(m.y)*cols + int64(m.x)
	last := k.size - 1
	switch {
	case !found:
		k.addEmpty(0, last)
		return
	case !sc.back && !sc.turned:
		k.addEmpty(c+1, h-1)
	case !sc.back:
		k.addEmpty(c+1, last)
		k.addEmpty(0, h-1)
	case !sc.turned:
		k.addEmpty(h+1, c-1)
	default:
		k.addEmpty(0, c-1)
		k.addEmpty(h+1, last)
	}
	if i, ok := slices.BinarySearch(k.hits, h); !ok {
		k.hits = slices.Insert(k.hits, i, h)
	}
}

// addEmpty adds the span a through b, joined with the spans it meets.
func (k *memo) addEmpty(a, b int64) {
	if a > b {
		return
	}
	i := sort.Search(len(k.empty), func(i int) bool { return k.empty[i].b >= a-1 })
	j := i
	for j < len(k.empty) && k.empty[j].a <= b+1 {
		a, b = min(a, k.empty[j].a), max(b, k.empty[j].b)
		j++
	}
	k.empty = slices.Replace(k.empty, i, j, span{a, b})
}

// reachUp returns b where no match starts from a through b, as far as the
// memo knows, or a-1.
func (k *memo) reachUp(a int64) int64 {
	i := sort.Search(len(k.empty), func(i int) bool { return k.empty[i].b >= a })
	if i < len(k.empty) && k.empty[i].a <= a {
		return k.empty[i].b
	}
	return a - 1
}

// reachDown returns a where no match starts from a through b, as far as the
// memo knows, or b+1.
func (k *memo) reachDown(b int64) int64 {
	i := sort.Search(len(k.empty), func(i int) bool { return k.empty[i].b >= b })
	if i < len(k.empty) && k.empty[i].a <= b {
		return k.empty[i].a
	}
	return b + 1
}

// hit reports whether a match starts at h.
func (k *memo) hit(h int64) bool {
	_, ok := slices.BinarySearch(k.hits, h)
	return ok
}
