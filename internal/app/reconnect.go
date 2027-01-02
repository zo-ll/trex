package app

import (
	"context"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// connDone is the current connection's Done channel, or nil while a
// reconnect is running, so the main loop does not see it twice.
func (a *app) connDone() <-chan struct{} {
	if a.reconnecting {
		return nil
	}
	return a.c.Done
}

type reconnResult struct {
	c    *rexapi.Control
	view *rexapi.View // nil when gone
	gone bool         // the session no longer exists
	self bool         // the session has the pane of trex by now
	// newClient: the server started a new client, which must claim its
	// panes again.
	newClient bool
}

// startReconnect dials again with the reconnect token, so the server can
// continue this client with its attachment, and recovers the session, until
// that works or trex quits. All of it runs here, off the UI loop, so the
// user can still detach and the screen still redraws while it waits. It
// does not start the server: someone may have stopped it on purpose.
func (a *app) startReconnect() {
	a.beginOutage()
	token := a.c.Token
	a.reconnWG.Add(1)
	go func() {
		defer a.reconnWG.Done()
		wait := 250 * time.Millisecond
		// newClient: an earlier try got a new client from the server. A
		// later try may resume that client, which is still not attached.
		newClient := false
		for {
			if c, err := session.Dial(a.ctx, a.sock, token, false); err == nil {
				c.SetFilter(hasRoutes)
				newClient = newClient || !c.Resumed
				ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
				v, gone, err := session.Recover(ctx, c, a.sid, newClient)
				self := err == nil && !gone && session.HasSelf(ctx, c, a.sid, v)
				cancel()
				if err == nil {
					select {
					case a.reconnCh <- reconnResult{c: c, view: v, gone: gone, self: self, newClient: newClient}:
					case <-a.ctx.Done(): // trex is quitting
						c.Close()
					}
					return
				}
				if a.ctx.Err() != nil { // trex is quitting: end the client
					c.Close()
					return
				}
				// Recovery failed: the connection dropped, or an answer did
				// not come in time. Drop the connection without a close
				// frame, which would end the client, and continue the
				// client on a new connection with its newest token.
				token = c.Token
				c.Drop()
			}
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, 5*time.Second)
		}
	}()
}

func (a *app) finishReconnect(res reconnResult) {
	a.cmu.Lock()
	a.c = res.c
	a.cmu.Unlock()
	a.reconnecting = false
	a.dirty = true
	if res.gone {
		a.quit = "session closed while disconnected"
		return
	}
	if res.newClient {
		a.owned = map[string]bool{} // claim panes again for the new client
	}
	// Sizes sent while the connection was down were lost, even when the
	// server resumed this client, so send every pane size again.
	a.forgetPaneSizes()
	a.sendOwed()
	a.lost, a.refreshing = false, false // all of it comes now
	a.forgetStatus()
	a.refreshOthers()
	a.findInPane() // the server may have restarted
	a.themed = map[string]bool{}
	a.splitting, a.changed = 0, 0
	clear(a.manualSplits)
	a.manualSplitLoose = 0
	if res.self {
		a.sessionEnded(session.ErrSelf.Error()) // go to another one
	} else {
		a.applyView(res.view)
	}
	a.tellFocus()  // a change during the outage was lost
	a.loadKeymap() // the server may have restarted with another config file
}

// forgetStatus makes trex read the program status of all sessions again, because
// events were lost: that of the shown session with its next view, and that of
// the others with refreshOthers.
func (a *app) forgetStatus() {
	for _, b := range a.shownState().blocks {
		b.inView = false
	}
	for _, s := range a.sessions {
		s.loaded = false
	}
	a.relayLost()
}

func (a *app) forgetPaneSizes() {
	for _, p := range a.panes {
		p.ReqCols, p.ReqRows = 0, 0
	}
}
