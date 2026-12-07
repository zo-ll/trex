package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Saved is what a saved session has: its windows, with their panes and the
// folders of these. It has no programs.
type Saved struct {
	Windows []SavedWindow `json:"windows"`
}

// SavedWindow is a window of a saved session. Label is empty for an automatic
// name. Layout is nil for a window with only floating panes.
type SavedWindow struct {
	Label    string       `json:"label,omitempty"`
	Active   bool         `json:"active,omitempty"`
	Layout   *SavedNode   `json:"layout,omitempty"`
	Floating []SavedLayer `json:"floating,omitempty"` // the front one last
}

// SavedLayer is a floating layer. Bounds is its place in the window.
type SavedLayer struct {
	Bounds [4]float64 `json:"bounds"`
	State  string     `json:"state,omitempty"`
	Layout *SavedNode `json:"layout"`
}

// SavedNode is a pane, or with a Direction, a split of two nodes.
type SavedNode struct {
	Cwd     string `json:"cwd,omitempty"`
	Focused bool   `json:"focused,omitempty"`

	Direction string     `json:"direction,omitempty"`
	Ratio     float64    `json:"ratio,omitempty"`
	Before    *SavedNode `json:"before,omitempty"`
	After     *SavedNode `json:"after,omitempty"`
}

// Save reads session sid, to which the client is attached, and its label.
func Save(ctx context.Context, c Caller, sid string) (label string, s *Saved, err error) {
	var v rexapi.View
	if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, &v); err != nil {
		return "", nil, err
	}
	s = &Saved{}
	for i := range v.Windows {
		w := &v.Windows[i]
		sw := SavedWindow{Active: w.WindowID == v.ActiveWindowID}
		for _, l := range w.Layers {
			if len(l.Layout.Leaves()) == 0 {
				continue
			}
			n, err := saveNode(ctx, c, sid, l.Layout, w.FocusedBlockID)
			if err != nil {
				return "", nil, err
			}
			if l.Kind == "tiled" {
				sw.Layout = n
			} else {
				sw.Floating = append(sw.Floating, SavedLayer{Bounds: l.Bounds, State: l.State, Layout: n})
			}
		}
		if sw.Layout == nil && sw.Floating == nil {
			continue
		}
		if !w.AutoNamed() {
			sw.Label = w.Label
		}
		s.Windows = append(s.Windows, sw)
	}
	if len(s.Windows) == 0 {
		return "", nil, errors.New("the session has no panes to save")
	}
	return v.Label, s, nil
}

func saveNode(ctx context.Context, c Caller, sid string, n *rexapi.Node, focused string) (*SavedNode, error) {
	if n.Split == nil {
		cwd, err := folder(ctx, c, sid, n.BlockID)
		return &SavedNode{Cwd: cwd, Focused: n.BlockID == focused}, err
	}
	before, err := saveNode(ctx, c, sid, n.Split.Before, focused)
	if err != nil {
		return nil, err
	}
	after, err := saveNode(ctx, c, sid, n.Split.After, focused)
	return &SavedNode{Direction: n.Split.Direction, Ratio: n.Split.Ratio, Before: before, After: after}, err
}

// folder is the folder of the program in the foreground of a block. If the
// server cannot read it, as for sudo, it is that of the block's shell, or "".
func folder(ctx context.Context, c Caller, sid, block string) (string, error) {
	var p struct {
		Foreground *rexapi.Process `json:"foreground"`
		Child      *rexapi.Process `json:"child"`
	}
	err := c.Call(ctx, rexapi.TerminalCreator+".process",
		map[string]any{"session_id": sid, "block_id": block, "args": map[string]any{}}, &p)
	var refused *rexapi.Error
	if err != nil && !errors.As(err, &refused) { // a block that is no terminal refuses
		return "", err
	}
	for _, p := range []*rexapi.Process{p.Foreground, p.Child} {
		if p != nil && p.Cwd != "" {
			return p.Cwd, nil
		}
	}
	return "", nil
}

// Restore creates a session from s, with a new shell in each pane, and attaches
// to it. The server gives it a label, and starts a shell in the home folder if its
// folder is gone.
func Restore(ctx context.Context, c Caller, s *Saved, theme map[string]any) (string, *rexapi.View, error) {
	if len(s.Windows) == 0 {
		return "", nil, errors.New("the save has no windows")
	}
	var windows []any
	for _, w := range s.Windows {
		first := w.Layout
		if first == nil && len(w.Floating) > 0 {
			first = w.Floating[0].Layout.first() // finish makes it float
		}
		req := map[string]any{"layout": first.layout(theme)}
		if w.Label != "" {
			req["window_label"] = w.Label
		}
		windows = append(windows, req)
	}
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			WindowID string   `json:"window_id"`
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := c.Call(ctx, "session.create", map[string]any{"initial_windows": windows}, &created); err != nil {
		return "", nil, err
	}
	sid := created.SessionID
	v := &rexapi.View{}
	err := func() error {
		if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
			return err
		}
		if len(created.InitialWindows) != len(s.Windows) {
			return errors.New("the server did not create all windows")
		}
		active := created.InitialWindows[0].WindowID
		for i, w := range created.InitialWindows {
			if s.Windows[i].Active {
				active = w.WindowID
			}
			if err := s.Windows[i].finish(ctx, c, sid, w.WindowID, w.BlockIDs, theme); err != nil {
				return err
			}
		}
		// The focus of a block also makes its window active.
		if err := c.Call(ctx, "session.focus_window", map[string]any{"session_id": sid, "window_id": active}, nil); err != nil {
			return err
		}
		return c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v)
	}()
	if err != nil {
		// Leave no half session, also if the time of ctx is over. But every client
		// sees it, and one that uses it can have started programs there.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var l struct {
			Clients []struct{} `json:"clients"`
		}
		if lerr := c.Call(ctx, "session.list_clients", map[string]any{"session_id": sid}, &l); lerr == nil && len(l.Clients) > 1 {
			_ = c.Call(ctx, "session.detach", map[string]any{"session_id": sid}, nil)
			return "", nil, fmt.Errorf("%w; the unfinished session stays, because another client uses it", err)
		}
		_ = c.Call(ctx, "session.destroy", map[string]any{"session_id": sid}, nil)
		return "", nil, err
	}
	return sid, v, nil
}

// finish adds the floating layers to the new window id, which has the tiled
// panes blocks, and sets its focus.
func (w *SavedWindow) finish(ctx context.Context, c Caller, sid, id string, blocks []string, theme map[string]any) error {
	focused := w.Layout.focused(blocks)
	var layers []string
	for i, l := range w.Floating {
		var made struct {
			LayerID  string   `json:"layer_id"`
			BlockIDs []string `json:"block_ids"`
		}
		if i == 0 && w.Layout == nil && len(blocks) == 1 {
			// A new window needs a tiled pane, so it has the first pane of this
			// layer. Float it, and then split it as the layer was.
			if err := c.Call(ctx, "session.float_block", map[string]any{"session_id": sid, "block_id": blocks[0],
				"bounds": l.Bounds}, &made); err != nil {
				return err
			}
			f, err := l.Layout.split(ctx, c, sid, blocks[0], theme)
			if err != nil {
				return err
			}
			if f != "" {
				focused = f
			}
			layers = append(layers, made.LayerID)
			continue
		}
		if err := c.Call(ctx, "session.new_layer", map[string]any{"session_id": sid, "window_id": id,
			"bounds": l.Bounds, "layout": l.Layout.layout(theme)}, &made); err != nil {
			return err
		}
		layers = append(layers, made.LayerID)
		if f := l.Layout.focused(made.BlockIDs); f != "" {
			focused = f
		}
	}
	if focused != "" {
		if err := c.Call(ctx, "session.focus_block", map[string]any{"session_id": sid, "block_id": focused}, nil); err != nil {
			return err
		}
	}
	for i, l := range w.Floating {
		if l.State == "" {
			continue
		}
		if err := c.Call(ctx, "session.set_layer_state", map[string]any{"session_id": sid,
			"layer_id": layers[i], "state": l.State}, nil); err != nil {
			return err
		}
	}
	return nil
}

// first is the first pane of the node, in layout order.
func (n *SavedNode) first() *SavedNode {
	for n != nil && n.Direction != "" {
		n = n.Before
	}
	return n
}

// split adds the other panes of the node to block, its first pane. It returns the
// block with the focus, or "".
func (n *SavedNode) split(ctx context.Context, c Caller, sid, block string, theme map[string]any) (focused string, err error) {
	for ; n != nil && n.Direction != ""; n = n.Before { // the outer split first
		var made struct {
			BlockIDs []string `json:"block_ids"`
		}
		if err := c.Call(ctx, "session.new_split", map[string]any{"session_id": sid, "anchor_id": block,
			"direction": n.Direction, "side": "after", "ratio": n.Ratio, "layout": n.After.layout(theme)}, &made); err != nil {
			return "", err
		}
		if f := n.After.focused(made.BlockIDs); f != "" {
			focused = f
		}
	}
	if n != nil && n.Focused {
		focused = block
	}
	return focused, nil
}

// layout is the node as session.create takes it.
func (n *SavedNode) layout(theme map[string]any) map[string]any {
	switch {
	case n == nil: // someone edited the file
		return NewShell("", theme)
	case n.Direction == "":
		return NewShell(n.Cwd, theme)
	}
	return map[string]any{"split": map[string]any{"direction": n.Direction, "ratio": n.Ratio,
		"before": n.Before.layout(theme), "after": n.After.layout(theme)}}
}

// focused returns the block with the focus, or "". blocks are those of the node,
// in layout order.
func (n *SavedNode) focused(blocks []string) string {
	for i, f := range n.focus() {
		if f && i < len(blocks) {
			return blocks[i]
		}
	}
	return ""
}

// focus reports for each pane, in layout order, whether it has the focus.
func (n *SavedNode) focus() []bool {
	switch {
	case n == nil:
		return []bool{false}
	case n.Direction == "":
		return []bool{n.Focused}
	}
	return append(n.Before.focus(), n.After.focus()...)
}
