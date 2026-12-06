package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/zo-ll/trex/rexapi"
)

// sessionServer has sessions, in order; each maps to its number of windows,
// or to -1 if an attach fails.
type sessionServer struct {
	ids      []string
	windows  map[string]int
	attached []string
}

func (s *sessionServer) Call(_ context.Context, method string, payload, out any) error {
	var res any
	switch method {
	case "session.list":
		var list []map[string]any
		for _, id := range s.ids {
			list = append(list, map[string]any{"session_id": id})
		}
		res = map[string]any{"sessions": list}
	case "session.attach":
		id := payload.(map[string]any)["session_id"].(string)
		if s.windows[id] < 0 {
			return errors.New("session_not_found")
		}
		s.attached = append(s.attached, id)
		res = map[string]any{"view": rexapi.View{SessionID: id, Windows: make([]rexapi.Window, s.windows[id])}}
	case "session.detach":
		s.attached = s.attached[:len(s.attached)-1]
		return nil
	}
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func TestNextSession(t *testing.T) {
	windows := map[string]int{"old": 1, "closed": -1, "empty": 0, "b": 1, "c": 1}
	for _, c := range []struct {
		ids  []string
		want string
	}{
		{[]string{"old", "closed", "empty", "b", "c"}, "b"},
		{[]string{"c", "old"}, "c"},
		{[]string{"old", "closed", "empty"}, ""},
		{nil, ""},
	} {
		s := &sessionServer{ids: c.ids, windows: windows}
		got, v := nextSession(context.Background(), s, "old")
		if got != c.want || (v != nil) != (c.want != "") {
			t.Errorf("%v: got %q, view %v; want %q", c.ids, got, v, c.want)
		}
		var attached []string
		if c.want != "" {
			attached = []string{c.want}
		}
		if len(s.attached)+len(attached) > 0 && !reflect.DeepEqual(s.attached, attached) {
			t.Errorf("%v: attached to %v, want %v", c.ids, s.attached, attached)
		}
	}
}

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
