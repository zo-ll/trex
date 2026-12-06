package layout

import (
	"math"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func TestMoveDivider(t *testing.T) {
	// m | a over b over c
	tree := func() *rexapi.Node {
		return node(SideBySide, .5, leaf("m"), node(Stacked, .2, leaf("a"), node(Stacked, .5, leaf("b"), leaf("c"))))
	}
	for _, c := range []struct {
		block, dir    string
		amount        float64
		before, after string
		ratio         float64
	}{
		{"m", "right", 5, "m", "a", .55},
		{"m", "left", 5, "m", "a", .45},
		{"b", "left", 5, "m", "a", .45}, // at the right edge: its left border
		{"a", "down", 10, "a", "b", .3},
		{"b", "down", 10, "b", "c", .6},
		{"c", "up", 10, "b", "c", .4}, // at the bottom: its upper border
		{"m", "right", 80, "m", "a", .95},
	} {
		n := tree()
		r, split := MoveDivider(n, c.block, c.dir, c.amount)
		if split == nil || r.Before != c.before || r.After != c.after || math.Abs(r.Ratio-c.ratio) > 1e-9 {
			t.Errorf("%s %s %v: got %+v", c.block, c.dir, c.amount, r)
		}
	}
	for _, c := range [][2]string{{"m", "up"}, {"m", "down"}, {"unknown", "left"}} {
		if r, split := MoveDivider(tree(), c[0], c[1], 5); split != nil {
			t.Errorf("%v: got %+v, want no border", c, r)
		}
	}
	// At the limit, and past it, a border moves only back.
	for _, share := range []float64{.95, .99} {
		n := node(SideBySide, share, leaf("a"), leaf("b"))
		if r, split := MoveDivider(n, "a", "right", 5); split != nil {
			t.Errorf("from %v: got %+v", share, r)
		}
		if _, split := MoveDivider(n, "a", "left", 5); split == nil {
			t.Errorf("from %v: no way back", share)
		}
	}
}
