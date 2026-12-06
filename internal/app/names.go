package app

import (
	"context"
	"path"
	"strings"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// autoNamed reports whether window w has the label that Rex makes from its
// ID, such as "Window 89abcdef". The user did not name such a window.
func autoNamed(w *rexapi.Window) bool {
	id := w.WindowID
	return len(id) >= 8 && w.Label == "Window "+id[len(id)-8:]
}

// windowName is the name to show for window w: the label that the user
// gave it, or else the program in the foreground of its focused pane.
func (a *app) windowName(w *rexapi.Window) string {
	if autoNamed(w) {
		if b := a.blocks[w.FocusedBlockID]; b != nil && b.program != "" {
			return b.program
		}
	}
	if w.Label == "" {
		return "win"
	}
	return w.Label
}

// newShell is the layout node for a new shell. It starts in the folder of the
// focused pane, with the colors of the host terminal.
func (a *app) newShell() map[string]any {
	cwd := ""
	if b := a.blocks[a.focusedBlock()]; b != nil {
		cwd = b.cwd
	}
	return session.NewShell(cwd, a.theme)
}

// loadProcess reads the process in the foreground of a block that enters the
// view. After that, process_changed events report it.
func (a *app) loadProcess(id string) {
	const method = rexapi.TerminalCreator + ".process"
	args := map[string]any{"session_id": a.sid, "block_id": id, "args": map[string]any{}}
	if a.sendHook != nil {
		a.sendHook(method, args)
		return
	}
	b := a.blocks[id]
	n := b.processes
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var p rexapi.ProcessChanged
		err := c.Call(ctx, method, args, &p)
		return func() {
			if err == nil && n == b.processes { // else an event is newer
				a.setProcess(b, p.Foreground)
			}
		}
	})
}

// setProcess takes over the name and the folder of the process in the
// foreground. One that the server cannot read changes nothing.
func (a *app) setProcess(b *blockInfo, p *rexapi.Process) {
	b.processes++
	if p == nil {
		return
	}
	if p.Cwd != "" {
		b.cwd = p.Cwd
	}
	if name := programName(p); name != "" && name != b.program {
		b.program = name
		a.dirty = true
	}
}

// programName is the short name of a process: claude, or bash for the
// login shell -bash. Rex advises this order of the fields.
func programName(p *rexapi.Process) string {
	for _, s := range []string{p.Script, p.Argv0, p.Name} {
		if !strings.HasPrefix(s, "/") {
			// A program can write a whole title here: "nginx: master".
			s, _, _ = strings.Cut(strings.TrimSpace(s), " ")
			s = strings.TrimSuffix(strings.TrimPrefix(s, "-"), ":")
		}
		s = strings.Map(func(r rune) rune {
			if r < ' ' || r >= 0x7f && r < 0xa0 {
				return -1
			}
			return r
		}, s)
		if s != "" && s != "/" {
			return path.Base(s)
		}
	}
	return ""
}
