package rexapi

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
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
		name             string
		err              error
		final, newStream bool
	}{
		{"stream ended", closeErr(1000), true, false},
		{"block closed", closeErr(4000), true, false},
		{"no such data", closeErr(1008), true, false},
		{"block failed", closeErr(1011), true, false},
		{"new stream required", closeErr(1013), false, true},
		{"keepalive timeout", closeErr(1001), false, false},
		{"dropped, no close frame", errors.New("EOF"), false, false},
	}
	for _, c := range cases {
		if got := Final(c.err); got != c.final {
			t.Errorf("%s: Final = %v, want %v", c.name, got, c.final)
		}
		if got := NewStreamRequired(c.err); got != c.newStream {
			t.Errorf("%s: NewStreamRequired = %v, want %v", c.name, got, c.newStream)
		}
	}
}

// Resume sends the number of bytes received, so that count must equal the
// bytes Read handed to the caller, also when a drop cuts a message off.
// (The WebSocket library returns a message cut off by EOF as complete; that
// is fine, because message boundaries carry no meaning in a data stream.)
func TestReadCountsOnlyReturnedBytes(t *testing.T) {
	// Raw frames, because a WebSocket library finishes a message on close.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(h[:]))
		rw.Write([]byte{0x82, 5}) // FIN, binary, 5 bytes
		rw.WriteString("whole")
		rw.Write([]byte{0x02, 10}) // no FIN: the first fragment of a message
		rw.WriteString("0123456789")
		rw.Flush() // then drop the connection without the rest
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(1 << 20)
	s := &Stream{ws: ws}

	var got []byte
	for {
		b, err := s.Read(ctx)
		if err != nil {
			if len(b) != 0 {
				t.Errorf("Read returned %d bytes together with an error", len(b))
			}
			break
		}
		got = append(got, b...)
	}
	if s.received != uint64(len(got)) {
		t.Fatalf("received = %d, but Read returned %d bytes (%q)", s.received, len(got), got)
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

func TestStartReportsResultLater(t *testing.T) {
	ctx := context.Background()
	c, err := Dial(ctx, silentServer(t, map[string]bool{"block.event": true}, 0), "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case err := <-c.Start(ctx, "block.event", map[string]any{}):
		if err != nil {
			t.Fatalf("answered request: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result for an answered request")
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := <-c.Start(tctx, "session.view", map[string]any{}); err == nil {
		t.Fatal("unanswered request reported success")
	}
	c.mu.Lock()
	n := len(c.pending)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d requests still pending", n)
	}
}

func TestStartReportsLostConnection(t *testing.T) {
	ctx := context.Background()
	c, err := Dial(ctx, silentServer(t, nil, 0), "test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	res := c.Start(ctx, "block.event", map[string]any{})
	c.Drop()
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("success reported after the connection was lost")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result after the connection was lost")
	}
}
