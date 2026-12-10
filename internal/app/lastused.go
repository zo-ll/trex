package app

import (
	"context"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// Each trex gets the events of all sessions, so each trex would send each
// notification. Only the trex on the server that the user used last sends it:
// each one answers idleAction with the time since the user typed, pasted or
// clicked in it, and compares that with the answers of the others. Durations,
// not clock times, so the clocks of two machines need not agree.
//
// A trex that runs in a pane of the same server writes its notifications into
// that pane, where the trex that shows the pane takes them for its own output
// in sight. So it refuses the requests, and it sends only when no other trex
// answers.
//
// The request names the session of the notification. A trex that notifies only
// for its own session (TREX_NOTIFY_OTHER_SESSIONS=0) refuses a request for
// another session, so it does not count there: else it could win, and send
// nothing.

// idleAction is what a trex asks another trex with client.perform. It is no
// action for the keys, so it is not in the table of actions.
const idleAction = "client.idle"

// serverIdleAction has the same answer as idleAction, but only a trex that
// notifies for the panes of all sessions declares it. An older trex elects only
// among the clients of its own session, so it sends the notifications of that
// session whatever the others do. When one shows a session, the other trex
// clients must not notify for it.
const serverIdleAction = "client.server_idle"

// answerIdle answers an election request for session r.SessionID. An older
// trex that shows that session sends its notifications itself and does not
// know of the others. So when one shows it, this trex leaves the election to
// it: it refuses, and ifUsedLast does not send.
func (a *app) answerIdle(r rexapi.PerformRequest) {
	me, idle, sid, call := a.c.ClientID, a.idleMillis(), r.SessionID, r.CallID
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		_, older := trexShows(ctx, c, me, sid)
		return func() {
			if older {
				a.reply(call, "refused", "an older trex shows the session and notifies for it")
				return
			}
			a.replyResult(call, idle)
		}
	})
}

// findInPane finds out whether trex runs in a pane of its server.
func (a *app) findInPane() {
	if a.c == nil || a.c.Done == nil { // tests without a server
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		in := session.InPane(ctx, c)
		return func() { a.inPane = in }
	})
}

// idleMillis is the time since the user last used this trex, or -1 if never.
func (a *app) idleMillis() int64 {
	if a.usedAt.IsZero() {
		return -1
	}
	return time.Since(a.usedAt).Milliseconds()
}

// ifUsedLast runs f on the main loop if the user used this trex last of the
// trex clients on the server that notify for session sid. A trex that does not
// answer does not count, so one that closed meanwhile cannot hold
// notifications back.
func (a *app) ifUsedLast(sid string, f func()) {
	if a.c == nil { // tests without a server: no other clients
		f()
		return
	}
	me, idle := a.c.ClientID, a.idleMillis()
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		others := otherIdle(ctx, c, me, sid)
		_, older := trexShows(ctx, c, me, sid)
		return func() {
			if older { // see answerIdle
				return
			}
			if a.inPane {
				if len(others) == 0 {
					f()
				}
				return
			}
			if usedLast(me, idle, others) {
				f()
			}
		}
	})
}

// otherIdle asks the other trex clients on the server how long ago the user
// used them, for a notification of session sid. A client that fails to answer
// or refuses is left out.
func otherIdle(ctx context.Context, c *rexapi.Control, me, sid string) map[string]int64 {
	out := map[string]int64{}
	for _, id := range otherTrex(ctx, c, me, map[string]any{}) {
		var res struct {
			Result *int64 `json:"result"`
		}
		err := c.Call(ctx, "client.perform", map[string]any{"client_id": id, "action": idleAction,
			"session_id": sid, "timeout_ms": 1000}, &res)
		if err == nil && res.Result != nil {
			out[id] = *res.Result
		}
	}
	return out
}

// otherTrex lists the trex clients other than client me that client.list
// gives with the arguments args.
func otherTrex(ctx context.Context, c *rexapi.Control, me string, args map[string]any) []string {
	var list struct {
		Clients []struct {
			ClientID string `json:"client_id"`
			Info     struct {
				Name string `json:"name"`
			} `json:"info"`
		} `json:"clients"`
	}
	if c.Call(ctx, "client.list", args, &list) != nil {
		return nil
	}
	var ids []string
	for _, cl := range list.Clients {
		if cl.ClientID != me && cl.Info.Name == "trex" {
			ids = append(ids, cl.ClientID)
		}
	}
	return ids
}

// usedLast reports whether client me, idle for idle milliseconds, is the one that
// the user used last. -1 means never used. If none was used, or two equally
// recently, the lowest client ID wins, so that exactly one decides to notify.
func usedLast(me string, idle int64, others map[string]int64) bool {
	rank := func(ms int64) int64 {
		if ms < 0 {
			return 1 << 62
		}
		return ms
	}
	for id, ms := range others {
		if rank(ms) < rank(idle) || rank(ms) == rank(idle) && id < me {
			return false
		}
	}
	return true
}
