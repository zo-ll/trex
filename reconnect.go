package main

import (
	"context"
	"errors"
	"time"

	"github.com/zo-ll/trex/rexapi"
)

// connDone is the current connection's Done channel, or nil while a
// reconnect is running, so the main loop does not see it twice.
func (a *app) connDone() <-chan struct{} {
	if a.reconnecting {
		return nil
	}
	return a.c.Done
}

// reconnResult is a recovered connection, ready for the UI to take over.
type reconnResult struct {
	c    *rexapi.Control
	view *rexapi.View // nil when gone
	gone bool         // the session no longer exists
	// newClient: the server started a new client, which must claim its
	// panes again.
	newClient bool
}

// caller is the part of rexapi.Control that recoverSession needs.
type caller interface {
	Call(ctx context.Context, method string, payload, out any) error
}

// recoverSession makes a reconnected client usable again. A client that is
// not attached (attach is true) attaches to the session again. Every client then reads the view: the
// server can resume a client whose session was destroyed meanwhile, and only
// the view tells. gone reports a session that no longer exists; err is a
// failure worth another reconnect, such as the connection dropping again.
func recoverSession(ctx context.Context, c caller, sid string, attach bool) (v *rexapi.View, gone bool, err error) {
	notFound := func(err error) bool {
		var rerr *rexapi.Error
		return errors.As(err, &rerr) && rerr.Code == "session_not_found"
	}
	if attach {
		err := c.Call(ctx, "session.attach", map[string]any{"session_id": sid}, nil)
		if notFound(err) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
	v = &rexapi.View{}
	err = c.Call(ctx, "session.view", map[string]any{"session_id": sid}, v)
	if notFound(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, false, nil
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
			if c, err := dial(a.ctx, a.sock, token, false); err == nil {
				newClient = newClient || !c.Resumed
				ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
				v, gone, err := recoverSession(ctx, c, a.sid, newClient)
				cancel()
				if err == nil {
					select {
					case a.reconnCh <- reconnResult{c: c, view: v, gone: gone, newClient: newClient}:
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

// finishReconnect switches to a recovered connection.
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
	a.applyView(res.view)
}

// forgetPaneSizes makes the next relayout send every pane's size.
func (a *app) forgetPaneSizes() {
	for _, p := range a.panes {
		p.reqCols, p.reqRows = 0, 0
	}
}
