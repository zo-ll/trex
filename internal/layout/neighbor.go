package layout

import (
	"math"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Neighbor returns the block beside block in a layout, to the left, right, up or
// down, or "" if there is none. Of several, it is the one with the longest common
// border, and of equal ones the first: from the master, the top of the stack.
func Neighbor(n *rexapi.Node, block, direction string) string {
	leaves := n.Leaves()
	var from [4]float64
	for _, lf := range leaves {
		if lf.BlockID == block {
			from = lf.Rect
		}
	}
	along, across := 0, 1 // the indexes of x and y in a rect
	if direction == "up" || direction == "down" {
		along, across = 1, 0
	}
	start := func(r [4]float64, i int) float64 { return r[i] }
	end := func(r [4]float64, i int) float64 { return r[i] + r[i+2] }
	best, longest := "", 0.0
	for _, lf := range leaves {
		// The panes of a layout have no gaps, so a neighbor touches the block.
		gap := start(lf.Rect, along) - end(from, along)
		if direction == "left" || direction == "up" {
			gap = start(from, along) - end(lf.Rect, along)
		}
		common := min(end(from, across), end(lf.Rect, across)) - max(start(from, across), start(lf.Rect, across))
		if math.Abs(gap) <= tolerance && common > longest+tolerance {
			best, longest = lf.BlockID, common
		}
	}
	return best
}
