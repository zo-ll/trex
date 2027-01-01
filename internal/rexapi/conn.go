// Package rexapi speaks the Rex server's control and data protocols
// (rex.control.v1 and rex.data.terminal.v1), as documented at /llms.txt on
// the server.
package rexapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// APIRevision is the control API revision this client is written for.
const APIRevision = 31

// DefaultSocket returns the personal server socket path, where the rex command
// looks for it. TestDefaultSocketIsThatOfRex compares the two.
func DefaultSocket() string {
	if s := os.Getenv("REX_SERVER"); s != "" {
		if len(s) > 7 && s[:7] == "unix://" {
			return s[7:]
		}
		return s
	}
	if dir := os.Getenv("REX_RUNTIME_DIR"); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		return filepath.Join(dir, "server.sock")
	}
	for _, dir := range []string{os.Getenv("XDG_RUNTIME_DIR"), fmt.Sprintf("%s/%d", runUser, os.Getuid())} {
		if private(dir) {
			return filepath.Join(dir, "rex", "server.sock")
		}
	}
	// Many containers have no such folder.
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		state = filepath.Join("/", os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(state, "rex", "run", "server.sock")
}

// runUser has the runtime folders of the users. Tests replace it.
var runUser = "/run/user"

// private reports whether dir is a folder that only this user can use. Rex puts
// its socket in no other runtime folder.
func private(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !filepath.IsAbs(dir) || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

func unixClient(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
}

// Error is a failed method call.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// TooLargeError is a request that is larger than the server accepts. It was
// not sent: the server would close the connection.
type TooLargeError struct {
	Method      string
	Size, Limit int // of the whole message, in bytes
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%s: the request has %d bytes, and the server accepts at most %d", e.Method, e.Size, e.Limit)
}

// minMessageBytes is a message size that every server accepts.
const minMessageBytes = 64 << 10

type msg struct {
	Type     string          `json:"type"`
	ID       string          `json:"id,omitempty"`
	Seq      int64           `json:"seq,omitempty"`
	Method   string          `json:"method,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	Error    *Error          `json:"error,omitempty"`
	Protocol string          `json:"protocol,omitempty"`
}

// wire is the part of a message that the read loop needs to route it. For a
// response, the payload can be other than an object: then the decode fails,
// and the read loop decodes the response again as a msg.
type wire struct {
	Type    string `json:"type"`
	Seq     int64  `json:"seq,omitempty"`
	Payload struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	} `json:"payload"`
}

// Event is one server event, unwrapped from its envelope. For a
// session_event, SessionID is set and Type/Payload are the inner event.
//
// For a block_event, the filter of SetFilter can decode Payload into Block
// and set Decoded, so that the receiver does not decode it again. Block then
// belongs to this event alone.
type Event struct {
	Seq       int64
	SessionID string
	Type      string
	Payload   json.RawMessage
	Block     BlockEvent
	Decoded   bool
}

// EventsLost is the type of the event that the connection itself puts into
// Events where it dropped some, because Events was full. The events before it
// are older than the lost ones, so the receiver must read the state again only
// when it gets there.
const EventsLost = "events_lost"

// Control is a control connection.
type Control struct {
	sock    string
	ws      *websocket.Conn
	ctx     context.Context
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[string]chan msg
	limit   int // the largest message that the server accepts, in bytes
	filter  atomic.Pointer[func(*Event) bool]
	Events  chan Event
	Done    chan struct{}
	Err     error

	// From the welcome. Token continues this client on a new connection
	// with Dial; Resumed says whether this connection continued one.
	ClientID string
	Token    string
	Resumed  bool
}

// Dial opens a control connection and completes the hello/welcome exchange.
// A non-empty token, from an earlier connection's Token, asks the server to
// continue that client: it keeps its attachments and data streams for 60
// seconds after a connection drops.
func Dial(ctx context.Context, sock, name, version, token string) (*Control, error) {
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/control", &websocket.DialOptions{
		HTTPClient:   unixClient(sock),
		Subprotocols: []string{"rex.control.v1"},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(16 << 20)
	h := map[string]any{
		"type":         "hello",
		"api_revision": APIRevision,
		"client":       map[string]string{"kind": "app", "platform": "linux", "name": name, "version": version},
	}
	if token != "" {
		h["reconnect_token"] = token
	}
	hello, _ := json.Marshal(h)
	if err := ws.Write(ctx, websocket.MessageText, hello); err != nil {
		return nil, err
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	var w struct {
		msg
		Limits struct {
			MaxMessageBytes int `json:"max_message_bytes"`
		} `json:"limits"`
		Client *struct {
			ID      string `json:"id"`
			Token   string `json:"reconnect_token"`
			Resumed bool   `json:"resumed"`
		} `json:"client"`
	}
	if err := json.Unmarshal(b, &w); err != nil || w.Type != "welcome" || w.Protocol != "rex.control.v1" {
		ws.Close(websocket.StatusProtocolError, "bad welcome")
		return nil, fmt.Errorf("bad welcome: %s", b)
	}
	c := &Control{
		sock: sock, ws: ws, ctx: context.Background(),
		pending: map[string]chan msg{},
		limit:   max(w.Limits.MaxMessageBytes, minMessageBytes),
		Events:  make(chan Event, 1024),
		Done:    make(chan struct{}),
	}
	if w.Client != nil {
		c.ClientID, c.Token, c.Resumed = w.Client.ID, w.Client.Token, w.Client.Resumed
	}
	go c.readLoop()
	return c, nil
}

func (c *Control) readLoop() {
	defer close(c.Done)
	marked := false // the last event in Events is EventsLost
	for {
		_, b, err := c.ws.Read(c.ctx)
		if err != nil {
			c.Err = err
			c.mu.Lock()
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		// One scan gives the kind of message and, for an event, its type:
		// the read loop gets each event of each session, so it must not
		// scan an event more times than it needs.
		var w wire
		if json.Unmarshal(b, &w) != nil && w.Type != "response" {
			continue
		}
		switch w.Type {
		case "response":
			var m msg
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case "event":
			outer := w.Payload
			ev := Event{Seq: w.Seq, Type: outer.Type, Payload: outer.Payload}
			if outer.Type == "session_event" {
				var se struct {
					SessionID string `json:"session_id"`
					Event     struct {
						Type    string          `json:"type"`
						Payload json.RawMessage `json:"payload"`
					} `json:"event"`
				}
				if json.Unmarshal(outer.Payload, &se) == nil {
					ev = Event{Seq: w.Seq, SessionID: se.SessionID, Type: se.Event.Type, Payload: se.Event.Payload}
				}
			}
			if keep := c.filter.Load(); keep != nil && !(*keep)(&ev) {
				continue
			}
			// Drop rather than wait: the responses come through here too. The
			// last place is for EventsLost. Only this goroutine adds events, so
			// a send never waits.
			switch full := len(c.Events) >= cap(c.Events)-1; {
			case !full:
				c.Events <- ev
				marked = false
			case !marked:
				c.Events <- Event{Type: EventsLost}
				marked = true
			}
		}
	}
}

// SetFilter makes the connection drop each event for which keep is false,
// before the event goes into Events. Events that nobody uses then cannot fill
// Events and push out the events that the caller needs. keep runs on the
// read goroutine of the connection. It may fill in the Block of the event that
// it keeps.
func (c *Control) SetFilter(keep func(*Event) bool) { c.filter.Store(&keep) }

// encode returns the message of a request, or a TooLargeError. It does not
// escape <, > and & as encoding/json does by default: each would take six
// bytes, and a paste of HTML would reach the limit much earlier.
func (c *Control) encode(id, method string, payload any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Method  string `json:"method"`
		Payload any    `json:"payload,omitempty"`
	}{"request", id, method, payload}); err != nil {
		return nil, err
	}
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if len(b) > c.limit {
		return nil, &TooLargeError{Method: method, Size: len(b), Limit: c.limit}
	}
	return b, nil
}

// Call invokes a method and decodes its result into out (which may be nil).
func (c *Control) Call(ctx context.Context, method string, payload, out any) error {
	wait, err := c.Start(ctx, method, payload)
	if err != nil {
		return err
	}
	return wait(ctx, out)
}

// Start writes a request, and returns the function that waits for its answer
// and decodes it as Call does. The caller must call it once. Like Send, Start
// keeps the order of requests from one goroutine.
func (c *Control) Start(ctx context.Context, method string, payload any) (wait func(ctx context.Context, out any) error, err error) {
	id := strconv.FormatInt(c.nextID.Add(1), 10)
	b, err := c.encode(id, method, payload)
	if err != nil {
		return nil, err
	}
	ch := make(chan msg, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	// Forget the request on every way out, also on a timeout: a reply that
	// comes later finds no entry and is dropped.
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		forget()
		return nil, err
	}
	return func(ctx context.Context, out any) error {
		defer forget()
		select {
		case m, ok := <-ch:
			if !ok {
				return fmt.Errorf("control connection closed: %v", c.Err)
			}
			if m.Error != nil {
				return m.Error
			}
			if out != nil && len(m.Payload) > 0 {
				return json.Unmarshal(m.Payload, out)
			}
			return nil
		case <-c.Done:
			return fmt.Errorf("control connection closed: %v", c.Err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}, nil
}

// Send writes a request without waiting for its response. Requests from one
// goroutine reach the server in order, so ordered methods such as client.key
// run in the order sent. The response, and any error in it, is dropped.
func (c *Control) Send(ctx context.Context, method string, payload any) error {
	id := "s" + strconv.FormatInt(c.nextID.Add(1), 10)
	b, err := c.encode(id, method, payload)
	if err != nil {
		return err
	}
	return c.ws.Write(ctx, websocket.MessageText, b)
}

// Drop cuts the connection without a close frame. Unlike Close, it keeps
// the client: a later Dial with its Token continues it.
func (c *Control) Drop() { c.ws.CloseNow() }

// Close ends the connection with a normal close frame.
func (c *Control) Close() error { return closeWithin(c.ws, closeWait) }

// closeWait bounds how long Close waits for the server to answer the close
// frame. The WebSocket library waits five seconds, which keeps a quitting
// client hanging when the server does not answer.
var closeWait = time.Second

// closeWithin sends a normal close frame and waits up to d for the answer.
// After that it returns and leaves the close running in the background: the
// library cannot cut its own wait short (CloseNow waits for it too), and a
// quitting process closes the socket anyway.
func closeWithin(ws *websocket.Conn, d time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- ws.Close(websocket.StatusNormalClosure, "") }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return errors.New("close: no answer from the server yet")
	}
}

// Stream is an open data connection to one block's terminal. Read belongs
// to one goroutine; Close may be called from any goroutine.
//
// When a stream drops, open a new one with a new ticket; it starts with a
// fresh snapshot. (Rex can also resume a dropped stream with a RESUME and a
// byte count, but on a local socket a stream drops in practice only when
// the server restarts, and then there is nothing left to resume.)
type Stream struct {
	ws    *websocket.Conn
	Nonce uint64 // marks Rex's own messages in the stream
}

// MaxStreamMessage is the largest message that a terminal stream reads.
const MaxStreamMessage = 1 << 20

// OpenTerminal opens a rex.data.terminal.v1 data connection with a ticket.
func (c *Control) OpenTerminal(ctx context.Context, ticket string) (*Stream, error) {
	tb, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(tb) != 16 {
		return nil, fmt.Errorf("bad ticket %q", ticket)
	}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/data", &websocket.DialOptions{
		HTTPClient:   unixClient(c.sock),
		Subprotocols: []string{"rex.data.terminal.v1"},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(MaxStreamMessage)
	if err := ws.Write(ctx, websocket.MessageBinary, append([]byte{0x01}, tb...)); err != nil {
		ws.CloseNow()
		return nil, err
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		ws.CloseNow()
		return nil, err
	}
	switch {
	case len(b) == 2 && b[0] == 0x82:
		ws.CloseNow()
		return nil, fmt.Errorf("data connection rejected: reason 0x%02x", b[1])
	case len(b) != 32 || b[0] != 0x81:
		ws.CloseNow()
		return nil, fmt.Errorf("bad data welcome (%d bytes)", len(b))
	}
	return &Stream{ws: ws, Nonce: binary.LittleEndian.Uint64(b[24:32])}, nil
}

// Read returns the next chunk of stream bytes.
func (s *Stream) Read(ctx context.Context) ([]byte, error) {
	_, b, err := s.ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// Final reports whether a Read error ends the stream for good, so that a
// new stream would not help: the stream ended (1000), the block closed
// (4000), the block has no such data (1008), or it failed (1011).
func Final(err error) bool {
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, 4000, websocket.StatusPolicyViolation, websocket.StatusInternalError:
		return true
	}
	return false
}

// Close ends the stream on the server.
func (s *Stream) Close() error { return closeWithin(s.ws, closeWait) }
