package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zo-ll/tide"
	"github.com/zo-ll/trex/rexapi"
)

// silentControl serves the control protocol on a Unix socket: it welcomes
// the client and then never answers a request.
func silentControl(t *testing.T) *rexapi.Control {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
		if err != nil {
			return
		}
		ws.Read(r.Context()) // hello
		ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1","limits":{"max_message_bytes":65536}}`))
		go func() {
			for {
				if _, _, err := ws.Read(context.Background()); err != nil {
					return
				}
			}
		}()
		<-stop
		ws.CloseNow()
	})}
	go srv.Serve(ln)
	c, err := rexapi.Dial(context.Background(), sock, "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Drop(); close(stop); srv.Close() })
	return c
}

// A replay whose answer never comes must time out, so the settlement (and
// with it the program's mouse input) cannot stay stuck.
func TestReplayWithoutAnswerTimesOut(t *testing.T) {
	a, _ := mouseAppWithSettle(t)
	a.handleMouse(tide.Mouse{Press: true, X: 2, Y: 2})
	a.beginOutage()
	a.reconnecting = false
	a.startHook = nil // the real start path, against a server that never answers
	a.c = silentControl(t)
	a.settleMouse()
	if !a.settling {
		t.Fatal("no replay started")
	}
	select {
	case res := <-a.settleCh:
		// The time limit must end it, not a broken connection.
		if !errors.Is(res.err, context.DeadlineExceeded) {
			t.Fatalf("replay ended with %v, want the time limit", res.err)
		}
		a.handleSettled(res)
	case <-time.After(replayWait + 2*time.Second):
		t.Fatal("replay without an answer did not time out")
	}
	if a.settling {
		t.Fatal("still settling after the timeout")
	}
	if len(a.owed) != 1 {
		t.Fatalf("owed = %v, want the release kept for a retry", a.owed)
	}
	select {
	case <-a.c.Lost():
		t.Fatal("the time limit closed the connection")
	default:
	}
}
