package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Saved is what a saved session has: its windows, with their panes, the
// folders of these, and the programs that Rex can start again.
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
	Zoomed  bool   `json:"zoomed,omitempty"` // it fills its window
	// Program is the program that the pane ran, or nil.
	Program *SavedProgram `json:"program,omitempty"`

	Direction string     `json:"direction,omitempty"`
	Ratio     float64    `json:"ratio,omitempty"`
	Before    *SavedNode `json:"before,omitempty"`
	After     *SavedNode `json:"after,omitempty"`
}

// SavedProgram is a program that a restore types into the new shell of its pane.
// It comes from the resume record that Rex chose for the pane (OSC 7577). Command
// and Env can hold secrets, such as a token in a flag: do not log them.
type SavedProgram struct {
	Name    string   `json:"name"` // to show to the user
	Command []string `json:"command"`
	Env     []string `json:"env,omitempty"` // NAME=value; only for a trusted program
	// Trusted is true if a trust rule of Rex named the program at the save.
	// A restore asks the user before it starts a program that is not trusted.
	Trusted bool `json:"trusted,omitempty"`
}

// Untrusted returns the names of the programs that are not trusted, each once.
// A program that a restore cannot type is not in it.
func (s *Saved) Untrusted() []string {
	return s.names(func(p *SavedProgram) bool { return !p.Trusted && p.typable() })
}

// Untypable returns the names of the programs that a restore cannot type, each
// once. Their panes get only a shell.
func (s *Saved) Untypable() []string {
	return s.names(func(p *SavedProgram) bool { return !p.typable() })
}

func (s *Saved) names(is func(*SavedProgram) bool) []string {
	var names []string
	s.each(func(n *SavedNode) {
		if p := n.Program; p != nil && is(p) && !slices.Contains(names, p.Name) {
			names = append(names, p.Name)
		}
	})
	return names
}

// typable reports whether a restore can type the program. The line editor of
// the shell reads a control character, such as a tab, delete or ctrl+c, before
// the shell reads the quotes, and no quote protects it in every shell. A newline
// in quotes is safe: the shell reads the next line as part of the word.
func (p *SavedProgram) typable() bool {
	if len(p.Command) == 0 {
		return false
	}
	for _, w := range slices.Concat(p.Command, p.Env) {
		if strings.ContainsFunc(w, func(r rune) bool { return r < 0x20 && r != '\n' || r == 0x7f }) {
			return false
		}
	}
	return true
}

// WithoutUntrusted returns a copy of s without the programs that are not trusted.
func (s *Saved) WithoutUntrusted() Saved {
	c := Saved{Windows: slices.Clone(s.Windows)}
	for i := range c.Windows {
		w := &c.Windows[i]
		w.Layout = w.Layout.withoutUntrusted()
		w.Floating = slices.Clone(w.Floating)
		for j := range w.Floating {
			w.Floating[j].Layout = w.Floating[j].Layout.withoutUntrusted()
		}
	}
	return c
}

func (n *SavedNode) withoutUntrusted() *SavedNode {
	if n == nil {
		return nil
	}
	c := *n
	if c.Program != nil && !c.Program.Trusted {
		c.Program = nil
	}
	c.Before, c.After = n.Before.withoutUntrusted(), n.After.withoutUntrusted()
	return &c
}

// each runs f for each pane of s.
func (s *Saved) each(f func(*SavedNode)) {
	for _, w := range s.Windows {
		for _, p := range w.Layout.panes() {
			if p != nil {
				f(p)
			}
		}
		for _, l := range w.Floating {
			for _, p := range l.Layout.panes() {
				if p != nil {
					f(p)
				}
			}
		}
	}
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
			// A window has two zooms: one for its layout, and one for its floating
			// layers. Both can be on at once.
			zoomed := w.ZoomedBlockID
			if l.Kind == "tiled" {
				zoomed = w.TiledZoomedBlockID
			}
			n, err := saveNode(ctx, c, sid, l.Layout, w.FocusedBlockID, zoomed)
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

func saveNode(ctx context.Context, c Caller, sid string, n *rexapi.Node, focused, zoomed string) (*SavedNode, error) {
	if n.Split == nil {
		cwd, err := folder(ctx, c, sid, n.BlockID)
		if err != nil {
			return nil, err
		}
		p, pcwd, err := program(ctx, c, sid, n.BlockID)
		if pcwd != "" {
			cwd = pcwd
		}
		return &SavedNode{Cwd: cwd, Focused: n.BlockID == focused, Zoomed: n.BlockID == zoomed, Program: p}, err
	}
	before, err := saveNode(ctx, c, sid, n.Split.Before, focused, zoomed)
	if err != nil {
		return nil, err
	}
	after, err := saveNode(ctx, c, sid, n.Split.After, focused, zoomed)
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

// program returns the program of the resume record that Rex chose for a block,
// and the folder to start it in. Both are empty if there is no such record.
func program(ctx context.Context, c Caller, sid, block string) (*SavedProgram, string, error) {
	var r struct {
		Records []struct {
			Program string   `json:"program"`
			Cwd     string   `json:"cwd"`
			Chosen  bool     `json:"chosen"`
			Trusted bool     `json:"trusted"`
			Command []string `json:"command"`
			Env     []string `json:"env"`
		} `json:"records"`
	}
	err := c.Call(ctx, rexapi.TerminalCreator+".program_resume_records",
		map[string]any{"session_id": sid, "block_id": block, "args": map[string]any{}}, &r)
	var refused *rexapi.Error
	if err != nil && !errors.As(err, &refused) { // a block that is no terminal, or an older server
		return nil, "", err
	}
	for _, rec := range r.Records {
		if rec.Chosen && len(rec.Command) > 0 {
			p := &SavedProgram{Name: rec.Program, Command: rec.Command, Trusted: rec.Trusted}
			if rec.Trusted {
				p.Env = rec.Env
			}
			return p, rec.Cwd, nil
		}
	}
	return nil, "", nil
}

// Line is the command line that starts the program in a shell. It works in POSIX
// shells and in fish.
func (p *SavedProgram) Line() string {
	var words []string
	if len(p.Env) > 0 {
		words = append(words, "env")
		for _, e := range p.Env {
			words = append(words, quote(e))
		}
	}
	for _, w := range p.Command {
		words = append(words, quote(w))
	}
	return strings.Join(words, " ")
}

// quote makes s one word in a POSIX shell and in fish. The two shells read a
// backslash in single quotes differently, so a quote and a backslash go outside
// the single quotes, each after a backslash.
func quote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:,+@", r))
	}) < 0 {
		return s
	}
	var b strings.Builder
	open := false
	for _, r := range s {
		if r == '\'' || r == '\\' {
			if open {
				b.WriteByte('\'')
				open = false
			}
			b.WriteByte('\\')
			b.WriteRune(r)
			continue
		}
		if !open {
			b.WriteByte('\'')
			open = true
		}
		b.WriteRune(r)
	}
	if open {
		b.WriteByte('\'')
	}
	return b.String()
}

// Restore creates a session from s, with a new shell in each pane, which starts
// the program of the pane, and attaches
// to it. The server gives it a label, and starts a shell in the home folder if its
// folder is gone. After an error, a session that it created stays.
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
		// The unfinished session stays. Every client sees it, and one that used it
		// can have left programs there. Name it, also if the time of ctx is over.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		name := sid
		if c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v) == nil {
			name = v.Label
		}
		return "", nil, fmt.Errorf("%s stays unfinished: %w", name, err) // the name first, for a narrow terminal
	}
	return sid, v, nil
}

// finish adds the floating layers to the new window id, which has the tiled
// panes blocks, and sets its focus.
func (w *SavedWindow) finish(ctx context.Context, c Caller, sid, id string, blocks []string, theme map[string]any) error {
	// tiledZoom is the zoom of the layout, and floatZoom that of the floating layers.
	focused, tiledZoom, floatZoom := w.Layout.pick(blocks, isFocused), w.Layout.pick(blocks, isZoomed), ""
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
			f, z, err := l.Layout.split(ctx, c, sid, blocks[0], theme)
			if err != nil {
				return err
			}
			if f != "" {
				focused = f
			}
			if z != "" {
				floatZoom = z
			}
			layers = append(layers, made.LayerID)
			continue
		}
		if err := c.Call(ctx, "session.new_layer", map[string]any{"session_id": sid, "window_id": id,
			"bounds": l.Bounds, "layout": l.Layout.layout(theme)}, &made); err != nil {
			return err
		}
		layers = append(layers, made.LayerID)
		if f := l.Layout.pick(made.BlockIDs, isFocused); f != "" {
			focused = f
		}
		if z := l.Layout.pick(made.BlockIDs, isZoomed); z != "" {
			floatZoom = z
		}
	}
	// A zoom gives the block the focus. The zoom of the layout stays while a
	// floating layer has the focus, but the zoom of a floating layer ends when
	// the focus moves. So the order is: the zoom of the layout, then the focus,
	// then the zoom of a floating layer.
	zoom := func(block string) error {
		return c.Call(ctx, "session.zoom_block", map[string]any{"session_id": sid, "block_id": block, "zoom": true}, nil)
	}
	if tiledZoom != "" {
		if err := zoom(tiledZoom); err != nil {
			return err
		}
	}
	if focused != "" && focused != tiledZoom && focused != floatZoom {
		if err := c.Call(ctx, "session.focus_block", map[string]any{"session_id": sid, "block_id": focused}, nil); err != nil {
			return err
		}
	}
	if floatZoom != "" {
		if err := zoom(floatZoom); err != nil {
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
// block with the focus and the zoomed block, or "".
func (n *SavedNode) split(ctx context.Context, c Caller, sid, block string, theme map[string]any) (focused, zoomed string, err error) {
	for ; n != nil && n.Direction != ""; n = n.Before { // the outer split first
		var made struct {
			BlockIDs []string `json:"block_ids"`
		}
		if err := c.Call(ctx, "session.new_split", map[string]any{"session_id": sid, "anchor_id": block,
			"direction": n.Direction, "side": "after", "ratio": n.Ratio, "layout": n.After.layout(theme)}, &made); err != nil {
			return "", "", err
		}
		if f := n.After.pick(made.BlockIDs, isFocused); f != "" {
			focused = f
		}
		if z := n.After.pick(made.BlockIDs, isZoomed); z != "" {
			zoomed = z
		}
	}
	if n != nil && n.Focused {
		focused = block
	}
	if n != nil && n.Zoomed {
		zoomed = block
	}
	return focused, zoomed, nil
}

// layout is the node as session.create takes it.
func (n *SavedNode) layout(theme map[string]any) map[string]any {
	switch {
	case n == nil: // someone edited the file
		return NewShell("", theme)
	case n.Direction == "":
		shell := NewShell(n.Cwd, theme)
		if n.Program != nil && n.Program.typable() {
			// Typed into the shell, the program gets the startup files of the shell,
			// and the pane stays when it ends.
			shell["block"].(map[string]any)["options"].(map[string]any)["initial_input"] = n.Program.Line() + "\n"
		}
		return shell
	}
	return map[string]any{"split": map[string]any{"direction": n.Direction, "ratio": n.Ratio,
		"before": n.Before.layout(theme), "after": n.After.layout(theme)}}
}

func isFocused(n *SavedNode) bool { return n.Focused }
func isZoomed(n *SavedNode) bool  { return n.Zoomed }

// pick returns the block of the first pane for which is is true, or "". blocks
// are those of the node, in layout order.
func (n *SavedNode) pick(blocks []string, is func(*SavedNode) bool) string {
	for i, p := range n.panes() {
		if p != nil && is(p) && i < len(blocks) {
			return blocks[i]
		}
	}
	return ""
}

// panes returns the panes of the node in layout order. A pane is nil where
// someone removed it from the file.
func (n *SavedNode) panes() []*SavedNode {
	switch {
	case n == nil:
		return []*SavedNode{nil}
	case n.Direction == "":
		return []*SavedNode{n}
	}
	return append(n.Before.panes(), n.After.panes()...)
}
