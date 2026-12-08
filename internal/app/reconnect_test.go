package app

import (
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// The UI loop only switches to a recovered connection; a gone session
// ends trex with a clear reason.
func TestFinishReconnectQuitsWhenSessionGone(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.reconnecting = true
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, gone: true})
	if a.quit != "session closed while disconnected" {
		t.Fatalf("quit = %q", a.quit)
	}
	if a.reconnecting {
		t.Fatal("still reconnecting")
	}
}

// The pane of trex came to the session during the outage: trex must not show
// that view, not even once, because no newer one may come.
func TestFinishReconnectDoesNotShowItself(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.ended = a.sid // trex looks for another session already, so it asks no server
	old := a.view
	v := *old
	a.finishReconnect(reconnResult{c: &rexapi.Control{}, view: &v, self: true})
	if a.view != old {
		t.Fatal("trex shows its own pane")
	}
}
