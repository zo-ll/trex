package session

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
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
		got, v, _ := Next(context.Background(), s, "old")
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

// A detach from an empty session would end the pane that an undo brings back.
func TestNextSessionKeepsAttached(t *testing.T) {
	s := &sessionServer{ids: []string{"old", "empty", "b"}, windows: map[string]int{"old": 1, "empty": 0, "b": 1}}
	if got, _, _ := Next(context.Background(), s, "old", "empty"); got != "b" || !reflect.DeepEqual(s.attached, []string{"empty", "b"}) {
		t.Errorf("got %q, attached to %v", got, s.attached)
	}
}
