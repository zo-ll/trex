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
