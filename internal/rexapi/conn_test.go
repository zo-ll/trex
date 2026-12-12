package rexapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCloseClassification(t *testing.T) {
	closeErr := func(code websocket.StatusCode) error {
		return fmt.Errorf("read: %w", websocket.CloseError{Code: code})
	}
	cases := []struct {
		name  string
		err   error
		final bool
	}{
		{"stream ended", closeErr(1000), true},
		{"block closed", closeErr(4000), true},
		{"no such data", closeErr(1008), true},
		{"block failed", closeErr(1011), true},
		{"new stream required", closeErr(1013), false},
		{"keepalive timeout", closeErr(1001), false},
		{"dropped, no close frame", errors.New("EOF"), false},
	}
	for _, c := range cases {
		if got := Final(c.err); got != c.final {
			t.Errorf("%s: Final = %v, want %v", c.name, got, c.final)
		}
	}
}

// Close must not wait the library's five seconds for a server that never
// answers the close frame.
func TestCloseBoundedWhenServerIsSilent(t *testing.T) {
	// The handler never reads, so the close frame gets no answer. It waits
	// on stop: the request context of a hijacked connection never ends.
	stop := make(chan struct{})
	handlerDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		<-stop
		ws.CloseNow()
	}))
	defer srv.Close()
	defer func() {
		close(stop)
		select {
		case <-handlerDone:
		case <-time.After(2 * time.Second):
			t.Error("server handler did not end")
		}
	}()
	ctx := context.Background()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	(&Stream{ws: ws}).Close()
	if d := time.Since(start); d > closeWait+time.Second {
		t.Fatalf("Close took %v", d)
	}
}

// silentServer serves the control protocol on a Unix socket: it welcomes
// the client, then answers only the requests in answer (by method) and
// leaves every other request without a reply.
func silentServer(t *testing.T, answer map[string]bool, delay time.Duration) string {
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
		ctx := r.Context()
		ws.Read(ctx) // hello
		ws.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1","limits":{"max_message_bytes":65536}}`))
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var req struct{ ID, Method string }
			json.Unmarshal(b, &req)
			go func() {
				time.Sleep(delay)
				if answer[req.Method] || delay > 0 {
					ws.Write(ctx, websocket.MessageText, []byte(`{"type":"response","id":"`+req.ID+`","seq":0,"payload":{}}`))
				}
			}()
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

// Calls that time out must not stay in the pending map: recovery retries
// on one connection, and a server that never answers would grow it.
func TestCallForgetsTimedOutRequests(t *testing.T) {
	sock := silentServer(t, nil, 300*time.Millisecond) // replies come late
	ctx := context.Background()
	c, err := Dial(ctx, sock, "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i := 0; i < 8; i++ {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
		if err := c.Call(cctx, "session.view", map[string]any{}, nil); err == nil {
			t.Fatal("call did not time out")
		}
		cancel()
	}
	c.mu.Lock()
	n := len(c.pending)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d timed-out requests still pending", n)
	}
	time.Sleep(500 * time.Millisecond) // the late replies arrive and are dropped
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := c.Call(cctx, "session.view", map[string]any{}, nil); err != nil {
		t.Fatalf("connection unusable after late replies: %v", err)
	}
}

// eventServer serves the control protocol on a Unix socket. When a request
// comes, it sends the events, then the answer.
func eventServer(t *testing.T, events []string) string {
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
		ctx := r.Context()
		ws.Read(ctx) // hello
		ws.Write(ctx, websocket.MessageText, []byte(`{"type":"welcome","protocol":"rex.control.v1","limits":{"max_message_bytes":65536}}`))
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var req struct{ ID string }
			json.Unmarshal(b, &req)
			for i, e := range events {
				ws.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"type":"event","seq":%d,"payload":%s}`, i+1, e)))
			}
			ws.Write(ctx, websocket.MessageText, []byte(`{"type":"response","id":"`+req.ID+`","seq":0,"payload":{}}`))
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

// Events that the filter drops do not fill the buffer: the event after
// them still comes, also when they are more than the buffer holds.
func TestFilterDropsEventsBeforeTheBuffer(t *testing.T) {
	title := `{"type":"session_event","payload":{"session_id":"s2","event":{"type":"block_event","payload":{"name":"title_changed"}}}}`
	bell := `{"type":"session_event","payload":{"session_id":"s1","event":{"type":"block_event","payload":{"name":"bell"}}}}`
	var events []string
	for range 2000 {
		events = append(events, title)
	}
	events = append(events, bell)
	ctx := context.Background()
	c, err := Dial(ctx, eventServer(t, events), "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetFilter(func(ev *Event) bool { return ev.SessionID == "s1" })
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.Call(cctx, "go", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if len(c.Events) != 1 {
		t.Fatalf("%d events in the buffer, want 1", len(c.Events))
	}
	if ev := <-c.Events; ev.SessionID != "s1" || ev.Type != "block_event" {
		t.Fatalf("got %+v", ev)
	}
}

// What the filter decodes on the read goroutine comes with the event to the
// receiver, for each event on its own.
func TestFilterDecodesForTheReceiver(t *testing.T) {
	var events []string
	for i := range 50 {
		events = append(events, fmt.Sprintf(`{"type":"session_event","payload":{"session_id":"s1","event":{"type":"block_event","payload":{"block_id":"b%d","name":"bell"}}}}`, i))
	}
	ctx := context.Background()
	c, err := Dial(ctx, eventServer(t, events), "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetFilter(func(ev *Event) bool {
		ev.Decoded = json.Unmarshal(ev.Payload, &ev.Block) == nil
		return true
	})
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.Call(cctx, "go", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		ev := <-c.Events
		if want := fmt.Sprintf("b%d", i); !ev.Decoded || ev.Block.BlockID != want || ev.Block.Name != "bell" {
			t.Fatalf("event %d: decoded %v, %+v", i, ev.Decoded, ev.Block)
		}
	}
}
