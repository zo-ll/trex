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
		r, split := MoveDivider(n, c.block, c.dir, c.amount, 100, 40)
		if split == nil || r.Before != c.before || r.After != c.after || math.Abs(r.Ratio-c.ratio) > 1e-9 {
			t.Errorf("%s %s %v: got %+v", c.block, c.dir, c.amount, r)
		}
	}
	for _, c := range [][2]string{{"m", "up"}, {"m", "down"}, {"unknown", "left"}} {
		if r, split := MoveDivider(tree(), c[0], c[1], 5, 100, 40); split != nil {
			t.Errorf("%v: got %+v, want no border", c, r)
		}
	}
	// At the limit, and past it, a border moves only back.
	for _, share := range []float64{.95, .99} {
		n := node(SideBySide, share, leaf("a"), leaf("b"))
		if r, split := MoveDivider(n, "a", "right", 5, 100, 40); split != nil {
			t.Errorf("from %v: got %+v", share, r)
		}
		if _, split := MoveDivider(n, "a", "left", 5, 100, 40); split == nil {
			t.Errorf("from %v: no way back", share)
		}
	}
}

// Each pane keeps cells of its own, however long the key is held. a over b over
// c in 23 rows.
func TestMoveDividerLeavesRoom(t *testing.T) {
	stack := func() *rexapi.Window {
		below := node(Stacked, .5, leaf("b"), leaf("c"))
		n := node(Stacked, 1.0/3, leaf("a"), below)
		setRects(n, [4]float64{0, 0, 1, 1})
		return &rexapi.Window{Layers: []rexapi.Layer{{Kind: "tiled", Layout: n}}}
	}
	for _, dir := range []string{"down", "up"} {
		w := stack()
		n := w.Tiled()
		for range 30 {
			if r, split := MoveDivider(n, "a", dir, 5, 80, 23); split != nil {
				split.Ratio = r.Ratio
				setRects(n, [4]float64{0, 0, 1, 1})
			}
		}
		placed, _ := Place(w, 80, 23, Options{})
		used := map[int]string{}
		for _, pl := range placed {
			for y := pl.R.Y; y < pl.R.Y+pl.R.H; y++ {
				if used[y] != "" || y >= 23 {
					t.Errorf("%s: row %d belongs to %q and %s", dir, y, used[y], pl.BlockID)
				}
				used[y] = pl.BlockID
			}
		}
		if len(placed) != 3 {
			t.Errorf("%s: %d panes", dir, len(placed))
		}
	}
}

// setRects gives a layout the places that the server computes.
func setRects(n *rexapi.Node, r [4]float64) {
	n.Rect = r
	if n.Split == nil {
		return
	}
	a, b, i := r, r, 2
	if n.Split.Direction == Stacked {
		i = 3
	}
	a[i] = r[i] * n.Split.Ratio
	b[i], b[i-2] = r[i]-a[i], r[i-2]+a[i]
	setRects(n.Split.Before, a)
	setRects(n.Split.After, b)
}
