package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

// handleBlockEvent passes a program's copy (OSC 52 in a pane) on to the
// host terminal's clipboard. A large copy comes without its text, which is
// then read in parts off the main loop.
func (a *app) handleBlockEvent(payload json.RawMessage) {
	var be rexapi.BlockEvent
	var cb rexapi.Clipboard
	if json.Unmarshal(payload, &be) != nil || be.Creator != rexapi.TerminalCreator ||
		be.Name != "clipboard_written" || json.Unmarshal(be.Payload, &cb) != nil {
		return
	}
	if cb.Text != nil {
		a.copyToHost(*cb.Text)
		return
	}
	c, sid := a.c, a.sid
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		if text, err := c.ReadClipboard(ctx, sid, be.BlockID, cb.ID); err == nil {
			select {
			case a.clipCh <- text:
			case <-a.ctx.Done():
			}
		}
	}()
}

func (a *app) copyToHost(text string) {
	tide.SetClipboard(a.out, text)
}
