package layout

import (
	"math"
	"slices"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The master and stack layout: the master pane on the left, and the other
// panes on the right, one above the other with the same height.

// MasterShare is the master's share of the width, if the user did not change it.
const MasterShare = 0.5

// Directions of a split, as Rex names them.
const (
	SideBySide = "horizontal"
	Stacked    = "vertical"
)

// Move puts Block beside Anchor, in a split of the anchor's space: after it, or
// before it if Before is set. Ratio is the share of the left or upper part.
type Move struct {
	Block, Anchor string
	Direction     string
	Before        bool
	Ratio         float64
}

// Resize gives the share Ratio to the left or upper part of the split between
// the blocks Before and After.
type Resize struct {
	Before, After string
	Direction     string
	Ratio         float64
}

// IsMasterStack reports whether a tiled layout has a master and a stack.
func IsMasterStack(n *rexapi.Node) bool {
	return n != nil && n.Split != nil && n.Split.Direction == SideBySide &&
		n.Split.Before != nil && n.Split.Before.Split == nil && isStack(n.Split.After)
}

// IsEven reports whether a tiled layout is a master of any width and a stack of
// equally high panes, as trex makes them.
func IsEven(n *rexapi.Node) bool {
	return IsMasterStack(n) && EvenStack(n.Split.After, 0) == nil
}

// IsExact reports whether a layout is even and the master has the given share.
func IsExact(n *rexapi.Node, share float64) bool {
	return IsEven(n) && math.Abs(n.Split.Ratio-share) <= tolerance
}

// tolerance is how much two equal shares can differ.
const tolerance = 1e-6

func isStack(n *rexapi.Node) bool {
	if n == nil {
		return false
	}
	return n.Split == nil || n.Split.Direction == Stacked && isStack(n.Split.Before) && isStack(n.Split.After)
}

// EvenStack returns what makes the panes of a stack equally high once extra
// more panes are at its bottom. It leaves out splits that are right already.
func EvenStack(n *rexapi.Node, extra int) []Resize {
	if n == nil || n.Split == nil {
		return nil
	}
	s := n.Split
	before, after := s.Before.Leaves(), s.After.Leaves()
	var out []Resize
	ratio := float64(len(before)) / float64(len(before)+len(after)+extra)
	if math.Abs(ratio-s.Ratio) > tolerance {
		out = append(out, Resize{before[len(before)-1].BlockID, after[0].BlockID, Stacked, ratio})
	}
	out = append(out, EvenStack(s.Before, 0)...)
	return append(out, EvenStack(s.After, extra)...)
}

// Resizes returns what gives a master and stack layout its exact sizes, with
// the share of the master, once extra more panes are at the bottom of the stack.
func Resizes(n *rexapi.Node, share float64, extra int) []Resize {
	out := EvenStack(n.Split.After, extra)
	if math.Abs(n.Split.Ratio-share) > tolerance {
		out = append(out, Resize{n.Split.Before.BlockID, Blocks(n.Split.After)[0], SideBySide, share})
	}
	return out
}

// Arrange returns the moves that turn any layout of blocks into a master, the
// first block with the given share, and a stack of the others, with room for
// extra more panes at the bottom of the stack.
//
// It does not move the block fixed, if blocks has it: the others go around it.
// Rex makes a window active when its focused block moves.
func Arrange(blocks []string, fixed string, share float64, extra int) []Move {
	f := max(slices.Index(blocks, fixed), 0)
	// above is the share of block i of the stack: all below it has the rest.
	above := func(i int) float64 { return 1 / float64(len(blocks)-i+extra) }
	var out []Move
	if f > 0 {
		out = append(out, Move{blocks[0], blocks[f], SideBySide, true, share})
		for i := 1; i < f; i++ {
			out = append(out, Move{blocks[i], blocks[f], Stacked, true, above(i)})
		}
	}
	for i := f + 1; i < len(blocks); i++ {
		if i == 1 {
			out = append(out, Move{blocks[1], blocks[0], SideBySide, false, share})
		} else {
			out = append(out, Move{blocks[i], blocks[i-1], Stacked, false, above(i - 1)})
		}
	}
	return out
}

// Insert returns blocks with id at the place that it had in was: after the
// nearest pane above it that is still there, or else at the top.
func Insert(blocks []string, id string, was []string) []string {
	at := 0
	for _, b := range slices.Backward(was[:max(slices.Index(was, id), 0)]) {
		if i := slices.Index(blocks, b); i >= 0 {
			at = i + 1
			break
		}
	}
	return slices.Insert(slices.Clone(blocks), at, id)
}

// Blocks returns the IDs of the blocks in a layout, in layout order.
func Blocks(n *rexapi.Node) []string {
	var ids []string
	for _, lf := range n.Leaves() {
		ids = append(ids, lf.BlockID)
	}
	return ids
}

// Missing returns the blocks that are in all but not in some.
func Missing(all, some []string) []string {
	var out []string
	for _, id := range all {
		if !slices.Contains(some, id) {
			out = append(out, id)
		}
	}
	return out
}
