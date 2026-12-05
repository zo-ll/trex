package main

import (
	"fmt"
	"os"
	"testing"

	"github.com/zo-ll/trex/rexapi"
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

// A question from a config action gets not_supported at once, so the
// action, and the keys held behind it, do not wait for it.
func TestPromptRequestsAreRefused(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.handleEvent(rexapi.Event{Type: "client_prompt_requested", Payload: []byte(
		`{"call_id":"9","action":"ask","prompt":{"kind":"input","title":"Branch"},"timeout_ms":30000}`)})
	if len(*log) != 1 || (*log)[0].method != "client.reply" || (*log)[0].payload["call_id"] != "9" {
		t.Fatalf("sent %v, want one client.reply", *log)
	}
	if e, _ := (*log)[0].payload["error"].(map[string]any); e["code"] != "not_supported" {
		t.Fatalf("reply %v, want not_supported", (*log)[0].payload)
	}
}
