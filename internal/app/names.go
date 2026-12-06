package app

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// nameInterval is the time between two reads of a block's program.
const nameInterval = 500 * time.Millisecond

// nameReads is how many times trex reads a block's program after output.
// The first read can come after the shell echoed a command line but before
// it started the command, which may then write nothing.
const nameReads = 2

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

// readNames reads the program of each focused pane that names its window
// and that wrote output lately. Rex sends no event when the program in the
// foreground changes; an idle pane is not read.
func (a *app) readNames() {
	if a.reconnecting || a.view == nil {
		return
	}
	for i := range a.view.Windows {
		w := &a.view.Windows[i]
		b := a.blocks[w.FocusedBlockID]
		if !autoNamed(w) || b == nil || b.reads == 0 || b.reading {
			continue
		}
		b.reads--
		a.readProgram(w.FocusedBlockID, b)
	}
}

func (a *app) readProgram(id string, b *blockInfo) {
	const method = rexapi.TerminalCreator + ".process"
	args := map[string]any{"session_id": a.sid, "block_id": id, "args": map[string]any{}}
	if a.sendHook != nil {
		a.sendHook(method, args)
		return
	}
	b.reading = true
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var p struct {
			Foreground *rexapi.Process `json:"foreground"`
		}
		err := c.Call(ctx, method, args, &p)
		return func() {
			b.reading = false
			if err == nil && p.Foreground != nil {
				a.setProgram(b, programName(p.Foreground))
			}
		}
	})
}

func (a *app) setProgram(b *blockInfo, name string) {
	if name != "" && name != b.program {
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
