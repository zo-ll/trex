package layout

import (
	"math"
	"reflect"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func leaf(id string) *rexapi.Node { return &rexapi.Node{BlockID: id} }

func node(dir string, ratio float64, before, after *rexapi.Node) *rexapi.Node {
	return &rexapi.Node{Split: &rexapi.Split{Direction: dir, Ratio: ratio, Before: before, After: after}}
}

func TestIsMasterStack(t *testing.T) {
	m, a, b := leaf("m"), leaf("a"), leaf("b")
	for _, c := range []struct {
		name string
		n    *rexapi.Node
		want bool
	}{
		{"no pane", nil, false},
		{"one pane", m, false},
		{"master and one", node(SideBySide, .5, m, a), true},
		{"master and two", node(SideBySide, .5, m, node(Stacked, .5, a, b)), true},
		{"one above the other", node(Stacked, .5, m, a), false},
		{"stack on the left", node(SideBySide, .5, node(Stacked, .5, a, b), m), false},
		{"columns in the stack", node(SideBySide, .5, m, node(SideBySide, .5, a, b)), false},
	} {
		if got := IsMasterStack(c.n); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// heights returns the height of each block of a stack of height 1 after the
// resizes, with a new pane below the last block if extra is 1.
func heights(n *rexapi.Node, rs []Resize, extra int) map[string]float64 {
	out := map[string]float64{}
	var walk func(n *rexapi.Node, h float64, last bool)
	walk = func(n *rexapi.Node, h float64, last bool) {
		if n.Split == nil {
			if last && extra == 1 {
				out["new"] = h / 2
				h /= 2
			}
			out[n.BlockID] = h
			return
		}
		ratio := n.Split.Ratio
		before, after := Blocks(n.Split.Before), Blocks(n.Split.After)
		for _, r := range rs {
			if r.Before == before[len(before)-1] && r.After == after[0] {
				ratio = r.Ratio
			}
		}
		walk(n.Split.Before, h*ratio, false)
		walk(n.Split.After, h*(1-ratio), last)
	}
	walk(n, 1, true)
	return out
}

func TestEvenStack(t *testing.T) {
	a, b, c, d := leaf("a"), leaf("b"), leaf("c"), leaf("d")
	for name, n := range map[string]*rexapi.Node{
		"one":          a,
		"two":          node(Stacked, .5, a, b),
		"right nested": node(Stacked, .5, a, node(Stacked, .5, b, node(Stacked, .5, c, d))),
		"left nested":  node(Stacked, .5, node(Stacked, .5, node(Stacked, .5, a, b), c), d),
		"balanced":     node(Stacked, .2, node(Stacked, .9, a, b), node(Stacked, .5, c, d)),
	} {
		for extra := 0; extra < 2; extra++ {
			hs := heights(n, EvenStack(n, extra), extra)
			for id, h := range hs {
				if want := 1 / float64(len(hs)); math.Abs(h-want) > 1e-9 {
					t.Errorf("%s, %d extra: %s has height %v, want %v", name, extra, id, h, want)
				}
			}
		}
	}
	if rs := EvenStack(node(Stacked, .5, a, b), 0); rs != nil {
		t.Errorf("an even stack gets %v", rs)
	}
}

func TestArrange(t *testing.T) {
	blocks := []string{"m", "a", "b", "c"}
	for fixed, want := range map[string][]Move{
		"m": {{"a", "m", SideBySide, false, .5}, {"b", "a", Stacked, false, 1.0 / 3}, {"c", "b", Stacked, false, .5}},
		"b": {{"m", "b", SideBySide, true, .5}, {"a", "b", Stacked, true, 1.0 / 3}, {"c", "b", Stacked, false, .5}},
		"c": {{"m", "c", SideBySide, true, .5}, {"a", "c", Stacked, true, 1.0 / 3}, {"b", "c", Stacked, true, .5}},
	} {
		if got := Arrange(blocks, fixed, .5, 0); !reflect.DeepEqual(got, want) {
			t.Errorf("around %s: got %v, want %v", fixed, got, want)
		}
	}
	if got := Arrange([]string{"m"}, "m", .5, 1); got != nil {
		t.Errorf("one pane moves: %v", got)
	}
}

func TestIsExact(t *testing.T) {
	m, a, b := leaf("m"), leaf("a"), leaf("b")
	if !IsExact(node(SideBySide, .5, m, node(Stacked, .5, a, b)), .5) {
		t.Error("the layout of trex is not exact")
	}
	for name, n := range map[string]*rexapi.Node{
		"another master": node(SideBySide, .7, m, a),
		"uneven stack":   node(SideBySide, .5, m, node(Stacked, .7, a, b)),
		"one pane":       m,
	} {
		if IsExact(n, .5) {
			t.Errorf("%s is exact", name)
		}
		if got := IsEven(n); got != (name == "another master") {
			t.Errorf("%s is even: %v", name, got)
		}
	}
	got := Resizes(node(SideBySide, .7, m, a), .5, 1)
	if want := []Resize{{"m", "a", SideBySide, .5}}; !reflect.DeepEqual(got, want) {
		t.Errorf("resizes %v, want %v", got, want)
	}
}
