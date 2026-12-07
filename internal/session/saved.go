package session

import (
	"context"
	"errors"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Saved is what a saved session has: its windows, with their tiled panes and
// the folders of these. It has no programs and no floating panes.
type Saved struct {
	Windows []SavedWindow `json:"windows"`
}

// SavedWindow is a window of a saved session. Label is empty for an automatic
// name.
type SavedWindow struct {
	Label  string     `json:"label,omitempty"`
	Active bool       `json:"active,omitempty"`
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
		if len(w.Tiled().Leaves()) == 0 {
			continue // it has only floating panes
		}
		n, err := saveNode(ctx, c, sid, w.Tiled(), w.FocusedBlockID)
		if err != nil {
			return "", nil, err
		}
		sw := SavedWindow{Active: w.WindowID == v.ActiveWindowID, Layout: n}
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
// to it. The server starts a shell in the home folder if its folder is gone.
func Restore(ctx context.Context, c Caller, label string, s *Saved, theme map[string]any) (string, *rexapi.View, error) {
	if len(s.Windows) == 0 {
		return "", nil, errors.New("the save has no windows")
	}
	var windows []any
	for _, w := range s.Windows {
		req := map[string]any{"layout": w.Layout.layout(theme)}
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
	req := map[string]any{"initial_windows": windows}
	if label != "" {
		req["label"] = label
	}
	if err := c.Call(ctx, "session.create", req, &created); err != nil {
		return "", nil, err
	}
	sid := created.SessionID
	if err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil); err != nil {
		return "", nil, err
	}
	// The focus of a block also makes its window active, so the active window
	// comes last. A wrong focus is not worth an error.
	active := ""
	for i, w := range created.InitialWindows {
		if i >= len(s.Windows) {
			break
		}
		if s.Windows[i].Active {
			active = w.WindowID
		}
		for j, focused := range s.Windows[i].Layout.focus() {
			if focused && j < len(w.BlockIDs) {
				_ = c.Call(ctx, "session.focus_block", map[string]any{"session_id": sid, "block_id": w.BlockIDs[j]}, nil)
			}
		}
	}
	if active != "" {
		_ = c.Call(ctx, "session.focus_window", map[string]any{"session_id": sid, "window_id": active}, nil)
	}
	v := &rexapi.View{}
	if err := c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v); err != nil {
		return "", nil, err
	}
	return sid, v, nil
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
