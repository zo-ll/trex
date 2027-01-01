package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zo-ll/trex/internal/rexapi"
)

// answerServer is a fake Rex server that answers each method with its result,
// or error, in answers, and counts the calls.
type answerServer struct {
	sync.Mutex
	answers map[string]string // "payload":... or "error":...
	calls   map[string]int
}

func (s *answerServer) start(t *testing.T) *rexapi.Control {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		ws.Read(ctx) // hello
		ws.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1"}`))
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var req struct{ ID, Method string }
			json.Unmarshal(b, &req)
			s.Lock()
			s.calls[req.Method]++
			answer := s.answers[req.Method]
			s.Unlock()
			if answer == "" {
				answer = `"payload":{}`
			}
			ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"type":"response","id":%q,%s}`, req.ID, answer))
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c, err := rexapi.Dial(context.Background(), sock, "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// lostApp is an app with such a server, and a func that runs its main loop
// until done.
func lostApp(t *testing.T, answers map[string]string) (*app, *[]sent, *answerServer, func(string, func() bool)) {
	a, log := testApp(t, twoPanes(), "left")
	s := &answerServer{answers: answers, calls: map[string]int{}}
	a.c = s.start(t)
	a.viewCh, a.laterCh = make(chan *rexapi.View, 4), make(chan func())
	return a, log, s, func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(5 * time.Second); !done(); {
			select {
			case v := <-a.viewCh:
				a.gotView(v)
			case f := <-a.laterCh:
				f()
			case <-deadline:
				t.Fatalf("%s: timeout", what)
			}
		}
	}
}

// After lost events, trex reads the view, the status of all sessions and the
// keymap again, once for many losses, and tries again if that fails.
func TestLostEventsRefresh(t *testing.T) {
	a, log, s, run := lostApp(t, map[string]string{
		"session.view": `"error":{"code":"timeout","message":"slow","status":504}`,
		"session.list": `"payload":{"sessions":[{"session_id":"session:test"}]}`,
	})
	a.applyView(a.view)
	a.session("session:gone").loaded = true // its session_destroyed is lost
	*log = nil
	a.refreshLost()
	if a.fetchIn || a.reading != nil {
		t.Fatal("trex reads the state, and no event is lost")
	}
	idle := func() bool { return !a.fetchIn && a.reading == nil }

	for range 50 {
		a.handleEvent(rexapi.Event{Type: rexapi.EventsLost})
		a.handleEvent(rexapi.Event{Type: "event_dropped", Payload: []byte(`{"event_type":"block_event"}`)})
	}
	a.refreshLost()
	run("a read that fails", idle)
	if !a.lost {
		t.Fatal("trex does not try again")
	}

	v := *a.view
	v.Label = "new" // and the revision that trex has: no event told of a newer one
	b, _ := json.Marshal(v)
	s.Lock()
	s.answers["session.view"] = `"payload":` + string(b)
	s.Unlock()
	a.refreshLost()
	run("the view", idle)
	if a.lost || a.view.Label != "new" {
		t.Fatalf("lost %v, label %q", a.lost, a.view.Label)
	}
	if n := count(*log, "com.superlogical.terminal.program_status"); n != 2 {
		t.Errorf("trex read the status of %d panes, want 2", n)
	}
	if a.sessions["session:gone"] != nil {
		t.Error("a session that ended stays")
	}
	if n := count(*log, "client.keymap"); n != 2 { // with the read that failed
		t.Errorf("trex read the keymap %d times, want 2", n)
	}
	s.Lock()
	defer s.Unlock()
	if n := s.calls["session.view"]; n != 2 {
		t.Errorf("trex read the view %d times, want 2", n)
	}
}

// The shown session ended, and its event is lost: trex goes on as after the event.
func TestLostEndOfSession(t *testing.T) {
	a, _, _, run := lostApp(t, map[string]string{
		"session.view": `"error":{"code":"session_not_found","message":"no session","status":404}`,
		"session.list": `"payload":{"sessions":[]}`,
	})
	a.lost = true
	a.refreshLost()
	run("the end", func() bool { return a.quit != "" })
	if a.quit != "session closed" {
		t.Errorf("quit %q", a.quit)
	}
}
