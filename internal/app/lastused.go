package app

import (
	"context"
	"time"

	"github.com/zo-ll/trex/internal/rexapi"
)

// All clients of a session get its events, so each trex would send each
// notification. Only the trex that the user used last sends it: each one
// answers idleAction with the time since the user typed, pasted or clicked in
// it, and compares that with the answers of the others. Durations, not clock
// times, so the clocks of two machines need not agree.

// idleAction is what a trex asks another trex with client.perform. It is no
// action for the keys, so it is not in the table of actions.
const idleAction = "client.idle"

// idleMillis is the time since the user last used this trex, or -1 if never.
func (a *app) idleMillis() int64 {
	if a.usedAt.IsZero() {
		return -1
	}
	return time.Since(a.usedAt).Milliseconds()
}

// ifUsedLast runs f on the main loop if the user used this trex last of the
// trex clients on its session. A trex that does not answer does not count, so
// one that closed meanwhile cannot hold notifications back.
func (a *app) ifUsedLast(f func()) {
	if a.c == nil { // tests without a server: no other clients
		f()
		return
	}
	me, idle, sid := a.c.ClientID, a.idleMillis(), a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		others := otherIdle(ctx, c, me, sid)
		return func() {
			if usedLast(me, idle, others) {
				f()
			}
		}
	})
}

// otherIdle asks the other trex clients on session sid how long ago the user
// used them. A client that fails to answer is left out.
func otherIdle(ctx context.Context, c *rexapi.Control, me, sid string) map[string]int64 {
	var list struct {
		Clients []struct {
			ClientID string `json:"client_id"`
			Info     struct {
				Name string `json:"name"`
			} `json:"info"`
		} `json:"clients"`
	}
	if c.Call(ctx, "client.list", map[string]any{"session_id": sid}, &list) != nil {
		return nil
	}
	out := map[string]int64{}
	for _, cl := range list.Clients {
		if cl.ClientID == me || cl.Info.Name != "trex" {
			continue
		}
		var res struct {
			Result *int64 `json:"result"`
		}
		err := c.Call(ctx, "client.perform", map[string]any{"client_id": cl.ClientID, "action": idleAction,
			"session_id": sid, "timeout_ms": 1000}, &res)
		if err == nil && res.Result != nil {
			out[cl.ClientID] = *res.Result
		}
	}
	return out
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
