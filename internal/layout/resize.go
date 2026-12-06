package layout

import "github.com/zo-ll/trex/internal/rexapi"

// minShare is the smallest share of a split that MoveDivider leaves a side.
const minShare = 0.05

// MoveDivider returns what moves a border of block in a layout to the left,
// right, up or down, by amount percent of the split that it divides. It moves
// the border on the right of the block or below it, or if the block is at that
// edge of the layout, the border on the other side. split is the split of that
// border. It is nil if there is no such border, or no room to move it: each pane
// keeps some cells in a window of cols x rows.
func MoveDivider(n *rexapi.Node, block, direction string, amount float64, cols, rows int) (r Resize, split *rexapi.Split) {
	axis := SideBySide
	if direction == "up" || direction == "down" {
		axis = Stacked
	}
	var inBefore, inAfter *rexapi.Node // the innermost splits around block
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
				inBefore = n
			} else if !before && inAfter == nil {
				inAfter = n
			}
		}
		return true
	}
	if !find(n) {
		return r, nil
	}
	at := inBefore
	if at == nil {
		at = inAfter
	}
	if at == nil {
		return r, nil
	}
	split = at.Split
	cells := at.Rect[2] * float64(cols)
	if axis == Stacked {
		cells = at.Rect[3] * float64(rows)
	}
	low, high := minShare, 1-minShare
	if cells > 0 {
		low = max(low, needs(split.Before, axis)/cells)
		high = min(high, 1-needs(split.After, axis)/cells)
	}
	by := amount / 100
	if direction == "left" || direction == "up" {
		by = -by
	}
	// At the limit, or past it, the border moves only back.
	ratio := split.Ratio + by
	if by > 0 {
		ratio = min(ratio, high)
	} else {
		ratio = max(ratio, low)
	}
	if (ratio-split.Ratio)*by <= 1e-9 {
		return r, nil
	}
	before, after := Blocks(split.Before), Blocks(split.After)
	return Resize{before[len(before)-1], after[0], axis, ratio}, split
}

// paneNeeds is how many cells a pane keeps in each direction: one for its
// content and one for the border.
const paneNeeds = 2

// needs returns how many cells along axis a layout needs, so that each of its
// panes keeps paneNeeds with the shares that it has.
func needs(n *rexapi.Node, axis string) float64 {
	if n == nil || n.Split == nil {
		return paneNeeds
	}
	before, after := needs(n.Split.Before, axis), needs(n.Split.After, axis)
	if n.Split.Direction != axis {
		return max(before, after)
	}
	share := min(max(n.Split.Ratio, 0.001), 0.999)
	return max(before/share, after/(1-share))
}
