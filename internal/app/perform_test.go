package app

import (
	"fmt"
	"os"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// Another client's client.perform runs a trex action and gets an answer
// at once; trex refuses what it cannot or must not do, without running it.
func TestPerformRequestsAreAnswered(t *testing.T) {
	me := os.Getuid()
	cases := []struct {
		name, action, session, block, kind string
		uid                                int
		modal                              bool
		want                               string // what trex sent
	}{
		{"runs", "pane.zoom", "", "", "peer", me, false, "session.zoom_block client.reply done"},
		{"focused block", "pane.zoom", "session:test", "left", "peer", me, false, "session.zoom_block client.reply done"},
		{"unknown action", "no.such", "", "", "peer", me, false, "client.reply not_supported"},
		{"other user", "pane.zoom", "", "", "peer", me + 1, false, "client.reply refused"},
		{"over the network", "pane.zoom", "", "", "tailscale", me, false, "client.reply refused"},
		{"other session", "pane.zoom", "session:other", "", "peer", me, false, "client.reply refused"},
		{"other block", "pane.zoom", "", "right", "peer", me, false, "client.reply refused"},
		{"question open", "pane.zoom", "", "", "peer", me, true, "client.reply refused"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), "left")
			if c.modal {
				a.confirm("Close?", func() {})
			}
			a.handleEvent(rexapi.Event{Type: "client_perform_requested", Payload: []byte(fmt.Sprintf(
				`{"call_id":"7","action":%q,"session_id":%q,"block_id":%q,"requester":{"client_id":"client:x","principal":{"kind":%q,"display":"x","uid":%d}}}`,
				c.action, c.session, c.block, c.kind, c.uid))})
			got := methods(*log)
			if n := len(*log); n > 0 && (*log)[n-1].method == "client.reply" {
				last := (*log)[n-1]
				if last.payload["call_id"] != "7" {
					t.Fatalf("reply for call %v", last.payload["call_id"])
				}
				if e, ok := last.payload["error"].(map[string]any); ok {
					got += " " + e["code"].(string)
				} else {
					got += " done"
				}
			}
			if got != c.want {
				t.Fatalf("sent %q, want %q", got, c.want)
			}
		})
	}
}
