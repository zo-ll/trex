package rexapi

import "iter"

// View is the result of session.view: a session's windows and layouts.
type View struct {
	Revision       int64    `json:"revision"`
	SessionID      string   `json:"session_id"`
	Label          string   `json:"label"`
	ActiveWindowID string   `json:"active_window_id"`
	Windows        []Window `json:"windows"`
}

// Window is one tab of a session.
type Window struct {
	WindowID           string  `json:"window_id"`
	Label              string  `json:"label"`
	FocusedBlockID     string  `json:"focused_block_id"`
	ZoomedBlockID      string  `json:"zoomed_block_id"`
	TiledZoomedBlockID string  `json:"tiled_zoomed_block_id"`
	Layers             []Layer `json:"layers"`
}

// Layer is the tiled layout or a floating layer of a window.
type Layer struct {
	LayerID string     `json:"layer_id"`
	Kind    string     `json:"kind"`
	Bounds  [4]float64 `json:"bounds"`
	State   string     `json:"state"`
	Layout  *Node      `json:"layout"`
	Blocks  []Block    `json:"blocks"`
}

// Block is a block of a layer. Owner is the client that owns it, or "".
type Block struct {
	BlockID string `json:"block_id"`
	Owner   string `json:"owner"`
}

// Node is a layout node: either a block or a split of two nodes.
type Node struct {
	Rect    [4]float64 `json:"rect"`
	BlockID string     `json:"block_id"`
	Split   *Split     `json:"split"`
}

// Split divides a node in two.
type Split struct {
	SplitID   string  `json:"split_id"`
	Direction string  `json:"direction"`
	Ratio     float64 `json:"ratio"`
	Before    *Node   `json:"before"`
	After     *Node   `json:"after"`
}

// Leaf is a block and its rect, as [x, y, w, h] fractions of the window.
type Leaf struct {
	BlockID string
	Rect    [4]float64
}

// Leaves lists the blocks in a layout, in layout order.
func (n *Node) Leaves() []Leaf {
	if n == nil {
		return nil
	}
	if n.Split != nil {
		return append(n.Split.Before.Leaves(), n.Split.After.Leaves()...)
	}
	if n.BlockID == "" {
		return nil
	}
	return []Leaf{{BlockID: n.BlockID, Rect: n.Rect}}
}

// Active returns the active window, or nil.
func (v *View) Active() *Window {
	for i := range v.Windows {
		if v.Windows[i].WindowID == v.ActiveWindowID {
			return &v.Windows[i]
		}
	}
	if len(v.Windows) > 0 {
		return &v.Windows[0]
	}
	return nil
}

// Tiled returns the window's tiled layer layout, or nil.
func (w *Window) Tiled() *Node {
	for _, l := range w.Layers {
		if l.Kind == "tiled" {
			return l.Layout
		}
	}
	return nil
}

// Window returns the window with the given ID, or nil.
func (v *View) Window(id string) *Window {
	for i := range v.Windows {
		if v.Windows[i].WindowID == id {
			return &v.Windows[i]
		}
	}
	return nil
}

// AutoNamed reports whether the window has the label that Rex makes from its
// ID, such as "Window 89abcdef". The user did not name such a window.
func (w *Window) AutoNamed() bool {
	id := w.WindowID
	return len(id) >= 8 && w.Label == "Window "+id[len(id)-8:]
}

// Owner returns the client that owns a block of the window, or "".
func (w *Window) Owner(blockID string) string {
	for _, l := range w.Layers {
		for _, b := range l.Blocks {
			if b.BlockID == blockID {
				return b.Owner
			}
		}
	}
	return ""
}

// EachBlock yields the IDs of the blocks in all layers of the window, in the
// order of Blocks, without a list.
func (w *Window) EachBlock() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, l := range w.Layers {
			if !l.Layout.eachBlock(yield) {
				return
			}
		}
	}
}

// eachBlock yields the blocks of the layout under n. It reports whether
// yield wants more.
func (n *Node) eachBlock(yield func(string) bool) bool {
	switch {
	case n == nil:
		return true
	case n.Split != nil:
		return n.Split.Before.eachBlock(yield) && n.Split.After.eachBlock(yield)
	case n.BlockID == "":
		return true
	}
	return yield(n.BlockID)
}

// Blocks returns the IDs of the blocks in all layers of the window.
func (w *Window) Blocks() []string {
	var ids []string
	for _, l := range w.Layers {
		for _, lf := range l.Layout.Leaves() {
			ids = append(ids, lf.BlockID)
		}
	}
	return ids
}
