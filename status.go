package main

import (
	"context"
	"encoding/json"

	"github.com/zo-ll/trex/rexapi"
)

// blockInfo is what the status line shows of one block: the title that
// a program set, and the program status records that its programs
// reported, by record ID.
type blockInfo struct {
	title  string
	states map[string]string
}

func (a *app) block(id string) *blockInfo {
	b := a.blocks[id]
	if b == nil {
		b = &blockInfo{states: map[string]string{}}
		a.blocks[id] = b
	}
	return b
}

// handleStatusEvent applies a terminal's block event to the status line.
func (a *app) handleStatusEvent(be rexapi.BlockEvent) {
	switch be.Name {
	case "title_changed":
		var t rexapi.Title
		if json.Unmarshal(be.Payload, &t) != nil {
			return
		}
		a.block(be.BlockID).title = t.Title
	case "program_status_changed":
		var s rexapi.StatusChanged
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		a.block(be.BlockID).states[s.ID] = s.Record.State
	case "program_status_removed":
		var s rexapi.StatusRemoved
		if json.Unmarshal(be.Payload, &s) != nil {
			return
		}
		for _, id := range s.IDs {
			delete(a.block(be.BlockID).states, id)
		}
	default:
		return
	}
	a.dirty = true
}

// trackBlocks keeps status state for the blocks in view: it reads the
// state of each new block from the server, because events only report
// changes, and forgets blocks that left.
func (a *app) trackBlocks(inView map[string]bool) {
	for id := range a.blocks {
		if !inView[id] {
			delete(a.blocks, id)
		}
	}
	for id := range inView {
		if a.blocks[id] == nil {
			a.block(id)
			a.loadBlock(id)
		}
	}
}

// loadBlock reads a block's title and program status. A block that is
// not a terminal has neither, and the calls fail.
func (a *app) loadBlock(id string) {
	args := map[string]any{"session_id": a.sid, "block_id": id, "args": map[string]any{}}
	if a.sendHook != nil {
		a.sendHook(rexapi.TerminalCreator+".title", args)
		a.sendHook(rexapi.TerminalCreator+".program_status", args)
		return
	}
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var t rexapi.Title
		var s struct {
			Records []rexapi.StatusRecord `json:"records"`
		}
		terr := c.Call(ctx, rexapi.TerminalCreator+".title", args, &t)
		serr := c.Call(ctx, rexapi.TerminalCreator+".program_status", args, &s)
		return func() {
			b := a.blocks[id]
			if sid != a.sid || b == nil {
				return
			}
			if terr == nil {
				b.title = t.Title
			}
			if serr == nil {
				for _, r := range s.Records {
					b.states[r.ID] = r.State
				}
			}
			a.dirty = true
		}
	})
}

// programState returns the most urgent program status in window w:
// blocked (a program waits for the user), then working, or "".
func (a *app) programState(w *rexapi.Window) string {
	state := ""
	for _, l := range w.Layers {
		for _, lf := range l.Layout.Leaves() {
			if b := a.blocks[lf.BlockID]; b != nil {
				for _, s := range b.states {
					switch s {
					case "blocked":
						return s
					case "working":
						state = s
					}
				}
			}
		}
	}
	return state
}

// mark is a marker after a window's label on the status line.
type mark struct{ text, sgr string }

func (a *app) windowMarks(w *rexapi.Window) []mark {
	switch a.programState(w) {
	case "blocked":
		return []mark{{"?", "\x1b[1;31m"}}
	case "working":
		return []mark{{"…", "\x1b[36m"}}
	}
	return nil
}
