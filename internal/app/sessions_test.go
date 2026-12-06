package app

import (
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

func TestLeaveEndedSession(t *testing.T) {
	view := func(id string) *rexapi.View {
		return &rexapi.View{SessionID: id, Windows: []rexapi.Window{{WindowID: "w"}}}
	}
	t.Run("enters the next session", func(t *testing.T) {
		a, _ := testApp(t, twoPanes(), "left")
		a.leaveEnded(a.sid, "session closed", "b", view("b"))
		if a.quit != "" || a.sid != "b" || a.view.SessionID != "b" {
			t.Fatalf("quit %q, session %q", a.quit, a.sid)
		}
	})
	t.Run("quits with no other session", func(t *testing.T) {
		a, _ := testApp(t, twoPanes(), "left")
		a.leaveEnded(a.sid, "session closed", "", nil)
		if a.quit != "session closed" {
			t.Fatalf("quit %q", a.quit)
		}
	})
	t.Run("keeps the user's own switch", func(t *testing.T) {
		a, log := testApp(t, twoPanes(), "left")
		old := a.sid
		a.enterSession("c", view("c"))
		*log = nil
		a.leaveEnded(old, "session closed", "b", view("b"))
		if a.quit != "" || a.sid != "c" {
			t.Fatalf("quit %q, session %q", a.quit, a.sid)
		}
		if len(*log) != 1 || (*log)[0].method != "session.detach" || (*log)[0].payload["session_id"] != "b" {
			t.Fatalf("sent %v, want a detach from b", *log)
		}
	})
}
