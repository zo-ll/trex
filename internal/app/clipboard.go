package app

import (
	"context"
	"encoding/json"

	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
)

// clipboardWritten passes a program's copy (OSC 52 in a pane) on to the
// host terminal's clipboard. A large copy comes without its text, which is
// then read in parts off the main loop.
func (a *app) clipboardWritten(be rexapi.BlockEvent) {
	var cb rexapi.Clipboard
	if json.Unmarshal(be.Payload, &cb) != nil {
		return
	}
	if cb.Text != nil {
		a.copyToHost(*cb.Text)
		return
	}
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		text, err := c.ReadClipboard(ctx, sid, be.BlockID, cb.ID)
		return func() {
			if err != nil { // Rex keeps no copy of a block that closed
				a.status("a program's copy was lost: " + err.Error())
				return
			}
			a.copyToHost(text)
		}
	})
}

func (a *app) copyToHost(text string) {
	term.SetClipboard(a.out, text)
}
