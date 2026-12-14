package app

import (
	"context"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// windowName is the name to show for window w of the shown session. A shell has
// the name of its folder: that tells more windows apart. In the home folder it
// keeps its own name, because ~ says less.
func (a *app) windowName(w *rexapi.Window) string {
	s := a.shownState()
	if w.AutoNamed() {
		if b := s.blocks[w.FocusedBlockID]; b != nil && shells[b.program] {
			if folder := folderName(b.cwd); folder != "" {
				return folder
			}
		}
	}
	return s.windowName(w)
}

// windowName is the name of window w of the session: the label that
// the user gave it, or else the program in the foreground of its focused pane,
// if trex knows it.
func (s *sessionState) windowName(w *rexapi.Window) string {
	if w.AutoNamed() {
		if b := s.blocks[w.FocusedBlockID]; b != nil && b.program != "" {
			return b.program
		}
	}
	if w.Label == "" {
		return "win"
	}
	return w.Label
}

var shells = map[string]bool{"bash": true, "zsh": true, "fish": true, "sh": true, "dash": true, "ksh": true, "nu": true}

// folderName is the short name of a folder, or "" for the home folder.
func folderName(dir string) string {
	if dir == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && path.Clean(dir) == path.Clean(home) {
		return ""
	}
	return plain(path.Base(dir), 24)
}

// newShell is the layout node for a new shell. It starts in the folder of the
// focused pane, with the colors of the host terminal.
func (a *app) newShell() map[string]any {
	cwd := ""
	if b := a.shownState().blocks[a.focusedBlock()]; b != nil {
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
	b := a.shownState().blocks[id]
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
	if p.Cwd != "" && p.Cwd != b.cwd {
		b.cwd = p.Cwd
		a.dirty = true // it can be the name of a window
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

// plain returns at most limit characters of s, on one line, without characters
// that do not show or change the direction of the text.
func plain(s string, limit int) string {
	const joiner = 0x200d // in emoji
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case r == unicode.ReplacementChar || unicode.Is(unicode.C, r) && r != joiner:
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit-1]) + "…"
	}
	return s
}
