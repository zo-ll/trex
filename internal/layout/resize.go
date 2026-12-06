package layout

import "github.com/zo-ll/trex/internal/rexapi"

// minShare is the smallest share of a split that MoveDivider leaves a side.
const minShare = 0.05

// MoveDivider returns what moves a border of block in a layout to the left,
// right, up or down, by amount percent of the split that it divides. It moves
// the border on the right of the block or below it, or if the block is at that
// edge of the layout, the border on the other side. split is the split of that
// border. It is nil if there is no such border, or no room to move it.
func MoveDivider(n *rexapi.Node, block, direction string, amount float64) (r Resize, split *rexapi.Split) {
	axis := SideBySide
	if direction == "up" || direction == "down" {
		axis = Stacked
	}
	var inBefore, inAfter *rexapi.Split // the innermost splits around block
	var find func(n *rexapi.Node) bool
	find = func(n *rexapi.Node) bool {
		if n == nil || n.Split == nil {
			return n != nil && n.BlockID == block
		}
		s := n.Split
		before := find(s.Before)
		if !before && !find(s.After) {
			return false
		}
		if s.Direction == axis {
			if before && inBefore == nil {
				inBefore = s
			} else if !before && inAfter == nil {
				inAfter = s
			}
		}
		return true
	}
	if !find(n) {
		return r, nil
	}
	if split = inBefore; split == nil {
		split = inAfter
	}
	if split == nil {
		return r, nil
	}
	by := amount / 100
	if direction == "left" || direction == "up" {
		by = -by
	}
	ratio := min(max(split.Ratio+by, minShare), 1-minShare)
	if (ratio-split.Ratio)*by <= 0 { // at the limit, or past it
		return r, nil
	}
	before, after := Blocks(split.Before), Blocks(split.After)
	return Resize{before[len(before)-1], after[0], axis, ratio}, split
}
