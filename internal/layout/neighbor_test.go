package layout

import (
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func TestNeighbor(t *testing.T) {
	leaf := func(id string, x, y, w, h float64) *rexapi.Node {
		return &rexapi.Node{BlockID: id, Rect: [4]float64{x, y, w, h}}
	}
	split := func(before, after *rexapi.Node) *rexapi.Node {
		return &rexapi.Node{Split: &rexapi.Split{Before: before, After: after}}
	}
	// A master m with the stack a, b, c.
	stack := split(leaf("m", 0, 0, .5, 1), split(leaf("a", .5, 0, .5, 1./3), split(leaf("b", .5, 1./3, .5, 1./3), leaf("c", .5, 2./3, .5, 1./3))))
	// Two columns with borders at other heights.
	columns := split(split(leaf("p", 0, 0, .5, .3), leaf("q", 0, .3, .5, .7)), split(leaf("r", .5, 0, .5, .6), leaf("s", .5, .6, .5, .4)))
	for _, c := range []struct {
		n               *rexapi.Node
		from, dir, want string
	}{
		{stack, "m", "right", "a"}, {stack, "m", "left", ""}, {stack, "m", "up", ""}, {stack, "m", "down", ""},
		{stack, "a", "left", "m"}, {stack, "b", "left", "m"}, {stack, "c", "left", "m"},
		{stack, "a", "down", "b"}, {stack, "c", "up", "b"}, {stack, "c", "down", ""}, {stack, "a", "up", ""}, {stack, "b", "right", ""},
		{columns, "q", "right", "s"}, {columns, "p", "right", "r"}, {columns, "r", "left", "p"}, {columns, "s", "left", "q"},
		{stack, "gone", "left", ""}, {nil, "m", "left", ""},
	} {
		if got := Neighbor(c.n, c.from, c.dir); got != c.want {
			t.Errorf("%s of %s: %q, want %q", c.dir, c.from, got, c.want)
		}
	}
}
