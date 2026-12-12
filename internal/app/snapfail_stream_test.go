package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/zo-ll/trex/internal/rexapi"
)

// streamApp is a snapApp whose "left" is fed by a real streamPane worker,
// from a fake Rex server. The first stream of the server sends badSnap. With
// drop, it then ends without a close, so the worker opens a new stream at
// once; without, it sends 300 more messages and never reads a close frame.
func streamApp(t *testing.T, drop bool) *snapApp {
	t.Helper()
	var streams atomic.Int32
	done := make(chan struct{})
	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1", "rex.data.terminal.v1"}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ctx := r.Context()
		if _, _, err := ws.Read(ctx); err != nil { // hello, or the ticket
			return
		}
		if r.URL.Path == "/api/control" {
			ws.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1"}`))
			for {
				_, b, err := ws.Read(ctx)
				if err != nil {
					return
				}
				var req struct{ ID string }
				json.Unmarshal(b, &req)
				ws.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"type":"response","id":%q,"payload":{"ticket":"AAAAAAAAAAAAAAAAAAAAAA"}}`, req.ID))
			}
		}
		welcome := make([]byte, 32)
		welcome[0] = 0x81
		ws.Write(ctx, websocket.MessageBinary, welcome)
		if streams.Add(1) == 1 {
			ws.Write(ctx, websocket.MessageBinary, badSnap)
			if drop {
				return
			}
			for range 300 {
				if ws.Write(ctx, websocket.MessageBinary, []byte("more")) != nil {
					return
				}
			}
		}
		<-done
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { close(done); srv.Close() })
	s := newSnapApp(t)
	if s.c, err = rexapi.Dial(s.ctx, sock, "test", "0", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.c.Close() })
	s.workers = 1
	s.dataCh = make(chan paneMsg, 256)
	ctx, cancel := context.WithCancel(s.ctx)
	t.Cleanup(cancel)
	go s.streamPane(ctx, cancel, s.sid, "left", 1)
	return s
}

// next returns the next message of the worker.
func (s *snapApp) next(t *testing.T) paneMsg {
	t.Helper()
	select {
	case m := <-s.dataCh:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no message from the worker")
		return paneMsg{}
	}
}

// The worker reads the bad snapshot, loses its stream and opens a new one,
// all before the main loop handles the snapshot. The new stream is stale:
// the failed pane stays, and the retry opens exactly one fresh stream.
func TestQueuedReopenAfterFailedSnapshot(t *testing.T) {
	s := streamApp(t, true)
	s.handlePane(s.next(t)) // opened
	bad := s.next(t)
	reopened := s.next(t)
	if !reopened.opened {
		t.Fatal("the worker did not open a new stream")
	}
	s.handlePane(bad)
	failed := s.panes["left"]
	s.handlePane(reopened)
	if s.panes["left"] != failed {
		t.Error("the stale stream replaced the failed pane")
	}
	s.untilStopped(t) // what the stopped worker still sent is stale
	if s.panes["left"] != failed {
		t.Error("the end of the stale worker removed the failed pane")
	}
	*s.log = nil
	s.fire()
	if n := count(*s.log, "data.connect"); n != 1 {
		t.Errorf("the retry opened %d streams, want 1", n)
	}
}

// The close of a failed stream waits for a server that does not answer, but
// not in the main loop: other panes go on, and the worker ends.
func TestFailedSnapshotDoesNotBlock(t *testing.T) {
	s := streamApp(t, false)
	s.handlePane(s.next(t)) // opened
	bad := s.next(t)
	for deadline := time.Now().Add(2 * time.Second); len(s.dataCh) < cap(s.dataCh); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the queue did not fill")
		}
	}
	other := s.panes["right"]
	start := time.Now()
	s.handlePane(bad)
	s.handlePane(paneMsg{blockID: "right", data: []byte("GHOSTSNP")})
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("the failure stopped the main loop for %v", d)
	}
	if string(other.Snap) != "GHOSTSNP" {
		t.Error("the other pane did not get its data")
	}
	s.untilStopped(t)
}

// untilStopped gives the main loop what the workers send until they all
// stopped.
func (s *snapApp) untilStopped(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; {
		select {
		case m := <-s.dataCh:
			s.handlePane(m)
			continue
		default:
		}
		if s.liveWorkers.Load() == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker did not stop")
		}
		time.Sleep(time.Millisecond)
	}
}
