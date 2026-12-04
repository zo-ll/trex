package rexapi

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		<-r.Context().Done() // never read, so the close frame gets no answer
		ws.CloseNow()
	}))
	defer srv.Close()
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
